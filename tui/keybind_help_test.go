package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// setKeybinds installs a modified copy of the active keybind config for the
// duration of a test and restores it afterwards.
func setKeybinds(t *testing.T, customize func(kb *config.KeybindsConfig)) {
	t.Helper()
	previous := config.Keybinds
	t.Cleanup(func() { config.Keybinds = previous })

	kb := previous
	customize(&kb)
	config.Keybinds = kb
}

// helpEmailView opens email in a reader wide enough to draw its whole
// footer on one row.
func helpEmailView(email fetcher.Email) *EmailView {
	return NewEmailView(email, 0, 250, 30, MailboxInbox, true)
}

// emailViewWithAttachment opens a reader on an email with one attachment,
// so the footer includes the attachment shortcut.
func emailViewWithAttachment() *EmailView {
	return helpEmailView(fetcher.Email{Body: "hello", Attachments: []fetcher.Attachment{{Filename: "a.txt"}}})
}

func TestEmailHelpHidesAttachmentKeyWithoutAttachments(t *testing.T) {
	setKeybinds(t, func(_ *config.KeybindsConfig) {})
	if help := ansi.Strip(helpEmailView(fetcher.Email{Body: "hello"}).renderHelp()); strings.Contains(help, "focus attachments") {
		t.Errorf("help offers to focus attachments on an email without any: %q", help)
	}
}

func TestEmailHelpShowsCustomKeys(t *testing.T) {
	setKeybinds(t, func(kb *config.KeybindsConfig) {
		kb.Email.Reply = "q"
		kb.Email.Delete = "x"
		kb.Email.FocusAttachments = "g"
		kb.Global.Cancel = "ctrl+g"
	})

	// The hints are styled piece by piece; the wording is in the text.
	help := ansi.Strip(emailViewWithAttachment().renderHelp())
	for _, want := range []string{"q: reply", "x: delete", "g: focus attachments", "ctrl+g: back to inbox"} {
		if !strings.Contains(help, want) {
			t.Errorf("email help missing %q, got %q", want, help)
		}
	}
	for _, unwanted := range []string{"\uf112 r:", "\uea81 d:", "\uf435 tab:", "\ueb06 esc:"} {
		if strings.Contains(help, unwanted) {
			t.Errorf("email help still shows default %q, got %q", unwanted, help)
		}
	}
}

func TestEmailAttachmentHelpShowsCustomKeys(t *testing.T) {
	setKeybinds(t, func(kb *config.KeybindsConfig) {
		kb.Global.NavUp = "p"
		kb.Global.NavDown = "n"
	})

	m := emailViewWithAttachment()
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.focusOnAttachments {
		t.Fatal("tab did not focus the attachments")
	}
	help := ansi.Strip(m.renderHelp())
	if !strings.Contains(help, "↑/↓/p/n: navigate") {
		t.Errorf("attachment help missing remapped navigation, got %q", help)
	}
}

func TestEmailHelpKeepsDefaultWording(t *testing.T) {
	setKeybinds(t, func(_ *config.KeybindsConfig) {})

	help := ansi.Strip(emailViewWithAttachment().renderHelp())
	want := "\uf112 r: reply • \uf064 shift+r: reply all • \uf064 f: forward • \uea81 d: delete • \uea98 a: archive • \uf435 tab: focus attachments • \ueb06 esc: back to inbox"
	if !strings.Contains(help, want) {
		t.Errorf("default email help changed shape:\ngot:  %q\nwant: %q", help, want)
	}
}

// TestDraftsHelpShowsCustomKeys checks the key help the drafts screen
// draws in its footer: it names the configured open and delete keys, and a
// click on either hint presses that key.
func TestDraftsHelpShowsCustomKeys(t *testing.T) {
	setKeybinds(t, func(kb *config.KeybindsConfig) {
		kb.Drafts.Open = "o"
		kb.Drafts.Delete = "shift+d"
	})

	d := newTestDrafts(3)
	frame := d.View().Content
	lines := strings.Split(ansi.Strip(frame), "\n")
	footer := lines[len(lines)-1]
	for _, hint := range []struct{ text, press string }{
		{"o: " + i18nT("drafts.open"), "o"},
		{"shift+d: " + i18nT("drafts.delete"), "shift+d"},
	} {
		x := strings.Index(footer, hint.text)
		if x < 0 {
			t.Errorf("the drafts footer does not show %q: %q", hint.text, footer)
			continue
		}
		_, cmd := d.Update(tea.MouseClickMsg{X: ansi.StringWidth(footer[:x]), Y: len(lines) - 1, Button: tea.MouseLeft})
		if key := hintKey(t, cmd); key.String() != hint.press {
			t.Errorf("a click on %q pressed %q, want %q", hint.text, key.String(), hint.press)
		}
	}
}

// TestFolderHelpShowsCustomKeys checks the folder hint the mail screen
// draws in its footer: it names the configured next-folder key, which a
// click on it presses.
func TestFolderHelpShowsCustomKeys(t *testing.T) {
	setKeybinds(t, func(kb *config.KeybindsConfig) {
		kb.Folder.NextFolder = "ctrl+f"
	})

	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Sent"}, one, layoutTestEmails(5, "a1"), 120, 20)
	lines := strings.Split(ansi.Strip(fi.View().Content), "\n")
	footer := lines[len(lines)-1]
	hint := "ctrl+f: " + i18nT("key_hints.folders")
	x := strings.Index(footer, hint)
	if x < 0 {
		t.Fatalf("the footer does not show %q: %q", hint, footer)
	}
	if strings.Contains(footer, "tab:") {
		t.Errorf("the footer still shows the default folder key: %q", footer)
	}
	_, hits := fi.inbox.footer(fi.width, -1)
	if i := hintAt(hits, ansi.StringWidth(footer[:x])); i < 0 || hits[i].Press != "ctrl+f" {
		t.Errorf("a click on %q would not press ctrl+f: hits %+v", hint, hits)
	}
}

func TestKeybindHelpFillsTranslatedPlaceholders(t *testing.T) {
	setKeybinds(t, func(kb *config.KeybindsConfig) {
		kb.Composer.NextField = "ctrl+j"
		kb.Composer.PrevField = "ctrl+k"
		kb.Global.Cancel = "ctrl+g"
	})

	help := keybindHelp("composer.help")
	if !strings.Contains(help, "ctrl+j/ctrl+k: navigate") || !strings.Contains(help, "ctrl+g: save draft & exit") {
		t.Errorf("composer help missing custom keys, got %q", help)
	}
	if strings.Contains(help, "tab/shift+tab") || strings.Contains(help, "{") {
		t.Errorf("composer help shows defaults or unfilled placeholders: %q", help)
	}
}

func TestJoinKeysDropsDuplicates(t *testing.T) {
	if got := joinKeys("↑", "↓", "↑"); got != "↑/↓" {
		t.Errorf("joinKeys dedup = %q, want %q", got, "↑/↓")
	}
	if got := joinKeys("a", "", "a", "b"); got != "a/b" {
		t.Errorf("joinKeys = %q, want %q", got, "a/b")
	}
}
