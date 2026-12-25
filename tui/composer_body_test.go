package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/spellcheck"
)

// newTestSpellChecker returns a spelling checker that knows only words.
func newTestSpellChecker(t *testing.T, words ...string) *spellcheck.Checker {
	t.Helper()
	dict := filepath.Join(t.TempDir(), "en.dic")
	content := strconv.Itoa(len(words)) + "\n" + strings.Join(words, "\n") + "\n"
	if err := os.WriteFile(dict, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	checker := spellcheck.NewChecker()
	if err := checker.Load(dict, "en"); err != nil {
		t.Fatal(err)
	}
	return checker
}

// A click lands on the clicked character also in an editor the layout never
// resizes: a 36-column composer gives the body the 34 columns a new textarea
// already has, so only its constructor can have dropped the default prompt's
// two columns from the click mapping.
func TestComposerBodyClickInUnresizedEditor(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Name: "Ada", Email: "ada@example.com"}}
	c := NewComposerWithAccounts(accounts, "a1", "", "", "hello world", false)
	c.SetShowCcBcc(false)
	c.Update(tea.WindowSizeMsg{Width: 36, Height: 16})
	rows := composerRows(t, c)
	y := rowWith(t, rows, "hello world")
	for _, tc := range []struct {
		needle string
		col    int
	}{{"world", 6}, {"ello", 1}} {
		c.Update(tea.MouseClickMsg{X: columnOf(rows[y], tc.needle), Y: y, Button: tea.MouseLeft})
		if c.bodyInput.Line() != 0 || c.bodyInput.Column() != tc.col {
			t.Errorf("a click on %q put the caret at %d:%d, want 0:%d", tc.needle, c.bodyInput.Line(), c.bodyInput.Column(), tc.col)
		}
	}
}

// PgUp and PgDn move the body's caret a window's height and scroll the
// window as far, so the caret keeps its row on screen; at the ends of the
// text they stop on the first and the last line.
func TestComposerBodyPageKeys(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.setFocusTo(focusBody)
	c.SetBody(numberedLines(300))
	c.bodyInput.MoveToBegin()
	for range 150 {
		c.bodyInput.CursorDown()
	}
	_ = c.View() // the window follows the caret: it is on the last row
	for range 2 {
		c.Update(tea.MouseWheelMsg{X: c.bodyX, Y: c.bodyRow, Button: tea.MouseWheelDown})
	}
	_ = c.View()
	h, row := c.bodyH, 150-c.bodyScroll
	if row <= 0 || row >= h {
		t.Fatalf("setup: the caret is on window row %d of %d", row, h)
	}

	pgUp, pgDown := tea.KeyPressMsg{Code: tea.KeyPgUp}, tea.KeyPressMsg{Code: tea.KeyPgDown}
	c.Update(pgUp)
	_ = c.View()
	if got := c.bodyInput.Line(); got != 150-h {
		t.Fatalf("PgUp from line 150 went to line %d, want %d", got, 150-h)
	}
	if got := c.bodyInput.Line() - c.bodyScroll; got != row {
		t.Fatalf("PgUp moved the caret from window row %d to %d", row, got)
	}
	c.Update(pgDown)
	_ = c.View()
	if got := c.bodyInput.Line(); got != 150 || got-c.bodyScroll != row {
		t.Fatalf("PgDn went to line %d on window row %d, want line 150 on row %d", got, got-c.bodyScroll, row)
	}

	for range 300 / h {
		c.Update(pgUp)
	}
	_ = c.View()
	if c.bodyInput.Line() != 0 || c.bodyScroll != 0 {
		t.Fatalf("paging up to the top left line %d at offset %d", c.bodyInput.Line(), c.bodyScroll)
	}
	for range 300/h + 1 {
		c.Update(pgDown)
	}
	_ = c.View()
	if c.bodyInput.Line() != 299 || c.bodyScroll != c.maxBodyScroll() {
		t.Fatalf("paging down to the end left line %d at offset %d of %d", c.bodyInput.Line(), c.bodyScroll, c.maxBodyScroll())
	}
}

// Scrolling the caret out of the body window closes the spelling or emoji
// popup open at it: keys never act on a popup nobody can see, so Tab moves
// on to the signature and leaves the word as typed.
func TestComposerScrolledAwayPopupCloses(t *testing.T) {
	for _, tc := range []struct{ name, typed string }{{"spelling", "wrold"}, {"emoji", ":smi"}} {
		t.Run(tc.name, func(t *testing.T) {
			c := newSizedComposer(100, 30)
			c.spellChecker = newTestSpellChecker(t, "hello", "world")
			c.setFocusTo(focusBody)
			c.SetBody(numberedLines(60) + "\n")
			typeComposer(c, tc.typed)
			_ = c.View()
			if !c.spellShow && !c.emojiShow {
				t.Fatalf("typing %q opened no popup", tc.typed)
			}
			body := c.GetBody()
			for range c.bodyH/composerWheelRows + 1 {
				c.Update(tea.MouseWheelMsg{X: c.bodyX, Y: c.bodyRow, Button: tea.MouseWheelUp})
			}
			if c.spellShow || c.emojiShow {
				t.Fatal("the popup stayed open with the caret scrolled out of view")
			}
			c.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			if c.focusIndex != focusSignature {
				t.Fatalf("Tab focused %d, want the signature", c.focusIndex)
			}
			if got := c.GetBody(); got != body {
				t.Fatalf("Tab changed the body's end from %q to %q", body[len(body)-8:], got[len(got)-8:])
			}
		})
	}
}

// The body's rendering is reused while the editor stays as it was, and
// drawn again after any change to it, also one that leaves the caret where
// it was.
func TestComposerBodyViewFollowsEdits(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.setFocusTo(focusBody)
	typeComposer(c, "abc")
	_ = c.View()
	rendered := &c.bodyView[0]
	c.Hover(c.bodyX+1, c.bodyRow)
	_ = c.View()
	if &c.bodyView[0] != rendered {
		t.Fatal("a frame that left the body as it was rendered it again")
	}

	c.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	typeComposer(c, "x") // the caret is back where it was
	if row := composerRows(t, c)[c.bodyRow]; !strings.Contains(row, "abx") {
		t.Fatalf("after an edit the body shows %q, want abx", row)
	}

	c.SetBody("helo")
	_ = c.View()
	c.spellShow, c.spellSuggestions = true, []string{"help"}
	c.spellWord, c.spellWordOnLine, c.spellWordLineStart, c.spellWordLineEnd = "helo", 0, 0, 4
	c.acceptSpellSuggestion() // as long as the word: the caret stays
	if row := composerRows(t, c)[c.bodyRow]; !strings.Contains(row, "help") {
		t.Fatalf("after accepting a suggestion the body shows %q, want help", row)
	}
}

// Without the card (a narrow composer) the body's scrollbar takes the last
// column of the body rows, and works there as it does on the card's border.
func TestComposerBareBodyScrollbar(t *testing.T) {
	c := newSizedComposer(50, 30)
	c.setFocusTo(focusBody)
	c.SetBody(numberedLines(60))
	rows := composerRows(t, c)
	const barX = 49 // the last column: the bare form fills the width
	last := c.bodyRow + c.bodyH - 1
	for y := c.bodyRow; y <= last; y++ {
		if cell := string([]rune(rows[y])[barX]); cell != scrollTrackGlyph && cell != scrollThumbGlyph {
			t.Fatalf("row %d ends in %q, want the scrollbar:\n%s", y, cell, strings.Join(rows, "\n"))
		}
	}
	if cell := string([]rune(rows[c.bodyRow-1])[barX]); cell == scrollTrackGlyph || cell == scrollThumbGlyph {
		t.Fatalf("the row above the body ends in the scrollbar's %q", cell)
	}
	if hit, ok := c.hitAt(barX, c.bodyRow); !ok || hit.kind != hitScrollTrack {
		t.Fatalf("the scrollbar is not clickable: %+v %v", hit, ok)
	}

	line, col := c.bodyInput.Line(), c.bodyInput.Column()
	c.Update(tea.MouseClickMsg{X: barX, Y: c.bodyRow, Button: tea.MouseLeft})
	if c.bodyScroll != 0 {
		t.Fatalf("a click at the top of the track scrolled to %d, want 0", c.bodyScroll)
	}
	c.Update(tea.MouseMotionMsg{X: barX, Y: last, Button: tea.MouseLeft})
	if c.bodyScroll != c.maxBodyScroll() {
		t.Fatalf("dragging the thumb to the bottom scrolled to %d, want %d", c.bodyScroll, c.maxBodyScroll())
	}
	c.Update(tea.MouseReleaseMsg{X: barX, Y: last, Button: tea.MouseLeft})
	if c.bodyInput.Line() != line || c.bodyInput.Column() != col {
		t.Fatal("scrolling with the scrollbar moved the caret")
	}
}

// A popup with no room under the caret above the footer opens above the
// caret instead, right over its row, and its entries stay clickable there.
func TestComposerBodyPopupFlipsAboveCaret(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.setFocusTo(focusBody)
	c.SetBody(numberedLines(60) + "\nhelo")
	c.spellShow, c.spellSuggestions = true, []string{"hello", "help", "held", "hell", "helm"}
	c.spellWord, c.spellWordOnLine, c.spellWordLineStart, c.spellWordLineEnd = "helo", 60, 0, 4
	rows := composerRows(t, c)
	caretRow := c.bodyRow + c.bodyH - 1
	if !strings.Contains(rows[caretRow], "helo") {
		t.Fatalf("setup: the caret's line is not on the last body row:\n%s", strings.Join(rows, "\n"))
	}
	top, bottom := rowWith(t, rows, "abc hello"), rowWith(t, rows, "abc helm")
	if bottom != caretRow-2 || !strings.Contains(rows[caretRow-1], "╰") {
		t.Fatalf("the popup spans rows %d..%d, want its box to end right above the caret's row %d:\n%s", top, bottom, caretRow, strings.Join(rows, "\n"))
	}
	c.Update(tea.MouseClickMsg{X: columnOf(rows[top+1], "help"), Y: top + 1, Button: tea.MouseLeft})
	if got := c.GetBody(); !strings.HasSuffix(got, "\nhelp") {
		t.Fatalf("clicking help left the body ending in %q", got[len(got)-6:])
	}
}

// An empty body shows its placeholder, which is not checked for spelling:
// its first letter is styled apart, and the rest of the word would be
// underlined as misspelled. Typed text is checked as before.
func TestComposerPlaceholderIsNotSpellchecked(t *testing.T) {
	c := newSizedComposer(100, 30)
	// The dictionary knows every letter of the placeholder, so its words
	// are checked; "ompose", what follows the caret's "C", is no word.
	c.spellChecker = newTestSpellChecker(t, "compose", "your", "message", "hello", "world")
	c.setFocusTo(focusBody)
	const underline = "\x1b[4:4"
	if view := c.View().Content; strings.Contains(view, underline) {
		t.Fatalf("the empty body's placeholder is underlined as misspelled:\n%q", view)
	}
	typeComposer(c, "hello wrold ")
	if view := c.View().Content; !strings.Contains(view, underline) {
		t.Fatal("a misspelled word typed in the body is not underlined")
	}
}

// The editor takes "\r\n", which links, files and pasted text can have, for
// two line breaks.
func TestBodyKeepsWindowsLineBreaks(t *testing.T) {
	c := NewComposer("", "", "", "one\r\ntwo", true)
	if got := c.GetBody(); got != "one\ntwo" {
		t.Errorf("a new email has the body %q", got)
	}
	c.SetBody("a\r\nb")
	if got := c.GetBody(); got != "a\nb" {
		t.Errorf("SetBody made it %q", got)
	}
	c.setFocusTo(focusBody)
	c.Update(tea.PasteMsg{Content: "\r\nc"})
	if got := c.GetBody(); got != "a\nb\nc" {
		t.Errorf("pasting made it %q", got)
	}
}
