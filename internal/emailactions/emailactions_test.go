package emailactions

import (
	"maps"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

type fakeFolderInbox struct {
	emails      []fetcher.Email
	accounts    []config.Account
	unread      map[string]int
	folders     []string
	decremented []string
	incremented []string
	current     string // folder shown; defaults to INBOX
}

func (f *fakeFolderInbox) GetCurrentFolder() string {
	if f.current == "" {
		return emailstore.FolderInbox
	}
	return f.current
}

func (f *fakeFolderInbox) SetEmails(emails []fetcher.Email, accounts []config.Account) {
	f.emails = emails
	f.accounts = accounts
}

func (f *fakeFolderInbox) RemoveEmails(string, []uint32, string) {}

func (f *fakeFolderInbox) RestoreHits([]uint32, string) {}

func (f *fakeFolderInbox) IncrementUnreadCount(folder string) {
	f.incremented = append(f.incremented, folder)
	f.unread[folder]++
}

func (f *fakeFolderInbox) DecrementUnreadCount(folder string) {
	f.decremented = append(f.decremented, folder)
	f.unread[folder]--
}

func (f *fakeFolderInbox) GetFolders() []string {
	return f.folders
}

func (f *fakeFolderInbox) GetUnreadCountsCopy() map[string]int {
	cp := make(map[string]int, len(f.unread))
	maps.Copy(cp, f.unread)
	return cp
}

func newCounterManager(emails []fetcher.Email, unread int) (*Manager, *fakeFolderInbox) {
	accountID := "acct-a"
	cfg := &config.Config{
		Accounts: []config.Account{{ID: accountID, Email: "a@example.com"}},
	}
	store := emailstore.NewStore()
	store.FolderEmails[emailstore.FolderInbox] = emails
	store.Emails = emails
	store.EmailsByAcct[accountID] = emails

	fake := &fakeFolderInbox{
		unread:  map[string]int{emailstore.FolderInbox: unread},
		folders: []string{emailstore.FolderInbox},
	}
	mgr := NewManager(Dependencies{Config: cfg}, store, fake)
	return mgr, fake
}

func TestDeleteUnreadEmailUpdatesFolderCounter(t *testing.T) {
	emails := []fetcher.Email{{UID: 42, AccountID: "acct-a", IsRead: false}}
	mgr, fake := newCounterManager(emails, 1)

	mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 42, AccountID: "acct-a", Mailbox: emailstore.FolderInbox}, emailstore.FolderInbox)

	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 0 {
		t.Fatalf("after deleting an unread email, folder unread count = %d, want 0", got)
	}
}

func TestArchiveUnreadEmailUpdatesFolderCounter(t *testing.T) {
	emails := []fetcher.Email{{UID: 7, AccountID: "acct-a", IsRead: false}}
	mgr, fake := newCounterManager(emails, 1)

	mgr.HandleArchiveEmailMsg(tui.ArchiveEmailMsg{UID: 7, AccountID: "acct-a", Mailbox: emailstore.FolderInbox}, emailstore.FolderInbox)

	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 0 {
		t.Fatalf("after archiving an unread email, folder unread count = %d, want 0", got)
	}
}

func TestBatchDeleteUnreadEmailsUpdatesFolderCounter(t *testing.T) {
	emails := []fetcher.Email{
		{UID: 1, AccountID: "acct-a", IsRead: false},
		{UID: 2, AccountID: "acct-a", IsRead: false},
		{UID: 3, AccountID: "acct-a", IsRead: true},
	}
	mgr, fake := newCounterManager(emails, 2)

	mgr.HandleBatchDeleteEmailsMsg(tui.BatchDeleteEmailsMsg{UIDs: []uint32{1, 2, 3}, AccountID: "acct-a", Mailbox: emailstore.FolderInbox}, emailstore.FolderInbox)

	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 0 {
		t.Fatalf("after batch-deleting two unread emails, folder unread count = %d, want 0", got)
	}
}

func TestDeleteReadEmailLeavesFolderCounter(t *testing.T) {
	emails := []fetcher.Email{
		{UID: 10, AccountID: "acct-a", IsRead: true},
		{UID: 11, AccountID: "acct-a", IsRead: false},
	}
	mgr, fake := newCounterManager(emails, 1)

	mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 10, AccountID: "acct-a", Mailbox: emailstore.FolderInbox}, emailstore.FolderInbox)

	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 1 {
		t.Fatalf("after deleting a read email, folder unread count = %d, want 1", got)
	}
}

func TestUndoDeleteRestoresFolderCounter(t *testing.T) {
	emails := []fetcher.Email{{UID: 99, AccountID: "acct-a", IsRead: false}}
	mgr, fake := newCounterManager(emails, 1)

	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 99, AccountID: "acct-a", Mailbox: emailstore.FolderInbox}, emailstore.FolderInbox)
	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 0 {
		t.Fatalf("after delete, folder unread count = %d, want 0", got)
	}

	mgr.StartActionGracePeriod(pa, "")
	mgr.RestorePendingAction()
	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 1 {
		t.Fatalf("after undo, folder unread count = %d, want 1", got)
	}
}

// TestUndoOfAMoveLeavesTheFolderCounter: a move does not count unread emails
// off its folder, so its undo must not count them back on.
func TestUndoOfAMoveLeavesTheFolderCounter(t *testing.T) {
	deltas := stubUnreadCache(t)
	mgr, fake := newCounterManager([]fetcher.Email{{UID: 99, AccountID: "acct-a", IsRead: false}}, 1)

	pa, notice := mgr.HandleMoveEmailMsg(tui.MoveEmailToFolderMsg{UID: 99, AccountID: "acct-a", DestFolder: "Archive"}, emailstore.FolderInbox)
	mgr.StartActionGracePeriod(pa, notice)
	mgr.RestorePendingAction()
	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 1 || len(*deltas) != 0 {
		t.Fatalf("after the undo the folder counts %d unread emails (cache changed by %+v), want 1", got, *deltas)
	}
}

// TestActionsInAnotherFolderLeaveTheShownFoldersStores: store.Emails and
// store.EmailsByAcct mirror the folder on screen, whose UIDs are not those
// of the folder the action was issued in.
func TestActionsInAnotherFolderLeaveTheShownFoldersStores(t *testing.T) {
	handlers := map[string]func(*Manager){
		"delete": func(m *Manager) {
			m.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 5, AccountID: "acct-a"}, "Trash")
		},
		"archive": func(m *Manager) {
			m.HandleArchiveEmailMsg(tui.ArchiveEmailMsg{UID: 5, AccountID: "acct-a"}, "Trash")
		},
		"move": func(m *Manager) {
			m.HandleMoveEmailMsg(tui.MoveEmailToFolderMsg{UID: 5, AccountID: "acct-a", DestFolder: "Archive"}, "Trash")
		},
		"batch delete": func(m *Manager) {
			m.HandleBatchDeleteEmailsMsg(tui.BatchDeleteEmailsMsg{UIDs: []uint32{5}, AccountID: "acct-a"}, "Trash")
		},
		"batch archive": func(m *Manager) {
			m.HandleBatchArchiveEmailsMsg(tui.BatchArchiveEmailsMsg{UIDs: []uint32{5}, AccountID: "acct-a"}, "Trash")
		},
		"batch move": func(m *Manager) {
			m.HandleBatchMoveEmailsMsg(tui.BatchMoveEmailsMsg{UIDs: []uint32{5}, AccountID: "acct-a", DestFolder: "Archive"}, "Trash")
		},
	}
	for name, handle := range handlers {
		t.Run(name, func(t *testing.T) {
			mgr, _ := newCounterManager([]fetcher.Email{{UID: 5, AccountID: "acct-a"}}, 0)
			mgr.store.FolderEmails["Trash"] = []fetcher.Email{{UID: 5, AccountID: "acct-a"}}

			handle(mgr)

			if len(mgr.store.Emails) != 1 || len(mgr.store.EmailsByAcct["acct-a"]) != 1 {
				t.Fatalf("the shown folder's stores hold %d and %d emails, want 1 each", len(mgr.store.Emails), len(mgr.store.EmailsByAcct["acct-a"]))
			}
			if n := len(mgr.store.FolderEmails["Trash"]); n != 0 {
				t.Fatalf("Trash still holds %d emails", n)
			}
			if n := len(mgr.store.FolderEmails[emailstore.FolderInbox]); n != 1 {
				t.Fatalf("INBOX holds %d emails, want 1", n)
			}
		})
	}
}
