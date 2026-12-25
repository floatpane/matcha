package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"sync"
	"time"

	udsrpc "github.com/floatpane/go-uds-jsonrpc"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/notify"
	"github.com/floatpane/matcha/sender"
)

const inboxFolder = "INBOX"

// Daemon is the long-running background process that manages email
// connections, caching, sync, and notifications.
type Daemon struct {
	config    *config.Config
	providers map[string]backend.Provider
	server    *udsrpc.Server
	startTime time.Time

	mu sync.RWMutex

	// Per-client subscriptions: conn → set of "accountID:folder".
	subscriptions map[*daemonrpc.Conn]map[string]struct{}
	subMu         sync.RWMutex

	// IMAP IDLE watcher for push notifications.
	idleWatcher *fetcher.IdleWatcher
	idleUpdates chan fetcher.IdleUpdate

	// Background sync cancellation.
	syncCancel context.CancelFunc

	shutdown     chan struct{}
	shutdownOnce sync.Once
	done         chan struct{}

	// Held for reading by running requests and sends, see finishWork.
	work sync.RWMutex

	// The file this process was started from, and whether to go on as the one
	// that is in its place by now. restart is set before shutdown is closed.
	exe     string
	exeInfo os.FileInfo
	restart bool

	outbox   map[string]*OutboxEntry
	jobs     sync.Map // IDs of all emails this process had in the outbox
	outboxMu sync.Mutex
}

type OutboxEntry struct {
	ID     string
	Params daemonrpc.SendEmailParams
	SendAt time.Time
}

// New creates a daemon with the given config.
func New(cfg *config.Config) *Daemon {
	idleUpdates := make(chan fetcher.IdleUpdate, 16)
	d := &Daemon{
		config:        cfg,
		providers:     make(map[string]backend.Provider),
		subscriptions: make(map[*daemonrpc.Conn]map[string]struct{}),
		idleWatcher:   fetcher.NewIdleWatcher(idleUpdates),
		idleUpdates:   idleUpdates,
		shutdown:      make(chan struct{}),
		done:          make(chan struct{}),
		outbox:        make(map[string]*OutboxEntry),
	}

	d.exe, d.exeInfo = startedFrom()

	d.server = udsrpc.NewServer()
	d.registerHandlers()
	d.server.OnConnect(func(_ *daemonrpc.Conn) {
		log.Println("daemon: client connected")
	})
	d.server.OnDisconnect(func(conn *daemonrpc.Conn) {
		d.subMu.Lock()
		delete(d.subscriptions, conn)
		d.subMu.Unlock()
		log.Println("daemon: client disconnected")
	})

	return d
}

// registerHandlers wires each RPC method to its handler on the server.
func (d *Daemon) registerHandlers() {
	d.server.Handle(daemonrpc.MethodPing, d.handlePing)
	d.server.Handle(daemonrpc.MethodGetStatus, d.handleGetStatus)
	d.server.Handle(daemonrpc.MethodGetAccounts, d.handleGetAccounts)
	d.server.Handle(daemonrpc.MethodReloadConfig, d.handleReloadConfig)
	d.server.Handle(daemonrpc.MethodFetchEmails, d.tracked(d.handleFetchEmails))
	d.server.Handle(daemonrpc.MethodFetchEmailBody, d.tracked(d.handleFetchEmailBody))
	d.server.Handle(daemonrpc.MethodDeleteEmails, d.tracked(d.handleDeleteEmails))
	d.server.Handle(daemonrpc.MethodArchiveEmails, d.tracked(d.handleArchiveEmails))
	d.server.Handle(daemonrpc.MethodMoveEmails, d.tracked(d.handleMoveEmails))
	d.server.Handle(daemonrpc.MethodMarkRead, d.tracked(d.handleMarkRead))
	d.server.Handle(daemonrpc.MethodFetchFolders, d.tracked(d.handleFetchFolders))
	d.server.Handle(daemonrpc.MethodRefreshFolder, d.handleRefreshFolder)
	d.server.Handle(daemonrpc.MethodSubscribe, d.handleSubscribe)
	d.server.Handle(daemonrpc.MethodUnsubscribe, d.handleUnsubscribe)
	d.server.Handle(daemonrpc.MethodQueueEmail, d.tracked(d.handleQueueEmail))
	d.server.Handle(daemonrpc.MethodCancelEmail, d.tracked(d.handleCancelEmail))
	d.server.Handle(daemonrpc.MethodSearch, d.tracked(d.handleSearch))
	d.server.Handle(daemonrpc.MethodShutdown, d.handleShutdown)
	d.server.Handle(daemonrpc.MethodRestart, d.handleRestart)
}

// Run starts the daemon: creates providers, starts the socket listener,
// starts background sync, and blocks until shutdown.
func (d *Daemon) Run() error {
	d.startTime = time.Now()

	// Ensure runtime directory exists.
	if err := daemonrpc.EnsureRuntimeDir(); err != nil {
		return fmt.Errorf("create runtime dir: %w", err)
	}

	// Check for an existing daemon, then claim the PID file (its lock
	// settles a race between two daemons starting at once).
	pidPath := daemonrpc.PIDPath()
	if pid, running := IsRunning(pidPath); running {
		return fmt.Errorf("daemon already running (PID %d)", pid)
	}
	release, err := LockPID(pidPath)
	if err != nil {
		return err
	}
	defer release()

	// Remove stale socket file.
	sockPath := daemonrpc.SocketPath()
	if err := os.Remove(sockPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale socket: %w", err)
	}

	// Listen on Unix domain socket.
	listener, err := net.Listen("unix", sockPath) //nolint:noctx
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer listener.Close() //nolint:errcheck

	// Set socket permissions (owner only).
	if err := os.Chmod(sockPath, 0700); err != nil { // #nosec G302
		return fmt.Errorf("set socket permissions: %w", err)
	}

	log.Printf("daemon: listening on %s (PID %d)", sockPath, os.Getpid())

	// Connect the accounts in the background: requests build the provider
	// they need on demand, and a slow server must not delay answering them.
	go d.initProviders()

	// Start IMAP IDLE watchers for all accounts.
	d.startIdleWatchers()
	go d.idleEventLoop()

	// Handle OS signals: SIGTERM/SIGINT → shutdown, SIGHUP → reload config.
	stopSignals := udsrpc.HandleSignals(d.Shutdown, func() {
		log.Println("daemon: received SIGHUP, reloading config")
		if err := d.ReloadConfig(); err != nil {
			log.Printf("daemon: config reload failed: %v", err)
		}
	})
	defer stopSignals()

	// Start background sync.
	ctx, cancel := context.WithCancel(context.Background())
	d.syncCancel = cancel
	go d.backgroundSync(ctx)

	d.loadOutbox()
	go d.processOutbox(ctx)

	// Serve client connections via the shared RPC server. Canceling serveCtx
	// closes the listener and unblocks Serve.
	serveCtx, serveCancel := context.WithCancel(context.Background())
	go func() {
		if err := d.server.Serve(serveCtx, listener); err != nil {
			log.Printf("daemon: serve error: %v", err)
		}
	}()

	// Block until shutdown.
	<-d.shutdown

	// Cleanup.
	log.Println("daemon: shutting down")
	d.finishWork()
	serveCancel()
	for _, conn := range d.server.Clients() {
		conn.Close() //nolint:errcheck,gosec
	}
	if err := d.idleWatcher.StopAllAndWaitTimeout(5 * time.Second); err != nil {
		log.Printf("daemon: %v", err)
	}
	cancel()
	d.closeProviders()

	close(d.done)
	return nil
}

// Shutdown triggers a graceful shutdown.
func (d *Daemon) Shutdown() {
	d.shutdownOnce.Do(func() { close(d.shutdown) })
}

// ReloadConfig reloads the configuration from disk.
func (d *Daemon) ReloadConfig() error {
	cfg, err := config.LoadConfig()
	if err != nil {
		if errors.Is(err, config.ErrLocked) {
			d.stopForEncryption()
		}
		return fmt.Errorf("load config: %w", err)
	}
	d.mu.Lock()
	d.config = cfg
	// Providers hold a pointer into the old Accounts slice, so keeping them
	// would pin stale credentials (e.g. a re-resolved pass_cmd password).
	// Drop them all and rebuild against the freshly loaded accounts.
	old := d.providers
	d.providers = make(map[string]backend.Provider, len(cfg.Accounts))
	d.mu.Unlock()

	for id, p := range old {
		if err := p.Close(); err != nil {
			log.Printf("daemon: error closing provider %s: %v", id, err)
		}
	}

	// Reinitialize providers for new/changed accounts.
	d.initProviders()

	// Notify clients.
	d.broadcastEvent(daemonrpc.EventConfigReloaded, nil)

	log.Println("daemon: config reloaded")
	return nil
}

func (d *Daemon) initProviders() {
	// Build outside d.mu: constructing some providers (JMAP) does network I/O,
	// and every RPC handler needs d.mu to reach its provider.
	d.mu.RLock()
	cfg := d.config
	var missing []config.Account
	for _, acct := range cfg.Accounts {
		if _, exists := d.providers[acct.ID]; !exists {
			missing = append(missing, acct)
		}
	}
	d.mu.RUnlock()

	for i := range missing {
		acct := &missing[i]
		p, err := backend.New(acct)
		if err != nil {
			log.Printf("daemon: failed to create provider for %s: %v", acct.Email, err)
			continue
		}

		d.mu.Lock()
		_, exists := d.providers[acct.ID]
		stale := d.config != cfg
		if !exists && !stale {
			d.providers[acct.ID] = p
		}
		d.mu.Unlock()

		if exists || stale {
			closeProvider(acct.ID, p)
			if stale {
				// ReloadConfig replaced the config and rebuilds its own providers.
				return
			}
			continue
		}
		log.Printf("daemon: provider ready for %s (%s)", acct.Email, acct.Protocol)
	}
}

func closeProvider(id string, p backend.Provider) {
	if err := p.Close(); err != nil {
		log.Printf("daemon: error closing provider %s: %v", id, err)
	}
}

func (d *Daemon) closeProviders() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, p := range d.providers {
		if err := p.Close(); err != nil {
			log.Printf("daemon: error closing provider %s: %v", id, err)
		}
	}
}

// broadcastEvent sends an event to all connected clients.
func (d *Daemon) broadcastEvent(eventType string, data any) {
	d.server.Broadcast(eventType, data)
}

// broadcastToSubscribers sends an event only to clients subscribed to the given account+folder.
func (d *Daemon) broadcastToSubscribers(accountID, folder, eventType string, data any) {
	key := accountID + ":" + folder
	d.server.BroadcastFunc(eventType, data, func(conn *daemonrpc.Conn) bool {
		d.subMu.RLock()
		defer d.subMu.RUnlock()
		_, ok := d.subscriptions[conn][key]
		return ok
	})
}

// getProvider returns the provider for the given account ID, creating it on
// demand when it is missing.
//
// The daemon outlives any client, so its in-memory config can predate accounts
// that were added later; and a provider that failed to build at startup used to
// stay missing forever. Both showed up as "no provider for account <id>" on
// every delete/archive. Reload from disk and retry before giving up.
func (d *Daemon) getProvider(accountID string) (backend.Provider, error) {
	d.mu.RLock()
	p, ok := d.providers[accountID]
	known := d.config.GetAccountByID(accountID) != nil
	d.mu.RUnlock()
	if ok {
		return p, nil
	}

	if !known {
		if err := d.ReloadConfig(); err != nil {
			return nil, fmt.Errorf("no provider for account %s (config reload failed: %w)", accountID, err)
		}
		// ReloadConfig rebuilds every provider, so the account is now covered
		// if it exists on disk at all.
		d.mu.RLock()
		p, ok = d.providers[accountID]
		d.mu.RUnlock()
		if ok {
			return p, nil
		}
		return nil, fmt.Errorf("no provider for account %s: account not found in config", accountID)
	}

	return d.createProvider(accountID)
}

// createProvider builds and stores a provider for a known account.
func (d *Daemon) createProvider(accountID string) (backend.Provider, error) {
	for {
		d.mu.RLock()
		cfg := d.config
		existing, ok := d.providers[accountID]
		var acct config.Account
		found := false
		if a := cfg.GetAccountByID(accountID); a != nil {
			acct, found = *a, true
		}
		d.mu.RUnlock()

		if ok {
			return existing, nil
		}
		if !found {
			return nil, fmt.Errorf("no provider for account %s: account not found in config", accountID)
		}

		// Build outside d.mu (may hit the network), bound to a private copy of
		// the account.
		p, err := backend.New(&acct)
		if err != nil {
			return nil, fmt.Errorf("create provider for %s: %w", acct.Email, err)
		}

		d.mu.Lock()
		existing, ok = d.providers[accountID]
		stale := d.config != cfg
		if !ok && !stale {
			d.providers[accountID] = p
		}
		d.mu.Unlock()

		switch {
		case stale:
			// ReloadConfig replaced the config mid-build; start over against it.
			closeProvider(accountID, p)
		case ok:
			// Another caller won the race.
			closeProvider(accountID, p)
			return existing, nil
		default:
			log.Printf("daemon: provider created on demand for %s (%s)", acct.Email, acct.Protocol)
			return p, nil
		}
	}
}

// getAccount returns the account config for the given ID. Like getProvider it
// reloads the config once when the account is unknown, since the daemon may
// predate an account added later.
func (d *Daemon) getAccount(accountID string) *config.Account {
	d.mu.RLock()
	acct := d.config.GetAccountByID(accountID)
	d.mu.RUnlock()
	if acct != nil {
		return acct
	}

	if err := d.ReloadConfig(); err != nil {
		log.Printf("daemon: config reload for unknown account %s failed: %v", accountID, err)
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.config.GetAccountByID(accountID)
}

// backgroundSync handles periodic sync and IDLE-like notifications.
func (d *Daemon) backgroundSync(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.syncAllAccounts(ctx)
		}
	}
}

// stopForEncryption shuts the daemon down once encryption is on: the password
// never leaves the app, so the daemon can neither read nor write the data.
// The app works without the daemon while encryption is on.
func (d *Daemon) stopForEncryption() {
	log.Println("daemon: local data is encrypted, shutting down")
	d.Shutdown()
}

func (d *Daemon) syncAllAccounts(ctx context.Context) {
	if config.IsSecureModeEnabled() {
		d.stopForEncryption()
		return
	}

	d.mu.RLock()
	accounts := make([]config.Account, len(d.config.Accounts))
	copy(accounts, d.config.Accounts)
	d.mu.RUnlock()

	for _, acct := range accounts {
		select {
		case <-ctx.Done():
			return
		default:
		}

		d.broadcastToSubscribers(acct.ID, inboxFolder, daemonrpc.EventSyncStarted, daemonrpc.SyncStartedEvent{
			AccountID: acct.ID,
			Folder:    inboxFolder,
		})

		oldCached, _ := config.LoadFolderEmailCache(inboxFolder)
		oldUIDs := make(map[uint32]struct{}, len(oldCached))
		for _, e := range oldCached {
			if e.AccountID == acct.ID {
				oldUIDs[e.UID] = struct{}{}
			}
		}

		// Syncs incrementally and updates the folder cache.
		emails, err := fetcher.SyncFolderEmails(&acct, inboxFolder)
		if err != nil {
			log.Printf("daemon: sync %s failed: %v", acct.Email, err)
			d.broadcastToSubscribers(acct.ID, inboxFolder, daemonrpc.EventSyncError, daemonrpc.SyncErrorEvent{
				AccountID: acct.ID,
				Folder:    inboxFolder,
				Error:     err.Error(),
			})
			continue
		}

		d.broadcastToSubscribers(acct.ID, inboxFolder, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{
			AccountID:  acct.ID,
			Folder:     inboxFolder,
			EmailCount: len(emails),
		})

		newCount := 0
		for _, e := range emails {
			if _, seen := oldUIDs[e.UID]; !seen {
				newCount++
			}
		}

		// Send desktop notification if TUI not connected.
		noClients := len(d.server.Clients()) == 0

		if noClients && newCount > 0 {
			if !d.config.DisableNotifications {
				go notify.Send("Matcha", fmt.Sprintf("New mail for %s", acct.FetchEmail), !d.config.SilentNotifications) //nolint:errcheck
			}
		}
	}
}

// startIdleWatchers starts IMAP IDLE watchers for all accounts on INBOX.
func (d *Daemon) startIdleWatchers() {
	d.mu.RLock()
	defer d.mu.RUnlock()

	for i := range d.config.Accounts {
		acct := &d.config.Accounts[i]
		// Only IMAP accounts support IDLE.
		protocol := acct.Protocol
		if protocol == "" {
			protocol = "imap"
		}
		if protocol != "imap" {
			continue
		}
		d.idleWatcher.Watch(acct, inboxFolder)
		log.Printf("daemon: IDLE watcher started for %s", acct.Email)
	}
}

// idleEventLoop listens for IDLE updates and broadcasts them as events.
func (d *Daemon) idleEventLoop() {
	for {
		select {
		case <-d.shutdown:
			return
		case update, ok := <-d.idleUpdates:
			if !ok {
				return
			}
			log.Printf("daemon: IDLE update for %s/%s", update.AccountID, update.FolderName)

			// Desktop notification when no clients connected.
			noClients := len(d.server.Clients()) == 0

			if noClients && !d.config.DisableNotifications {
				accountName := update.AccountID
				if acct := d.config.GetAccountByID(update.AccountID); acct != nil {
					accountName = acct.Email
				}
				go notify.Send("Matcha", fmt.Sprintf("New mail in %s (%s)", update.FolderName, accountName), !d.config.SilentNotifications) //nolint:errcheck
			}

			// Broadcast to subscribed clients.
			d.broadcastToSubscribers(update.AccountID, update.FolderName, daemonrpc.EventNewMail, daemonrpc.NewMailEvent{
				AccountID: update.AccountID,
				Folder:    update.FolderName,
			})

			// Fetch and cache emails so they're fresh when TUI next connects.
			go d.fetchAndCache(update.AccountID, update.FolderName)
		}
	}
}

// fetchAndCache fetches emails for an account/folder and saves to disk cache.
func (d *Daemon) fetchAndCache(accountID, folder string) {
	// No reload on a miss here: IDLE only runs for accounts known at start,
	// so a missing one was deleted, and every new email would reload again.
	d.mu.RLock()
	acct := d.config.GetAccountByID(accountID)
	d.mu.RUnlock()
	if acct == nil {
		return
	}

	// Syncs incrementally and updates the folder cache.
	emails, err := fetcher.SyncFolderEmails(acct, folder)
	if err != nil {
		log.Printf("daemon: cache fetch for %s/%s failed: %v", accountID, folder, err)
		return
	}

	log.Printf("daemon: cached %d emails for %s/%s", len(emails), accountID, folder)

	// Also notify subscribers that emails were updated.
	d.broadcastToSubscribers(accountID, folder, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{
		AccountID:  accountID,
		Folder:     folder,
		EmailCount: len(emails),
	})
}

func (d *Daemon) processOutbox(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.outboxMu.Lock()
			for id, entry := range d.outbox {
				if time.Now().After(entry.SendAt) && d.work.TryRLock() {
					delete(d.outbox, id)
					go func() {
						defer d.work.RUnlock()
						d.sendOutboxEntry(entry)
					}()
				}
			}
			d.outboxMu.Unlock()
		}
	}
}

// reportSendFailure logs a failed outbox delivery and tells connected
// clients, which otherwise keep showing the email as sent.
func (d *Daemon) reportSendFailure(entry *OutboxEntry, err error) {
	log.Printf("daemon: outbox send failed for %s: %v", entry.ID, err)
	d.broadcastEvent(daemonrpc.EventSendFailed, daemonrpc.SendFailedEvent{
		JobID:     entry.ID,
		AccountID: entry.Params.AccountID,
		Subject:   entry.Params.Subject,
		Error:     err.Error(),
	})
}

// sendOutboxEntry delivers entry. Success or failure, the email is done with
// the outbox afterwards: a failure is reported to the clients and the draft
// stays, so the user can send it again.
func (d *Daemon) sendOutboxEntry(entry *OutboxEntry) {
	defer removeOutboxEntry(entry.ID)
	defer func() {
		if r := recover(); r != nil {
			d.reportSendFailure(entry, fmt.Errorf("panic: %v", r))
		}
	}()

	acct := d.getAccount(entry.Params.AccountID)
	if acct == nil {
		d.reportSendFailure(entry, fmt.Errorf("no account for %s", entry.Params.AccountID))
		return
	}

	rawMsg, err := deliverEmail(acct, entry.Params)
	// Done with the outbox now: a stop during the slow steps below must not
	// make the next start send the email again.
	removeOutboxEntry(entry.ID)
	if err != nil {
		d.reportSendFailure(entry, err)
		return
	}

	if acct.ServiceProvider != "gmail" {
		if err := appendToSent(acct, rawMsg); err != nil {
			log.Printf("daemon: append to sent failed for %s: %v", entry.ID, err)
		}
	}

	log.Printf("daemon: outbox sent email %s", entry.ID)

	if entry.Params.DraftID != "" {
		if err := config.DeleteDraft(entry.Params.DraftID); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("daemon: delete draft %s after send: %v", entry.Params.DraftID, err)
		}
	}
}

// appendToSent copies a sent email to the account's Sent folder; tests
// replace it to avoid the network.
var appendToSent = fetcher.AppendToSentMailbox

// deliverEmail sends p through acct and returns the raw message that went
// out. Tests replace it to avoid the network.
var deliverEmail = func(acct *config.Account, p daemonrpc.SendEmailParams) ([]byte, error) {
	if len(p.PrebuiltRaw) > 0 {
		// Message was pre-built (e.g. PGP-signed) in the client process; just deliver.
		allRecipients := append(append([]string{}, p.To...), append(p.Cc, p.Bcc...)...)
		if err := sender.DeliverRaw(acct, allRecipients, p.PrebuiltRaw); err != nil {
			return nil, err
		}
		return p.PrebuiltRaw, nil
	}
	return sender.SendEmail(
		acct,
		p.To,
		p.Cc,
		p.Bcc,
		p.Subject,
		p.Body,
		p.HTMLBody,
		p.Images,
		p.Attachments,
		p.InReplyTo,
		p.References,
		p.SignSMIME,
		p.EncryptSMIME,
		p.SignPGP,
		p.EncryptPGP,
	)
}
