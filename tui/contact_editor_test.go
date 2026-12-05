package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// Regression: a terminal narrower than 4 columns gave the inputs a negative
// width and bubbles' textinput panicked rendering its placeholder.
func TestEditorsTinyWindowNoPanic(t *testing.T) {
	for w := 0; w <= 5; w++ {
		ce := NewContactEditor()
		ce.Update(tea.WindowSizeMsg{Width: w, Height: 3})
		_ = ce.View()

		ml := NewMailingListEditor()
		ml.Update(tea.WindowSizeMsg{Width: w, Height: 3})
		_ = ml.View()
	}
}

// Regression: with suggestions open, j/k were swallowed as navigation keys,
// so addresses containing those letters could not be typed.
func TestContactEditorSuggestionsDoNotEatLetters(t *testing.T) {
	ce := NewContactEditor()
	ce.focus = 1
	ce.nameInput.Blur()
	ce.emailInput.Focus()
	ce.emailInput.SetValue("ma")
	ce.lastEmailValue = "ma"
	ce.suggestions = []config.Contact{{Email: "mark@example.com"}, {Email: "mary@example.com"}}
	ce.showSuggestions = true

	for _, r := range "jk" {
		ce.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if got := ce.emailInput.Value(); got != "majk" {
		t.Fatalf("email = %q, want %q", got, "majk")
	}
}

func TestContactEditorDownSwitchesFields(t *testing.T) {
	ce := NewContactEditor()
	ce.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if ce.focus != 1 {
		t.Fatalf("focus after down = %d, want 1", ce.focus)
	}
}

// Every editor fills the window exactly at any size, with its inputs and
// text area never sized below one cell however small the window.
func TestEditorsClampAtTinySizes(t *testing.T) {
	for w := 0; w <= 8; w++ {
		for h := 0; h <= 6; h++ {
			name := fmt.Sprintf("@%dx%d", w, h)
			size := tea.WindowSizeMsg{Width: w, Height: h}

			ce := NewContactEditor()
			ce.Update(size)
			ml := NewMailingListEditor()
			ml.Update(size)
			se := NewSignatureEditor("")
			se.Update(size)

			if ce.nameInput.Width() < 1 || ce.emailInput.Width() < 1 || ml.nameInput.Width() < 1 || ml.addrInput.Width() < 1 {
				t.Errorf("%s: an input got a width below one cell", name)
			}
			if se.textarea.Width() < 1 || se.textarea.Height() < 1 {
				t.Errorf("%s: text area %dx%d", name, se.textarea.Width(), se.textarea.Height())
			}
			if w > 0 && h > 0 {
				assertFillsScreen(t, "contact "+name, ce.View().Content, w, h)
				assertFillsScreen(t, "mailing list "+name, ml.View().Content, w, h)
				assertFillsScreen(t, "signature "+name, se.View().Content, w, h)
			}
		}
	}
}

// The signature editor's text area takes the card's rows, all of them but
// the note's, instead of leaving rows of the screen unused, and its whole
// width: the card frames the text, so no prompt bar or line number comes
// before it.
func TestSignatureEditorFillsCard(t *testing.T) {
	se := NewSignatureEditor("")
	se.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	l := se.layout()
	if l.screen.cardH != 23 {
		t.Fatalf("card is %d rows, want every row above the footer (23)", l.screen.cardH)
	}
	if want := l.innerH - signatureNoteRows; se.textarea.Height() != want {
		t.Fatalf("text area is %d rows, want %d", se.textarea.Height(), want)
	}
	if se.textarea.Width() != l.innerW {
		t.Fatalf("text area is %d cells wide, want the card's rows (%d)", se.textarea.Width(), l.innerW)
	}
	se.textarea.SetValue("Best regards")
	view := se.View().Content
	assertFillsScreen(t, "signature 80x24", view, 80, 24)
	row := strippedRows(view)[l.innerY+signatureNoteRows]
	if got := ansi.Cut(row, l.innerX, l.innerX+len("Best regards")); got != "Best regards" {
		t.Fatalf("text row = %q, want the text from the card's first column", row)
	}
}

// The notes of the signature and mailing list editors are drawn whole on a
// wide card and end in an ellipsis on one too narrow for them, rather than
// stopping mid-word at the border without a mark.
func TestEditorNotesEndInEllipsisWhenCut(t *testing.T) {
	for _, w := range []int{80, 40, 30} {
		size := tea.WindowSizeMsg{Width: w, Height: 24}
		se := NewSignatureEditor("")
		se.Update(size)
		sl := se.layout()
		row := strippedRows(se.View().Content)[sl.innerY]
		assertNoteFits(t, fmt.Sprintf("signature @%d", w), ansi.Cut(row, sl.innerX, sl.innerX+sl.innerW),
			overriddenT("editor.signature_note"), sl.innerW, w == 80)

		ml := NewMailingListEditor()
		ml.Update(size)
		ll := ml.layout()
		x := ll.innerX + formValueX(ll.gutter)
		row = strippedRows(ml.View().Content)[ll.innerY+2]
		assertNoteFits(t, fmt.Sprintf("mailing list @%d", w), ansi.Cut(row, x, ll.innerX+ll.innerW),
			overriddenT("editor.addresses_note"), ll.innerX+ll.innerW-x, w == 80)
	}
}

// assertNoteFits checks the note drawn in a room cells wide: the whole note
// when it fits (as it must when whole is set), else its start and an
// ellipsis within the room.
func assertNoteFits(t *testing.T, name, drawn, note string, room int, whole bool) {
	t.Helper()
	drawn = strings.TrimRight(drawn, " ")
	if ansi.StringWidth(note) <= room {
		if drawn != note {
			t.Errorf("%s: note drawn %q, want %q", name, drawn, note)
		}
		return
	}
	if whole {
		t.Errorf("%s: the note %q should fit %d cells", name, note, room)
	}
	if !strings.HasSuffix(drawn, "…") || !strings.HasPrefix(note, strings.TrimSuffix(drawn, "…")) || ansi.StringWidth(drawn) > room {
		t.Errorf("%s: note drawn %q in %d cells, want the start of %q and an ellipsis", name, drawn, room, note)
	}
}

// sizedContactEditor returns a contact editor drawn at 80x24 with the email
// field focused and two suggestions shown.
func sizedContactEditor() *ContactEditor {
	ce := NewContactEditor()
	ce.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	ce.focusField(1)
	ce.emailInput.SetValue("ma")
	ce.lastEmailValue = "ma"
	ce.suggestions = []config.Contact{{Email: "mark@example.com"}, {Email: "mary@example.com"}}
	ce.showSuggestions = true
	return ce
}

func TestContactSuggestionClickAccepts(t *testing.T) {
	ce := sizedContactEditor()
	l := ce.layout()
	if l.shown != 2 {
		t.Fatalf("%d suggestions drawn, want 2", l.shown)
	}
	rows := strippedRows(ce.View().Content)
	if !strings.Contains(rows[l.rowsY+1], "mary@example.com") {
		t.Fatalf("row %d = %q, want the second suggestion", l.rowsY+1, rows[l.rowsY+1])
	}
	ce.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.rowsX + 2, Y: l.rowsY + 1})
	if got := ce.emailInput.Value(); got != "mary@example.com" {
		t.Fatalf("email = %q, want the clicked suggestion", got)
	}
	if ce.showSuggestions {
		t.Fatal("suggestions still shown after accepting one")
	}
}

// The email field stays put while suggestions come and go with the keys
// typed: the card grows downward from where it sits with its two fields,
// and on a short screen the box shows what fits there, the selected
// suggestion always among them.
func TestContactEditorFieldStaysPut(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}, {80, 12}} {
		w, h := sz[0], sz[1]
		ce := NewContactEditor()
		ce.Update(tea.WindowSizeMsg{Width: w, Height: h})
		ce.focusField(1)
		emailY := ce.layout().innerY + 1
		for _, n := range []int{0, 2, 5, 1, 0} {
			name := fmt.Sprintf("@%dx%d with %d suggestions", w, h, n)
			ce.suggestions = make([]config.Contact, n)
			for i := range ce.suggestions {
				ce.suggestions[i].Email = fmt.Sprintf("contact%d@example.com", i)
			}
			ce.showSuggestions = n > 0
			ce.selectedSuggestion = max(0, n-1)
			l := ce.layout()
			if got := l.innerY + 1; got != emailY {
				t.Errorf("%s: email field on row %d, want %d", name, got, emailY)
			}
			view := ce.View().Content
			assertFillsScreen(t, name, view, w, h)
			if row := strippedRows(view)[emailY]; !strings.Contains(row, overriddenT("editor.email_label")) {
				t.Errorf("%s: row %d = %q, want the email field", name, emailY, row)
			}
			if n == 0 {
				continue
			}
			if h >= 24 && l.shown != n {
				t.Errorf("%s: %d suggestions drawn, want all %d", name, l.shown, n)
			}
			if sel := ce.selectedSuggestion; sel < l.first || sel >= l.first+l.shown {
				t.Errorf("%s: the selected suggestion %d is not drawn (%d from %d)", name, sel, l.shown, l.first)
			}
		}
	}
}

func TestContactEditorClickFocusesField(t *testing.T) {
	ce := NewContactEditor()
	ce.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	l := ce.layout()
	ce.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.innerX + 1, Y: l.innerY + 1})
	if ce.focus != 1 || !ce.emailInput.Focused() || ce.nameInput.Focused() {
		t.Fatalf("focus = %d, want the email field", ce.focus)
	}
}

func TestContactEditorHover(t *testing.T) {
	ce := sizedContactEditor()
	l := ce.layout()
	before := ce.View().Content
	if ce.Hover(l.rowsX+2, l.rowsY) {
		t.Fatal("hovering the selected suggestion should not redraw")
	}
	if !ce.Hover(l.rowsX+2, l.rowsY+1) {
		t.Fatal("hovering another suggestion should light it")
	}
	if ce.Hover(l.rowsX+4, l.rowsY+1) {
		t.Fatal("moving along the same suggestion should not redraw")
	}
	if ce.PointerShape() != pointerShapeHand {
		t.Fatal("pointer over a suggestion should be a hand")
	}
	hovered := ce.View().Content
	if hovered == before || ansi.Strip(hovered) != ansi.Strip(before) {
		t.Fatal("hover should restyle the suggestion, nothing else")
	}
	if !ce.Hover(l.innerX+1, l.innerY) {
		t.Fatal("hovering the name field should light its label")
	}
	if !ce.Hover(-1, -1) || ce.View().Content != before {
		t.Fatal("the pointer leaving should restore the view")
	}
}

func TestMailingListEditorMouse(t *testing.T) {
	ml := NewMailingListEditor()
	ml.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	l := ml.layout()
	if !ml.Hover(l.innerX+1, l.innerY+1) {
		t.Fatal("hovering the addresses field should light its label")
	}
	ml.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.innerX + 1, Y: l.innerY + 1})
	if ml.focus != 1 || !ml.addrInput.Focused() {
		t.Fatalf("focus = %d, want the addresses field", ml.focus)
	}
	x := l.screen.footerX + l.screen.hits[0].X0
	_, cmd := ml.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: l.screen.footerY})
	if cmd == nil {
		t.Fatal("clicking the tab hint should press tab")
	}
	ml.Update(cmd())
	if ml.focus != 0 {
		t.Fatalf("focus after the tab hint = %d, want the name field", ml.focus)
	}
}

// The signature editor's only hint saves and goes back when clicked.
func TestSignatureEditorHintClick(t *testing.T) {
	se := NewSignatureEditor("")
	se.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	l := se.layout()
	x := l.screen.footerX + l.screen.hits[0].X0
	if !se.Hover(x, l.screen.footerY) {
		t.Fatal("hovering the hint should light it")
	}
	_, cmd := se.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: l.screen.footerY})
	if cmd == nil {
		t.Fatal("clicking the hint should press esc")
	}
	if key, ok := cmd().(tea.KeyPressMsg); !ok || key.String() != "esc" {
		t.Fatalf("click pressed %v, want esc", cmd())
	}
}

// hintIndex returns the index of the footer hint of s that presses press,
// or -1.
func hintIndex(s formScreen, press string) int {
	for i, h := range s.hints {
		if h.Press == press && i < len(s.hits) {
			return i
		}
	}
	return -1
}

// clickHint clicks the footer hint of s that presses press through update
// and returns the command the click gives, failing when no such hint is
// drawn.
func clickHint(t *testing.T, s formScreen, press string, update func(tea.Msg) (tea.Model, tea.Cmd)) tea.Cmd {
	t.Helper()
	i := hintIndex(s, press)
	if i < 0 {
		t.Fatalf("no %q hint drawn in %+v", press, s.hints)
	}
	_, cmd := update(tea.MouseClickMsg{Button: tea.MouseLeft, X: s.footerX + s.hits[i].X0, Y: s.footerY})
	return cmd
}

// assertHintsPressTheirKeys clicks every clickable footer hint of s through
// update and fails unless each click presses the key the hint shows.
func assertHintsPressTheirKeys(t *testing.T, name string, s formScreen, update func(tea.Msg) (tea.Model, tea.Cmd)) {
	t.Helper()
	for i, hit := range s.hits {
		if hit.Press == "" {
			continue
		}
		_, cmd := update(tea.MouseClickMsg{Button: tea.MouseLeft, X: s.footerX + hit.X0, Y: s.footerY})
		if cmd == nil {
			t.Errorf("%s: clicking %q pressed nothing", name, hintText(s.hints[i]))
			continue
		}
		key, ok := cmd().(tea.KeyPressMsg)
		if want := pressForLabel(s.hints[i].Key); !ok || key.String() != want {
			t.Errorf("%s: clicking %q pressed %v, want %s", name, hintText(s.hints[i]), cmd(), want)
		}
	}
}

// savesOnEnter reports whether the footer of s says enter saves.
func savesOnEnter(s formScreen) bool {
	i := hintIndex(s, keyEnter)
	return i >= 0 && s.hints[i].Desc == overriddenT("editor.save")
}

// While the suggestion list is open the cancel key closes it, and the
// footer says so instead of "back"; once it is closed, the key leaves the
// editor again and the footer says that.
func TestContactSuggestionFooterClosesList(t *testing.T) {
	ce := sizedContactEditor()
	s := ce.layout().screen
	closing := cancelKey() + ": " + overriddenT("editor.close_list")
	leaving := cancelKey() + ": " + overriddenT("editor.back")
	if row := strippedRows(ce.View().Content)[s.footerY]; !strings.Contains(row, closing) || strings.Contains(row, leaving) {
		t.Fatalf("footer = %q, want %q and not %q", row, closing, leaving)
	}
	cmd := clickHint(t, s, cancelKey(), ce.Update)
	if cmd == nil {
		t.Fatal("clicking the close hint pressed nothing")
	}
	if _, next := ce.Update(cmd()); next != nil || ce.showSuggestions {
		t.Fatalf("the cancel key should close the list and stay (showing %v, command %v)", ce.showSuggestions, next)
	}
	s = ce.layout().screen
	if row := strippedRows(ce.View().Content)[s.footerY]; !strings.Contains(row, leaving) {
		t.Fatalf("footer with the list closed = %q, want %q", row, leaving)
	}
	cmd = clickHint(t, s, cancelKey(), ce.Update)
	if cmd == nil {
		t.Fatal("clicking the back hint pressed nothing")
	}
	_, next := ce.Update(cmd())
	if next == nil {
		t.Fatal("the cancel key with the list closed should leave the editor")
	}
	if _, ok := next().(GoToSettingsMsg); !ok {
		t.Fatalf("the cancel key sent %v, want the settings", next())
	}
}

// The editors' hints say what their keys do: enter moves on from the first
// field, as tab does, so only the last field, where enter saves, offers
// "enter: save"; and a click on a hint presses the key it shows.
func TestEditorHintsMatchTheirKeys(t *testing.T) {
	size := tea.WindowSizeMsg{Width: 80, Height: 24}
	ce := NewContactEditor()
	ce.Update(size)
	ce.nameInput.SetValue("Jane")
	ce.emailInput.SetValue("jane@example.com")
	ce.lastEmailValue = ce.emailInput.Value()

	ml := NewMailingListEditor()
	ml.Update(size)
	ml.nameInput.SetValue("Team")
	ml.addrInput.SetValue("a@example.com, b@example.com")

	se := NewSignatureEditor("")
	se.Update(size)
	assertHintsPressTheirKeys(t, "signature", se.layout().screen, se.Update)

	editors := []struct {
		name   string
		update func(tea.Msg) (tea.Model, tea.Cmd)
		screen func() formScreen
		focus  func() int
		saved  func(tea.Msg) bool
	}{
		{"contact", ce.Update, func() formScreen { return ce.layout().screen }, func() int { return ce.focus },
			func(msg tea.Msg) bool { _, ok := msg.(SaveContactMsg); return ok }},
		{"mailing list", ml.Update, func() formScreen { return ml.layout().screen }, func() int { return ml.focus },
			func(msg tea.Msg) bool { _, ok := msg.(SaveMailingListMsg); return ok }},
	}
	for _, e := range editors {
		s := e.screen()
		assertHintsPressTheirKeys(t, e.name+" first field", s, e.update)
		if savesOnEnter(s) {
			t.Errorf("%s: the first field's footer says enter saves", e.name)
		}
		if _, cmd := e.update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || e.focus() != 1 {
			t.Fatalf("%s: enter on the first field should move on to the second (focus %d)", e.name, e.focus())
		}
		s = e.screen()
		assertHintsPressTheirKeys(t, e.name+" last field", s, e.update)
		if !savesOnEnter(s) {
			t.Fatalf("%s: the last field's footer should say enter saves: %+v", e.name, s.hints)
		}
		cmd := clickHint(t, s, keyEnter, e.update)
		_, saving := e.update(cmd())
		if saving == nil || !e.saved(saving()) {
			t.Fatalf("%s: enter on the last field should save", e.name)
		}
	}
}

// The editors' footers keep their column while their hints change with the
// focused field and the suggestions coming and going: the hints start where
// the widest of them are centred, and the first one never moves.
func TestEditorFootersStayPut(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}, {50, 16}} {
		w, h := sz[0], sz[1]
		name := fmt.Sprintf("@%dx%d", w, h)
		ce := NewContactEditor()
		ce.Update(tea.WindowSizeMsg{Width: w, Height: h})
		first := func(s formScreen) int { return s.footerX + s.hits[0].X0 }
		want := first(ce.layout().screen)
		ce.focusField(1)
		if got := first(ce.layout().screen); got != want {
			t.Errorf("contact %s: the email field moved the footer from %d to %d", name, want, got)
		}
		ce.suggestions = []config.Contact{{Email: "mark@example.com"}}
		ce.showSuggestions = true
		s := ce.layout().screen
		if got := first(s); got != want {
			t.Errorf("contact %s: the suggestions moved the footer from %d to %d", name, want, got)
		}
		// The widest hints (the suggestion list's, in English) are centred.
		if _, natural := layoutHints(s.hints, 0); natural == ce.footer().width && natural <= w {
			if left, right := s.footerX, w-s.footerX-natural; left-right < -1 || left-right > 1 {
				t.Errorf("contact %s: the widest footer has %d cells left of it and %d right", name, left, right)
			}
		}

		ml := NewMailingListEditor()
		ml.Update(tea.WindowSizeMsg{Width: w, Height: h})
		want = first(ml.layout().screen)
		ml.focusField(1)
		if got := first(ml.layout().screen); got != want {
			t.Errorf("mailing list %s: the addresses field moved the footer from %d to %d", name, want, got)
		}
	}
}
