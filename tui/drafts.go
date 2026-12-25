package tui

import (
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// draftItem is a draft in the drafts list.
type draftItem struct {
	draft config.Draft
}

// FilterValue is what the list's filter matches: the draft's subject,
// recipients and body.
func (i draftItem) FilterValue() string {
	return i.draft.Subject + " " + i.draft.To + " " + i.draft.Body
}

// draftListItems wraps drafts as list items.
func draftListItems(drafts []config.Draft) []list.Item {
	items := make([]list.Item, len(drafts))
	for i, d := range drafts {
		items[i] = draftItem{draft: d}
	}
	return items
}

// Drafts screen geometry, in cells.
const (
	// draftRows is the rows a draft takes, its subject over its recipients,
	// and draftGap the blank rows between two drafts.
	draftRows = 2
	draftGap  = 1
	// draftRowLead is the cells before a row's text: the selection marker
	// and a space.
	draftRowLead = 2
	// draftsHeadRows is the rows of the panel above the drafts: the filter
	// row and the rule under it.
	draftsHeadRows = 2
)

// draftsFilterPrompt leads the filter row.
const draftsFilterPrompt = "/ "

// draftsMetaSeparator joins a draft's recipients and its age.
const draftsMetaSeparator = " · "

// draftDelegate draws drafts for the list model, which also uses it to work
// out how many drafts fit on a page. The screen draws the drafts of the page
// itself (see Drafts.View), with the one under the pointer in the hover
// colors; the delegate draws a draft in its selection state only.
type draftDelegate struct{}

// Height is the rows a draft takes.
func (d draftDelegate) Height() int { return draftRows }

// Spacing is the blank rows between two drafts.
func (d draftDelegate) Spacing() int { return draftGap }

// Update handles nothing: the screen handles the keys.
func (d draftDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

// Render draws the draft at index exactly as wide as the list.
func (d draftDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(draftItem)
	if !ok || m.Width() <= 0 {
		return
	}
	_, _ = io.WriteString(w, renderDraft(it.draft, m.Width(), index == m.Index(), false))
}

// renderDraft draws a draft as two rows exactly width cells wide, painted in
// the row's state: the subject in bold (a faint stand-in when it has none)
// over the recipients and how long ago the draft was saved.
func renderDraft(d config.Draft, width int, selected, hovered bool) string {
	room := max(0, width-draftRowLead)
	subject := lsStyles.bold.Render(fitLabel(d.Subject, room))
	if strings.TrimSpace(d.Subject) == "" {
		subject = lsStyles.faint.Render(fitLabel(t("drafts.no_subject"), room))
	}
	meta := lsStyles.faint
	if selected {
		// Faint text is hard to read on the selection color.
		meta = lsStyles.muted
	}
	marker := selectionMarker(selected) + " "
	return paintRow(marker+subject, width, selected, hovered) + "\n" +
		paintRow(marker+meta.Render(fitLabel(draftMeta(d), room)), width, selected, hovered)
}

// draftMeta is a draft's second row: its recipients and how long ago it was
// saved.
func draftMeta(d config.Draft) string {
	to := strings.TrimSpace(d.To)
	if to == "" {
		to = t("drafts.no_recipient")
	}
	meta := tpl("drafts.to", map[string]any{"to": to})
	if age := formatInboxDate(d.UpdatedAt, "", false); age != "" {
		meta += draftsMetaSeparator + age
	}
	return meta
}

// Drafts lists the saved drafts: open one to keep writing it, or delete it.
// The bubbles list holds the drafts, filters them and pages through them;
// the screen draws them.
type Drafts struct {
	list          list.Model
	drafts        []config.Draft
	width, height int
	confirmDelete bool
	selectedDraft *config.Draft
	clicks        clickTracker
	pointer       pointerPos
}

// NewDrafts creates the drafts screen. Until the first tea.WindowSizeMsg it
// lays the drafts out for the fallback screen size.
func NewDrafts(drafts []config.Draft) *Drafts {
	l := list.New(draftListItems(drafts), draftDelegate{}, 0, 0)
	// The screen draws the title, the filter, the position and the key help
	// itself, so the list's pages are exactly the rows it gives the drafts.
	l.SetShowTitle(false)
	l.SetShowFilter(false)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	l.FilterInput.Prompt = draftsFilterPrompt
	l.FilterInput.Placeholder = t("drafts.filter_placeholder")
	l.FilterInput.SetStyles(ThemedTextInputStyles())
	l.KeyMap.Quit.SetEnabled(false)

	m := &Drafts{list: l, drafts: drafts}
	m.resize()
	return m
}

// Init starts nothing.
func (m *Drafts) Init() tea.Cmd {
	return nil
}

// resize gives the list the rows the screen draws drafts in, so its pages
// hold exactly the drafts drawn, and the filter input the cells the filter
// row leaves it after the lead, the prompt and the cursor. The list would
// size the input by its own title style, below zero on the narrowest
// screens, where an input showing its placeholder panics.
func (m *Drafts) resize() {
	w, h := lsScreenSize(m.width, m.height)
	f := draftsGeometry(w, h)
	m.list.SetSize(f.listW, f.listRows)
	m.list.FilterInput.SetWidth(max(0, f.listW-draftRowLead-ansi.StringWidth(draftsFilterPrompt)-1))
}

// draftsFrame is the drafts screen laid out at its size. The view draws a
// frame and clicks and the pointer are mapped through the same frame, so
// what is drawn is what is hit. Building one reads the model and never
// changes it.
type draftsFrame struct {
	width, height int
	// panel holds the filter row, a rule and the drafts.
	panel Panel
	// filterY is the screen row of the filter row. The drafts are drawn in
	// the listW x listRows cells from screen cell (listX, listY).
	filterY                       int
	listX, listY, listW, listRows int
	// footer is the key help on the screen's last row.
	footer []keyHint
	// dialog is the open delete confirmation, if any.
	dialog *lsConfirmBox
}

// draftsGeometry lays out a w x h screen with drafts: the panel above the
// key help row, the filter row and a rule at the top of the panel and the
// drafts below them.
func draftsGeometry(w, h int) draftsFrame {
	f := draftsFrame{width: w, height: h}
	f.panel = Panel{Title: t("drafts.title"), Width: w, Height: max(0, h-1), Dividers: []int{1}}
	x, y, iw, ih := f.panel.Inner()
	f.filterY = y
	f.listX, f.listY = x, y+draftsHeadRows
	f.listW, f.listRows = iw, max(0, ih-draftsHeadRows)
	return f
}

// frame lays the screen out at its current size, with the selected draft's
// position in the panel's bottom border, where every list screen shows it.
// Without drafts the panel holds only a note (see noDraftsLines): no
// filter row and no rule under it.
func (m *Drafts) frame() draftsFrame {
	w, h := lsScreenSize(m.width, m.height)
	f := draftsGeometry(w, h)
	if len(m.drafts) == 0 {
		f.panel.Dividers = nil
	}
	if n := len(m.list.VisibleItems()); n > 0 {
		f.panel.Footer = fmt.Sprintf("%d/%d", m.list.Index()+1, n)
	}
	f.footer = m.footerHints()
	if m.confirmDelete && m.selectedDraft != nil {
		box := lsConfirm{Lines: []lsLine{
			{Text: t("drafts.delete_confirm"), Style: lsStyles.dangerBold},
			{Text: draftSubject(*m.selectedDraft), Style: lsStyles.muted},
		}}.layout(w, h)
		f.dialog = &box
	}
	return f
}

// draftSubject is a draft's subject, or the stand-in for a draft without
// one.
func draftSubject(d config.Draft) string {
	if strings.TrimSpace(d.Subject) == "" {
		return t("drafts.no_subject")
	}
	return d.Subject
}

// footerHints is the key help: how to finish the filter being typed, or
// how to move, open, delete and leave (or clear the filter first). Without
// drafts there is nothing to move to, open or delete: only the way back is
// left.
func (m *Drafts) footerHints() []keyHint {
	keys := m.list.KeyMap
	if m.list.FilterState() == list.Filtering {
		var hints []keyHint
		if h, ok := draftsBindingHint(keys.AcceptWhileFiltering, t("drafts.apply_filter")); ok {
			hints = append(hints, h)
		}
		if h, ok := draftsBindingHint(keys.CancelWhileFiltering, t("drafts.cancel_filter")); ok {
			hints = append(hints, h)
		}
		return hints
	}
	kb := config.Keybinds
	cancel := kbKey(kb.Global.Cancel, "esc")
	back := keyHint{Key: cancel, Desc: t("drafts.back"), Press: pressForLabel(cancel)}
	if m.list.FilterState() == list.FilterApplied {
		back.Desc = t("drafts.clear_filter")
	}
	if len(m.drafts) == 0 {
		return []keyHint{back}
	}
	nav := navArrowsLabel()
	open := kbKey(kb.Drafts.Open, keyEnter)
	del := kbKey(kb.Drafts.Delete, "d")
	return []keyHint{
		{Key: nav, Desc: t("key_hints.navigate"), Press: pressForLabel(nav)},
		{Key: open, Desc: t("drafts.open"), Press: pressForLabel(open)},
		{Key: del, Desc: t("drafts.delete"), Press: pressForLabel(del)},
		back,
	}
}

// draftsBindingHint is the hint for a key of the list, labelled desc, and
// false when the key is off.
func draftsBindingHint(b key.Binding, desc string) (keyHint, bool) {
	if !b.Enabled() || len(b.Keys()) == 0 {
		return keyHint{}, false
	}
	k := b.Keys()[0]
	return keyHint{Key: k, Desc: desc, Press: pressForLabel(k)}, true
}

// draftsTargetKind is the kind of thing under the pointer.
type draftsTargetKind int

const (
	draftsTargetNone draftsTargetKind = iota
	// draftsTargetDraft is a draft of the page, by its index among the
	// drafts the filter shows.
	draftsTargetDraft
	// draftsTargetFilter is the filter row: a click starts a filter.
	draftsTargetFilter
	// draftsTargetHint is a key hint of the footer.
	draftsTargetHint
	// draftsTargetDialog is a button of the delete confirmation.
	draftsTargetDialog
)

// draftsTarget is what lies under the pointer: its kind and which one.
type draftsTarget struct {
	kind  draftsTargetKind
	index int
}

// targetAt returns what frame f draws at screen cell (x, y). Only things a
// click acts on are targets: while a filter is typed, or when there are no
// drafts, only the key help is.
func (m *Drafts) targetAt(f draftsFrame, x, y int) draftsTarget {
	if x < 0 || y < 0 || x >= f.width || y >= f.height {
		return draftsTarget{}
	}
	if f.dialog != nil {
		if button := f.dialog.buttonAt(x, y); button >= 0 {
			return draftsTarget{kind: draftsTargetDialog, index: button}
		}
		return draftsTarget{}
	}
	if y == f.height-1 {
		_, hits := renderHints(f.footer, f.width-2, -1)
		if i := hintAt(hits, x-1); i >= 0 && hits[i].Press != "" {
			return draftsTarget{kind: draftsTargetHint, index: i}
		}
		return draftsTarget{}
	}
	if len(m.drafts) == 0 || m.list.FilterState() == list.Filtering || x < f.listX || x >= f.listX+f.listW {
		return draftsTarget{}
	}
	if y == f.filterY && m.list.KeyMap.Filter.Enabled() {
		return draftsTarget{kind: draftsTargetFilter}
	}
	if i, ok := m.draftAt(f, y); ok {
		return draftsTarget{kind: draftsTargetDraft, index: i}
	}
	return draftsTarget{}
}

// draftAt maps a screen row to the index (among the drafts the filter
// shows) of the draft drawn there. The rows between drafts and below the
// last draft of the page map to nothing.
func (m *Drafts) draftAt(f draftsFrame, y int) (int, bool) {
	row := y - f.listY
	if row < 0 || row >= f.listRows {
		return 0, false
	}
	slot, within := row/(draftRows+draftGap), row%(draftRows+draftGap)
	if within >= draftRows {
		return 0, false
	}
	total := len(m.list.VisibleItems())
	if slot >= m.list.Paginator.ItemsOnPage(total) {
		return 0, false
	}
	start, _ := m.list.Paginator.GetSliceBounds(total)
	return start + slot, true
}

// Hover highlights what lies under the pointer (see Hoverer), reporting a
// change only when the highlight drawn changes.
func (m *Drafts) Hover(x, y int) bool {
	f := m.frame()
	before := m.drawnHover(m.hoverTarget(f))
	if !m.pointer.set(x, y) {
		return false
	}
	return m.drawnHover(m.hoverTarget(f)) != before
}

// drawnHover is the hover drawn for target: none over the selected draft,
// whose selection colors win.
func (m *Drafts) drawnHover(target draftsTarget) draftsTarget {
	if target.kind == draftsTargetDraft && target.index == m.list.Index() {
		return draftsTarget{}
	}
	return target
}

// hoverTarget is what lies under the pointer in frame f.
func (m *Drafts) hoverTarget(f draftsFrame) draftsTarget {
	if !m.pointer.inside {
		return draftsTarget{}
	}
	return m.targetAt(f, m.pointer.x, m.pointer.y)
}

// PointerShape asks for the pointer hand over what a click acts on.
func (m *Drafts) PointerShape() string {
	if m.hoverTarget(m.frame()).kind == draftsTargetNone {
		return ""
	}
	return listScreenPointer
}

// handleClick acts on a left click: it answers the confirmation, presses
// the key of a hint, starts a filter, or selects a draft (and opens it on a
// double click).
func (m *Drafts) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	f := m.frame()
	target := m.targetAt(f, msg.X, msg.Y)
	switch target.kind {
	case draftsTargetDialog:
		return m.answerDelete(target.index == lsDialogYes)
	case draftsTargetHint:
		return hintPressCmd(f.footer[target.index].Press)
	case draftsTargetFilter:
		if keys := m.list.KeyMap.Filter.Keys(); len(keys) > 0 {
			return hintPressCmd(keys[0])
		}
	case draftsTargetDraft:
		return m.clickDraft(target.index)
	case draftsTargetNone:
	}
	return nil
}

// clickDraft selects draft i; the second click of a double click opens it.
func (m *Drafts) clickDraft(i int) tea.Cmd {
	m.list.Select(i)
	if !m.clicks.Double(i, time.Now()) {
		return nil
	}
	if it, ok := m.list.SelectedItem().(draftItem); ok {
		d := it.draft
		return func() tea.Msg { return OpenDraftMsg{Draft: d} }
	}
	return nil
}

// answerDelete closes the delete confirmation; yes deletes the draft.
func (m *Drafts) answerDelete(yes bool) tea.Cmd {
	draft := m.selectedDraft
	m.confirmDelete, m.selectedDraft = false, nil
	if !yes || draft == nil {
		return nil
	}
	id := draft.ID
	return func() tea.Msg { return DeleteSavedDraftMsg{DraftID: id} }
}

// Update handles the mouse, the screen size and the keys, and passes the
// rest (and the keys it leaves) to the list.
func (m *Drafts) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if !m.confirmDelete {
			switch msg.Button {
			case tea.MouseWheelDown:
				m.list.CursorDown()
			case tea.MouseWheelUp:
				m.list.CursorUp()
			default:
			}
		}
		return m, nil

	case tea.MouseClickMsg:
		return m, m.handleClick(msg)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil

	case tea.KeyPressMsg:
		if cmd, handled := m.handleKey(msg); handled {
			return m, cmd
		}

	case DraftDeletedMsg:
		if msg.Err == nil {
			m.removeDraft(msg.DraftID)
		}
		return m, nil
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// handleKey handles the keys of the confirmation and the screen's own keys,
// and reports false for the keys it leaves to the list (all of them while a
// filter is typed).
func (m *Drafts) handleKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	kb := config.Keybinds
	if m.confirmDelete {
		switch msg.String() {
		case "y", "Y":
			return m.answerDelete(true), true
		case "n", "N", kb.Global.Cancel:
			return m.answerDelete(false), true
		}
		return nil, true
	}
	if m.list.FilterState() == list.Filtering {
		return nil, false
	}
	switch msg.String() {
	case kb.Global.Cancel:
		// With a filter applied, the first cancel clears the filter; only an
		// unfiltered list leaves Drafts.
		if m.list.FilterState() == list.FilterApplied {
			m.list.ResetFilter()
			return nil, true
		}
		return func() tea.Msg { return GoToChoiceMenuMsg{} }, true
	case kb.Drafts.Open:
		if it, ok := m.list.SelectedItem().(draftItem); ok {
			d := it.draft
			return func() tea.Msg { return OpenDraftMsg{Draft: d} }, true
		}
	case kb.Drafts.Delete:
		if it, ok := m.list.SelectedItem().(draftItem); ok {
			m.confirmDelete = true
			m.selectedDraft = &it.draft
			return nil, true
		}
	}
	return nil, false
}

// removeDraft drops a deleted draft from the list.
func (m *Drafts) removeDraft(id string) {
	kept := make([]config.Draft, 0, len(m.drafts))
	for _, d := range m.drafts {
		if d.ID != id {
			kept = append(kept, d)
		}
	}
	m.SetDrafts(kept)
}

// View draws the screen at exactly its size: the drafts of the page in a
// panel above the key help, with what lies under the pointer highlighted
// and the delete confirmation over them, or a note in the panel when there
// are no drafts. It only reads the model.
func (m *Drafts) View() tea.View {
	f := m.frame()
	return tea.NewView(m.render(f, m.hoverTarget(f)))
}

// render draws frame f with target hover highlighted. A panel without
// rows (a one-row screen) draws none, so the key help lands on the row
// targetAt maps it to.
func (m *Drafts) render(f draftsFrame, hover draftsTarget) string {
	var rows []string
	if f.panel.Height > 0 {
		panel := f.panel
		if len(m.drafts) == 0 {
			panel.Lines = noDraftsLines(panel)
		} else {
			panel.Lines = append([]string{m.filterLine(f, hover), ""}, m.draftLines(f, hover)...)
		}
		rows = strings.Split(panel.Render(), "\n")
	}
	hint := -1
	if hover.kind == draftsTargetHint {
		hint = hover.index
	}
	footer, _ := renderHints(f.footer, f.width-2, hint)
	rows = append(rows, " "+footer)
	screen := strings.Join(fitLines(rows, f.width, f.height), "\n")
	if f.dialog != nil {
		button := -1
		if hover.kind == draftsTargetDialog {
			button = hover.index
		}
		screen = f.dialog.place(screen, button)
	}
	return screen
}

// filterLine draws the filter row: the filter being typed or applied, or,
// faint, how to start one.
func (m *Drafts) filterLine(f draftsFrame, hover draftsTarget) string {
	text := lsStyles.faint.Render(draftsFilterPrompt + m.list.FilterInput.Placeholder)
	if m.list.FilterState() != list.Unfiltered {
		text = m.list.FilterInput.View()
	}
	return paintRow(strings.Repeat(" ", draftRowLead)+text, f.listW, false, hover.kind == draftsTargetFilter)
}

// draftLines draws the drafts of the current page with a blank row between
// two, or says that the filter matches none.
func (m *Drafts) draftLines(f draftsFrame, hover draftsTarget) []string {
	items := m.list.VisibleItems()
	if len(items) == 0 {
		return []string{"", lsCenter(lsStyles.muted.Render(t("drafts.no_matches")), f.listW)}
	}
	start, end := m.list.Paginator.GetSliceBounds(len(items))
	lines := make([]string, 0, (end-start)*(draftRows+draftGap))
	for i := start; i < end; i++ {
		if i > start {
			lines = append(lines, make([]string, draftGap)...)
		}
		it, _ := items[i].(draftItem)
		hovered := hover == draftsTarget{kind: draftsTargetDraft, index: i}
		lines = append(lines, strings.Split(renderDraft(it.draft, f.listW, i == m.list.Index(), hovered), "\n")...)
	}
	return lines
}

// noDraftsLines are the rows of the panel of a user without drafts: a note
// saying so, muted and centred in the panel. How to go back is the key
// help under the panel, as on every list screen.
func noDraftsLines(panel Panel) []string {
	_, _, iw, ih := panel.Inner()
	note := lsWrap(t("drafts.empty"), iw)
	top := max(0, (ih-len(note))/2)
	lines := make([]string, top, top+len(note))
	for _, row := range note {
		lines = append(lines, lsCenter(lsStyles.muted.Render(row), iw))
	}
	return lines
}

// SetDrafts replaces the drafts listed.
func (m *Drafts) SetDrafts(drafts []config.Draft) {
	m.drafts = drafts
	m.list.SetItems(draftListItems(drafts))
}

// TakesText implements TextTaker.
func (m *Drafts) TakesText() bool { return m.list.FilterState() == list.Filtering }

// IsFilterActive reports whether the list filter is being typed or applied.
func (m *Drafts) IsFilterActive() bool {
	return m != nil && (m.list.FilterState() == list.Filtering || m.list.FilterState() == list.FilterApplied)
}
