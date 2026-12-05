package tui

import (
	"regexp"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	overlay "github.com/floatpane/bubble-overlay"
)

// paletteMaxVisible caps how many command rows are drawn at once; the visible
// window scrolls to keep the cursor in view.
const paletteMaxVisible = 8

// PaletteCommand is a single selectable entry in the command palette.
type PaletteCommand struct {
	// Title is the human-readable label shown in the list.
	Title string
	// Hint is an optional keybind shown dimmed on the right (e.g. "r").
	Hint string
	// Keywords are extra, hidden search terms used for matching only.
	Keywords string
	// Action produces the message dispatched when the command is chosen.
	Action func() tea.Msg
}

// CommandPalette is a modal overlay that fuzzy-filters a list of commands,
// modeled after the Zed / VS Code command palette. It is owned and driven by
// the top-level model, which decides when to open it and feeds it key events.
type CommandPalette struct {
	input    textinput.Model
	all      []PaletteCommand
	filtered []int // indices into all, in display order
	cursor   int   // index into filtered
	top      int   // first visible row (index into filtered)
	width    int
	height   int

	// geom is where Render last drew the box; hover and pointer shapes
	// hit-test it, so they always match what is on screen.
	geom paletteGeometry
	// pointer is the last hovered cell, for PointerShape.
	pointer pointerPos
	// scroll is the scrollbar drawn on the box's right border when more
	// commands match than fit; it keeps the hover and drag state.
	scroll Scrollbar
	// hoverHint is the clickable key hint under the pointer (an index into
	// footerHints), -1 for none.
	hoverHint int
}

// paletteGeometry locates the drawn palette on the screen.
type paletteGeometry struct {
	valid bool
	// left, top, width and height bound the box, border included.
	left, top, width, height int
	// rowX0 and rowX1 bound the command rows' columns (rowX1 exclusive);
	// rowY0 is the screen row of the first visible command.
	rowX0, rowX1, rowY0 int
	// rows is the number of visible commands and first the index (into
	// filtered) of the topmost one.
	rows, first int
	// scrollX is the column of the scrollbar, -1 when none is drawn.
	scrollX int
	// hintsX and hintsY locate the key hints line under the commands, and
	// hints are where its hints are drawn, from hintsX on.
	hintsX, hintsY int
	hints          []hintHit
}

// contains reports whether screen cell (x, y) lies on the box.
func (g paletteGeometry) contains(x, y int) bool {
	return g.valid && x >= g.left && x < g.left+g.width && y >= g.top && y < g.top+g.height
}

// rowAt returns the visible command row (0 = topmost) at screen cell (x, y).
func (g paletteGeometry) rowAt(x, y int) (int, bool) {
	if !g.valid || x < g.rowX0 || x >= g.rowX1 || y < g.rowY0 || y >= g.rowY0+g.rows {
		return 0, false
	}
	return y - g.rowY0, true
}

// onScrollbar reports whether screen cell (x, y) lies on the drawn scrollbar.
func (g paletteGeometry) onScrollbar(x, y int) bool {
	return g.valid && g.scrollX >= 0 && x == g.scrollX && y >= g.rowY0 && y < g.rowY0+g.rows
}

// hintAt returns the clickable key hint drawn at screen cell (x, y), an
// index into footerHints, or -1.
func (g paletteGeometry) hintAt(x, y int) int {
	if !g.valid || y != g.hintsY {
		return -1
	}
	return hintAt(g.hints, x-g.hintsX)
}

// NewCommandPalette builds a palette over the given commands sized to the
// available terminal width and height.
func NewCommandPalette(commands []PaletteCommand, width, height int) *CommandPalette {
	ti := textinput.New()
	ti.Placeholder = "Type a command…"
	ti.Prompt = "> "
	ti.CharLimit = 128
	ti.Focus()
	ti.SetStyles(ThemedTextInputStyles())

	p := &CommandPalette{
		input:     ti,
		all:       commands,
		width:     width,
		height:    height,
		hoverHint: -1,
	}
	p.filter()
	return p
}

func (p *CommandPalette) Init() tea.Cmd { return textinput.Blink }

// SetSize updates the dimensions used to center and size the overlay.
func (p *CommandPalette) SetSize(width, height int) {
	p.width = width
	p.height = height
}

// Update feeds an event to the palette. List navigation is handled here; any
// other key is forwarded to the text input and re-filters the list. Selection
// and dismissal are handled by the owner via SelectedCmd.
func (p *CommandPalette) Update(msg tea.Msg) tea.Cmd {
	if wheel, ok := msg.(tea.MouseWheelMsg); ok {
		switch wheel.Button {
		case tea.MouseWheelDown:
			p.moveCursor(1)
		case tea.MouseWheelUp:
			p.moveCursor(-1)
		default:
		}
		return nil
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "up", "ctrl+p", "ctrl+k":
			p.moveCursor(-1)
			return nil
		case keyDown, "ctrl+n", "ctrl+j":
			p.moveCursor(1)
			return nil
		}
	}

	prev := p.input.Value()
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	if p.input.Value() != prev {
		p.filter()
	}
	return cmd
}

// SelectedCmd returns the action command for the highlighted entry, or nil if
// the list is empty.
func (p *CommandPalette) SelectedCmd() tea.Cmd {
	if p.cursor < 0 || p.cursor >= len(p.filtered) {
		return nil
	}
	action := p.all[p.filtered[p.cursor]].Action
	if action == nil {
		return nil
	}
	return func() tea.Msg { return action() }
}

func (p *CommandPalette) moveCursor(delta int) {
	if len(p.filtered) == 0 {
		return
	}
	p.cursor = (p.cursor + delta + len(p.filtered)) % len(p.filtered)
	switch {
	case p.cursor < p.top:
		p.top = p.cursor
	case p.cursor >= p.top+paletteMaxVisible:
		p.top = p.cursor - paletteMaxVisible + 1
	}
}

// filter rebuilds the visible list from the current query using a
// case-insensitive subsequence match against each command's title and
// keywords. An empty query shows everything in its original order.
func (p *CommandPalette) filter() {
	query := strings.ToLower(strings.TrimSpace(p.input.Value()))
	p.filtered = p.filtered[:0]
	for i, c := range p.all {
		if query == "" || subsequenceMatch(strings.ToLower(c.Title+" "+c.Keywords), query) {
			p.filtered = append(p.filtered, i)
		}
	}
	p.cursor = 0
	p.top = 0
}

// subsequenceMatch reports whether every rune of query appears in haystack in
// order (not necessarily contiguously) — the classic fuzzy-finder match.
func subsequenceMatch(haystack, query string) bool {
	if query == "" {
		return true
	}
	qr := []rune(query)
	qi := 0
	for _, hc := range haystack {
		if hc == qr[qi] {
			qi++
			if qi == len(qr) {
				return true
			}
		}
	}
	return false
}

// boxWidth returns the inner width available for command rows.
func (p *CommandPalette) boxWidth() int {
	w := p.width - 8
	if w > 64 {
		w = 64
	}
	if w < 32 {
		w = 32
	}
	return w
}

// frameStyle is the border and padding drawn around the palette content.
func (p *CommandPalette) frameStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ui.BorderFocus).
		Padding(1, 2)
}

// content renders the palette body (without its frame) and returns the body
// row of the first command row and where the key hints on its last line
// are drawn.
func (p *CommandPalette) content() (string, int, []hintHit) {
	inner := p.boxWidth()
	// The input draws a cell more than its width, the cursor's after the
	// text: so sized it ends with the divider and the rows, as far from the
	// right border as it starts from the left one.
	p.input.SetWidth(inner - lipgloss.Width(p.input.Prompt) - 1)

	var b strings.Builder
	header := p.input.View() + "\n" +
		lipgloss.NewStyle().Foreground(ui.Border).Render(strings.Repeat("─", inner))
	b.WriteString(header)
	b.WriteString("\n")

	if len(p.filtered) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(ui.FgMuted).Render("No matching commands"))
	} else {
		end := min(p.top+paletteMaxVisible, len(p.filtered))
		for i := p.top; i < end; i++ {
			b.WriteString(p.renderRow(p.all[p.filtered[i]], i == p.cursor, inner))
			if i < end-1 {
				b.WriteString("\n")
			}
		}
	}

	b.WriteString("\n")
	hints, hits := renderHints(p.footerHints(inner), inner, p.hoverHint)
	b.WriteString(hints)

	return b.String(), lipgloss.Height(header), hits
}

// footerHints are the key hints under the commands for a line width cells
// wide, worded like every footer: moving the selection (not clickable: a
// click could not tell which way), and the keys the root's palette
// handling acts on, enter running the selected command and the cancel key
// closing the palette. When they do not all fit (a narrow screen, a long
// translation), hints go from the front, moving the selection first, then
// running (a click on a command runs it too), so that how to close the
// palette stays in sight.
func (p *CommandPalette) footerHints(width int) []keyHint {
	hints := hintsFromEntries([]helpEntry{
		helpItem("", "↑/↓", t("key_hints.navigate")),
		helpItem("", keyEnter, t("key_hints.run")),
		helpItem("", cancelKey(), t("key_hints.close")),
	})
	for len(hints) > 1 {
		if hits, _ := layoutHints(hints, width); len(hits) == len(hints) {
			break
		}
		hints = hints[1:]
	}
	return hints
}

// visibleRows returns how many command rows are drawn.
func (p *CommandPalette) visibleRows() int {
	return max(0, min(len(p.filtered), p.top+paletteMaxVisible)-p.top)
}

// box renders the framed palette and returns the box row of the first
// command and where the key hints are drawn on their line. When more
// commands match than fit, a scrollbar replaces the right border next to
// the command rows.
func (p *CommandPalette) box() (string, int, []hintHit) {
	body, firstRow, hits := p.content()
	frame := p.frameStyle()
	box := frame.Render(body)
	firstRow += frame.GetBorderTopSize() + frame.GetPaddingTop()

	p.scroll.Total, p.scroll.Visible = len(p.filtered), paletteMaxVisible
	p.scroll.Offset, p.scroll.Height = p.top, p.visibleRows()
	if !p.scroll.Needed() {
		return box, firstRow, hits
	}
	lines := strings.Split(box, "\n")
	for i, cell := range p.scroll.Render() {
		line := lines[firstRow+i]
		lines[firstRow+i] = ansi.Truncate(line, ansi.StringWidth(line)-1, "") + cell
	}
	return strings.Join(lines, "\n"), firstRow, hits
}

// View renders the palette box on its own (without the background).
func (p *CommandPalette) View() string {
	box, _, _ := p.box()
	return box
}

// layout renders the box and places it centered on a screenW × screenH
// screen, exactly where Render's overlay.Center draws it.
func (p *CommandPalette) layout(screenW, screenH int) (string, paletteGeometry) {
	box, firstRow, hits := p.box()
	frame := p.frameStyle()
	g := paletteGeometry{valid: true, width: lipgloss.Width(box), height: lipgloss.Height(box), scrollX: -1}
	g.left = max(0, (screenW-g.width)/2)
	g.top = max(0, (screenH-g.height)/2)
	g.rowX0 = g.left + frame.GetBorderLeftSize() + frame.GetPaddingLeft()
	g.rowX1 = g.left + g.width - frame.GetBorderRightSize() - frame.GetPaddingRight()
	g.rowY0 = g.top + firstRow
	g.rows, g.first = p.visibleRows(), p.top
	if p.scroll.Needed() {
		g.scrollX = g.left + g.width - 1
	}
	// The hints are the body's last line.
	g.hintsX = g.rowX0
	g.hintsY = g.top + g.height - frame.GetBorderBottomSize() - frame.GetPaddingBottom() - 1
	g.hints = hits
	return box, g
}

// ClickAt handles a click at screen cell (x, y), using the same geometry as
// Render: the box centered on the width × height screen the palette was
// sized to (NewCommandPalette / SetSize). A click on a command row selects
// that command and reports hit; a click on the scrollbar scrolls the list
// (and starts dragging it); inside reports whether the cell lies within the
// palette box at all, so callers can dismiss the palette on a click outside
// it.
func (p *CommandPalette) ClickAt(x, y int) (hit, inside bool) {
	g := p.sizedGeometry()
	if !g.contains(x, y) {
		return false, false
	}
	if g.onScrollbar(x, y) {
		p.scrollTo(p.scroll.Press(y - g.rowY0))
		return false, true
	}
	row, ok := g.rowAt(x, y)
	if !ok {
		return false, true
	}
	p.cursor = g.first + row
	return true, true
}

// PressHintAt returns the command a click at screen cell (x, y) runs when
// it lands on a clickable key hint under the commands, nil anywhere else.
// The command presses the hint's key (see HintPressMsg), which the root
// handles as the typed key: enter runs the selected command, the cancel
// key closes the palette. Like ClickAt it hit-tests the box centered on
// the screen the palette was sized to.
func (p *CommandPalette) PressHintAt(x, y int) tea.Cmd {
	g := p.sizedGeometry()
	if i := g.hintAt(x, y); i >= 0 {
		return hintPressCmd(g.hints[i].Press)
	}
	return nil
}

// sizedGeometry is the palette's placement on the screen it was sized to,
// which mouse clicks and drags hit-test.
func (p *CommandPalette) sizedGeometry() paletteGeometry {
	_, g := p.layout(p.width, p.height)
	return g
}

// DragTo continues a scrollbar drag started by ClickAt with the pointer at
// screen row y, and reports whether the list scrolled.
func (p *CommandPalette) DragTo(y int) bool {
	if !p.scroll.Dragging() {
		return false
	}
	before := p.top
	p.scrollTo(p.scroll.Drag(y - p.sizedGeometry().rowY0))
	return p.top != before
}

// EndDrag ends a scrollbar drag and reports whether one was in progress.
func (p *CommandPalette) EndDrag() bool {
	return p.scroll.Release()
}

// scrollTo shows the commands from offset on, keeping the cursor on a
// visible row so enter runs a command the user can see.
func (p *CommandPalette) scrollTo(offset int) {
	p.top = min(max(0, offset), max(0, len(p.filtered)-paletteMaxVisible))
	p.cursor = min(max(p.cursor, p.top), p.top+paletteMaxVisible-1)
}

// HoverAt follows the pointer at screen cell (x, y), as last drawn by Render:
// over a command it moves the cursor there, the way VS Code's palette
// follows the mouse, and over the scrollbar or a clickable key hint it
// highlights that. (-1, -1) means the pointer left. It reports whether
// the palette needs redrawing. Pure motion also proves the mouse button is
// up, so it ends a scrollbar drag whose release was lost.
func (p *CommandPalette) HoverAt(x, y int) bool {
	ended := p.scroll.Release()
	p.pointer.set(x, y)
	changed := p.scroll.SetHovered(p.geom.onScrollbar(x, y)) || ended
	if hint := p.geom.hintAt(x, y); hint != p.hoverHint {
		p.hoverHint = hint
		changed = true
	}
	row, ok := p.geom.rowAt(x, y)
	if !ok {
		return changed
	}
	idx := p.geom.first + row
	if idx >= len(p.filtered) || idx == p.cursor {
		return changed
	}
	p.cursor = idx
	return true
}

// PointerShape returns "pointer" while the pointer is over a command, the
// scrollbar or a clickable key hint.
func (p *CommandPalette) PointerShape() string {
	if !p.pointer.inside {
		return ""
	}
	x, y := p.pointer.x, p.pointer.y
	if _, ok := p.geom.rowAt(x, y); ok || p.geom.onScrollbar(x, y) || p.geom.hintAt(x, y) >= 0 {
		return "pointer"
	}
	return ""
}

// renderRow draws one command row at exactly inner cells: the selection
// marker, the title and the hint aligned right, on the selection background
// when selected.
func (p *CommandPalette) renderRow(cmd PaletteCommand, selected bool, inner int) string {
	titleStyle := lipgloss.NewStyle().Foreground(ui.Fg).Bold(selected)
	hintStyle := lipgloss.NewStyle().Foreground(ui.FgFaint)
	if selected {
		hintStyle = hintStyle.Foreground(ui.FgMuted)
	}
	const prefixWidth = 2 // marker and a space
	row := selectionMarker(selected) + " " + titleStyle.Render(cmd.Title)
	if cmd.Hint != "" {
		gap := max(1, inner-prefixWidth-lipgloss.Width(cmd.Title)-lipgloss.Width(cmd.Hint))
		row += strings.Repeat(" ", gap) + hintStyle.Render(cmd.Hint)
	}
	return paintRow(row, inner, selected, false)
}

// Render composites the palette box as a floating layer centered over the given
// background using overlay.Center from github.com/floatpane/bubble-overlay.
// The background stays visible on all sides, dimmed behind the palette (see
// scrim); only the box's own cells are replaced. It remembers where the box
// landed, for HoverAt and PointerShape.
func (p *CommandPalette) Render(background string, screenW, screenH int) string {
	box, g := p.layout(screenW, screenH)
	p.geom = g
	return overlay.Center(scrim(background), box, screenW, screenH)
}

// scrim dims a screen drawn behind a modal: every line keeps its text but
// loses its colors and styles and is drawn in the faint text color, so
// nothing behind the modal (the home screen's logo in the accent) competes
// with it. Images drawn as text are blanked instead (see hideImageCells), as
// the other images are hidden behind modals too.
func scrim(screen string) string {
	faint := lipgloss.NewStyle().Foreground(ui.FgFaint)
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		if text := hideImageCells(ansi.Strip(line)); text != "" {
			lines[i] = faint.Render(text)
		} else {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// imageCell matches one cell of a Kitty image drawn as text, which is how
// images are shown inside tmux (see view/kitty_tmux.go): the placeholder
// character followed by its row, column and image id diacritics.
var imageCell = regexp.MustCompile(string(kitty.Placeholder) + `\p{Mn}*`)

// hideImageCells blanks the cells of Kitty images drawn as text. Such a
// cell names its image through its foreground color, so recolored it would
// show another image, or none; each becomes one blank cell, which keeps the
// line's width.
func hideImageCells(text string) string {
	return imageCell.ReplaceAllLiteralString(text, " ")
}
