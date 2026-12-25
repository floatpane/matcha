package app

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// newSyncedModel shows the INBOX of an account after a sync that listed its
// emails 3, 2 and 1, of which there may be more on the server.
func newSyncedModel(t *testing.T, protocol string) *Model {
	t.Helper()
	useFreshHome(t)
	m := newFetchTestModel(t)
	m.config = &config.Config{Accounts: []config.Account{{ID: "a", Protocol: protocol}}}
	m.service = &actionService{}
	m.updateSubordinates()
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{mailOf("a", 3, false), mailOf("a", 2, false), mailOf("a", 1, false)}})
	return m
}

// pagesAsked hands msgs to the model and counts the pages of older emails that
// it asks for, as it does when the commands run only afterwards.
func pagesAsked(m *Model, msgs ...tea.Msg) int {
	cmds := make([]tea.Cmd, len(msgs))
	for i, msg := range msgs {
		_, cmds[i] = m.Update(msg)
	}
	pages := 0
	for _, cmd := range cmds {
		for _, msg := range runBatch(cmd) {
			if _, ok := msg.(tui.FetchFolderMoreEmailsMsg); ok {
				pages++
			}
		}
	}
	return pages
}

func loading(m *Model) bool {
	return strings.Contains(ansi.Strip(m.View().Content), "Loading emails")
}

func runeKey(key rune) tea.Msg { return tea.KeyPressMsg{Code: key, Text: string(key)} }

// TestSyncedFolderAsksForNoOlderPages: a sync lists all of a folder. The app
// used to ask for the page after it all the same, and as the server counts more
// emails than the list, those for another address for one, the page repeated some.
func TestSyncedFolderAsksForNoOlderPages(t *testing.T) {
	m := newSyncedModel(t, "imap")
	for _, step := range []struct {
		name string
		msgs []tea.Msg
	}{
		{"moving to the end", []tea.Msg{runeKey('j'), runeKey('j'), runeKey('j')}},
		{"making room for more", []tea.Msg{tea.WindowSizeMsg{Width: 100, Height: 50}}},
		{"a removal and its undo", []tea.Msg{tui.DeleteEmailMsg{UID: 2, AccountID: "a", Folder: "INBOX"}, runeKey('j'), runeKey('u'), runeKey('j')}},
		{"listing only unread", []tea.Msg{runeKey('U')}},
	} {
		if n := pagesAsked(m, step.msgs...); n != 0 {
			t.Errorf("%s asked for %d pages, want none", step.name, n)
		}
	}
	requireInbox(t, m, "after all that,", "a3", "a2", "a1")
}

// TestPageDoesNotRepeatEmails: the pages move while emails are removed, until the
// server has done it too, and when some arrive.
func TestPageDoesNotRepeatEmails(t *testing.T) {
	m := newSyncedModel(t, "jmap")
	if n := pagesAsked(m, runeKey('j'), runeKey('j'), runeKey('j')); n != 1 {
		t.Fatalf("holding the key at the end asked for %d pages, want 1", n)
	}
	older := mailOf("a", 1, false)
	older.UID, older.Date = 4, older.Date.AddDate(0, -1, 0)
	m.Update(tui.FolderEmailsAppendedMsg{FolderName: "INBOX", AccountID: "a", Emails: []fetcher.Email{mailOf("a", 1, false), older}})
	requireInbox(t, m, "after the page,", "a3", "a2", "a1", "a4")
	if got := names(m.store.FolderEmails["INBOX"]); !slices.Equal(got, []string{"a3", "a2", "a1", "a4"}) {
		t.Errorf("the store holds %q", got)
	}
}

// TestUnreadListDoesNotLoadForever: any message that reached the list made it ask
// for a page, and nobody ran the command after most of them.
func TestUnreadListDoesNotLoadForever(t *testing.T) {
	m := newSyncedModel(t, "jmap")
	pagesAsked(m, runeKey('U'))
	m.Update(tui.FolderEmailsAppendedMsg{FolderName: "INBOX", AccountID: "a"}) // there is no older page
	m.Update(tui.DeleteEmailMsg{UID: 2, AccountID: "a", Folder: "INBOX"})
	m.Update(runeKey('u'))
	if n := pagesAsked(m, tui.EmailMarkedReadMsg{UID: 1, AccountID: "a"}); n == 0 && loading(m) {
		t.Error("the list says that it is loading, but nothing was asked for")
	}
}

// TestFirstSyncDoesNotLookLikeAnEmptyInbox: until all of a new inbox was synced,
// it said that there are no emails.
func TestFirstSyncDoesNotLookLikeAnEmptyInbox(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	useSlowService(t, newFakeService(false))
	m := newConfiguredModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.Update(tui.GoToInboxMsg{})
	if !loading(m) {
		t.Error("the inbox does not say that it is loading")
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if loading(m) {
		t.Error("the inbox is synced and empty, but still says that it is loading")
	}
}
