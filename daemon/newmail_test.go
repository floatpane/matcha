package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
)

var testAccount = config.Account{ID: "a", Email: "a@example.com"}

// fakeMail replaces the server and the desktop: syncs return what *inbox
// holds, and notifications go to the returned channel.
func fakeMail(t *testing.T, inbox *[]fetcher.Email, syncErr *error) <-chan daemonrpc.NewMailEvent {
	t.Helper()
	origSync, origSend := syncFolderEmails, sendNotification
	t.Cleanup(func() { syncFolderEmails, sendNotification = origSync, origSend })
	syncFolderEmails = func(*config.Account, string) ([]fetcher.Email, error) {
		if syncErr != nil && *syncErr != nil {
			return nil, *syncErr
		}
		return *inbox, nil
	}
	sent := make(chan daemonrpc.NewMailEvent, 8)
	sendNotification = func(cfg *config.Config, ev daemonrpc.NewMailEvent) {
		if !cfg.DisableNotifications {
			sent <- ev
		}
	}
	return sent
}

func subscribe(t *testing.T, conn *daemonrpc.Conn, folder string) {
	t.Helper()
	params, _ := json.Marshal(daemonrpc.SubscribeParams{AccountID: testAccount.ID, Folder: folder})
	if msg := roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: daemonrpc.MethodSubscribe, Params: params}); msg.Response == nil || msg.Response.Error != nil {
		t.Fatalf("subscribe: %+v", msg)
	}
}

func expectNotification(t *testing.T, sent <-chan daemonrpc.NewMailEvent, want bool) {
	t.Helper()
	wait := 50 * time.Millisecond
	if want {
		wait = 5 * time.Second
	}
	select {
	case ev := <-sent:
		if !want {
			t.Fatalf("unexpected notification %+v", ev)
		}
		if ev.AccountID != "a" || ev.Folder != "INBOX" {
			t.Fatalf("notification %+v", ev)
		}
	case <-time.After(wait):
		if want {
			t.Fatal("no notification for new mail")
		}
	}
}

// TestNewMailIsAnnouncedOnce: the daemon used to stay silent while any app was
// connected, even one showing another folder, so nobody announced the mail.
func TestNewMailIsAnnouncedOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		connected bool
		shows     string
		disabled  bool
		byDaemon  bool
		byApp     bool
	}{
		"no app":                   {byDaemon: true},
		"app in a menu":            {connected: true, byDaemon: true},
		"app shows another folder": {connected: true, shows: "Work", byDaemon: true},
		"app shows the folder":     {connected: true, shows: "INBOX", byApp: true},
		"notifications disabled":   {disabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			inbox := []fetcher.Email{{UID: 1, MessageID: "one", AccountID: "a"}}
			sent := fakeMail(t, &inbox, nil)
			d := New(&config.Config{Accounts: []config.Account{testAccount}, DisableNotifications: tc.disabled})
			d.syncAllAccounts(context.Background())
			expectNotification(t, sent, false) // the first look at a folder is not news

			var conn *daemonrpc.Conn
			if tc.connected {
				conn = serveDaemon(t, d)
				roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: daemonrpc.MethodPing})
			}
			if tc.shows != "" {
				subscribe(t, conn, tc.shows)
			}

			// The same mail is noticed over IDLE and by the periodic sync.
			inbox = []fetcher.Email{inbox[0], {UID: 2, MessageID: "two", AccountID: "a"}}
			d.fetchAndCache("a", "INBOX")
			expectNotification(t, sent, tc.byDaemon)
			d.syncAllAccounts(context.Background())
			expectNotification(t, sent, false)

			if !tc.byApp {
				return
			}
			announced := 0
			d.broadcastEvent("end", nil)
			for {
				msg, err := conn.ReceiveMessage()
				if err != nil {
					t.Fatal(err)
				}
				if msg.Event.Type == daemonrpc.EventNewMail {
					announced++
				}
				if msg.Event.Type == "end" {
					break
				}
			}
			if announced != 1 {
				t.Fatalf("the app was told %d times, want once", announced)
			}
		})
	}
}

// TestPeriodicSyncAnnouncesNewMail: accounts without IDLE (POP3, JMAP,
// Maildir) only learn about new mail from the periodic sync.
func TestPeriodicSyncAnnouncesNewMail(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var inbox []fetcher.Email
	sent := fakeMail(t, &inbox, nil)
	d := New(&config.Config{Accounts: []config.Account{testAccount}})
	d.syncAllAccounts(context.Background())
	inbox = []fetcher.Email{{UID: 1, AccountID: "a"}}
	d.syncAllAccounts(context.Background())
	expectNotification(t, sent, true)
}

// TestNewMailThatCannotBeFetchedIsAnnounced: IDLE reported it, so it is there.
func TestNewMailThatCannotBeFetchedIsAnnounced(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	err := errors.New("too many connections")
	sent := fakeMail(t, &[]fetcher.Email{}, &err)
	d := New(&config.Config{Accounts: []config.Account{testAccount}})
	d.fetchAndCache("a", "INBOX")
	expectNotification(t, sent, true)
}

// TestBurstOfMailIsSyncedTogether: every arriving email used to open its own
// connection, which can exceed what the server allows.
func TestBurstOfMailIsSyncedTogether(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	inbox := []fetcher.Email{{UID: 1, AccountID: "a"}}
	sent := fakeMail(t, &inbox, nil)
	d := New(&config.Config{Accounts: []config.Account{testAccount}})
	d.syncAllAccounts(context.Background())

	fake := syncFolderEmails
	syncing, proceed := make(chan struct{}, 16), make(chan struct{})
	syncFolderEmails = func(acct *config.Account, folder string) ([]fetcher.Email, error) {
		syncing <- struct{}{}
		<-proceed
		return fake(acct, folder)
	}
	inbox = []fetcher.Email{inbox[0], {UID: 2, AccountID: "a"}, {UID: 3, AccountID: "a"}}
	var arrivals sync.WaitGroup
	returned := make(chan struct{}, 16)
	arrive := func() {
		arrivals.Go(func() {
			d.fetchAndCache("a", "INBOX")
			returned <- struct{}{}
		})
	}
	arrive()
	<-syncing
	for range 8 {
		arrive()
	}
	// While the first sync runs, one waits behind it and the others leave.
	for range 7 {
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal("more than one sync waits for its turn")
		}
	}
	close(proceed)
	arrivals.Wait()
	if n := 1 + len(syncing); n != 2 {
		t.Fatalf("%d syncs for 9 emails that arrived together, want 2", n)
	}
	expectNotification(t, sent, true)
	expectNotification(t, sent, false)
}

// TestGoneClientDoesNotSilenceNotifications: a client that left while its
// subscription was handled used to stay subscribed for good.
func TestGoneClientDoesNotSilenceNotifications(t *testing.T) {
	d := New(&config.Config{Accounts: []config.Account{testAccount}})
	params, _ := json.Marshal(daemonrpc.SubscribeParams{AccountID: "a", Folder: "INBOX"})
	client, server := net.Pipe()
	defer client.Close()
	gone := daemonrpc.NewConn(server)
	if _, err := d.handleSubscribe(context.Background(), gone, params); err != nil {
		t.Fatal(err)
	}
	if d.hasSubscriber("a", "INBOX") || len(d.subscriptions) != 0 {
		t.Fatalf("a client that is not connected is still subscribed: %v", d.subscriptions)
	}
}

func TestSyncFolderCountsOnlyMailThatArrived(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	old := config.CachedEmail{UID: 1, MessageID: "old", AccountID: "a"}
	other := config.CachedEmail{UID: 9, MessageID: "other", AccountID: "b"}
	if err := config.SaveFolderEmailCache("INBOX", []config.CachedEmail{old, other}); err != nil {
		t.Fatal(err)
	}
	var inbox []fetcher.Email
	fakeMail(t, &inbox, nil)
	d := New(&config.Config{})

	mail := func(uid uint32, id string, read bool) fetcher.Email {
		return fetcher.Email{UID: uid, MessageID: id, IsRead: read, AccountID: "a"}
	}
	for _, step := range []struct {
		name    string
		inbox   []fetcher.Email
		arrived int
	}{
		{"arrived while the daemon was not running", []fetcher.Email{mail(1, "old", false), mail(2, "two", false)}, 1},
		{"nothing new", []fetcher.Email{mail(1, "old", false), mail(2, "two", false)}, 0},
		{"already read elsewhere", []fetcher.Email{mail(1, "old", false), mail(2, "two", false), mail(3, "three", true)}, 0},
		{"moved away", []fetcher.Email{mail(2, "two", false)}, 0},
		{"moved back under a new UID", []fetcher.Email{mail(2, "two", false), mail(4, "old", false)}, 0},
		{"left out before", []fetcher.Email{mail(2, "two", false), mail(3, "for an alias", false), mail(4, "old", false)}, 0},
		{"no Message-ID", []fetcher.Email{mail(2, "two", false), mail(5, "", false), mail(6, "", false)}, 2},
		{"renumbered by the server", []fetcher.Email{mail(1, "two", false), mail(2, "old", false)}, 0},
		{"arrived after that", []fetcher.Email{mail(1, "two", false), mail(2, "old", false), mail(3, "new", false)}, 1},
	} {
		inbox = step.inbox
		// The app writes the cache too; what it leaves out is not news.
		if err := config.SaveFolderEmailCache("INBOX", []config.CachedEmail{old, other}); err != nil {
			t.Fatal(err)
		}
		total, arrived, err := d.syncFolder(&testAccount, "INBOX")
		if err != nil || total != len(step.inbox) || len(arrived) != step.arrived {
			t.Errorf("%s: %+v of %d emails arrived (%v), want %d of %d", step.name, arrived, total, err, step.arrived, len(step.inbox))
		}
	}
}

// The UIDs of other protocols say nothing about when an email arrived.
func TestSyncFolderCountsNewMailWithoutOrderedUIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	mail := []fetcher.Email{{UID: 9, MessageID: "old", AccountID: "a"}, {UID: 3, MessageID: "new", AccountID: "a"}}
	var inbox []fetcher.Email
	fakeMail(t, &inbox, nil)
	d := New(&config.Config{})
	account := config.Account{ID: "a", Protocol: "jmap"}
	for i, want := range []int{0, 1} {
		inbox = mail[:i+1]
		if _, arrived, err := d.syncFolder(&account, "INBOX"); err != nil || len(arrived) != want {
			t.Errorf("sync %d: %d emails arrived (%v), want %d", i+1, len(arrived), err, want)
		}
	}
}

// The first email in a folder that was empty is news, in one that Matcha has
// never synced it is not.
func TestSyncFolderAnnouncesTheFirstEmail(t *testing.T) {
	for name, synced := range map[string]bool{"empty before": true, "never synced": false} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			want := 0
			if synced {
				want = 1
				if err := config.SaveFolderSyncState("Work", "a", config.FolderSyncState{UIDValidity: 1}); err != nil {
					t.Fatal(err)
				}
			}
			mail := []fetcher.Email{{UID: 1, MessageID: "first", AccountID: "a"}}
			fakeMail(t, &mail, nil)
			if _, arrived, err := New(&config.Config{}).syncFolder(&testAccount, "Work"); err != nil || len(arrived) != want {
				t.Errorf("%d emails arrived (%v), want %d", len(arrived), err, want)
			}
		})
	}
}
