package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The small form screens (the login form, the contact, mailing list and
// signature editors) share one look: a titled card centred on the screen,
// labelled field rows inside it and clickable key hints on the last row.

// rebuildFormStyles rebuilds the package-level style of the plugins'
// floating components from the active theme. RebuildStyles calls it, so a
// theme switch reaches them too; the form screens themselves build their
// styles from the tokens while rendering.
func rebuildFormStyles() {
	componentOverlayStyle = newComponentOverlayStyle()
}

// Form card geometry, in cells.
const (
	// formCardPadX is the blank column between a card's border and its rows.
	formCardPadX = 1
	// formRowLead is the cells before a field's label: the focus marker and
	// a space.
	formRowLead = 2
	// formLabelGap is the blank run between a label and its field.
	formLabelGap = "  "
	// formFooterMinRows is the shortest screen that still gets a footer.
	formFooterMinRows = 3
)

// formScreen is where a form screen draws its card and its footer of key
// hints, in screen cells. Views compute it for View, clicks and hover alike,
// so what a click hits is always what is drawn there.
type formScreen struct {
	// width x height is the area drawn: the screen, or the natural size of
	// the card and the footer while the screen size is unknown.
	width, height int
	cardX, cardY  int
	cardW, cardH  int
	hints         []keyHint
	footerW       int       // the width kept for the hints (see formFooter)
	hits          []hintHit // relative to footerX
	footerX       int
	footerY       int // -1 without a footer
}

// formFooter is the key hints a form screen draws on its last row and the
// width kept for them: that of the widest hints the screen draws in any of
// its states. The hints start where that width is centred, so hints that
// come and go with the focus leave the others where they are instead of
// moving the whole footer to centre it again.
type formFooter struct {
	hints []keyHint
	width int
}

// footerOf returns the footer drawing hints, kept as wide as the widest of
// them and of the other hints the screen draws in its other states.
func footerOf(hints []keyHint, others ...[]keyHint) formFooter {
	_, width := layoutHints(hints, 0)
	for _, set := range others {
		_, w := layoutHints(set, 0)
		width = max(width, w)
	}
	return formFooter{hints: hints, width: width}
}

// formSize returns the screen size a form lays itself out for: the size
// given, or 0 x 0 (unknown, the natural size) unless both are known.
func formSize(width, height int) (int, int) {
	if width <= 0 || height <= 0 {
		return 0, 0
	}
	return width, height
}

// formCardWidth returns the width of a card of at most maxW cells on a
// screen width cells wide (0 or less: unknown, the card takes maxW).
func formCardWidth(width, maxW int) int {
	if width <= 0 {
		return maxW
	}
	return min(maxW, width)
}

// formCardRows returns the rows a card may take on a screen height rows tall:
// all of them but the footer's, or unlimited while the height is unknown.
func formCardRows(height int) int {
	switch {
	case height <= 0:
		return unlimitedRows
	case height >= formFooterMinRows:
		return height - 1
	default:
		return height
	}
}

// anchorFormScreen places a card cardW x cardH cells in the rows above the
// footer, which sits on the last row of a screen width x height cells (see
// placeFooter). The card's top is where a card anchorH rows tall is
// centred: a card whose height changes with what it holds (fields coming
// and going, a list opening under a field) keeps one anchor whatever it
// holds, so it grows and shrinks at its bottom only and nothing above the
// change moves under the pointer or the caret. The card gets the rows from
// its top down to the footer at most: cardH is cut to them. While the size
// is unknown the screen takes the card's natural size with the footer
// right under it.
func anchorFormScreen(width, height, cardW, cardH, anchorH int, footer formFooter) formScreen {
	s := formScreen{width: width, height: height, cardW: cardW, cardH: cardH, hints: footer.hints, footerW: footer.width, footerY: -1}
	if width <= 0 || height <= 0 {
		s.width, s.height = max(cardW, footer.width), cardH+1
		s.placeFooter()
		return s
	}
	rows := formCardRows(height)
	s.cardX, s.cardY = max(0, (width-cardW)/2), max(0, (rows-anchorH)/2)
	s.cardH = min(cardH, rows-s.cardY)
	if rows < height {
		s.placeFooter()
	}
	return s
}

// formInnerWidth returns the width of the rows of a card at most maxW cells
// wide on a screen width x height cells: the card without its border and
// padding, or the whole card when it has no room for a border.
func formInnerWidth(width, height, maxW int) int {
	width, height = formSize(width, height)
	card := Panel{Width: formCardWidth(width, maxW), Height: formCardRows(height), PadX: formCardPadX}
	_, _, w, _ := card.Inner()
	return w
}

// formCard is a titled card centred above the footer, in screen cells, and
// the rectangle its rows are drawn in.
type formCard struct {
	screen formScreen
	card   Panel // without its lines
	// innerX, innerY is the first row's first cell; innerW x innerH the
	// rows' area.
	innerX, innerY, innerW, innerH int
}

// placeFormCard lays out a card titled title, at most maxW cells wide and
// as tall as its content of rows lines (fewer when the screen is shorter),
// centred on a screen width x height cells above the footer.
func placeFormCard(width, height, maxW int, title string, rows int, footer formFooter) formCard {
	return placeGrowingFormCard(width, height, maxW, title, rows, rows, footer)
}

// placeGrowingFormCard is placeFormCard for a card whose first base rows of
// content always show while the rest comes and goes (a list opening under
// its last field): the card sits where it is centred holding base rows and
// grows downward from there (see anchorFormScreen), its content cut to the
// rows left above the footer. Pass base = rows for a card centred on all of
// its content.
func placeGrowingFormCard(width, height, maxW int, title string, base, rows int, footer formFooter) formCard {
	width, height = formSize(width, height)
	cardW := formCardWidth(width, maxW)
	card := Panel{Title: title, Width: cardW, Height: formCardRows(height), PadX: formCardPadX}
	_, _, _, room := card.Inner()
	chrome := card.Height - room
	cardH, anchorH := chrome+min(max(0, rows), room), chrome+min(max(0, base), room)
	c := formCard{screen: anchorFormScreen(width, height, cardW, cardH, anchorH, footer)}
	card.Height = c.screen.cardH
	c.card = card
	x, y, w, h := card.Inner()
	c.innerX, c.innerY, c.innerW, c.innerH = c.screen.cardX+x, c.screen.cardY+y, w, h
	return c
}

// rowAt returns the row of the card's content drawn at (x, y) (0 = the
// first), or -1.
func (c formCard) rowAt(x, y int) int {
	i := y - c.innerY
	if i < 0 || i >= c.innerH || x < c.innerX || x >= c.innerX+c.innerW {
		return -1
	}
	return i
}

// draw renders the card with its rows and the footer (with hint hovered
// lit up, -1 for none) at exactly the screen's size.
func (c formCard) draw(rows []string, hovered int) string {
	card := c.card
	card.Lines = rows
	return c.screen.draw(strings.Split(card.Render(), "\n"), hovered).render(c.screen.width)
}

// editorCardWidth is the widest the editors' cards get.
const editorCardWidth = 64

// editorInputWidth returns the width that makes an editor's field rows fill
// its card on a screen width x height cells: the rows less the label column
// (sized for labels), the gap and the input's cursor cell, and never less
// than one cell.
func editorInputWidth(width, height int, labels []string) int {
	inner := formInnerWidth(width, height, editorCardWidth)
	return max(1, inner-formValueX(formGutter(labels, inner))-1)
}

// editorHints are the keys of the contact and mailing list editors: the
// next field and going back with the user's cancel key, then saving when
// enter saves, on the last field. On the first, enter moves on as tab does,
// so it gets no hint of its own there. The hints that stay come first: the
// footer keeps them in place while the saving one comes and goes.
func editorHints(saves bool) []keyHint {
	pairs := [][2]string{
		{"tab", t("editor.next_field")},
		{cancelKey(), t("editor.back")},
	}
	if saves {
		pairs = append(pairs, [2]string{keyEnter, t("editor.save")})
	}
	return formHints(pairs...)
}

// focusFormInput focuses inputs[focus] and blurs the others, returning the
// focused input's cursor command.
func focusFormInput(inputs []*textinput.Model, focus int) tea.Cmd {
	var cmd tea.Cmd
	for i, in := range inputs {
		if i == focus {
			cmd = in.Focus()
		} else {
			in.Blur()
		}
	}
	return cmd
}

// formStack is a card centred on the screen with the home logo above it and
// a few rows under it (an error, the progress), in the rows above the
// footer: the password prompt and the setup guide.
type formStack struct {
	screen       formScreen
	logo         homeLogo // no lines when left out
	logoX, logoY int
	underY       int // the first row under the card, -1 when left out
}

// stackForm lays out a card cardW x cardH cells with logo above it and under
// rows under it on a screen width x height cells, centring the block in the
// rows above the footer. Short screens lose the logo first, then the rows
// under the card. While the size is unknown everything takes its natural
// size, the footer after a blank row.
func stackForm(width, height, cardW, cardH, under int, logo homeLogo, footer formFooter) formStack {
	width, height = formSize(width, height)
	rows := formCardRows(height)
	block := func() int {
		h := cardH + under
		if len(logo.lines) > 0 {
			h += len(logo.lines) + homeGap
		}
		return h
	}
	if block() > rows {
		logo = homeLogo{}
	}
	if block() > rows {
		under = 0
	}

	s := formScreen{width: width, height: height, cardW: cardW, cardH: cardH, hints: footer.hints, footerW: footer.width, footerY: -1}
	if width <= 0 {
		s.width = max(logo.width, cardW, footer.width)
		rows = block()
		s.height = rows + 2
		s.placeFooter()
	} else if rows < height {
		s.placeFooter()
	}

	f := formStack{logo: logo, underY: -1}
	top := max(0, (rows-block())/2)
	if len(logo.lines) > 0 {
		f.logoX, f.logoY = max(0, (s.width-logo.width)/2), top
		top += len(logo.lines) + homeGap
	}
	s.cardX, s.cardY = max(0, (s.width-cardW)/2), top
	if under > 0 {
		f.underY = top + cardH
	}
	f.screen = s
	return f
}

// placeFooter puts the key hints on the screen's last row, from the column
// where the width kept for them is centred (see formFooter), dropping the
// hints that do not fit from there to the screen's edge.
func (s *formScreen) placeFooter() {
	s.footerX = max(0, (s.width-min(s.width, s.footerW))/2)
	s.hits, _ = layoutHints(s.hints, s.width-s.footerX)
	s.footerY = s.height - 1
}

// hintAt returns the footer hint drawn at (x, y), or -1.
func (s formScreen) hintAt(x, y int) int {
	if s.footerY < 0 || y != s.footerY {
		return -1
	}
	return hintAt(s.hits, x-s.footerX)
}

// clickableHintAt returns the footer hint drawn at (x, y) when a click on it
// presses a key, or -1.
func (s formScreen) clickableHintAt(x, y int) int {
	if i := s.hintAt(x, y); i >= 0 && s.hints[i].Press != "" {
		return i
	}
	return -1
}

// pressHintAt returns the command that presses the key of the footer hint
// drawn at (x, y), or nil when no clickable hint is drawn there.
func (s formScreen) pressHintAt(x, y int) tea.Cmd {
	if i := s.clickableHintAt(x, y); i >= 0 {
		return hintPressCmd(s.hints[i].Press)
	}
	return nil
}

// draw lays the card's lines and the footer (with hint hovered lit up, -1
// for none) out on a canvas of the screen's size.
func (s formScreen) draw(card []string, hovered int) formCanvas {
	canvas := newFormCanvas(s.height)
	canvas.put(s.cardX, s.cardY, card...)
	if s.footerY >= 0 {
		footer, _ := renderHints(s.hints, s.width-s.footerX, hovered)
		canvas.put(s.footerX, s.footerY, footer)
	}
	return canvas
}

// formCanvas is a screen being drawn: one string per row, each holding at
// most one element drawn from some column on.
type formCanvas []string

// newFormCanvas returns a blank canvas height rows tall.
func newFormCanvas(height int) formCanvas {
	return make(formCanvas, max(0, height))
}

// put draws lines one per row from row y down, each starting at column x and
// replacing what the row held. Rows outside the canvas are skipped.
func (c formCanvas) put(x, y int, lines ...string) {
	for i, line := range lines {
		if row := y + i; row >= 0 && row < len(c) {
			c[row] = strings.Repeat(" ", max(0, x)) + line
		}
	}
}

// render returns the canvas at exactly width cells by its rows.
func (c formCanvas) render(width int) string {
	return strings.Join(fitLines(c, width, len(c)), "\n")
}

// formGutter returns the width of the label column for labels on rows
// inner cells wide: the widest label, but no more than a third of the row,
// so the fields keep most of it (longer labels are cut).
func formGutter(labels []string, inner int) int {
	widest := 0
	for _, label := range labels {
		widest = max(widest, ansi.StringWidth(labelSpaces.Replace(label)))
	}
	return min(widest, max(0, inner/3))
}

// formValueX returns the column, from the start of a row, where a field's
// own rendering starts after a label column gutter cells wide.
func formValueX(gutter int) int {
	return formRowLead + gutter + len(formLabelGap)
}

// formFieldRow draws one labelled field: the focus marker, the label
// right-aligned in a column gutter cells wide, a gap and value, the field's
// own rendering, drawn as it is. The label is bold in the accent while the
// field is focused, and on the hover background while the pointer is over
// it; the row never changes width with its state.
func formFieldRow(label, value string, gutter int, focused, hovered bool) string {
	return selectionMarker(focused) + " " + formLabel(label, gutter, focused, hovered) + formLabelGap + value
}

// formLabel draws a label right-aligned in a column gutter cells wide (cut
// with an ellipsis when longer), styled for the field's state: muted at
// rest, bold accent while focused, the hover colors under the pointer.
func formLabel(label string, gutter int, focused, hovered bool) string {
	label = fitLabel(label, gutter)
	style := lipgloss.NewStyle().Foreground(ui.FgMuted)
	switch {
	case focused:
		style = lipgloss.NewStyle().Foreground(ui.AccentStrong).Bold(true)
	case hovered:
		style = lipgloss.NewStyle().Foreground(ui.HoverFg).Background(ui.HoverBg)
	}
	pad := strings.Repeat(" ", max(0, gutter-ansi.StringWidth(label)))
	if label == "" {
		return pad
	}
	return pad + style.Render(label)
}

// formNote draws a line of explanatory text inside a card: muted.
func formNote(text string) string {
	return lipgloss.NewStyle().Foreground(ui.FgMuted).Render(text)
}

// formHints builds key hints whose keys are fixed: each pair is a key and
// the translated description of what it does. A key that names no single
// key (such as "←/→") makes an unclickable hint.
func formHints(pairs ...[2]string) []keyHint {
	hints := make([]keyHint, 0, len(pairs))
	for _, p := range pairs {
		press := p[0]
		if _, ok := keyPressFromString(press); !ok {
			press = ""
		}
		hints = append(hints, keyHint{Key: p[0], Desc: p[1], Press: press})
	}
	return hints
}
