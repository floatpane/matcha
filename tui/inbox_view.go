package tui

import (
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/floatpane/bubble-overlay"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/i18n"
)

// Glyphs of the mail screen. Glyphs need no translation, so the list's
// counts are drawn with them instead of words.
const (
	// inboxMailGlyph leads the email count and the empty state.
	inboxMailGlyph = "\U000F01EE"
	// inboxFilterGlyph prompts the list filter and leads an applied one.
	inboxFilterGlyph = ""
	// inboxSearchGlyph leads the query of an applied search in the title.
	inboxSearchGlyph = ""
	// inboxBusyGlyph marks loading and refreshing.
	inboxBusyGlyph = "⟳"
)

// inboxHandPointer is the pointer shape the mail screen asks for over what
// a click acts on.
const inboxHandPointer = "pointer"

// Scrolling of the email list, in rows.
const (
	// inboxScrolloff is how many rows the window keeps between the cursor
	// and the edge it moves toward, so the next emails stay in sight.
	inboxScrolloff = 2
	// inboxWheelRows is how far one notch of the wheel scrolls.
	inboxWheelRows = 3
	// inboxTabMinLabel is the narrowest a tab label is cut to when the
	// tabs do not fit the width.
	inboxTabMinLabel = 6
)

// inboxCount writes n the way the active language writes numbers.
func inboxCount(n int) string {
	return i18n.GetManager().GetNumberFormatter().FormatInt(n)
}

// folderDisplayName is how a folder is named on screen: without the Gmail
// prefix, and with the INBOX every server has named in the user's language.
func folderDisplayName(name string) string {
	name = strings.TrimPrefix(name, "[Gmail]/")
	name = strings.TrimPrefix(name, "[Google Mail]/")
	if strings.EqualFold(name, keyINBOX) {
		return t("inbox.title")
	}
	return name
}

// tabRows is the number of rows the account tabs take: one when there are
// several accounts and the header is shown.
func (m *Inbox) tabRows() int {
	if len(m.tabs) > 1 && isUIVisible("header") {
		return 1
	}
	return 0
}

// footerRows is the number of rows the key-hint footer takes: none when a
// plugin hides the status bar, or when a FolderInbox draws the footer
// across the whole screen instead.
func (m *Inbox) footerRows() int {
	if !m.embedded && isUIVisible("status_bar") {
		return 1
	}
	return 0
}

// listFrame is the list panel's place, below the tabs and above the
// footer, without its labels.
func (m *Inbox) listFrame() Panel {
	return Panel{
		Width:   max(0, m.width),
		Height:  max(0, m.height-m.tabRows()-m.footerRows()),
		Focused: m.focused,
		Scroll:  &m.scroll,
	}
}

// listPanel is the list panel as it is drawn now, with the folder's name
// and counts in its top border and the cursor's position in its bottom
// border. It also points the scrollbar at the window, so drawing and
// hit-testing agree.
func (m *Inbox) listPanel() Panel {
	total := len(m.list.VisibleItems())
	p := m.listFrame()
	switch {
	case isUIVisible("header"):
		p.Title, p.Info = m.listTitle(), m.listInfo()
	case m.list.FilterState() == list.Filtering:
		// The filter being typed is drawn nowhere else, so it shows even
		// when a plugin hides the header.
		p.Title = m.list.FilterInput.View()
	}
	if isUIVisible("status_bar") && total > 0 {
		p.Footer = inboxCount(m.list.Index()+1) + "/" + inboxCount(total)
	}
	_, _, _, rows := p.Inner()
	m.scroll.Total, m.scroll.Visible, m.scroll.Offset = total, max(0, rows), m.offset
	return p
}

// listTitle names what the list shows: the filter being typed, the query of
// an applied search, or the folder.
func (m *Inbox) listTitle() string {
	switch {
	case m.list.FilterState() == list.Filtering:
		return m.list.FilterInput.View()
	case m.searchActive:
		return inboxSearchGlyph + " " + m.searchQuery
	}
	return m.getBaseTitle()
}

// listInfo sums the list up at the right end of the panel's top border,
// with glyphs and numbers rather than words: the emails listed, the unread
// ones, an applied filter, threading and the emails picked in visual mode.
func (m *Inbox) listInfo() string {
	parts := []string{inboxMailGlyph + " " + inboxCount(m.totalEmailCount)}
	if m.unreadCount > 0 {
		parts = append(parts, inboxUnreadGlyph+" "+inboxCount(m.unreadCount))
	}
	if m.list.FilterState() == list.FilterApplied {
		parts = append(parts, inboxFilterGlyph+" "+m.list.FilterValue())
	}
	if m.isThreaded() {
		parts = append(parts, t("inbox.threaded"))
	}
	if m.unreadOnly {
		if m.unreadFillPages >= maxUnreadFillPages && !m.allAccountsExhausted() {
			parts = append(parts, t("inbox.unread_only_partial"))
		} else {
			parts = append(parts, t("inbox.unread_only"))
		}
	}
	if m.visualMode {
		parts = append(parts, inboxVisualGlyph+" "+inboxCount(len(m.selectedUIDs)))
	}
	return strings.Join(parts, "  ")
}

// visibleRows is the number of email rows the list panel has room for.
func (m *Inbox) visibleRows() int {
	_, _, _, h := m.listPanel().Inner()
	return max(0, h)
}

// sizeList fits the list model to the panel. A page of the list is the
// rows on screen, so the list's own paging moves by a screenful, and the
// filter input fills the title's room in the top border ("╭─ " and " ─╮"
// around it), drawn as its prompt, its text and one cell of cursor.
func (m *Inbox) sizeList() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	p := m.listPanel()
	_, _, w, rows := p.Inner()
	m.list.SetSize(max(1, w), max(1, rows))
	prompt := ansi.StringWidth(m.list.FilterInput.Prompt)
	m.list.FilterInput.SetWidth(max(1, p.Width-6-prompt-1))
	m.clampOffset()
}

// followLayout sizes the list model again when its panel changed without a
// resize of the inbox: a plugin showed or hid the header or the footer, or
// the filter being typed took the title row of a borderless panel. On the
// frames without such a change it only compares two sizes.
func (m *Inbox) followLayout() {
	p := m.listFrame()
	if !p.Bordered() {
		// Only a borderless panel's rows depend on its labels: its title
		// takes a row.
		p = m.listPanel()
	}
	_, _, w, rows := p.Inner()
	if m.list.Width() != max(1, w) || m.list.Height() != max(1, rows) {
		m.sizeList()
		m.followCursor(m.list.Index())
	}
}

// clampOffset keeps the window inside the list: no blank rows below the
// last email while emails are hidden above the window.
func (m *Inbox) clampOffset() {
	m.offset = min(max(0, m.offset), max(0, len(m.list.VisibleItems())-m.visibleRows()))
}

// scrollMargin is the scrolloff a window of the given number of rows can
// afford: less than inboxScrolloff when it is too short to keep that many
// rows on both sides of the cursor.
func scrollMargin(rows int) int {
	return max(0, min(inboxScrolloff, (rows-1)/2))
}

// followCursor scrolls the window after the cursor moved from index from.
// Like Vim's scrolloff, it keeps a margin of rows between the cursor and
// the edge the cursor moves toward, and the cursor always on screen. The
// margin only applies in the direction of the move: a cursor left near the
// top by the wheel does not pull the list back when it moves down.
func (m *Inbox) followCursor(from int) {
	rows := m.visibleRows()
	if rows <= 0 {
		m.offset = 0
		return
	}
	idx, margin := m.list.Index(), scrollMargin(rows)
	if idx > from && idx > m.offset+rows-1-margin {
		m.offset = idx - (rows - 1 - margin)
	}
	if idx < from && idx < m.offset+margin {
		m.offset = idx - margin
	}
	m.offset = min(max(m.offset, idx-rows+1), idx)
	m.clampOffset()
}

// scrollTo moves the window to offset, clamped to the list. The cursor
// stays where it is unless it would leave the window; it is then dragged
// to the window's nearest row.
func (m *Inbox) scrollTo(offset int) {
	m.offset = offset
	m.clampOffset()
	rows, total := m.visibleRows(), len(m.list.VisibleItems())
	if rows <= 0 || total == 0 {
		return
	}
	idx := m.list.Index()
	kept := min(max(idx, m.offset), m.offset+rows-1, total-1)
	if kept != idx {
		m.list.Select(kept)
		m.updateVisualSelection()
	}
}

// scrollBy scrolls the window by delta rows.
func (m *Inbox) scrollBy(delta int) {
	m.scrollTo(m.offset + delta)
}

// pageBy moves the cursor and the window by pages screenfuls (negative:
// up), so the cursor keeps its place on screen until the list ends.
func (m *Inbox) pageBy(pages int) {
	total := len(m.list.VisibleItems())
	if total == 0 {
		return
	}
	rows := max(1, m.visibleRows())
	from := m.list.Index()
	m.list.Select(min(max(0, from+pages*rows), total-1))
	m.offset += pages * rows
	m.followCursor(from)
	m.updateVisualSelection()
}

// selectEmail moves the cursor to the row of email and scrolls the row into
// the window. The list may show another account's copy in its place (see
// shownCopy), whose row is taken then, and an email of a closed thread has
// no row of its own: its thread opens to show it. When the list does not
// show the email at all, the cursor goes to the first row rather than
// staying on an email nobody picked.
func (m *Inbox) selectEmail(email fetcher.Email) {
	from := m.list.Index()
	email = m.shownCopy(email)
	row := m.rowOfEmail(email)
	if row < 0 && m.openThreadOf(email) {
		row = m.rowOfEmail(email)
	}
	m.list.Select(max(0, row))
	m.followCursor(from)
}

// rowOfEmail returns the index of the row that shows email, or -1.
func (m *Inbox) rowOfEmail(email fetcher.Email) int {
	return slices.IndexFunc(m.list.VisibleItems(), func(li list.Item) bool {
		it, ok := li.(item)
		return ok && it.uid == email.UID && it.accountID == email.AccountID
	})
}

// rowDate is the date a row shows, in the format the user chose: in the
// compact form on a narrow row (see compactRowDates).
func (m *Inbox) rowDate(it item, compact bool) string {
	return formatRowDate(it.date, m.dateFormat, m.detailedDates, compact)
}

// View draws the inbox at exactly its size: the account tabs, the list
// panel and, unless a FolderInbox draws it across the screen, the key-hint
// footer, with the search box floating on top.
func (m *Inbox) View() tea.View {
	if m.width <= 0 || m.height <= 0 {
		if m.searchOverlay != nil {
			return tea.NewView(m.searchOverlay.View())
		}
		return tea.NewView("")
	}
	m.followLayout()
	hovered := m.hoverTarget()
	rows := make([]string, 0, 3)
	if m.tabRows() > 0 {
		rows = append(rows, m.renderTabs(hovered.indexOf(inboxTargetTab)))
	}
	if panel := m.renderListPanel(hovered); panel != "" {
		rows = append(rows, panel)
	}
	if m.footerRows() > 0 {
		footer, _ := m.footer(m.width, hovered.indexOf(inboxTargetHint))
		rows = append(rows, footer)
	}
	content := fitBox(strings.Join(rows, "\n"), m.width, m.height)
	if m.searchOverlay != nil {
		content = overlay.Center(content, m.searchOverlay.View(), m.width, m.height)
	}
	return tea.NewView(content)
}

// countTabUnread works out the unread emails of every account tab: across
// the accounts for the ALL tab, in its account for the others. The list
// rebuild calls it, so drawing the tabs does not count every frame.
func (m *Inbox) countTabUnread() {
	m.tabUnread = m.tabUnread[:0]
	for _, tab := range m.tabs {
		emails := m.allEmails
		if tab.ID != "" {
			emails = m.emailsByAccount[tab.ID]
		}
		m.tabUnread = append(m.tabUnread, countUnread(emails))
	}
}

// inboxTabSpan is where an account tab is drawn on the tab row: from cell
// x0 up to x1 (exclusive), with its label cut to fit and its unread count
// ("" for none, or when the row has no room for the counts).
type inboxTabSpan struct {
	x0, x1       int
	label, count string
}

// tabSpans lays the account tabs out as pills from the left edge, one cell
// apart. The unread counts show only when every label fits whole beside
// them; without them the labels are cut (down to inboxTabMinLabel cells)
// until the row fits the width. Drawing and hit-testing both use it.
func (m *Inbox) tabSpans() []inboxTabSpan {
	labels := make([]string, len(m.tabs))
	counts := make([]string, len(m.tabs))
	limit := 0
	for i, tab := range m.tabs {
		labels[i] = tab.Label
		if tab.ID == "" {
			labels[i] = t("inbox.all_accounts")
		}
		if i < len(m.tabUnread) && m.tabUnread[i] > 0 {
			counts[i] = inboxCount(m.tabUnread[i])
		}
		limit = max(limit, ansi.StringWidth(labels[i]))
	}
	if tabRowWidth(labels, counts, limit) > m.width {
		clear(counts)
	}
	for limit > inboxTabMinLabel && tabRowWidth(labels, counts, limit) > m.width {
		limit--
	}
	spans := make([]inboxTabSpan, len(labels))
	x := 0
	for i, label := range labels {
		label = inboxFit(label, limit)
		w := tabPillWidth(ansi.StringWidth(label), counts[i])
		spans[i] = inboxTabSpan{x0: x, x1: x + w, label: label, count: counts[i]}
		x += w + 1
	}
	return spans
}

// tabPillWidth is how wide a tab pill is with a label labelWidth cells wide
// and the given unread count: a blank cell around and between them.
func tabPillWidth(labelWidth int, count string) int {
	width := labelWidth + 2
	if count != "" {
		width += ansi.StringWidth(count) + 1
	}
	return width
}

// tabRowWidth is how wide the tab row is with its labels cut to limit cells
// and the given unread counts.
func tabRowWidth(labels, counts []string, limit int) int {
	width := max(0, len(labels)-1)
	for i, label := range labels {
		width += tabPillWidth(min(ansi.StringWidth(label), limit), counts[i])
	}
	return width
}

// renderTabs draws the account tabs: the active one in the accent on the
// selection background, the hovered one (index hovered) on the hover
// background, the others muted; the unread counts are faint.
func (m *Inbox) renderTabs(hovered int) string {
	var b strings.Builder
	for i, span := range m.tabSpans() {
		if i > 0 {
			b.WriteByte(' ')
		}
		label := inboxStyles.muted
		if i == m.activeTabIndex {
			label = inboxStyles.activeTab
		}
		pill, width := " "+label.Render(span.label)+" ", span.x1-span.x0
		if span.count != "" {
			pill += inboxStyles.folderCount.Render(span.count) + " "
		}
		switch i {
		case m.activeTabIndex:
			b.WriteString(paintRow(pill, width, true, false))
		case hovered:
			b.WriteString(paintRow(pill, width, false, true))
		default:
			b.WriteString(pill)
		}
	}
	return b.String()
}

// renderListPanel draws the list panel with the window of email rows, or
// the empty or loading state when there is nothing to list.
func (m *Inbox) renderListPanel(hovered inboxTarget) string {
	p := m.listPanel()
	if p.Height <= 0 {
		return ""
	}
	_, _, w, h := p.Inner()
	p.Lines = m.renderRows(w, h, hovered.indexOf(inboxTargetRow))
	p.Hovered = hovered.onList()
	m.scroll.SetHovered(hovered.kind == inboxTargetScrollbar)
	return p.Render()
}

// measureColumns measures the account and date columns over every email
// the list holds, the date column in both forms since the rows' width
// picks one when they are drawn (see compactRowDates). updateList calls it
// once per build, so the rows share one layout however far the list
// scrolls and a frame formats only the dates it draws. Dates of the same age
// in minutes or hours read alike, and the older ones of a year are equally wide
// in most layouts, so one of each kind is measured for all.
func (m *Inbox) measureColumns() {
	m.accountWidth, m.dateWidth, m.compactDateWidth = 0, 0, 0
	for _, tag := range m.accountTags {
		m.accountWidth = max(m.accountWidth, ansi.StringWidth(tag))
	}
	type dateKind struct {
		unit  time.Duration // 0 for years
		count int
	}
	now, fixedWidth, measured := time.Now(), isFixedWidth(m.dateFormat), make(map[dateKind]bool)
	for _, li := range m.list.Items() {
		it, _ := li.(item)
		var kind dateKind
		switch age := now.Sub(it.date); {
		case m.detailedDates || age >= 7*24*time.Hour:
			kind.count = it.date.Local().Year()
		case age >= time.Hour:
			kind = dateKind{time.Hour, int(age / time.Hour)}
		default:
			kind = dateKind{time.Minute, int(age / time.Minute)}
		}
		if measured[kind] && (kind.unit != 0 || fixedWidth) {
			continue
		}
		measured[kind] = true
		m.dateWidth = max(m.dateWidth, ansi.StringWidth(m.rowDate(it, false)))
		m.compactDateWidth = max(m.compactDateWidth, ansi.StringWidth(m.rowDate(it, true)))
	}
}

// renderRows draws the rows of the window, width cells wide: only the rows
// on screen, in the columns measured over the whole list (measureColumns).
// hovered is the index of the hovered row.
func (m *Inbox) renderRows(width, rows, hovered int) []string {
	items := m.list.VisibleItems()
	if len(items) == 0 {
		return inboxCenteredLines(m.emptyText(), width, rows)
	}
	start := min(m.offset, len(items))
	window := items[start:min(len(items), start+max(0, rows))]
	compact := compactRowDates(width)
	dateWidth := &m.dateWidth
	if compact {
		dateWidth = &m.compactDateWidth
	}
	dates := make([]string, len(window))
	for i, li := range window {
		it, _ := li.(item)
		dates[i] = m.rowDate(it, compact)
		// A relative date can have grown wider since the list was built
		// ("just now" became "1 minute ago"): the column widens until the
		// next build rather than cut it.
		*dateWidth = max(*dateWidth, ansi.StringWidth(dates[i]))
	}
	cols := inboxRowColumns(width, m.accountWidth, *dateWidth)
	cursor := m.list.Index()
	lines := make([]string, len(window))
	for i, li := range window {
		it, _ := li.(item)
		state := inboxRowState{cursor: start+i == cursor, visual: m.isPicked(it), hovered: start+i == hovered}
		lines[i] = renderEmailRow(it, dates[i], cols, width, state)
	}
	return lines
}

// emptyText is what the list panel says when it lists nothing: that the
// emails are on their way while a folder loads, that nothing matches the
// filter or the search narrowing the list, else that there are none.
func (m *Inbox) emptyText() string {
	switch {
	case m.loading || m.isFetching:
		return inboxStyles.muted.Render(inboxBusyGlyph + " " + t("inbox.loading"))
	case m.list.FilterState() != list.Unfiltered:
		return inboxStyles.muted.Render(inboxFilterGlyph + " " + t("inbox.no_matches"))
	case m.searchActive:
		return inboxStyles.muted.Render(inboxSearchGlyph + " " + t("inbox.no_matches"))
	}
	return inboxStyles.muted.Render(inboxMailGlyph + " " + t("inbox.empty"))
}

// inboxCenteredLines centers one line of text in a block of width x rows
// cells, as the empty, loading and placeholder states are drawn.
func inboxCenteredLines(text string, width, rows int) []string {
	if rows <= 0 {
		return nil
	}
	lines := make([]string, rows)
	text = inboxFit(text, width)
	lines[(rows-1)/2] = strings.Repeat(" ", max(0, (width-ansi.StringWidth(text))/2)) + text
	return lines
}

// inboxFooterContext is what the screen showing the inbox adds to the
// footer's key hints. A FolderInbox has folders to go to and a split
// preview with keys of its own, and its move and jump overlays take the
// keys while they are open; it hands the inbox its context through
// footerHintsContext, which is asked afresh for every footer since the
// sidebar and the preview come and go.
type inboxFooterContext struct {
	// folders is set while the folder sidebar shows other folders to go to.
	folders bool
	// preview is set while a split preview is open, previewFocused while
	// it takes the keys, and split also while the preview loads.
	preview, previewFocused, split bool
	// overlay is set while an overlay that lists its own keys is open: the
	// footer then shows none.
	overlay bool
}

// footerHints are the footer's key hints for what the keys do now: those
// of the search box or of the filter being typed while either takes the
// keys, else the list's (see listHints); none while an overlay of the
// folder screen lists its own.
func (m *Inbox) footerHints() []keyHint {
	var ctx inboxFooterContext
	if m.footerHintsContext != nil {
		ctx = m.footerHintsContext()
	}
	switch {
	case ctx.overlay:
		return nil
	case m.searchOverlay != nil:
		return hintsFromEntries(m.searchBoxHints())
	case m.list.FilterState() == list.Filtering:
		return hintsFromEntries(m.filterHints())
	}
	return hintsFromEntries(m.listHints(ctx))
}

// searchBoxHints are the keys of the search box: Enter searches for what
// was typed, once there is text and until a search ran (the box then says
// what Enter does with the results), and the cancel key closes the box.
func (m *Inbox) searchBoxHints() []helpEntry {
	var entries []helpEntry
	if o := m.searchOverlay; !o.loading && !o.done && o.input.Value() != "" {
		entries = append(entries, helpItem("", keyEnter, t("inbox.search")))
	}
	return append(entries, helpItem("", cancelKey(), t("folder_inbox.hint_cancel")))
}

// filterHints are the keys of the filter being typed: Enter applies it
// once there is text to apply, and the cancel key drops it.
func (m *Inbox) filterHints() []helpEntry {
	var entries []helpEntry
	if m.list.FilterInput.Value() != "" {
		entries = append(entries, helpItem("", keyEnter, t("folder_inbox.hint_apply_filter")))
	}
	return append(entries, helpItem("", cancelKey(), t("folder_inbox.hint_cancel")))
}

// listHints are the keys of the list, as the user configured them: moving
// and opening (while there are emails to), filtering, the next folder
// (while the sidebar shows folders), the pane switch of a split preview,
// the command palette (unless a search or a filter keeps it shut), the
// cancel key, the account tabs and the plugins' keys, the least needed
// last since a narrow footer cuts its end. While a split preview takes the
// keys the list's own go to it, so their hints are left out.
func (m *Inbox) listHints(ctx inboxFooterContext) []helpEntry {
	kb := config.Keybinds
	entries := make([]helpEntry, 0, 9+len(m.pluginKeyBindings))
	if !ctx.previewFocused {
		if len(m.list.VisibleItems()) > 0 {
			entries = append(entries,
				helpItem("", navArrowsLabel(), t("key_hints.navigate")),
				helpItem("", kbKey(kb.Inbox.Open, keyEnter), t("key_hints.open")))
		}
		if len(m.list.Items()) > 0 {
			entries = append(entries, helpItem("", filterKey(), t("inbox.filter")))
		}
		if ctx.folders {
			entries = append(entries, helpItem("", kbKey(kb.Folder.NextFolder, "tab"), t("key_hints.folders")))
		}
	}
	if ctx.preview {
		focus := kbKey(kb.Folder.FocusPreview, "]")
		if ctx.previewFocused {
			focus = kbKey(kb.Folder.FocusInbox, "[")
		}
		entries = append(entries, helpItem("", focus, t("key_hints.switch_pane")))
	}
	if pk := commandPaletteKey(); pk != "" && !m.searchActive && m.list.FilterState() == list.Unfiltered {
		entries = append(entries, helpItem("", pk, t("key_hints.commands")))
	}
	entries = append(entries, helpItem("", cancelKey(), m.cancelHint(ctx)))
	if len(m.tabs) > 1 && !ctx.previewFocused {
		entries = append(entries, helpItem("", inboxTabKeysLabel(), t("key_hints.accounts")))
	}
	for _, b := range m.pluginKeyBindings {
		entries = append(entries, helpItem("", b.Key, b.Description))
	}
	return entries
}

// cancelHint says what the cancel key does on the list now: it closes a
// split preview, leaves search results, ends visual mode, clears an applied
// filter, or goes back to the main menu.
func (m *Inbox) cancelHint(ctx inboxFooterContext) string {
	if ctx.split {
		return t("key_hints.close_preview")
	}
	if !m.searchActive && m.visualMode {
		return t("folder_inbox.hint_cancel")
	}
	if !m.searchActive && m.list.FilterState() == list.FilterApplied {
		return t("folder_inbox.hint_clear_filter")
	}
	return t("key_hints.back")
}

// inboxTabKeysLabel names the keys that move between the account tabs.
// The arrows always work, so the default binding reads "←/→"; remapped
// keys are appended, e.g. "←/→/p/n".
func inboxTabKeysLabel() string {
	kb := config.Keybinds
	prev, next := kbKey(kb.Inbox.PrevTab, "h"), kbKey(kb.Inbox.NextTab, "l")
	if prev == "h" && next == "l" {
		return "←/→"
	}
	return joinKeys("←", "→", prev, next)
}

// footerStatus is the right end of the footer: what the inbox is busy
// with, and the status a plugin set. Loading is left out while the list is
// empty, whose panel says it in its middle already.
func (m *Inbox) footerStatus() string {
	var parts []string
	busy := ""
	switch {
	case m.isRefreshing:
		busy = t("inbox.refreshing")
	case (m.isFetching || m.loading) && len(m.list.VisibleItems()) > 0:
		busy = t("inbox.loading")
	}
	if busy != "" {
		parts = append(parts, inboxStyles.accent.Render(inboxBusyGlyph)+" "+inboxStyles.muted.Render(busy))
	}
	if m.pluginStatus != "" {
		parts = append(parts, inboxStyles.muted.Render(labelSpaces.Replace(m.pluginStatus)))
	}
	return strings.Join(parts, "  ")
}

// footer draws the key-hint footer at exactly width cells, the hint at
// index hovered highlighted: the hints from the left, the status at the
// right (cut to half the row), a blank cell at both ends. It returns where
// every drawn hint is, in cells from the row's start. A FolderInbox draws
// the same footer across the whole screen.
func (m *Inbox) footer(width, hovered int) (string, []hintHit) {
	if width <= 0 {
		return "", nil
	}
	status := m.footerStatus()
	if ansi.StringWidth(status) > width/2 {
		status = ansi.Truncate(status, width/2, "…")
	}
	statusWidth := ansi.StringWidth(status)
	room := width - 2
	if statusWidth > 0 {
		room -= statusWidth + 2
	}
	hints, hits := renderHints(m.footerHints(), max(1, room), hovered)
	for i := range hits {
		hits[i].X0++
		hits[i].X1++
	}
	line := " " + hints
	if statusWidth > 0 {
		line += strings.Repeat(" ", max(1, width-1-statusWidth-ansi.StringWidth(line))) + status
	}
	return fitBox(line, width, 1), hits
}

// inboxTargetKind is the kind of thing under the pointer in the inbox.
type inboxTargetKind int

const (
	inboxTargetNone inboxTargetKind = iota
	// inboxTargetPanel is the list panel away from its rows and scrollbar,
	// inboxTargetRow an email row and inboxTargetScrollbar the scrollbar.
	inboxTargetPanel
	inboxTargetRow
	inboxTargetScrollbar
	// inboxTargetTab is an account tab and inboxTargetHint a footer hint
	// that can be clicked.
	inboxTargetTab
	inboxTargetHint
)

// inboxTarget is what lies under the pointer: its kind and, for rows, tabs
// and hints, which one (an index into the visible items, the tabs, the
// footer's hints).
type inboxTarget struct {
	kind  inboxTargetKind
	index int
}

// indexOf is the target's index when it is of kind, else -1.
func (t inboxTarget) indexOf(kind inboxTargetKind) int {
	if t.kind != kind {
		return -1
	}
	return t.index
}

// onList reports whether the target lies on the list panel, whose border
// then brightens.
func (t inboxTarget) onList() bool {
	return t.kind == inboxTargetPanel || t.kind == inboxTargetRow || t.kind == inboxTargetScrollbar
}

// clickable reports whether a click on the target does something, which
// the pointer shape shows.
func (t inboxTarget) clickable() bool {
	return t.kind != inboxTargetNone && t.kind != inboxTargetPanel
}

// targetAt resolves what is drawn at (x, y), in cells of the inbox, from
// the layout as it is now.
func (m *Inbox) targetAt(x, y int) inboxTarget {
	if x < 0 || y < 0 || x >= m.width || y >= m.height {
		return inboxTarget{}
	}
	if y < m.tabRows() {
		for i, span := range m.tabSpans() {
			if x >= span.x0 && x < span.x1 {
				return inboxTarget{kind: inboxTargetTab, index: i}
			}
		}
		return inboxTarget{}
	}
	if m.footerRows() > 0 && y == m.height-1 {
		_, hits := m.footer(m.width, -1)
		return hintTarget(hits, x)
	}
	return m.listTarget(x, y-m.tabRows())
}

// hintTarget is the clickable hint drawn at column x of a footer whose
// hints are at hits.
func hintTarget(hits []hintHit, x int) inboxTarget {
	if i := hintAt(hits, x); i >= 0 && hits[i].Press != "" {
		return inboxTarget{kind: inboxTargetHint, index: i}
	}
	return inboxTarget{}
}

// listTarget resolves (x, y), in cells of the list panel.
func (m *Inbox) listTarget(x, y int) inboxTarget {
	p := m.listPanel()
	if y >= p.Height {
		return inboxTarget{}
	}
	if _, ok := p.HitScrollbar(x, y); ok {
		return inboxTarget{kind: inboxTargetScrollbar}
	}
	ix, iy, iw, ih := p.Inner()
	if x >= ix && x < ix+iw && y >= iy && y < iy+ih {
		if idx := m.offset + y - iy; idx < m.scroll.Total {
			return inboxTarget{kind: inboxTargetRow, index: idx}
		}
	}
	return inboxTarget{kind: inboxTargetPanel}
}

// liveTargetAt is what a click at (x, y), in cells of the inbox, acts on:
// what targetAt finds there, but only a footer hint while the search box
// or a filter being typed takes the keys, which leaves the tabs, the rows
// and the scrollbar inert; nothing on the search box, which handles its
// own clicks. Hover lights up the same, so nothing a click ignores looks
// clickable.
func (m *Inbox) liveTargetAt(x, y int) inboxTarget {
	if m.searchOverlay != nil && m.searchOverlay.contains(x, y) {
		return inboxTarget{}
	}
	target := m.targetAt(x, y)
	typing := m.searchOverlay != nil || m.list.FilterState() == list.Filtering
	if typing && target.kind != inboxTargetHint {
		return inboxTarget{}
	}
	return target
}

// hoverTarget is what the pointer is over now (see liveTargetAt); nothing
// while the pointer is away.
func (m *Inbox) hoverTarget() inboxTarget {
	if !m.pointer.inside {
		return inboxTarget{}
	}
	return m.liveTargetAt(m.pointer.x, m.pointer.y)
}

// Hover records the pointer at (x, y), in cells of the inbox ((-1, -1)
// when it left), and reports whether that changes what the inbox draws.
// Motion without a button proves the button is up, so it also ends a
// scrollbar drag whose release was lost.
func (m *Inbox) Hover(x, y int) bool {
	ended := m.scroll.Release()
	before := m.hoverTarget()
	m.pointer.set(x, y)
	changed := ended || m.hoverTarget() != before
	if m.searchOverlay != nil && m.searchOverlay.hover(x, y) {
		changed = true
	}
	return changed
}

// PointerShape asks for the hand pointer over what a click acts on: in the
// search box while it is open (see SearchOverlay.pointerShape), and on the
// inbox (see liveTargetAt).
func (m *Inbox) PointerShape() string {
	if m.hoverTarget().clickable() {
		return inboxHandPointer
	}
	if m.searchOverlay != nil {
		return m.searchOverlay.pointerShape()
	}
	return ""
}

// handleMouseWheel scrolls what is under the wheel by inboxWheelRows a
// notch: the results while the search box is open, else the list, leaving
// the cursor in place while it stays on screen. At the end of what is
// loaded it asks for more mail, as reaching the end with the keys does.
func (m *Inbox) handleMouseWheel(msg tea.MouseWheelMsg) tea.Cmd {
	var delta int
	switch msg.Button {
	case tea.MouseWheelDown:
		delta = inboxWheelRows
	case tea.MouseWheelUp:
		delta = -inboxWheelRows
	default:
		return nil
	}
	if m.searchOverlay != nil {
		m.searchOverlay.scrollBy(delta)
		return nil
	}
	if m.list.FilterState() == list.Filtering {
		return nil
	}
	m.scrollBy(delta)
	return m.fetchMoreIfNeeded()
}

// handleMouseClick acts on a left click at (x, y), in cells of the inbox:
// it switches tabs, presses a footer hint's key, scrolls with the
// scrollbar, or puts the cursor on a row (a double click opens it). While
// a filter is typed or the search box is open only the hints act, the keys
// belonging to them (see liveTargetAt); the box takes every other click.
func (m *Inbox) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	target := m.liveTargetAt(msg.X, msg.Y)
	if m.searchOverlay != nil && target.kind != inboxTargetHint {
		return m.clickSearchOverlay(msg)
	}
	if msg.Button != tea.MouseLeft {
		return nil
	}
	switch target.kind {
	case inboxTargetTab:
		if target.index != m.activeTabIndex {
			m.selectTab(target.index)
		}
	case inboxTargetHint:
		_, hits := m.footer(m.width, -1)
		return hintPressCmd(hits[target.index].Press)
	case inboxTargetScrollbar:
		top, _ := m.listPanel().ScrollTrack()
		m.scrollTo(m.scroll.Press(msg.Y - m.tabRows() - top))
		return m.fetchMoreIfNeeded()
	case inboxTargetRow:
		return m.clickRow(target.index)
	default:
	}
	return nil
}

// clickRow puts the cursor on row idx without scrolling, so the second
// click of a double click lands on the same email, and opens it then.
func (m *Inbox) clickRow(idx int) tea.Cmd {
	m.list.Select(idx)
	m.updateVisualSelection()
	if !m.clicks.Double(idx, time.Now()) {
		return nil
	}
	return m.openSelected()
}

// clickSearchOverlay acts on a click while the search box is open, away
// from the footer's hints: outside the box it closes the box, on the
// scrollbar it scrolls the results, and on a result it lists the results
// as Enter does, with the cursor on the clicked email.
func (m *Inbox) clickSearchOverlay(msg tea.MouseClickMsg) tea.Cmd {
	o := m.searchOverlay
	if msg.Button != tea.MouseLeft {
		return nil
	}
	if !o.contains(msg.X, msg.Y) {
		m.closeSearchOverlay()
		return nil
	}
	if o.pressScrollbar(msg.X, msg.Y) {
		return nil
	}
	if i := o.resultAt(msg.X, msg.Y); i >= 0 {
		picked := o.results[i]
		m.applySearchResults(o.query, o.results)
		m.selectEmail(picked)
	}
	return nil
}

// handleMouseMotion moves a scrollbar drag (the list's or the search
// results') and, for motion without a button, the hover. Motion never
// reaches the list model, whose updates end in a fetch-more check.
func (m *Inbox) handleMouseMotion(msg tea.MouseMotionMsg) {
	switch {
	case msg.Button == tea.MouseNone:
		m.Hover(msg.X, msg.Y)
	case m.searchOverlay != nil:
		m.searchOverlay.drag(msg.Y)
	case m.scroll.Dragging():
		top, _ := m.listPanel().ScrollTrack()
		m.scrollTo(m.scroll.Drag(msg.Y - m.tabRows() - top))
	}
}

// handleMouseRelease ends a scrollbar drag. A drag of the list that ended
// at the end of what is loaded asks for more mail.
func (m *Inbox) handleMouseRelease() tea.Cmd {
	if m.searchOverlay != nil {
		m.searchOverlay.scroll.Release()
		return nil
	}
	if m.scroll.Release() {
		return m.fetchMoreIfNeeded()
	}
	return nil
}
