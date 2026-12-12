package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// composerRows renders c and returns its rows without styling.
func composerRows(t *testing.T, c *Composer) []string {
	t.Helper()
	return strings.Split(ansi.Strip(c.View().Content), "\n")
}

// columnOf returns the column of the first cell of needle in a plain row,
// or -1 when the row does not hold it.
func columnOf(row, needle string) int {
	before, _, ok := strings.Cut(row, needle)
	if !ok {
		return -1
	}
	return ansi.StringWidth(before)
}

// rowWith returns the index of the first row holding needle.
func rowWith(t *testing.T, rows []string, needle string) int {
	t.Helper()
	for i, row := range rows {
		if strings.Contains(row, needle) {
			return i
		}
	}
	t.Fatalf("%q not rendered in\n%s", needle, strings.Join(rows, "\n"))
	return -1
}

// newSizedComposer returns a single-account composer sized w x h.
func newSizedComposer(w, h int) *Composer {
	accounts := []config.Account{{ID: "a1", Name: "Ada", Email: "ada@example.com"}}
	c := NewComposerWithAccounts(accounts, "a1", "", "", "", false)
	c.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return c
}

// On a wide terminal the form is a card of composerCardMaxWidth columns,
// centred, filling the height above the footer row; every row is exactly as
// wide as the terminal and clicks land on what is drawn at the offset.
func TestComposerCardIsCentred(t *testing.T) {
	const w, h = 160, 40
	c := newSizedComposer(w, h)
	rows := composerRows(t, c)
	if len(rows) != h {
		t.Fatalf("rendered %d rows, want %d", len(rows), h)
	}
	for i, row := range rows {
		if got := ansi.StringWidth(row); got != w {
			t.Fatalf("row %d is %d cells wide, want %d: %q", i, got, w, row)
		}
	}
	left := (w - composerCardMaxWidth) / 2
	right := left + composerCardMaxWidth - 1
	for _, corner := range []struct {
		row   int
		glyph string
		col   int
	}{{0, "╭", left}, {0, "╮", right}, {h - 2, "╰", left}, {h - 2, "╯", right}} {
		if got := columnOf(rows[corner.row], corner.glyph); got != corner.col {
			t.Errorf("%s at column %d of row %d, want %d", corner.glyph, got, corner.row, corner.col)
		}
	}
	if !strings.Contains(rows[0], i18nT("composer.new_message")) || !strings.Contains(rows[0], "ada@example.com") {
		t.Errorf("title row should name the mode and the sending account: %q", rows[0])
	}
	// The pill ends one blank cell after its label.
	if end := columnOf(rows[h-1], sendLabel()) + ansi.StringWidth(sendLabel()) + 1; end != right+1 {
		t.Errorf("Send ends at column %d, want it aligned with the card's right edge %d", end, right+1)
	}

	subject := rowWith(t, rows, i18nT("email_view.subject"))
	c.Update(tea.MouseClickMsg{X: 4, Y: subject, Button: tea.MouseLeft})
	if c.focusIndex != focusTo {
		t.Fatalf("a click left of the card focused %d", c.focusIndex)
	}
	c.Update(tea.MouseClickMsg{X: left + 4, Y: subject, Button: tea.MouseLeft})
	if c.focusIndex != focusSubject {
		t.Fatalf("a click on the Subject row focused %d, want %d", c.focusIndex, focusSubject)
	}
	c.Update(tea.MouseClickMsg{X: columnOf(rows[h-1], sendLabel()), Y: h - 1, Button: tea.MouseLeft})
	if c.focusIndex != focusSend {
		t.Fatalf("a click on the Send button focused %d, want %d", c.focusIndex, focusSend)
	}
}

// sendLabel is the Send button's label.
func sendLabel() string { return i18nT("composer.send") }

// Envelope labels are right-aligned in one gutter and every value starts in
// the same column, whatever the label lengths.
func TestComposerLabelGutterAligns(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.toInput.SetValue("to@example.com")
	c.ccInput.SetValue("cc@example.com")
	c.bccInput.SetValue("bcc@example.com")
	c.subjectInput.SetValue("the subject")
	rows := composerRows(t, c)

	fields := []struct{ label, value string }{
		{i18nT("composer.from"), "Ada <ada@example.com>"},
		{i18nT("email_view.to"), "to@example.com"},
		{i18nT("email_view.cc"), "cc@example.com"},
		{i18nT("email_view.bcc"), "bcc@example.com"},
		{i18nT("email_view.subject"), "the subject"},
	}
	labelEnd, valueX := -1, -1
	for _, f := range fields {
		row := rows[rowWith(t, rows, f.value)]
		end := columnOf(row, f.label+"  ") + ansi.StringWidth(f.label)
		x := columnOf(row, f.value)
		if labelEnd == -1 {
			labelEnd, valueX = end, x
		}
		if end != labelEnd || x != valueX {
			t.Errorf("%s: label ends at %d and value starts at %d, want %d and %d:\n%s", f.label, end, x, labelEnd, valueX, row)
		}
	}
	if valueX != labelEnd+composerLabelGap {
		t.Errorf("values start at %d, want %d cells after the labels (%d)", valueX, composerLabelGap, labelEnd)
	}
}

// A click on the Send button sends, exactly like Enter on it.
func TestComposerSendClickSends(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.toInput.SetValue("recipient@example.com")
	c.subjectInput.SetValue("Hello")
	c.bodyInput.SetValue("Body text")
	rows := composerRows(t, c)
	footer := len(rows) - 1
	x := columnOf(rows[footer], sendLabel())
	if x < 0 {
		t.Fatalf("no Send button in the footer row %q", rows[footer])
	}
	_, cmd := c.Update(tea.MouseClickMsg{X: x, Y: footer, Button: tea.MouseLeft})
	if c.focusIndex != focusSend {
		t.Errorf("Send click focused %d, want the Send button", c.focusIndex)
	}
	if cmd == nil {
		t.Fatal("clicking Send returned no command")
	}
	msg, ok := cmd().(SendEmailMsg)
	if !ok {
		t.Fatalf("clicking Send produced %T, want SendEmailMsg", cmd())
	}
	if msg.To != "recipient@example.com" || msg.Subject != "Hello" || msg.Body != "Body text" || msg.AccountID != "a1" {
		t.Fatalf("unexpected message %+v", msg)
	}
}

// With Cc and Bcc hidden the To row ends with a "Cc · Bcc" link whose click
// reveals both rows.
func TestComposerCcBccLinkReveals(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.SetShowCcBcc(false)
	rows := composerRows(t, c)
	link := i18nT("email_view.cc") + " · " + i18nT("email_view.bcc")
	y := rowWith(t, rows, link)
	if to := rowWith(t, rows, i18nT("email_view.to")+"  "); to != y {
		t.Fatalf("the link is on row %d, want the To row %d", y, to)
	}
	if strings.Contains(strings.Join(rows, "\n"), i18nT("composer.cc_placeholder")) {
		t.Fatal("Cc row drawn while hidden")
	}

	c.Update(tea.MouseClickMsg{X: columnOf(rows[y], link) + 1, Y: y, Button: tea.MouseLeft})
	if !c.ccBccVisible() {
		t.Fatal("clicking the link did not reveal Cc and Bcc")
	}
	if c.focusIndex != focusTo {
		t.Errorf("the link moved focus to %d", c.focusIndex)
	}
	rows = composerRows(t, c)
	if strings.Contains(strings.Join(rows, "\n"), link) {
		t.Error("the link is still drawn once the rows are shown")
	}
	rowWith(t, rows, i18nT("composer.cc_placeholder"))
	rowWith(t, rows, i18nT("composer.bcc_placeholder"))
}

// A click on a footer hint presses its key: the command yields a
// HintPressMsg, which the root hands back as the key, so the click goes
// through the same path as typing it.
func TestComposerFooterHintClickPressesKey(t *testing.T) {
	c := newSizedComposer(100, 30)
	rows := composerRows(t, c)
	footer := len(rows) - 1
	cancel := cancelKey() + ": "
	x := columnOf(rows[footer], cancel)
	if x < 0 {
		t.Fatalf("no %q hint in the footer %q", cancel, rows[footer])
	}
	_, cmd := c.Update(tea.MouseClickMsg{X: x + 1, Y: footer, Button: tea.MouseLeft})
	key := hintKey(t, cmd)
	if key.String() != cancelKey() {
		t.Fatalf("hint click pressed %q, want the %q key", key.String(), cancelKey())
	}
	if c.confirmingExit {
		t.Fatal("the click itself must not act; the key press it returns does")
	}
	c.Update(key)
	if !c.confirmingExit {
		t.Fatal("the pressed key did not open the exit confirmation")
	}

	// Neither the plain "Markdown/HTML" note nor moving between the fields
	// ("tab/shift+tab: navigate", a key each way) is one key: clicking
	// them does nothing.
	c.confirmingExit = false
	for _, note := range []string{"Markdown/HTML", "tab/shift+tab"} {
		x := columnOf(rows[footer], note)
		if x < 0 {
			t.Fatalf("no %q in the footer %q", note, rows[footer])
		}
		if _, cmd := c.Update(tea.MouseClickMsg{X: x + 1, Y: footer, Button: tea.MouseLeft}); cmd != nil {
			t.Fatalf("clicking %q returned %#v", note, cmd())
		}
		if c.Hover(x+1, footer) || c.PointerShape() != "" {
			t.Fatalf("%q lights up under the pointer (shape %q)", note, c.PointerShape())
		}
	}
}

// The body has no line limit: bubbles' textarea stops Enter at MaxHeight
// (99 by default) logical lines, which a long forwarded message reaches.
func TestComposerBodyAcceptsManyLines(t *testing.T) {
	c := NewComposer("", "", "", strings.Repeat("line\n", 120)+"end", false)
	c.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	c.setFocusTo(focusBody)
	before := c.bodyInput.LineCount()
	if before != 121 {
		t.Fatalf("body has %d lines, want 121", before)
	}
	c.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	typeComposer(c, "more")
	if got := c.bodyInput.LineCount(); got != before+1 {
		t.Fatalf("Enter on a %d-line body left %d lines", before, got)
	}
	if !strings.HasSuffix(c.GetBody(), "\nmore") {
		t.Fatalf("typing after line %d was lost: %q", before, c.GetBody()[len(c.GetBody())-20:])
	}
}

// The signature is one faint line until it has focus; a click on that line
// focuses it and opens its editor.
func TestComposerSignatureCollapses(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.signatureInput.SetValue("Best regards,\nAda")
	rows := composerRows(t, c)
	y := rowWith(t, rows, "— Best regards,…")
	if strings.Contains(rows[y+1], "Ada") || rowWith(t, rows, signatureLink()) != y {
		t.Fatalf("collapsed signature should be one row:\n%s", strings.Join(rows, "\n"))
	}

	c.Update(tea.MouseClickMsg{X: 10, Y: y, Button: tea.MouseLeft})
	if c.focusIndex != focusSignature {
		t.Fatalf("clicking the signature focused %d", c.focusIndex)
	}
	rows = composerRows(t, c)
	first := rowWith(t, rows, "Best regards,")
	if !strings.Contains(rows[first+1], "Ada") {
		t.Fatalf("open signature should show its lines:\n%s", strings.Join(rows, "\n"))
	}
	if h := c.signatureInput.Height(); h < composerSigMinRows || h > composerSigOpenRows {
		t.Fatalf("open signature editor is %d rows, want %d-%d", h, composerSigMinRows, composerSigOpenRows)
	}
}

// A signature taller than its open editor shows the lines around the caret
// (at the end of the text) in the first frame after a click opens it, not
// its first lines with the caret below them.
func TestComposerSignatureOpensAtTheCaret(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {50, 12}} {
		c := newSizedComposer(size[0], size[1])
		c.signatureInput.SetValue("Best regards\nAda Lovelace\nAnalytical Engines Ltd\n+44 20 7946 0000\nLondon\nLast signature line")
		rows := composerRows(t, c)
		y := rowWith(t, rows, "— Best regards…")
		c.Update(tea.MouseClickMsg{X: 10, Y: y, Button: tea.MouseLeft})
		if c.focusIndex != focusSignature {
			t.Fatalf("%dx%d: clicking the signature focused %d", size[0], size[1], c.focusIndex)
		}
		rows = composerRows(t, c)
		if !strings.Contains(strings.Join(rows, "\n"), "Last signature line") {
			t.Fatalf("%dx%d: the opened signature does not show the caret's line:\n%s", size[0], size[1], strings.Join(rows, "\n"))
		}
	}
}

// With several accounts a click on From opens the account picker, like
// Enter on it.
func TestComposerFromClickOpensAccountPicker(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "a@example.com"}, {ID: "a2", Email: "b@example.com"}}
	c := NewComposerWithAccounts(accounts, "a1", "", "", "", false)
	c.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	rows := composerRows(t, c)
	c.Update(tea.MouseClickMsg{X: 4, Y: rowWith(t, rows, i18nT("composer.from")+"  "), Button: tea.MouseLeft})
	if !c.showAccountPicker || c.focusIndex != focusFrom {
		t.Fatalf("From click: picker open=%v focus=%d", c.showAccountPicker, c.focusIndex)
	}
}

// With several accounts the From row ends with a switch link that opens
// the account picker. On a catch-all account, whose From row holds an
// address to type, a click on the address only focuses it: the link is
// what switches.
func TestComposerSwitchAccountLink(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "a@example.com", CatchAll: true}, {ID: "a2", Email: "b@example.com"}}
	c := NewComposerWithAccounts(accounts, "a1", "", "", "", false)
	c.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	rows := composerRows(t, c)
	link := composerIconSwitch + " " + i18nT("composer.switch_account")
	y := rowWith(t, rows, link)
	if from := rowWith(t, rows, i18nT("composer.from")+"  "); from != y {
		t.Fatalf("the link is on row %d, want the From row %d", y, from)
	}

	c.Update(tea.MouseClickMsg{X: columnOf(rows[y], "a@example.com"), Y: y, Button: tea.MouseLeft})
	if c.focusIndex != focusFrom || c.showAccountPicker {
		t.Fatalf("a click on the address: focus %d, picker open=%v; want From focused and no picker", c.focusIndex, c.showAccountPicker)
	}
	c.setFocusTo(focusSubject)
	c.Update(tea.MouseClickMsg{X: columnOf(rows[y], link) + 2, Y: y, Button: tea.MouseLeft})
	if !c.showAccountPicker || c.focusIndex != focusFrom {
		t.Fatalf("a click on the link: picker open=%v, focus %d", c.showAccountPicker, c.focusIndex)
	}
}

// The card's title names what is being written: the mode the app set with
// SetMode, whatever the content suggests, or, for a composer it did not
// tell (a reopened draft), what its content shows.
func TestComposerCardTitleNamesMode(t *testing.T) {
	forwardBody := "\n\n" + forwardedMessageMarker + "\nFrom: x"
	newTitle := composerIconNew + " " + i18nT("composer.new_message")
	replyTitle := composerIconReply + " " + i18nT("email_view.reply")
	forwardTitle := composerIconForward + " " + i18nT("email_view.forward")
	for _, tc := range []struct {
		name  string
		mode  ComposeMode
		body  string
		reply bool // the composer knows the message it answers
		want  string
	}{
		{"new", ComposeNew, "", false, newTitle},
		{"reply", ComposeReply, "", false, replyTitle},
		{"forward", ComposeForward, "", false, forwardTitle},
		{"new message quoting a forward", ComposeNew, forwardBody, false, newTitle},
		{"forward of a reply", ComposeForward, "", true, forwardTitle},
		{"unset", composeModeUnset, "", false, newTitle},
		{"unset with a reply context", composeModeUnset, "", true, replyTitle},
		{"unset with a forwarded body", composeModeUnset, forwardBody, false, forwardTitle},
	} {
		c := NewComposer("", "", "hi", tc.body, false)
		if tc.reply {
			c.SetReplyContext("<id@example.com>", nil)
		}
		if tc.mode != composeModeUnset {
			c.SetMode(tc.mode)
		}
		c.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		if title := composerRows(t, c)[0]; !strings.Contains(title, "╭─ "+tc.want+" ") {
			t.Errorf("%s: title %q, want it to read %q", tc.name, title, tc.want)
		}
	}
}

// Small areas drop the card's border and centring but keep the labels and
// every row exactly as wide as the area.
func TestComposerSmallAreaDropsCard(t *testing.T) {
	const w, h = 50, 16
	c := newSizedComposer(w, h)
	rows := composerRows(t, c)
	if len(rows) != h {
		t.Fatalf("rendered %d rows, want %d", len(rows), h)
	}
	for i, row := range rows {
		if strings.ContainsAny(row, "╭╮╰╯│") {
			t.Fatalf("row %d still has a border: %q", i, row)
		}
		if got := ansi.StringWidth(row); got != w {
			t.Fatalf("row %d is %d cells wide, want %d", i, got, w)
		}
	}
	subject := rowWith(t, rows, i18nT("email_view.subject"))
	c.Update(tea.MouseClickMsg{X: 4, Y: subject, Button: tea.MouseLeft})
	if c.focusIndex != focusSubject {
		t.Fatalf("a click on the Subject row focused %d", c.focusIndex)
	}
}
