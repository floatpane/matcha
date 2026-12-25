package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

// mailOf is an email of account, the newer the higher its UID.
func mailOf(account string, uid uint32, read bool) fetcher.Email {
	return fetcher.Email{UID: uid, AccountID: account, IsRead: read, Date: time.Date(2026, 1, int(uid), 0, 0, 0, 0, time.UTC)}
}

// newDaemonModel shows the INBOX of the accounts a and b, with the unread emails
// a1 and b2, and is connected to a daemon.
func newDaemonModel(t *testing.T) (*Model, *fakeService) {
	t.Helper()
	useFreshHome(t)
	useFetchRecorder(t)
	m := newFetchTestModel(t)
	m.config = &config.Config{Accounts: []config.Account{{ID: "a"}, {ID: "b"}}}
	fake := newFakeService(true)
	m.service = fake
	m.updateSubordinates()
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("b", 2, false), mailOf("a", 1, false)}})
	return m, fake
}

// daemonSynced lets the daemon cache a list of ev's folder and tell the app.
func daemonSynced(t *testing.T, m *Model, fake *fakeService, ev daemonrpc.SyncCompleteEvent, cached ...fetcher.Email) tea.Cmd {
	t.Helper()
	emailstore.SaveFolderEmailsToCache(ev.Folder, cached)
	fake.mu.Lock()
	fake.events = make(chan *daemonrpc.Event, 1) // a listener of the last event still has the other one
	fake.mu.Unlock()
	fake.events <- daemonEvent(t, daemonrpc.EventSyncComplete, ev)
	_, cmd := m.Update(listenForServiceEvents(m.service)())
	return cmd
}

// names returns the account and UID of each email, and whether it is read.
func names(emails []fetcher.Email) []string {
	names := make([]string, len(emails))
	for i, e := range emails {
		names[i] = fmt.Sprintf("%s%d", e.AccountID, e.UID)
		if e.IsRead {
			names[i] += " read"
		}
	}
	return names
}

func requireInbox(t *testing.T, m *Model, when string, want ...string) {
	t.Helper()
	var shown []fetcher.Email
	for e := m.folderInbox.GetInbox().GetEmailAtIndex(0); e != nil; e = m.folderInbox.GetInbox().GetEmailAtIndex(len(shown)) {
		shown = append(shown, *e)
	}
	if got := names(shown); !slices.Equal(got, want) {
		t.Fatalf("%s INBOX shows %q, want %q", when, got, want)
	}
}

// TestSyncedFolderIsNotFetchedAgain: the app used to fetch every folder from the
// mail server that the daemon had just synced.
func TestSyncedFolderIsNotFetchedAgain(t *testing.T) {
	m, fake := newDaemonModel(t)
	cmd := daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 2},
		mailOf("a", 3, false), mailOf("a", 1, true), mailOf("b", 9, false))
	if n := started(cmd); n != 0 {
		t.Errorf("%d fetches from the mail server after the daemon's sync, want none", n)
	}
	requireInbox(t, m, "after the sync of a,", "a3", "b2", "a1 read")
}

func TestSyncedFolderIsFetchedIfTheCacheCannotTell(t *testing.T) {
	for name, ev := range map[string]daemonrpc.SyncCompleteEvent{
		"the daemon could not write it": {AccountID: "a", Folder: "INBOX", EmailCount: 2},
		"events were lost":              {Folder: "INBOX"},
	} {
		t.Run(name, func(t *testing.T) {
			m, fake := newDaemonModel(t)
			if n := started(daemonSynced(t, m, fake, ev, mailOf("a", 1, true))); n != 1 {
				t.Errorf("%d fetches from the mail server, want 1", n)
			}
			requireInbox(t, m, "until the fetch lands,", "b2", "a1")
		})
	}
}

// A fetch that began before the daemon's sync would replace its list with an
// older one.
func TestSyncDuringAFetchIsFollowedByAnother(t *testing.T) {
	m, fake := newDaemonModel(t)
	started(m.fetchFolder("INBOX"))
	ev := daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 1}
	if n := started(daemonSynced(t, m, fake, ev, mailOf("a", 3, false))); n != 0 {
		t.Fatalf("%d fetches next to the running one", n)
	}
	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("a", 1, false)}}); started(cmd) != 1 {
		t.Fatal("the fetch was not followed by another")
	}
}

func TestSyncOfARemovedAccountDoesNotBringItsMailBack(t *testing.T) {
	m, fake := newDaemonModel(t)
	m.config.Accounts = m.config.Accounts[1:]
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("b", 2, false)}})
	daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 1}, mailOf("a", 1, false))
	requireInbox(t, m, "after a sync of a,", "b2")
}

// A folder with a list in memory opens without being fetched, so the list of one
// account must not become that of a folder that was not opened yet.
func TestSyncOfAFolderThatIsNotShownIsIgnored(t *testing.T) {
	m, fake := newDaemonModel(t)
	if n := started(daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "Work", EmailCount: 1}, mailOf("a", 1, false))); n != 0 {
		t.Errorf("%d fetches from the mail server, want none", n)
	}
	if _, listed := m.store.FolderEmails["Work"]; listed {
		t.Error("the folder counts as opened")
	}
}

func TestSyncWithoutNewsLeavesTheListAlone(t *testing.T) {
	m, fake := newDaemonModel(t)
	before := &m.store.FolderEmails["INBOX"][0]
	daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 1}, mailOf("a", 1, false))
	if before != &m.store.FolderEmails["INBOX"][0] {
		t.Error("the list was built again though nothing in it had changed")
	}
}

// TestSyncOfAnotherAccountDoesNotRetryARemoval: it says nothing about whether
// the server of this one can be reached again.
func TestSyncOfAnotherAccountDoesNotRetryARemoval(t *testing.T) {
	m, fake := newDaemonModel(t)
	svc := &actionService{Service: fake, err: errOffline}
	m.service = svc
	m.updateSubordinates()
	m.Update(tui.DeleteEmailMsg{UID: 2, AccountID: "b", Folder: "INBOX"})
	finishAction(t, m)
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("a", 1, false)}, Errors: map[string]error{"b": errOffline}})

	for i, account := range []string{"a", "b"} {
		runBatch(daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: account, Folder: "INBOX", EmailCount: 1},
			mailOf("a", 1, false), mailOf("b", 2, false)))
		if len(svc.calls) != 1+i {
			t.Fatalf("after the sync of %s the removal in b was tried %d times, want %d", account, len(svc.calls), 1+i)
		}
		requireInbox(t, m, "while the removal waits,", "a1")
	}
}

// TestMailThatCameBackIsShownAfterASync: once the daemon's list is without a
// removed email the server has caught up, and what the next ones hold is shown.
func TestMailThatCameBackIsShownAfterASync(t *testing.T) {
	m, fake := newDaemonModel(t)
	m.service = &actionService{Service: fake}
	m.updateSubordinates()
	m.Update(tui.DeleteEmailMsg{UID: 1, AccountID: "a", Folder: "INBOX"})
	finishAction(t, m)
	for done := time.Now(); !time.Now().After(done); { // some clocks are coarse
		time.Sleep(time.Millisecond)
	}
	daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"}, mailOf("b", 2, false))
	requireInbox(t, m, "after the removal,", "b2")
	daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 1}, mailOf("a", 1, false), mailOf("b", 2, false))
	requireInbox(t, m, "after it was moved back,", "b2", "a1")
}

// TestEmailReadDuringASyncStaysRead: a list made before the mail server knew
// used to show it unread again, and the app saved that.
func TestEmailReadDuringASyncStaysRead(t *testing.T) {
	m, fake := newDaemonModel(t)
	started(m.fetchFolder("INBOX"))
	m.markEmailReadAndQueue("a", 1, "INBOX", false)
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("b", 2, false), mailOf("a", 1, false)}})
	requireInbox(t, m, "after the fetch,", "b2", "a1 read")
	daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 2}, mailOf("a", 3, false), mailOf("a", 1, false))
	requireInbox(t, m, "after the daemon's sync,", "a3", "b2", "a1 read")
}

// TestAppLeavesTheCachedListAlone: it used to save its own list over the one the
// daemon had synced since. What was read on the phone was unread again then, up
// to a day long, as the syncs ask only for changes.
func TestAppLeavesTheCachedListAlone(t *testing.T) {
	synced := []fetcher.Email{mailOf("a", 3, false), mailOf("b", 2, true), mailOf("a", 1, true)}
	remove := func(m *Model) { m.Update(tui.DeleteEmailMsg{UID: 2, AccountID: "b", Folder: "INBOX"}) }
	for name, act := range map[string]func(*Model){
		"opening an email": func(m *Model) { m.markEmailReadAndQueue("a", 1, "INBOX", false) },
		"removing one":     remove,
		"undoing it": func(m *Model) {
			remove(m)
			typeText(m, "u")
			requireInbox(t, m, "after the undo,", "b2", "a1")
		},
		"loading a page": func(m *Model) {
			m.Update(tui.FolderEmailsAppendedMsg{FolderName: "INBOX", AccountID: "a", Emails: []fetcher.Email{mailOf("a", 1, false)}})
		},
		"fetching the folder": func(m *Model) {
			m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("b", 2, false)}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := newDaemonModel(t)
			emailstore.SaveFolderEmailsToCache("INBOX", synced)
			act(m)
			emailstore.WaitForBackgroundWrites()
			if got := names(emailstore.LoadFolderEmailsFromCache("INBOX")); !slices.Equal(got, names(synced)) {
				t.Errorf("the cached list is now %q", got)
			}
		})
	}
}

// TestMailOfALostFolderIsNotShown: an account that no longer has a folder is not
// synced there, so its emails stay in the list that is cached for all accounts.
func TestMailOfALostFolderIsNotShown(t *testing.T) {
	m, _ := newDaemonModel(t)
	for account, folders := range map[string][]string{"a": {"INBOX", "Work"}, "b": {"INBOX"}} {
		if err := config.SaveAccountFolders(account, folders, nil); err != nil {
			t.Fatal(err)
		}
	}
	for folder, want := range map[string]int{"Work": 1, "INBOX": 2} {
		emailstore.SaveFolderEmailsToCache(folder, []fetcher.Email{mailOf("a", 1, false), mailOf("b", 1, false)})
		if got := m.loadCachedFolder(folder); len(got) != want {
			t.Errorf("%s opens with %+v, want %d emails", folder, got, want)
		}
	}
}
