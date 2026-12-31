package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/palette"
	"github.com/floatpane/matcha/tui"
)

// TestCancelClosesBeforeItLeaves: while something is open on the mail screen,
// the cancel key only closes that. The next press leaves for the main menu.
func TestCancelClosesBeforeItLeaves(t *testing.T) {
	press := func(m *Model, keys ...string) {
		for _, key := range keys {
			m.Update(palette.KeyMsgFromBinding(key))
		}
	}
	kb := config.Keybinds
	email := fetcher.Email{UID: 5, AccountID: "acct", Subject: "hello", IsRead: true}
	view := tui.ViewEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX"}
	for name, open := range map[string]func(m *Model){
		"visual mode":  func(m *Model) { press(m, kb.Inbox.VisualMode) },
		"move box":     func(m *Model) { press(m, kb.Folder.Move) },
		"jump box":     func(m *Model) { m.Update(tui.JumpToFolderMsg{}) },
		"search box":   func(m *Model) { press(m, kb.Inbox.Search) },
		"typed filter": func(m *Model) { press(m, kb.Inbox.Filter, "h") },
		"typed folder filter": func(m *Model) {
			m.Update(tui.JumpToFolderMsg{})
			press(m, kb.Inbox.Filter, "t")
		},
		"search results": func(m *Model) {
			m.Update(tui.ApplySearchResultsMsg{Query: backend.SearchQuery{Raw: "hello"}, Emails: []fetcher.Email{email}})
		},
		"loading preview": func(m *Model) { m.Update(view) },
		"preview": func(m *Model) {
			m.Update(view)
			m.Update(tui.PreviewBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Body: "text"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMarkReadModel(t, []fetcher.Email{email})
			open(m)
			if !m.folderInbox.CancelCloses() {
				t.Fatal("nothing is open")
			}
			press(m, kb.Global.Cancel)
			if m.current != tea.Model(m.folderInbox) {
				t.Fatalf("the first press left the mail screen for %T", m.current)
			}
			if m.folderInbox.CancelCloses() {
				t.Fatal("the first press did not close it")
			}
			press(m, kb.Global.Cancel)
			if _, ok := m.current.(tui.Choice); !ok {
				t.Errorf("the second press leads to %T, want the main menu", m.current)
			}
		})
	}
}

// The cancel key, whichever it is, leaves an untouched account form at once
// and asks before it throws away what was typed.
func TestCancelAsksBeforeDiscardingAccount(t *testing.T) {
	orig := config.Keybinds
	t.Cleanup(func() { config.Keybinds = orig })
	for _, cancel := range []string{"esc", "ctrl+g"} {
		t.Run(cancel, func(t *testing.T) {
			config.Keybinds.Global.Cancel = cancel
			cfg := &config.Config{HasSeenSetupGuide: true, Accounts: []config.Account{{
				ID: "acc", Name: "Me", Email: "me@example.com", ServiceProvider: "gmail", AuthMethod: "password",
			}}}
			m := NewModel(cfg, nil, nil, false, nil, nil)
			open := tui.GoToEditAccountMsg{AccountID: "acc", Provider: "gmail", Name: "Me", Email: "me@example.com", AuthMethod: "password"}
			onForm := func() bool {
				_, ok := m.current.(*tui.Login)
				return ok
			}

			m.Update(open)
			press(m, cancel)
			if onForm() {
				t.Fatal("the untouched form did not close")
			}

			m.Update(open)
			press(m, "tab", "tab", "x", cancel)
			if !onForm() {
				t.Fatal("the change was thrown away without asking")
			}
			press(m, cancel) // closes the question
			if !onForm() || !m.current.(*tui.Login).CancelCloses() {
				t.Fatal("closing the question left the form or lost the change")
			}
			press(m, cancel)
			_, cmd := m.Update(palette.KeyMsgFromBinding("y"))
			for _, msg := range runBatch(cmd) {
				m.Update(msg)
			}
			if onForm() {
				t.Fatal("y did not leave the form")
			}
		})
	}
}
