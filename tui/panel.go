package tui

import (
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A panel smaller than this has no room for a border around its content and
// is drawn borderless.
const (
	panelMinBorderWidth  = 8
	panelMinBorderHeight = 3
)

// Panel is the titled, rounded box every screen is built from:
//
//	╭─ Title ───────── Info ─╮
//	│ content                │
//	├────────────────────────┤
//	│ more content           ┃
//	╰──────────── Footer ─╯
//
// Render always draws exactly Width x Height cells. Too small for a border,
// it falls back to an optional title line followed by the content.
type Panel struct {
	// Title leads the top border, Info sits at its right end and Footer at
	// the right end of the bottom border. The title wins space over the
	// info; both shorten with an ellipsis or disappear when there is no room.
	Title, Info, Footer string
	Width, Height       int
	// Focused draws the border in the focus color and the title in the
	// accent; Hovered brightens the border of an unfocused panel.
	Focused, Hovered bool
	// MutedTitle draws the title in FgMuted, neither bold nor in the accent
	// even while focused: for a title that is content, such as the subject
	// of the email a preview shows, rather than the panel's name.
	MutedTitle bool
	// Scroll, when set and needed, replaces the right border next to the
	// content rows it spans (see ScrollTop). The panel owns the track's
	// height: Render, HitScrollbar and ScrollTrack set Scroll.Height, so the
	// scrollbar's mouse methods work on the track as drawn.
	Scroll *Scrollbar
	// ScrollTop is the first content row (0 = the first) the scrollbar spans
	// and ScrollRows how many rows it spans, 0 meaning through the last
	// content row. Set them when only part of the content scrolls, such as
	// the body of a form.
	ScrollTop, ScrollRows int
	// Dividers lists content rows (0 = the first) drawn as a rule joined to
	// the side borders (├───┤) instead of their line, to split the panel
	// into sections. Keep them outside the rows the scrollbar spans.
	Dividers []int
	// Lines is the content, one entry per row (embedded newlines split
	// rows). Lines are cut to the inner width and padded; missing rows are
	// blank and extra rows are dropped.
	Lines []string
	// PadX is the blank space between the side borders and the content.
	PadX int
}

// Bordered reports whether the panel is large enough to draw its border.
func (p Panel) Bordered() bool {
	return p.Width >= panelMinBorderWidth && p.Height >= panelMinBorderHeight
}

// padX returns PadX limited so at least one content column remains.
func (p Panel) padX() int {
	return min(max(0, p.PadX), max(0, (p.Width-3)/2))
}

// titleRows is the number of rows the borderless fallback uses for the title.
func (p Panel) titleRows() int {
	if p.Title != "" && p.Height >= 2 {
		return 1
	}
	return 0
}

// Inner returns the content rectangle relative to the panel's top-left
// corner: where Lines are drawn and where mouse hits on content land.
func (p Panel) Inner() (x, y, w, h int) {
	if !p.Bordered() {
		rows := p.titleRows()
		return 0, rows, max(0, p.Width), max(0, p.Height-rows)
	}
	pad := p.padX()
	return 1 + pad, 1, p.Width - 2 - 2*pad, p.Height - 2
}

// ScrollbarColumn returns the column of the right border, where the
// scrollbar is drawn, relative to the panel; -1 when the panel has no border.
func (p Panel) ScrollbarColumn() int {
	if !p.Bordered() {
		return -1
	}
	return p.Width - 1
}

// ScrollTrack returns the panel row of the scrollbar track's first cell and
// the track's height, 0 when the panel has no border to draw it on, and
// sizes Scroll (when set) to that height. Render and HitScrollbar size it
// the same way; call ScrollTrack before driving Scroll from a panel that
// has not been drawn or hit-tested at its current size. A drag passes the
// pointer's panel row minus top to Scroll.Drag.
func (p Panel) ScrollTrack() (top, height int) {
	if p.Bordered() {
		_, innerY, _, innerH := p.Inner()
		first := min(max(0, p.ScrollTop), innerH)
		height = innerH - first
		if p.ScrollRows > 0 {
			height = min(height, p.ScrollRows)
		}
		top = innerY + first
	}
	if p.Scroll != nil {
		p.Scroll.Height = height
	}
	return top, height
}

// HitScrollbar reports whether the cell (x, y), relative to the panel, lies
// on the drawn scrollbar, and if so which row of its track.
func (p Panel) HitScrollbar(x, y int) (trackY int, ok bool) {
	top, height := p.ScrollTrack()
	if !p.scrollbarDrawn() || x != p.ScrollbarColumn() || y < top || y >= top+height {
		return 0, false
	}
	return y - top, true
}

// scrollbarDrawn reports whether the scrollbar replaces part of the right
// border. Scroll must be sized first (see ScrollTrack).
func (p Panel) scrollbarDrawn() bool {
	return p.Scroll != nil && p.Bordered() && p.Scroll.Needed()
}

// isDivider reports whether content row i is drawn as a divider.
func (p Panel) isDivider(i int) bool {
	return slices.Contains(p.Dividers, i)
}

// borderColor is the border color for the panel's state.
func (p Panel) borderColor() color.Color {
	switch {
	case p.Focused:
		return ui.BorderFocus
	case p.Hovered:
		return ui.FgFaint
	default:
		return ui.Border
	}
}

// titleStyle draws the title: bold, in the accent while focused, or plain
// and muted for a MutedTitle.
func (p Panel) titleStyle() lipgloss.Style {
	if p.MutedTitle {
		return lipgloss.NewStyle().Foreground(ui.FgMuted)
	}
	style := lipgloss.NewStyle().Bold(true)
	if p.Focused {
		return style.Foreground(ui.AccentStrong)
	}
	return style.Foreground(ui.Fg)
}

// Render draws the panel at exactly Width x Height cells.
func (p Panel) Render() string {
	if p.Height <= 0 {
		return ""
	}
	if !p.Bordered() {
		return p.renderBorderless()
	}
	trackTop, _ := p.ScrollTrack()
	border := lipgloss.NewStyle().Foreground(p.borderColor())
	_, innerY, w, h := p.Inner()
	pad := strings.Repeat(" ", p.padX())
	left := border.Render("│")
	divider := border.Render("├" + strings.Repeat("─", p.Width-2))
	right := p.rightBorder(border, h, trackTop-innerY)

	rows := make([]string, 0, p.Height)
	rows = append(rows, p.topBorder(border))
	for i, line := range fitLines(p.Lines, w, h) {
		if p.isDivider(i) {
			rows = append(rows, divider+right[i])
			continue
		}
		rows = append(rows, left+pad+line+pad+right[i])
	}
	rows = append(rows, p.bottomBorder(border))
	return strings.Join(rows, "\n")
}

// renderBorderless is the fallback for panels too small for a border: the
// title on its own line (when there are at least two rows), then the
// content, with divider rows drawn as plain rules.
func (p Panel) renderBorderless() string {
	width := max(0, p.Width)
	rows := make([]string, 0, p.Height)
	if p.titleRows() == 1 {
		title := fitLabel(p.Title, width)
		rows = append(rows, fitLines([]string{p.titleStyle().Render(title)}, width, 1)...)
	}
	_, _, w, h := p.Inner()
	rule := lipgloss.NewStyle().Foreground(ui.Border).Render(strings.Repeat("─", w))
	for i, line := range fitLines(p.Lines, w, h) {
		if p.isDivider(i) {
			line = rule
		}
		rows = append(rows, line)
	}
	return strings.Join(rows, "\n")
}

// rightBorder returns the right border cell of each content row (rows of
// them): the plain border, a joint on divider rows, and the scrollbar, when
// it is needed, on the rows its track spans from content row first on.
func (p Panel) rightBorder(border lipgloss.Style, rows, first int) []string {
	cells := make([]string, rows)
	plain, joint := border.Render("│"), border.Render("┤")
	for i := range cells {
		cells[i] = plain
		if p.isDivider(i) {
			cells[i] = joint
		}
	}
	if !p.scrollbarDrawn() {
		return cells
	}
	for i, cell := range p.Scroll.Render() {
		cells[first+i] = cell
	}
	return cells
}

// topBorder draws ╭─ Title ───── Info ─╮.
func (p Panel) topBorder(border lipgloss.Style) string {
	title, info := fitBorderLabels(p.Title, p.Info, p.Width-2)
	var b strings.Builder
	b.WriteString(border.Render("╭"))
	used := 0
	if title != "" {
		b.WriteString(border.Render("─"))
		b.WriteString(" ")
		b.WriteString(p.titleStyle().Render(title))
		b.WriteString(" ")
		used += 3 + ansi.StringWidth(title)
	}
	if info != "" {
		used += 3 + ansi.StringWidth(info)
	}
	b.WriteString(border.Render(strings.Repeat("─", p.Width-2-used)))
	if info != "" {
		faint := lipgloss.NewStyle().Foreground(ui.FgFaint)
		b.WriteString(" ")
		b.WriteString(faint.Render(info))
		b.WriteString(" ")
		b.WriteString(border.Render("─"))
	}
	b.WriteString(border.Render("╮"))
	return b.String()
}

// bottomBorder draws ╰──────── Footer ─╯.
func (p Panel) bottomBorder(border lipgloss.Style) string {
	_, footer := fitBorderLabels("", p.Footer, p.Width-2)
	fill := p.Width - 2
	tail := ""
	if footer != "" {
		fill -= 3 + ansi.StringWidth(footer)
		tail = " " + lipgloss.NewStyle().Foreground(ui.FgFaint).Render(footer) + " " + border.Render("─")
	}
	return border.Render("╰"+strings.Repeat("─", fill)) + tail + border.Render("╯")
}

// fitBorderLabels fits a left and a right label into a border run of n cells
// laid out as "─ left ─…─ right ─": each label takes three cells of
// decoration and at least one fill cell separates them. The left label is
// fitted first, so it wins the space.
func fitBorderLabels(left, right string, n int) (string, string) {
	left = fitLabel(left, n-4)
	used := 0
	if left != "" {
		used = 3 + ansi.StringWidth(left)
	}
	right = fitLabel(right, n-used-4)
	return left, right
}

// labelSpaces turns the line breaks and tabs a label may carry (a folded
// mail subject keeps its tab) into spaces. Measured as zero cells, a tab
// would still be drawn four wide by lipgloss and a carriage return would
// move the cursor, breaking the border's exact width. Escape sequences stay:
// Info may be styled.
var labelSpaces = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

// fitLabel shortens a one-line label to at most n cells with an ellipsis,
// and drops it when not even one character and the ellipsis fit.
func fitLabel(label string, n int) string {
	label = labelSpaces.Replace(label)
	if ansi.StringWidth(label) <= max(0, n) {
		return label
	}
	if n < 2 {
		return ""
	}
	return ansi.Truncate(label, n, "…")
}

// fitLines returns exactly h rows of exactly w cells from lines: rows are
// cut or padded with spaces, missing rows are blank and extra rows dropped.
func fitLines(lines []string, w, h int) []string {
	if h <= 0 {
		return nil
	}
	if w <= 0 {
		return make([]string, h)
	}
	return strings.Split(fitBox(strings.Join(lines, "\n"), w, h), "\n")
}
