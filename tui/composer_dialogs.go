package tui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/floatpane/bubble-overlay"
	"github.com/floatpane/matcha/config"
)

// composerDialog names a modal dialog of the composer. A dialog is a panel
// centred over the form, which stays visible, dimmed, but takes no hover
// or clicks until the dialog closes.
type composerDialog int

const (
	noDialog composerDialog = iota
	dialogPluginPrompt
	dialogAccountPicker
	dialogConfirmExit
	dialogWKDConfirm
)

// The buttons of a dialog, as the index of their hit spans: the first
// accepts (yes, OK) and the second cancels, like y and n (or enter and
// esc).
const (
	dialogYes = iota
	dialogNo
)

// Dialog sizes.
const (
	// composerDialogMaxWidth caps a dialog's width. Areas narrower than
	// that leave a margin of composerDialogMargin columns on each side,
	// unless that would make the dialog narrower than
	// composerDialogMinWidth: then it takes the whole width.
	composerDialogMaxWidth = 72
	composerDialogMargin   = 2
	composerDialogMinWidth = 24
	// composerPromptMinWidth is the narrowest content the plugin prompt
	// asks for, so a short question still gets a usable input.
	composerPromptMinWidth = 30
)

// The keys of the dialogs, named at the right end of their bottom border.
const (
	confirmDialogKeys = "y/n · esc"
	promptDialogKeys  = "enter · esc"
	pickerDialogKeys  = "↑/↓ · enter · esc"
)

// openDialog is the dialog the composer shows, noDialog when none is open.
// Only one shows at a time, the first in the order keys reach them.
func (m *Composer) openDialog() composerDialog {
	switch {
	case m.showPluginPrompt:
		return dialogPluginPrompt
	case m.showAccountPicker:
		return dialogAccountPicker
	case m.confirmingExit:
		return dialogConfirmExit
	case len(m.wkdConfirmRecipients) > 0:
		return dialogWKDConfirm
	}
	return noDialog
}

// answerDialog closes dialog d the way its keys do. Yes (y, enter, the
// first button, a click on an account) accepts it; no (n, esc, the second
// button, a click outside the dialog) cancels it.
func (m *Composer) answerDialog(d composerDialog, yes bool) tea.Cmd {
	switch d {
	case dialogPluginPrompt:
		m.showPluginPrompt = false
		if yes {
			value := m.pluginPromptInput.Value()
			return func() tea.Msg { return PluginPromptSubmitMsg{Value: value} }
		}
		return func() tea.Msg { return PluginPromptCancelMsg{} }
	case dialogAccountPicker:
		// The highlighted account only applies on yes.
		if yes {
			m.selectAccount(m.accountPickerCursor)
		}
		m.showAccountPicker = false
	case dialogConfirmExit:
		if yes {
			// The question stays open: the app leaves the composer once
			// the draft is saved and stays, question and all, when saving
			// fails.
			return func() tea.Msg { return DiscardDraftMsg{ComposerState: m} }
		}
		m.confirmingExit = false
	case dialogWKDConfirm:
		recipients := m.wkdConfirmRecipients
		m.wkdConfirmRecipients = nil
		if yes {
			return m.installRecipientKeys(recipients)
		}
	default:
	}
	return nil
}

// installRecipientKeys turns PGP encryption on and downloads the keys it needs
// for recipients. Sending does not depend on the download: it looks up the keys
// that are missing itself, and fails without them.
func (m *Composer) installRecipientKeys(recipients []string) tea.Cmd {
	m.encryptPGP = true
	cmds := make([]tea.Cmd, 0, len(recipients))
	for _, r := range recipients {
		cmds = append(cmds, m.installPGPKeyCmd(r))
	}
	return tea.Batch(cmds...)
}

// moveAccountCursor moves the account picker's highlight delta rows,
// staying on the list.
func (m *Composer) moveAccountCursor(delta int) {
	m.accountPickerCursor = max(0, min(m.accountPickerCursor+delta, len(m.accounts)-1))
}

// clickDialog handles a click while dialog d is open: a button or an
// account answers it, a click outside the dialog cancels it as esc does,
// and the form behind never sees the click. Until a frame has shown the
// dialog, clicks are ignored: they were aimed at what was on screen.
func (m *Composer) clickDialog(d composerDialog, x, y int) tea.Cmd {
	if m.dialogDrawn != d {
		return nil
	}
	hit, ok := m.hitAt(x, y)
	switch {
	case !ok:
		return m.answerDialog(d, false)
	case hit.kind == hitDialogButton:
		return m.answerDialog(d, hit.index == dialogYes)
	case hit.kind == hitAccount:
		m.accountPickerCursor = hit.index
		return m.answerDialog(d, true)
	}
	return nil
}

// renderDialog draws dialog d over the form. The form behind takes no
// hover. What the pointer is over is looked up in the previous frame's hit
// map, the dialog's own once it has been drawn; when the new frame puts
// another part of the dialog under a resting pointer, the dialog is drawn
// once more so the highlight matches the screen.
func (m *Composer) renderDialog(d composerDialog) string {
	hover := m.hoverStyleTarget()
	m.hover = noHover
	form := m.renderFormFrame()
	m.hover = hover
	out := m.overlayDialog(form, d)
	if now := m.hoverStyleTarget(); now != m.hover {
		m.hover = now
		out = m.overlayDialog(form, d)
	}
	return out
}

// overlayDialog draws dialog d centred over the form's frame, set back in
// the faint text color, and replaces the hit map with the dialog's: its
// buttons and rows, an inert span over the rest of the box, and nothing
// outside it. Without a size the dialog is drawn alone.
func (m *Composer) overlayDialog(form string, d composerDialog) string {
	box, hits := m.layoutDialog(m.dialogSpec(d))
	top, left := 0, 0
	view := strings.Join(box, "\n")
	if m.width > 0 && m.height > 0 {
		top = (m.height - len(box)) / 2
		left = (m.width - lipgloss.Width(box[0])) / 2
		view = fitBox(overlay.Block(fadeBehindDialog(form), box, top, left), m.width, m.height)
	}
	m.rowHits = make([][]composerHit, max(m.height, top+len(box)))
	for i, spans := range hits {
		m.rowHits[top+i] = shiftHits(spans, left)
	}
	return view
}

// fadeBehindDialog redraws a frame in the faint text color, without its
// own colors, to set it back behind a dialog.
func fadeBehindDialog(view string) string {
	lines := strings.Split(view, "\n")
	for i, line := range lines {
		lines[i] = paintColors(ansi.Strip(line), ui.FgFaint, nil)
	}
	return strings.Join(lines, "\n")
}

// composerDialogSpec is what a dialog shows, before it is fitted to the
// area.
type composerDialogSpec struct {
	// title leads the panel's top border and info sits at its right end;
	// keys, at the right end of the bottom border, names the keys.
	title, info, keys string
	// padX is the blank space inside the side borders.
	padX int
	// natural is the content width the dialog asks for.
	natural int
	// rows draws the content rows for a content width of inner cells (at
	// least 1), at most maxRows of them; the buttons go under them.
	rows func(inner, maxRows int) []composerDialogRow
	// buttons are the labels of the buttons, the one that accepts first.
	buttons []string
}

// labelsWidth is the width of border the panel's labels need: the title
// and info on the top border, the keys on the bottom one, each in its
// "─ label ─" decoration and with at least one cell of border between.
func (c composerDialogSpec) labelsWidth() int {
	top := 0
	for _, label := range []string{c.title, c.info} {
		if label != "" {
			top += 3 + lipgloss.Width(label)
		}
	}
	bottom := 0
	if c.keys != "" {
		bottom = 3 + lipgloss.Width(c.keys)
	}
	return max(top, bottom) + 1
}

// composerDialogRow is a content row of a dialog and the span a click on
// it hits: kind hitInert (the zero value) for text.
type composerDialogRow struct {
	text  string
	kind  composerHitKind
	index int
}

// dialogSpec describes dialog d.
func (m *Composer) dialogSpec(d composerDialog) composerDialogSpec {
	switch d {
	case dialogPluginPrompt:
		return m.pluginPromptDialog()
	case dialogAccountPicker:
		return m.accountPickerDialog()
	case dialogConfirmExit:
		return exitDialogSpec()
	case dialogWKDConfirm:
		return m.wkdDialog()
	default:
		return composerDialogSpec{rows: func(int, int) []composerDialogRow { return nil }}
	}
}

// dialogBoxWidth is the widest a dialog may be in the composer's area, 0
// while the size is unknown.
func (m *Composer) dialogBoxWidth() int {
	if m.width <= 0 {
		return 0
	}
	if w := m.width - 2*composerDialogMargin; w >= composerDialogMinWidth {
		return min(w, composerDialogMaxWidth)
	}
	return m.width
}

// layoutDialog fits content c to the composer's area and draws it as a
// focused panel: its rows, then a blank row and the buttons. Rows that do
// not fit are cut from the bottom; at tiny sizes the buttons go first.
// It returns the panel's rows and the spans of each, relative to the box.
func (m *Composer) layoutDialog(c composerDialogSpec) ([]string, [][]composerHit) {
	pad := 2 * c.padX
	boxW := 2 + max(c.natural+pad, m.dialogButtons(c.buttons, 0).width+pad, c.labelsWidth())
	if maxW := m.dialogBoxWidth(); maxW > 0 {
		boxW = min(boxW, maxW)
	}
	maxH := m.height
	if maxH <= 0 {
		maxH = math.MaxInt32 // unknown size: as tall as the content
	}
	p := Panel{Title: c.title, Info: c.info, Footer: c.keys, Width: boxW, Height: maxH, Focused: true, PadX: c.padX}
	_, _, inner, maxRows := p.Inner()
	chrome := maxH - maxRows // the borders, or the borderless title line

	buttonRows := 0
	if len(c.buttons) > 0 && maxRows >= 3 {
		buttonRows = 2 // a blank row, then the buttons
	}
	rows := c.rows(inner, maxRows-buttonRows)
	rows = rows[:min(len(rows), maxRows-buttonRows)]
	if len(rows) == 0 && buttonRows == 0 {
		rows = []composerDialogRow{{}}
	}
	lines := make([]string, 0, len(rows)+buttonRows)
	for _, r := range rows {
		lines = append(lines, r.text)
	}
	var buttons composerButtonRow
	if buttonRows > 0 {
		buttons = m.dialogButtons(c.buttons, inner)
		lines = append(lines, "", buttons.text)
	}
	p.Lines, p.Height = lines, len(lines)+chrome
	box := strings.Split(p.Render(), "\n")

	ix, iy, iw, _ := p.Inner()
	hits := make([][]composerHit, len(box))
	for i := range box {
		var spans []composerHit
		if j := i - iy; j >= 0 && j < len(rows) && rows[j].kind != hitInert {
			spans = append(spans, composerHit{minX: ix, maxX: ix + iw, kind: rows[j].kind, focus: -1, index: rows[j].index})
		}
		if buttonRows > 0 && i-iy == len(lines)-1 {
			spans = append(spans, shiftHits(clipHits(buttons.spans, iw), ix)...)
		}
		hits[i] = append(spans, composerHit{minX: 0, maxX: boxW, kind: hitInert, focus: -1, index: -1})
	}
	return box, hits
}

// composerButtonRow is a row of dialog buttons: its text, its width and
// each button's span.
type composerButtonRow struct {
	text  string
	width int
	spans []composerHit
}

// dialogButtons lays out buttons labelled labels, right-aligned in a row
// inner cells wide (as wide as they need when inner is 0). The first, the one
// that accepts, is drawn in the accent like the Send button; the one under
// the pointer is shaded. Clicking a button presses it.
func (m *Composer) dialogButtons(labels []string, inner int) composerButtonRow {
	pills := make([]string, len(labels))
	w := composerLabelGap * max(len(labels)-1, 0)
	for i, label := range labels {
		pills[i] = m.dialogButton(i, label)
		w += lipgloss.Width(pills[i])
	}
	x := max(inner-w, 0)
	row := composerButtonRow{text: strings.Repeat(" ", x), width: w, spans: make([]composerHit, 0, len(pills))}
	for i, pill := range pills {
		if i > 0 {
			row.text += strings.Repeat(" ", composerLabelGap)
			x += composerLabelGap
		}
		pw := lipgloss.Width(pill)
		row.spans = append(row.spans, composerHit{minX: x, maxX: x + pw, kind: hitDialogButton, focus: -1, index: i})
		row.text += pill
		x += pw
	}
	return row
}

// dialogButton draws button i of a dialog: the first in the accent, the
// others muted, both shaded under the pointer.
func (m *Composer) dialogButton(i int, label string) string {
	st := composerStyles
	text := " " + label + " "
	hovered := m.hovered(hitDialogButton, -1, i)
	switch {
	case i == dialogYes && hovered:
		return st.sendHover.Render(text)
	case i == dialogYes:
		return st.send.Render(text)
	case hovered:
		return st.buttonHover.Render(text)
	}
	return st.button.Render(text)
}

// dialogYesNo is the labels of the buttons of a question.
func dialogYesNo() []string {
	return []string{t("common.yes"), t("common.no")}
}

// dialogTextRows wraps text to width cells, a dialog row per line.
func dialogTextRows(text string, width int) []composerDialogRow {
	if width > 0 {
		text = lipgloss.Wrap(text, width, "")
	}
	lines := strings.Split(text, "\n")
	rows := make([]composerDialogRow, len(lines))
	for i, line := range lines {
		rows[i] = composerDialogRow{text: line}
	}
	return rows
}

// exitDialogSpec asks whether to leave the composer, saving the draft.
func exitDialogSpec() composerDialogSpec {
	text := t("composer.exit_confirm")
	return composerDialogSpec{
		keys:    confirmDialogKeys,
		padX:    1,
		natural: lipgloss.Width(text),
		rows:    func(inner, _ int) []composerDialogRow { return dialogTextRows(text, inner) },
		buttons: dialogYesNo(),
	}
}

// wkdDialog asks whether to download the PGP keys missing for the listed
// recipients from WKD before turning encryption on. The intro and the
// question always show; a list taller than the rows left between them is
// cut short (see wkdRecipientRows), and when even those two do not fit, the
// question goes on alone.
func (m *Composer) wkdDialog() composerDialogSpec {
	intro, ask := t("composer.wkd_missing"), t("composer.wkd_download")
	entries := make([]string, len(m.wkdConfirmRecipients))
	natural := max(lipgloss.Width(intro), lipgloss.Width(ask))
	for i, r := range m.wkdConfirmRecipients {
		entries[i] = "  • " + r
		natural = max(natural, lipgloss.Width(entries[i]))
	}
	return composerDialogSpec{
		keys:    confirmDialogKeys,
		padX:    1,
		natural: natural,
		rows: func(inner, maxRows int) []composerDialogRow {
			head := dialogTextRows(intro, inner)
			question := dialogTextRows(ask, inner)
			if maxRows < len(head)+len(question) {
				return question
			}
			// The rows left go to the list and, once it has one, to a
			// blank row that sets the question apart from it.
			room := maxRows - len(head) - len(question)
			gap := min(max(room-1, 0), 1)
			rows := slices.Concat(head, wkdRecipientRows(entries, inner, room-gap))
			if gap > 0 {
				rows = append(rows, composerDialogRow{})
			}
			return append(rows, question...)
		},
		buttons: dialogYesNo(),
	}
}

// wkdRecipientRows lists entries in at most room rows, inner cells wide.
// When they do not all fit, the last row counts the ones left out
// ("… +12").
func wkdRecipientRows(entries []string, inner, room int) []composerDialogRow {
	if room <= 0 {
		return nil
	}
	shown, more := entries, 0
	if len(entries) > room {
		shown, more = entries[:room-1], len(entries)-(room-1)
	}
	rows := make([]composerDialogRow, 0, len(shown)+1)
	for _, e := range shown {
		rows = append(rows, composerDialogRow{text: composerStyles.popupText.Render(ansi.Truncate(e, inner, "…"))})
	}
	if more > 0 {
		count := ansi.Truncate("  … +"+strconv.Itoa(more), inner, "…")
		rows = append(rows, composerDialogRow{text: composerStyles.popupDetail.Render(count)})
	}
	return rows
}

// pluginPromptDialog asks for a plugin's input: its question, the input on
// a shaded field under it, then OK and Cancel. When rows are short the
// question gives way to the field.
func (m *Composer) pluginPromptDialog() composerDialogSpec {
	question := m.pluginPromptPlaceholder
	return composerDialogSpec{
		keys:    promptDialogKeys,
		padX:    1,
		natural: max(lipgloss.Width(question), composerPromptMinWidth),
		rows: func(inner, maxRows int) []composerDialogRow {
			promptW := lipgloss.Width(m.pluginPromptInput.Prompt)
			m.pluginPromptInput.SetWidth(max(inner-promptW-1, 1))
			rows := dialogTextRows(question, inner)
			rows = rows[:min(len(rows), max(maxRows-2, 0))]
			if len(rows) > 0 {
				rows = append(rows, composerDialogRow{})
			}
			field := paintRow(m.pluginPromptInput.View(), max(inner, promptW+1), false, true)
			return append(rows, composerDialogRow{text: field})
		},
		buttons: []string{t("common.ok"), t("common.cancel")},
	}
}

// accountPickerDialog lists the accounts to send from: the highlighted
// one tinted, the one under the pointer shaded and the one in use checked.
// A click on an account picks it. A list taller than the area scrolls with
// the highlight, and the title's right end tells the position.
func (m *Composer) accountPickerDialog() composerDialogSpec {
	title := t("composer.select_account")
	labels := make([]string, len(m.accounts))
	natural := 0
	for i := range m.accounts {
		labels[i] = pickerAccountLabel(&m.accounts[i])
		natural = max(natural, lipgloss.Width(labels[i])+accountRowChrome)
	}
	info := ""
	if fit := m.height - 2; m.height > 0 && fit < len(m.accounts) {
		info = fmt.Sprintf("%d/%d", m.accountPickerCursor+1, len(m.accounts))
	}
	return composerDialogSpec{
		title:   title,
		info:    info,
		keys:    pickerDialogKeys,
		natural: natural,
		rows: func(inner, maxRows int) []composerDialogRow {
			first := m.accountWindow(maxRows)
			last := min(len(labels), first+max(maxRows, 0))
			rows := make([]composerDialogRow, 0, last-first)
			for i := first; i < last; i++ {
				rows = append(rows, composerDialogRow{text: m.accountRow(i, labels[i], inner), kind: hitAccount, index: i})
			}
			return rows
		},
	}
}

// accountWindow is the first account the picker shows when the given number
// of rows fit: the highlighted one stays in view, in the middle while the
// list scrolls.
func (m *Composer) accountWindow(rows int) int {
	n := len(m.accounts)
	if rows <= 0 || n <= rows {
		return 0
	}
	return min(max(m.accountPickerCursor-rows/2, 0), n-rows)
}

// accountRowChrome is what an account row adds to its label: the marker
// and a space before it, a space, the check and a space after it.
const accountRowChrome = 5

// accountRow draws account i of the picker, labelled label, inner cells
// wide.
func (m *Composer) accountRow(i int, label string, inner int) string {
	check := " "
	if i == m.selectedAccountIdx {
		check = composerStyles.check.Render("✓")
	}
	cursor := i == m.accountPickerCursor
	label = ansi.Truncate(label, max(inner-accountRowChrome, 0), "…")
	left := paintRow(selectionMarker(cursor)+" "+label, max(inner-2, 0), false, false)
	return paintRow(left+check+" ", inner, cursor, !cursor && m.hovered(hitAccount, -1, i))
}

// pickerAccountLabel names an account in the picker: its name and, dim, the
// address it sends as; the address alone when it has no name.
func pickerAccountLabel(acc *config.Account) string {
	st := composerStyles
	email := acc.GetSendAsEmail()
	if acc.Name == "" {
		return st.popupText.Render(email)
	}
	return st.popupText.Render(acc.Name) + "  " + st.popupDetail.Render(email)
}
