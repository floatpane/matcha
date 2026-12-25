package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/palette"
	"github.com/floatpane/matcha/plugin"
	"github.com/floatpane/matcha/tui"
)

// newToggleReadModel shows INBOX, with the plugin that toggles the read state
// of an email with "u", the key that also undoes.
func newToggleReadModel(t *testing.T, inbox ...fetcher.Email) *Model {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "plugins", "toggle_read.lua"))
	if err != nil {
		t.Fatal(err)
	}
	return newPluginModel(t, script, inbox...)
}

// newPluginModel shows INBOX with a plugin loaded. Work holds an email with
// the UID of INBOX's first one.
func newPluginModel(t *testing.T, script []byte, inbox ...fetcher.Email) *Model {
	t.Helper()
	useFreshHome(t)
	m := newConfiguredModel(t)
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Work"}, m.config.Accounts)
	m.store.FolderEmails["Work"] = []fetcher.Email{{UID: 1, AccountID: "acct", Subject: "work mail", IsRead: true}}
	m.setFolderInboxEmails("INBOX", inbox)
	m.current = m.folderInbox
	m.updateSubordinates()
	m.updateCurrentWindowSize()

	dir, err := config.GetConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", "test.lua"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	plugins := plugin.NewManager()
	t.Cleanup(plugins.Close)
	plugins.LoadPlugins()
	m.SetPlugins(plugins)
	return m
}

// press sends keys, named as in the keybindings.
func press(m *Model, keys ...string) {
	for _, key := range keys {
		m.Update(palette.KeyMsgFromBinding(key))
	}
}

// TestLettersTypedIntoATextFieldOnlyType opens every screen that has a text
// field and types the letters the app has shortcuts for: they undo a delete or
// a send, close a toast, quit, and toggle the read state (a plugin's). It then
// pastes, which must reach the field as well.
func TestLettersTypedIntoATextFieldOnlyType(t *testing.T) {
	keybinds := config.Keybinds
	t.Cleanup(func() { config.Keybinds = keybinds })
	config.Keybinds.Global.Quit = "q"

	show := func(open func(*Model) tea.Model, keys ...string) func(*Model) {
		return func(m *Model) {
			m.current = open(m)
			m.updateCurrentWindowSize()
			press(m, keys...)
		}
	}
	settings := func(category tui.SettingsCategory, keys ...string) func(*Model) {
		return show(func(m *Model) tea.Model {
			s := m.newSettings()
			s.RestoreState(tui.SettingsState{ActivePane: tui.PaneMenu, ActiveCategory: category})
			return s
		}, append([]string{"enter"}, keys...)...)
	}
	for name, open := range map[string]func(*Model){
		"account form":    show(func(*Model) tea.Model { return tui.NewLogin(true) }, "tab", "tab"),
		"password prompt": show(func(*Model) tea.Model { return tui.NewPasswordPrompt() }),
		"composer": show(func(m *Model) tea.Model {
			return tui.NewComposerWithAccounts(m.config.Accounts, "acct", "", "", "", true)
		}),
		"reply beside the original": show(func(m *Model) tea.Model {
			composer := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "", "", "", true)
			return tui.NewReplySplitView(fetcher.Email{Subject: "hello"}, composer, config.SplitPaneHorizontal, true, 120, 30)
		}),
		"contact editor":      show(func(*Model) tea.Model { return tui.NewContactEditor() }),
		"mailing list editor": show(func(*Model) tea.Model { return tui.NewMailingListEditor() }),
		"signature editor":    show(func(*Model) tea.Model { return tui.NewSignatureEditor("") }),
		"patch form":          show(func(m *Model) tea.Model { return tui.NewPatchSend(m.config.Accounts) }),
		"file picker path":    show(func(*Model) tea.Model { return tui.NewFilePicker(t.TempDir()) }, "/"),
		"save as name":        show(func(*Model) tea.Model { return tui.NewSaveFilePicker(t.TempDir(), "") }, "s"),
		"drafts filter":       show(func(*Model) tea.Model { return draftsWithFilter(t) }),
		"search box":          func(m *Model) { press(m, config.Keybinds.Inbox.Search) },
		"list filter":         func(m *Model) { press(m, config.Keybinds.Inbox.Filter) },
		"folder filter": func(m *Model) {
			m.Update(tui.JumpToFolderMsg{})
			press(m, config.Keybinds.Inbox.Filter)
		},
		"command palette":     func(m *Model) { press(m, config.Keybinds.Global.CommandPalette) },
		"key file settings":   settings(tui.CategoryAccounts, "c"),
		"encryption password": settings(tui.CategoryEncryption),
		"plugin setting":      settings(tui.CategoryPlugins, "enter", "enter"),
	} {
		t.Run(name, func(t *testing.T) {
			m := newToggleReadModel(t, fetcher.Email{UID: 1, AccountID: "acct", Subject: "inbox mail", IsRead: true})
			open(m)
			showEveryToast(m)

			press(m, "u", "x", "q")
			m.Update(tea.PasteMsg{Content: "pasted"})

			if !m.actionManager.IsPending() || m.pendingJobID == "" {
				t.Errorf("typing undid the delete: %v, the send: %v", !m.actionManager.IsPending(), m.pendingJobID == "")
			}
			if !m.showErrorNotif || !m.showPluginNotif {
				t.Error("typing closed a toast")
			}
			if emails := m.store.FolderEmails["INBOX"]; len(emails) == 1 && !emails[0].IsRead {
				t.Error("typing ran a plugin's key")
			}
			if m.quitting {
				t.Error("typing quit the app")
			}
			m.showErrorNotif, m.showPluginNotif, m.sendNotice, m.actionManager.ActionNotice = false, false, "", ""
			if screen := ansi.Strip(m.View().Content); !strings.Contains(screen, "uxqpasted") && !strings.Contains(screen, strings.Repeat("*", 9)) {
				t.Errorf("the field does not hold what was typed and pasted:\n%s", screen)
			}
		})
	}
}

// TestPasteIntoThePaletteStaysThere: it used to land in the message being
// written behind it.
func TestPasteIntoThePaletteStaysThere(t *testing.T) {
	m := newConfiguredModel(t)
	composer := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "", "", "", true)
	m.current = composer
	press(m, config.Keybinds.Global.CommandPalette)
	m.Update(tea.PasteMsg{Content: "pasted"})
	if got := composer.GetTo() + composer.GetSubject() + composer.GetBody(); got != "" {
		t.Fatalf("the composer behind the palette got %q", got)
	}
}

// TestPluginKeyActsOnTheEmailOnScreen presses the plugin's key twice: it marks
// the email unread, shows that and marks it read again.
func TestPluginKeyActsOnTheEmailOnScreen(t *testing.T) {
	unread := func(m *Model) (inbox, work bool) {
		return !m.store.FolderEmails["INBOX"][0].IsRead, !m.store.FolderEmails["Work"][0].IsRead
	}
	mail := fetcher.Email{UID: 1, AccountID: "acct", Subject: "inbox mail", IsRead: true}

	t.Run("in the list", func(t *testing.T) {
		m := newToggleReadModel(t, mail)
		press(m, "u")
		if inbox, _ := unread(m); !inbox || !strings.Contains(ansi.Strip(m.folderInbox.View().Content), "● ") {
			t.Fatalf("the email is unread: %v, but listed as:\n%s", inbox, ansi.Strip(m.folderInbox.View().Content))
		}
		press(m, "u")
		if inbox, _ := unread(m); inbox {
			t.Fatal("the second press did not mark the email read again")
		}
	})

	t.Run("in an opened email of another folder", func(t *testing.T) {
		m := newToggleReadModel(t, mail)
		press(m, config.Keybinds.Folder.NextFolder)
		m.Update(tui.SwitchFolderMsg{FolderName: "Work", PreviousFolder: "INBOX"})
		reader := tui.NewEmailView(m.store.FolderEmails["Work"][0], 0, 120, 30, tui.MailboxInbox, true)
		reader.SetFolder("Work")
		m.current = reader
		press(m, "u")
		if inbox, work := unread(m); inbox || !work {
			t.Fatalf("after the first press INBOX's email is unread: %v, the opened one: %v", inbox, work)
		}
		press(m, "u")
		if inbox, work := unread(m); inbox || work {
			t.Fatalf("after the second press INBOX's email is unread: %v, the opened one: %v", inbox, work)
		}
	})

	t.Run("on the row that closes a thread", func(t *testing.T) {
		now := time.Now()
		m := newToggleReadModel(t,
			fetcher.Email{UID: 3, AccountID: "acct", Subject: "newest", MessageID: "<3@x>", Date: now, IsRead: true},
			fetcher.Email{UID: 2, AccountID: "acct", Subject: "Re: plan", MessageID: "<2@x>", InReplyTo: "<1@x>", Date: now.Add(-time.Hour), IsRead: true},
			fetcher.Email{UID: 1, AccountID: "acct", Subject: "plan", MessageID: "<1@x>", Date: now.Add(-2 * time.Hour), IsRead: true})
		press(m, config.Keybinds.Inbox.ToggleThreaded, "j", config.Keybinds.Inbox.Open)
		if screen := ansi.Strip(m.folderInbox.View().Content); !strings.Contains(screen, "Close thread") {
			t.Fatalf("the thread is not open:\n%s", screen)
		}
		press(m, "u")
		for _, email := range m.store.FolderEmails["INBOX"] {
			if !email.IsRead {
				t.Errorf("the key marked %q unread", email.Subject)
			}
		}
	})
}

// TestEmailsMarkedOnArrivalAreListedSo lets a plugin mark new mail read.
func TestEmailsMarkedOnArrivalAreListedSo(t *testing.T) {
	m := newPluginModel(t, []byte(`
local matcha = require("matcha")
matcha.on("email_received", function(email)
    matcha.mark_read(email.uid, email.account_id, email.folder)
end)`))
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{
		{UID: 2, AccountID: "acct", Subject: "news", Date: time.Now()}, {UID: 1, AccountID: "acct", Subject: "more news", Date: time.Now()},
	}})
	for i := range 2 {
		if email := m.folderInbox.GetInbox().GetEmailAtIndex(i); email == nil || !email.IsRead {
			t.Errorf("email %d is listed as %+v, want it read", i, email)
		}
	}
}
