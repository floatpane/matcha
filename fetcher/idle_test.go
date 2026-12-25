package fetcher

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
)

func TestIdleWatcher_StopAllAndWait_TracksReplacedGoroutines(t *testing.T) {
	w := NewIdleWatcher(make(chan IdleUpdate))
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	var exits atomic.Int64

	w.wg.Go(func() {
		defer close(doneCh)
		<-stopCh
		exits.Add(1)
	})

	w.watchers["acct"] = &accountIdle{
		account: &config.Account{ID: "acct"},
		stop:    stopCh,
		done:    doneCh,
	}

	if err := w.StopAllAndWaitTimeout(time.Second); err != nil {
		t.Fatalf("StopAllAndWaitTimeout returned error: %v", err)
	}
	if got := exits.Load(); got != 1 {
		t.Fatalf("expected synthetic watcher to exit once, got %d", got)
	}
}

func TestIdleWatcher_StopAllAndWaitTimeout_ReturnsOnSlowExit(t *testing.T) {
	w := NewIdleWatcher(make(chan IdleUpdate))
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan struct{})

	w.wg.Go(func() {
		defer close(doneCh)
		defer close(exited)
		<-release
	})

	w.watchers["acct"] = &accountIdle{
		account: &config.Account{ID: "acct"},
		stop:    stopCh,
		done:    doneCh,
	}

	err := w.StopAllAndWaitTimeout(50 * time.Millisecond)
	if !errors.Is(err, ErrStopTimeout) {
		t.Fatalf("expected ErrStopTimeout, got %v", err)
	}

	close(release)
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("synthetic watcher did not exit during cleanup")
	}
}

const idleTestTimeout = 3 * time.Second

func startIdleTestWatcher(t *testing.T, s *fakeIdleServer, account *config.Account) (*IdleWatcher, <-chan IdleUpdate) {
	t.Helper()
	prev := idleInitialBackoff
	idleInitialBackoff = 20 * time.Millisecond
	updates := make(chan IdleUpdate, 8)
	w := NewIdleWatcher(updates)
	t.Cleanup(func() {
		w.StopAllAndWait()
		idleInitialBackoff = prev
	})
	w.Watch(account, "INBOX")
	waitIdling(t, s)
	return w, updates
}

func waitIdling(t *testing.T, s *fakeIdleServer) {
	t.Helper()
	select {
	case <-s.idling:
	case <-time.After(idleTestTimeout):
		t.Fatal("watcher never entered IDLE")
	}
}

func expectIdleUpdate(t *testing.T, updates <-chan IdleUpdate) {
	t.Helper()
	select {
	case u := <-updates:
		if u.AccountID != "test-account" || u.FolderName != "INBOX" {
			t.Fatalf("unexpected update %+v", u)
		}
	case <-time.After(idleTestTimeout):
		t.Fatal("expected an IdleUpdate, got none")
	}
}

func expectNoIdleUpdate(t *testing.T, updates <-chan IdleUpdate) {
	t.Helper()
	select {
	case u := <-updates:
		t.Fatalf("unexpected IdleUpdate %+v", u)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestIdleWatcher_ExpungeThenArrival: after a deletion the next EXISTS is new
// mail even though its count does not exceed the pre-deletion count.
func TestIdleWatcher_ExpungeThenArrival(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	_, updates := startIdleTestWatcher(t, s, account)

	s.push("* 3 EXPUNGE")
	expectNoIdleUpdate(t, updates)

	s.push("* 3 EXISTS")
	expectIdleUpdate(t, updates)
	expectNoIdleUpdate(t, updates)
}

// TestIdleWatcher_ReportsMailArrivedWhileDisconnected: a message that lands
// while the watcher reconnects is reported once the new session starts.
func TestIdleWatcher_ReportsMailArrivedWhileDisconnected(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	_, updates := startIdleTestWatcher(t, s, account)

	s.arrive()
	s.dropConn()
	waitIdling(t, s)

	expectIdleUpdate(t, updates)
	expectNoIdleUpdate(t, updates)
}

// TestIdleWatcher_ReconnectWithoutNewMail: mail reported during a session is
// not reported again after a reconnect.
func TestIdleWatcher_ReconnectWithoutNewMail(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	_, updates := startIdleTestWatcher(t, s, account)

	s.arrive()
	s.push("* 4 EXISTS")
	expectIdleUpdate(t, updates)

	s.dropConn()
	waitIdling(t, s)
	expectNoIdleUpdate(t, updates)
}

// TestIdleWatcher_FreshWatchDoesNotReport: starting a watcher, or restarting
// one (as on a folder switch), is not new mail.
func TestIdleWatcher_FreshWatchDoesNotReport(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	w, updates := startIdleTestWatcher(t, s, account)
	expectNoIdleUpdate(t, updates)

	w.StopAllAndWait()
	s.arrive()
	w.Watch(account, "INBOX")
	waitIdling(t, s)
	expectNoIdleUpdate(t, updates)
}

// TestIdleWatcher_KeepsTryingAfterFailedLogins: the watcher used to stop for
// good on the first failed login, so new mail was no longer reported until a
// restart.
func TestIdleWatcher_KeepsTryingAfterFailedLogins(t *testing.T) {
	for name, tc := range map[string]struct {
		reply       string
		wantRefused bool
	}{
		"refused":              {"NO [AUTHENTICATIONFAILED] Invalid credentials", true},
		"refused without code": {"NO LOGIN failed", true},
		"temporary failure":    {"NO [UNAVAILABLE] Temporary authentication failure", false},
		"too many connections": {"NO [LIMIT] Maximum number of connections exceeded", false},
		"connection lost":      {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			s, account := startFakeIdleServer(t, 3, 4)
			s.failLogins = []string{tc.reply}
			other := time.Hour // the delay that must not be used
			prevInitial, prevRefused := idleInitialBackoff, idleRefusedBackoff
			if tc.wantRefused {
				idleInitialBackoff, idleRefusedBackoff = other, 20*time.Millisecond
			} else {
				idleInitialBackoff, idleRefusedBackoff = 20*time.Millisecond, other
			}
			updates := make(chan IdleUpdate, 8)
			w := NewIdleWatcher(updates)
			t.Cleanup(func() {
				w.StopAllAndWait()
				idleInitialBackoff, idleRefusedBackoff = prevInitial, prevRefused
			})

			w.Watch(account, "INBOX")
			waitIdling(t, s)
			s.push("* 4 EXISTS")
			expectIdleUpdate(t, updates)
		})
	}
}

// TestIdleWatcher_WatchAll: reloading the settings connects new, changed and
// failed accounts, drops removed ones and leaves a working connection alone.
func TestIdleWatcher_WatchAll(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	w, _ := startIdleTestWatcher(t, s, account)
	expectConns := func(want int32, why string) {
		t.Helper()
		time.Sleep(100 * time.Millisecond)
		if got := s.conns.Load(); got != want {
			t.Fatalf("%s: %d connections so far, want %d", why, got, want)
		}
	}

	reloaded := *account
	reloaded.SC = &config.SessionCache{}
	w.WatchAll([]config.Account{reloaded}, "INBOX")
	expectConns(1, "unchanged account")

	reloaded.Password = "changed"
	w.WatchAll([]config.Account{reloaded}, "INBOX")
	waitIdling(t, s)
	expectConns(2, "changed password")

	added := reloaded
	added.ID = "added"
	maildir := config.Account{ID: "local", Protocol: "maildir"}
	w.WatchAll([]config.Account{reloaded, added, maildir}, "INBOX")
	waitIdling(t, s)
	expectConns(3, "added account")

	w.WatchAll([]config.Account{added}, "INBOX")
	if len(w.watchers) != 1 || w.watchers["added"] == nil {
		t.Fatalf("watching %v, want only the account left", w.watchers)
	}
	expectConns(3, "removed account")
}

// TestIdleWatcher_MovesToAnotherFolder: following the folder that is open must
// not log in again for each one, nor take its mail for new.
func TestIdleWatcher_MovesToAnotherFolder(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	accounts := []config.Account{*account}
	w, updates := startIdleTestWatcher(t, s, account)
	expect := func(folder string) {
		t.Helper()
		s.push(fmt.Sprintf("* %d EXISTS", s.exists+1))
		select {
		case update := <-updates:
			if update.FolderName != folder {
				t.Fatalf("new mail reported in %q, want %q", update.FolderName, folder)
			}
		case <-time.After(idleTestTimeout):
			t.Fatal("new mail was not reported")
		}
	}

	s.arrive() // the server's next SELECT finds more mail, but in another folder
	w.WatchFolders(accounts, map[string]string{account.ID: "Work"})
	waitIdling(t, s)
	if got := s.selectedFolders(); !slices.Equal(got, []string{"INBOX", "Work"}) {
		t.Fatalf("selected %q, want INBOX, then Work", got)
	}
	expectNoIdleUpdate(t, updates)
	expect("Work")
	if n := s.conns.Load(); n != 1 {
		t.Errorf("connected %d times, want one connection", n)
	}

	w.WatchFolders(accounts, nil)
	if len(w.watchers) != 0 {
		t.Errorf("still watching %v with no folder open", w.watchers)
	}
}

// TestIdleWatcher_WatchAllRetriesFailedAccount: a reload does not wait out the
// long delay after a refused login, as the reload may be what fixed it.
func TestIdleWatcher_WatchAllRetriesFailedAccount(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	s.failLogins = []string{"NO [AUTHENTICATIONFAILED] Invalid credentials"}
	w := NewIdleWatcher(make(chan IdleUpdate, 8))
	t.Cleanup(w.StopAllAndWait)

	w.WatchAll([]config.Account{*account}, "INBOX")
	deadline := time.Now().Add(idleTestTimeout)
	for w.watchers[account.ID].canKeep(account) {
		if time.Now().After(deadline) {
			t.Fatal("the refused login was never noticed")
		}
		time.Sleep(5 * time.Millisecond)
	}

	w.WatchAll([]config.Account{*account}, "INBOX")
	waitIdling(t, s)
}

// shortenIdle makes every wait of the watcher end within a test. It must be
// called before the watcher is created, which it outlives.
func shortenIdle(t *testing.T) {
	t.Helper()
	backoff, setup, round, poll := idleInitialBackoff, idleSetupTimeout, idleRoundLength, idlePollInterval
	idleInitialBackoff, idleSetupTimeout, idleRoundLength, idlePollInterval = 20*time.Millisecond, 300*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() {
		idleInitialBackoff, idleSetupTimeout, idleRoundLength, idlePollInterval = backoff, setup, round, poll
	})
}

// TestIdleWatcher_ServerThatDoesNotAnnounceMail: selecting the mailbox again
// finds the mail, without a new connection.
func TestIdleWatcher_ServerThatDoesNotAnnounceMail(t *testing.T) {
	for name, limit := range map[string]func(*fakeIdleServer){
		"no IDLE":         func(s *fakeIdleServer) { s.noIdle = true },
		"ends IDLE early": func(s *fakeIdleServer) { s.endIdles = true },
	} {
		t.Run(name, func(t *testing.T) {
			shortenIdle(t)
			s, account := startFakeIdleServer(t, 3, 4)
			s.mu.Lock()
			limit(s)
			s.mu.Unlock()
			updates := make(chan IdleUpdate, 8)
			w := NewIdleWatcher(updates)
			t.Cleanup(w.StopAllAndWait)
			w.Watch(account, "INBOX")
			expectNoIdleUpdate(t, updates)

			s.arrive()
			expectIdleUpdate(t, updates)
			expectNoIdleUpdate(t, updates)
			if n := s.conns.Load(); n != 1 {
				t.Errorf("connected %d times, want one connection", n)
			}
		})
	}
}

// TestIdleWatcher_IdleFailsAfterMailWasNoticed: the mail that a reconnect
// found used to be forgotten when IDLE then did not start.
func TestIdleWatcher_IdleFailsAfterMailWasNoticed(t *testing.T) {
	shortenIdle(t)
	s, account := startFakeIdleServer(t, 3, 4)
	_, updates := startIdleTestWatcher(t, s, account)

	s.mu.Lock()
	s.failIdles = 1
	s.mu.Unlock()
	s.arrive()
	s.dropConn()
	expectIdleUpdate(t, updates)
}

// TestIdleWatcher_StalledServer: a server that does not answer is given up
// for a new connection, and never keeps the watcher from stopping.
func TestIdleWatcher_StalledServer(t *testing.T) {
	shortenIdle(t)
	s, account := startFakeIdleServer(t, 3, 4)
	s.mu.Lock()
	s.hangs = 1
	s.mu.Unlock()
	updates := make(chan IdleUpdate, 8)
	w := NewIdleWatcher(updates)
	w.Watch(account, "INBOX")
	waitIdling(t, s)
	if err := w.StopAllAndWaitTimeout(idleTestTimeout); err != nil {
		t.Fatal(err)
	}
}

// TestAccountIdleResync: a reconnect reports mail only when UIDNEXT grew
// within the same UIDVALIDITY; a first session and a recreated folder do not.
func TestAccountIdleResync(t *testing.T) {
	a := &accountIdle{}
	if a.resync(3, 10, 1) {
		t.Error("the first session reported new mail")
	}
	if !a.resync(3, 12, 1) {
		t.Error("a larger UIDNEXT in the same UIDVALIDITY was not reported")
	}
	if a.resync(3, 12, 1) {
		t.Error("an unchanged UIDNEXT was reported")
	}
	if a.resync(3, 20, 2) {
		t.Error("a recreated folder (new UIDVALIDITY) was reported as new mail")
	}
}
