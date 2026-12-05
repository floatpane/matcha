package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Card layout limits.
const (
	// composerCardMaxWidth caps the card; wider areas centre it.
	composerCardMaxWidth = 110
	// Below composerCardMinWidth columns or composerCardMinHeight rows the
	// form drops the card's border and centring and fills the area.
	composerCardMinWidth  = 60
	composerCardMinHeight = 14
	// composerPaneCardMinWidth replaces composerCardMinWidth in a composer
	// that is a pane of a split (see Composer.inPane), so that its card
	// stays in line with the panel beside it: the reply split gives its
	// composer at least this many columns on any screen of 60 or more.
	composerPaneCardMinWidth = 40
	// composerLabelGap separates the label gutter from the values, and a
	// value from the link at the end of its row.
	composerLabelGap = 2
	// composerMinValueWidth is the narrowest value the label gutter and the
	// row links may leave; narrower rows drop them.
	composerMinValueWidth = 12
	// composerBodyMinRows is the body height the dividers and the open
	// signature's extra rows give way to.
	composerBodyMinRows = 3
	// The signature editor takes composerSigOpenRows rows while it has
	// focus, down to composerSigMinRows when rows are short.
	composerSigOpenRows = 4
	composerSigMinRows  = 2
)

// composerLayout places the form in the composer's area, in composer
// coordinates (relative to its top-left corner). Without a size (no
// tea.WindowSizeMsg yet) every width is 0 and the form is drawn at its
// natural size.
type composerLayout struct {
	// card is set when the form is drawn as a bordered card.
	card bool
	// x and w are the form's left column and width (the card's, or the
	// whole area's), h its height: every row above the footer.
	x, w, h int
	// innerX, innerY, innerW and innerH are the content rectangle.
	innerX, innerY, innerW, innerH int
	// footer is set when the footer row (hints and Send) fits under the form.
	footer bool
	// gutter is the width of the label column, 0 when the labels don't fit.
	gutter int
	// toLink and fromLink are the links at the end of the To and From rows
	// ("Cc · Bcc", the switch link), empty when not shown or too narrow.
	toLink, fromLink string
}

// formLayout lays the form out for the composer's size and state. A
// composer in a pane draws its card across the whole pane, so that the
// card lines up with the panel beside it.
func (m *Composer) formLayout() composerLayout {
	l := composerLayout{footer: true, gutter: composerGutterWidth()}
	if w, h := m.width, m.height; w > 0 && h > 0 {
		l.footer = h >= 2
		l.w, l.h = w, h
		if l.footer {
			l.h--
		}
		minW, maxW := composerCardMinWidth, composerCardMaxWidth
		if m.inPane {
			minW, maxW = composerPaneCardMinWidth, w
		}
		l.card = w >= minW && h >= composerCardMinHeight
		l.innerW, l.innerH = l.w, l.h
		if l.card {
			l.w = min(w, maxW)
			l.x = (w - l.w) / 2
			innerX, innerY, innerW, innerH := Panel{Width: l.w, Height: l.h}.Inner()
			l.innerX, l.innerY, l.innerW, l.innerH = l.x+innerX, innerY, innerW, innerH
		}
		if l.innerW < 2+l.gutter+composerLabelGap+composerMinValueWidth {
			l.gutter = 0
		}
	}
	l.toLink = l.linkIfRoom(m.ccBccLink())
	l.fromLink = l.linkIfRoom(m.switchAccountLink())
	return l
}

// sized reports whether the composer knows its size.
func (l composerLayout) sized() bool {
	return l.innerW > 0
}

// valueX is the column of a content row where envelope values start: after
// the focus marker and the label gutter.
func (l composerLayout) valueX() int {
	if l.gutter == 0 {
		return 1
	}
	return 1 + l.gutter + composerLabelGap
}

// valueWidth is the room for an envelope value up to the row's right
// margin, 0 when the composer has no size.
func (l composerLayout) valueWidth() int {
	if !l.sized() {
		return 0
	}
	return max(l.innerW-l.valueX()-1, 1)
}

// valueRoom is the room for an envelope value followed by link.
func (l composerLayout) valueRoom(link string) int {
	if link == "" {
		return l.valueWidth()
	}
	return max(l.valueWidth()-lipgloss.Width(link)-composerLabelGap, 1)
}

// linkIfRoom returns link when it leaves its row's value enough room.
func (l composerLayout) linkIfRoom(link string) string {
	if l.sized() && l.valueWidth()-lipgloss.Width(link)-composerLabelGap < composerMinValueWidth {
		return ""
	}
	return link
}

// editorWidth is the width of the body and signature editors: a content
// row minus the focus marker column and the column kept for the body's
// scrollbar.
func (l composerLayout) editorWidth() int {
	return max(l.innerW-2, 1)
}

// fitRow fits a content row to exactly the content width.
func (l composerLayout) fitRow(row string) string {
	if !l.sized() {
		return row
	}
	return paintRow(row, l.innerW, false, false)
}

// rowSpan is the width a span covering the whole row needs.
func (l composerLayout) rowSpan(row string) int {
	if l.sized() {
		return l.innerW
	}
	return lipgloss.Width(row)
}

// labelCell draws label right-aligned in the gutter, followed by the gap
// before the value; nothing when the layout has no gutter. style covers the
// whole gutter, so a shaded label shades its full cell.
func (l composerLayout) labelCell(label string, style lipgloss.Style) string {
	if l.gutter == 0 {
		return ""
	}
	pad := strings.Repeat(" ", max(0, l.gutter-lipgloss.Width(label)))
	return style.Render(pad+label) + strings.Repeat(" ", composerLabelGap)
}

// envelopeRow lays out an envelope row: the focus marker, the label cell
// and the value, then link at the right end. It returns the row and the
// link's column, -1 without a link.
func (l composerLayout) envelopeRow(marker, label, value, link string) (string, int) {
	left := marker + label + value
	switch {
	case link == "":
		return l.fitRow(left), -1
	case !l.sized():
		return left + strings.Repeat(" ", composerLabelGap) + link, lipgloss.Width(left) + composerLabelGap
	}
	linkX := l.innerW - 1 - lipgloss.Width(link)
	return paintRow(left, linkX, false, false) + link + " ", linkX
}

// composerFieldLabel is the gutter label of an envelope field.
func composerFieldLabel(focus int) string {
	switch focus {
	case focusFrom:
		return t("composer.from")
	case focusTo:
		return t("email_view.to")
	case focusCc:
		return t("email_view.cc")
	case focusBcc:
		return t("email_view.bcc")
	case focusSubject:
		return t("email_view.subject")
	}
	return ""
}

// composerGutterWidth is the width of the widest envelope label.
func composerGutterWidth() int {
	w := 0
	for _, f := range []int{focusFrom, focusTo, focusCc, focusBcc, focusSubject} {
		w = max(w, lipgloss.Width(composerFieldLabel(f)))
	}
	return w
}

// composerFrame accumulates the form's content rows with their mouse spans,
// relative to the start of their row until drawForm places them.
type composerFrame struct {
	lines []string
	hits  [][]composerHit
	// dividers lists the rows the card draws as a rule.
	dividers []int
}

// add appends a row with its spans.
func (f *composerFrame) add(row string, spans ...composerHit) {
	f.lines = append(f.lines, row)
	f.hits = append(f.hits, spans)
}

// addDivider appends a row the card draws as a rule.
func (f *composerFrame) addDivider() {
	f.dividers = append(f.dividers, len(f.lines))
	f.add("")
}

// addFrame appends the rows of another frame.
func (f *composerFrame) addFrame(o composerFrame) {
	for _, d := range o.dividers {
		f.dividers = append(f.dividers, len(f.lines)+d)
	}
	f.lines = append(f.lines, o.lines...)
	f.hits = append(f.hits, o.hits...)
}

// composerPlan is how the content rows are shared out.
type composerPlan struct {
	bodyH, sigH int
	dividers    bool
}

// plan shares out the content rows: the envelope and the attachment and
// toggle rows (fixed of them) keep theirs and the body takes the rest. When
// rows are short the dividers go first, then the open signature shrinks,
// before the body drops below composerBodyMinRows; it keeps at least one
// row, and whatever still does not fit is cut from the bottom.
func (l composerLayout) plan(fixed int, sigOpen bool) composerPlan {
	p := composerPlan{sigH: 1, dividers: l.card}
	if sigOpen {
		p.sigH = composerSigOpenRows
	}
	free := func() int {
		n := l.innerH - fixed - p.sigH
		if p.dividers {
			n -= 2
		}
		return n
	}
	if free() < composerBodyMinRows {
		p.dividers = false
	}
	for sigOpen && p.sigH > composerSigMinRows && free() < composerBodyMinRows {
		p.sigH--
	}
	p.bodyH = max(free(), 1)
	return p
}

// renderForm renders the compose form and records its mouse hit map. When
// the size is known the result is exactly m.width x m.height: a card (or,
// in small areas, the bare form) whose body takes every row the others
// leave, with the footer row under it.
//
// What the pointer is over is looked up in the previous frame's hit map.
// When the new frame puts something else under a resting pointer (a row
// appeared, a chip went away), the form is drawn once more so the hover
// highlight matches the screen.
func (m *Composer) renderForm() string {
	m.hover = m.hoverStyleTarget()
	out := m.renderFormFrame()
	if now := m.hoverStyleTarget(); now != m.hover {
		m.hover = now
		out = m.renderFormFrame()
	}
	return out
}

// renderFormFrame draws the form once, with m.hover highlighted.
func (m *Composer) renderFormFrame() string {
	m.restyleInputs()
	l := m.formLayout()
	m.sizeInputs(l)
	envelope, toEnd := m.envelopeRows(l)
	extras := m.extraRows(l)
	forwarded := m.forwardedRows(l)
	sigOpen := m.focusIndex == focusSignature
	plan := l.plan(len(envelope.lines)+len(forwarded.lines)+len(extras.lines), sigOpen)
	if l.sized() {
		m.sizeBody(plan.bodyH)
		if sigOpen {
			m.sizeSignature(plan.sigH)
		}
	}

	var fr composerFrame
	fr.addFrame(envelope)
	if plan.dividers {
		fr.addDivider()
	}
	m.bodyRow, m.bodyX = l.innerY+len(fr.lines), l.innerX+1
	fr.addFrame(m.bodyRows(l))
	fr.addFrame(m.signatureRows(l, sigOpen))
	fr.addFrame(forwarded)
	if plan.dividers {
		fr.addDivider()
	}
	fr.addFrame(extras)

	out := m.drawForm(l, fr)
	if m.focusIndex == focusTo && m.showSuggestions && len(m.suggestions) > 0 {
		out = m.overlaySuggestions(out, l, l.innerY+toEnd)
	}
	out = m.overlayBodyPopups(out)
	if l.sized() {
		out = fitBox(out, m.width, m.height)
	}
	return out
}

// sizeInputs fits the inputs and editors to the layout. Bubbles' textinput
// panics on a negative width, so every width is at least 1.
func (m *Composer) sizeInputs(l composerLayout) {
	// The Subject placeholder only repeats the label; it names the field
	// when the gutter has no room for labels.
	m.subjectInput.Placeholder = ""
	if l.gutter == 0 {
		m.subjectInput.Placeholder = t("composer.subject_placeholder")
	}
	if !l.sized() {
		return
	}
	setInputWidth(&m.fromInput, l.valueRoom(l.fromLink))
	setInputWidth(&m.toInput, l.valueRoom(l.toLink))
	for _, in := range []*textinput.Model{&m.ccInput, &m.bccInput, &m.subjectInput} {
		setInputWidth(in, l.valueRoom(""))
	}
	for _, ta := range []*textarea.Model{&m.bodyInput, &m.signatureInput} {
		if ta.Width() != l.editorWidth() {
			ta.SetWidth(l.editorWidth())
		}
	}
}

// setInputWidth gives a text input w cells: its text and the cursor cell.
func setInputWidth(in *textinput.Model, w int) {
	in.SetWidth(max(w-1, 1))
}

// sizeSignature makes the open signature editor rows tall, scrolled to its
// caret. The editor scrolls through the text it drew last, and a collapsed
// signature draws none (or an old one): it is drawn first, or the first
// frame after it opens would show its first lines with the caret below.
func (m *Composer) sizeSignature(rows int) {
	_ = m.signatureInput.View()
	m.signatureInput.SetHeight(rows)
}

// drawForm puts the content rows in the card (or the bare area) with the
// footer row under it and stores the hit map in composer coordinates.
func (m *Composer) drawForm(l composerLayout, fr composerFrame) string {
	var rows []string
	switch {
	case l.card:
		card := Panel{
			Title: m.cardTitle(), Info: m.sendingAccount(), Footer: m.cardTip(),
			Width: l.w, Height: l.h, Lines: fr.lines, Dividers: fr.dividers,
			Scroll: &m.bodyBar, ScrollTop: m.bodyRow - l.innerY, ScrollRows: m.bodyH,
		}
		rows = strings.Split(card.Render(), "\n")
	case l.sized():
		rows = fitLines(fr.lines, l.w, l.h)
	default:
		rows = slices.Clone(fr.lines)
	}
	m.rowHits = make([][]composerHit, len(rows), len(rows)+1)
	for i, spans := range fr.hits {
		if l.sized() && i >= l.innerH {
			break
		}
		m.rowHits[l.innerY+i] = shiftHits(spans, l.innerX)
	}
	m.addBodyBarHits(l)
	if l.footer {
		footer, spans := m.footerRow(l)
		rows = append(rows, footer)
		m.rowHits = append(m.rowHits, shiftHits(spans, l.x))
	}
	if l.x > 0 {
		pad := strings.Repeat(" ", l.x)
		for i := range rows {
			rows[i] = pad + rows[i]
		}
	}
	return strings.Join(rows, "\n")
}

// shiftHits returns spans moved dx columns to the right.
func shiftHits(spans []composerHit, dx int) []composerHit {
	moved := make([]composerHit, len(spans))
	for i, s := range spans {
		s.minX += dx
		s.maxX += dx
		moved[i] = s
	}
	return moved
}

// cardTitle names what the composer is writing: a reply, a forward or a
// new message.
func (m *Composer) cardTitle() string {
	switch m.composeMode() {
	case ComposeForward:
		return composerIconForward + " " + t("email_view.forward")
	case ComposeReply:
		return composerIconReply + " " + t("email_view.reply")
	default:
		// A plugin that renamed the old "Compose New Email" title keeps
		// its name for new messages.
		if uiProvider != nil {
			if title, ok := uiProvider.TextOverride("composer.title"); ok {
				return composerIconNew + " " + title
			}
		}
		return composerIconNew + " " + t("composer.new_message")
	}
}

// sendingAccount is the address the message is sent from, shown at the
// right of the card's title.
func (m *Composer) sendingAccount() string {
	if acc := m.getSelectedAccount(); acc != nil {
		return acc.GetSendAsEmail()
	}
	return ""
}

// cardTip is the tip for the focused element, drawn in the card's bottom
// border, or "" when tips are hidden.
func (m *Composer) cardTip() string {
	if m.hideTips {
		return ""
	}
	return m.tipText()
}

// envelopeRows renders From, To, Cc and Bcc (when shown) and Subject, each
// followed by its validation error. toEnd is the number of rows up to and
// including To and its error: the contact dropdown opens below them.
func (m *Composer) envelopeRows(l composerLayout) (fr composerFrame, toEnd int) {
	row, spans := m.fromRow(l)
	fr.add(row, spans...)
	if m.isCatchAllAccount() && m.fromError != "" {
		m.addErrorRow(&fr, l, focusFrom, m.fromError)
	}
	m.addInputRows(&fr, l, focusTo, &m.toInput, m.toError, l.toLink, linkCcBcc)
	toEnd = len(fr.lines)
	if m.ccBccVisible() {
		m.addInputRows(&fr, l, focusCc, &m.ccInput, m.ccError, "", -1)
		m.addInputRows(&fr, l, focusBcc, &m.bccInput, m.bccError, "", -1)
	}
	m.addInputRows(&fr, l, focusSubject, &m.subjectInput, "", "", -1)
	return fr, toEnd
}

// labelStyle styles a field's label: the accent while the field has focus,
// the danger color while its value is invalid, and a shaded background
// while the pointer is over the row of a field a click would focus.
func (m *Composer) labelStyle(focus int, invalid bool) lipgloss.Style {
	style := composerStyles.label
	switch {
	case invalid:
		style = composerStyles.labelError.Bold(m.focusIndex == focus)
	case m.focusIndex == focus:
		style = composerStyles.labelFocused
	}
	if m.hovered(hitField, focus, -1) {
		style = composerStyles.hoverLabel(style, invalid)
	}
	return style
}

// addInputRows adds a text input's row, with link (index linkIdx) at its
// end when set, and its validation error under it.
func (m *Composer) addInputRows(fr *composerFrame, l composerLayout, focus int, in *textinput.Model, errText, link string, linkIdx int) {
	label := l.labelCell(composerFieldLabel(focus), m.labelStyle(focus, errText != ""))
	row, linkX := l.envelopeRow(selectionMarker(m.focusIndex == focus), label, in.View(), link)
	fr.add(row, rowSpans(l, row, focus, link, linkX, linkIdx)...)
	if errText != "" {
		m.addErrorRow(fr, l, focus, errText)
	}
}

// rowSpans returns the spans of an envelope row: its link first, then the
// whole row focusing the field.
func rowSpans(l composerLayout, row string, focus int, link string, linkX, linkIdx int) []composerHit {
	spans := make([]composerHit, 0, 2)
	if linkX >= 0 {
		spans = append(spans, composerHit{minX: linkX, maxX: linkX + lipgloss.Width(link), kind: hitLink, focus: -1, index: linkIdx})
	}
	return append(spans, fieldHit(focus, l.rowSpan(row)))
}

// addErrorRow adds a field's validation error under it, aligned with the
// values. The message stays one unbroken string.
func (m *Composer) addErrorRow(fr *composerFrame, l composerLayout, focus int, errText string) {
	row := l.fitRow(strings.Repeat(" ", l.valueX()) + composerStyles.errorText.Render(errText))
	fr.add(row, fieldHit(focus, l.rowSpan(row)))
}

// fromRow renders the From row: the sending address (editable for a
// catch-all account) and, with several accounts, a link that switches.
func (m *Composer) fromRow(l composerLayout) (string, []composerHit) {
	label := l.labelCell(composerFieldLabel(focusFrom), m.labelStyle(focusFrom, m.fromError != ""))
	row, linkX := l.envelopeRow(selectionMarker(m.focusIndex == focusFrom), label, m.fromValue(l), l.fromLink)
	return row, rowSpans(l, row, focusFrom, l.fromLink, linkX, linkSwitchAccount)
}

// fromValue is the value of the From row, shortened to its room.
func (m *Composer) fromValue(l composerLayout) string {
	if m.isCatchAllAccount() {
		return m.fromInput.View()
	}
	addr := m.getFromAddress()
	if addr == "" {
		return composerStyles.faint.Render("(" + t("composer.no_account") + ")")
	}
	if l.sized() {
		addr = ansi.Truncate(addr, l.valueRoom(l.fromLink), "…")
	}
	return composerStyles.value.Render(addr)
}

// ccBccLink is the link that reveals the hidden Cc and Bcc rows, "" while
// they are shown.
func (m *Composer) ccBccLink() string {
	if m.ccBccVisible() {
		return ""
	}
	return m.linkStyle(linkCcBcc).Render(t("email_view.cc") + " · " + t("email_view.bcc"))
}

// linkStyle styles the envelope link with that index (linkCcBcc,
// linkSwitchAccount): the accent under the pointer.
func (m *Composer) linkStyle(link int) lipgloss.Style {
	if m.hovered(hitLink, -1, link) {
		return composerStyles.linkHover
	}
	return composerStyles.link
}

// switchAccountLink is the link that opens the account picker, "" with a
// single account.
func (m *Composer) switchAccountLink() string {
	if len(m.accounts) <= 1 {
		return ""
	}
	return m.linkStyle(linkSwitchAccount).Render(composerIconSwitch + " " + t("composer.switch_account"))
}

// signatureRows renders the signature: its editor, marked as focused, while
// it has focus; otherwise one faint line that a click opens.
func (m *Composer) signatureRows(l composerLayout, open bool) composerFrame {
	var fr composerFrame
	if !open {
		row := l.fitRow(m.collapsedSignature(l))
		fr.add(row, fieldHit(focusSignature, l.rowSpan(row)))
		return fr
	}
	for _, line := range strings.Split(m.signatureInput.View(), "\n") {
		row := l.fitRow(selectionMarker(true) + line)
		fr.add(row, fieldHit(focusSignature, l.rowSpan(row)))
	}
	return fr
}

// collapsedSignature is the signature folded into one row: "— " and its
// first line on the left, a pencil and "Signature" at the right end.
func (m *Composer) collapsedSignature(l composerLayout) string {
	summary := t("composer.signature_placeholder")
	if sig := strings.TrimSpace(m.signatureInput.Value()); sig != "" {
		first, rest, _ := strings.Cut(sig, "\n")
		summary = "— " + strings.TrimSpace(first)
		if strings.TrimSpace(rest) != "" {
			summary += "…"
		}
	}
	st := composerStyles
	link := st.link
	if m.hovered(hitField, focusSignature, -1) {
		link = st.linkHover
	}
	switch {
	case !l.signatureLinkShown():
		return " " + st.faint.Render(ansi.Truncate(summary, l.innerW-2, "…"))
	case !l.sized():
		return " " + st.faint.Render(summary) + strings.Repeat(" ", composerLabelGap) + link.Render(signatureLink())
	}
	room := l.signatureSummaryRoom()
	left := paintRow(st.faint.Render(ansi.Truncate(summary, room, "…")), room+composerLabelGap, false, false)
	return " " + left + link.Render(signatureLink()) + " "
}

// signatureLink is the link at the right end of the collapsed signature,
// which opens it.
func signatureLink() string {
	return composerIconSignature + " " + t("composer.signature")
}

// signatureSummaryRoom is the room the collapsed signature's row leaves its
// summary beside the link: the content row minus the marker column, the
// link, the gap before it and the right margin.
func (l composerLayout) signatureSummaryRoom() int {
	return l.innerW - 2 - lipgloss.Width(signatureLink()) - composerLabelGap
}

// signatureLinkShown reports whether the collapsed signature draws its
// link: always without a size, else while the summary keeps at least
// composerMinValueWidth cells beside it.
func (l composerLayout) signatureLinkShown() bool {
	return !l.sized() || l.signatureSummaryRoom() >= composerMinValueWidth
}

// forwardedRows tells, in a row below the signature, that a forward carries
// the original message: matcha adds it below the user's text when sending,
// out of the editor, so this row is where the user sees what goes with it.
// It is empty when the composer is not forwarding.
func (m *Composer) forwardedRows(l composerLayout) composerFrame {
	var fr composerFrame
	if m.forwarded == nil {
		return fr
	}
	subject := forwardedHeaderField(m.forwarded.HeaderText, "Subject")
	if subject == "" {
		subject = t("composer.forwarding_no_subject")
	}
	note := tpl("composer.forwarding_note", map[string]interface{}{
		"subject": subject,
		"from":    forwardedHeaderField(m.forwarded.HeaderText, "From"),
	})
	fr.add(l.fitRow(composerStyles.faint.Render(" ↪ " + note)))
	return fr
}

// forwardedHeaderField returns the value of the "name: value" line in the
// text header of a forwarded message, or "" when it has none.
func forwardedHeaderField(header, name string) string {
	for _, line := range strings.Split(header, "\n") {
		if value, ok := strings.CutPrefix(line, name+": "); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
