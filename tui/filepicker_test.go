package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// pickerTestDir returns a directory holding dirs directories and files
// files.
func pickerTestDir(t *testing.T, dirs, files int) string {
	t.Helper()
	dir := t.TempDir()
	for i := range dirs {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("dir%02d", i)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for i := range files {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%02d.txt", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// newTestFilePicker returns a w x h file picker of pickerTestDir(dirs,
// files).
func newTestFilePicker(t *testing.T, dirs, files, w, h int) *FilePicker {
	t.Helper()
	fp := NewFilePicker(pickerTestDir(t, dirs, files))
	fp.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return fp
}

// TestFilePickerHoverHighlightsWithoutMoving hovers an entry: the hover
// restyles it but leaves the cursor, the same cell again reports no
// change, and the pointer leaving clears the hover.
func TestFilePickerHoverHighlightsWithoutMoving(t *testing.T) {
	fp := newTestFilePicker(t, 2, 5, 80, 24)
	before := fp.View().Content
	x, y := cellOf(t, before, "file02.txt")
	if !fp.Hover(x, y) {
		t.Fatal("hovering an entry should report a change")
	}
	if fp.Hover(x, y) {
		t.Fatal("hovering the same cell again should report no change")
	}
	if fp.cursor != 0 {
		t.Fatalf("hover moved the cursor to %d", fp.cursor)
	}
	if got := fp.PointerShape(); got != listScreenPointer {
		t.Fatalf("pointer over an entry is %q", got)
	}
	if fp.View().Content == before {
		t.Fatal("the hovered entry should be highlighted")
	}
	if !fp.Hover(-1, -1) {
		t.Fatal("the pointer leaving should clear the hover")
	}
	if fp.View().Content != before || fp.PointerShape() != "" {
		t.Fatal("clearing the hover should restore the view and the pointer")
	}
}

// TestFilePickerClickSelectsAndOpens clicks an entry to select it and
// clicks it again to open it, a directory here.
func TestFilePickerClickSelectsAndOpens(t *testing.T) {
	fp := newTestFilePicker(t, 2, 2, 80, 24)
	root := fp.currentPath
	x, y := cellOf(t, fp.View().Content, "dir01/")
	fp.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if fp.cursor != 1 || fp.currentPath != root {
		t.Fatalf("a click should only select dir01 (cursor %d, path %q)", fp.cursor, fp.currentPath)
	}
	fp.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if fp.currentPath != filepath.Join(root, "dir01") {
		t.Fatalf("a double click should open dir01, path is %q", fp.currentPath)
	}
}

// TestFilePickerScrollbarClickAndDrag scrolls a long directory with the
// scrollbar: a press low on the track jumps down (the cursor follows into
// view), dragging the thumb to the top scrolls back, and the release ends
// the drag.
func TestFilePickerScrollbarClickAndDrag(t *testing.T) {
	fp := newTestFilePicker(t, 0, 40, 80, 20)
	f := fp.frame()
	bar := f.scrollbar(Scrollbar{}, false)
	top, height := f.scrollPanel(&bar).ScrollTrack()
	x := f.panel.ScrollbarColumn()

	fp.Update(tea.MouseClickMsg{X: x, Y: top + height - 1, Button: tea.MouseLeft})
	f = fp.frame()
	if f.start == 0 {
		t.Fatal("a press low on the track should scroll down")
	}
	if fp.cursor < f.start || fp.cursor >= f.end {
		t.Fatalf("the cursor %d is outside the entries shown, %d..%d", fp.cursor, f.start, f.end)
	}
	fp.Update(tea.MouseMotionMsg{X: x, Y: top, Button: tea.MouseLeft})
	if got := fp.frame().start; got != 0 {
		t.Fatalf("dragging to the top left the list at entry %d", got)
	}
	fp.Update(tea.MouseReleaseMsg{X: x, Y: top, Button: tea.MouseLeft})
	if fp.mouse.bar.Dragging() {
		t.Fatal("the release should end the drag")
	}
}

// TestFilePickerFooterHintsClickable clicks the esc hint, which the
// footer wraps onto its second row at 80 columns: it cancels the picker
// like the key.
func TestFilePickerFooterHintsClickable(t *testing.T) {
	fp := newTestFilePicker(t, 1, 1, 80, 24)
	x, y := cellOf(t, fp.View().Content, "esc")
	if y != fp.frame().hintsY+1 {
		t.Fatalf("the esc hint is drawn on row %d, want the footer's second row", y)
	}
	if !fp.Hover(x, y) || fp.PointerShape() != listScreenPointer {
		t.Fatal("the esc hint should take the hover and the pointer hand")
	}
	_, cmd := fp.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("clicking the esc hint should press esc")
	}
	_, cmd = fp.Update(cmd())
	if cmd == nil {
		t.Fatal("esc should cancel the picker")
	}
	if _, ok := cmd().(CancelFilePickerMsg); !ok {
		t.Fatal("esc should cancel the picker")
	}
}

// TestSaveFilePickerClickEditsFilename clicks the filename row, which
// starts editing the filename like s.
func TestSaveFilePickerClickEditsFilename(t *testing.T) {
	sp := NewSaveFilePicker(pickerTestDir(t, 2, 0), "message.eml")
	sp.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	x, y := cellOf(t, sp.View().Content, "message.eml")
	if !sp.Hover(x, y) || sp.PointerShape() != listScreenPointer {
		t.Fatal("the filename row should take the hover and the pointer hand")
	}
	_, cmd := sp.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("clicking the filename should press s")
	}
	sp.Update(cmd())
	if !sp.editingFilename {
		t.Fatal("clicking the filename should start editing it")
	}
}

// TestPickersFitScreen draws both pickers, browsing and typing, at several
// sizes: always exactly the screen.
func TestPickersFitScreen(t *testing.T) {
	dir := pickerTestDir(t, 4, 30)
	for _, size := range [][2]int{{120, 36}, {80, 24}, {50, 16}, {30, 10}} {
		w, h := size[0], size[1]
		fp := NewFilePicker(dir)
		fp.Update(tea.WindowSizeMsg{Width: w, Height: h})
		assertExactSize(t, "file picker", fp.View().Content, w, h)
		fp.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
		assertExactSize(t, "file picker typing", fp.View().Content, w, h)

		sp := NewSaveFilePicker(dir, "message.eml")
		sp.Update(tea.WindowSizeMsg{Width: w, Height: h})
		assertExactSize(t, "save picker", sp.View().Content, w, h)
		sp.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
		assertExactSize(t, "save picker typing", sp.View().Content, w, h)
	}
}

// TestPickerTinyScreenKeyHelp draws the file picker on screens no taller
// than its two rows of key help at 80 columns: the rows drawn are the key
// help from its first row on, as targetAt maps them, so a click on the
// esc drawn on the second row cancels, and a one-row screen, which shows
// only the first row, has no cell that presses esc.
func TestPickerTinyScreenKeyHelp(t *testing.T) {
	for _, h := range []int{1, 2} {
		name := fmt.Sprintf("file picker at 80x%d", h)
		fp := newTestFilePicker(t, 1, 1, 80, h)
		view := fp.View().Content
		assertExactSize(t, name, view, 80, h)
		f := fp.frame()
		if len(f.hintLines) != 2 || f.hintsY != 0 {
			t.Fatalf("%s: want two rows of key help from row 0, got %d from row %d", name, len(f.hintLines), f.hintsY)
		}
		for y, row := range strings.Split(ansi.Strip(view), "\n") {
			help, _ := renderHints(f.hintLines[y], 78, -1)
			if got, want := strings.TrimRight(row, " "), strings.TrimRight(" "+ansi.Strip(help), " "); got != want {
				t.Fatalf("%s: row %d is %q, want key help row %d, %q", name, y, got, y, want)
			}
		}

		if h == 1 {
			for x := range f.width {
				if target := f.targetAt(x, 0, false); target.kind == pickerTargetHint && f.hints[target.index].Press == "esc" {
					t.Fatalf("%s: esc is not drawn, yet column %d presses it", name, x)
				}
			}
			continue
		}
		x, y := cellOf(t, view, "esc")
		_, cmd := fp.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if cmd == nil {
			t.Fatalf("%s: a click on the drawn esc should press it", name)
		}
		if _, cmd = fp.Update(cmd()); cmd == nil {
			t.Fatalf("%s: esc should cancel the picker", name)
		}
		if _, ok := cmd().(CancelFilePickerMsg); !ok {
			t.Fatalf("%s: esc should cancel the picker", name)
		}
	}
}

// TestPickersCounterInBottomBorder finds the cursor's position at the
// right of the panel's bottom border, where the other list screens show
// it, in both pickers.
func TestPickersCounterInBottomBorder(t *testing.T) {
	dir := pickerTestDir(t, 2, 5)
	fp := NewFilePicker(dir)
	fp.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	sp := NewSaveFilePicker(dir, "message.eml")
	sp.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for _, c := range []struct {
		name, view, count string
		f                 pickerFrame
	}{
		{"file picker", fp.View().Content, "1/7", fp.frame()},
		{"save picker", sp.View().Content, "1/2", sp.frame()},
	} {
		rows := strings.Split(ansi.Strip(c.view), "\n")
		if !strings.Contains(rows[c.f.hintsY-1], c.count) || strings.Contains(rows[0], c.count) {
			t.Fatalf("%s: the counter %s should be in the bottom border, row %d:\n%s", c.name, c.count, c.f.hintsY-1, strings.Join(rows, "\n"))
		}
	}
}

// TestSaveFilePickerHoverAndScrollbar hovers a directory of the save
// picker, where moving within it reports no change, and scrolls its 40
// directories with the scrollbar: a press low on the track jumps down
// with the cursor in view, a drag to the top scrolls back, and the release
// ends the drag.
func TestSaveFilePickerHoverAndScrollbar(t *testing.T) {
	sp := NewSaveFilePicker(pickerTestDir(t, 40, 0), "message.eml")
	sp.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	before := sp.View().Content
	x, y := cellOf(t, before, "dir02/")
	if !sp.Hover(x, y) || sp.PointerShape() != listScreenPointer {
		t.Fatal("hovering a directory should report a change and take the pointer hand")
	}
	if sp.Hover(x, y) || sp.Hover(x+1, y) {
		t.Fatal("moving within the hovered directory should report no change")
	}
	if sp.cursor != 0 || sp.View().Content == before {
		t.Fatal("the hover should restyle the directory and leave the cursor")
	}
	if !sp.Hover(-1, -1) || sp.View().Content != before {
		t.Fatal("the pointer leaving should clear the hover")
	}

	f := sp.frame()
	bar := f.scrollbar(Scrollbar{}, false)
	top, height := f.scrollPanel(&bar).ScrollTrack()
	x = f.panel.ScrollbarColumn()
	sp.Update(tea.MouseClickMsg{X: x, Y: top + height - 1, Button: tea.MouseLeft})
	if f = sp.frame(); f.start == 0 || sp.cursor < f.start || sp.cursor >= f.end {
		t.Fatalf("a press low on the track should scroll down with the cursor in view (cursor %d, directories %d..%d)", sp.cursor, f.start, f.end)
	}
	sp.Update(tea.MouseMotionMsg{X: x, Y: top, Button: tea.MouseLeft})
	if got := sp.frame().start; got != 0 {
		t.Fatalf("dragging to the top left the list at directory %d", got)
	}
	sp.Update(tea.MouseReleaseMsg{X: x, Y: top, Button: tea.MouseLeft})
	if sp.mouse.bar.Dragging() {
		t.Fatal("the release should end the drag")
	}
}

// TestFilePickerHoverOnSelectedEntryReportsNoChange hovers the selected
// entry of both pickers, whose selection colors win over the hover: Hover
// reports no change, while the pointer hand still shows it can be clicked.
func TestFilePickerHoverOnSelectedEntryReportsNoChange(t *testing.T) {
	fp := newTestFilePicker(t, 2, 2, 80, 24)
	before := fp.View().Content
	x, y := cellOf(t, before, "dir00/")
	if fp.Hover(x, y) || fp.View().Content != before || fp.PointerShape() != listScreenPointer {
		t.Fatal("hovering the file picker's selected entry should change nothing but the pointer")
	}

	sp := NewSaveFilePicker(pickerTestDir(t, 2, 0), "message.eml")
	sp.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	before = sp.View().Content
	x, y = cellOf(t, before, "dir00/")
	if sp.Hover(x, y) || sp.View().Content != before || sp.PointerShape() != listScreenPointer {
		t.Fatal("hovering the save picker's selected entry should change nothing but the pointer")
	}
}
