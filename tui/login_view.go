package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Login card geometry.
const (
	// loginCardWidth is the widest the login card gets.
	loginCardWidth = 76
	// loginTipRows is the most rows the tip under the form takes.
	loginTipRows = 2
	// loginMinFormRows is the fewest form rows kept in sight before the tip
	// is left out to make room.
	loginMinFormRows = 4
	// loginWheelStep is the form rows one wheel step scrolls.
	loginWheelStep = 3
)

// Glyphs of the login card.
const (
	loginTipIcon    = "" // a light bulb leads the tip
	loginPrevGlyph  = "‹" // the compact protocol control's arrows
	loginNextGlyph  = "›"
	loginOAuthTitle = "OAuth2"
)

// loginLabelKeys are the i18n keys of the field labels, by input index. The
// ports sit right under their servers, so "Port" says enough.
var loginLabelKeys = [inputCount]string{
	inputProtocol:     "login.protocol_label",
	inputProvider:     "login.provider_label",
	inputName:         "login.display_name_label",
	inputEmail:        "login.username_label",
	inputFetchEmail:   "login.email_label",
	inputSendAsEmail:  "login.send_as_label",
	inputAuthMethod:   "login.auth_method_label",
	inputPassword:     "login.password_label",
	inputIMAPServer:   "login.imap_server_label",
	inputIMAPPort:     "login.port_label",
	inputSMTPServer:   "login.smtp_server_label",
	inputSMTPPort:     "login.port_label",
	inputSMTPUsername: "login.smtp_username_label",
	inputSMTPPassword: "login.smtp_password_label",
	inputInsecure:     "login.insecure_label",
	inputCatchAll:     "login.catch_all_label",
	inputJMAPEndpoint: "login.jmap_endpoint_label",
	inputPOP3Server:   "login.pop3_server_label",
	inputPOP3Port:     "login.port_label",
	inputMaildirPath:  "login.maildir_path_label",
}

// loginLine is one row of the login form: a labelled field, or a row of
// text (a note, a row of the OAuth callout, or blank).
type loginLine struct {
	field int    // the input on the row, -1 for text rows
	text  string // a text row's drawn text
}

// loginField is the row of input field.
func loginField(field int) loginLine { return loginLine{field: field} }

// loginBlank separates groups of fields.
var loginBlank = loginLine{field: -1}

// loginSegment is a clickable part of the protocol control: a protocol's
// segment, or one of the compact control's parts, which step through the
// protocols instead.
type loginSegment struct {
	x0, x1 int // absolute columns, x1 exclusive
	proto  int // index into loginProtocols, -1 on the compact control
	delta  int // the step the compact control's parts take
	// selected marks the part showing the selected protocol, which looks
	// the same hovered or not.
	selected bool
}

// loginLayout is where everything on the login screen goes, in screen
// cells. Login.layout computes it for View, clicks and hover alike, so what
// a click hits is always what is drawn there.
type loginLayout struct {
	screen formScreen
	// card is the card without its lines: Render needs them, hit-testing
	// (HitScrollbar) does not.
	card           Panel
	innerX, innerY int // the first form row's first cell
	innerW         int
	gutter         int
	lines          []loginLine
	start, visible int      // lines[start : start+visible] are drawn
	tip            []string // tip rows under a divider; none when left out
	segments       []loginSegment
	// dialog is the open question about discarding the changes, if any.
	dialog *lsConfirmBox
}

// loginHover is what hover draws on the login screen: the field row (unless
// it is the focused one, which looks the same either way), the protocol
// segment (unless it is the selected one) and the clickable footer hint
// under the pointer, or the button of the open question, -1 for none.
type loginHover struct {
	field, segment, hint, button int
}

// loginInnerWidth returns the width of the card's rows on a screen width x
// height cells.
func loginInnerWidth(width, height int) int {
	return formInnerWidth(width, height, loginCardWidth)
}

// sizeInputs gives every input the width that makes its row fill the card:
// the label column, the gap, the input and its cursor cell.
func (m *Login) sizeInputs() {
	inner := loginInnerWidth(m.width, m.height)
	w := max(1, inner-formValueX(m.gutter(inner))-1)
	for i := range m.inputs {
		m.inputs[i].SetWidth(w)
	}
}

// gutter returns the label column's width for rows inner cells wide. It is
// measured over every label, not only the shown ones, so the fields do not
// move when the protocol changes.
func (m *Login) gutter(inner int) int {
	labels := make([]string, len(loginLabelKeys))
	for i, key := range loginLabelKeys {
		labels[i] = t(key)
	}
	return formGutter(labels, inner)
}

// title is the card's title.
func (m *Login) title() string {
	if m.isEditMode {
		return t("login.edit_account")
	}
	return t("login.add_account")
}

// layout places the card, its rows and the footer for the current size.
// The card is as tall as the form needs, within the screen; when the form
// does not fit, a window of its rows is drawn, following the focused field
// (or the OAuth progress, the newest output) unless the user scrolled it.
// The tip goes under the form while there is room for both, in rows of its
// own whatever it says. The card's top stays where the tallest form would
// be centred: switching the protocol or the provider grows or shrinks the
// card at its bottom, and moving the focus changes nothing, so no field
// moves under the pointer or the caret.
func (m *Login) layout() loginLayout {
	width, height := formSize(m.width, m.height)
	cardW := formCardWidth(width, loginCardWidth)
	rows := formCardRows(height)
	bordered := cardW >= panelMinBorderWidth && rows >= panelMinBorderHeight
	l := loginLayout{innerW: loginInnerWidth(m.width, m.height)}
	l.gutter = m.gutter(l.innerW)
	var head int
	l.lines, head = m.formLines(l.innerW)

	chrome := min(1, rows-1) // the title line of a card without a border
	if bordered {
		chrome = 2
	}
	room := rows - chrome
	tip := m.tipLines(l.innerW)
	if len(tip) > 0 && room-loginTipRows-1 < min(len(l.lines), loginMinFormRows) {
		tip = nil
	}
	tipRows := 0
	if len(tip) > 0 {
		tipRows = loginTipRows + 1 // and the divider above it
	}
	l.tip = tip
	cardH := func(lines int) int { return chrome + max(0, min(lines, room-tipRows)) + tipRows }
	anchorH := cardH(head + tallestFields(l.innerW))
	l.screen = anchorFormScreen(width, height, cardW, cardH(len(l.lines)), anchorH, m.footer())
	l.visible = max(0, min(len(l.lines), l.screen.cardH-chrome-tipRows))
	l.start = m.windowStart(l.lines, l.visible)

	l.card = Panel{Title: m.title(), Width: cardW, Height: chrome + l.visible + tipRows, PadX: formCardPadX}
	if tipRows > 0 {
		l.card.Dividers = []int{l.visible}
	}
	if bordered && len(l.lines) > l.visible {
		m.scrollbar.Total, m.scrollbar.Visible, m.scrollbar.Offset = len(l.lines), l.visible, l.start
		l.card.Scroll, l.card.ScrollRows = &m.scrollbar, l.visible
	}
	x, y, _, _ := l.card.Inner()
	l.innerX, l.innerY = l.screen.cardX+x, l.screen.cardY+y
	l.segments = m.protocolSegments(l)
	if m.confirmingDiscard {
		box := lsConfirm{Lines: []lsLine{{Text: t("login.discard_confirm"), Style: lsStyles.dangerBold}}}.layout(l.screen.width, l.screen.height)
		l.dialog = &box
	}
	return l
}

// windowStart returns the first of lines drawn in a window of visible rows:
// where the user scrolled to, or else the window centred on the focused
// field, or on the last row (the newest OAuth progress) while an OAuth flow
// runs.
func (m *Login) windowStart(lines []loginLine, visible int) int {
	last := max(0, len(lines)-visible)
	if m.freeScroll {
		return min(max(0, m.scroll), last)
	}
	target := len(lines) - 1
	if len(m.oauthStatus) == 0 {
		target = 0
		for i, line := range lines {
			if line.field == m.focusIndex {
				target = i
				break
			}
		}
	}
	return min(max(0, target-visible/2), last)
}

// formLines lists the rows of the form for rows inner cells wide: the
// description, the protocol, the fields the protocol needs and, during an
// OAuth flow, its progress. head is the rows before the protocol's fields.
func (m *Login) formLines(inner int) (lines []loginLine, head int) {
	lines = noteLines(t("login.description"), inner)
	lines = append(lines, loginBlank, loginField(inputProtocol))
	head = len(lines)
	lines = append(lines, protocolLines(m.shape(), inner)...)
	return append(lines, m.oauthLines(inner)...), head
}

// loginShape is what decides which fields the form shows: the protocol and,
// for IMAP, whether the provider offers OAuth2 (the auth method gets a
// row), OAuth2 is chosen (a note stands for the password) and the provider
// is a custom one (its servers get rows).
type loginShape struct {
	protocol                  string
	authMethod, oauth, custom bool
}

// shape returns the shape of the form as filled in.
func (m *Login) shape() loginShape {
	provider := m.inputs[inputProvider].Value()
	return loginShape{
		protocol:   m.protocol(),
		authMethod: provider == "gmail" || provider == "outlook",
		oauth:      m.useOAuth2,
		custom:     m.showCustom,
	}
}

// tallestFields returns the most rows a protocol's fields take on rows
// inner cells wide: POP3's, or IMAP's with a custom server.
func tallestFields(inner int) int {
	most := 0
	for _, p := range loginProtocols {
		most = max(most, len(protocolLines(loginShape{protocol: p, custom: true}, inner)))
	}
	return most
}

// protocolLines lists the fields of a form of shape s, in the order the
// focus visits them (see visibleFields), grouped by blank rows.
func protocolLines(s loginShape, inner int) []loginLine {
	common := []loginLine{
		loginField(inputName),
		loginField(inputEmail),
		loginField(inputFetchEmail),
		loginField(inputSendAsEmail),
		loginField(inputCatchAll),
	}
	switch s.protocol {
	case protocolJMAP:
		return append(common,
			loginField(inputAuthMethod),
			loginField(inputPassword),
			loginBlank,
			loginField(inputJMAPEndpoint),
		)
	case protocolPOP3:
		return append(common,
			loginField(inputPassword),
			loginBlank,
			loginField(inputPOP3Server),
			loginField(inputPOP3Port),
			loginBlank,
			loginField(inputSMTPServer),
			loginField(inputSMTPPort),
			loginField(inputSMTPUsername),
			loginField(inputSMTPPassword),
			loginField(inputInsecure),
		)
	case protocolMaildir:
		return append(common,
			loginBlank,
			loginField(inputMaildirPath),
			loginBlank,
			loginField(inputSMTPServer),
			loginField(inputSMTPPort),
			loginField(inputSMTPUsername),
			loginField(inputSMTPPassword),
			loginField(inputInsecure),
		)
	default:
		return imapLines(common, s, inner)
	}
}

// imapLines lists the IMAP fields: the provider, the common fields, the
// authentication (a note replaces the password for OAuth2) and the server
// settings of a custom provider.
func imapLines(common []loginLine, s loginShape, inner int) []loginLine {
	lines := append([]loginLine{loginField(inputProvider)}, common...)
	if s.authMethod {
		lines = append(lines, loginField(inputAuthMethod))
	}
	if s.oauth {
		lines = append(lines, noteLines(t("login.oauth2_note"), inner)...)
	} else {
		lines = append(lines, loginField(inputPassword))
	}
	if s.custom {
		lines = append(lines,
			loginBlank,
			loginField(inputIMAPServer),
			loginField(inputIMAPPort),
			loginField(inputSMTPServer),
			loginField(inputSMTPPort),
			loginField(inputSMTPUsername),
			loginField(inputSMTPPassword),
			loginField(inputInsecure),
		)
	}
	return lines
}

// noteLines wraps a note to inner cells, one muted text row per line.
func noteLines(note string, inner int) []loginLine {
	if inner <= 0 {
		return nil
	}
	wrapped := wrapLines(labelSpaces.Replace(note), inner)
	lines := make([]loginLine, len(wrapped))
	for i, line := range wrapped {
		lines[i] = loginLine{field: -1, text: formNote(line)}
	}
	return lines
}

// oauthLines draws the progress of a running OAuth flow as a callout box,
// after a blank row: each line wrapped to the box, a URL in it an OSC 8
// hyperlink on every wrapped row, so the authorization link stays clickable
// although it spans several rows.
func (m *Login) oauthLines(inner int) []loginLine {
	if len(m.oauthStatus) == 0 || inner <= 0 {
		return nil
	}
	box := Panel{Title: loginOAuthTitle, Width: inner, Height: panelMinBorderHeight, PadX: formCardPadX}
	_, _, w, _ := box.Inner()
	var rows []string
	for _, status := range m.oauthStatus {
		rows = append(rows, oauthStatusRows(status, max(1, w))...)
	}
	lines := []loginLine{loginBlank}
	if !box.Bordered() {
		for _, row := range rows {
			lines = append(lines, loginLine{field: -1, text: row})
		}
		return lines
	}
	box.Height, box.Lines = len(rows)+2, rows
	for row := range strings.SplitSeq(box.Render(), "\n") {
		lines = append(lines, loginLine{field: -1, text: row})
	}
	return lines
}

// oauthStatusRows wraps one line of OAuth progress to width cells, muted,
// with any URL it holds linked (OSC 8) on every row. The box sets the
// progress apart, so the indentation a line comes with is dropped: it would
// wrap onto a row of its own before a long URL.
func oauthStatusRows(line string, width int) []string {
	line = strings.TrimLeft(line, " \t")
	style := lipgloss.NewStyle().Foreground(ui.FgMuted)
	if i := strings.Index(line, "://"); i > 0 {
		start := strings.LastIndexAny(line[:i], " \t") + 1
		end := len(line)
		if j := strings.IndexAny(line[start:], " \t"); j >= 0 {
			end = start + j
		}
		style = style.Hyperlink(line[start:end])
	}
	segments := strings.Split(lipgloss.Wrap(line, width, ""), "\n")
	for i, s := range segments {
		segments[i] = style.Render(s)
	}
	return segments
}

// tipLines returns the focused field's tip wrapped to inner cells, at most
// loginTipRows rows (the last cut with an ellipsis), or none when tips are
// hidden or no word fits after the bulb. The bulb leads the first row and
// the rows under it hang under the text after the bulb, so the bulb stands
// out on its own.
func (m *Login) tipLines(inner int) []string {
	lead := loginTipIcon + " "
	indent := ansi.StringWidth(lead)
	tip := m.tipText()
	if m.hideTips || tip == "" || inner <= indent {
		return nil
	}
	lines := wrapLines(tip, inner-indent)
	if len(lines) > loginTipRows {
		lines = lines[:loginTipRows]
		last := loginTipRows - 1
		lines[last] = ansi.Truncate(lines[last], inner-indent-1, "") + "…"
	}
	for i, line := range lines {
		if i == 0 {
			lines[i] = lead + line
		} else {
			lines[i] = strings.Repeat(" ", indent) + line
		}
	}
	return lines
}

// footerHints are the key hints on the last row for the focused field: the
// next field, leaving, how to save (enter does on the last field; on the
// others it moves on as tab does) and the field's own key.
func (m *Login) footerHints() []keyHint {
	visible := m.visibleFields()
	return loginHints(m.focusIndex == visible[len(visible)-1], m.fieldKey())
}

// footer is the login's footer, kept as wide as its widest hints, which a
// field with a key of its own gets: the protocol, or the password when it
// is not the last field. The hints that stay then keep their place while
// the focus moves through the form.
func (m *Login) footer() formFooter {
	return footerOf(m.footerHints(),
		loginHints(false, loginProtocolKey()),
		loginHints(false, loginPasswordKey(false)),
		loginHints(false, loginPasswordKey(true)),
	)
}

// loginHints are the login footer's hints: the next field, leaving and
// saving, which enter does now when saves is set and otherwise once on the
// last field, then the focused field's own key (none when its key is
// empty). The hints that always show come first.
func loginHints(saves bool, field [2]string) []keyHint {
	save := t("login.save_on_last_field")
	if saves {
		save = t("editor.save")
	}
	pairs := [][2]string{
		{"tab", t("editor.next_field")},
		{"esc", t("editor.back")},
		{keyEnter, save},
	}
	if field[0] != "" {
		pairs = append(pairs, field)
	}
	return formHints(pairs...)
}

// fieldKey is the hint of the focused field's own key: changing the
// protocol, or showing or hiding the password; empty for the others.
func (m *Login) fieldKey() [2]string {
	switch m.focusIndex {
	case inputProtocol:
		return loginProtocolKey()
	case inputPassword, inputSMTPPassword:
		return loginPasswordKey(m.inputs[m.focusIndex].EchoMode != textinput.EchoPassword)
	}
	return [2]string{}
}

// loginProtocolKey is the hint of the keys that change the protocol.
func loginProtocolKey() [2]string {
	return [2]string{"←/→", t("login.change_protocol")}
}

// loginPasswordKey is the hint of the key that toggles the password's
// visibility: it hides the password while shown and shows it while hidden.
func loginPasswordKey(shown bool) [2]string {
	if shown {
		return [2]string{"ctrl+v", t("login.hide_password")}
	}
	return [2]string{"ctrl+v", t("login.show_password")}
}

// protocolSegments places the protocol control's clickable parts when its
// row is drawn: a segment per protocol where they all fit, else the compact
// "‹ imap ›" control.
func (m *Login) protocolSegments(l loginLayout) []loginSegment {
	row := l.rowOf(inputProtocol)
	if row < 0 {
		return nil
	}
	x := l.innerX + formValueX(l.gutter)
	room := l.innerW - formValueX(l.gutter)
	full := 0
	for _, p := range loginProtocols {
		full += ansi.StringWidth(p) + 2
	}
	if full <= room {
		segments := make([]loginSegment, len(loginProtocols))
		for i, p := range loginProtocols {
			w := ansi.StringWidth(p) + 2
			segments[i] = loginSegment{x0: x, x1: x + w, proto: i, selected: p == m.protocol()}
			x += w
		}
		return segments
	}
	name := ansi.StringWidth(m.protocol()) + 2
	return clipSegments([]loginSegment{
		{x0: x, x1: x + 1, proto: -1, delta: -1},
		{x0: x + 1, x1: x + 1 + name, proto: -1, delta: 1, selected: true},
		{x0: x + 1 + name, x1: x + 2 + name, proto: -1, delta: 1},
	}, l.innerX+l.innerW)
}

// clipSegments cuts the compact control's parts at column end, where the
// card cuts its row: a part drawn only in part keeps the cells drawn, one
// past end is left out, so no click lands on a cell that shows nothing.
func clipSegments(segments []loginSegment, end int) []loginSegment {
	clipped := segments[:0]
	for _, s := range segments {
		if s.x0 >= end {
			break
		}
		s.x1 = min(s.x1, end)
		clipped = append(clipped, s)
	}
	return clipped
}

// rowOf returns the screen row field is drawn on, or -1 when it is not.
func (l loginLayout) rowOf(field int) int {
	for i := l.start; i < l.start+l.visible && i < len(l.lines); i++ {
		if l.lines[i].field == field {
			return l.innerY + i - l.start
		}
	}
	return -1
}

// fieldAt returns the field whose row is drawn at (x, y), or -1. The whole
// row inside the card counts, its label included.
func (l loginLayout) fieldAt(x, y int) int {
	i := y - l.innerY
	if i < 0 || i >= l.visible || x < l.innerX || x >= l.innerX+l.innerW {
		return -1
	}
	return l.lines[l.start+i].field
}

// segmentAt returns the protocol control's part drawn at (x, y), or -1.
func (l loginLayout) segmentAt(x, y int) int {
	if len(l.segments) == 0 || y != l.rowOf(inputProtocol) {
		return -1
	}
	for i, s := range l.segments {
		if x >= s.x0 && x < s.x1 {
			return i
		}
	}
	return -1
}

// onScrollbar reports whether (x, y) lies on the drawn scrollbar, and which
// row of its track.
func (l loginLayout) onScrollbar(x, y int) (trackY int, ok bool) {
	return l.card.HitScrollbar(x-l.screen.cardX, y-l.screen.cardY)
}

// hovered returns what hover draws with the pointer where it was last seen.
func (m *Login) hovered(l loginLayout) loginHover {
	h := loginHover{field: -1, segment: -1, hint: -1, button: -1}
	if !m.pointer.inside {
		return h
	}
	x, y := m.pointer.x, m.pointer.y
	if l.dialog != nil {
		h.button = l.dialog.buttonAt(x, y)
		return h
	}
	if s := l.segmentAt(x, y); s >= 0 && !l.segments[s].selected {
		h.segment = s
	}
	if f := l.fieldAt(x, y); f != m.focusIndex {
		h.field = f
	}
	h.hint = l.screen.clickableHintAt(x, y)
	return h
}

// Hover implements Hoverer: it records the pointer and reports whether that
// changes what is drawn (a field's label, a protocol segment, a footer hint,
// the scrollbar or a button of the open question lighting up). It never
// moves the focus. Motion without a button also proves a scrollbar drag is
// over.
func (m *Login) Hover(x, y int) bool {
	released := m.scrollbar.Release()
	l := m.layout()
	before := m.hovered(l)
	moved := m.pointer.set(x, y)
	_, onBar := l.onScrollbar(x, y)
	bar := m.scrollbar.SetHovered(onBar && m.pointer.inside && l.dialog == nil)
	return released || bar || (moved && m.hovered(l) != before)
}

// PointerShape implements PointerShaper: the hand over the fields, the
// protocol control, the scrollbar and the hints a click presses, or the
// buttons of the open question.
func (m *Login) PointerShape() string {
	if !m.pointer.inside {
		return ""
	}
	l := m.layout()
	x, y := m.pointer.x, m.pointer.y
	if l.dialog != nil {
		if l.dialog.buttonAt(x, y) >= 0 {
			return pointerShapeHand
		}
		return ""
	}
	_, onBar := l.onScrollbar(x, y)
	if onBar || l.fieldAt(x, y) >= 0 || l.segmentAt(x, y) >= 0 || l.screen.clickableHintAt(x, y) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// handleClick focuses the field clicked on, picks the protocol segment
// clicked on, scrolls with the scrollbar or presses the key of a clicked
// footer hint. A click that focuses keeps the form where it is drawn: were
// it to centre the new focus, what was clicked would move away from the
// pointer, and the second click of a double click would land elsewhere.
func (m *Login) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	l := m.layout()
	if trackY, ok := l.onScrollbar(msg.X, msg.Y); ok {
		m.scrollTo(m.scrollbar.Press(trackY))
		return nil
	}
	if s := l.segmentAt(msg.X, msg.Y); s >= 0 {
		seg := l.segments[s]
		if seg.proto >= 0 {
			m.inputs[inputProtocol].SetValue(loginProtocols[seg.proto])
		} else {
			m.cycleProtocol(seg.delta)
		}
		m.updateFlags()
		m.scrollTo(l.start)
		return m.focusField(inputProtocol)
	}
	if f := l.fieldAt(msg.X, msg.Y); f >= 0 {
		m.scrollTo(l.start)
		return m.focusField(f)
	}
	return l.screen.pressHintAt(msg.X, msg.Y)
}

// handleWheel scrolls the form a few rows, when it does not fit.
func (m *Login) handleWheel(msg tea.MouseWheelMsg) {
	l := m.layout()
	switch msg.Button {
	case tea.MouseWheelDown:
		m.scrollTo(min(l.start+loginWheelStep, max(0, len(l.lines)-l.visible)))
	case tea.MouseWheelUp:
		m.scrollTo(max(0, l.start-loginWheelStep))
	default:
	}
}

// handleDrag drags the scrollbar's thumb while a press on it holds the
// button.
func (m *Login) handleDrag(msg tea.MouseMotionMsg) {
	if !m.scrollbar.Dragging() {
		return
	}
	l := m.layout()
	top, _ := l.card.ScrollTrack()
	m.scrollTo(m.scrollbar.Drag(msg.Y - l.screen.cardY - top))
}

// scrollTo shows the form from row offset on, until a key makes the form
// follow the focus again.
func (m *Login) scrollTo(offset int) {
	m.freeScroll, m.scroll = true, offset
}

// View renders the login card centred on the screen with the key hints on
// the last row, at exactly the screen's size once it is known, and the open
// question about discarding the changes over them.
func (m *Login) View() tea.View {
	l := m.layout()
	hover := m.hovered(l)
	rows := make([]string, 0, l.visible+len(l.tip)+1)
	for _, line := range l.lines[l.start : l.start+l.visible] {
		rows = append(rows, m.renderLine(l, line, hover))
	}
	if len(l.tip) > 0 {
		rows = append(rows, "") // the divider
		tipStyle := lipgloss.NewStyle().Foreground(ui.FgMuted).Italic(true)
		for _, line := range l.tip {
			rows = append(rows, tipStyle.Render(line))
		}
	}
	card := l.card
	card.Lines = rows
	canvas := l.screen.draw(strings.Split(card.Render(), "\n"), hover.hint)
	screen := canvas.render(l.screen.width)
	if l.dialog != nil {
		screen = l.dialog.place(screen, hover.button)
	}
	return tea.NewView(screen)
}

// renderLine draws one row of the form. A field's row shows the input's
// own rendering unchanged; the protocol's shows the protocol control.
func (m *Login) renderLine(l loginLayout, line loginLine, hover loginHover) string {
	if line.field < 0 {
		return line.text
	}
	value := m.inputs[line.field].View()
	if line.field == inputProtocol {
		value = m.renderProtocol(l, hover)
	}
	label := t(loginLabelKeys[line.field])
	return formFieldRow(label, value, l.gutter, line.field == m.focusIndex, line.field == hover.field)
}

// renderProtocol draws the protocol control: the selected protocol's
// segment on the selection background in the accent, the others muted, the
// one under the pointer on the hover background; or the compact control,
// whose arrows light up under the pointer.
func (m *Login) renderProtocol(l loginLayout, hover loginHover) string {
	idle := lipgloss.NewStyle().Foreground(ui.FgMuted)
	hovered := lipgloss.NewStyle().Foreground(ui.HoverFg).Background(ui.HoverBg)
	selected := lipgloss.NewStyle().Foreground(ui.AccentStrong).Background(ui.SelectionBg).Bold(true)
	// Drawn, the row has no segments only when the compact control got
	// no room at all (see clipSegments).
	if len(l.segments) == 0 || l.segments[0].proto < 0 {
		arrow := func(i int, glyph string) string {
			if hover.segment == i {
				return lipgloss.NewStyle().Foreground(ui.AccentStrong).Render(glyph)
			}
			return lipgloss.NewStyle().Foreground(ui.FgFaint).Render(glyph)
		}
		return arrow(0, loginPrevGlyph) + selected.Render(" "+m.protocol()+" ") + arrow(2, loginNextGlyph)
	}
	var b strings.Builder
	for i, p := range loginProtocols {
		style := idle
		switch {
		case p == m.protocol():
			style = selected
		case hover.segment == i:
			style = hovered
		}
		b.WriteString(style.Render(" " + p + " "))
	}
	return b.String()
}
