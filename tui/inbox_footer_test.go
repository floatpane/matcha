package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// footerText is the key-hint footer a screen draws on its last row, without
// styles and without the blank cells around it.
func footerText(content string) string {
	lines := strings.Split(ansi.Strip(content), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// footerHint is how a key hint reads in a footer.
func footerHint(key, descKey string) string {
	return key + ": " + i18nT(descKey)
}

// joinHints is how a footer reads its hints, in order.
func joinHints(hints ...string) string {
	return strings.Join(hints, helpSeparator)
}

// TestInboxFooterCuratedHints: the inbox's footer shows the few keys that
// matter on the list, in order, instead of the list model's own help.
func TestInboxFooterCuratedHints(t *testing.T) {
	inbox := newScrollInbox(t, 20)
	want := joinHints(
		footerHint("↑/↓", "key_hints.navigate"),
		footerHint("enter", "key_hints.open"),
		footerHint("f", "inbox.filter"),
		footerHint("ctrl+k", "key_hints.commands"),
		footerHint("esc", "key_hints.back"),
	)
	if got := footerText(inbox.View().Content); got != want {
		t.Fatalf("footer:\n got %q\nwant %q", got, want)
	}
}

// TestInboxFooterShowsConfiguredKeys: every hint of the footer names the
// key the user configured, and a click on it presses that key.
func TestInboxFooterShowsConfiguredKeys(t *testing.T) {
	setKeybinds(t, func(kb *config.KeybindsConfig) {
		kb.Global.NavUp, kb.Global.NavDown = "p", "n"
		kb.Inbox.Open = "o"
		kb.Inbox.Filter = "ctrl+f"
		kb.Global.CommandPalette = "ctrl+p"
		kb.Global.Cancel = "ctrl+g"
	})
	inbox := newScrollInbox(t, 20)
	footer := footerText(inbox.View().Content)
	_, hits := inbox.footer(inbox.width, -1)
	for _, hint := range []struct{ text, press string }{
		{footerHint("↑/↓/p/n", "key_hints.navigate"), ""},
		{footerHint("o", "key_hints.open"), "o"},
		{footerHint("ctrl+f", "inbox.filter"), "ctrl+f"},
		{footerHint("ctrl+p", "key_hints.commands"), "ctrl+p"},
		{footerHint("ctrl+g", "key_hints.back"), "ctrl+g"},
	} {
		col := strings.Index(footer, hint.text)
		if col < 0 {
			t.Errorf("the footer does not show %q: %q", hint.text, footer)
			continue
		}
		if hint.press == "" {
			continue
		}
		// The footer is drawn one cell in from the screen's edge.
		i := hintAt(hits, 1+ansi.StringWidth(footer[:col]))
		if i < 0 || hits[i].Press != hint.press {
			t.Errorf("a click on %q would not press %q: hits %+v", hint.text, hint.press, hits)
		}
	}
}

// TestInboxFooterFollowsState: the footer shows only the keys that act in
// the inbox's state: the filter's keys while one is typed (Enter once
// there is text to apply), the clear-filter key and no palette once a
// filter is applied, the search box's keys while it is open (Enter once
// there is text to search for, until a search ran), and no list keys while
// the list is empty.
func TestInboxFooterFollowsState(t *testing.T) {
	cancel := footerHint("esc", "folder_inbox.hint_cancel")
	inbox := newScrollInbox(t, 20)
	inbox.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	if got := footerText(inbox.View().Content); got != cancel {
		t.Fatalf("footer while a filter is started: %q, want %q", got, cancel)
	}
	inbox.Update(tea.KeyPressMsg{Code: '5', Text: "5"})
	if got, want := footerText(inbox.View().Content), joinHints(footerHint("enter", "folder_inbox.hint_apply_filter"), cancel); got != want {
		t.Fatalf("footer while a filter is typed: %q, want %q", got, want)
	}
	inbox.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	got := footerText(inbox.View().Content)
	if !strings.HasSuffix(got, footerHint("esc", "folder_inbox.hint_clear_filter")) || strings.Contains(got, "ctrl+k") {
		t.Fatalf("footer with a filter applied: %q, want the clear-filter key last and no palette", got)
	}

	inbox = newScrollInbox(t, 20)
	inbox.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	if got := footerText(inbox.View().Content); got != cancel {
		t.Fatalf("footer with the search box just opened: %q, want %q", got, cancel)
	}
	inbox.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if got, want := footerText(inbox.View().Content), joinHints(footerHint("enter", "inbox.search"), cancel); got != want {
		t.Fatalf("footer with a query typed in the search box: %q, want %q", got, want)
	}
	inbox.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	openSearchWithResults(t, inbox, "found", searchResultEmails(3))
	if got := footerText(inbox.View().Content); got != cancel {
		t.Fatalf("footer once the search found results: %q, want %q", got, cancel)
	}

	empty := NewInbox(nil, []config.Account{{ID: "a1", Email: "me@example.com"}})
	empty.SetSize(80, 20)
	if got, want := footerText(empty.View().Content), joinHints(footerHint("ctrl+k", "key_hints.commands"), footerHint("esc", "key_hints.back")); got != want {
		t.Fatalf("footer of an empty inbox: %q, want %q", got, want)
	}
}

// TestFolderInboxFooterFollowsScreen: the mail screen's footer adds the
// folder key while the sidebar shows other folders, the pane keys while a
// split preview is open (leaving out the list's keys while the preview
// takes them), and shows no keys while the move overlay lists its own.
func TestFolderInboxFooterFollowsScreen(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(40, "a1")
	nav := []string{
		footerHint("↑/↓", "key_hints.navigate"),
		footerHint("enter", "key_hints.open"),
		footerHint("f", "inbox.filter"),
	}
	folders := footerHint("tab", "key_hints.folders")
	commands := footerHint("ctrl+k", "key_hints.commands")

	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 120, 30)
	if got, want := footerText(fi.View().Content), joinHints(append(nav, folders, commands, footerHint("esc", "key_hints.back"))...); got != want {
		t.Fatalf("footer:\n got %q\nwant %q", got, want)
	}

	old := uiProvider
	uiProvider = &stubUIProvider{visibility: map[string]bool{"sidebar": false}}
	hidden := footerText(fi.View().Content)
	uiProvider = old
	if strings.Contains(hidden, folders) {
		t.Errorf("footer with the sidebar hidden offers the folders: %q", hidden)
	}
	fi.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	if narrow := footerText(fi.View().Content); strings.Contains(narrow, "tab:") {
		t.Errorf("footer on a screen too narrow for the sidebar offers the folders: %q", narrow)
	}
	single := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 120, 30)
	if got := footerText(single.View().Content); strings.Contains(got, folders) {
		t.Errorf("footer with a single folder offers the folders: %q", got)
	}

	fi = newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 120, 30)
	openLayoutPreview(fi, emails[0], "Preview body text")
	closePreview := footerHint("esc", "key_hints.close_preview")
	if got, want := footerText(fi.View().Content), joinHints(footerHint("[", "key_hints.switch_pane"), commands, closePreview); got != want {
		t.Fatalf("footer with the preview focused:\n got %q\nwant %q", got, want)
	}
	fi.Update(tea.KeyPressMsg{Code: '[', Text: "["})
	if got, want := footerText(fi.View().Content), joinHints(append(nav, folders, footerHint("]", "key_hints.switch_pane"), commands, closePreview)...); got != want {
		t.Fatalf("footer with the list focused beside the preview:\n got %q\nwant %q", got, want)
	}

	fi = openMoveOverlay(t, []string{"INBOX", "Archive", "Projects"})
	if got := footerText(fi.View().Content); got != "" {
		t.Fatalf("footer under the move overlay: %q, want no hints", got)
	}
}

// footerHintCell is the first cell of the hint reading text on the footer,
// the last row of content.
func footerHintCell(t *testing.T, content, text string) (x, y int) {
	t.Helper()
	lines := strings.Split(ansi.Strip(content), "\n")
	y = len(lines) - 1
	col := strings.Index(lines[y], text)
	if col < 0 {
		t.Fatalf("the footer does not show %q: %q", text, lines[y])
	}
	return ansi.StringWidth(lines[y][:col]), y
}

// typeText presses the keys of text on m, one by one.
func typeText(m tea.Model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// searchRequested is the search a command asks for, or fails the test.
func searchRequested(t *testing.T, cmd tea.Cmd) SearchRequestedMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("no search was requested")
	}
	msg := cmd()
	req, ok := msg.(SearchRequestedMsg)
	if !ok {
		t.Fatalf("got %#v, want a SearchRequestedMsg", msg)
	}
	return req
}

// TestInboxSearchBoxFooterHintsAct: while the search box is open, the
// footer's hints beside it act as the keys they name: the pointer over
// "enter: search" lights it and asks for the hand pointer, and a click on
// it searches for what was typed instead of closing the box.
func TestInboxSearchBoxFooterHintsAct(t *testing.T) {
	inbox := newScrollInbox(t, 20)
	inbox.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	typeText(inbox, "invoice")
	before := inbox.View().Content
	x, y := footerHintCell(t, before, footerHint("enter", "inbox.search"))
	if inbox.searchOverlay.contains(x, y) {
		t.Fatal("the search box covers the footer's hint")
	}

	if !inbox.Hover(x, y) || inbox.PointerShape() != inboxHandPointer {
		t.Fatalf("the pointer over the hint reported no change or asked for %q", inbox.PointerShape())
	}
	if after := inbox.View().Content; after == before || ansi.Strip(after) != ansi.Strip(before) {
		t.Fatal("hover did not restyle the hint, or changed what is drawn")
	}

	_, cmd := inbox.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if inbox.searchOverlay == nil || cmd == nil {
		t.Fatalf("the click closed the box (%v) or pressed no key (%v)", inbox.searchOverlay == nil, cmd == nil)
	}
	_, cmd = inbox.Update(hintKey(t, cmd))
	if req := searchRequested(t, cmd); req.Query.Raw != "invoice" {
		t.Fatalf("the hint searched for %q, want %q", req.Query.Raw, "invoice")
	}
}

// TestFolderInboxSearchBoxFooterHintsAct: on the mail screen, whose footer
// runs below the panes, the search box's "enter: search" hint lights up
// under the pointer and a click on it searches the folder for what was
// typed; a click beside the box and the hints still closes the box.
func TestFolderInboxSearchBoxFooterHintsAct(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, layoutTestEmails(20, "a1"), 100, 30)
	fi.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	typeText(fi, "invoice")
	x, y := footerHintCell(t, fi.View().Content, footerHint("enter", "inbox.search"))

	if !fi.Hover(x, y) || fi.hoverTarget().kind != folderTargetHint || fi.PointerShape() != inboxHandPointer {
		t.Fatalf("the pointer over the hint: target %+v, pointer %q", fi.hoverTarget(), fi.PointerShape())
	}

	_, cmd := fi.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if fi.inbox.searchOverlay == nil || cmd == nil {
		t.Fatalf("the click closed the box (%v) or pressed no key (%v)", fi.inbox.searchOverlay == nil, cmd == nil)
	}
	_, cmd = fi.Update(hintKey(t, cmd))
	if req := searchRequested(t, cmd); req.Query.Raw != "invoice" || req.FolderName != fi.currentFolder {
		t.Fatalf("the hint searched %q for %q, want %q for %q", req.FolderName, req.Query.Raw, fi.currentFolder, "invoice")
	}

	fi.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if fi.inbox.searchOverlay != nil {
		t.Fatal("a click beside the box and the hints did not close the box")
	}
}

// TestFolderInboxMoveNeedsAnotherFolder: with no other folder to move an
// email to (only INBOX is known yet), the move key opens no move mode,
// which would draw nothing yet take the keys, and the footer keeps the
// list's hints.
func TestFolderInboxMoveNeedsAnotherFolder(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, layoutTestEmails(5, "a1"), 100, 30)
	before := footerText(fi.View().Content)
	fi.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	if fi.movingEmail {
		t.Fatal("the move key opened the move mode with no folder to move to")
	}
	if got := footerText(fi.View().Content); got != before || !strings.Contains(got, footerHint("enter", "key_hints.open")) {
		t.Fatalf("footer after the move key: %q, want the list's hints %q", got, before)
	}
}
