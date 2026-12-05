package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/floatpane/bubble-overlay"
	"github.com/floatpane/matcha/theme"
)

// The settings, drafts, marketplace and file picker screens share the
// pieces in this file: their token styles, the size they lay out at, the
// pointer shape over what a click activates, buttons, on/off switches,
// clickable key hints and the yes/no confirmation panel.

// listScreenPointer is the pointer shape these screens ask for over what a
// click activates.
const listScreenPointer = "pointer"

// Before the first tea.WindowSizeMsg the screens lay out at this size, so
// that what they draw and what their clicks hit always agree.
const (
	lsFallbackWidth  = 80
	lsFallbackHeight = 24
)

// lsScreenSize returns the size a screen lays out at: its known size, or the
// fallback while it is unknown.
func lsScreenSize(width, height int) (int, int) {
	if width <= 0 || height <= 0 {
		return lsFallbackWidth, lsFallbackHeight
	}
	return width, height
}

// listScreenStyles are the token styles of these screens. They are built
// from the design tokens, which change while the program runs, so
// rebuildListScreenStyles rebuilds them whenever RebuildStyles runs.
type listScreenStyles struct {
	// bold is primary text in bold; muted, faint and tip (faint italic) are
	// secondary and tertiary text.
	bold, muted, faint, tip lipgloss.Style
	// accent is accent text and accentBold its bold form; mark draws accent
	// glyphs such as the on switch.
	accent, accentBold, mark lipgloss.Style
	// danger and dangerBold color destructive questions and errors,
	// success confirmations: the Success token, made readable on the
	// terminal background like AccentStrong, since it is text.
	danger, dangerBold, success lipgloss.Style
	// directory names directories in the file pickers: the theme's
	// directory color, made readable on the terminal background.
	directory lipgloss.Style
}

// lsStyles holds the styles for the current tokens.
var lsStyles = newListScreenStyles()

// rebuildListScreenStyles rebuilds lsStyles from the current tokens.
// RebuildStyles calls it after rebuilding the tokens.
func rebuildListScreenStyles() {
	lsStyles = newListScreenStyles()
}

// newListScreenStyles builds the styles from the current tokens.
func newListScreenStyles() listScreenStyles {
	bg, toward := background(), pole()
	directory := readableOn(theme.ActiveTheme.Directory, bg, toward, accentTextContrast)
	success := readableOn(ui.Success, bg, toward, accentTextContrast)
	return listScreenStyles{
		bold:       lipgloss.NewStyle().Bold(true),
		muted:      lipgloss.NewStyle().Foreground(ui.FgMuted),
		faint:      lipgloss.NewStyle().Foreground(ui.FgFaint),
		tip:        lipgloss.NewStyle().Foreground(ui.FgFaint).Italic(true),
		accent:     lipgloss.NewStyle().Foreground(ui.AccentStrong),
		accentBold: lipgloss.NewStyle().Foreground(ui.AccentStrong).Bold(true),
		mark:       lipgloss.NewStyle().Foreground(ui.Accent),
		danger:     lipgloss.NewStyle().Foreground(ui.Danger),
		dangerBold: lipgloss.NewStyle().Foreground(ui.Danger).Bold(true),
		success:    lipgloss.NewStyle().Foreground(success),
		directory:  lipgloss.NewStyle().Foreground(directory),
	}
}

// Switch glyphs: a filled dot for on, a ring for off.
const (
	lsSwitchOn  = "●"
	lsSwitchOff = "○"
)

// lsSwitch draws a boolean setting as a switch glyph and the translated
// on/off text: the dot in the accent when on, both faint when off.
func lsSwitch(on bool) string {
	if on {
		return lsStyles.mark.Render(lsSwitchOn) + " " + onOff(true)
	}
	return lsStyles.faint.Render(lsSwitchOff + " " + onOff(false))
}

// lsButton draws a button as a " Label " pill: solid accent while it has
// the keyboard focus, the hover colors under the pointer and muted text
// otherwise. Every state is the same width, so a hover never moves it.
func lsButton(label string, focused, hovered bool) string {
	style := lipgloss.NewStyle().Padding(0, 1)
	switch {
	case focused:
		style = style.Background(ui.Accent).Foreground(ui.Contrast).Bold(true)
	case hovered:
		style = style.Background(ui.HoverBg).Foreground(ui.AccentStrong)
	default:
		style = style.Foreground(ui.FgMuted)
	}
	return style.Render(label)
}

// lsButtonWidth is the width lsButton draws label at.
func lsButtonWidth(label string) int {
	return ansi.StringWidth(label) + 2
}

// lsPress returns the command a click on a key hint runs: it sends the key
// press the hint names, which the screen then handles exactly like the key.
// A hint that names no key does nothing.
func lsPress(press string) tea.Cmd {
	msg, ok := keyPressFromString(press)
	if !ok {
		return nil
	}
	return func() tea.Msg { return msg }
}

// lsWrapHints splits hints into lines of at most width cells as
// renderHints draws them, keeping every hint whole, so the help of a narrow
// pane wraps instead of losing hints to an ellipsis. The lines are runs of
// hints, capped at their own length so that appending to one (as
// lsFooterLines does) copies it instead of writing over the next.
func lsWrapHints(hints []keyHint, width int) [][]keyHint {
	separator := ansi.StringWidth(helpSeparator)
	var lines [][]keyHint
	start, used := 0, 0
	for i, h := range hints {
		w := ansi.StringWidth(hintText(h))
		if i > start && used+separator+w > width {
			lines = append(lines, hints[start:i:i])
			start, used = i, 0
		}
		if i > start {
			used += separator
		}
		used += w
	}
	if start < len(hints) {
		lines = append(lines, hints[start:len(hints):len(hints)])
	}
	return lines
}

// lsFooterMaxRows is the most rows a key-hint footer takes when its hints
// do not fit on one.
const lsFooterMaxRows = 2

// lsFooterLines splits hints into the rows of a footer width cells wide:
// one row when they fit, else up to lsFooterMaxRows, the last row holding
// the rest (renderHints cuts what still does not fit). There is always at
// least one row.
func lsFooterLines(hints []keyHint, width int) [][]keyHint {
	lines := lsWrapHints(hints, width)
	switch {
	case len(lines) == 0:
		return [][]keyHint{nil}
	case len(lines) <= lsFooterMaxRows:
		return lines
	}
	last := lines[lsFooterMaxRows-1]
	for _, line := range lines[lsFooterMaxRows:] {
		last = append(last, line...)
	}
	return append(lines[:lsFooterMaxRows-1], last)
}

// lsWrap word-wraps a block of text to width cells, returning its rows; an
// empty text has none.
func lsWrap(text string, width int) []string {
	if text == "" {
		return nil
	}
	if width <= 0 {
		return strings.Split(text, "\n")
	}
	return strings.Split(ansi.Wrap(text, width, ""), "\n")
}

// lsCenter pads line on the left so it sits centred in width cells.
func lsCenter(line string, width int) string {
	return strings.Repeat(" ", max(0, (width-ansi.StringWidth(line))/2)) + line
}

// Confirmation panel geometry.
const (
	// lsDialogPad is the blank space inside the panel's side borders.
	lsDialogPad = 2
	// lsDialogMinWidth and lsDialogMaxWidth bound the panel's width.
	lsDialogMinWidth = 30
	lsDialogMaxWidth = 64
	// lsDialogButtonGap separates the Yes and No buttons.
	lsDialogButtonGap = 3
	// lsDialogKeys is the keyboard hint in the panel's bottom border.
	lsDialogKeys = "(y/n)"
)

// Buttons of a confirmation panel, as buttonAt reports them.
const (
	lsDialogYes = 0
	lsDialogNo  = 1
)

// lsConfirm is a yes/no question drawn as a panel centred on the screen. y
// and n answer it from the keyboard; its Yes and No buttons answer it with
// a click.
type lsConfirm struct {
	// Lines are the question and what it is about. Each is centred, and
	// wrapped when it is too wide.
	Lines []lsLine
}

// lsLine is a line of text and the style it is drawn in. The text is
// styled after it is wrapped, so every row of a long line keeps the style.
type lsLine struct {
	Text  string
	Style lipgloss.Style
}

// lsConfirmBox is a confirmation laid out on a screen: where its panel
// lands, its text rows and where its buttons are.
type lsConfirmBox struct {
	x, y, width, height int
	// rows are the panel's content rows; the row at buttons holds the
	// buttons, starting at inner column buttonsX.
	rows              []string
	buttons, buttonsX int
	yesWidth, noWidth int
}

// layout places the confirmation centred on a screen of the given size. It
// drops its blank rows, then text rows, rather than grow past the screen.
func (c lsConfirm) layout(screenW, screenH int) lsConfirmBox {
	box := lsConfirmBox{yesWidth: lsButtonWidth(t("common.yes")), noWidth: lsButtonWidth(t("common.no"))}
	buttonsW := box.yesWidth + lsDialogButtonGap + box.noWidth
	maxInner := max(1, min(lsDialogMaxWidth, screenW)-2-2*lsDialogPad)
	var text []string
	for _, line := range c.Lines {
		for _, row := range lsWrap(line.Text, maxInner) {
			text = append(text, line.Style.Render(row))
		}
	}
	inner := max(buttonsW, lsDialogMinWidth-2-2*lsDialogPad)
	for _, line := range text {
		inner = max(inner, ansi.StringWidth(line))
	}
	inner = min(inner, maxInner)

	room := max(1, screenH-2)
	blanks := min(3, max(0, room-len(text)-1))
	text = text[:min(len(text), room-1-blanks)]
	if blanks == 3 {
		box.rows = append(box.rows, "")
	}
	for _, line := range text {
		box.rows = append(box.rows, lsCenter(line, inner))
	}
	if blanks >= 1 {
		box.rows = append(box.rows, "")
	}
	box.buttons, box.buttonsX = len(box.rows), max(0, (inner-buttonsW)/2)
	box.rows = append(box.rows, "")
	if blanks >= 2 {
		box.rows = append(box.rows, "")
	}

	box.width = min(screenW, inner+2+2*lsDialogPad)
	box.height = len(box.rows) + 2
	box.x, box.y = max(0, (screenW-box.width)/2), max(0, (screenH-box.height)/2)
	return box
}

// panel is the box's panel without its rows. place draws it and buttonAt
// maps clicks through it, so both agree on where its content lands, also
// when a narrow screen leaves it less padding or no border.
func (b lsConfirmBox) panel() Panel {
	return Panel{Width: b.width, Height: b.height, PadX: lsDialogPad, Footer: lsDialogKeys, Focused: true}
}

// buttonAt returns the button drawn at screen cell (x, y): lsDialogYes,
// lsDialogNo or -1. Only cells of the panel's content count, so on a
// screen too narrow for both buttons the part cut off a button is not
// clickable on the padding or border drawn in its place.
func (b lsConfirmBox) buttonAt(x, y int) int {
	ix, iy, iw, ih := b.panel().Inner()
	col := x - b.x - ix
	if b.buttons >= ih || y != b.y+iy+b.buttons || col < 0 || col >= iw {
		return -1
	}
	yes := b.buttonsX
	no := yes + b.yesWidth + lsDialogButtonGap
	switch {
	case col >= yes && col < yes+b.yesWidth:
		return lsDialogYes
	case col >= no && col < no+b.noWidth:
		return lsDialogNo
	default:
		return -1
	}
}

// place draws the confirmation over base, a screen of the size it was laid
// out for, with the button hovered (lsDialogYes, lsDialogNo, -1 for none)
// in its hover colors. The result keeps base's rows: on a screen too short
// for the panel, the panel's bottom is cut.
func (b lsConfirmBox) place(base string, hovered int) string {
	rows := slices.Clone(b.rows)
	rows[b.buttons] = strings.Repeat(" ", b.buttonsX) +
		lsButton(t("common.yes"), false, hovered == lsDialogYes) +
		strings.Repeat(" ", lsDialogButtonGap) +
		lsButton(t("common.no"), false, hovered == lsDialogNo)
	panel := b.panel()
	panel.Lines = rows
	screen := strings.Split(overlay.Block(base, strings.Split(panel.Render(), "\n"), b.y, b.x), "\n")
	return strings.Join(screen[:min(len(screen), strings.Count(base, "\n")+1)], "\n")
}
