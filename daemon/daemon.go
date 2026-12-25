package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	udsrpc "github.com/floatpane/go-uds-jsonrpc"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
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
	idleWatcher idleWatching
	idleUpdates chan fetcher.IdleUpdate
	// openWatcher does the same for the folders that are open in apps.
	// openChanged, guarded by subMu, runs watchOpenFolders after a change.
	openWatcher idleWatching
	openChanged *time.Timer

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

	// The mail seen in each synced folder, by subscriptionKey.
	folders   map[string]*folderMail
	foldersMu sync.Mutex
}

// idleWatching keeps an IMAP IDLE connection per account; a seam for tests
// over *fetcher.IdleWatcher.
type idleWatching interface {
	WatchAll(accounts []config.Account, folder string)
	WatchFolders(accounts []config.Account, folders map[string]string)
	StopAllAndWaitTimeout(d time.Duration) error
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
		openWatcher:   fetcher.NewIdleWatcher(idleUpdates),
		idleUpdates:   idleUpdates,
		shutdown:      make(chan struct{}),
		done:          make(chan struct{}),
		outbox:        make(map[string]*OutboxEntry),
		folders:       make(map[string]*folderMail),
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
		d.openFoldersChanged()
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
	d.server.Handle(daemonrpc.MethodDeleteEmails, d.tracked(codeUnreachable(d.handleDeleteEmails)))
	d.server.Handle(daemonrpc.MethodArchiveEmails, d.tracked(codeUnreachable(d.handleArchiveEmails)))
	d.server.Handle(daemonrpc.MethodMoveEmails, d.tracked(codeUnreachable(d.handleMoveEmails)))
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
	d.watchInboxes()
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
		if err := d.server.Serve(serveCtx, clientListener{listener}); err != nil {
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
	for _, watcher := range []idleWatching{d.idleWatcher, d.openWatcher} {
		if err := watcher.StopAllAndWaitTimeout(5 * time.Second); err != nil {
			log.Printf("daemon: %v", err)
		}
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
	fetcher.CloseConnections()

	// Watch new and changed accounts, and stop watching removed ones.
	d.watchInboxes()
	d.watchOpenFolders()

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
	key := subscriptionKey(accountID, folder)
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

// The first sync looks for mail that came while the daemon was not running. It
// waits a little for the network, and for an app that has just started the
// daemon to do its own first sync.
const (
	firstSyncDelay = 30 * time.Second
	syncInterval   = 5 * time.Minute
)

// backgroundSync syncs all accounts periodically, which also finds new mail
// where IDLE does not: accounts without it, or whose connection is down.
func (d *Daemon) backgroundSync(ctx context.Context) {
	timer := time.NewTimer(firstSyncDelay)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			d.syncAllAccounts(ctx)
			timer.Reset(syncInterval)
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
	defer debug.FreeOSMemory() // see fetchAndCache

	d.mu.RLock()
	accounts := make([]config.Account, len(d.config.Accounts))
	copy(accounts, d.config.Accounts)
	d.mu.RUnlock()

	if ctx.Err() != nil {
		return
	}
	syncInbox := func(acct config.Account) {
		d.broadcastToSubscribers(acct.ID, inboxFolder, daemonrpc.EventSyncStarted, daemonrpc.SyncStartedEvent{
			AccountID: acct.ID,
			Folder:    inboxFolder,
		})

		// Syncs incrementally and updates the folder cache.
		total, arrived, err := d.syncFolder(&acct, inboxFolder)
		if err != nil {
			log.Printf("daemon: sync %s failed: %v", acct.Email, err)
			d.broadcastToSubscribers(acct.ID, inboxFolder, daemonrpc.EventSyncError, daemonrpc.SyncErrorEvent{
				AccountID: acct.ID,
				Folder:    inboxFolder,
				Error:     err.Error(),
			})
			return
		}

		d.broadcastToSubscribers(acct.ID, inboxFolder, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{
			AccountID:  acct.ID,
			Folder:     inboxFolder,
			EmailCount: total,
		})
		if len(arrived) > 0 {
			d.announceNewMail(&acct, inboxFolder, arrived)
		}
	}
	// Side by side: a server that hangs must not hold up the other accounts.
	var syncs sync.WaitGroup
	for _, acct := range accounts {
		syncs.Go(func() { syncInbox(acct) })
	}
	syncs.Wait()
}

// watchInboxes makes the IMAP IDLE watchers cover the INBOX of every account
// in the current config.
func (d *Daemon) watchInboxes() {
	d.mu.RLock()
	accounts := slices.Clone(d.config.Accounts)
	d.mu.RUnlock()
	d.idleWatcher.WatchAll(accounts, inboxFolder)
}

// openFolderDelay is how long a folder has to stay open to be watched: users
// often pass through several. Tests shorten it.
var openFolderDelay = 2 * time.Second

// openFoldersChanged lets the watched folders follow the subscriptions, whose
// lock the caller holds.
func (d *Daemon) openFoldersChanged() {
	if d.openChanged == nil {
		d.openChanged = time.AfterFunc(openFolderDelay, d.watchOpenFolders)
		return
	}
	d.openChanged.Reset(openFolderDelay)
}

// watchOpenFolders watches the folder that apps have open for each account,
// besides INBOX, which is always watched. When two apps show different folders
// of an account, only one is, as servers limit the connections.
func (d *Daemon) watchOpenFolders() {
	d.subMu.Lock() // also keeps an older state from being applied last
	defer d.subMu.Unlock()
	folders := make(map[string]string)
	for _, keys := range d.subscriptions {
		for key := range keys {
			accountID, folder, _ := strings.Cut(key, ":")
			if current := folders[accountID]; folder != inboxFolder && (current == "" || folder < current) {
				folders[accountID] = folder
			}
		}
	}
	d.mu.RLock()
	accounts := slices.Clone(d.config.Accounts)
	d.mu.RUnlock()
	d.openWatcher.WatchFolders(accounts, folders)
}

// idleEventLoop listens for IDLE updates and syncs the folders they are for.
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
			go d.fetchAndCache(update.AccountID, update.FolderName)
		}
	}
}

// fetchAndCache syncs a folder the server reported new mail in, so it is fresh
// when the TUI next connects, and announces the mail.
func (d *Daemon) fetchAndCache(accountID, folder string) {
	// No reload on a miss here: IDLE only runs for accounts of the current
	// config, so a missing one was just deleted.
	d.mu.RLock()
	acct := d.config.GetAccountByID(accountID)
	d.mu.RUnlock()
	if acct == nil {
		return
	}
	// The runtime would keep what the list of a large folder took, 200 MB for
	// 50,000 emails, for minutes: most of the time until the next sync.
	defer debug.FreeOSMemory()

	// A sync that is still waiting for its turn will find this mail too.
	if !d.folderMail(subscriptionKey(accountID, folder)).queued.CompareAndSwap(false, true) {
		return
	}

	// Syncs incrementally and updates the folder cache.
	total, arrived, err := d.syncFolder(acct, folder)
	if err != nil {
		log.Printf("daemon: cache fetch for %s/%s failed: %v", accountID, folder, err)
		d.announceNewMail(acct, folder, nil) // it is there, even if it could not be fetched
		return
	}

	log.Printf("daemon: cached %d emails for %s/%s", total, accountID, folder)

	// Also notify subscribers that emails were updated.
	d.broadcastToSubscribers(accountID, folder, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{
		AccountID:  accountID,
		Folder:     folder,
		EmailCount: total,
	})
	if len(arrived) > 0 {
		d.announceNewMail(acct, folder, arrived)
	}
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
// clients, which otherwise keep showing the email as sent, or the desktop
// when there are none.
func (d *Daemon) reportSendFailure(entry *OutboxEntry, err error) {
	log.Printf("daemon: outbox send failed for %s: %v", entry.ID, err)
	d.broadcastEvent(daemonrpc.EventSendFailed, daemonrpc.SendFailedEvent{
		JobID:     entry.ID,
		AccountID: entry.Params.AccountID,
		Subject:   entry.Params.Subject,
		Error:     err.Error(),
	})

	d.mu.RLock()
	cfg := d.config
	d.mu.RUnlock()
	if len(d.server.Clients()) == 0 && !cfg.DisableNotifications {
		_ = notifyDesktop("Matcha", fmt.Sprintf("Email %q was not sent and was kept in Drafts: %v", entry.Params.Subject, err), !cfg.SilentNotifications)
	}
}

// sendOutboxEntry delivers entry. Success or failure, the email is done with
// the outbox afterwards: a failure is reported to the user and the draft
// stays, so the email can be sent again.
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
	// Before the copy to Sent, so that a stop during it does not leave the sent
	// email in Drafts.
	if entry.Params.DraftID != "" {
		if err := config.DeleteDraft(entry.Params.DraftID); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("daemon: delete draft %s after send: %v", entry.Params.DraftID, err)
		}
	}

	if acct.ServiceProvider != "gmail" {
		if err := appendToSent(acct, rawMsg); err != nil {
			log.Printf("daemon: append to sent failed for %s: %v", entry.ID, err)
		}
	}

	log.Printf("daemon: outbox sent email %s", entry.ID)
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
