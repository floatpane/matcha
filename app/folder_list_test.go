package app

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// newTwoAccountInbox opens the inbox of two accounts with the folders cached
// for them, by account.
func newTwoAccountInbox(t *testing.T, cached map[string][]string) *Model {
	t.Helper()
	useFreshHome(t)
	for account, folders := range cached {
		unread := map[string]int{"INBOX": 2}
		if slices.Contains(folders, "Receipts") {
			unread["Receipts"] = 1
		}
		if err := config.SaveAccountFolders(account, folders, unread); err != nil {
			t.Fatal(err)
		}
	}
	m := newTestModel(t)
	m.config = &config.Config{Accounts: []config.Account{{ID: "home", Email: "me@home.example"}, {ID: "work", Email: "me@work.example"}}}
	m.service = newFakeService(true)
	m.Update(tui.GoToInboxMsg{})
	return m
}

// TestFailedFolderFetchKeepsTheKnownFolders: an account that could not be
// reached used to lose its folders in the sidebar, and all of them when
// Matcha was started offline.
func TestFailedFolderFetchKeepsTheKnownFolders(t *testing.T) {
	offline := errors.New("no route to host")
	cached := map[string][]string{"home": {"INBOX", "Receipts"}, "work": {"INBOX", "Projects"}}
	for _, tc := range []struct {
		name    string
		cached  map[string][]string
		fetched tui.FoldersFetchedMsg
		folders []string
		unread  map[string]int
	}{
		{
			name:    "all accounts",
			cached:  cached,
			fetched: tui.FoldersFetchedMsg{Errors: map[string]error{"home": offline, "work": offline}},
			folders: []string{"INBOX", "Projects", "Receipts"},
			unread:  map[string]int{"INBOX": 4, "Receipts": 1},
		},
		{
			name:   "one account",
			cached: cached,
			fetched: tui.FoldersFetchedMsg{
				MergedFolders:    []fetcher.Folder{{Name: "INBOX", Unread: 5}, {Name: "Clients"}},
				FoldersByAccount: map[string][]fetcher.Folder{"work": {{Name: "INBOX", Unread: 5}, {Name: "Clients"}}},
				Errors:           map[string]error{"home": offline},
			},
			folders: []string{"INBOX", "Clients", "Receipts"},
			unread:  map[string]int{"INBOX": 7, "Receipts": 1},
		},
		{
			name:    "nothing known yet",
			fetched: tui.FoldersFetchedMsg{Errors: map[string]error{"home": offline, "work": offline}},
			folders: []string{"INBOX"},
			unread:  map[string]int{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTwoAccountInbox(t, tc.cached)
			m.Update(tc.fetched)
			if got := m.folderInbox.GetFolders(); !slices.Equal(got, tc.folders) {
				t.Errorf("the sidebar lists %q, want %q", got, tc.folders)
			}
			unread := make(map[string]int)
			for _, counts := range m.store.Unread {
				for folder, n := range counts {
					unread[folder] += n
				}
			}
			maps.DeleteFunc(unread, func(_ string, n int) bool { return n == 0 })
			if !maps.Equal(unread, tc.unread) {
				t.Errorf("unread counts are %v, want %v", unread, tc.unread)
			}
		})
	}
}

// TestFailedFetchSaysWhy: the toast of a failed refresh named no reason, and
// covered the one about the folders that did.
func TestFailedFetchSaysWhy(t *testing.T) {
	failed := map[string]error{"home": errors.New("invalid password")}
	for name, msg := range map[string]tea.Msg{
		"folders": tui.FoldersFetchedMsg{Errors: failed},
		"emails":  tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Errors: failed},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTwoAccountInbox(t, nil)
			logged := captureLog(t)
			m.Update(msg)
			const want = "me@home.example: invalid password"
			if !strings.Contains(m.errorToast.Message, want) || !strings.Contains(logged.String(), want) {
				t.Errorf("want %q in the toast %q and the log %q", want, m.errorToast.Message, logged)
			}
		})
	}
}
