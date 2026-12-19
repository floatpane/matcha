package palette

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// TestKeyMsgFromBindingRoundTrips verifies that a synthetic key press built
// from a binding string reproduces that exact string via String(), which is
// how the views match keybindings. If this breaks, palette actions silently
// stop triggering their handlers.
func TestKeyMsgFromBindingRoundTrips(t *testing.T) {
	bindings := []string{
		"r", "f", "d", "a", "i", "v", "m", "/", "[", "]",
		"T", "1", "2", "3",
		"tab", "shift+tab", "enter", "esc",
		"ctrl+e", "ctrl+n", "ctrl+p", "ctrl+k",
	}
	for _, b := range bindings {
		if got := KeyMsgFromBinding(b).String(); got != b {
			t.Errorf("KeyMsgFromBinding(%q).String() = %q, want %q", b, got, b)
		}
	}
}

func TestKeyActionEmptyBindingIsNil(t *testing.T) {
	if KeyAction("") != nil {
		t.Error("KeyAction(\"\") should return nil")
	}
	if KeyAction("r") == nil {
		t.Error("KeyAction(\"r\") should return a non-nil action")
	}
}

// TestBuildPaletteCommandsAlwaysHasNav ensures global navigation commands are
// present regardless of the active view, and that each has a runnable action.
func TestBuildPaletteCommandsAlwaysHasNav(t *testing.T) {
	cmds := BuildCommands(nil, nil, nil)

	want := map[string]bool{
		"Compose new email": false,
		"Settings":          false,
		"Quit Matcha":       false,
	}
	for _, c := range cmds {
		if _, ok := want[c.Title]; ok {
			want[c.Title] = true
		}
		if c.Action != nil {
			if msg := c.Action(); msg == nil {
				t.Errorf("command %q action returned nil msg", c.Title)
			}
		}
	}
	for title, found := range want {
		if !found {
			t.Errorf("expected global command %q to be present", title)
		}
	}
}

// TestQuitCommandReplaysCtrlC guards against data loss: quitting from the
// palette must take the same path as pressing ctrl+c (which saves an open
// draft and shuts the service down) instead of emitting tea.QuitMsg directly.
// The key comes as a tui.HintPressMsg, which the root handles as the typed
// key.
func TestQuitCommandReplaysCtrlC(t *testing.T) {
	for _, c := range BuildCommands(nil, nil, nil) {
		if c.Title != "Quit Matcha" {
			continue
		}
		msg := c.Action()
		if _, ok := msg.(tea.QuitMsg); ok {
			t.Fatal("Quit command must not emit tea.QuitMsg directly (skips draft saving)")
		}
		press, ok := msg.(tui.HintPressMsg)
		if !ok {
			t.Fatalf("Quit command should replay a key press, got %T", msg)
		}
		if press.Key.String() != "ctrl+c" {
			t.Fatalf("Quit command should replay ctrl+c, got %q", press.Key.String())
		}
		return
	}
	t.Fatal("Quit command not found")
}

// TestKeyActionPressesTheKeyWithoutTyping checks that a command replaying
// a key hands the root the key as a tui.HintPressMsg, which it handles as
// typed but without hiding the pointer: the command may have been run with
// the mouse.
func TestKeyActionPressesTheKeyWithoutTyping(t *testing.T) {
	for _, binding := range []string{"a", "shift+r", "/", "ctrl+c"} {
		press, ok := KeyAction(binding)().(tui.HintPressMsg)
		if !ok || press.Key != KeyMsgFromBinding(binding) {
			t.Errorf("KeyAction(%q) sent %#v, want the key in a HintPressMsg", binding, KeyAction(binding)())
		}
	}
}

// TestRefreshCommandDoesNotReplyFromPreview is issue #1815: with an email in
// the focused split preview, picking Refresh in the palette replied to it,
// since the preview binds the refresh key to reply.
func TestRefreshCommandDoesNotReplyFromPreview(t *testing.T) {
	email := fetcher.Email{UID: 1, AccountID: "a1", Subject: "hi"}
	fi := tui.NewFolderInbox([]string{"INBOX"}, nil)
	fi.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	fi.SetEmails([]fetcher.Email{email}, nil)
	fi.OpenSplitPreview(email.UID, email.AccountID, &email)
	fi.Update(tui.PreviewBodyFetchedMsg{UID: email.UID, AccountID: email.AccountID, Body: "body", BodyMIMEType: "text/plain"})
	if fi.GetPreviewPane() == nil {
		t.Fatal("preview did not open")
	}

	p := New()
	p.Open(BuildCommands(fi, nil, nil), 100, 30)
	p.HandleKey(KeyMsgFromBinding("r"))
	action := p.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if action == nil {
		t.Fatal("enter should run the selected command")
	}
	msg := action()
	if press, ok := msg.(tui.HintPressMsg); ok {
		msg = press.Key // as the app root does
	}
	_, cmd := fi.Update(msg)
	if cmd == nil {
		t.Fatal("Refresh did nothing")
	}
	switch msg := cmd().(type) {
	case tui.RequestRefreshMsg:
		if msg.FolderName != "INBOX" {
			t.Fatalf("refreshed folder %q, want INBOX", msg.FolderName)
		}
	default:
		t.Fatalf("Refresh produced %T, want RequestRefreshMsg", msg)
	}
}

// TestHandleMouseClickRunsCommand clicks a command row of the centered
// palette and expects its action to run and the palette to close.
func TestHandleMouseClickRunsCommand(t *testing.T) {
	const screenW, screenH = 100, 30
	p := New()
	p.Open([]tui.PaletteCommand{
		{Title: "First", Action: func() tea.Msg { return "first" }},
		{Title: "Second", Action: func() tea.Msg { return "second" }},
	}, screenW, screenH)

	box := strings.Split(ansi.Strip(p.Render("", screenW, screenH)), "\n")
	clickX, clickY := -1, -1
	for y, line := range box {
		if before, _, ok := strings.Cut(line, "Second"); ok {
			clickX, clickY = len([]rune(before)), y
		}
	}
	if clickY < 0 {
		t.Fatal("rendered palette has no \"Second\" row")
	}

	cmd := p.HandleMouse(tea.MouseClickMsg{X: clickX, Y: clickY, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("clicking a command row should return its action")
	}
	if got := cmd(); got != "second" {
		t.Fatalf("clicked row ran %v, want \"second\"", got)
	}
	if p.IsOpen() {
		t.Fatal("palette should close after running a clicked command")
	}
}

// TestHandleMouseClickOutsideCloses dismisses the palette on a click outside
// its box without running anything.
func TestHandleMouseClickOutsideCloses(t *testing.T) {
	p := New()
	p.Open([]tui.PaletteCommand{{Title: "Only", Action: func() tea.Msg { return "only" }}}, 100, 30)
	if cmd := p.HandleMouse(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft}); cmd != nil {
		t.Fatal("a click outside the palette must not run a command")
	}
	if p.IsOpen() {
		t.Fatal("a click outside the palette should close it")
	}
}

func TestRemoteImagesOfferedOnlyForEmailsThatHaveThem(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	offers := func(v *tui.EmailView) bool {
		for _, c := range BuildCommands(v, nil, nil) {
			if c.Title == "Load remote images" {
				return true
			}
		}
		return false
	}
	plain := tui.NewEmailView(fetcher.Email{Body: "hi", BodyMIMEType: "text/plain"}, 0, 80, 24, tui.MailboxInbox, false)
	if offers(plain) {
		t.Fatal("the palette offers remote images for an email without any")
	}
	remote := tui.NewEmailView(fetcher.Email{Body: `<p>x</p><img src="https://example.com/a.png">`, BodyMIMEType: "text/html"}, 0, 80, 24, tui.MailboxInbox, false)
	if !offers(remote) {
		t.Fatal("the palette does not offer the email's remote images")
	}
}

func TestPaletteIsNotOfferedOnTheLoadingScreen(t *testing.T) {
	if Allowed(tui.NewStatus("Fetching email content...")) {
		t.Fatal("the command palette opens over the loading screen")
	}
}

// TestHoverFollowsPointer hovers a command row of the rendered palette and
// expects it to become the selection that enter runs.
func TestHoverFollowsPointer(t *testing.T) {
	const screenW, screenH = 100, 30
	p := New()
	if p.Hover(10, 10) || p.PointerShape() != "" {
		t.Fatal("a closed palette has nothing to hover")
	}
	p.Open([]tui.PaletteCommand{
		{Title: "First", Action: func() tea.Msg { return "first" }},
		{Title: "Second", Action: func() tea.Msg { return "second" }},
	}, screenW, screenH)

	box := strings.Split(ansi.Strip(p.Render("", screenW, screenH)), "\n")
	x, y := -1, -1
	for row, line := range box {
		if before, _, ok := strings.Cut(line, "Second"); ok {
			x, y = len([]rune(before)), row
		}
	}
	if y < 0 {
		t.Fatal("rendered palette has no \"Second\" row")
	}
	if !p.Hover(x, y) {
		t.Fatal("hovering another command should redraw the palette")
	}
	if p.PointerShape() != "pointer" {
		t.Fatalf("pointer shape over a command = %q", p.PointerShape())
	}
	if got := p.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter})(); got != "second" {
		t.Fatalf("enter after hovering ran %v, want \"second\"", got)
	}
	if p.Hover(-1, -1) || p.PointerShape() != "" {
		t.Fatal("a pointer that left changes nothing and has the default shape")
	}
}

// TestHandleMouseDragsTheScrollbar drags the scrollbar of a long command
// list from the bottom of its track back to the top.
func TestHandleMouseDragsTheScrollbar(t *testing.T) {
	const screenW, screenH = 100, 30
	cmds := make([]tui.PaletteCommand, 0, 30)
	for i := range 30 {
		cmds = append(cmds, tui.PaletteCommand{Title: fmt.Sprintf("Command %02d", i)})
	}
	p := New()
	p.Open(cmds, screenW, screenH)
	lines := strings.Split(ansi.Strip(p.Render("", screenW, screenH)), "\n")
	var x, top, bottom int
	top = -1
	for y, line := range lines {
		if r := []rune(line); strings.Contains(line, "Command") && len(r) > 0 {
			x = len(r) - 1
			if top < 0 {
				top = y
			}
			bottom = y
		}
	}
	if !strings.Contains(lines[top], "Command 00") {
		t.Fatalf("expected the list to start at the first command: %q", lines[top])
	}

	p.HandleMouse(tea.MouseClickMsg{X: x, Y: bottom, Button: tea.MouseLeft})
	if !p.IsOpen() {
		t.Fatal("a click on the scrollbar closed the palette")
	}
	lines = strings.Split(ansi.Strip(p.Render("", screenW, screenH)), "\n")
	if !strings.Contains(lines[bottom], "Command 29") {
		t.Fatalf("clicking the end of the track should show the last command, got %q", lines[bottom])
	}
	p.HandleMouse(tea.MouseMotionMsg{X: x, Y: top, Button: tea.MouseLeft})
	p.HandleMouse(tea.MouseReleaseMsg{X: x, Y: top, Button: tea.MouseLeft})
	lines = strings.Split(ansi.Strip(p.Render("", screenW, screenH)), "\n")
	if !strings.Contains(lines[top], "Command 00") {
		t.Fatalf("dragging the thumb to the top should show the first command, got %q", lines[top])
	}
}

// TestHandleMouseClickOnAKeyHintPressesItsKey clicks the key hints under
// the commands: "enter: run" and "esc: close" press their keys, which the
// root handles as typed (so the palette stays open until it does), and the
// navigation hint, which could not tell which way to move, does nothing.
func TestHandleMouseClickOnAKeyHintPressesItsKey(t *testing.T) {
	const screenW, screenH = 100, 30
	p := New()
	p.Open([]tui.PaletteCommand{{Title: "Only", Action: func() tea.Msg { return "only" }}}, screenW, screenH)
	lines := strings.Split(ansi.Strip(p.Render("", screenW, screenH)), "\n")
	for _, tc := range []struct{ label, press string }{
		{"↑/↓: navigate", ""},
		{"enter: run", "enter"},
		{"esc: close", "esc"},
	} {
		x, y := -1, -1
		for row, line := range lines {
			if i := strings.Index(line, tc.label); i >= 0 {
				x, y = ansi.StringWidth(line[:i]), row
			}
		}
		if y < 0 {
			t.Fatalf("the palette shows no %q hint", tc.label)
		}
		cmd := p.HandleMouse(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
		if !p.IsOpen() {
			t.Fatalf("clicking %q closed the palette", tc.label)
		}
		if tc.press == "" {
			if cmd != nil {
				t.Errorf("clicking %q returned a command", tc.label)
			}
			continue
		}
		if cmd == nil {
			t.Fatalf("clicking %q pressed nothing", tc.label)
		}
		press, ok := cmd().(tui.HintPressMsg)
		if !ok || press.Key.String() != tc.press {
			t.Fatalf("clicking %q sent %#v, want the %s key pressed", tc.label, cmd(), tc.press)
		}
	}
}

func TestExportOffersPlainText(t *testing.T) {
	ev := tui.NewEmailView(fetcher.Email{Subject: "Report", Body: "hi", BodyMIMEType: "text/plain"}, 0, 80, 24, tui.MailboxInbox, false)
	var formats []tui.PaletteCommand
	for _, c := range EmailExportCommands(ev, nil) {
		if c.Title == "Export as…" {
			open, ok := c.Action().(tui.OpenPaletteMsg)
			if !ok {
				t.Fatal("Export as… does not open the format palette")
			}
			formats = open.Commands
		}
	}
	for _, c := range formats {
		if c.Title != "Export as plain text" {
			continue
		}
		msg, ok := c.Action().(tui.GoToSaveFilePickerMsg)
		if !ok {
			t.Fatal("Export as plain text does not open the save picker")
		}
		if msg.Format != "text" || msg.SuggestedName != "Report.txt" {
			t.Fatalf("got format %q and name %q, want text and Report.txt", msg.Format, msg.SuggestedName)
		}
		return
	}
	t.Fatal("the export palette does not offer plain text")
}

func runOpenLinks(t *testing.T, model tea.Model) tea.Msg {
	t.Helper()
	for _, cmd := range BuildCommands(model, nil, nil) {
		if cmd.Title == "Open links…" {
			return cmd.Action()
		}
	}
	t.Fatalf("missing Open links… for %T", model)
	return nil
}

func TestOpenLinksPalette(t *testing.T) {
	const first = "https://one.example/a?x=1&y=2#section"
	const second = "https://two.example/long%20path"
	email := fetcher.Email{UID: 1, AccountID: "a1", BodyMIMEType: "text/html",
		Body: `<a href="https://one.example/a?x=1&amp;y=2#section">Read more</a><a href="` + second + `">Next</a>`}
	ev := tui.NewEmailView(email, 0, 80, 24, tui.MailboxInbox, false)
	fi := tui.NewFolderInbox([]string{"INBOX"}, nil)
	fi.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	fi.SetEmails([]fetcher.Email{email}, nil)
	fi.OpenSplitPreview(email.UID, email.AccountID, &email)
	fi.Update(tui.PreviewBodyFetchedMsg{UID: email.UID, AccountID: email.AccountID, Body: email.Body, BodyMIMEType: email.BodyMIMEType})
	for _, model := range []tea.Model{ev, fi} {
		open, ok := runOpenLinks(t, model).(tui.OpenPaletteMsg)
		if !ok || len(open.Commands) != 2 {
			t.Fatalf("%T: unexpected link palette %v", model, open)
		}
		if title := open.Commands[0].Title; !strings.HasPrefix(title, "one.example") || !strings.Contains(title, "Read more") || !strings.Contains(title, first) {
			t.Errorf("unexpected link title %q", title)
		}
		p := New()
		p.Open(open.Commands, 100, 30)
		for _, want := range []string{first, second} {
			action := p.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			if action == nil || action() != (tui.OpenLinkMsg{URL: want}) {
				t.Fatalf("%T: expected selection %q", model, want)
			}
			p.HandleKey(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		p.Close() // The app handles Escape by closing the palette.
		if p.IsOpen() || p.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter}) != nil {
			t.Fatal("cancelled palette still accepts selection")
		}
	}
}

func TestOpenLinksEmpty(t *testing.T) {
	ev := tui.NewEmailView(fetcher.Email{Body: "hello"}, 0, 80, 24, tui.MailboxInbox, false)
	if msg, ok := runOpenLinks(t, ev).(tui.InfoNotifyMsg); !ok || msg.Message == "" {
		t.Fatal("expected no-links notification")
	}
}
