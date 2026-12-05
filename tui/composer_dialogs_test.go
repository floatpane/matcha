package tui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// newDialogComposer returns a composer with two accounts sized w x h.
func newDialogComposer(w, h int) *Composer {
	accounts := []config.Account{
		{ID: "a1", Name: "Ada", Email: "a@example.com"},
		{ID: "a2", Name: "Grace", Email: "b@example.com"},
	}
	c := NewComposerWithAccounts(accounts, "a1", "grace@example.com", "Launch", "", false)
	c.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return c
}

// clickText clicks the first cell of the first drawn needle (after skip
// rows) and returns the command the click produced.
func clickText(t *testing.T, c *Composer, needle string, skip int) tea.Cmd {
	t.Helper()
	rows := composerRows(t, c)
	y := skip + rowWith(t, rows[skip:], needle)
	_, cmd := c.Update(tea.MouseClickMsg{X: columnOf(rows[y], needle), Y: y, Button: tea.MouseLeft})
	return cmd
}

// dialogTop is the first row of the dialog box: the first row that opens
// a box after the card's own top border.
func dialogTop(t *testing.T, rows []string) int {
	t.Helper()
	return 1 + rowWith(t, rows[1:], "╭")
}

// Every dialog is a panel centred over the form, which stays on screen
// around it, and the frame still fits the area exactly.
func TestComposerDialogsDrawOverTheForm(t *testing.T) {
	open := map[string]func(c *Composer){
		"exit":    func(c *Composer) { c.confirmingExit = true },
		"wkd":     func(c *Composer) { c.wkdConfirmRecipients = []string{"x@example.com"} },
		"picker":  func(c *Composer) { c.openAccountPicker() },
		"prompt":  func(c *Composer) { c.ShowPluginPrompt("Target language?") },
		"nothing": func(*Composer) {},
	}
	for name, setup := range open {
		c := newDialogComposer(120, 40)
		setup(c)
		view := c.View().Content
		assertFits(t, name, view, 120, 40)
		rows := strings.Split(ansi.Strip(view), "\n")
		if !strings.Contains(rows[0], "╭─ "+composerIconNew) || !strings.Contains(rows[len(rows)-1], i18nT("composer.send")) {
			t.Fatalf("%s: the form is not drawn behind the dialog:\n%s", name, strings.Join(rows, "\n"))
		}
		if name == "nothing" {
			continue
		}
		top := dialogTop(t, rows)
		left, right := columnOf(rows[top], "╭"), columnOf(rows[top], "╮")
		if want := (120 - (right - left + 1)) / 2; left != want {
			t.Fatalf("%s: dialog at columns %d..%d, want it to start at %d:\n%s", name, left, right, want, strings.Join(rows, "\n"))
		}
	}
}

// The dialogs' buttons and the account rows answer them with a click, as
// their keys do; a click on the rest of the box does nothing.
func TestComposerDialogButtonsClickable(t *testing.T) {
	yes, no := i18nT("common.yes"), i18nT("common.no")

	c := newDialogComposer(100, 30)
	c.confirmingExit = true
	c.View()
	clickText(t, c, i18nT("composer.exit_confirm")[:10], 1)
	if !c.confirmingExit {
		t.Fatal("a click on the dialog's text closed it")
	}
	cmd := clickText(t, c, " "+yes+" ", 1)
	if cmd == nil {
		t.Fatal("clicking Yes did nothing")
	}
	if _, ok := cmd().(DiscardDraftMsg); !ok {
		t.Fatalf("clicking Yes returned %T, want DiscardDraftMsg", cmd())
	}
	clickText(t, c, " "+no+" ", 1)
	if c.confirmingExit {
		t.Fatal("clicking No left the exit dialog open")
	}

	c.wkdConfirmRecipients = []string{"x@example.com"}
	c.View()
	clickText(t, c, " "+no+" ", 1)
	if c.wkdConfirmRecipients != nil || c.encryptPGP || c.enablePGPAfterInstall {
		t.Fatal("clicking No in the WKD dialog must drop the download")
	}
	c.wkdConfirmRecipients = []string{"x@example.com"}
	c.View()
	if cmd := clickText(t, c, " "+yes+" ", 1); cmd == nil || c.wkdConfirmRecipients != nil || !c.enablePGPAfterInstall {
		t.Fatal("clicking Yes in the WKD dialog must start the download")
	}

	c.ShowPluginPrompt("Target language?")
	typeComposer(c, "de")
	c.View()
	cmd = clickText(t, c, " "+i18nT("common.ok")+" ", 1)
	if msg, ok := cmd().(PluginPromptSubmitMsg); !ok || msg.Value != "de" || c.showPluginPrompt {
		t.Fatalf("clicking OK: %#v, prompt open=%v", cmd(), c.showPluginPrompt)
	}
	c.ShowPluginPrompt("Target language?")
	c.View()
	cmd = clickText(t, c, " "+i18nT("common.cancel")+" ", 1)
	if _, ok := cmd().(PluginPromptCancelMsg); !ok || c.showPluginPrompt {
		t.Fatalf("clicking Cancel: %#v, prompt open=%v", cmd(), c.showPluginPrompt)
	}

	c.openAccountPicker()
	c.View()
	clickText(t, c, "b@example.com", 2) // under the From row, which shows a@
	if c.showAccountPicker || c.GetSelectedAccountID() != "a2" {
		t.Fatalf("clicking an account: picker open=%v account=%q", c.showAccountPicker, c.GetSelectedAccountID())
	}
}

// A click outside a dialog cancels it, as esc does, and never reaches the
// form behind it. A dialog that no frame has shown yet ignores clicks.
func TestComposerDialogClickOutsideCancels(t *testing.T) {
	c := newDialogComposer(120, 40)
	focus := c.focusIndex
	subject := rowWith(t, composerRows(t, c), i18nT("email_view.subject"))

	// Column 0 is beside the centred card: nothing to click there.
	c.confirmingExit = true
	c.Update(tea.MouseClickMsg{X: 0, Y: subject, Button: tea.MouseLeft})
	if !c.confirmingExit {
		t.Fatal("a click aimed at the form closed a dialog that was not drawn yet")
	}
	c.View()
	c.Update(tea.MouseClickMsg{X: 8, Y: subject, Button: tea.MouseLeft})
	if c.confirmingExit || c.focusIndex != focus {
		t.Fatalf("click outside: dialog open=%v, focus %d -> %d", c.confirmingExit, focus, c.focusIndex)
	}

	c.openAccountPicker()
	c.moveAccountCursor(1)
	c.View()
	c.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if c.showAccountPicker || c.GetSelectedAccountID() != "a1" {
		t.Fatalf("click outside the picker: open=%v account=%q", c.showAccountPicker, c.GetSelectedAccountID())
	}

	c.wkdConfirmRecipients = []string{"x@example.com"}
	c.View()
	c.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if c.wkdConfirmRecipients != nil || c.enablePGPAfterInstall {
		t.Fatal("a click outside the WKD dialog must decline it")
	}
}

// Hover over a dialog only restyles its buttons and rows: the text and the
// click targets stay, the form behind takes no hover, and Hover reports a
// change only when the pointer moves onto another button or row.
func TestComposerDialogHover(t *testing.T) {
	c := newDialogComposer(100, 30)
	c.openAccountPicker()
	c.View()
	c.confirmingExit = true // shows once the picker closes
	rows := composerRows(t, c)
	hits := slices.Clone(c.rowHits)
	y := rowWith(t, rows[2:], "b@example.com") + 2
	x := columnOf(rows[y], "b@example.com")

	idle := c.View().Content
	if !c.Hover(x, y) {
		t.Fatal("hovering another account did not change the frame")
	}
	if got := c.View().Content; got == idle || ansi.Strip(got) != ansi.Strip(idle) {
		t.Fatal("hovering an account must shade its row and change nothing else")
	}
	if !reflect.DeepEqual(c.rowHits, hits) {
		t.Fatal("hover changed the click targets")
	}
	if c.Hover(x+1, y) {
		t.Fatal("moving along the hovered row reported a change")
	}
	if c.PointerShape() != "pointer" {
		t.Fatalf("pointer shape over an account = %q", c.PointerShape())
	}
	highlighted := rowWith(t, rows[2:], "a@example.com") + 2
	if !c.Hover(x, highlighted) {
		t.Fatal("leaving the hovered account did not change the frame")
	}
	if c.View().Content != idle {
		t.Fatal("the highlighted account has no hover look")
	}

	c.showAccountPicker = false
	rows = composerRows(t, c)
	no := " " + i18nT("common.no") + " "
	by := dialogTop(t, rows) + rowWith(t, rows[dialogTop(t, rows):], no)
	if !c.Hover(columnOf(rows[by], no), by) || c.PointerShape() != "pointer" {
		t.Fatal("hovering No did not light it up")
	}
}

// The form behind a dialog is drawn faded and takes no hover, even in the
// first frame of the dialog, when the pointer still rests on a part of the
// form (here an attachment chip, whose ✕ shows only under the pointer).
func TestComposerFormBehindDialogTakesNoHover(t *testing.T) {
	c := composerWithAttachments(t, 100, 30)
	rows := composerRows(t, c)
	y := rowWith(t, rows, "a.txt")
	c.Hover(columnOf(rows[y], "a.txt"), y)
	if !strings.Contains(ansi.Strip(c.View().Content), "✕") {
		t.Fatal("hovering an attachment chip did not show its ✕")
	}
	c.confirmingExit = true
	view := ansi.Strip(c.View().Content)
	if strings.Contains(view, "✕") || !strings.Contains(view, "a.txt") {
		t.Fatalf("the form behind the dialog kept the chip's hover:\n%s", view)
	}
}

// A list of recipients without keys taller than the WKD dialog is cut
// short, its last row counting the ones left out, so the dialog still says
// what is missing and what Yes does.
func TestComposerWKDDialogKeepsTheQuestion(t *testing.T) {
	const total = 20
	c := newDialogComposer(80, 24)
	for i := range total {
		c.wkdConfirmRecipients = append(c.wkdConfirmRecipients, fmt.Sprintf("r%02d@example.com", i))
	}
	view := c.View().Content
	assertFits(t, "wkd 80x24", view, 80, 24)
	rows := strings.Split(ansi.Strip(view), "\n")
	// The dialog's columns, from its bottom border; the form shows around.
	keys := rowWith(t, rows, confirmDialogKeys)
	left, right := columnOf(rows[keys], "╰"), columnOf(rows[keys], "╯")
	box := make([]string, len(rows))
	for i, row := range rows {
		box[i] = ansi.Cut(row, left, right+1)
	}

	intro := rowWith(t, box, i18nT("composer.wkd_missing"))
	more := rowWith(t, box, "… +")
	ask := rowWith(t, box, i18nT("composer.wkd_download"))
	buttons := rowWith(t, box, " "+i18nT("common.yes")+" ")
	if intro >= more || more >= ask || ask >= buttons {
		t.Fatalf("rows intro %d, count %d, question %d, buttons %d are out of order:\n%s", intro, more, ask, buttons, strings.Join(box, "\n"))
	}
	shown := 0
	for _, row := range box[intro:more] {
		if strings.Contains(row, "• r") {
			shown++
		}
	}
	var omitted int
	if _, err := fmt.Sscanf(box[more][strings.Index(box[more], "… +")+len("… +"):], "%d", &omitted); err != nil {
		t.Fatalf("no count in %q: %v", box[more], err)
	}
	if shown == 0 || shown+omitted != total {
		t.Fatalf("%d recipients listed and %d counted, want %d in all", shown, omitted, total)
	}

	// Without a size the dialog is as tall as it needs: every recipient.
	unsized := NewComposer("", "", "", "", false)
	unsized.wkdConfirmRecipients = c.wkdConfirmRecipients
	view = ansi.Strip(unsized.View().Content)
	if n := strings.Count(view, "• r"); n != total || strings.Contains(view, "… +") {
		t.Fatalf("an unsized WKD dialog lists %d of %d recipients:\n%s", n, total, view)
	}
}

// The account picker scrolls with its highlight when the list is taller
// than the area, and the wheel moves the highlight.
func TestComposerAccountPickerScrolls(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	accounts := make([]config.Account, 0, len(ids))
	for _, id := range ids {
		accounts = append(accounts, config.Account{ID: id, Email: id + "@example.com"})
	}
	c := NewComposerWithAccounts(accounts, "a", "", "", "", false)
	c.Update(tea.WindowSizeMsg{Width: 80, Height: 8})
	c.openAccountPicker()
	for range 9 {
		c.Update(tea.MouseWheelMsg{X: 40, Y: 4, Button: tea.MouseWheelDown})
	}
	if c.accountPickerCursor != 9 {
		t.Fatalf("the wheel moved the highlight to %d, want 9", c.accountPickerCursor)
	}
	view := ansi.Strip(c.View().Content)
	assertFits(t, "picker 80x8", c.View().Content, 80, 8)
	if !strings.Contains(view, "j@example.com") || !strings.Contains(view, "10/10") {
		t.Fatalf("the highlighted last account is not in view:\n%s", view)
	}
	c.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if c.GetSelectedAccountID() != "j" {
		t.Fatalf("enter picked %q", c.GetSelectedAccountID())
	}
}
