package fetcher

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/config"
)

// IdleUpdate is sent when IDLE detects a mailbox change.
type IdleUpdate struct {
	AccountID  string
	FolderName string
}

// IdleWatcher manages IDLE connections for multiple accounts.
type IdleWatcher struct {
	mu       sync.Mutex
	wg       sync.WaitGroup
	watchers map[string]*accountIdle // key: account ID
	notify   chan<- IdleUpdate
}

// ErrStopTimeout is returned when IDLE watcher goroutines do not stop before the timeout.
var ErrStopTimeout = errors.New("idle watcher: stop timed out")

// Delays and limits; tests shorten them.
var (
	idleInitialBackoff = 5 * time.Second
	// idleRefusedBackoff follows a refused login or folder. It is long because
	// servers lock accounts after repeated wrong passwords.
	idleRefusedBackoff = 15 * time.Minute
	// idleSetupTimeout limits connecting, and each start and end of IDLE.
	idleSetupTimeout = time.Minute
	// idleRoundLength is how long IDLE runs before the mailbox is selected
	// again, and idlePollInterval the same for a server without IDLE.
	idleRoundLength  = 10 * time.Minute
	idlePollInterval = 2 * time.Minute
)

// accountIdle manages a single IDLE connection for one account.
type accountIdle struct {
	account *config.Account
	notify  chan<- IdleUpdate
	stop    chan struct{}
	done    chan struct{}
	moved   chan struct{} // tells that folder changed

	mu     sync.Mutex // guards the fields below
	folder string
	// Mailbox counters, kept across reconnects so mail that arrives while
	// disconnected is noticed. The handlers run on the socket-reader
	// goroutine.
	exists  uint32
	uidNext uint32 // 0 until the first SELECT reports one
	// uidValidity is the SELECT's UIDVALIDITY: UIDNEXT values only compare
	// within one.
	uidValidity uint32
	// failed is set from a connection error until IDLE runs again.
	failed bool
}

// NewIdleWatcher creates a new IDLE watcher. Updates are sent to the notify channel.
func NewIdleWatcher(notify chan<- IdleUpdate) *IdleWatcher {
	return &IdleWatcher{
		watchers: make(map[string]*accountIdle),
		notify:   notify,
	}
}

// Watch starts (or restarts) an IDLE connection for the given account and folder.
func (w *IdleWatcher) Watch(account *config.Account, folder string) {
	// Skip silently rather than spinning the reconnect loop forever.
	if !supportsIdle(account) {
		return
	}
	// Keep a private copy: callers pass &cfg.Accounts[i], and the UI edits
	// that slice in place (deleting an account shifts it), which would
	// silently re-point this watcher at another account.
	acct := *account

	w.mu.Lock()
	defer w.mu.Unlock()

	// Stop existing watcher for this account if any
	if existing, ok := w.watchers[acct.ID]; ok {
		close(existing.stop)
		delete(w.watchers, acct.ID)
		// Let old connection tear down in the background
	}

	a := &accountIdle{
		account: &acct,
		folder:  folder,
		notify:  w.notify,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		moved:   make(chan struct{}, 1),
	}
	w.watchers[acct.ID] = a
	w.wg.Go(func() {
		a.run()
	})
}

// WatchAll watches folder on each of accounts and on no other account; see
// WatchFolders.
func (w *IdleWatcher) WatchAll(accounts []config.Account, folder string) {
	folders := make(map[string]string, len(accounts))
	for i := range accounts {
		folders[accounts[i].ID] = folder
	}
	w.WatchFolders(accounts, folders)
}

// WatchFolders watches the folder that folders has for the ID of each of
// accounts, and nothing else. A working connection is kept if its account has
// not changed, and moves to another folder without a new login. One that
// failed starts over at once, as the reason may be gone (a password that was
// fixed, a keyring that was unlocked).
func (w *IdleWatcher) WatchFolders(accounts []config.Account, folders map[string]string) {
	wanted := make(map[string]bool, len(accounts))
	for i := range accounts {
		acct := &accounts[i]
		folder := folders[acct.ID]
		if folder == "" || !supportsIdle(acct) {
			continue
		}
		wanted[acct.ID] = true
		w.mu.Lock()
		current := w.watchers[acct.ID]
		w.mu.Unlock()
		if current != nil && current.canKeep(acct) {
			current.moveTo(folder)
		} else {
			w.Watch(acct, folder)
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	for id, a := range w.watchers {
		if !wanted[id] {
			close(a.stop)
			delete(w.watchers, id)
		}
	}
}

// supportsIdle reports whether the account has IDLE. It is an IMAP-only
// concept: other backends (maildir, etc.) have no remote socket to keep open.
func supportsIdle(account *config.Account) bool {
	return account != nil && (account.Protocol == "" || account.Protocol == "imap")
}

// Stop stops the IDLE watcher for a specific account.
func (w *IdleWatcher) Stop(accountID string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if a, ok := w.watchers[accountID]; ok {
		close(a.stop)
		delete(w.watchers, accountID)
		// Let old connection tear down in the background
	}
}

// StopAll stops all IDLE watchers.
func (w *IdleWatcher) StopAll() {
	w.mu.Lock()
	defer w.mu.Unlock()

	for id, a := range w.watchers {
		close(a.stop)
		delete(w.watchers, id)
	}
}

// StopAllAndWait stops all IDLE watchers and waits for them to finish.
func (w *IdleWatcher) StopAllAndWait() {
	w.mu.Lock()
	pending := make([]chan struct{}, 0, len(w.watchers))
	for id, a := range w.watchers {
		close(a.stop)
		pending = append(pending, a.done)
		delete(w.watchers, id)
	}
	w.mu.Unlock()

	for _, done := range pending {
		<-done
	}
	w.wg.Wait()
}

// StopAllAndWaitTimeout stops all IDLE watchers and waits for them to finish up to d.
func (w *IdleWatcher) StopAllAndWaitTimeout(d time.Duration) error {
	w.mu.Lock()
	for id, a := range w.watchers {
		close(a.stop)
		delete(w.watchers, id)
	}
	w.mu.Unlock()

	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-time.After(d):
		return ErrStopTimeout
	}
}

// canKeep reports whether a new watcher for account would do no better than
// this one.
func (a *accountIdle) canKeep(account *config.Account) bool {
	running, wanted := *a.account, *account
	running.SC, wanted.SC = nil, nil // the TLS session cache is new on each load
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.failed && running == wanted
}

// moveTo makes the connection watch folder from now on.
func (a *accountIdle) moveTo(folder string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.folder == folder {
		return
	}
	a.folder = folder
	a.exists, a.uidNext, a.uidValidity = 0, 0, 0
	select {
	case a.moved <- struct{}{}:
	default:
	}
}

func (a *accountIdle) setFailed(failed bool) {
	a.mu.Lock()
	a.failed = failed
	a.mu.Unlock()
}

// errLogin marks a login that did not succeed, because the server refused it
// or the connection was lost.
var errLogin = errors.New("authentication error")

// refused reports whether the server turned down the login or the folder, other
// than for a reason it calls temporary. A connection lost while logging in is
// not a refusal.
func refused(err error) bool {
	var refusal *imap.Error
	if !errors.As(err, &refusal) {
		return false
	}
	switch refusal.Code {
	case imap.ResponseCodeUnavailable, imap.ResponseCodeInUse, imap.ResponseCodeLimit, imap.ResponseCodeServerBug:
		return false
	case imap.ResponseCodeNonExistent, imap.ResponseCodeNoPerm:
		return true
	default:
		return errors.Is(err, errLogin)
	}
}

func (a *accountIdle) run() {
	defer close(a.done)

	initialBackoff := idleInitialBackoff
	maxBackoff := 2 * time.Minute
	backoff := initialBackoff

	for {
		start := time.Now()
		err := a.idleOnce()
		if err == nil {
			// Clean exit (stop was closed)
			return
		}

		// Reset backoff if we had a successful IDLE session (ran for
		// longer than the current backoff period without error).
		if time.Since(start) > backoff {
			backoff = initialBackoff
		}

		// Check if we were told to stop
		select {
		case <-a.stop:
			return
		default:
		}

		// Never give up, not even on a refused login: servers also refuse
		// logins for a while, and nothing else would watch the account again.
		a.setFailed(true)
		wait := backoff
		if refused(err) {
			wait = idleRefusedBackoff
		}
		log.Printf("IDLE error for account %s: %v (reconnecting in %v)", a.account.Email, err, wait)

		// Wait with backoff before reconnecting
		select {
		case <-a.stop:
			return
		case <-time.After(wait):
		}

		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// idleOnce watches the mailbox over one connection until an error or stop.
// Returns nil only if stopped.
func (a *accountIdle) idleOnce() error {
	// Capacity 1 coalesces bursts: every wake-up is just "new mail".
	newMail := make(chan struct{}, 1)
	wake := func() {
		select {
		case newMail <- struct{}{}:
		default:
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), idleSetupTimeout)
	defer cancel()
	go func() {
		select {
		case <-a.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	c, err := connectContext(ctx, a.account, &imapclient.UnilateralDataHandler{
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data.NumMessages == nil {
				return
			}
			if a.setExists(*data.NumMessages) {
				wake()
			}
		},
		// go-imap lowers its own message count on EXPUNGE without calling
		// the Mailbox handler, so track deletions here; otherwise the next
		// arrivals would look like they were already counted.
		Expunge: func(uint32) {
			a.mu.Lock()
			if a.exists > 0 {
				a.exists--
			}
			a.mu.Unlock()
		},
	})
	if err != nil {
		return err
	}
	defer c.Close() //nolint:errcheck

	// Every round selects the mailbox anew. That finds mail the server did not
	// announce, such as after it ended IDLE by itself, and is how to watch a
	// server without IDLE.
	for first := true; ; first = false {
		a.mu.Lock()
		folder := a.folder
		a.mu.Unlock()
		guard := time.AfterFunc(idleSetupTimeout, func() { c.Close() }) //nolint:errcheck,gosec
		selectData, err := c.Select(folder, nil).Wait()
		if err != nil {
			guard.Stop()
			return err
		}
		if a.resync(selectData.NumMessages, uint32(selectData.UIDNext), selectData.UIDValidity) {
			wake()
		}
		// Report it before IDLE starts: if that fails, the next connection
		// takes the mail for known.
		select {
		case <-newMail:
			if !a.report(folder) {
				guard.Stop()
				return nil
			}
		default:
		}

		var idleCmd *imapclient.IdleCommand
		round := idlePollInterval
		if c.Caps().Has(imap.CapIdle) {
			round = idleRoundLength
			if idleCmd, err = c.Idle(); err != nil {
				guard.Stop()
				return err
			}
		}
		guard.Stop()
		a.setFailed(false)
		if first {
			log.Printf("IDLE watching %s of %s", folder, a.account.Email)
		}

		if !a.wait(c, folder, newMail, round) {
			return nil
		}
		if idleCmd != nil {
			guard.Reset(idleSetupTimeout)
			err := idleCmd.Close()
			if err == nil {
				err = idleCmd.Wait()
			}
			guard.Stop()
			if err != nil {
				return err
			}
		}
	}
}

// wait reports new mail in folder until the round is over, another folder is
// to be watched or the connection is lost. It returns false if the watcher was
// stopped.
func (a *accountIdle) wait(c *imapclient.Client, folder string, newMail <-chan struct{}, round time.Duration) bool {
	timer := time.NewTimer(round)
	defer timer.Stop()
	for {
		select {
		case <-a.stop:
			return false
		case <-newMail:
			if !a.report(folder) {
				return false
			}
		case <-a.moved:
			return true
		case <-timer.C:
			return true
		case <-c.Closed():
			return true
		}
	}
}

// report tells about new mail in folder. It returns false if the watcher was
// stopped.
func (a *accountIdle) report(folder string) bool {
	select {
	case a.notify <- IdleUpdate{AccountID: a.account.ID, FolderName: folder}:
		return true
	case <-a.stop:
		return false
	}
}

// setExists records an EXISTS count and reports whether it exceeds the
// tracked one. UIDNEXT is advanced by the same amount: it is not resent
// during IDLE, and UIDs grow by at least one per message, so the estimate
// never exceeds the server's value and a reconnect does not miss mail.
func (a *accountIdle) setExists(n uint32) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	grew := n > a.exists
	if grew && a.uidNext != 0 {
		a.uidNext += n - a.exists
	}
	a.exists = n
	return grew
}

// resync adopts a fresh SELECT's counters and reports whether UIDNEXT moved
// past the previous session's, meaning mail arrived while disconnected.
func (a *accountIdle) resync(exists, uidNext, uidValidity uint32) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	grew := a.uidNext != 0 && uidValidity == a.uidValidity && uidNext > a.uidNext
	a.uidValidity = uidValidity
	a.exists = exists
	a.uidNext = uidNext
	return grew
}
