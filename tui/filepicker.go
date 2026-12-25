package tui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// FilePicker browses the file system to pick a file to attach.
type FilePicker struct {
	cursor      int
	offset      int // first visible item
	currentPath string
	items       []fs.DirEntry
	itemSizes   map[string]string
	width       int
	height      int
	showHidden  bool
	pathInput   textinput.Model
	editingPath bool
	mouse       pickerMouse
}

// NewFilePicker creates a file picker showing startPath.
func NewFilePicker(startPath string) *FilePicker {
	pi := textinput.New()
	pi.Placeholder = t("filepicker.go_to_placeholder")
	pi.Prompt = t("filepicker.go_to") + " "
	pi.CharLimit = 512
	pi.SetStyles(ThemedTextInputStyles())

	fp := &FilePicker{
		currentPath: startPath,
		itemSizes:   make(map[string]string),
		pathInput:   pi,
	}
	fp.readDir()
	fp.resize()
	return fp
}

func (m *FilePicker) readDir() {
	m.cursor = 0
	m.offset = 0
	m.mouse.clicks = clickTracker{}
	files, err := os.ReadDir(m.currentPath)
	if err != nil {
		m.items = []fs.DirEntry{}
		m.itemSizes = make(map[string]string)
		return
	}
	if !m.showHidden {
		filtered := files[:0]
		for _, f := range files {
			if !strings.HasPrefix(f.Name(), ".") {
				filtered = append(filtered, f)
			}
		}
		files = filtered
	}
	m.items = files
	m.itemSizes = make(map[string]string, len(files))
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		if info, err := f.Info(); err == nil {
			m.itemSizes[filepath.Join(m.currentPath, f.Name())] = tfs(info.Size())
		}
	}
}

// selectName moves the cursor to the entry called name, if listed.
func (m *FilePicker) selectName(name string) bool {
	for i, item := range m.items {
		if item.Name() == name {
			m.cursor = i
			return true
		}
	}
	return false
}

// Init starts nothing.
func (m *FilePicker) Init() tea.Cmd {
	return nil
}

// TakesText implements TextTaker.
func (m *FilePicker) TakesText() bool { return m.editingPath }

// resize fits the path input to the input row.
func (m *FilePicker) resize() {
	w, h := lsScreenSize(m.width, m.height)
	m.pathInput.SetWidth(pickerInputWidth(pickerGeometry(w, h, "", nil), m.pathInput.Prompt))
}

// Update handles the message, then scrolls the list as far as needed to
// keep the cursor in view.
func (m *FilePicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	m.offset, _ = pickerWindowOf(m.offset, m.cursor, len(m.items), m.frame().listRows)
	return m, cmd
}

// update handles the size, the mouse and the keys.
func (m *FilePicker) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resize()

	case tea.MouseWheelMsg:
		if !m.editingPath {
			m.cursor = pickerWheel(msg, m.cursor, len(m.items))
		}

	case tea.MouseClickMsg:
		return m.handleClick(msg)

	case tea.MouseMotionMsg:
		f := m.frame()
		if offset, ok := m.mouse.drag(f, msg.Y); ok {
			m.offset, m.cursor = pickerScroll(offset, m.cursor, len(m.items), f.listRows)
		}

	case tea.MouseReleaseMsg:
		m.mouse.bar.Release()

	case tea.KeyPressMsg:
		if m.editingPath {
			return m.updatePathInput(msg)
		}
		return m.handleKey(msg)

	default: // pasted text
		if m.editingPath {
			var cmd tea.Cmd
			m.pathInput, cmd = m.pathInput.Update(msg)
			return cmd
		}
	}
	return nil
}

// handleKey handles a key while browsing.
func (m *FilePicker) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "up", "k":
		if len(m.items) > 0 {
			m.cursor = (m.cursor - 1 + len(m.items)) % len(m.items)
		}
	case keyDown, "j":
		if len(m.items) > 0 {
			m.cursor = (m.cursor + 1) % len(m.items)
		}
	case "/":
		m.editingPath = true
		m.pathInput.Focus()
	case "~":
		if home, err := os.UserHomeDir(); err == nil {
			m.currentPath = home
			m.readDir()
		}
	case "h":
		m.showHidden = !m.showHidden
		m.readDir()
	case keyEnter:
		return m.openSelected()
	case "backspace":
		parentDir := filepath.Dir(m.currentPath)
		if parentDir != m.currentPath {
			m.currentPath = parentDir
			m.readDir()
		}
	case "esc", "q":
		return func() tea.Msg { return CancelFilePickerMsg{} }
	}
	return nil
}

// updatePathInput handles keys while the "Go to:" path input is open: enter
// jumps to the typed directory (or to a typed file's directory, selecting
// the file), esc closes the input.
func (m *FilePicker) updatePathInput(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case keyEnter:
		path := m.pathInput.Value()
		m.editingPath = false
		m.pathInput.Blur()
		m.pathInput.SetValue("")
		if path != "" {
			m.goToPath(path)
		}
		return nil
	case "esc":
		m.editingPath = false
		m.pathInput.Blur()
		m.pathInput.SetValue("")
		return nil
	}
	var cmd tea.Cmd
	m.pathInput, cmd = m.pathInput.Update(msg)
	return cmd
}

// goToPath shows the directory at path, or the directory containing the file
// at path with that file selected. Unknown paths are ignored.
func (m *FilePicker) goToPath(path string) {
	// Expand ~ to home dir
	if strings.HasPrefix(path, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[1:])
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.IsDir() {
		m.currentPath = path
		m.readDir()
		return
	}
	// It's a file — navigate to its parent and select it
	m.currentPath = filepath.Dir(path)
	m.readDir()
	name := filepath.Base(path)
	if !m.selectName(name) && strings.HasPrefix(name, ".") {
		m.showHidden = true
		m.readDir()
		m.selectName(name)
	}
}

// openSelected enters the highlighted directory, or picks the highlighted
// file.
func (m *FilePicker) openSelected() tea.Cmd {
	if m.cursor < 0 || m.cursor >= len(m.items) {
		return nil
	}
	selectedItem := m.items[m.cursor]
	newPath := filepath.Join(m.currentPath, selectedItem.Name())
	if selectedItem.IsDir() {
		m.currentPath = newPath
		m.readDir()
		return nil
	}
	return func() tea.Msg {
		return FileSelectedMsg{Paths: []string{newPath}}
	}
}

// help is the key help: how to finish the path being typed, or how to
// browse.
func (m *FilePicker) help() string {
	if m.editingPath {
		return t("filepicker.go_to_help")
	}
	return tpl("filepicker.help", map[string]any{"hidden": hiddenToggleLabel(m.showHidden)})
}

// frame lays the picker out at its current size.
func (m *FilePicker) frame() pickerFrame {
	w, h := lsScreenSize(m.width, m.height)
	f := pickerGeometry(w, h, t("filepicker.title"), hintsFromHelp(m.help()))
	f.setWindow(m.offset, m.cursor, len(m.items))
	return f
}

// handleClick acts on a left click: it presses the key of a hint, opens
// the path input, scrolls with the scrollbar, or selects an entry (and
// opens it on a double click).
func (m *FilePicker) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	f := m.frame()
	target := f.targetAt(msg.X, msg.Y, m.editingPath)
	switch target.kind {
	case pickerTargetHint:
		return hintPressCmd(f.hints[target.index].Press)
	case pickerTargetInput:
		return hintPressCmd("/")
	case pickerTargetScrollbar:
		m.offset, m.cursor = pickerScroll(m.mouse.press(f, msg.Y), m.cursor, len(m.items), f.listRows)
	case pickerTargetEntry:
		m.cursor = target.index
		if m.mouse.clicks.Double(target.index, time.Now()) {
			return m.openSelected()
		}
	case pickerTargetNone:
	}
	return nil
}

// Hover highlights what lies under the pointer (see Hoverer).
func (m *FilePicker) Hover(x, y int) bool {
	return m.mouse.hover(m.frame(), m.editingPath, x, y)
}

// PointerShape asks for the pointer hand over what a click acts on.
func (m *FilePicker) PointerShape() string {
	return m.mouse.shape(m.frame(), m.editingPath)
}

// View draws the picker at exactly its size: the directory, the path input
// and the entries in a panel, and the key help. It only reads the model.
func (m *FilePicker) View() tea.View {
	f := m.frame()
	hover := m.mouse.target(f, m.editingPath)
	input := "  " + m.pathInput.View()
	if !m.editingPath {
		input = paintRow("  "+lsStyles.faint.Render("/ "+t("filepicker.go_to_hint")), f.listW, false, hover.kind == pickerTargetInput)
	}
	head := []string{pickerPathLine(m.currentPath, f.listW), input}

	var entries []string
	if len(m.items) == 0 {
		entries = pickerNote(t("filepicker.empty_dir"), f.listW)
	}
	for i := f.start; i < f.end; i++ {
		hovered := hover == pickerTarget{kind: pickerTargetEntry, index: i}
		entries = append(entries, m.entryRow(i, f.listW, hovered))
	}
	return tea.NewView(f.render(head, entries, m.mouse.bar, hover))
}

// entryRow draws entry i as one row exactly width cells wide: a directory's
// name in the directory color, or a file's name with its size flush right
// when there is room for both.
func (m *FilePicker) entryRow(i, width int, hovered bool) string {
	item := m.items[i]
	selected := i == m.cursor
	room := max(0, width-pickerRowLead)
	nameStyle := lipgloss.NewStyle().Bold(selected)
	if item.IsDir() {
		name := lsStyles.directory.Bold(selected).Render(fitLabel(item.Name()+"/", room))
		return paintRow(selectionMarker(selected)+" "+name, width, selected, hovered)
	}
	size := m.itemSizes[filepath.Join(m.currentPath, item.Name())]
	sizeW := ansi.StringWidth(size)
	if size == "" || room < sizeW+pickerSizeGap+pickerMinName {
		size, sizeW = "", 0
	}
	name := fitLabel(item.Name(), room-sizeW-min(sizeW, pickerSizeGap))
	row := selectionMarker(selected) + " " + nameStyle.Render(name)
	if size != "" {
		row += strings.Repeat(" ", room-ansi.StringWidth(name)-sizeW) + lsStyles.faint.Render(size)
	}
	return paintRow(row, width, selected, hovered)
}

// pickerNote draws text in place of the entries: faint, set in from the
// row lead and wrapped to rows width cells wide.
func pickerNote(text string, width int) []string {
	rows := lsWrap(text, max(1, width-pickerRowLead))
	for i, row := range rows {
		rows[i] = "  " + lsStyles.faint.Render(row)
	}
	return rows
}

// hiddenToggleLabel describes what the hidden-files key does next.
func hiddenToggleLabel(showing bool) string {
	if showing {
		return t("filepicker.hide_hidden")
	}
	return t("filepicker.show_hidden")
}

// Picker geometry, in cells.
const (
	// pickerHeadRows is the rows above the rule: the directory and the
	// input row.
	pickerHeadRows = 2
	// pickerRowLead is the cells before an entry's name: the selection
	// marker and a space.
	pickerRowLead = 2
	// pickerSizeGap is the least room between a file's name and its size,
	// and pickerMinName the least room for the name before the size gives
	// way.
	pickerSizeGap = 2
	pickerMinName = 8
)

// pickerFrame is a file picker laid out at its size: a panel titled with
// what is picked holding the directory and an input row, and under a rule
// the entries of the directory; the key help takes the screen's last row,
// or its last two when it does not fit on one. The pickers draw a frame and
// map the mouse through it, so what is drawn is what is hit. Building one
// never changes the picker.
type pickerFrame struct {
	width, height int
	panel         Panel
	// inputY is the screen row of the input row. The entries are drawn in
	// the listW x listRows cells from screen cell (listX, listY), entries
	// start..end of total.
	inputY                        int
	listX, listY, listW, listRows int
	start, end, total             int
	// cursor is the selected entry, which draws no hover.
	cursor int
	// hints is the key help, drawn as hintLines from screen row hintsY on.
	hints     []keyHint
	hintLines [][]keyHint
	hintsY    int
}

// pickerGeometry lays out a w x h picker titled title, with the key help
// hints at the bottom.
func pickerGeometry(w, h int, title string, hints []keyHint) pickerFrame {
	f := pickerFrame{width: w, height: h, hints: hints, hintLines: lsFooterLines(hints, w-2)}
	f.hintsY = max(0, h-len(f.hintLines))
	f.panel = Panel{Title: title, Width: w, Height: f.hintsY, Dividers: []int{pickerHeadRows}, ScrollTop: pickerHeadRows + 1}
	x, y, iw, ih := f.panel.Inner()
	f.inputY = y + 1
	f.listX, f.listY, f.listW, f.listRows = x, y+pickerHeadRows+1, iw, max(0, ih-pickerHeadRows-1)
	return f
}

// setWindow puts the entries on screen in the frame, from offset on but
// with the cursor in view, and the cursor's position in the panel's bottom
// border, where every list screen shows it.
func (f *pickerFrame) setWindow(offset, cursor, total int) {
	f.total, f.cursor = total, cursor
	f.start, f.end = pickerWindowOf(offset, cursor, total, f.listRows)
	if total > 0 {
		f.panel.Footer = fmt.Sprintf("%d/%d", cursor+1, total)
	}
}

// pickerInputWidth is the width of a text input with prompt in the input
// row of frame f.
func pickerInputWidth(f pickerFrame, prompt string) int {
	return max(1, f.listW-pickerRowLead-ansi.StringWidth(prompt)-1)
}

// pickerTargetKind is the kind of thing under the pointer in a picker.
type pickerTargetKind int

const (
	pickerTargetNone pickerTargetKind = iota
	// pickerTargetEntry is an entry of the directory, by its index.
	pickerTargetEntry
	// pickerTargetInput is the input row: a click starts typing in it.
	pickerTargetInput
	// pickerTargetScrollbar is the entries' scrollbar.
	pickerTargetScrollbar
	// pickerTargetHint is a key hint of the footer.
	pickerTargetHint
)

// pickerTarget is what lies under the pointer: its kind and which one.
type pickerTarget struct {
	kind  pickerTargetKind
	index int
}

// targetAt returns what frame f draws at screen cell (x, y). Only things a
// click acts on are targets: while the input row is typed in, only the key
// help is.
func (f pickerFrame) targetAt(x, y int, typing bool) pickerTarget {
	if x < 0 || y < 0 || x >= f.width || y >= f.height {
		return pickerTarget{}
	}
	if y >= f.hintsY {
		line := y - f.hintsY
		_, hits := renderHints(f.hintLines[line], f.width-2, -1)
		if i := hintAt(hits, x-1); i >= 0 && hits[i].Press != "" {
			return pickerTarget{kind: pickerTargetHint, index: f.hintIndex(line, i)}
		}
		return pickerTarget{}
	}
	if typing {
		return pickerTarget{}
	}
	bar := f.scrollbar(Scrollbar{}, false)
	if _, ok := f.scrollPanel(&bar).HitScrollbar(x, y); ok {
		return pickerTarget{kind: pickerTargetScrollbar}
	}
	if x < f.listX || x >= f.listX+f.listW {
		return pickerTarget{}
	}
	if y == f.inputY {
		return pickerTarget{kind: pickerTargetInput}
	}
	if row := y - f.listY; row >= 0 && row < min(f.listRows, f.end-f.start) {
		return pickerTarget{kind: pickerTargetEntry, index: f.start + row}
	}
	return pickerTarget{}
}

// hintIndex is the index in f.hints of hint i of footer line line.
func (f pickerFrame) hintIndex(line, i int) int {
	for _, l := range f.hintLines[:line] {
		i += len(l)
	}
	return i
}

// scrollbar returns the entries' scrollbar for the frame, with the drag
// state of drag and the hover state.
func (f pickerFrame) scrollbar(drag Scrollbar, hovered bool) Scrollbar {
	bar := drag
	bar.Total, bar.Visible, bar.Offset = f.total, f.listRows, f.start
	bar.SetHovered(hovered)
	return bar
}

// scrollPanel returns the panel with bar drawn on its right border beside
// the entries.
func (f pickerFrame) scrollPanel(bar *Scrollbar) Panel {
	panel := f.panel
	panel.Scroll, panel.ScrollRows = bar, f.listRows
	return panel
}

// render draws the frame: the head rows above the rule, the entry rows
// below it with the scrollbar beside them, and the key help, with hover
// highlighted. A panel without rows (on a screen no taller than the key
// help) draws none, so the key help starts on row hintsY, where targetAt
// maps it.
func (f pickerFrame) render(head, entries []string, drag Scrollbar, hover pickerTarget) string {
	var rows []string
	if f.panel.Height > 0 {
		bar := f.scrollbar(drag, hover.kind == pickerTargetScrollbar)
		panel := f.scrollPanel(&bar)
		panel.Lines = append(append(head, ""), entries...)
		rows = strings.Split(panel.Render(), "\n")
	}
	for line, hints := range f.hintLines {
		hint := -1
		if first := f.hintIndex(line, 0); hover.kind == pickerTargetHint && hover.index >= first && hover.index < first+len(hints) {
			hint = hover.index - first
		}
		footer, _ := renderHints(hints, f.width-2, hint)
		rows = append(rows, " "+footer)
	}
	return strings.Join(fitLines(rows, f.width, f.height), "\n")
}

// pickerMouse is a picker's mouse state: the pointer, the scrollbar's drag
// and the clicks that make a double click.
type pickerMouse struct {
	pointer pointerPos
	bar     Scrollbar
	clicks  clickTracker
}

// target is what lies under the pointer in frame f.
func (pm *pickerMouse) target(f pickerFrame, typing bool) pickerTarget {
	if !pm.pointer.inside {
		return pickerTarget{}
	}
	return f.targetAt(pm.pointer.x, pm.pointer.y, typing)
}

// hover moves the pointer to (x, y) over frame f and reports whether that
// changes what is drawn. Pure motion also proves the mouse button is up, so
// it ends a scrollbar drag whose release was lost.
func (pm *pickerMouse) hover(f pickerFrame, typing bool, x, y int) bool {
	ended := pm.bar.Release()
	before := f.drawnHover(pm.target(f, typing))
	if !pm.pointer.set(x, y) {
		return ended
	}
	return ended || f.drawnHover(pm.target(f, typing)) != before
}

// drawnHover is the hover frame f draws for target: none over the selected
// entry, whose selection colors win.
func (f pickerFrame) drawnHover(target pickerTarget) pickerTarget {
	if target.kind == pickerTargetEntry && target.index == f.cursor {
		return pickerTarget{}
	}
	return target
}

// shape is the pointer shape over frame f: the hand over what a click acts
// on.
func (pm *pickerMouse) shape(f pickerFrame, typing bool) string {
	if pm.target(f, typing).kind == pickerTargetNone {
		return ""
	}
	return listScreenPointer
}

// press starts a scrollbar drag at screen row y of frame f and returns the
// offset to show.
func (pm *pickerMouse) press(f pickerFrame, y int) int {
	bar := f.scrollbar(pm.bar, true)
	top, _ := f.scrollPanel(&bar).ScrollTrack()
	offset := bar.Press(y - top)
	pm.bar = bar
	return offset
}

// drag follows a scrollbar drag to screen row y of frame f, returning the
// offset to show, and false when no drag is under way.
func (pm *pickerMouse) drag(f pickerFrame, y int) (int, bool) {
	if !pm.bar.Dragging() {
		return 0, false
	}
	bar := f.scrollbar(pm.bar, true)
	top, _ := f.scrollPanel(&bar).ScrollTrack()
	offset := bar.Drag(y - top)
	pm.bar = bar
	return offset, true
}

// pickerScroll shows a list of n entries from offset on in visible rows, as
// the scrollbar asks, moving the cursor along when it would leave the
// screen. It returns the clamped offset and the cursor.
func pickerScroll(offset, cursor, n, visible int) (int, int) {
	visible = max(1, visible)
	offset = max(0, min(offset, n-visible))
	return offset, max(offset, min(cursor, offset+visible-1))
}

// pickerPathLine renders a directory path indented and muted, keeping its
// end (the most specific part) when it is too long for the row.
func pickerPathLine(path string, width int) string {
	const indent = "  "
	if width <= 0 || ansi.StringWidth(indent+path) <= width {
		return indent + lsStyles.muted.Render(path)
	}
	keep := width - len(indent)
	if keep < 2 {
		return ansi.Truncate(indent+path, width, "…")
	}
	return indent + lsStyles.muted.Render(ansi.TruncateLeft(path, ansi.StringWidth(path)-keep+1, "…"))
}

// pickerWheel moves a list cursor one entry per wheel notch, without
// wrapping around.
func pickerWheel(msg tea.MouseWheelMsg, cursor, n int) int {
	if n == 0 {
		return cursor
	}
	switch msg.Button {
	case tea.MouseWheelDown:
		return min(n-1, cursor+1)
	case tea.MouseWheelUp:
		return max(0, cursor-1)
	default:
		return cursor
	}
}

// pickerWindowOf returns the range of a list of n entries to draw in
// visible rows: from offset on, moved only as far as needed to keep the
// cursor on screen.
func pickerWindowOf(offset, cursor, n, visible int) (start, end int) {
	visible = max(1, visible)
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+visible {
		offset = cursor - visible + 1
	}
	offset = max(0, min(offset, n-visible))
	return offset, min(n, offset+visible)
}
