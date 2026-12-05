package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
)

// emailNarrowWidth is the width below which the view gives up its left
// padding column so the body keeps every cell it can.
const emailNarrowWidth = 24

// minBodyRows is the body height the chrome gives way to on small screens.
const minBodyRows = 3

// emailFrame is how a host that draws the view inside a panel frames it.
// The zero value is no frame: the view pads its body and draws its own
// scrollbar.
type emailFrame struct {
	// bar is the column, relative to the view's left edge, of the panel's
	// right border, where the host draws the body's scrollbar (see
	// borderScrollbar); the panel's padding then sets the body off, so the
	// view keeps every column for it. 0 while the view draws its own.
	bar int
	// subjectTitled is set while the panel's title shows the subject,
	// which the header then leaves out.
	subjectTitled bool
}

// setFrame records how the host frames the view. A scrollbar that moved
// to or from the host's border changes the body's columns: the next
// syncLayout wraps the body again, and the pointer is forgotten like on
// any move of the layout (see setSize).
func (m *EmailView) setFrame(f emailFrame) {
	f.bar = max(0, f.bar)
	if f.bar != m.frame.bar {
		m.pointer.clear()
	}
	m.frame = f
}

// bodyLeft is the column the body starts at, and with it the header's and
// the footer's text: one blank column of padding, none on a very narrow
// view or inside a panel, which pads it already.
func (m *EmailView) bodyLeft() int {
	if m.frame.bar > 0 || m.width < emailNarrowWidth {
		return 0
	}
	return 1
}

// bodyWidth is the width of the body: the view's less the padding column
// and the scrollbar column at the right edge (the whole view while the
// host draws the scrollbar), at least one cell.
func (m *EmailView) bodyWidth() int {
	if m.frame.bar > 0 {
		return max(1, m.width)
	}
	return max(1, m.width-m.bodyLeft()-1)
}

// scrollbarColumn is the column of the body's scrollbar, relative to the
// view: its last one, or the host's border while the host draws the
// scrollbar there; -1 when the view is too narrow to spare a column.
func (m *EmailView) scrollbarColumn() int {
	switch {
	case m.frame.bar > 0:
		return m.frame.bar
	case m.width < 2:
		return -1
	}
	return m.bodyLeft() + m.bodyWidth()
}

// chromeWidth is the width the header and the footer are laid out in,
// between the padding columns at either edge; 0 (unlimited) while the
// width is unknown.
func (m *EmailView) chromeWidth() int {
	return max(0, m.width-2*m.bodyLeft())
}

// emailChrome is everything the view draws around the body, laid out for
// one size and state: the header and the invite card as drawn, how many
// rows the attachment block takes and the footer's hints row by row. The
// attachment rows and the footer are painted when the view is drawn (see
// View), since what the pointer is over restyles them; their geometry
// never depends on it.
type emailChrome struct {
	header, calendar []string
	attachmentRows   int
	// compactAttachments is set when the attachment block is collapsed to
	// the single row of the attachment under the cursor.
	compactAttachments bool
	footer             []emailHintLine
}

// height is the number of rows the chrome takes from the view.
func (c *emailChrome) height() int {
	return len(c.header) + len(c.calendar) + c.attachmentRows + len(c.footer)
}

// bodyTop is the row, relative to the view, where the body starts.
func (c *emailChrome) bodyTop() int {
	return len(c.header) + len(c.calendar)
}

// attachmentsTop is the row, relative to the view, of the first attachment
// under a body bodyRows tall (under the block's rule unless the block is
// compact).
func (c *emailChrome) attachmentsTop(bodyRows int) int {
	top := c.bodyTop() + bodyRows
	if !c.compactAttachments {
		top++
	}
	return top
}

// footerTop is the row, relative to the view, of the footer's first row
// under a body bodyRows tall.
func (c *emailChrome) footerTop(bodyRows int) int {
	return c.bodyTop() + bodyRows + c.attachmentRows
}

// emailLayoutKey is everything the chrome's layout depends on: the view's
// size, the minute (the header says how long ago the email came), the
// styles (rebuilt with the tokens), the language the header is written
// in, the keys named by the invite card and the footer, the date layout,
// the host's frame and what the footer's hints are made of. The key is
// cheap to build, unlike the hints, which hit-testing the pointer would
// otherwise build on every move.
type emailLayoutKey struct {
	width, height int
	minute        int64
	styleGen      int
	lang          string
	global        config.GlobalKeys
	email         config.EmailKeys
	dateLayout    string
	frame         emailFrame
	hints         emailHintKey
}

// emailChromeCache keeps the chrome laid out for a key. The view asks for
// its geometry many times a frame (to draw, to place images, to hit-test
// the pointer), so it is laid out again only when the key changed.
type emailChromeCache struct {
	valid  bool
	key    emailLayoutKey
	chrome emailChrome
}

// layoutKey is the key of the chrome for the current size and state.
func (m *EmailView) layoutKey() emailLayoutKey {
	return emailLayoutKey{
		width:      m.width,
		height:     m.height,
		minute:     time.Now().Unix() / 60,
		styleGen:   emailViewStyleGen,
		lang:       i18n.GetManager().GetLanguage(),
		global:     config.Keybinds.Global,
		email:      config.Keybinds.Email,
		dateLayout: m.dateLayout,
		frame:      m.frame,
		hints:      m.hintKey(),
	}
}

// chrome returns the chrome laid out for the current size and state.
// When the view is too short for all of it, parts are compacted one step
// at a time (one-row footer, one-row subject, one-row header, one
// attachment row, no invite card) so the body keeps some room.
func (m *EmailView) chrome() *emailChrome {
	key := m.layoutKey()
	if cache := &m.chromeCache; !cache.valid || cache.key != key {
		*cache = emailChromeCache{valid: true, key: key, chrome: m.layoutChrome(m.helpHints())}
	}
	return &m.chromeCache.chrome
}

// layoutChrome lays the chrome out with the footer's hints, compacting it
// step by step until it leaves the body its share of the height.
func (m *EmailView) layoutChrome(hints []keyHint) emailChrome {
	width := m.chromeWidth()
	c := emailChrome{
		header:         m.headerRows(emailSubjectLines),
		calendar:       m.calendarRows(),
		attachmentRows: m.attachmentRows(false),
		footer:         m.footerLayout(hints, width, false),
	}
	steps := []func(){
		func() { c.footer = m.footerLayout(hints, width, true) },
		func() { c.header = m.headerRows(1) },
		func() { c.header = m.headerRows(0) },
		func() {
			c.attachmentRows = m.attachmentRows(true)
			c.compactAttachments = c.attachmentRows > 0
		},
		func() { c.calendar = nil },
	}
	budget := m.height - min(minBodyRows, max(1, m.height/3))
	for _, step := range steps {
		if c.height() <= budget {
			break
		}
		step()
	}
	return c
}

// chromeHeight is the number of rows used by everything but the body.
func (m *EmailView) chromeHeight() int {
	return m.chrome().height()
}

// bodyTop is the row, relative to the view, where the body viewport starts.
func (m *EmailView) bodyTop() int {
	return m.chrome().bodyTop()
}

// View draws the email: the header, the invite card, the body with its
// scrollbar, the attachments and the key-hint footer, at exactly the
// view's size once it is known. The layout is brought up to date first
// (state set from outside, such as a reply split making the view
// read-only, changes the footer) and what the pointer is over is resolved
// from it, so the highlight follows content that moved under a resting
// pointer.
func (m *EmailView) View() tea.View {
	m.syncLayout()
	m.resolveHover()
	c := m.chrome()
	rows := make([]string, 0, max(0, m.height))
	rows = append(rows, c.header...)
	rows = append(rows, c.calendar...)
	rows = append(rows, m.bodyRows()...)
	rows = append(rows, m.paintAttachments(c.compactAttachments)...)
	rows = append(rows, m.footerRows(c.footer)...)
	content := strings.Join(rows, "\n")
	if m.width > 0 && m.height > 0 {
		content = fitBox(content, m.width, m.height)
	}
	return tea.NewView(content)
}

// bodyRows draws the body's rows: the padding column, the viewport's line
// and the scrollbar's cell. The viewport's lines are passed on untouched:
// in tmux, Kitty images are text whose colors carry the image's id.
func (m *EmailView) bodyRows() []string {
	rows := strings.Split(m.viewport.View(), "\n")
	pad := strings.Repeat(" ", m.bodyLeft())
	bar := m.scrollbarCells(len(rows))
	for i, row := range rows {
		rows[i] = pad + row + bar[i]
	}
	return rows
}

// syncScrollbar gives the scrollbar the viewport's numbers: its track runs
// along the body's rows.
func (m *EmailView) syncScrollbar() {
	m.scroll.Total = m.viewport.TotalLineCount()
	m.scroll.Visible = m.viewport.Height()
	m.scroll.Offset = m.viewport.YOffset()
	m.scroll.Height = m.viewport.Height()
}

// scrollbarShown reports whether the scrollbar is drawn: there is a column
// for it and the body is longer than its rows.
func (m *EmailView) scrollbarShown() bool {
	m.syncScrollbar()
	return m.scrollbarColumn() >= 0 && m.scroll.Needed()
}

// scrollbarCells returns the scrollbar cell that ends each of the n body
// rows: the track and the thumb while the body scrolls, a blank column
// while it fits, nothing when the view has no column for it (it is too
// narrow, or the host draws the scrollbar on its border).
func (m *EmailView) scrollbarCells(n int) []string {
	cells := make([]string, n)
	if m.frame.bar > 0 || m.scrollbarColumn() < 0 {
		return cells
	}
	var drawn []string
	if m.scrollbarShown() {
		drawn = m.scroll.Render()
	}
	for i := range cells {
		cells[i] = " "
		if i < len(drawn) {
			cells[i] = drawn[i]
		}
	}
	return cells
}

// borderScrollbar returns the body's scrollbar, its numbers brought up to
// date, and the rows of the view it spans, for the host to draw on its
// panel's border (Panel.Scroll, ScrollTop and ScrollRows); nil while the
// view draws its own.
func (m *EmailView) borderScrollbar() (bar *Scrollbar, top, rows int) {
	if m.frame.bar <= 0 {
		return nil, 0, 0
	}
	m.syncScrollbar()
	return &m.scroll, m.bodyTop(), m.viewport.Height()
}
