package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/fetcher"
)

const (
	// searchBoxMaxWidth caps the floating search box (borders included).
	searchBoxMaxWidth = 72
	// searchMaxResults is the most results the box shows at once; the
	// wheel and the scrollbar reach the others.
	searchMaxResults = 10
	// searchPadX is the blank space between the box's side borders and its
	// text; the results span the whole width between the borders.
	searchPadX = 2
)

// SearchOverlay is the search prompt the inbox draws as a floating panel. It
// is sized to fit inside width × height: lines are cut rather than wrapped
// and the results scroll in the rows available.
type SearchOverlay struct {
	input   textinput.Model
	query   backend.SearchQuery
	results []fetcher.Email
	// rows are the results as list rows, worked out once when they arrive.
	rows    []item
	loading bool
	done    bool
	// pending is the raw query of the search in flight; results for any other
	// query (the input changed meanwhile) are stale and dropped.
	pending string
	width   int
	height  int
	// offset is the first result shown when there are more than fit.
	offset int
	// scroll is the results' scrollbar on the box's right border.
	scroll Scrollbar
	// pointer is where the pointer was last seen, in cells of the area the
	// box floats over.
	pointer pointerPos
	// dateFormat and detailedDates date the results like the inbox's rows.
	dateFormat    string
	detailedDates bool
	// dateWidth is the width of the results' date column, measured over
	// all of them when they arrive so the column keeps its place while
	// they scroll; compactDateWidth is its width in the compact form of
	// narrow rows (see compactRowDates).
	dateWidth, compactDateWidth int
	// laid is the box as last laid out and laidFor what it was laid out
	// for: drawing and every hit test of the pointer reuse it until the
	// area, the search's state or the window of results changes (see
	// layout).
	laid    *searchBox
	laidFor searchLayoutKey
}

// searchLayoutKey is everything the search box's layout depends on: the
// area, what the search is doing, how many results it found and which one
// the window starts at. The results themselves are drawn afresh in every
// frame, so which emails they are does not matter.
type searchLayoutKey struct {
	width, height, results, offset int
	loading, done                  bool
}

func NewSearchOverlay(width, height int) *SearchOverlay {
	ti := textinput.New()
	ti.Placeholder = "from:alice subject:invoice since:2026-01-01"
	ti.Prompt = "/ "
	ti.CharLimit = 256
	ti.Focus()
	ti.SetStyles(ThemedTextInputStyles())
	o := &SearchOverlay{input: ti}
	o.setSize(width, height)
	return o
}

func (o *SearchOverlay) Init() tea.Cmd { return textinput.Blink }

// setSize records the area the box must fit in and sizes the input so a full
// line never wraps (the input draws its prompt plus one cursor cell).
func (o *SearchOverlay) setSize(width, height int) {
	o.width, o.height = width, height
	o.input.SetWidth(max(1, o.innerWidth()-ansi.StringWidth(o.input.Prompt)-1))
}

func (o *SearchOverlay) Update(msg tea.Msg, mailbox MailboxKind, accountID string) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		o.setSize(msg.Width, msg.Height)
		return nil
	case SearchResultsMsg:
		if !o.loading || msg.Query.Raw != o.pending {
			return nil // stale: the query changed after this search started
		}
		// When some accounts could not be searched, finding nothing in the
		// others is no result.
		o.loading, o.done, o.pending = false, msg.Err == nil || len(msg.Emails) > 0, ""
		o.query = msg.Query
		o.results, o.rows, o.offset = msg.Emails, searchRows(msg.Emails), 0
		o.dateWidth, o.compactDateWidth = 0, 0
		for _, it := range o.rows {
			o.dateWidth = max(o.dateWidth, ansi.StringWidth(o.rowDate(it, false)))
			o.compactDateWidth = max(o.compactDateWidth, ansi.StringWidth(o.rowDate(it, true)))
		}
		if msg.Err != nil {
			return func() tea.Msg { return NotifyMsg{Message: msg.Err.Error()} }
		}
		return nil
	case tea.KeyPressMsg:
		if msg.String() == keyEnter {
			if o.loading {
				return nil
			}
			if o.done {
				results := append([]fetcher.Email(nil), o.results...)
				query := o.query
				return func() tea.Msg { return ApplySearchResultsMsg{Query: query, Emails: results} }
			}
			raw := o.input.Value()
			if raw == "" {
				return nil
			}
			o.loading, o.done, o.results, o.rows, o.pending = true, false, nil, nil, raw
			query := backend.ParseSearchQuery(raw)
			return func() tea.Msg { return SearchRequestedMsg{Query: query, Mailbox: mailbox, AccountID: accountID} }
		}
	}

	prev := o.input.Value()
	var cmd tea.Cmd
	o.input, cmd = o.input.Update(msg)
	if o.input.Value() != prev {
		// Results (or a search in flight) belong to the old query: Enter
		// must search again rather than apply them.
		o.loading, o.done, o.results, o.rows, o.pending = false, false, nil, nil, ""
		o.query = backend.SearchQuery{}
	}
	return cmd
}

// searchRows turns search results into list rows.
func searchRows(emails []fetcher.Email) []item {
	rows := make([]item, len(emails))
	for i, email := range emails {
		rows[i] = item{
			title:     email.Subject,
			desc:      email.From,
			uid:       email.UID,
			accountID: email.AccountID,
			date:      email.Date,
			isRead:    email.IsRead,
		}.prepare()
	}
	return rows
}

// boxWidth is the total width of the box (borders included); it never
// exceeds the available width.
func (o *SearchOverlay) boxWidth() int {
	w := searchBoxMaxWidth
	if o.width > 0 {
		w = min(w, o.width)
	}
	return max(1, w)
}

// innerWidth is the width available to the box's text: the input and the
// status lines.
func (o *SearchOverlay) innerWidth() int {
	return max(1, o.rowWidth()-2*o.textMargin())
}

// rowWidth is the width between the box's side borders, which every result
// row takes so that its hover bar reaches the borders, like the list's
// rows.
func (o *SearchOverlay) rowWidth() int {
	_, _, w, _ := Panel{Width: o.boxWidth(), Height: panelMinBorderHeight}.Inner()
	return max(1, w)
}

// textMargin is the blank space before the box's text: searchPadX cells,
// fewer in a box too narrow for them and none in one without borders, as
// a panel pads its content.
func (o *SearchOverlay) textMargin() int {
	p := Panel{Width: o.boxWidth(), Height: panelMinBorderHeight, PadX: searchPadX}
	if !p.Bordered() {
		return 0
	}
	return p.padX()
}

// statusLines are the box's rows under the input: after a blank row, what
// the search is doing or what it found; none before a search.
func (o *SearchOverlay) statusLines(inner int) []string {
	switch {
	case o.loading:
		return []string{"", inboxStyles.accent.Render(inboxBusyGlyph) + " " + inboxStyles.muted.Render(t("inbox.searching"))}
	case o.done:
		summary := tn("inbox.search_summary", len(o.results), map[string]any{"Cancel": cancelKey()})
		lines := []string{""}
		for line := range strings.SplitSeq(wrapBlock(summary, inner), "\n") {
			lines = append(lines, inboxStyles.muted.Render(line))
		}
		return lines
	}
	return nil
}

// searchBox is the search box laid out in its area: the panel (its input
// and result rows left blank, its text set off from the borders by
// textMargin), where it sits and which content rows show the input and the
// results.
type searchBox struct {
	panel Panel
	// x and y are the box's top-left cell in the area, placed the way
	// overlay.Center places it.
	x, y int
	// input is the content row of the input. first is the content row of
	// the first result row, shown the number of result rows and offset the
	// first result they show.
	input, first, shown, offset int
}

// layout is the box laid out for the area and the search as they are now.
// It is laid out again (see arrange) only when something it depends on
// changed, so the frames and the hit tests of every pointer move between
// two changes share one layout.
func (o *SearchOverlay) layout() searchBox {
	key := searchLayoutKey{
		width: o.width, height: o.height, results: len(o.rows), offset: o.offset,
		loading: o.loading, done: o.done,
	}
	if o.laid == nil || o.laidFor != key {
		box := o.arrange()
		o.laid, o.laidFor = &box, key
	}
	return *o.laid
}

// arrange lays the box out to fit the area. A short area first loses the
// blank rows around the input, then result rows; the panel cuts what still
// does not fit from the bottom. It points the scrollbar at the window of
// results.
func (o *SearchOverlay) arrange() searchBox {
	status := o.statusLines(o.innerWidth())
	head := 1 + len(status) // the input, then the status
	shown := min(len(o.rows), searchMaxResults)
	// Blank rows frame the input: one above it, and one below it unless
	// results follow (a divider then separates them).
	blanks, need := 2, 2+2+head
	if shown > 0 {
		blanks, need = 1, 2+1+head+1+shown
	}
	if o.height > 0 && need > o.height {
		blanks = 0
		shown = max(0, min(shown, o.height-2-head-1))
	}

	lines := make([]string, 0, 2+head+1+shown)
	lines = append(lines, make([]string, min(blanks, 1))...)
	box := searchBox{input: len(lines), shown: shown, offset: min(max(0, o.offset), max(0, len(o.rows)-shown))}
	lines = append(lines, "")
	margin := strings.Repeat(" ", o.textMargin())
	for _, line := range status {
		lines = append(lines, margin+line)
	}
	p := Panel{Title: t("inbox.search_title"), Focused: true, Width: o.boxWidth()}
	if shown > 0 {
		p.Dividers = []int{len(lines)}
		lines = append(lines, "")
		box.first = len(lines)
		lines = append(lines, make([]string, shown)...)
		p.Scroll, p.ScrollTop, p.ScrollRows = &o.scroll, box.first, shown
		o.scroll.Total, o.scroll.Visible, o.scroll.Offset = len(o.rows), shown, box.offset
	} else if blanks == 2 {
		lines = append(lines, "")
	}
	p.Lines = lines
	p.Height = len(lines) + 2
	if o.height > 0 {
		p.Height = min(p.Height, o.height)
	}
	box.panel = p
	box.x = max(0, (o.width-p.Width)/2)
	box.y = max(0, (o.height-p.Height)/2)
	return box
}

// View draws the box: its layout with the input and the window of results
// drawn into a copy of its rows, which the layout shares with later frames.
func (o *SearchOverlay) View() string {
	box := o.layout()
	p := box.panel
	p.Lines = slices.Clone(p.Lines)
	p.Lines[box.input] = strings.Repeat(" ", o.textMargin()) + o.input.View()
	if box.shown > 0 {
		_, _, w, _ := p.Inner()
		copy(p.Lines[box.first:], o.renderResults(box, w))
	}
	o.scroll.SetHovered(o.hovered().scrollbar)
	return p.Render()
}

// rowDate is the date a result's row shows: in the compact form on a
// narrow row (see compactRowDates).
func (o *SearchOverlay) rowDate(it item, compact bool) string {
	return formatRowDate(it.date, o.dateFormat, o.detailedDates, compact)
}

// renderResults draws the results the box shows as inbox rows, width cells
// wide, in the date column measured over all the results.
func (o *SearchOverlay) renderResults(box searchBox, width int) []string {
	window := o.rows[box.offset : box.offset+box.shown]
	compact := compactRowDates(width)
	dateWidth := &o.dateWidth
	if compact {
		dateWidth = &o.compactDateWidth
	}
	dates := make([]string, len(window))
	for i, it := range window {
		dates[i] = o.rowDate(it, compact)
		// A relative date can have grown wider since the results came.
		*dateWidth = max(*dateWidth, ansi.StringWidth(dates[i]))
	}
	cols := inboxRowColumns(width, 0, *dateWidth)
	hovered := o.hovered().result
	lines := make([]string, len(window))
	for i, it := range window {
		lines[i] = renderEmailRow(it, dates[i], cols, width, inboxRowState{hovered: box.offset+i == hovered})
	}
	return lines
}

// contains reports whether (x, y), in cells of the area, is on the box.
func (o *SearchOverlay) contains(x, y int) bool {
	box := o.layout()
	return x >= box.x && x < box.x+box.panel.Width && y >= box.y && y < box.y+box.panel.Height
}

// resultAt returns the index of the result drawn at (x, y), in cells of
// the area, or -1.
func (o *SearchOverlay) resultAt(x, y int) int {
	box := o.layout()
	ix, iy, iw, _ := box.panel.Inner()
	col, row := x-box.x-ix, y-box.y-iy-box.first
	if box.shown == 0 || col < 0 || col >= iw || row < 0 || row >= box.shown {
		return -1
	}
	return box.offset + row
}

// onScrollbar reports whether (x, y), in cells of the area, is on the
// results' scrollbar, and which row of its track.
func (o *SearchOverlay) onScrollbar(x, y int) (trackY int, ok bool) {
	box := o.layout()
	if box.shown == 0 {
		return 0, false
	}
	return box.panel.HitScrollbar(x-box.x, y-box.y)
}

// pressScrollbar starts a drag of the results' scrollbar when (x, y) is on
// it (a press on the track jumps there first) and reports whether it was.
func (o *SearchOverlay) pressScrollbar(x, y int) bool {
	trackY, ok := o.onScrollbar(x, y)
	if ok {
		o.setOffset(o.scroll.Press(trackY))
	}
	return ok
}

// drag follows a scrollbar drag to row y of the area.
func (o *SearchOverlay) drag(y int) {
	if !o.scroll.Dragging() {
		return
	}
	box := o.layout()
	top, _ := box.panel.ScrollTrack()
	o.setOffset(o.scroll.Drag(y - box.y - top))
}

// scrollBy scrolls the results by delta rows.
func (o *SearchOverlay) scrollBy(delta int) {
	o.setOffset(o.offset + delta)
}

// setOffset shows the results from offset on, clamped so the rows stay full.
func (o *SearchOverlay) setOffset(offset int) {
	o.offset = min(max(0, offset), max(0, len(o.rows)-o.layout().shown))
}

// searchHover is what the pointer highlights in the box: a result (-1 for
// none) or the scrollbar.
type searchHover struct {
	result    int
	scrollbar bool
}

// hovered is what the pointer is over now.
func (o *SearchOverlay) hovered() searchHover {
	if !o.pointer.inside {
		return searchHover{result: -1}
	}
	_, onBar := o.onScrollbar(o.pointer.x, o.pointer.y)
	return searchHover{result: o.resultAt(o.pointer.x, o.pointer.y), scrollbar: onBar}
}

// hover records the pointer at (x, y), in cells of the area ((-1, -1) when
// it left), and reports whether what the box draws changed. Motion without
// a button also ends a scrollbar drag whose release was lost.
func (o *SearchOverlay) hover(x, y int) bool {
	ended := o.scroll.Release()
	before := o.hovered()
	o.pointer.set(x, y)
	return ended || o.hovered() != before
}

// pointerShape asks for the hand pointer over a result or the scrollbar.
func (o *SearchOverlay) pointerShape() string {
	if h := o.hovered(); h.result >= 0 || h.scrollbar {
		return inboxHandPointer
	}
	return ""
}
