package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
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

// TestCommandPaletteDimsTheBackground draws the palette over a screen in
// the accent: behind the palette the screen keeps its text but loses its
// colors and styles, drawn in the faint text color exactly as a screen
// without colors would be, while the box keeps its own colors.
func TestCommandPaletteDimsTheBackground(t *testing.T) {
	const screenW, screenH = 100, 24
	text := "L" + strings.Repeat("M", screenW-2) + "R"
	screen := func(style lipgloss.Style) string {
		return strings.TrimSuffix(strings.Repeat(style.Render(text)+"\n", screenH), "\n")
	}
	p := NewCommandPalette(paletteCommands(3), screenW, screenH)
	colored := p.Render(screen(lipgloss.NewStyle().Foreground(ui.Accent).Bold(true)), screenW, screenH)
	assertExactSize(t, "palette", colored, screenW, screenH)
	if plain := p.Render(screen(lipgloss.NewStyle()), screenW, screenH); colored != plain {
		t.Error("the screen's own colors show behind the palette")
	}
	rows := strings.Split(colored, "\n")
	if want := lipgloss.NewStyle().Foreground(ui.FgFaint).Render(text); rows[0] != want {
		t.Errorf("the first row behind the palette is %q, want it faint: %q", rows[0], want)
	}
	_, y := cellOf(t, colored, "Command 0")
	if !strings.Contains(rows[y], ansi.Style{}.BackgroundColor(ui.SelectionBg).String()) {
		t.Errorf("the palette's selected row lost its colors: %q", rows[y])
	}
}

// TestCommandPaletteBlanksImagesDrawnAsText draws the palette over a Kitty
// image drawn as text, the way images are shown inside tmux: each cell names
// its image through its color, so recolored in the faint color it would show
// another image. Behind the palette the image's cells are blank instead,
// like the other images, and the text beside them stays.
func TestCommandPaletteBlanksImagesDrawnAsText(t *testing.T) {
	const screenW, screenH, cols = 100, 24, 6
	text := "L" + strings.Repeat("M", screenW-cols-2) + "R"
	rows := make([]string, screenH)
	for r := range rows {
		var image strings.Builder
		image.WriteString("\x1b[38;5;244m")
		for c := range cols {
			image.WriteString(string([]rune{kitty.Placeholder, kitty.Diacritic(r), kitty.Diacritic(c), kitty.Diacritic(7)}))
		}
		rows[r] = image.String() + "\x1b[39m" + text
	}
	p := NewCommandPalette(paletteCommands(3), screenW, screenH)
	frame := p.Render(strings.Join(rows, "\n"), screenW, screenH)
	assertExactSize(t, "palette", frame, screenW, screenH)
	if strings.ContainsRune(frame, kitty.Placeholder) {
		t.Error("the image's cells are still drawn behind the palette, in another color")
	}
	first, _, _ := strings.Cut(frame, "\n")
	if want := lipgloss.NewStyle().Foreground(ui.FgFaint).Render(strings.Repeat(" ", cols) + text); first != want {
		t.Errorf("the first row behind the palette is %q, want the image blanked: %q", first, want)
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
		if before, _, ok := strings.Cut(line, text); ok {
			return ansi.StringWidth(before), y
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

// TestCommandPaletteHoverEndsALostDrag drags the scrollbar and loses the
// release (the button came up outside the window): the next move without a
// button proves the button is up, so it ends the drag, and the jitter of a
// later click cannot drag the list away from the selected command.
func TestCommandPaletteHoverEndsALostDrag(t *testing.T) {
	p := NewCommandPalette(paletteCommands(16), 100, 30)
	frame := p.Render("", 100, 30)
	g := p.geom
	if hit, inside := p.ClickAt(g.scrollX, g.rowY0+g.rows-1); hit || !inside || !p.scroll.Dragging() {
		t.Fatal("a press on the scrollbar should scroll the list and start a drag")
	}
	_, inputY := cellOf(t, frame, "Type a command")
	if !p.HoverAt(50, inputY) {
		t.Fatal("ending the drag redraws the thumb: hover should report a change")
	}
	if p.scroll.Dragging() {
		t.Fatal("motion without a button should end the drag")
	}
	top, cursor := p.top, p.cursor
	if p.DragTo(g.rowY0) || p.top != top || p.cursor != cursor {
		t.Fatalf("motion with the button after the drag ended scrolled to %d (cursor %d), want %d (cursor %d)", p.top, p.cursor, top, cursor)
	}
}

// TestCommandPaletteHintLine checks the key hints under the commands: worded
// with the shared key_hints texts and drawn by renderHints like every other
// footer. "enter: run" and "esc: close" can be clicked: the pointer over
// them lights them up and turns into the hand, and a click presses the key.
// "↑/↓: navigate" cannot, as a click could not tell which way to move.
func TestCommandPaletteHintLine(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 100, 30)
	frame := p.Render("", 100, 30)
	if line, _ := renderHints(p.footerHints(p.boxWidth()), p.boxWidth(), -1); !strings.Contains(frame, line) {
		t.Fatalf("the hint line is not drawn like the other footers: %q", ansi.Strip(frame))
	}
	if !strings.Contains(ansi.Strip(frame), "↑/↓: navigate • enter: run • esc: close") {
		t.Fatalf("the hint line is worded %q", ansi.Strip(frame))
	}

	for _, tc := range []struct {
		label, press string
		hint         int
	}{
		{"↑/↓: navigate", "", -1},
		{"enter: run", "enter", 1},
		{"esc: close", "esc", 2},
	} {
		x, y := cellOf(t, frame, tc.label)
		x++ // inside the hint, not on its first cell
		changed := p.HoverAt(x, y)
		shape, cmd := p.PointerShape(), p.PressHintAt(x, y)
		hovered := p.Render("", 100, 30)
		if tc.press == "" {
			if changed || shape != "" || cmd != nil || hovered != frame {
				t.Errorf("%s: hover changed %v, pointer %q, click %v; it cannot be clicked", tc.label, changed, shape, cmd != nil)
			}
			continue
		}
		if !changed || shape != "pointer" {
			t.Errorf("%s: hover changed %v, pointer %q; want it lit with the hand pointer", tc.label, changed, shape)
		}
		if lit := styleHint(p.footerHints(p.boxWidth())[tc.hint], true); !strings.Contains(hovered, lit) {
			t.Errorf("%s: the hovered hint is not drawn in the accent", tc.label)
		}
		if got := hintKey(t, cmd); got.String() != tc.press {
			t.Errorf("%s: a click pressed %q, want %q", tc.label, got.String(), tc.press)
		}
	}
	if !p.HoverAt(-1, -1) || p.PointerShape() != "" || p.hoverHint != -1 {
		t.Fatal("the pointer leaving should put out the lit hint")
	}
	if cmd := p.PressHintAt(0, 0); cmd != nil {
		t.Fatal("a click outside the hints pressed a key")
	}
}

// TestCommandPaletteHintsFollowTheLanguageAndKeys checks that the hint line
// is translated in every language and names the configured cancel key,
// which is what closes the palette.
func TestCommandPaletteHintsFollowTheLanguageAndKeys(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	for _, lang := range i18n.GetManager().AvailableLanguages() {
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		p := NewCommandPalette(paletteCommands(1), 100, 30)
		hints := p.footerHints(p.boxWidth())
		if len(hints) != 3 {
			t.Fatalf("%s: %d hints fit the widest palette, want all 3", lang, len(hints))
		}
		for i, key := range []string{"key_hints.navigate", "key_hints.run", "key_hints.close"} {
			if desc := i18nT(key); desc == "" || desc == key || hints[i].Desc != desc {
				t.Errorf("%s: hint %d says %q, want %s translated (%q)", lang, i, hints[i].Desc, key, desc)
			}
		}
	}

	if err := i18n.GetManager().SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	orig := config.Keybinds
	t.Cleanup(func() { config.Keybinds = orig })
	config.Keybinds.Global.Cancel = "ctrl+g"
	p := NewCommandPalette(paletteCommands(1), 100, 30)
	frame := p.Render("", 100, 30)
	x, y := cellOf(t, frame, "ctrl+g: close")
	if got := hintKey(t, p.PressHintAt(x, y)); got.String() != "ctrl+g" {
		t.Fatalf("the close hint pressed %q, want the configured cancel key", got.String())
	}
}

// TestCommandPaletteContentIsCentered checks that the input, the divider
// and the command rows stay as far from the right border as from the left
// one (the input draws a cell more than its width, which pushed the box a
// cell wider than its content), and that the hint line, cut short on a
// narrow screen, keeps the box on the screen.
func TestCommandPaletteContentIsCentered(t *testing.T) {
	for _, size := range [][2]int{{120, 36}, {80, 24}, {38, 20}} {
		w, h := size[0], size[1]
		p := NewCommandPalette(paletteCommands(3), w, h)
		frame := p.Render("", w, h)
		if p.geom.width > w {
			t.Errorf("%dx%d: the box is %d cells wide, wider than the screen", w, h, p.geom.width)
		}
		lines := strings.Split(ansi.Strip(frame), "\n")
		_, inputY := cellOf(t, frame, "Type a command")
		divider := ansi.Cut(lines[inputY+1], p.geom.left+1, p.geom.left+p.geom.width-1)
		lead := len(divider) - len(strings.TrimLeft(divider, " "))
		trail := len(divider) - len(strings.TrimRight(divider, " "))
		if lead != trail || lead == 0 {
			t.Errorf("%dx%d: the divider is padded %d cells on the left and %d on the right: %q", w, h, lead, trail, divider)
		}
		for row := range 3 {
			_, y := cellOf(t, frame, fmt.Sprintf("Command %d", row))
			line := ansi.Cut(lines[y], p.geom.left+1, p.geom.left+p.geom.width-1)
			if got := len(line) - len(strings.TrimRight(line, " ")); got != trail {
				t.Errorf("%dx%d: command row %d ends %d cells from the border, the divider %d", w, h, row, got, trail)
			}
		}
		if got := p.input.Width() + ansi.StringWidth(p.input.Prompt) + 1; got != ansi.StringWidth(divider)-lead-trail {
			t.Errorf("%dx%d: the input takes %d cells, the divider %d", w, h, got, ansi.StringWidth(divider)-lead-trail)
		}
		for _, hint := range []string{"enter: run", "esc: close"} {
			if !strings.Contains(ansi.Strip(frame), hint) {
				t.Errorf("%dx%d: the hint line lost %q", w, h, hint)
			}
		}
	}
}

// TestCommandPaletteNarrowHintsKeepTheWayOut checks the hint line of a
// palette too narrow for all its hints: the navigation hint, which cannot
// be clicked, goes first, and in every language how to close the palette
// stays drawn and clickable, however narrow the palette gets.
func TestCommandPaletteNarrowHintsKeepTheWayOut(t *testing.T) {
	p := NewCommandPalette(paletteCommands(3), 44, 20)
	frame := ansi.Strip(p.Render("", 44, 20))
	if strings.Contains(frame, "navigate") || !strings.Contains(frame, "enter: run • esc: close") {
		t.Fatalf("44 columns: the hint line is not just run and close: %q", frame)
	}

	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	for _, lang := range i18n.GetManager().AvailableLanguages() {
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		const w, h = 38, 20 // the narrowest palette
		p := NewCommandPalette(paletteCommands(3), w, h)
		frame := p.Render("", w, h)
		closeHint := cancelKey() + ": " + i18nT("key_hints.close")
		x, y := cellOf(t, frame, closeHint)
		if got := hintKey(t, p.PressHintAt(x+1, y)); got.String() != cancelKey() {
			t.Errorf("%s: the close hint pressed %q, want %q", lang, got.String(), cancelKey())
		}
	}
}
