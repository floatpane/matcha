package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/floatpane/bubble-overlay"
	"github.com/floatpane/matcha/config"
)

// overlayMinInner is the narrowest the content of a move or jump overlay
// gets, so short folder names still make a comfortable box.
const overlayMinInner = 24

// overlayPadX is the blank margin beside the text lines of a move or jump
// overlay (the filter input, the empty note and the help row). Its folder
// rows have no margin: like the list's rows they span the box's whole inner
// width, so the selection and hover bars reach both borders.
const overlayPadX = 1

// folderDrag is the pane a held mouse button was pressed in. It keeps
// receiving the motion and the release wherever the pointer goes, so a
// scrollbar drag survives the pointer leaving its pane.
type folderDrag int

const (
	folderDragNone folderDrag = iota
	folderDragSidebar
	folderDragInbox
	folderDragPreview
)

// folderTargetKind is the kind of thing under the pointer outside the inbox
// pane; the inbox resolves what is under the pointer in its own pane.
type folderTargetKind int

const (
	folderTargetNone folderTargetKind = iota
	// folderTargetSidebar is the sidebar away from its folders and its
	// scrollbar, folderTargetFolder a folder row and folderTargetSidebarBar
	// the sidebar's scrollbar.
	folderTargetSidebar
	folderTargetFolder
	folderTargetSidebarBar
	// folderTargetHint is a footer hint that can be clicked, and
	// folderTargetPreview the preview panel.
	folderTargetHint
	folderTargetPreview
	// folderTargetOverlayItem is a folder of the move or jump overlay and
	// folderTargetOverlayHint a hint of its help row.
	folderTargetOverlayItem
	folderTargetOverlayHint
)

// folderTarget is what lies under the pointer and, for folders and hints,
// which one (an index into the folders, the footer's or the overlay's hints,
// the overlay's items).
type folderTarget struct {
	kind  folderTargetKind
	index int
}

// indexOf is the target's index when it is of kind, else -1.
func (t folderTarget) indexOf(kind folderTargetKind) int {
	if t.kind != kind {
		return -1
	}
	return t.index
}

// onSidebar reports whether the target lies on the sidebar, whose border
// then brightens.
func (t folderTarget) onSidebar() bool {
	return t.kind == folderTargetSidebar || t.kind == folderTargetFolder || t.kind == folderTargetSidebarBar
}

// clickable reports whether a click on the target does something, which
// the pointer shape shows. The preview decides for itself.
func (t folderTarget) clickable() bool {
	switch t.kind {
	case folderTargetFolder, folderTargetSidebarBar, folderTargetHint, folderTargetOverlayItem, folderTargetOverlayHint:
		return true
	default:
		return false
	}
}

// View draws the mail screen at exactly its size: the folder sidebar, the
// inbox and the split preview beside it (or below it), the key-hint footer
// across the bottom row, then the move or jump overlay and the plugins'
// components on top.
func (m *FolderInbox) View() tea.View {
	m.followLayout()
	if m.activeFolderIdx != m.followedFolder {
		m.ensureActiveFolderVisible()
		m.followedFolder = m.activeFolderIdx
	}
	m.inbox.focused = m.hasSplit() && m.focusedPane == FocusInbox
	hovered := m.hoverTarget()

	rows := []string{m.renderPanes(hovered)}
	if isUIVisible("status_bar") {
		footer, _ := m.inbox.footer(m.width, hovered.indexOf(folderTargetHint))
		rows = append(rows, footer)
	}
	content := fitBox(strings.Join(rows, "\n"), m.width, m.height)
	if m.movingEmail {
		content = m.renderWithMoveOverlay(content)
	}
	if m.jumpingToFolder {
		content = m.renderWithJumpOverlay(content)
	}
	// Composite plugin-injected custom components (floating overlays and
	// anchored blocks) onto the final content.
	content = renderCustomComponents(content, m.width, m.height)
	return tea.NewView(content)
}

// renderPanes draws the sidebar, the inbox and the preview at the panes'
// height. The sidebar is left out when a plugin hides it or the screen is
// narrow; the inbox then takes the width (see effectiveSidebarWidth).
func (m *FolderInbox) renderPanes(hovered folderTarget) string {
	in := m.inboxPaneRect()
	main := fitBox(m.inbox.View().Content, in.w, in.h)
	if m.hasSplit() {
		preview := m.renderPreviewPane(hovered.kind == folderTargetPreview)
		if m.isVerticalSplit() {
			main = lipgloss.JoinVertical(lipgloss.Left, main, preview)
		} else {
			main = lipgloss.JoinHorizontal(lipgloss.Top, main, preview)
		}
	}
	if m.effectiveSidebarWidth() > 0 {
		main = lipgloss.JoinHorizontal(lipgloss.Top, m.renderSidebar(hovered), main)
	}
	return fitBox(main, m.width, m.availableHeight())
}

// sidebarHeader returns the sidebar's title and the address its first row
// shows under an account's name ("" for none); both are empty when a plugin
// hides the header. They follow the account tab: the account's name, else
// its address, and "Folders" for the ALL tab.
func (m *FolderInbox) sidebarHeader() (title, address string) {
	if !isUIVisible("header") {
		return "", ""
	}
	acc, ok := m.sidebarAccount()
	if !ok {
		return t("folder_inbox.folders_title"), ""
	}
	address = accountDisplayEmail(acc)
	switch {
	case acc.Name != "":
		return acc.Name, address
	case address != "":
		return address, ""
	}
	return t("folder_inbox.folders_title"), ""
}

// sidebarAccount is the account whose folders the sidebar lists: the one
// of the selected account tab, or the only account. It reports false on the
// ALL tab of several accounts, whose folders belong to none of them.
func (m *FolderInbox) sidebarAccount() (config.Account, bool) {
	if len(m.accounts) == 0 {
		return config.Account{}, false
	}
	id := m.inbox.currentAccountID
	if id == "" && len(m.accounts) > 1 {
		return config.Account{}, false
	}
	for _, acc := range m.accounts {
		if acc.ID == id {
			return acc, true
		}
	}
	return m.accounts[0], true
}

// sidebarPanel is the sidebar as drawn now, without its rows. Its ScrollTop
// is the number of address rows above the folders, where the scrollbar
// starts; the scrollbar is pointed at the window of folders.
func (m *FolderInbox) sidebarPanel() Panel {
	title, address := m.sidebarHeader()
	p := Panel{Title: title, Width: m.effectiveSidebarWidth(), Height: m.availableHeight(), Scroll: &m.sidebarScroll}
	if address != "" {
		p.ScrollTop = 1
	}
	_, _, _, h := p.Inner()
	m.sidebarScroll.Total, m.sidebarScroll.Visible, m.sidebarScroll.Offset = len(m.folders), max(0, h-p.ScrollTop), m.sidebarOffset
	return p
}

// sidebarHeaderRowCount is the number of sidebar rows above the first
// folder: the top border (or the borderless title) and the address row.
// Drawing, clicks and hover all place the folders with it.
func (m *FolderInbox) sidebarHeaderRowCount() int {
	p := m.sidebarPanel()
	_, y, _, _ := p.Inner()
	return y + p.ScrollTop
}

// sidebarFolderRows is how many folder rows fit in the sidebar.
func (m *FolderInbox) sidebarFolderRows() int {
	p := m.sidebarPanel()
	_, _, _, h := p.Inner()
	return max(0, h-p.ScrollTop)
}

// setSidebarOffset scrolls the sidebar to show folders from offset on,
// clamped so the rows stay full.
func (m *FolderInbox) setSidebarOffset(offset int) {
	m.sidebarOffset = min(max(0, offset), max(0, len(m.folders)-m.sidebarFolderRows()))
}

// ensureActiveFolderVisible scrolls the sidebar so the active folder is
// shown. It runs when the active folder, the folders or the size change,
// not on every frame, so the wheel can scroll the sidebar away from it.
func (m *FolderInbox) ensureActiveFolderVisible() {
	rows := m.sidebarFolderRows()
	if rows <= 0 {
		return
	}
	if m.activeFolderIdx < m.sidebarOffset {
		m.sidebarOffset = m.activeFolderIdx
	}
	if m.activeFolderIdx >= m.sidebarOffset+rows {
		m.sidebarOffset = m.activeFolderIdx - rows + 1
	}
	m.setSidebarOffset(m.sidebarOffset)
}

// folderAt returns the index of the folder drawn on screen row y, or -1.
func (m *FolderInbox) folderAt(y int) int {
	row := y - m.sidebarHeaderRowCount()
	if row < 0 || row >= m.sidebarFolderRows() {
		return -1
	}
	if idx := m.sidebarOffset + row; idx < len(m.folders) {
		return idx
	}
	return -1
}

// renderSidebar draws the sidebar panel: the account's address, then the
// window of folders, the active one selected and the hovered one lit.
func (m *FolderInbox) renderSidebar(hovered folderTarget) string {
	p := m.sidebarPanel()
	_, _, w, h := p.Inner()
	lines := make([]string, 0, h)
	if p.ScrollTop > 0 {
		_, address := m.sidebarHeader()
		lines = append(lines, " "+inboxStyles.account.Render(inboxFit(address, w-1)))
	}
	start := min(m.sidebarOffset, len(m.folders))
	end := min(len(m.folders), start+max(0, h-p.ScrollTop))
	hoveredFolder := hovered.indexOf(folderTargetFolder)
	for i := start; i < end; i++ {
		lines = append(lines, m.renderFolderRow(m.folders[i], w, i == m.activeFolderIdx, i == hoveredFolder))
	}
	p.Lines = lines
	p.Hovered = hovered.onSidebar()
	m.sidebarScroll.SetHovered(hovered.kind == folderTargetSidebarBar)
	return p.Render()
}

// renderFolderRow draws one sidebar row width cells wide: the selection
// marker, the icon and name (bold while it has unread mail, muted
// otherwise) and the counts flush right, in the accent on the active
// folder's row. With show_folder_totals on, that is unread/total, or the
// total alone when nothing is unread; before the folder list is fetched the
// total is unknown and the unread count shows alone. Off, the default, only
// the unread count shows.
func (m *FolderInbox) renderFolderRow(folder string, width int, active, hovered bool) string {
	unread := m.unread[folder]
	nameStyle, countStyle := inboxStyles.folderRead, inboxStyles.folderCount
	switch {
	case active:
		nameStyle, countStyle = inboxStyles.folderUnread, inboxStyles.accent
	case unread > 0:
		nameStyle = inboxStyles.folderUnread
	}
	count := ""
	total := 0
	if m.showTotals {
		total = m.total[folder]
	}
	switch {
	case unread > 0 && total > 0:
		count = inboxCount(unread) + "/" + inboxCount(total)
	case unread > 0:
		count = inboxCount(unread)
	case total > 0:
		count = inboxCount(total)
	}
	icon := folderIcon(folder)
	// The marker, the icon and its space, and a trailing blank cell.
	room := width - 3 - ansi.StringWidth(icon)
	if count != "" {
		room -= ansi.StringWidth(count) + 1
	}
	name := inboxFit(folderDisplayName(folder), max(0, room))
	var b strings.Builder
	b.WriteString(selectionMarker(active))
	b.WriteString(nameStyle.Render(icon + " " + name))
	b.WriteString(strings.Repeat(" ", max(0, room-ansi.StringWidth(name))))
	if count != "" {
		b.WriteString(" ")
		b.WriteString(countStyle.Render(count))
	}
	b.WriteByte(' ')
	return paintRow(b.String(), width, active, hovered)
}

// folderIcon picks a Nerd Font glyph for well-known folder names.
func folderIcon(folder string) string {
	name := strings.ToLower(folder)
	switch {
	case strings.Contains(name, "inbox"):
		return ""
	case strings.Contains(name, "sent"):
		return ""
	case strings.Contains(name, "draft"):
		return ""
	case strings.Contains(name, "trash"), strings.Contains(name, "deleted"):
		return ""
	case strings.Contains(name, "archive"), strings.Contains(name, "all mail"):
		return ""
	case strings.Contains(name, "spam"), strings.Contains(name, "junk"):
		return ""
	case strings.Contains(name, "star"), strings.Contains(name, "flag"):
		return ""
	}
	return ""
}

// formatFolderName names a folder for the overlays, the way the sidebar
// does, cut to the sidebar's room without splitting a character.
func (m *FolderInbox) formatFolderName(name string) string {
	return ansi.Truncate(folderDisplayName(name), sidebarWidth-5, "…")
}

// previewFrame is the panel around the split preview without its title,
// which is all where its content goes depends on: only a bordered panel
// carries a title, in its border.
func (m *FolderInbox) previewFrame() Panel {
	r := m.previewPaneRect()
	return Panel{Width: r.w, Height: r.h, PadX: 1, Focused: m.focusedPane == FocusPreview}
}

// previewPanel is the panel around the split preview: titled with the
// previewed email's subject (muted: it is content, not the panel's name)
// when it has a border to carry it, focused while the preview takes the
// keys.
func (m *FolderInbox) previewPanel() Panel {
	p := m.previewFrame()
	p.MutedTitle = true
	if p.Bordered() && isUIVisible("header") {
		if email := m.findEmailByUID(m.previewedUID, m.previewedAccountID); email != nil {
			p.Title = email.Subject
		}
	}
	return p
}

// previewEmailFrame is how the preview panel frames its email view.
func (m *FolderInbox) previewEmailFrame() emailFrame {
	return emailFrameOf(m.previewPanel())
}

// emailFrameOf is how panel p frames the email view inside it: a bordered
// panel draws the body's scrollbar on its right border (so the panel's
// edge is not doubled by a scrollbar column next to it), and a titled one
// shows the subject, which the view's header then leaves out.
func emailFrameOf(p Panel) emailFrame {
	f := emailFrame{subjectTitled: strings.TrimSpace(p.Title) != ""}
	if col := p.ScrollbarColumn(); col >= 0 {
		x, _, _, _ := p.Inner()
		f.bar = col - x
	}
	return f
}

// previewContentRect is where the email view is drawn, in screen cells:
// inside the preview panel's border. The email view places its images and
// maps its clicks with it, so it must match what renderPreviewPane draws.
func (m *FolderInbox) previewContentRect() paneRect {
	r := m.previewPaneRect()
	x, y, w, h := m.previewFrame().Inner()
	return paneRect{x: r.x + x, y: r.y + y, w: max(1, w), h: max(1, h)}
}

// renderPreviewPane draws the preview panel around the email view, or
// around a loading note while the body is on its way. The view hears how
// the panel frames it first (a plugin may have hidden the title), and the
// panel draws the view's scrollbar on its border.
func (m *FolderInbox) renderPreviewPane(hovered bool) string {
	p := m.previewPanel()
	p.Hovered = hovered
	_, _, w, h := p.Inner()
	if m.previewPane == nil {
		p.Lines = inboxCenteredLines(inboxStyles.muted.Render(inboxBusyGlyph+" "+t("common.loading")), w, h)
		return p.Render()
	}
	m.previewPane.setFrame(emailFrameOf(p))
	p.Lines = strings.Split(m.previewPane.View().Content, "\n")
	p.Scroll, p.ScrollTop, p.ScrollRows = m.previewPane.borderScrollbar()
	return p.Render()
}

// targetAt resolves what the screen draws at (x, y) outside the inbox
// pane, from the layout as it is now: the overlay's folders and hints while
// an overlay is open, else a footer hint, a sidebar folder or the sidebar's
// scrollbar, or the preview. While the search box takes the keys only the
// footer's hints act, the keys belonging to the box.
func (m *FolderInbox) targetAt(x, y int) folderTarget {
	if m.movingEmail || m.jumpingToFolder {
		return m.overlayHit.target(x, y)
	}
	if x < 0 || y < 0 || x >= m.width || y >= m.height {
		return folderTarget{}
	}
	switch {
	case y >= m.availableHeight():
		_, hits := m.inbox.footer(m.width, -1)
		if hint := hintTarget(hits, x); hint.kind == inboxTargetHint {
			return folderTarget{kind: folderTargetHint, index: hint.index}
		}
	case m.inbox.searchOverlay != nil:
		// Nothing above the footer acts while the box takes the keys.
	case x < m.effectiveSidebarWidth():
		return m.sidebarTarget(x, y)
	case m.hasSplit() && m.previewPaneRect().contains(x, y):
		return folderTarget{kind: folderTargetPreview}
	}
	return folderTarget{}
}

// sidebarTarget resolves (x, y) on the sidebar.
func (m *FolderInbox) sidebarTarget(x, y int) folderTarget {
	if _, ok := m.sidebarPanel().HitScrollbar(x, y); ok {
		return folderTarget{kind: folderTargetSidebarBar}
	}
	if i := m.folderAt(y); i >= 0 {
		return folderTarget{kind: folderTargetFolder, index: i}
	}
	return folderTarget{kind: folderTargetSidebar}
}

// hoverTarget is what the pointer is over now, outside the inbox pane.
func (m *FolderInbox) hoverTarget() folderTarget {
	if !m.pointer.inside {
		return folderTarget{}
	}
	return m.targetAt(m.pointer.x, m.pointer.y)
}

// Hover records the pointer at (x, y) in screen cells ((-1, -1) when it
// left) and reports whether that changes what the screen draws. The inbox
// and the preview (when it highlights things itself) get the pointer too.
// Motion without a button proves the button is up, so it also ends a drag
// whose release was lost.
func (m *FolderInbox) Hover(x, y int) bool {
	ended := m.sidebarScroll.Release()
	m.drag = folderDragNone
	before := m.hoverTarget()
	m.pointer.set(x, y)
	changed := ended || m.hoverTarget() != before
	if m.hoverInbox(x, y) {
		changed = true
	}
	if m.hoverPreview(x, y) {
		changed = true
	}
	return changed
}

// hoverInbox gives the inbox the pointer in the inbox pane's cells, or
// tells it the pointer left: when it is elsewhere or an overlay covers the
// inbox.
func (m *FolderInbox) hoverInbox(x, y int) bool {
	in := m.inboxPaneRect()
	if m.movingEmail || m.jumpingToFolder || !in.contains(x, y) {
		return m.inbox.Hover(-1, -1)
	}
	return m.inbox.Hover(x-in.x, y-in.y)
}

// hoverPreview passes the pointer on to the email view of the preview when
// it highlights what lies under the pointer, in screen cells (the view
// knows where it is drawn). The whole panel counts: the view's scrollbar
// is on its border.
func (m *FolderInbox) hoverPreview(x, y int) bool {
	if m.previewPane == nil {
		return false
	}
	h, ok := any(m.previewPane).(Hoverer)
	if !ok {
		return false
	}
	if m.movingEmail || m.jumpingToFolder || m.inbox.searchOverlay != nil || !m.previewPaneRect().contains(x, y) {
		return h.Hover(-1, -1)
	}
	return h.Hover(x, y)
}

// PointerShape asks for the hand pointer over what a click acts on: here,
// in the inbox, or as the preview's email view decides.
func (m *FolderInbox) PointerShape() string {
	target := m.hoverTarget()
	switch {
	case target.clickable():
		return inboxHandPointer
	case target.kind == folderTargetPreview:
		if shaper, ok := any(m.previewPane).(PointerShaper); ok && m.previewPane != nil {
			return shaper.PointerShape()
		}
		return ""
	}
	return m.inbox.PointerShape()
}

// shiftMouse moves a mouse message's position by (-dx, -dy): into the cells
// of a pane whose top-left cell is (dx, dy).
func shiftMouse(msg tea.Msg, dx, dy int) tea.Msg {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		msg.X, msg.Y = msg.X-dx, msg.Y-dy
		return msg
	case tea.MouseWheelMsg:
		msg.X, msg.Y = msg.X-dx, msg.Y-dy
		return msg
	case tea.MouseMotionMsg:
		msg.X, msg.Y = msg.X-dx, msg.Y-dy
		return msg
	case tea.MouseReleaseMsg:
		msg.X, msg.Y = msg.X-dx, msg.Y-dy
		return msg
	}
	return msg
}

// toInbox passes a mouse message to the inbox in the inbox pane's cells
// and gives its command the folder it is about.
func (m *FolderInbox) toInbox(msg tea.Msg) tea.Cmd {
	in := m.inboxPaneRect()
	_, cmd := m.inbox.Update(shiftMouse(msg, in.x, in.y))
	return m.wrapInboxCmd(cmd)
}

// toPreview passes a mouse message to the preview's email view, which maps
// screen cells with its own offsets.
func (m *FolderInbox) toPreview(msg tea.Msg) tea.Cmd {
	if m.previewPane == nil {
		return nil
	}
	_, cmd := m.previewPane.Update(msg)
	return cmd
}

// handleMouseWheel scrolls what is under the pointer: the folders over the
// sidebar (without switching folders), the preview, or the inbox. While the
// search box is open the wheel scrolls its results.
func (m *FolderInbox) handleMouseWheel(msg tea.MouseWheelMsg) tea.Cmd {
	if m.inbox.searchOverlay != nil {
		return m.toInbox(msg)
	}
	switch {
	case msg.Y >= m.availableHeight():
		return nil
	case msg.X < m.effectiveSidebarWidth():
		switch msg.Button {
		case tea.MouseWheelDown:
			m.setSidebarOffset(m.sidebarOffset + inboxWheelRows)
		case tea.MouseWheelUp:
			m.setSidebarOffset(m.sidebarOffset - inboxWheelRows)
		default:
		}
		return nil
	case m.hasSplit() && m.previewPaneRect().contains(msg.X, msg.Y):
		return m.toPreview(msg)
	case m.inboxPaneRect().contains(msg.X, msg.Y):
		return m.toInbox(msg)
	}
	return nil
}

// handleMouseClick routes a click to the footer, the sidebar, the preview
// or the inbox, focusing the pane that was clicked and remembering it as
// the target of the drag a held button makes. While the search box is open
// the inbox takes every click but those on the footer's hints: one outside
// the box closes it.
func (m *FolderInbox) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	if m.inbox.searchOverlay != nil && m.targetAt(msg.X, msg.Y).kind != folderTargetHint {
		m.drag = folderDragInbox
		return m.toInbox(msg)
	}
	if msg.Button != tea.MouseLeft {
		return nil
	}
	switch {
	case msg.Y >= m.availableHeight():
		_, hits := m.inbox.footer(m.width, -1)
		if hint := hintTarget(hits, msg.X); hint.kind == inboxTargetHint {
			return hintPressCmd(hits[hint.index].Press)
		}
	case msg.X < m.effectiveSidebarWidth():
		return m.clickSidebar(msg.X, msg.Y)
	case m.hasSplit() && m.previewPaneRect().contains(msg.X, msg.Y):
		m.focusedPane = FocusPreview
		m.drag = folderDragPreview
		return m.toPreview(msg)
	case m.inboxPaneRect().contains(msg.X, msg.Y):
		if m.hasSplit() {
			m.focusedPane = FocusInbox
		}
		m.drag = folderDragInbox
		return m.toInbox(msg)
	}
	return nil
}

// clickSidebar scrolls the folders when the click is on the sidebar's
// scrollbar (and starts dragging it), else switches to the clicked folder.
func (m *FolderInbox) clickSidebar(x, y int) tea.Cmd {
	if trackY, ok := m.sidebarPanel().HitScrollbar(x, y); ok {
		m.drag = folderDragSidebar
		m.setSidebarOffset(m.sidebarScroll.Press(trackY))
		return nil
	}
	idx := m.folderAt(y)
	if idx < 0 || idx == m.activeFolderIdx {
		return nil
	}
	m.activeFolderIdx = idx
	return m.switchFolder()
}

// handleMouseMotion sends motion with the left button held to the pane the
// button was pressed in, wherever the pointer is, so a scrollbar drag
// follows the pointer out of its pane. Motion without a button moves the
// hover. Motion never reaches the inbox's list model.
func (m *FolderInbox) handleMouseMotion(msg tea.MouseMotionMsg) tea.Cmd {
	if msg.Button == tea.MouseNone {
		m.Hover(msg.X, msg.Y)
		return nil
	}
	if msg.Button != tea.MouseLeft {
		return nil
	}
	switch m.drag {
	case folderDragSidebar:
		if m.sidebarScroll.Dragging() {
			top, _ := m.sidebarPanel().ScrollTrack()
			m.setSidebarOffset(m.sidebarScroll.Drag(msg.Y - top))
		}
	case folderDragInbox:
		return m.toInbox(msg)
	case folderDragPreview:
		return m.toPreview(msg)
	default:
	}
	return nil
}

// handleMouseRelease ends the drag: the release goes to the pane the button
// was pressed in, wherever the pointer is.
func (m *FolderInbox) handleMouseRelease(msg tea.MouseReleaseMsg) tea.Cmd {
	drag := m.drag
	m.drag = folderDragNone
	switch drag {
	case folderDragSidebar:
		m.sidebarScroll.Release()
	case folderDragInbox:
		return m.toInbox(msg)
	case folderDragPreview:
		return m.toPreview(msg)
	default:
	}
	return nil
}

// overlayListHit is where the move or jump overlay was drawn, for the
// mouse: the box, the window of folders it shows and its help row. View
// records it.
type overlayListHit struct {
	top, left, width  int // first item row and the box's columns
	first, count      int // list index of the first visible item, item count
	boxTop, boxHeight int // the box's rows
	// hintsX and hintsY are where the help row starts, and hints where its
	// hints are from there.
	hintsX, hintsY int
	hints          []hintHit
}

// inBox reports whether (x, y) is on the overlay's box.
func (h overlayListHit) inBox(x, y int) bool {
	return h.width > 0 && x >= h.left && x < h.left+h.width && y >= h.boxTop && y < h.boxTop+h.boxHeight
}

// itemAt returns the index of the folder drawn at (x, y), or -1.
func (h overlayListHit) itemAt(x, y int) int {
	row := y - h.top
	if !h.inBox(x, y) || row < 0 || row >= h.count {
		return -1
	}
	return h.first + row
}

// hintAt returns the index of the clickable hint drawn at (x, y) on the
// help row, or -1.
func (h overlayListHit) hintAt(x, y int) int {
	if !h.inBox(x, y) || y != h.hintsY {
		return -1
	}
	if hint := hintTarget(h.hints, x-h.hintsX); hint.kind == inboxTargetHint {
		return hint.index
	}
	return -1
}

// target is what the overlay draws at (x, y).
func (h overlayListHit) target(x, y int) folderTarget {
	if i := h.itemAt(x, y); i >= 0 {
		return folderTarget{kind: folderTargetOverlayItem, index: i}
	}
	if i := h.hintAt(x, y); i >= 0 {
		return folderTarget{kind: folderTargetOverlayHint, index: i}
	}
	return folderTarget{}
}

// hintPress is the key a left click on the overlay's help row presses, or
// "" when msg is no such click.
func (h overlayListHit) hintPress(msg tea.Msg) string {
	click, ok := msg.(tea.MouseClickMsg)
	if !ok || click.Button != tea.MouseLeft {
		return ""
	}
	if i := h.hintAt(click.X, click.Y); i >= 0 {
		return h.hints[i].Press
	}
	return ""
}

type overlayMouseAction int

const (
	overlayMouseNone overlayMouseAction = iota
	overlayMouseSelect
	overlayMouseActivate
	overlayMouseDismiss
)

// mouse maps a mouse event on an overlay list of total folders to an
// action. The wheel moves the selection, clicking a folder selects it
// (clicking the selected one activates it) and clicking outside the box
// dismisses the overlay, even when it lists no folders.
func (h overlayListHit) mouse(msg tea.Msg, selected, total int) (overlayMouseAction, int) {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if total == 0 {
			return overlayMouseNone, selected
		}
		switch msg.Button {
		case tea.MouseWheelDown:
			return overlayMouseSelect, min(selected+1, total-1)
		case tea.MouseWheelUp:
			return overlayMouseSelect, max(selected-1, 0)
		default:
		}
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft || h.width == 0 {
			return overlayMouseNone, selected
		}
		if !h.inBox(msg.X, msg.Y) {
			return overlayMouseDismiss, selected
		}
		idx := h.itemAt(msg.X, msg.Y)
		if idx < 0 || idx >= total {
			return overlayMouseNone, selected
		}
		if idx == selected {
			return overlayMouseActivate, idx
		}
		return overlayMouseSelect, idx
	}
	return overlayMouseNone, selected
}

// overlayList is a move or jump overlay to draw.
type overlayList struct {
	title string
	// head are rows above the folders (the jump overlay's filter input).
	head []string
	// items are the folder names and selected the one the keys act on.
	items    []string
	selected int
	// empty is shown in place of the folders when there are none.
	empty string
	// help are the hints of the help row.
	help []keyHint
}

// overlayTitle fits a translated "...:" prompt to a border title, which
// needs no colon.
func overlayTitle(text string) string {
	return strings.TrimRight(text, " :：")
}

// renderOverlayList draws an overlay as a panel centered over content: its
// head rows, a window of folders around the selection that fits the
// screen, and below a divider a help row of clickable hints. The folder rows
// span the panel's inner width, the text lines sit overlayPadX in from the
// borders. It records the geometry for the mouse before drawing, so the
// folder and the hint under the pointer are lit where they are drawn now.
func (m *FolderInbox) renderOverlayList(content string, o overlayList) string {
	helpLine, hits := renderHints(o.help, 0, -1)
	// inner is the width of the text lines, between the margins.
	inner := max(overlayMinInner, ansi.StringWidth(o.title)+4-2*overlayPadX, ansi.StringWidth(helpLine))
	for _, line := range o.head {
		inner = max(inner, ansi.StringWidth(line))
	}
	for _, name := range o.items {
		// A folder row spans the text lines and both margins.
		inner = max(inner, inboxRowLead+ansi.StringWidth(name)+inboxRowTrail-2*overlayPadX)
	}
	inner = max(1, min(inner, m.width-2-2*overlayPadX))
	if ansi.StringWidth(helpLine) > inner {
		_, hits = renderHints(o.help, inner, -1)
	}

	shown := max(1, min(max(1, len(o.items)), m.height-4-len(o.head)))
	start := 0
	if o.selected >= shown {
		start = o.selected - shown + 1
	}
	end := min(len(o.items), start+shown)
	// The head rows and the window of folders, then a divider and the help
	// row. A screen too short for the box cuts it from the bottom.
	divider := len(o.head) + shown
	box := Panel{Title: o.title, Focused: true, Width: inner + 2 + 2*overlayPadX, Height: min(m.height, divider+4), Dividers: []int{divider}}
	left, top := max(0, (m.width-box.Width)/2), max(0, (m.height-box.Height)/2)
	x, y, rowWidth, rows := box.Inner()
	m.overlayHit = overlayListHit{
		top: top + y + len(o.head), left: left, width: box.Width,
		first: start, count: min(end-start, max(0, rows-len(o.head))),
		boxTop: top, boxHeight: box.Height,
	}
	// Only a help row that is drawn has hints to click.
	if divider+1 < rows {
		m.overlayHit.hintsX, m.overlayHit.hintsY, m.overlayHit.hints = left+x+overlayPadX, top+y+divider+1, hits
	}

	hovered := folderTarget{}
	if m.pointer.inside {
		hovered = m.overlayHit.target(m.pointer.x, m.pointer.y)
	}
	margin := strings.Repeat(" ", overlayPadX)
	lines := make([]string, 0, box.Height)
	for _, line := range o.head {
		lines = append(lines, margin+line)
	}
	if len(o.items) == 0 {
		lines = append(lines, margin+inboxStyles.muted.Render(inboxFit(o.empty, inner)))
	}
	for i := start; i < end; i++ {
		lines = append(lines, overlayRow(o.items[i], rowWidth, i == o.selected, i == hovered.indexOf(folderTargetOverlayItem)))
	}
	for len(lines) < divider {
		lines = append(lines, "")
	}
	helpLine, _ = renderHints(o.help, inner, hovered.indexOf(folderTargetOverlayHint))
	lines = append(lines, "", margin+helpLine)
	box.Lines = lines
	return overlay.Center(content, box.Render(), m.width, m.height)
}

// overlayRow draws one folder of an overlay width cells wide, laid out like
// an email row: the selection marker, a blank mark cell and a space, the
// name and a blank last cell. The selected folder is marked and bold on the
// selection background, the hovered one on the hover background, across
// the whole row.
func overlayRow(name string, width int, selected, hovered bool) string {
	text := inboxFit(name, width-inboxRowLead-inboxRowTrail)
	if selected {
		text = inboxStyles.folderUnread.Render(text)
	}
	return paintRow(selectionMarker(selected)+"  "+text, width, selected, hovered)
}

// renderWithMoveOverlay draws the move overlay, listing the folders the
// email can move to, over content.
func (m *FolderInbox) renderWithMoveOverlay(content string) string {
	choices := m.moveFolderChoices(m.moveAccountID)
	if len(choices) == 0 {
		return content
	}
	title := t("folder_inbox.move_to_folder")
	if len(m.moveUIDs) > 1 {
		title = tn("folder_inbox.move_multiple", len(m.moveUIDs), map[string]any{
			keyCount: len(m.moveUIDs),
		})
	}
	names := make([]string, len(choices))
	for i, folder := range choices {
		names[i] = m.formatFolderName(folder)
	}
	return m.renderOverlayList(content, overlayList{
		title:    overlayTitle(title),
		items:    names,
		selected: m.moveTargetIdx,
		help:     hintsFromHelp(keybindHelp("folder_inbox.help")),
	})
}

// renderWithJumpOverlay draws the jump overlay over content: the filter
// input while there is one, then the matching folders, or a note that none
// match.
func (m *FolderInbox) renderWithJumpOverlay(content string) string {
	if len(m.folders) == 0 {
		return content
	}
	var head []string
	if m.jumpFilterInput.Focused() || m.jumpFilterInput.Value() != "" {
		m.jumpFilterInput.SetWidth(max(10, min(40, m.width-12)))
		head = []string{m.jumpFilterInput.View()}
	}
	indices := m.getJumpList()
	names := make([]string, len(indices))
	for i, folderIdx := range indices {
		names[i] = m.formatFolderName(m.folders[folderIdx])
	}
	return m.renderOverlayList(content, overlayList{
		title:    overlayTitle(t("folder_inbox.jump_to_folder")),
		head:     head,
		items:    names,
		selected: m.jumpTargetIdx,
		empty:    t("folder_inbox.no_matching_folders"),
		help:     m.jumpHelp(),
	})
}

// jumpHelp is the jump overlay's help: the keys of the filter input while
// it is focused, else those of the list.
func (m *FolderInbox) jumpHelp() []keyHint {
	cancel := helpItem("", cancelKey(), t("folder_inbox.hint_cancel"))
	if m.jumpFilterInput.Focused() {
		return hintsFromEntries([]helpEntry{
			helpItem("", keyEnter, t("folder_inbox.hint_apply_filter")),
			cancel,
		})
	}
	filter := helpItem("", filterKey(), t("folder_inbox.hint_filter_folders"))
	if m.jumpFilterInput.Value() != "" {
		filter = helpItem("", filterKey(), t("folder_inbox.hint_clear_filter"))
	}
	return hintsFromEntries([]helpEntry{
		filter,
		helpItem("", navArrowsLabel(), t("key_hints.navigate")),
		helpItem("", keyEnter, t("key_hints.jump")),
		cancel,
	})
}
