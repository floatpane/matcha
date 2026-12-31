package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Settings screen geometry.
const (
	// settingsMenuMinWidth and settingsMenuMaxWidth bound the category
	// panel, which is sized to its longest label.
	settingsMenuMinWidth = 18
	settingsMenuMaxWidth = 28
	// settingsRowLead is the cells before a row's text: the selection
	// marker and a space.
	settingsRowLead = 2
	// settingsMinBodyRows is how many body rows a page keeps visible before
	// optional extras (tips, previews) are dropped to make room.
	settingsMinBodyRows = 5
	// settingsButtonGap separates the buttons of a row.
	settingsButtonGap = 2
	// settingsMinLabelWidth is the narrowest a general option's label is
	// shortened to, to keep the option's value on screen.
	settingsMinLabelWidth = 8
	// settingsValueWidth is the widest value of a general option (the US
	// date format), which a narrow screen keeps whole.
	settingsValueWidth = 24
	// settingsContentMinWidth is the content panel's width a narrow screen
	// keeps, taking it from the menu: the borders, the row lead, the
	// shortest label, ": " and the widest value.
	settingsContentMinWidth = 2 + settingsRowLead + settingsMinLabelWidth + 2 + settingsValueWidth
	// settingsMenuNarrowMin is the narrowest the menu gets for the content:
	// its borders, the row lead and a few cells of each label.
	settingsMenuNarrowMin = 10
)

// settingsPage is the content of one settings page: a pinned header, a
// body that scrolls to keep the focused rows visible, an optional extra
// block (tips, previews) that is dropped first when space runs out, and a
// note and the page's key help pinned to the bottom of the panel. Every
// body entry is drawn as exactly one row.
type settingsPage struct {
	// key identifies the page's scroll state; pages sharing a key share it.
	key string
	// title names the page in the content panel's top border.
	title  string
	header string
	// bodyLen is the number of body rows and line draws body row i. A
	// frame draws only the rows of its window, so a long list costs no
	// more to lay out (as hover does) than a screenful.
	bodyLen int
	line    func(i int) string
	// focusTop..focusBot is the body range kept on screen (-1: none).
	focusTop int
	focusBot int
	extra    string
	// preview is a signature's preview, drawn below extra in the rows that
	// are left there; its rows fit the panel's text width.
	preview []string
	// note sits above the key help: errors, tips, the plugin value editor.
	note string
	// help is the page's key help, drawn as clickable key hints.
	help string
	// inert lists the keys (as hints press them) whose hints are drawn but
	// cannot be clicked: in the page's current state the key would not do
	// what its hint says, as space types into a text field rather than
	// toggling.
	inert []string
	// rows reports that body line i is list entry i: a click selects the
	// entry and the pointer highlights its row. Forms leave it false.
	rows bool
	// selected is the body row of a list drawn as selected (-1: none).
	selected int
	// fields maps the body rows of a form to the field a click on them
	// focuses.
	fields map[int]int
	// buttons are the buttons a form draws on a body row instead of the
	// row's text, by body row.
	buttons map[int][]settingsButton
	// controls are the switches and choice options drawn on a body row,
	// by body row. A click on one flips the switch or picks the option at
	// once; a click elsewhere on the row only selects it (or focuses its
	// field).
	controls map[int][]settingsControl
}

// setBody makes lines, already drawn, the page's body.
func (p *settingsPage) setBody(lines []string) {
	p.bodyLen = len(lines)
	p.line = func(i int) string { return lines[i] }
}

// settingsControl is a switch, or one option of a choice, drawn on a body
// row over width cells from inner column x.
type settingsControl struct {
	x, width int
}

// controlAt returns the index of the control drawn at inner column x, or
// -1.
func controlAt(controls []settingsControl, x int) int {
	for i, c := range controls {
		if x >= c.x && x < c.x+c.width {
			return i
		}
	}
	return -1
}

// switchControl is the control of value, a switch drawn from inner column
// x.
func switchControl(x int, value string) []settingsControl {
	return []settingsControl{{x: x, width: ansi.StringWidth(value)}}
}

// settingsChoiceGap separates the options of a choice.
const settingsChoiceGap = "   "

// settingsChoice draws a choice between labels as a row of options, the
// chosen one marked like an on switch, and returns where each option is
// drawn (from column 0 of the result).
func settingsChoice(labels []string, chosen int) (string, []settingsControl) {
	var b strings.Builder
	controls := make([]settingsControl, len(labels))
	for i, label := range labels {
		if i > 0 {
			b.WriteString(settingsChoiceGap)
		}
		option := lsStyles.faint.Render(lsSwitchOff + " " + label)
		if i == chosen {
			option = lsStyles.mark.Render(lsSwitchOn) + " " + label
		}
		controls[i] = settingsControl{x: ansi.StringWidth(b.String()), width: ansi.StringWidth(option)}
		b.WriteString(option)
	}
	return b.String(), controls
}

// settingsButton is a button of a settings form.
type settingsButton struct {
	label string
	// field is the form field the button is: keyboard focus on it draws
	// the button focused, and a click focuses and presses it.
	field   int
	focused bool
}

// settingsScroll is the stored scroll state of a page: the first body row
// shown and the focus range it was shown for.
type settingsScroll struct {
	offset, focusTop, focusBot int
}

// settingsWindow returns the first body row of n to show in avail rows. It
// keeps the stored offset, scrolling only as far as needed to reveal the
// focused rows when the focus moved since the offset was stored; a page
// scrolled with the mouse stays where it was put until the focus moves.
func settingsWindow(stored settingsScroll, focusTop, focusBot, n, avail int) int {
	if avail <= 0 || n <= avail {
		return 0
	}
	off := stored.offset
	if focusTop >= 0 && (focusTop != stored.focusTop || focusBot != stored.focusBot) {
		focusBot = min(max(focusBot, focusTop), focusTop+avail-1)
		if focusBot >= off+avail {
			off = focusBot - avail + 1
		}
		if focusTop < off {
			off = focusTop
		}
	}
	return max(0, min(off, n-avail))
}

// settingsFrame is the settings screen laid out at its size: the category
// and content panels side by side above the key-hint footer, the page shown
// in the content panel and where each of its parts landed. The view draws a
// frame and the mouse is mapped through the same frame, so what is drawn is
// what is hit. Building one reads the model and never changes it.
type settingsFrame struct {
	width, height int
	// menu and content are the panels, content starting at column
	// contentX; their lines are filled in when drawing.
	menu, content Panel
	contentX      int
	page          settingsPage
	// The page's parts, in content rows (0 is the panel's first inner
	// row): the header, the body rows start..end from row bodyTop with
	// avail rows reserved for them, the extra block below the body, the
	// note at noteTop and the key help lines from helpTop, under a divider.
	header, extra, note []string
	bodyTop, avail      int
	start, end          int
	noteTop, helpTop    int
	help                [][]keyHint
	// footer is the screen's key help, drawn on its last row.
	footer []keyHint
	// dialog is the open confirmation, if any.
	dialog *lsConfirmBox
}

// frame lays the screen out at its current size.
func (m *Settings) frame() settingsFrame {
	w, h := lsScreenSize(m.width, m.height)
	f := settingsFrame{width: w, height: h}
	menuW := settingsMenuWidth(w)
	f.menu = Panel{Title: t("settings.title"), Width: menuW, Height: h - 1, Focused: m.activePane == PaneMenu}
	f.contentX = menuW
	f.content = Panel{Width: w - menuW, Height: h - 1, Focused: m.activePane == PaneContent}
	_, _, iw, ih := f.content.Inner()
	f.page = m.currentPage(iw)
	f.content.Title = f.page.title
	f.layoutPage(m.scroll[f.page.key], iw, ih)
	f.footer = m.footerHints()
	if title, detail, ok := m.pendingConfirm(); ok {
		box := lsConfirm{Lines: []lsLine{{Text: title, Style: lsStyles.dangerBold}, {Text: detail, Style: lsStyles.muted}}}.layout(w, h)
		f.dialog = &box
	}
	return f
}

// layoutPage fits the page into the content panel's iw x ih inner area:
// the header on top, the body window below it and the extra block below
// the body when there is room for it, then as much of the preview as there
// is room for; the note and the key help are pinned to the bottom. The body
// always keeps a row: the note goes first, then the help, then the header
// is cut. Everything but the body is text set in from the row lead, so it
// lines up with the text of the rows.
func (f *settingsFrame) layoutPage(stored settingsScroll, iw, ih int) {
	p := f.page
	tw := settingsTextWidth(iw)
	f.header, f.note, f.extra = lsWrap(p.header, tw), lsWrap(p.note, tw), lsWrap(p.extra, tw)
	f.help = lsWrapHints(settingsHints(p.help, p.inert), tw)
	n := p.bodyLen
	f.avail = ih - len(f.header) - len(f.note) - f.helpRows()
	if f.avail < 1 && n > 0 && len(f.note) > 0 {
		f.avail += len(f.note)
		f.note = nil
	}
	if f.avail < 1 && n > 0 && len(f.help) > 0 {
		f.avail += f.helpRows()
		f.help = nil
	}
	if f.avail < 1 && n > 0 {
		f.header = f.header[:max(0, min(len(f.header), ih-1))]
		f.avail = ih - len(f.header)
	}
	if len(f.extra) > 0 && f.avail-len(f.extra) >= min(n, settingsMinBodyRows) {
		f.avail -= len(f.extra)
	} else {
		f.extra = nil
	}
	preview := cutPreview(p.preview, f.avail-min(n, settingsMinBodyRows))
	f.extra = append(f.extra, preview...)
	f.avail = max(0, f.avail-len(preview))
	f.bodyTop = len(f.header)
	f.start = settingsWindow(stored, p.focusTop, p.focusBot, n, f.avail)
	f.end = min(n, f.start+f.avail)
	f.helpTop = ih - len(f.help)
	f.noteTop = ih - f.helpRows() - len(f.note)
}

// settingsHints turns a page's key help into hints, the hints of the inert
// keys drawn but not clickable.
func settingsHints(help string, inert []string) []keyHint {
	hints := hintsFromHelp(help)
	for i := range hints {
		if slices.Contains(inert, hints[i].Press) {
			hints[i].Press = ""
		}
	}
	return hints
}

// settingsTextWidth is the room text set in from the row lead has in a
// panel iw cells wide inside.
func settingsTextWidth(iw int) int {
	return max(1, iw-settingsRowLead)
}

// helpRows is how many rows the key help takes, its divider included.
func (f settingsFrame) helpRows() int {
	if len(f.help) == 0 {
		return 0
	}
	return len(f.help) + 1
}

// settingsMenuWidth is the category panel's width on a screen w cells wide:
// room for the longest label and the title, within bounds. The content
// comes first: on a screen too narrow for both, the menu shrinks to its
// labels and then shortens them (with an ellipsis), until the content
// keeps settingsContentMinWidth and the general options' values stay
// whole. It is never more than half the screen.
func settingsMenuWidth(w int) int {
	// A row is the lead, the label, a blank and the borders; the title
	// needs "╭─ " and " ─╮" and one cell of rule.
	widest := ansi.StringWidth(t("settings.title")) + 6
	for _, label := range settingsCategoryLabels() {
		widest = max(widest, ansi.StringWidth(label)+settingsRowLead+3)
	}
	menu := min(max(widest, settingsMenuMinWidth), settingsMenuMaxWidth)
	if room := w - settingsContentMinWidth; room < menu {
		menu = max(settingsMenuNarrowMin, min(widest, room))
	}
	return max(1, min(menu, w/2))
}

// settingsCategoryLabels names the categories, in menu order.
func settingsCategoryLabels() []string {
	return []string{
		t("settings.category_general"),
		t("settings.category_accounts"),
		t("settings.category_theme"),
		t("settings.category_mailing_lists"),
		t("settings.category_encryption"),
		t("settings.category_plugins"),
		t("settings.category_contacts"),
	}
}

// settingsCategoryLabel names category cat.
func settingsCategoryLabel(cat SettingsCategory) string {
	labels := settingsCategoryLabels()
	if int(cat) < 0 || int(cat) >= len(labels) {
		return ""
	}
	return labels[cat]
}

// footerHints is the screen's key help: how to move about the menu, or how
// to go back to it from a page. settings.help_content names only the way
// back, so a click on it presses the key that goes back from the page as
// it stands (see menuBackKey); where no key does, as in a sub-form whose
// esc cancels the form, the footer is left empty rather than show a way
// back that is not there.
func (m *Settings) footerHints() []keyHint {
	if m.activePane == PaneMenu {
		return hintsFromHelp(t("settings.help_menu"))
	}
	back := m.menuBackKey()
	if back == "" {
		return nil
	}
	hints := hintsFromHelp(t("settings.help_content"))
	for i := range hints {
		if hints[i].Key != "" {
			hints[i].Press = back
		}
	}
	return hints
}

// render draws the frame with the target under the pointer highlighted.
func (m *Settings) render(f settingsFrame, hover settingsTarget) string {
	rows := make([]string, 0, f.height)
	if f.height > 1 {
		bar := f.scrollbar(m.bar, hover.kind == settingsTargetScrollbar)
		menu, content := f.menu, f.scrollPanel(&bar)
		menu.Lines = m.menuLines(f, hover)
		content.Lines = f.contentLines(hover)
		content.Hovered = hover.kind == settingsTargetPreview || hover.kind == settingsTargetPreviewRow
		if len(f.help) > 0 {
			content.Dividers = []int{f.helpTop - 1}
		}
		left, right := strings.Split(menu.Render(), "\n"), strings.Split(content.Render(), "\n")
		for i := range left {
			rows = append(rows, left[i]+right[i])
		}
	}
	hint := -1
	if hover.kind == settingsTargetFooterHint {
		hint = hover.index
	}
	footer, _ := renderHints(f.footer, f.width-2, hint)
	rows = append(rows, paintRow(" "+footer, f.width, false, false))
	screen := strings.Join(rows, "\n")
	if f.dialog != nil {
		button := -1
		if hover.kind == settingsTargetDialog {
			button = hover.index
		}
		screen = f.dialog.place(screen, button)
	}
	return screen
}

// scrollPanel returns the content panel with bar drawn over its body rows.
func (f settingsFrame) scrollPanel(bar *Scrollbar) Panel {
	panel := f.content
	panel.Scroll, panel.ScrollTop, panel.ScrollRows = bar, f.bodyTop, f.avail
	return panel
}

// scrollbar returns the content panel's scrollbar for the frame: the
// body's window, the drag state of the model's bar and the hover state.
func (f settingsFrame) scrollbar(drag Scrollbar, hovered bool) Scrollbar {
	bar := drag
	bar.Total, bar.Visible, bar.Offset = f.page.bodyLen, f.avail, f.start
	bar.SetHovered(hovered)
	return bar
}

// menuLines draws the category rows: the active category selected, the one
// under the pointer in the hover colors.
func (m *Settings) menuLines(f settingsFrame, hover settingsTarget) []string {
	_, _, iw, _ := f.menu.Inner()
	labels := settingsCategoryLabels()
	lines := make([]string, len(labels))
	for i, label := range labels {
		selected := i == m.menuCursor
		label = fitLabel(label, iw-settingsRowLead)
		if selected {
			label = lsStyles.bold.Render(label)
		}
		hovered := hover == settingsTarget{kind: settingsTargetMenu, index: i}
		lines[i] = paintRow(selectionMarker(selected)+" "+label, iw, selected, hovered)
	}
	return lines
}

// contentLines draws the page's rows into the content panel's inner area.
func (f settingsFrame) contentLines(hover settingsTarget) []string {
	_, _, iw, ih := f.content.Inner()
	lines := make([]string, max(0, ih))
	put := func(row int, line string) {
		if row >= 0 && row < len(lines) {
			lines[row] = line
		}
	}
	for i, line := range f.header {
		put(i, settingsIndent(line))
	}
	for i := f.start; i < f.end; i++ {
		put(f.bodyTop+i-f.start, f.bodyRow(i, iw, hover))
	}
	for i, line := range f.extra {
		put(f.bodyTop+f.end-f.start+i, settingsIndent(line))
	}
	for i, line := range f.note {
		put(f.noteTop+i, settingsIndent(line))
	}
	first := 0
	for i, hints := range f.help {
		hovered := -1
		if hover.kind == settingsTargetPageHint && hover.index >= first && hover.index < first+len(hints) {
			hovered = hover.index - first
		}
		line, _ := renderHints(hints, settingsTextWidth(iw), hovered)
		put(f.helpTop+i, settingsIndent(line))
		first += len(hints)
	}
	return lines
}

// bodyRow draws body row i of the page: a list row painted in its state
// (ending in an ellipsis when it is too wide), a form's buttons, or the row
// as the page built it with the control under the pointer in the hover
// colors. A list row under the pointer is lit up also while the menu only
// previews the page, where a click on it opens the page and selects it.
func (f settingsFrame) bodyRow(i, iw int, hover settingsTarget) string {
	p := f.page
	if buttons, ok := p.buttons[i]; ok {
		return settingsButtonsRow(buttons, hover)
	}
	line := p.line(i)
	onRow := hover.index == i && (hover.kind == settingsTargetRow || hover.kind == settingsTargetControl ||
		hover.kind == settingsTargetPreviewRow)
	if p.rows {
		return paintRow(truncateLines(line, iw), iw, i == p.selected, onRow)
	}
	if onRow && hover.option < len(p.controls[i]) {
		return paintControl(line, p.controls[i][hover.option])
	}
	return line
}

// paintControl paints control c of a drawn row in the hover colors.
func paintControl(line string, c settingsControl) string {
	end := c.x + c.width
	return ansi.Cut(line, 0, c.x) +
		paintColors(ansi.Cut(line, c.x, end), ui.HoverFg, ui.HoverBg) +
		ansi.Cut(line, end, ansi.StringWidth(line))
}

// settingsButtonsRow draws a row of buttons from the row lead on, the one
// under the pointer in its hover colors.
func settingsButtonsRow(buttons []settingsButton, hover settingsTarget) string {
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", settingsRowLead))
	for i, button := range buttons {
		if i > 0 {
			b.WriteString(strings.Repeat(" ", settingsButtonGap))
		}
		hovered := hover == settingsTarget{kind: settingsTargetButton, index: button.field}
		b.WriteString(lsButton(button.label, button.focused, hovered))
	}
	return b.String()
}

// settingsButtonAt returns the button drawn at inner column x of a row of
// buttons.
func settingsButtonAt(buttons []settingsButton, x int) (settingsButton, bool) {
	pos := settingsRowLead
	for i, button := range buttons {
		if i > 0 {
			pos += settingsButtonGap
		}
		w := lsButtonWidth(button.label)
		if x >= pos && x < pos+w {
			return button, true
		}
		pos += w
	}
	return settingsButton{}, false
}

// buttonFocused reports whether the page draws the button of field focused,
// in the focus colors that a hover leaves as they are.
func (p settingsPage) buttonFocused(field int) bool {
	for _, buttons := range p.buttons {
		for _, button := range buttons {
			if button.field == field && button.focused {
				return true
			}
		}
	}
	return false
}

// settingsRow builds the text of a list row: the selection marker, a space
// and the text, the label part bold on the selected row.
func settingsRow(label, rest string, selected bool) string {
	if selected {
		label = lsStyles.bold.Render(label)
	}
	return selectionMarker(selected) + " " + label + rest
}

// settingsFieldLabel builds the label row of a form field: the selection
// marker and the label, in the accent while the field has the focus.
func settingsFieldLabel(label string, focused bool) string {
	if focused {
		return selectionMarker(true) + " " + lsStyles.accentBold.Render(label)
	}
	return "  " + lsStyles.muted.Render(label)
}

// settingsIndent sets a line in from the row lead: a form row's content
// under its label, or page text in line with the text of the rows.
func settingsIndent(line string) string {
	return strings.Repeat(" ", settingsRowLead) + line
}

// settingsTip renders a contextual tip, unless the user hid them.
func settingsTip(text string, hidden bool) string {
	if hidden || text == "" {
		return ""
	}
	return "\n" + lsStyles.tip.Render("Tip: "+text)
}

// wrapBlock word-wraps s to width cells (width <= 0 leaves s untouched).
func wrapBlock(s string, width int) string {
	if s == "" || width <= 0 {
		return s
	}
	return lipgloss.NewStyle().Width(width).Render(s)
}
