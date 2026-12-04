package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestCommandPaletteRenderKeepsBackgroundOnBoxRows verifies the palette is drawn
// as a floating layer via overlay.Center: background content to the left and
// right of the box must remain visible on the same rows the box occupies.
func TestCommandPaletteRenderKeepsBackgroundOnBoxRows(t *testing.T) {
	const screenW, screenH = 100, 24

	// Background: every row is "L" + dots + "R" filling the full width, so a
	// surviving row shows both edge markers around the centered box.
	bgLine := "L" + strings.Repeat(".", screenW-2) + "R"
	bg := strings.Repeat(bgLine+"\n", screenH-1) + bgLine

	p := NewCommandPalette([]PaletteCommand{
		{Title: "Refresh", Hint: "r"},
		{Title: "Compose new email"},
	}, screenW, screenH)

	out := ansi.Strip(p.Render(bg, screenW, screenH))
	lines := strings.Split(out, "\n")

	var boxRows int
	for _, ln := range lines {
		if !strings.Contains(ln, "│") { // a row occupied by the box border
			continue
		}
		boxRows++
		if !strings.HasPrefix(ln, "L") {
			t.Errorf("box row lost left background marker: %q", ln)
		}
		if !strings.HasSuffix(strings.TrimRight(ln, " "), "R") {
			t.Errorf("box row lost right background marker: %q", ln)
		}
	}
	if boxRows == 0 {
		t.Fatal("no box rows found in composited output")
	}
	if !strings.Contains(out, "Refresh") {
		t.Error("composited output missing palette content")
	}
}

// TestCommandPaletteFilter narrows the list by query and keeps a runnable
// selection.
func TestCommandPaletteFilter(t *testing.T) {
	p := NewCommandPalette([]PaletteCommand{
		{Title: "Refresh", Action: func() tea.Msg { return "refresh" }},
		{Title: "Compose new email", Action: func() tea.Msg { return "compose" }},
		{Title: "Settings", Action: func() tea.Msg { return "settings" }},
	}, 80, 24)

	// Type "comp" → only "Compose new email" matches (subsequence).
	for _, r := range "comp" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if len(p.filtered) != 1 {
		t.Fatalf("expected 1 match for 'comp', got %d", len(p.filtered))
	}
	cmd := p.SelectedCmd()
	if cmd == nil {
		t.Fatal("expected a selected command")
	}
	if msg := cmd(); msg != "compose" {
		t.Errorf("selected wrong command: got %v", msg)
	}
}

// paletteCommands returns n runnable commands titled "Command 0".."Command n-1".
func paletteCommands(n int) []PaletteCommand {
	cmds := make([]PaletteCommand, n)
	for i := range cmds {
		title := fmt.Sprintf("Command %d", i)
		cmds[i] = PaletteCommand{Title: title, Hint: "x", Action: func() tea.Msg { return title }}
	}
	return cmds
}

// cellOf returns the screen cell where text starts in a rendered frame.
func cellOf(t *testing.T, frame, text string) (x, y int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(frame), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	t.Fatalf("%q is not on screen", text)
	return 0, 0
}

// selectedTitle returns the title of the command under the cursor.
func selectedTitle(p *CommandPalette) string {
	return p.all[p.filtered[p.cursor]].Title
}

func TestCommandPaletteHoverMovesSelection(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 100, 30)
	frame := p.Render("", 100, 30)
	x, y := cellOf(t, frame, "Command 2")
	if !p.HoverAt(x, y) {
		t.Fatal("hovering another command should report a change")
	}
	if got := selectedTitle(p); got != "Command 2" {
		t.Fatalf("hover selected %q, want Command 2", got)
	}
	if p.HoverAt(x+3, y) {
		t.Fatal("moving within the selected row changed nothing but reported a change")
	}
	if got := p.PointerShape(); got != "pointer" {
		t.Fatalf("pointer shape over a command = %q, want pointer", got)
	}
	if cmd := p.SelectedCmd(); cmd == nil || cmd() != "Command 2" {
		t.Fatal("enter after hovering should run the hovered command")
	}
}

func TestCommandPaletteHoverOutsideRowsChangesNothing(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 100, 30)
	frame := p.Render("", 100, 30)
	_, inputY := cellOf(t, frame, "Type a command")
	for _, cell := range [][2]int{{0, 0}, {99, 29}, {50, inputY}, {-1, -1}} {
		if p.HoverAt(cell[0], cell[1]) {
			t.Errorf("hovering %v reported a change", cell)
		}
		if p.cursor != 0 {
			t.Fatalf("hovering %v moved the selection to %d", cell, p.cursor)
		}
		if got := p.PointerShape(); got != "" {
			t.Errorf("pointer shape at %v = %q, want the default", cell, got)
		}
	}
}

func TestCommandPaletteHoverUsesLatestRenderGeometry(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 100, 30)
	oldX, oldY := cellOf(t, p.Render("", 100, 30), "Command 1")
	frame := p.Render("", 60, 16) // the terminal shrank
	x, y := cellOf(t, frame, "Command 1")
	if x == oldX && y == oldY {
		t.Fatal("test setup: the row did not move")
	}
	if !p.HoverAt(x, y) || selectedTitle(p) != "Command 1" {
		t.Fatalf("hover at the new position selected %q", selectedTitle(p))
	}
	p.cursor = 0
	if p.HoverAt(oldX, oldY) && selectedTitle(p) == "Command 1" {
		t.Fatal("hover hit the row where it was drawn before the resize")
	}
}

func TestCommandPaletteRowsUseSelectionStyle(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 100, 30)
	frame := p.Render("", 100, 30)
	_, y := cellOf(t, frame, "Command 0")
	line := strings.Split(frame, "\n")[y]
	if !strings.Contains(ansi.Strip(line), selectionGlyph+" Command 0") {
		t.Fatalf("selected row lacks the selection marker: %q", ansi.Strip(line))
	}
	if !strings.Contains(line, ansi.Style{}.BackgroundColor(ui.SelectionBg).String()) {
		t.Fatalf("selected row lacks the selection background: %q", line)
	}
	_, y = cellOf(t, frame, "Command 1")
	if other := strings.Split(frame, "\n")[y]; strings.Contains(other, ansi.Style{}.BackgroundColor(ui.SelectionBg).String()) {
		t.Fatalf("an unselected row has the selection background: %q", other)
	}
}

// scrollbarColumn returns the glyphs drawn in column x on the given rows.
func scrollbarColumn(frame string, x, y0, rows int) string {
	lines := strings.Split(ansi.Strip(frame), "\n")
	var b strings.Builder
	for y := y0; y < y0+rows; y++ {
		b.WriteString(ansi.Cut(lines[y], x, x+1))
	}
	return b.String()
}

func TestCommandPaletteScrollbar(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 100, 30)
	p.Render("", 100, 30)
	if p.geom.scrollX != -1 {
		t.Fatal("a palette whose commands all fit should not draw a scrollbar")
	}

	p = NewCommandPalette(paletteCommands(24), 100, 30)
	frame := p.Render("", 100, 30)
	g := p.geom
	if g.scrollX != g.left+g.width-1 {
		t.Fatalf("scrollbar column %d, want the box's right border %d", g.scrollX, g.left+g.width-1)
	}
	if got := scrollbarColumn(frame, g.scrollX, g.rowY0, g.rows); got != "┃┃┃│││││" {
		t.Fatalf("scrollbar = %q, want the thumb at the top", got)
	}

	if !p.HoverAt(g.scrollX, g.rowY0+5) {
		t.Fatal("hovering the scrollbar should highlight the thumb")
	}
	if p.PointerShape() != "pointer" {
		t.Fatal("the scrollbar is clickable: the pointer should say so")
	}

	// A click at the bottom of the track scrolls to the end, keeping the
	// cursor on a visible command.
	if hit, inside := p.ClickAt(g.scrollX, g.rowY0+g.rows-1); hit || !inside {
		t.Fatalf("click on the scrollbar = hit %v inside %v, want a scroll inside the box", hit, inside)
	}
	if p.top != 24-paletteMaxVisible {
		t.Fatalf("after clicking the end of the track the list starts at %d, want %d", p.top, 24-paletteMaxVisible)
	}
	if p.cursor < p.top || p.cursor >= p.top+paletteMaxVisible {
		t.Fatalf("cursor %d left the visible rows %d..%d", p.cursor, p.top, p.top+paletteMaxVisible-1)
	}
	if !p.DragTo(g.rowY0) || p.top != 0 {
		t.Fatalf("dragging the thumb to the top scrolled to %d, want 0", p.top)
	}
	if !p.EndDrag() || p.DragTo(g.rowY0+g.rows-1) {
		t.Fatal("motion after the drag ended should not scroll")
	}
}
