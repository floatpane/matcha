package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	calendar "github.com/floatpane/go-icalendar"
	"github.com/floatpane/matcha/config"
)

// Glyphs of the email reader. Glyphs need no translation, so the header's
// badges lead with them and the attachment count is drawn with one.
const (
	emailArrowGlyph      = "→"
	emailAttachmentGlyph = "📎"
	emailEncryptedGlyph  = "🔒"
	emailVerifiedGlyph   = "✅"
	emailUntrustedGlyph  = "❌"
	emailUnverifiedGlyph = "⚠"
	emailPatchGlyph      = "📮"
	emailInviteGlyph     = "📅"
	emailRuleGlyph       = "─"
)

// emailDateLayout is how the header writes the date an email was sent
// when the user picked no layout (see SetDateFormat).
const emailDateLayout = "Jan 02, 2006 15:04"

// emailBadgeGap separates the parts of the header's date line: the date
// and every badge drawn in full.
const emailBadgeGap = "   "

// emailSubjectLines is how many rows a long subject wraps to at most.
const emailSubjectLines = 2

// Limits of the meeting invite card.
const (
	// emailInviteMaxWidth is the widest the card gets.
	emailInviteMaxWidth = 80
	// emailInviteDescLines is how many rows the event's description gets.
	emailInviteDescLines = 3
)

// headerRows renders the header: the subject on at most subjectLines rows
// (none while the host's panel shows it in its title), the sender and the
// recipients, the date with the badges, and a rule. With subjectLines 0 it
// is the compact one-row form "Subject — Sender". Every row starts at the
// body's left edge.
func (m *EmailView) headerRows(subjectLines int) []string {
	width := m.chromeWidth()
	pad := strings.Repeat(" ", m.bodyLeft())
	if subjectLines <= 0 {
		return []string{pad + m.compactHeader(width)}
	}
	rows := make([]string, 0, subjectLines+3)
	if !m.frame.subjectTitled {
		for _, line := range m.subjectLines(subjectLines, width) {
			rows = append(rows, pad+line)
		}
	}
	if line := m.addressLine(width); line != "" {
		rows = append(rows, pad+line)
	}
	if line := m.dateLine(width); line != "" {
		rows = append(rows, pad+line)
	}
	return append(rows, pad+m.rule(width))
}

// subject is the email's subject on one line, or a note that it has none.
func (m *EmailView) subject() string {
	if s := strings.TrimSpace(normalizeInboxRowText(m.email.Subject)); s != "" {
		return s
	}
	return t("email_view.no_subject")
}

// subjectLines wraps the subject to width, cutting it with an ellipsis
// after maxLines rows.
func (m *EmailView) subjectLines(maxLines, width int) []string {
	lines := strings.Split(lipgloss.Wrap(m.subject(), width, ""), "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		last := strings.TrimRight(lines[maxLines-1], " ")
		lines[maxLines-1] = ansi.Truncate(last, max(0, width-1), "") + hintEllipsis
	}
	for i, line := range lines {
		lines[i] = emailViewStyles.subject.Render(ansi.Truncate(line, width, hintEllipsis))
	}
	return lines
}

// compactHeader is the header in one row: the glyphs of the signature and
// encryption badges, which a failed check must never lose, then the
// subject (unless the host's panel shows it) and who sent it.
func (m *EmailView) compactHeader(width int) string {
	st := emailViewStyles
	var parts []string
	for _, b := range m.badges() {
		if b.status {
			parts = append(parts, b.short)
		}
	}
	line := ""
	if !m.frame.subjectTitled {
		line = st.subject.Render(m.subject())
	}
	if name, addr := splitAddress(m.email.From); name != "" || addr != "" {
		if line != "" {
			line += st.faint.Render(" — ")
		}
		line += st.address.Render(firstNonEmpty(name, addr))
	}
	if line != "" {
		parts = append(parts, line)
	}
	return ansi.Truncate(strings.Join(parts, " "), width, hintEllipsis)
}

// addressLine is "Sender <address>  →  recipients": the sender's name in
// bold and the addresses muted; a sender without a name shows the address
// in bold. It is empty when the email names neither.
func (m *EmailView) addressLine(width int) string {
	st := emailViewStyles
	var b strings.Builder
	switch name, addr := splitAddress(m.email.From); {
	case name != "" && addr != "":
		b.WriteString(st.sender.Render(name))
		b.WriteString(" ")
		b.WriteString(st.address.Render("<" + addr + ">"))
	case name != "" || addr != "":
		b.WriteString(st.sender.Render(firstNonEmpty(name, addr)))
	}
	if to := recipientsLabel(m.email.To); to != "" {
		if b.Len() > 0 {
			b.WriteString(st.faint.Render("  " + emailArrowGlyph + "  "))
		}
		b.WriteString(st.address.Render(to))
	}
	return ansi.Truncate(b.String(), width, hintEllipsis)
}

// dateLine is the date the email was sent, absolute and relative, then its
// badges. Short of room it keeps the badges in sight, since a failed
// signature check must not go unseen: the relative date goes first, then
// the badges move ahead of the date (which is cut instead), then they
// shrink to their glyphs. It is empty for an email without a date or
// badges.
func (m *EmailView) dateLine(width int) string {
	date, dated := m.headerDates()
	badges := m.badges()
	full := badgeRow(badges, false)
	if line := joinNonEmpty(emailBadgeGap, dated, full); width <= 0 || ansi.StringWidth(line) <= width {
		return line
	}
	if line := joinNonEmpty(emailBadgeGap, date, full); ansi.StringWidth(line) <= width {
		return line
	}
	if ansi.StringWidth(full) > width {
		full = badgeRow(badges, true)
	}
	return ansi.Truncate(joinNonEmpty(emailBadgeGap, full, date), width, hintEllipsis)
}

// headerDates returns the date the email was sent, alone and followed by
// how long ago that was, drawn faint; both are empty without a date.
func (m *EmailView) headerDates() (date, dated string) {
	if m.email.Date.IsZero() {
		return "", ""
	}
	now := time.Now()
	date = formatAbsoluteDate(m.email.Date, firstNonEmpty(m.dateLayout, emailDateLayout), now)
	dated = date
	if ago := emailRelativeDate(m.email.Date, now); ago != "" {
		dated += " · " + ago
	}
	faint := emailViewStyles.faint
	return faint.Render(date), faint.Render(dated)
}

// emailBadge is one of the header's status marks, drawn in full ("✅ PGP
// verified") or, short of room, as its glyph alone. The signature and
// encryption marks are status marks, which the one-row header keeps.
type emailBadge struct {
	full, short string
	status      bool
}

// badges are the header's status marks: how the email was signed or
// encrypted (in the accent when it checks out, red when it does not),
// whether it is a git patch, and how many attachments it has.
func (m *EmailView) badges() []emailBadge {
	st := emailViewStyles
	var out []emailBadge
	mark := func(style lipgloss.Style, glyph, label string, status bool) {
		out = append(out, emailBadge{full: style.Render(glyph + " " + label), short: style.Render(glyph), status: status})
	}
	switch {
	case m.isEncrypted:
		mark(st.good, emailEncryptedGlyph, "S/MIME "+t("email_view.encrypted"), true)
	case m.isSMIME && m.smimeTrusted:
		mark(st.good, emailVerifiedGlyph, "S/MIME "+t("email_view.verified"), true)
	case m.isSMIME:
		mark(st.bad, emailUntrustedGlyph, "S/MIME "+t("email_view.untrusted"), true)
	}
	switch {
	case m.isPGPEncrypted:
		mark(st.good, emailEncryptedGlyph, "PGP "+t("email_view.encrypted"), true)
	case m.isPGP && m.pgpTrusted:
		mark(st.good, emailVerifiedGlyph, "PGP "+t("email_view.verified"), true)
	case m.isPGP:
		mark(st.bad, emailUnverifiedGlyph, "PGP "+t("email_view.unverified"), true)
	}
	if m.isPatch {
		mark(st.patch, emailPatchGlyph, t("email_view.patch"), false)
	}
	if n := len(m.email.Attachments); n > 0 {
		count := st.faint.Render(emailAttachmentGlyph + " " + strconv.Itoa(n))
		out = append(out, emailBadge{full: count, short: count})
	}
	return out
}

// badgeRow draws the badges in a row: in full, set apart like the date
// line's parts, or as their glyphs one space apart.
func badgeRow(badges []emailBadge, short bool) string {
	parts := make([]string, len(badges))
	for i, b := range badges {
		parts[i] = b.full
		if short {
			parts[i] = b.short
		}
	}
	if short {
		return strings.Join(parts, " ")
	}
	return strings.Join(parts, emailBadgeGap)
}

// joinNonEmpty joins the parts that are not empty with sep.
func joinNonEmpty(sep string, parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// rule is a horizontal rule width cells long in the border color.
func (m *EmailView) rule(width int) string {
	return emailViewStyles.rule.Render(strings.Repeat(emailRuleGlyph, max(0, width)))
}

// emailRelativeDate says how long before now ts was, in the words the inbox
// uses for recent mail ("2 hours ago"), going on to weeks, months and
// years. It is empty for a date in the future (a sender's clock running
// fast), which the absolute date already shows.
func emailRelativeDate(ts, now time.Time) string {
	d := now.Sub(ts)
	days := int(d.Hours() / 24)
	switch {
	case d < -time.Minute:
		return ""
	case d < time.Minute:
		return t("time.just_now")
	case d < time.Hour:
		return relativeCount("time.minute_ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return relativeCount("time.hour_ago", int(d.Hours()))
	case days < 7:
		return relativeCount("time.day_ago", days)
	case days < 30:
		return relativeCount("time.week_ago", days/7)
	case days < 365:
		return relativeCount("time.month_ago", days/30)
	default:
		return relativeCount("time.year_ago", days/365)
	}
}

// relativeCount translates one of the time.*_ago messages for n.
func relativeCount(key string, n int) string {
	return tn(key, n, map[string]any{keyCount: n})
}

// splitAddress splits "Name <address>" into its name (without quotes) and
// address; a bare address has no name.
func splitAddress(s string) (name, addr string) {
	s = strings.TrimSpace(normalizeInboxRowText(s))
	open := strings.LastIndex(s, "<")
	if open < 0 || !strings.HasSuffix(s, ">") {
		return "", s
	}
	name = strings.Trim(strings.TrimSpace(s[:open]), `"'`)
	return strings.TrimSpace(name), strings.TrimSpace(s[open+1 : len(s)-1])
}

// recipientsLabel lists recipients by name, or by address for those
// without one.
func recipientsLabel(recipients []string) string {
	labels := make([]string, 0, len(recipients))
	for _, r := range recipients {
		name, addr := splitAddress(r)
		if label := firstNonEmpty(name, addr); label != "" {
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, ", ")
}

// calendarRows renders the meeting invite card, followed by a blank row
// that sets it apart from the body; none without an invite.
func (m *EmailView) calendarRows() []string {
	if !m.hasCalendarInvite || m.calendarEvent == nil {
		return nil
	}
	pad := strings.Repeat(" ", m.bodyLeft())
	rows := strings.Split(renderCalendarInvite(m.calendarEvent, m.chromeWidth()), "\n")
	for i, row := range rows {
		rows[i] = pad + row
	}
	return append(rows, "")
}

// renderCalendarInvite renders a meeting invite as a card no wider than
// width (unlimited when 0): a rounded panel in the accent color, titled in
// its border, listing the event and the keys that answer it.
func renderCalendarInvite(event *calendar.Event, width int) string {
	if event == nil {
		return ""
	}
	cardWidth := emailInviteMaxWidth
	if width > 0 {
		cardWidth = min(width, emailInviteMaxWidth)
	}
	card := Panel{Title: emailInviteGlyph + " Meeting Invite", Width: cardWidth, Height: panelMinBorderHeight, PadX: 1, Focused: true}
	_, _, innerWidth, _ := card.Inner()
	card.Lines = calendarInviteLines(event, innerWidth)
	card.Height = len(card.Lines) + 2
	if !card.Bordered() {
		card.Height = len(card.Lines) + card.titleRows()
	}
	return card.Render()
}

// calendarInviteLines are the rows of the invite card: the event, a few
// rows of its description, and the keys that answer it. Line breaks inside
// the event's fields become spaces, so every field keeps to its row.
func calendarInviteLines(event *calendar.Event, width int) []string {
	lines := []string{
		"Title:    " + normalizeInboxRowText(event.Summary),
		"When:     " + formatEventTime(event.Start, event.End),
	}
	if event.Location != "" {
		lines = append(lines, "Where:    "+normalizeInboxRowText(event.Location))
	}
	lines = append(lines, normalizeInboxRowText(fmt.Sprintf("Organizer: %s", event.Organizer)))
	if event.Description != "" {
		text := truncateString(normalizeInboxRowText(event.Description), 100)
		desc := strings.Split(lipgloss.Wrap(text, max(1, width), ""), "\n")
		lines = append(lines, "")
		lines = append(lines, desc[:min(len(desc), emailInviteDescLines)]...)
	}
	kb := config.Keybinds
	rsvp := fmt.Sprintf("Press %s:Accept  %s:Decline  %s:Tentative",
		kbKey(kb.Email.RsvpAccept, "1"), kbKey(kb.Email.RsvpDecline, "2"), kbKey(kb.Email.RsvpTentative, "3"))
	return append(lines, "", emailViewStyles.rsvp.Render(rsvp))
}
