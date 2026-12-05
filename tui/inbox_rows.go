package tui

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Row layout of the email list, in cells.
const (
	// inboxRowLead is the cells before the sender: the cursor marker, the
	// unread or visual mark, and a space.
	inboxRowLead = 3
	// inboxRowTrail is the blank cell after the last column, which keeps
	// the date off the panel's right border and its scrollbar.
	inboxRowTrail = 1
	// inboxColumnGap separates two columns.
	inboxColumnGap = 2
	// inboxMinSenderCells and inboxMaxSenderCells bound the sender column,
	// which takes a quarter of the row.
	inboxMinSenderCells = 10
	inboxMaxSenderCells = 24
	// inboxMinSubjectCells is the subject room below which the other
	// columns give way: the account first, then the sender narrows. The
	// date gives way before them, as soon as the subject would be narrower
	// than it.
	inboxMinSubjectCells = 8
	// inboxCompactDateRow is the row width below which rows write dates
	// in the compact form ("6h" for "6 hours ago", "27/11" for
	// "27/11/2026 14:30"), so a narrow row keeps its room for the subject.
	inboxCompactDateRow = 72
)

// compactRowDates reports whether rows width cells wide write dates in the
// compact form (see formatRowDate). Every list of email rows asks it with
// the width it draws them at, and measures its date column in the form it
// answers.
func compactRowDates(width int) bool {
	return width < inboxCompactDateRow
}

// Marks drawn in a row's second cell.
const (
	inboxUnreadGlyph = "●"
	inboxVisualGlyph = "✓"
)

// Glyphs leading the subject of a collapsed thread and of the row that
// closes an expanded one.
const (
	inboxThreadGlyph      = "▸ "
	inboxCloseThreadGlyph = "▴ "
)

// inboxGap is the blank run between two columns.
var inboxGap = strings.Repeat(" ", inboxColumnGap)

// inboxRowState is how a row is drawn.
type inboxRowState struct {
	// cursor marks the list's selected row, visual a row picked in visual
	// mode and hovered the row under the pointer.
	cursor, visual, hovered bool
}

// inboxColumns are the widths of a row's columns. The rows on screen share
// them so the columns line up; a zero account or date width leaves that
// column out.
type inboxColumns struct {
	sender, account, subject, date int
}

// inboxRowColumns lays out rows width cells wide whose widest account label
// and date are accountWidth and dateWidth cells. The sender column takes a
// quarter of the row within fixed bounds and the subject the rest, up to the
// row's blank last cell. On a narrow row the date column goes first, once
// the subject would be narrower than the date; then, when the subject would
// get too little room, the account column goes, and then the sender column
// shrinks to share the room.
func inboxRowColumns(width, accountWidth, dateWidth int) inboxColumns {
	room := max(0, width-inboxRowLead-inboxRowTrail)
	cols := inboxColumns{
		sender:  min(max(width/4, inboxMinSenderCells), inboxMaxSenderCells),
		account: max(0, accountWidth),
		date:    max(0, dateWidth),
	}
	if cols.subjectRoom(room) < max(inboxMinSubjectCells, cols.date) {
		cols.date = 0
	}
	if cols.subjectRoom(room) < inboxMinSubjectCells {
		cols.account = 0
	}
	if cols.subjectRoom(room) < inboxMinSubjectCells {
		cols.sender = max(0, min(cols.sender, (room-inboxColumnGap)/2))
	}
	cols.subject = max(0, cols.subjectRoom(room))
	return cols
}

// subjectRoom is what room cells leave the subject once the other columns
// and the gaps between them are taken.
func (c inboxColumns) subjectRoom(room int) int {
	room -= c.sender + inboxColumnGap
	if c.account > 0 {
		room -= c.account + inboxColumnGap
	}
	if c.date > 0 {
		room -= c.date + inboxColumnGap
	}
	return room
}

// renderEmailRow draws one email row at exactly width cells:
//
//	▌● Sender      account    Subject…              Date
//
// The first cell marks the cursor, the second an unread email (●) or a row
// picked in visual mode (✓). Unread rows are bold, read ones muted. date is
// the row's formatted date, drawn right-aligned before the row's blank last
// cell when cols has room for it.
func renderEmailRow(it item, date string, cols inboxColumns, width int, state inboxRowState) string {
	if width <= 0 {
		return ""
	}
	text, dateStyle := inboxStyles.read, inboxStyles.readDate
	if !it.isRead {
		text, dateStyle = inboxStyles.unread, inboxStyles.unreadDate
	}
	sender, subject := it.display()

	var b strings.Builder
	b.WriteString(selectionMarker(state.cursor))
	b.WriteString(rowMark(it, state.visual))
	b.WriteByte(' ')
	b.WriteString(text.Render(inboxPad(sender, cols.sender)))
	if cols.account > 0 {
		b.WriteString(inboxGap)
		b.WriteString(inboxStyles.account.Render(inboxPad(it.accountLabel(), cols.account)))
	}
	b.WriteString(inboxGap)
	subject = inboxFit(subject, cols.subject)
	b.WriteString(text.Render(subject))
	if cols.date > 0 && date != "" {
		gap := cols.subject - ansi.StringWidth(subject) + inboxColumnGap + cols.date - ansi.StringWidth(date)
		b.WriteString(strings.Repeat(" ", max(0, gap)))
		b.WriteString(dateStyle.Render(date))
	}
	return paintRow(b.String(), width, state.cursor || state.visual, state.hovered)
}

// rowMark is a row's second cell: ✓ on a row picked in visual mode, ● on an
// unread email, blank otherwise.
func rowMark(it item, visual bool) string {
	switch {
	case visual:
		return inboxStyles.visualMark
	case !it.isRead:
		return inboxStyles.unreadMark
	default:
		return " "
	}
}

// inboxFit shortens s to at most width cells, ending in an ellipsis when it
// had to be cut.
func inboxFit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// inboxPad is inboxFit padded with spaces to exactly width cells.
func inboxPad(s string, width int) string {
	s = inboxFit(s, width)
	if pad := width - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// prepare works out the texts the item's row shows once, when the list is
// built, instead of for every row of every frame (see display).
func (i item) prepare() item {
	i.sender, i.subject = inboxSenderText(i), inboxSubjectText(i)
	if i.accountEmail != "" {
		i.accountTag = truncateEmail(i.accountEmail)
	}
	i.prepared = true
	return i
}

// display returns the sender and subject the item's row shows: the texts
// prepare stored, or for an item built without them, the texts worked out
// now.
func (i item) display() (sender, subject string) {
	if i.prepared {
		return i.sender, i.subject
	}
	return inboxSenderText(i), inboxSubjectText(i)
}

// accountLabel is the account the item's row names in the ALL tab: the
// shortened address of the account the email was sent to.
func (i item) accountLabel() string {
	if i.prepared || i.accountEmail == "" {
		return i.accountTag
	}
	return truncateEmail(i.accountEmail)
}

// inboxSenderText is the sender a row shows: the display name of the From
// header, or its address's local part, on one line.
func inboxSenderText(i item) string {
	// Normalize before parsing so a tab or newline still separates "Name <email>".
	return parseSenderName(normalizeInboxRowText(i.desc))
}

// inboxSubjectText is the subject a row shows, on one line, with the thread
// decorations: ▸ and the email count on a collapsed thread, ▴ on the row
// that closes an expanded one and an indented ↳ on its emails. The item's
// title, which the filter matches, is left as it is.
func inboxSubjectText(i item) string {
	subject := i.title
	switch {
	case i.threadHeader:
		subject = inboxCloseThreadGlyph + tpl("inbox.close_thread", map[string]interface{}{keyCount: i.threadCount})
	case i.threadRoot && i.threadCount > 1:
		subject = inboxThreadGlyph + fmt.Sprintf("%s (%d)", subject, i.threadCount)
	case i.threadChild:
		subject = strings.Repeat("  ", i.threadDepth) + "↳ " + subject
	}
	return normalizeInboxRowText(subject)
}

// itemDelegate draws list items for the bubbles list model. The inbox draws
// its window of rows itself (see Inbox.renderRows), with columns measured
// across the rows on screen; the delegate sizes a row's columns to the row
// alone.
type itemDelegate struct {
	inbox *Inbox
}

func (d itemDelegate) Height() int                               { return 1 }
func (d itemDelegate) Spacing() int                              { return 0 }
func (d itemDelegate) Update(msg tea.Msg, m *list.Model) tea.Cmd { return nil }

// Render draws the item at index as one row exactly as wide as the list.
func (d itemDelegate) Render(w io.Writer, m list.Model, index int, listItem list.Item) {
	it, ok := listItem.(item)
	width := m.Width()
	if !ok || width <= 0 {
		return
	}
	state := inboxRowState{cursor: index == m.Index()}
	compact := compactRowDates(width)
	date := formatRowDate(it.date, "", false, compact)
	if d.inbox != nil {
		state.visual = d.inbox.isPicked(it)
		date = d.inbox.rowDate(it, compact)
	}
	cols := inboxRowColumns(width, ansi.StringWidth(it.accountLabel()), ansi.StringWidth(date))
	fmt.Fprint(w, renderEmailRow(it, date, cols, width, state)) //nolint:errcheck
}
