package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// settingsTargetKind is the kind of thing under the pointer in the
// settings screen.
type settingsTargetKind int

const (
	settingsTargetNone settingsTargetKind = iota
	// settingsTargetMenu is a category of the menu.
	settingsTargetMenu
	// settingsTargetPreview is the content panel of a page the menu only
	// previews: a click opens the page.
	settingsTargetPreview
	// settingsTargetPreviewRow is a list entry of a page the menu only
	// previews (by its body row): a click opens the page and selects the
	// entry, as a click on it selects it once the page is open.
	settingsTargetPreviewRow
	// settingsTargetRow is a list entry, settingsTargetField a form field
	// and settingsTargetButton a form button (by its field).
	settingsTargetRow
	settingsTargetField
	settingsTargetButton
	// settingsTargetControl is a switch or a choice option drawn on a body
	// row (by the row, and the option's index on it).
	settingsTargetControl
	// settingsTargetScrollbar is the content panel's scrollbar.
	settingsTargetScrollbar
	// settingsTargetPageHint is a key hint of the page's help and
	// settingsTargetFooterHint one of the screen's footer.
	settingsTargetPageHint
	settingsTargetFooterHint
	// settingsTargetDialog is a button of the open confirmation.
	settingsTargetDialog
)

// settingsTarget is what lies under the pointer: its kind and which one
// (a category, list entry, field, hint or dialog button), and for a
// control which option of its row.
type settingsTarget struct {
	kind   settingsTargetKind
	index  int
	option int
}

// targetAt returns what the frame draws at screen cell (x, y). Only things
// a click acts on are targets.
func (m *Settings) targetAt(f settingsFrame, x, y int) settingsTarget {
	if x < 0 || y < 0 || x >= f.width || y >= f.height {
		return settingsTarget{}
	}
	if f.dialog != nil {
		if button := f.dialog.buttonAt(x, y); button >= 0 {
			return settingsTarget{kind: settingsTargetDialog, index: button}
		}
		return settingsTarget{}
	}
	if y == f.height-1 {
		return footerTarget(f.footer, f.width, x)
	}
	if x < f.contentX {
		return f.menuTargetAt(x, y)
	}
	if m.activePane != PaneContent {
		return f.previewTargetAt(x-f.contentX, y)
	}
	return f.contentTargetAt(m.bar, x-f.contentX, y)
}

// previewTargetAt returns what a page the menu only previews draws at cell
// (x, y) of the content panel. A click anywhere on it opens the page; one
// on a list entry also selects the entry, so the entries are targets of
// their own, lit up as in the open page.
func (f settingsFrame) previewTargetAt(x, y int) settingsTarget {
	ix, iy, iw, _ := f.content.Inner()
	col, row := x-ix, y-iy
	if i := f.start + row - f.bodyTop; f.page.rows && col >= 0 && col < iw && row >= f.bodyTop && i < f.end {
		return settingsTarget{kind: settingsTargetPreviewRow, index: i}
	}
	return settingsTarget{kind: settingsTargetPreview}
}

// footerTarget returns the key hint of the screen's footer, drawn from
// column 1 of a screen width cells wide, at column x.
func footerTarget(hints []keyHint, width, x int) settingsTarget {
	_, hits := renderHints(hints, width-2, -1)
	if i := hintAt(hits, x-1); i >= 0 && hits[i].Press != "" {
		return settingsTarget{kind: settingsTargetFooterHint, index: i}
	}
	return settingsTarget{}
}

// menuTargetAt returns the category at cell (x, y) of the menu panel.
func (f settingsFrame) menuTargetAt(x, y int) settingsTarget {
	ix, iy, iw, ih := f.menu.Inner()
	row := y - iy
	if x < ix || x >= ix+iw || row < 0 || row >= min(ih, settingsCategoryCount) {
		return settingsTarget{}
	}
	return settingsTarget{kind: settingsTargetMenu, index: row}
}

// contentTargetAt returns what the focused page draws at cell (x, y) of
// the content panel.
func (f settingsFrame) contentTargetAt(drag Scrollbar, x, y int) settingsTarget {
	if _, ok := f.scrollbarHit(drag, x, y); ok {
		return settingsTarget{kind: settingsTargetScrollbar}
	}
	ix, iy, iw, ih := f.content.Inner()
	col, row := x-ix, y-iy
	if col < 0 || col >= iw || row < 0 || row >= ih {
		return settingsTarget{}
	}
	if target, ok := f.bodyTargetAt(col, row); ok {
		return target
	}
	return f.helpTargetAt(col, row)
}

// scrollbarHit reports whether cell (x, y) of the content panel is on the
// drawn scrollbar, and which row of its track.
func (f settingsFrame) scrollbarHit(drag Scrollbar, x, y int) (int, bool) {
	bar := f.scrollbar(drag, false)
	return f.scrollPanel(&bar).HitScrollbar(x, y)
}

// bodyTargetAt returns what the body draws at inner cell (col, row), and
// false when the row is not a body row.
func (f settingsFrame) bodyTargetAt(col, row int) (settingsTarget, bool) {
	i := f.start + row - f.bodyTop
	if row < f.bodyTop || i >= f.end {
		return settingsTarget{}, false
	}
	p := f.page
	if buttons, ok := p.buttons[i]; ok {
		if button, ok := settingsButtonAt(buttons, col); ok {
			return settingsTarget{kind: settingsTargetButton, index: button.field}, true
		}
		return settingsTarget{}, true
	}
	if option := controlAt(p.controls[i], col); option >= 0 {
		return settingsTarget{kind: settingsTargetControl, index: i, option: option}, true
	}
	if p.rows {
		return settingsTarget{kind: settingsTargetRow, index: i}, true
	}
	if field, ok := p.fields[i]; ok {
		return settingsTarget{kind: settingsTargetField, index: field}, true
	}
	return settingsTarget{}, true
}

// helpTargetAt returns the page's key hint at inner cell (col, row).
func (f settingsFrame) helpTargetAt(col, row int) settingsTarget {
	line := row - f.helpTop
	if line < 0 || line >= len(f.help) {
		return settingsTarget{}
	}
	_, _, iw, _ := f.content.Inner()
	_, hits := renderHints(f.help[line], settingsTextWidth(iw), -1)
	i := hintAt(hits, col-settingsRowLead)
	if i < 0 || hits[i].Press == "" {
		return settingsTarget{}
	}
	for _, hints := range f.help[:line] {
		i += len(hints)
	}
	return settingsTarget{kind: settingsTargetPageHint, index: i}
}

// pageHint returns the page's key hint with flat index i.
func (f settingsFrame) pageHint(i int) keyHint {
	for _, hints := range f.help {
		if i < len(hints) {
			return hints[i]
		}
		i -= len(hints)
	}
	return keyHint{}
}

// settingsHover is the frame the pointer was last mapped through and what
// lies under the pointer in it. Settings keeps it while the model stays as
// it is, so pointer moves lay nothing out and PointerShape reuses what
// Hover found.
type settingsHover struct {
	frame  settingsFrame
	target settingsTarget
}

// hoverState returns the hover kept for the model as it is, laying the
// screen out first when the model changed since (see forgetHover).
func (m *Settings) hoverState() *settingsHover {
	if m.hover == nil {
		f := m.frame()
		m.hover = &settingsHover{frame: f, target: m.hoverTarget(f)}
	}
	return m.hover
}

// forgetHover drops the kept hover: the model changed, so the screen may be
// laid out differently.
func (m *Settings) forgetHover() {
	m.hover = nil
}

// Hover highlights what lies under the pointer (see Hoverer), reporting a
// change only when the highlight drawn changes. Pure motion also proves the
// mouse button is up, so it ends a scrollbar drag whose release was lost.
func (m *Settings) Hover(x, y int) bool {
	ended := m.bar.Release()
	h := m.hoverState()
	before := m.drawnHover(h.frame, h.target)
	if !m.pointer.set(x, y) {
		return ended
	}
	h.target = m.hoverTarget(h.frame)
	return ended || m.drawnHover(h.frame, h.target) != before
}

// drawnHover is the hover frame f draws for target: none for what draws no
// hover (a form field, the selected category or row, whose selection colors
// win, a focused button, which keeps its focus colors), and a list row for
// a switch on it, as the whole row lights up. Targets that draw the same
// map to the same value, so Hover can tell when the screen changes.
func (m *Settings) drawnHover(f settingsFrame, target settingsTarget) settingsTarget {
	switch target.kind {
	case settingsTargetField:
		return settingsTarget{}
	case settingsTargetMenu:
		if target.index == m.menuCursor {
			return settingsTarget{}
		}
	case settingsTargetRow, settingsTargetControl:
		if !f.page.rows {
			return target
		}
		if target.index == f.page.selected {
			return settingsTarget{}
		}
		return settingsTarget{kind: settingsTargetRow, index: target.index}
	case settingsTargetButton:
		if f.page.buttonFocused(target.index) {
			return settingsTarget{}
		}
	default:
	}
	return target
}

// hoverTarget is what lies under the pointer in frame f.
func (m *Settings) hoverTarget(f settingsFrame) settingsTarget {
	if !m.pointer.inside {
		return settingsTarget{}
	}
	return m.targetAt(f, m.pointer.x, m.pointer.y)
}

// PointerShape asks for the pointer hand over what a click acts on.
func (m *Settings) PointerShape() string {
	if m.hoverState().target.kind == settingsTargetNone {
		return ""
	}
	return listScreenPointer
}

// handleMouse handles the mouse messages Update receives: wheel, clicks
// and the scrollbar's drag and release.
func (m *Settings) handleMouse(msg tea.MouseMsg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		return m.handleWheel(msg)
	case tea.MouseClickMsg:
		return m.handleClick(msg)
	case tea.MouseMotionMsg:
		if m.bar.Dragging() {
			m.dragScrollbar(m.frame(), msg.Y)
		}
	case tea.MouseReleaseMsg:
		m.bar.Release()
	}
	return nil
}

// handleWheel scrolls the panel under the pointer one row per notch,
// whichever has the focus, and leaves the focus where it is. Over the menu
// it moves the category (see wheelMenu). Over a focused page it moves the
// list's cursor or scrolls the form; over a page the menu previews it
// scrolls the page without selecting anything in it.
func (m *Settings) handleWheel(msg tea.MouseWheelMsg) tea.Cmd {
	if m.dialogOpen() {
		return nil
	}
	var delta int
	switch msg.Button {
	case tea.MouseWheelDown:
		delta = 1
	case tea.MouseWheelUp:
		delta = -1
	default:
		return nil
	}
	f := m.frame()
	switch {
	case msg.X < 0 || msg.Y < 0 || msg.X >= f.width || msg.Y >= f.height-1:
		return nil
	case msg.X < f.contentX:
		return m.wheelMenu(delta)
	case m.activePane == PaneMenu:
		m.scrollWindow(f, f.start+delta)
		return nil
	}
	if cur, n := m.listCursor(); cur != nil {
		if n > 0 {
			*cur = max(0, min(n-1, *cur+delta))
		}
		return nil
	}
	m.scrollTo(f, f.start+delta)
	return nil
}

// wheelMenu moves the category delta rows for a wheel notch over the menu.
// While the menu has the focus it previews the category, as up and down
// do. While a page has it, the page gives way to the category's, opened
// as a click opens it, so the focus stays in the content panel; a page
// with a sub-form or prompt open (one that takes esc for itself) stays,
// so a stray notch cannot throw typed input away.
func (m *Settings) wheelMenu(delta int) tea.Cmd {
	next := max(0, min(settingsCategoryCount-1, m.menuCursor+delta))
	switch {
	case next == m.menuCursor:
		return nil
	case m.activePane == PaneMenu:
		m.menuCursor, m.activeCategory = next, SettingsCategory(next)
		return nil
	case m.contentHandlesEsc():
		return nil
	default:
		return m.openCategory(SettingsCategory(next))
	}
}

// handleClick acts on what the click hits: it opens a category, selects
// (click) or activates (double click) a list entry, focuses a form field,
// flips a switch or picks a choice option, presses a button or a key hint,
// answers the confirmation, or grabs the scrollbar.
func (m *Settings) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	f := m.frame()
	target := m.targetAt(f, msg.X, msg.Y)
	last := m.lastClickPos
	m.lastClickPos = pointerPos{x: msg.X, y: msg.Y, inside: true}
	if m.lastClickPos == last && f.dialog == nil && m.lastClickKey == f.page.key &&
		m.lastClickIdx == f.page.selected && time.Since(m.lastClickTime) < settingsDoubleClick {
		// Selecting the row showed its tip or preview, which may have
		// scrolled it away from the pointer: the second click is on it still.
		target = settingsTarget{kind: settingsTargetRow, index: m.lastClickIdx}
	}
	switch target.kind {
	case settingsTargetMenu:
		return m.openCategory(SettingsCategory(target.index))
	case settingsTargetPreview:
		return m.openCategory(m.activeCategory)
	case settingsTargetPreviewRow:
		open := m.openCategory(m.activeCategory)
		m.selectRow(target.index)
		// The click only opens the page: it is no half of a double click,
		// so a quick second click on the entry selects it again rather
		// than acting on it.
		m.lastClickTime = time.Time{}
		return open
	case settingsTargetRow:
		return m.clickRow(f.page.key, target.index)
	case settingsTargetField:
		return m.clickField(target.index)
	case settingsTargetControl:
		return m.clickControl(f.page, target.index, target.option)
	case settingsTargetButton:
		return m.clickButton(target.index)
	case settingsTargetScrollbar:
		m.pressScrollbar(f, msg.X, msg.Y)
	case settingsTargetPageHint:
		return hintPressCmd(f.pageHint(target.index).Press)
	case settingsTargetFooterHint:
		return hintPressCmd(f.footer[target.index].Press)
	case settingsTargetDialog:
		return m.answerDialog(target.index == lsDialogYes)
	default:
	}
	return nil
}

// clickRow selects list entry idx of the page; a second click on it
// within the double-click window activates it like enter.
func (m *Settings) clickRow(page string, idx int) tea.Cmd {
	if !m.selectRow(idx) {
		return nil
	}
	now := time.Now()
	double := page == m.lastClickKey && idx == m.lastClickIdx &&
		now.Sub(m.lastClickTime) < settingsDoubleClick
	m.lastClickTime, m.lastClickKey, m.lastClickIdx = now, page, idx
	if !double {
		return nil
	}
	m.lastClickTime = time.Time{} // a third click starts a new pair
	_, cmd := m.updateKeyPress(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

// selectRow moves the cursor of the active list page to entry idx, as a
// click on the entry does, and reports false when the page is no list or
// has no such entry.
func (m *Settings) selectRow(idx int) bool {
	cur, n := m.listCursor()
	if cur == nil || idx >= n {
		return false
	}
	*cur = idx
	return true
}

// clickField focuses form field i. Only a click on the field's switch or
// choice option changes its value (see clickControl).
func (m *Settings) clickField(i int) tea.Cmd {
	switch m.activeCategory {
	case CategoryAccounts:
		if !m.isCryptoConfig || !m.cryptoAccountValid() {
			return nil
		}
		return m.cryptoSetFocus(i)
	case CategoryEncryption:
		return m.encryptionSetFocus(i)
	case CategoryGeneral, CategoryTheme, CategoryMailingLists, CategoryPlugins, CategoryContacts:
		return nil
	default:
		return nil
	}
}

// clickControl acts on control number option of those drawn on the given
// body row of page p: a single click flips a switch or picks a choice
// option on every settings page, after selecting the row (or focusing the
// field) the control belongs to.
func (m *Settings) clickControl(p settingsPage, row, option int) tea.Cmd {
	// The click is no half of a double click on the row's label.
	m.lastClickTime = time.Time{}
	switch m.activeCategory {
	case CategoryGeneral:
		m.generalCursor = row
		_, cmd := m.handleGeneralOption(row, "space")
		return cmd
	case CategoryPlugins:
		m.pluginSettingCursor = row
		_, cmd := m.updatePluginSettings(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		return cmd
	case CategoryAccounts:
		field, ok := p.fields[row]
		if !ok || !m.isCryptoConfig || !m.cryptoAccountValid() {
			return nil
		}
		cmd := m.cryptoSetFocus(field)
		m.cryptoPick(option)
		return cmd
	case CategoryTheme, CategoryMailingLists, CategoryEncryption, CategoryContacts:
		return nil
	default:
		return nil
	}
}

// clickButton focuses the form button of field i and presses it.
func (m *Settings) clickButton(i int) tea.Cmd {
	switch m.activeCategory {
	case CategoryAccounts:
		if !m.isCryptoConfig || !m.cryptoAccountValid() {
			return nil
		}
		m.cryptoSetFocus(i)
		return m.cryptoHandleEnter()
	case CategoryEncryption:
		focus := m.encryptionSetFocus(i)
		_, press := m.updateEncryption(tea.KeyPressMsg{Code: tea.KeyEnter})
		return tea.Batch(focus, press)
	case CategoryGeneral, CategoryTheme, CategoryMailingLists, CategoryPlugins, CategoryContacts:
		return nil
	default:
		return nil
	}
}

// answerDialog answers the open confirmation as y or n would.
func (m *Settings) answerDialog(yes bool) tea.Cmd {
	key := tea.KeyPressMsg{Code: 'n', Text: "n"}
	if yes {
		key = tea.KeyPressMsg{Code: 'y', Text: "y"}
	}
	_, cmd := m.updateKeyPress(key)
	return cmd
}

// pressScrollbar starts dragging the content's scrollbar at cell (x, y);
// a press on the track jumps there first.
func (m *Settings) pressScrollbar(f settingsFrame, x, y int) {
	trackY, ok := f.scrollbarHit(m.bar, x-f.contentX, y)
	if !ok {
		return
	}
	m.syncBar(f)
	m.scrollTo(f, m.bar.Press(trackY))
}

// dragScrollbar follows a drag of the scrollbar to screen row y.
func (m *Settings) dragScrollbar(f settingsFrame, y int) {
	m.syncBar(f)
	top, _ := f.scrollPanel(&m.bar).ScrollTrack()
	m.scrollTo(f, m.bar.Drag(y-top))
}

// syncBar sizes the model's scrollbar, which keeps the drag state, to the
// frame's body window.
func (m *Settings) syncBar(f settingsFrame) {
	bar := f.scrollbar(m.bar, m.bar.Hovered())
	f.scrollPanel(&bar).ScrollTrack()
	m.bar = bar
}

// scrollTo shows the page's body from row offset on, as the scrollbar or
// the wheel asks. On a list the cursor moves along into the rows shown, as
// in the other lists, so the next key or wheel notch moves on from there; a
// form keeps its focus where it is and stays scrolled until the focus
// moves.
func (m *Settings) scrollTo(f settingsFrame, offset int) {
	p := f.page
	offset = max(0, min(offset, p.bodyLen-f.avail))
	if cur, n := m.listCursor(); cur != nil && n > 0 && f.avail > 0 {
		*cur = max(offset, min(*cur, offset+f.avail-1, n-1))
		m.storeWindow(p.key, settingsScroll{offset: offset, focusTop: *cur, focusBot: *cur})
		return
	}
	m.scrollWindow(f, offset)
}

// scrollWindow shows the page's body from row offset on and moves nothing
// else: the page stays scrolled there until its focus moves.
func (m *Settings) scrollWindow(f settingsFrame, offset int) {
	p := f.page
	offset = max(0, min(offset, p.bodyLen-f.avail))
	m.storeWindow(p.key, settingsScroll{offset: offset, focusTop: p.focusTop, focusBot: p.focusBot})
}

// storeWindow remembers the window of page key.
func (m *Settings) storeWindow(key string, window settingsScroll) {
	if m.scroll == nil {
		m.scroll = make(map[string]settingsScroll)
	}
	m.scroll[key] = window
}

// storeScroll remembers the window the page is shown with, so the next
// layout scrolls from there. Update calls it before and after every
// message: before, in case the state changed outside Update (RestoreState);
// after, to keep the window the message led to.
func (m *Settings) storeScroll() {
	f := m.frame()
	m.storeWindow(f.page.key, settingsScroll{offset: f.start, focusTop: f.page.focusTop, focusBot: f.page.focusBot})
}
