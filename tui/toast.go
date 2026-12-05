package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ToastKind is what a toast reports. It picks the toast's color, icon and
// default title.
type ToastKind int

// The kinds of toast.
const (
	// ToastInfo reports something that went as asked, such as an export.
	ToastInfo ToastKind = iota
	// ToastNotice follows an email being sent, deleted, archived or moved;
	// the notice itself is its title.
	ToastNotice
	// ToastWarning reports something the user may want to look at.
	ToastWarning
	// ToastError reports a failure.
	ToastError
)

// ToastAction is what a click on one of a toast's footer hints does.
type ToastAction int

// The actions a toast offers.
const (
	// ToastClose dismisses the toast, like the dismiss key.
	ToastClose ToastAction = iota
	// ToastUndo undoes what the toast reports, like the undo key.
	ToastUndo
)

// Toast is a notification drawn over the top-right corner of the screen: a
// rounded box in the kind's color holding the kind's icon and a title, the
// message under them and a footer of key hints for what the toast offers.
type Toast struct {
	Kind ToastKind
	// Title follows the icon on the first line; empty, it is the kind's
	// name ("Error", "Warning", "Info").
	Title string
	// Message is the text under the title, wrapped to the box.
	Message string
	// UndoKey is the key that undoes what the toast reports and CloseKey
	// the key that dismisses it. Each one set puts its hint in the footer
	// ("u: undo", "x: close"), and a click on the hint does the same.
	UndoKey, CloseKey string
}

// ToastHit is a footer hint as drawn in a toast: on box row Row, from
// column X0 to X1 (exclusive), counted from the box's top-left corner, and
// what a click on it does.
type ToastHit struct {
	Row, X0, X1 int
	Action      ToastAction
}

// Toast icons: Nerd Font glyphs, like the icons of every other screen.
const (
	toastIconInfo    = "" // info-circle
	toastIconNotice  = "" // envelope
	toastIconWarning = "" // exclamation-triangle
	toastIconError   = "" // times-circle
)

const (
	// toastPadX is the blank column between a toast's side borders and
	// its text.
	toastPadX = 1
	// toastMinWidth is the narrowest toast drawn: the borders, the padding
	// and one cell of text.
	toastMinWidth = 2 + 2*toastPadX + 1
	// The most lines a title and a message take; longer text ends with an
	// ellipsis, so that a long error never covers the screen.
	toastMaxTitleLines   = 2
	toastMaxMessageLines = 6
)

// toastLook is how a kind of toast is drawn: its icon, the color of its
// border and of its title, and the title it gets when it has none.
type toastLook struct {
	icon          string
	border, title color.Color
	name          string
}

// look returns how a toast of kind k is drawn. Errors and warnings take
// their status colors; info and notices the accent (AccentStrong for the
// title, which is text). The tokens are read when drawing, so a toast
// follows the terminal background and the theme like every view.
func (k ToastKind) look() toastLook {
	switch k {
	case ToastError:
		return toastLook{icon: toastIconError, border: ui.Danger, title: ui.Danger, name: t("common.error")}
	case ToastWarning:
		return toastLook{icon: toastIconWarning, border: ui.Warning, title: ui.Warning, name: t("toast.warning")}
	case ToastNotice:
		return toastLook{icon: toastIconNotice, border: ui.Accent, title: ui.AccentStrong, name: t("toast.info")}
	default: // ToastInfo
		return toastLook{icon: toastIconInfo, border: ui.Accent, title: ui.AccentStrong, name: t("toast.info")}
	}
}

// toastBox is a toast laid out at a width: the plain text lines of its
// title and message and its footer hints, with the action of each hint.
// RenderToast draws it and LayoutToast measures it, so the two agree.
type toastBox struct {
	look           toastLook
	inner          int
	title, message []string
	hints          []keyHint
	actions        []ToastAction
}

// layout lays toast out in a box width cells wide (width >= toastMinWidth),
// its title and message wrapped to the box but not cut yet (see fit). Text
// from outside (errors, plugins) is stripped of escape sequences and tabs,
// which would break the box's exact width.
func (toast Toast) layout(width int) toastBox {
	look := toast.Kind.look()
	box := toastBox{look: look, inner: width - 2 - 2*toastPadX}
	title := strings.TrimSpace(ansi.Strip(toast.Title))
	if title == "" {
		title = look.name
	}
	// Wrapped like the home screen's notices: the text hangs under itself,
	// right of the icon.
	box.title = homeNotice{glyph: look.icon, text: title}.lines(box.inner)
	if message := toastText(toast.Message); message != "" {
		box.message = wrapLines(message, box.inner)
	}
	if toast.UndoKey != "" {
		box.hints = append(box.hints, keyHint{Key: toast.UndoKey, Desc: t("toast.undo"), Press: toast.UndoKey})
		box.actions = append(box.actions, ToastUndo)
	}
	if toast.CloseKey != "" {
		box.hints = append(box.hints, keyHint{Key: toast.CloseKey, Desc: t("key_hints.close"), Press: toast.CloseKey})
		box.actions = append(box.actions, ToastClose)
	}
	return box
}

// toastLineBreaks turns the line ends and tabs a message may carry into
// plain line breaks and spaces.
var toastLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ")

// toastText cleans a message for wrapping: no escape sequences, tabs or
// carriage returns, and no blank lines around it.
func toastText(s string) string {
	return strings.TrimSpace(toastLineBreaks.Replace(ansi.Strip(s)))
}

// capLines keeps the first n (at least one) of lines, ending the last one
// kept with an ellipsis when some were dropped, within width cells.
func capLines(lines []string, n, width int) []string {
	if len(lines) <= n {
		return lines
	}
	lines = lines[:n]
	last := strings.TrimRight(lines[n-1], " ")
	lines[n-1] = ansi.Truncate(last, width-1, "") + hintEllipsis
	return lines
}

// footerRows is the number of rows the footer takes: one when the toast
// offers hints.
func (b toastBox) footerRows() int {
	if len(b.hints) > 0 {
		return 1
	}
	return 0
}

// heights returns the fewest rows the box can be cut to (see fit) and the
// rows it takes whole, its title and message cut only to
// toastMaxTitleLines and toastMaxMessageLines.
func (b toastBox) heights() (least, full int) {
	fixed := 2 + b.footerRows()
	least = fixed + 1 + min(1, len(b.message))
	full = fixed + min(len(b.title), toastMaxTitleLines) + min(len(b.message), toastMaxMessageLines)
	return least, full
}

// fit cuts the box to its whole height or maxHeight rows, whichever is
// less: the borders and the footer stay, the title keeps its first line,
// the message the lines that fit under it, and the title its second line
// when a row is left; a cut text ends with an ellipsis. It reports false
// when even the title's first line and the message's first line do not
// fit, leaving the box as it was.
func (b *toastBox) fit(maxHeight int) bool {
	least, full := b.heights()
	if maxHeight < least {
		return false
	}
	text := min(maxHeight, full) - 2 - b.footerRows()
	messageRows := min(len(b.message), toastMaxMessageLines, text-1)
	b.message = capLines(b.message, messageRows, b.inner)
	b.title = capLines(b.title, text-messageRows, b.inner)
	return true
}

// footerRow is the box row of the footer, under the top border, the title
// and the message.
func (b toastBox) footerRow() int {
	return 1 + len(b.title) + len(b.message)
}

// height is the number of rows the box takes, borders included.
func (b toastBox) height() int {
	return b.footerRow() + b.footerRows() + 1
}

// toastHits places the hint spans of the footer line (hits[i] belongs to
// the box's hints[i]) in the box.
func (b toastBox) toastHits(hits []hintHit) []ToastHit {
	out := make([]ToastHit, 0, len(hits))
	for i, hit := range hits {
		out = append(out, ToastHit{
			Row:    b.footerRow(),
			X0:     1 + toastPadX + hit.X0,
			X1:     1 + toastPadX + hit.X1,
			Action: b.actions[i],
		})
	}
	return out
}

// fitToast lays toast out in a box width cells wide and at most maxHeight
// rows tall. It reports false when the box would be narrower than
// toastMinWidth or cannot be cut to maxHeight rows.
func fitToast(toast Toast, width, maxHeight int) (toastBox, bool) {
	if width < toastMinWidth {
		return toastBox{}, false
	}
	box := toast.layout(width)
	return box, box.fit(maxHeight)
}

// ToastHeights returns the fewest rows the box of toast at width can be cut
// to (its borders, its footer and the first line of its title and of its
// message) and the rows it takes whole, so that toasts stacked in a short
// space can share it out; 0, 0 when width is narrower than toastMinWidth.
func ToastHeights(toast Toast, width int) (least, full int) {
	if width < toastMinWidth {
		return 0, 0
	}
	return toast.layout(width).heights()
}

// LayoutToast returns the height of the box RenderToast draws for toast at
// width and maxHeight and the hits it returns, without drawing anything:
// the root hit-tests toasts on every pointer move. Narrower than
// toastMinWidth, or when it cannot be cut to maxHeight rows (see
// ToastHeights), a toast is not drawn and takes no rows.
func LayoutToast(toast Toast, width, maxHeight int) (height int, hits []ToastHit) {
	box, ok := fitToast(toast, width, maxHeight)
	if !ok {
		return 0, nil
	}
	if len(box.hints) > 0 {
		spans, _ := layoutHints(box.hints, box.inner)
		hits = box.toastHits(spans)
	}
	return box.height(), hits
}

// RenderToast draws toast as a box exactly width cells wide and
// LayoutToast's height tall: a rounded border in the kind's color, the
// icon and title in bold in that color, the message under them in the text
// color, wrapped at word boundaries to the box, and the footer hints drawn
// like every footer's ("x: close"). Taller than maxHeight, it is cut to
// fit: its title's second line goes first, then its message's last lines,
// and a cut text ends with an ellipsis. It returns where each drawn hint
// is. hovered is the index in those hits of the hint under the pointer (-1
// for none), drawn in the accent. Narrower than toastMinWidth, or when it
// cannot be cut to maxHeight rows (see ToastHeights), it draws nothing.
func RenderToast(toast Toast, width, maxHeight, hovered int) (string, []ToastHit) {
	box, ok := fitToast(toast, width, maxHeight)
	if !ok {
		return "", nil
	}
	border := lipgloss.NewStyle().Foreground(box.look.border)
	side := border.Render("│")
	pad := strings.Repeat(" ", toastPadX)
	row := func(content string) string {
		return side + pad + paintRow(content, box.inner, false, false) + pad + side
	}

	lines := make([]string, 0, box.height())
	lines = append(lines, border.Render("╭"+strings.Repeat("─", width-2)+"╮"))
	titleStyle := lipgloss.NewStyle().Foreground(box.look.title).Bold(true)
	for _, line := range box.title {
		lines = append(lines, row(titleStyle.Render(line)))
	}
	messageStyle := lipgloss.NewStyle().Foreground(ui.Fg)
	for _, line := range box.message {
		lines = append(lines, row(messageStyle.Render(line)))
	}
	var hits []ToastHit
	if len(box.hints) > 0 {
		footer, spans := renderHints(box.hints, box.inner, hovered)
		lines = append(lines, row(footer))
		hits = box.toastHits(spans)
	}
	lines = append(lines, border.Render("╰"+strings.Repeat("─", width-2)+"╯"))
	return strings.Join(lines, "\n"), hits
}

// ToastHitAt returns the index in hits of the hint drawn at (x, y),
// relative to the toast's top-left corner, or -1 when no hint is there.
func ToastHitAt(hits []ToastHit, x, y int) int {
	for i, hit := range hits {
		if y == hit.Row && x >= hit.X0 && x < hit.X1 {
			return i
		}
	}
	return -1
}
