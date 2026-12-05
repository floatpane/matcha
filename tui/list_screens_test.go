package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// confirmButtonCells returns the screen cells where the Yes and No buttons
// of the confirmation drawn in frame start.
func confirmButtonCells(t *testing.T, frame string) (yesX, noX, y int) {
	t.Helper()
	yesX, y = cellOf(t, frame, i18nT("common.yes"))
	line := ansi.Strip(strings.Split(frame, "\n")[y])
	rest := ansi.Cut(line, yesX, ansi.StringWidth(line))
	i := strings.Index(rest, i18nT("common.no"))
	if i < 0 {
		t.Fatalf("no No button after Yes on row %d: %q", y, line)
	}
	return yesX, yesX + ansi.StringWidth(rest[:i]), y
}

// assertExactSize fails the test unless content is exactly width x height
// cells.
func assertExactSize(t *testing.T, name, content string, width, height int) {
	t.Helper()
	lines := strings.Split(content, "\n")
	if len(lines) != height {
		t.Errorf("%s at %dx%d: %d rows", name, width, height, len(lines))
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got != width {
			t.Errorf("%s at %dx%d: row %d is %d wide", name, width, height, i, got)
		}
	}
}

// TestLsFooterLinesWrapsIntoTwoRows keeps hints that fit on one row and
// splits the others over two rows, in order, the second row taking the
// rest.
func TestLsFooterLinesWrapsIntoTwoRows(t *testing.T) {
	hints := hintsFromHelp("a: one • b: two • c: three • d: four")
	if got := lsFooterLines(hints, 200); len(got) != 1 || len(got[0]) != len(hints) {
		t.Fatalf("hints that fit should take one row, got %d rows", len(got))
	}
	if got := lsFooterLines(nil, 80); len(got) != 1 {
		t.Fatalf("no hints should still take one row, got %d", len(got))
	}
	got := lsFooterLines(hints, 14)
	if len(got) != lsFooterMaxRows {
		t.Fatalf("got %d rows, want %d", len(got), lsFooterMaxRows)
	}
	var keys []string
	for _, line := range got {
		for _, h := range line {
			keys = append(keys, h.Key)
		}
	}
	if strings.Join(keys, ",") != "a,b,c,d" {
		t.Fatalf("rows hold the hints %v, want a,b,c,d in order", keys)
	}
}

// TestLsConfirmButtonsHitWhereDrawn draws a confirmation at several sizes
// and clicks its buttons where they are drawn.
func TestLsConfirmButtonsHitWhereDrawn(t *testing.T) {
	for _, size := range [][2]int{{120, 36}, {80, 24}, {40, 12}} {
		w, h := size[0], size[1]
		box := lsConfirm{Lines: []lsLine{
			{Text: "Delete this?", Style: lsStyles.dangerBold},
			{Text: strings.Repeat("a long detail ", 8), Style: lsStyles.muted},
		}}.layout(w, h)
		base := strings.Join(fitLines(nil, w, h), "\n")
		screen := box.place(base, lsDialogNo)
		assertExactSize(t, "confirmation", screen, w, h)
		yesX, noX, y := confirmButtonCells(t, screen)
		if got := box.buttonAt(yesX, y); got != lsDialogYes {
			t.Errorf("%dx%d: Yes drawn at (%d, %d) hits %d", w, h, yesX, y, got)
		}
		if got := box.buttonAt(noX, y); got != lsDialogNo {
			t.Errorf("%dx%d: No drawn at (%d, %d) hits %d", w, h, noX, y, got)
		}
		if got := box.buttonAt(yesX, y-1); got != -1 {
			t.Errorf("%dx%d: the row above the buttons hits %d", w, h, got)
		}
	}
}

// TestLsConfirmButtonsClippedOnNarrowScreens lays the confirmation out on
// a screen too narrow for both buttons, which cuts No short: the cells
// right of what is drawn of No (the panel's padding and border) must not
// answer No, while what is drawn of it still does.
func TestLsConfirmButtonsClippedOnNarrowScreens(t *testing.T) {
	w, h := 16, 10
	box := lsConfirm{Lines: []lsLine{{Text: "Delete?", Style: lsStyles.dangerBold}}}.layout(w, h)
	screen := box.place(strings.Join(fitLines(nil, w, h), "\n"), -1)
	assertExactSize(t, "confirmation", screen, w, h)
	_, y := cellOf(t, screen, i18nT("common.yes"))
	row := []rune(ansi.Strip(strings.Split(screen, "\n")[y]))
	last := -1
	for x, r := range row {
		if r != ' ' && r != '│' && r != '┃' {
			last = x
		}
	}
	if last < 0 || box.buttonAt(last, y) != lsDialogNo {
		t.Fatalf("what is drawn of No should answer No: row %q", string(row))
	}
	for x := last + 1; x < w; x++ {
		if got := box.buttonAt(x, y); got != -1 {
			t.Errorf("cell %d of %q, past what is drawn of No, hits button %d", x, string(row), got)
		}
	}
}
