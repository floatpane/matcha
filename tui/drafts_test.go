package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

func newTestDrafts(n int) *Drafts {
	drafts := make([]config.Draft, n)
	for i := range drafts {
		drafts[i] = config.Draft{ID: fmt.Sprint(i), Subject: fmt.Sprintf("Subject %02d", i), To: "x@example.com"}
	}
	d := NewDrafts(drafts)
	d.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d
}

// TestDraftsClickMapsToVisibleItems clicks the rendered rows: an item row
// selects that draft, while rows below the page's items (pagination, help)
// must neither select anything nor flip pages.
func TestDraftsClickMapsToVisibleItems(t *testing.T) {
	d := newTestDrafts(12)
	lines := strings.Split(ansi.Strip(d.View().Content), "\n")

	row := -1
	for i, line := range lines {
		if strings.Contains(line, "Subject 02") {
			row = i
		}
	}
	if row < 0 {
		t.Fatal("Subject 02 is not rendered")
	}
	d.Update(tea.MouseClickMsg{X: 4, Y: row, Button: tea.MouseLeft})
	if got := d.list.Index(); got != 2 {
		t.Fatalf("clicking Subject 02 selected index %d", got)
	}

	lastItemRow := 0
	for i, line := range lines {
		if strings.Contains(line, "Subject ") || strings.Contains(line, "To: ") {
			lastItemRow = i
		}
	}
	for y := lastItemRow + 1; y < len(lines); y++ {
		d.Update(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft})
		if d.list.Paginator.Page != 0 || d.list.Index() != 2 {
			t.Fatalf("click on row %d (below the items) moved to page %d index %d", y, d.list.Paginator.Page, d.list.Index())
		}
	}
}

// TestDraftsClickUsesFilteredItems maps clicks onto the filtered list.
func TestDraftsClickUsesFilteredItems(t *testing.T) {
	d := newTestDrafts(12)
	d.list.SetFilterText("Subject 1")
	lines := strings.Split(ansi.Strip(d.View().Content), "\n")
	for i, line := range lines {
		if strings.Contains(line, "Subject 11") {
			d.Update(tea.MouseClickMsg{X: 4, Y: i, Button: tea.MouseLeft})
			item, ok := d.list.SelectedItem().(draftItem)
			if !ok || item.draft.Subject != "Subject 11" {
				t.Fatalf("clicking Subject 11 selected %#v", d.list.SelectedItem())
			}
			return
		}
	}
	t.Fatal("Subject 11 is not rendered in the filtered list")
}

// TestDraftsEscClearsFilterFirst: with a filter applied, esc clears it and
// stays; only an unfiltered esc leaves Drafts.
func TestDraftsEscClearsFilterFirst(t *testing.T) {
	d := newTestDrafts(5)
	d.list.SetFilterText("Subject 01")
	if d.list.FilterState() != list.FilterApplied {
		t.Fatal("filter not applied")
	}

	_, cmd := d.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd != nil {
		if _, left := cmd().(GoToChoiceMenuMsg); left {
			t.Fatal("esc with a filter applied left Drafts")
		}
	}
	if d.list.FilterState() != list.Unfiltered {
		t.Fatal("esc should clear the applied filter")
	}

	_, cmd = d.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil {
		t.Fatal("esc without a filter should leave Drafts")
	}
	if _, ok := cmd().(GoToChoiceMenuMsg); !ok {
		t.Fatal("esc without a filter should go back to the main menu")
	}
}

// TestDraftsHoverHighlightsWithoutMoving hovers a draft: the hover
// restyles its rows but does not select it, the same cell again reports
// no change, and the pointer leaving clears the hover.
func TestDraftsHoverHighlightsWithoutMoving(t *testing.T) {
	d := newTestDrafts(5)
	before := d.View().Content
	x, y := cellOf(t, before, "Subject 02")
	if !d.Hover(x, y) {
		t.Fatal("hovering a draft should report a change")
	}
	if d.Hover(x, y+1) {
		t.Fatal("moving within the same draft should report no change")
	}
	if d.list.Index() != 0 {
		t.Fatalf("hover selected draft %d", d.list.Index())
	}
	if got := d.PointerShape(); got != listScreenPointer {
		t.Fatalf("pointer over a draft is %q", got)
	}
	if d.View().Content == before {
		t.Fatal("the hovered draft should be highlighted")
	}
	if !d.Hover(-1, -1) {
		t.Fatal("the pointer leaving should clear the hover")
	}
	if d.View().Content != before || d.PointerShape() != "" {
		t.Fatal("clearing the hover should restore the view and the pointer")
	}
}

// TestDraftRowsRenderExactWidth draws drafts in every row state, through
// renderDraft and through the list's delegate: each row is exactly as
// wide as the list, however long the subject and the recipients.
func TestDraftRowsRenderExactWidth(t *testing.T) {
	long := config.Draft{
		Subject:   strings.Repeat("A very long subject ", 8),
		To:        strings.Repeat("someone@example.com, ", 6),
		UpdatedAt: time.Now(),
	}
	for _, draft := range []config.Draft{long, {}} {
		for _, width := range []int{12, 40, 100} {
			for _, state := range [][2]bool{{false, false}, {true, false}, {false, true}} {
				rows := strings.Split(renderDraft(draft, width, state[0], state[1]), "\n")
				if len(rows) != draftRows {
					t.Fatalf("width %d: %d rows, want %d", width, len(rows), draftRows)
				}
				for i, row := range rows {
					if got := ansi.StringWidth(row); got != width {
						t.Errorf("width %d, selected %v, hovered %v: row %d is %d wide", width, state[0], state[1], i, got)
					}
				}
			}
		}
	}

	d := newTestDrafts(3)
	var b strings.Builder
	draftDelegate{}.Render(&b, d.list, 0, d.list.Items()[0])
	for i, row := range strings.Split(b.String(), "\n") {
		if got := ansi.StringWidth(row); got != d.list.Width() {
			t.Errorf("delegate row %d is %d wide, want %d", i, got, d.list.Width())
		}
	}
}

// TestDraftsDeleteDialogButtons answers the delete confirmation with the
// mouse: No keeps the draft, Yes asks to delete the selected one.
func TestDraftsDeleteDialogButtons(t *testing.T) {
	d := newTestDrafts(3)
	d.list.Select(1)

	d.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	_, noX, y := confirmButtonCells(t, d.View().Content)
	if _, cmd := d.Update(tea.MouseClickMsg{X: noX, Y: y, Button: tea.MouseLeft}); cmd != nil || d.confirmDelete {
		t.Fatal("clicking No should close the confirmation and delete nothing")
	}

	d.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	yesX, _, y := confirmButtonCells(t, d.View().Content)
	_, cmd := d.Update(tea.MouseClickMsg{X: yesX, Y: y, Button: tea.MouseLeft})
	if cmd == nil || d.confirmDelete {
		t.Fatal("clicking Yes should answer the confirmation")
	}
	if msg, ok := cmd().(DeleteSavedDraftMsg); !ok || msg.DraftID != "1" {
		t.Fatalf("clicking Yes sent %#v, want draft 1 deleted", msg)
	}
}

// TestDraftsViewFitsScreen draws the list, the filter, the confirmation
// and the empty screen at several sizes: always exactly the screen.
func TestDraftsViewFitsScreen(t *testing.T) {
	for _, size := range [][2]int{{120, 36}, {80, 24}, {40, 12}} {
		w, h := size[0], size[1]
		empty := NewDrafts(nil)
		empty.Update(tea.WindowSizeMsg{Width: w, Height: h})
		assertExactSize(t, "empty drafts", empty.View().Content, w, h)

		d := newTestDrafts(9)
		d.Update(tea.WindowSizeMsg{Width: w, Height: h})
		assertExactSize(t, "drafts", d.View().Content, w, h)
		d.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
		assertExactSize(t, "drafts filter", d.View().Content, w, h)
		d.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		d.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
		if !d.confirmDelete {
			t.Fatal("d should ask to delete the draft")
		}
		assertExactSize(t, "drafts confirmation", d.View().Content, w, h)
	}
}

// TestDraftsTinyScreenKeyHelp draws drafts on screens one and two rows
// tall: the last row shows the key help, which is where a click presses
// it, so a click on the esc drawn there leaves Drafts.
func TestDraftsTinyScreenKeyHelp(t *testing.T) {
	for _, h := range []int{1, 2} {
		name := fmt.Sprintf("drafts at 80x%d", h)
		d := newTestDrafts(9)
		d.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		view := d.View().Content
		assertExactSize(t, name, view, 80, h)
		help, _ := renderHints(d.frame().footer, 78, -1)
		rows := strings.Split(ansi.Strip(view), "\n")
		if got, want := strings.TrimRight(rows[h-1], " "), strings.TrimRight(" "+ansi.Strip(help), " "); got != want {
			t.Fatalf("%s: the last row is %q, want the key help %q", name, got, want)
		}

		x, y := cellOf(t, view, "esc")
		if y != h-1 {
			t.Fatalf("%s: esc is drawn on row %d, want the key help row", name, y)
		}
		if !d.Hover(x, y) || d.PointerShape() != listScreenPointer {
			t.Fatalf("%s: the esc hint should take the hover and the pointer hand", name)
		}
		_, cmd := d.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if _, cmd = d.Update(hintKey(t, cmd)); cmd == nil {
			t.Fatalf("%s: esc should leave Drafts", name)
		}
		if _, ok := cmd().(GoToChoiceMenuMsg); !ok {
			t.Fatalf("%s: esc should leave Drafts", name)
		}
	}
}

// TestDraftsFilterOnNarrowScreens types a filter on screens a few columns
// wide, where the panel has no border and the filter row almost no room:
// the filter input, which shows its placeholder until something is typed,
// is never sized below zero (drawing that panics), whether the filter
// starts on the narrow screen or the screen narrows while it is typed.
func TestDraftsFilterOnNarrowScreens(t *testing.T) {
	for w := 1; w <= 6; w++ {
		name := fmt.Sprintf("drafts filter at %dx20", w)
		d := newTestDrafts(1)
		d.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		d.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
		if d.list.FilterState() != list.Filtering {
			t.Fatalf("%s: / did not start a filter", name)
		}
		assertExactSize(t, name, d.View().Content, w, 20)

		d = newTestDrafts(1)
		d.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
		d.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		assertExactSize(t, name+" after a resize", d.View().Content, w, 20)
	}
}

// TestDraftsCounterInBottomBorder finds the selected draft's position at
// the right of the panel's bottom border, where the other list screens
// show it, and not in the top border.
func TestDraftsCounterInBottomBorder(t *testing.T) {
	d := newTestDrafts(9)
	rows := strings.Split(ansi.Strip(d.View().Content), "\n")
	top, bottom := rows[0], rows[len(rows)-2]
	if !strings.Contains(bottom, "1/9") || strings.Contains(top, "1/9") {
		t.Fatalf("the counter should be in the bottom border, not the top:\n%s\n%s", top, bottom)
	}
}

// TestDraftsHoverOnSelectedDraftReportsNoChange hovers the selected draft,
// whose selection colors win over the hover: nothing drawn changes, so
// Hover reports no change, while the pointer hand still shows it can be
// clicked.
func TestDraftsHoverOnSelectedDraftReportsNoChange(t *testing.T) {
	d := newTestDrafts(3)
	before := d.View().Content
	x, y := cellOf(t, before, "Subject 00")
	if d.Hover(x, y) || d.View().Content != before {
		t.Fatal("hovering the selected draft should change nothing")
	}
	if d.PointerShape() != listScreenPointer {
		t.Fatal("the selected draft is still clickable")
	}
}

// TestDraftsEmptyStateKeepsTheWayBackInTheKeyHelp draws Drafts without
// drafts: the panel holds only the note, muted and centred, and the way
// back is the key help under the panel, as on the other list screens,
// where a click on it leaves Drafts. The note itself is not clickable.
func TestDraftsEmptyStateKeepsTheWayBackInTheKeyHelp(t *testing.T) {
	d := NewDrafts(nil)
	d.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := d.View().Content
	assertExactSize(t, "empty drafts", view, 80, 24)
	rows := strings.Split(ansi.Strip(view), "\n")

	note := i18nT("drafts.empty")
	x, y := cellOf(t, view, note)
	px, py, iw, ih := d.frame().panel.Inner()
	left, right := x-px, px+iw-x-ansi.StringWidth(note)
	if left-right > 1 || right-left > 1 || y != py+(ih-1)/2 {
		t.Errorf("the note is at %d,%d, not centred in the panel's %dx%d inside at %d,%d", x, y, iw, ih, px, py)
	}
	if line := strings.Split(view, "\n")[y]; !strings.Contains(line, lsStyles.muted.Render(note)) {
		t.Errorf("the note is not muted: %q", line)
	}
	for i := py; i < py+ih; i++ {
		if i != y && strings.Trim(rows[i], "│ ") != "" {
			t.Errorf("row %d of the panel should be blank: %q", i, rows[i])
		}
	}
	if got, want := strings.TrimRight(rows[len(rows)-1], " "), " esc: "+i18nT("drafts.back"); got != want {
		t.Fatalf("the key help is %q, want only the way back %q", got, want)
	}

	if d.Hover(x, y) || d.PointerShape() != "" {
		t.Fatal("the note should be neither highlighted nor clickable")
	}
	if _, cmd := d.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}); cmd != nil {
		t.Fatal("a click on the note should do nothing")
	}
	x, y = cellOf(t, view, "esc")
	if !d.Hover(x, y) || d.PointerShape() != listScreenPointer {
		t.Fatal("the esc hint should take the hover and the pointer hand")
	}
	_, cmd := d.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if _, cmd = d.Update(hintKey(t, cmd)); cmd == nil {
		t.Fatal("the esc hint should leave Drafts")
	}
	if _, ok := cmd().(GoToChoiceMenuMsg); !ok {
		t.Fatal("the esc hint should leave Drafts")
	}
}
