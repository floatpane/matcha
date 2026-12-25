package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// newUnreadFolderModel shows INBOX for one account with the unread-only
// filter on.
func newUnreadFolderModel(t *testing.T, emails ...fetcher.Email) (*Model, *tui.FolderInbox) {
	t.Helper()
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com", Protocol: "jmap"}} // which lists page by page
	m := newTestModel(t)
	m.config = &config.Config{Accounts: accounts}
	folders := tui.NewFolderInbox([]string{"INBOX"}, accounts)
	if len(emails) > 0 {
		m.store.SetFolder("INBOX", emails)
		folders.SetEmails(emails, accounts)
	}
	folders.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	m.folderInbox = folders
	m.current = folders
	return m, folders
}

// findFolderFetch runs cmd, and the commands of any batch it returns, and
// returns the request for more folder mail among their messages.
func findFolderFetch(cmd tea.Cmd) (tui.FetchFolderMoreEmailsMsg, bool) {
	if cmd == nil {
		return tui.FetchFolderMoreEmailsMsg{}, false
	}
	switch msg := cmd().(type) {
	case tui.FetchFolderMoreEmailsMsg:
		return msg, true
	case tea.BatchMsg:
		for _, inner := range msg {
			if fetch, ok := findFolderFetch(inner); ok {
				return fetch, true
			}
		}
	}
	return tui.FetchFolderMoreEmailsMsg{}, false
}

func TestOpeningUnreadEmailUpdatesVisibleFilter(t *testing.T) {
	m, folders := newUnreadFolderModel(t, fetcher.Email{UID: 7, AccountID: "a", Subject: "unread"})
	m.markEmailReadAndQueue("a", 7, m.folderName(), false)

	if selected := folders.GetInbox().GetSelectedEmail(); selected != nil {
		t.Fatalf("opened message remains visible in unread view: %+v", selected)
	}
	if got := m.store.GetEmailByUIDAndAccount(7, "a"); got == nil || !got.IsRead {
		t.Fatalf("opened message was not marked read in the store: %+v", got)
	}
}

func TestUnreadPaginationContinuesThroughApp(t *testing.T) {
	m, _ := newUnreadFolderModel(t)
	_, cmd := m.Update(tui.FolderEmailsAppendedMsg{
		FolderName: "INBOX", AccountID: "a",
		Emails: []fetcher.Email{{UID: 7, AccountID: "a", IsRead: true}},
	})
	fetch, ok := findFolderFetch(cmd)
	if !ok || fetch.FolderName != "INBOX" || fetch.AccountID != "a" || fetch.Offset != 1 {
		t.Fatalf("app follow-up fetch = %#v (found %t), want next INBOX page", fetch, ok)
	}
}

func TestUnreadInitialFolderFetchRequestsOlderPage(t *testing.T) {
	m, _ := newUnreadFolderModel(t)
	_, cmd := m.Update(tui.FolderEmailsFetchedMsg{
		FolderName: "INBOX",
		Emails:     []fetcher.Email{{UID: 7, AccountID: "a", IsRead: true}},
	})
	fetch, ok := findFolderFetch(cmd)
	if !ok || fetch.FolderName != "INBOX" || fetch.AccountID != "a" || fetch.Offset != 1 {
		t.Fatalf("initial folder fetch follow-up = %#v (found %t), want older INBOX page", fetch, ok)
	}
}
