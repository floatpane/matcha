package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
)

// An app that was suspended does not read. The daemon used to wait for it once
// the connection was full, and with it all syncs and other apps.
func TestClientThatDoesNotReadIsDropped(t *testing.T) {
	previous := clientWriteTimeout
	clientWriteTimeout = 100 * time.Millisecond
	t.Cleanup(func() { clientWriteTimeout = previous })
	d := New(&config.Config{Accounts: []config.Account{testAccount}})
	subscribe(t, serveDaemon(t, d), "INBOX")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 { // more than any socket buffer holds
			d.broadcastToSubscribers(testAccount.ID, "INBOX", daemonrpc.EventSyncError, daemonrpc.SyncErrorEvent{Error: strings.Repeat("x", 64<<10)})
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon waits for a client that does not read")
	}
	for deadline := time.Now().Add(5 * time.Second); len(d.server.Clients()) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the client is still connected")
		}
	}
}

func TestHangingAccountDoesNotHoldUpTheOthers(t *testing.T) {
	previous := syncFolderEmails
	t.Cleanup(func() { syncFolderEmails = previous })
	otherSynced := make(chan struct{})
	syncFolderEmails = func(acct *config.Account, _ string) ([]fetcher.Email, error) {
		if acct.ID == "works" {
			close(otherSynced)
			return nil, nil
		}
		select {
		case <-otherSynced:
		case <-time.After(10 * time.Second):
			t.Error("the other account waits for the one that hangs")
		}
		return nil, nil
	}
	d := New(&config.Config{Accounts: []config.Account{{ID: "hangs"}, {ID: "works"}}})
	d.syncAllAccounts(t.Context())
}
