package tui

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// SaveFileSelectedMsg is emitted when the user confirms a save path.
type SaveFileSelectedMsg struct {
	Path string
}

// SaveFilePicker is a TUI file browser for choosing a save location.
// Unlike FilePicker, it lets the user navigate directories and type a
// filename to save to (rather than selecting an existing file).
type SaveFilePicker struct {
	cursor          int
	offset          int // first visible directory
	currentPath     string
	items           []fs.DirEntry
	width           int
	height          int
	showHidden      bool
	filenameInput   textinput.Model
	editingFilename bool
	mouse           pickerMouse
}

// NewSaveFilePicker creates a save file picker starting at the given directory
// with an optional suggested filename.
func NewSaveFilePicker(startDir string, suggestedFilename string) *SaveFilePicker {
	pi := textinput.New()
	pi.Placeholder = t("filepicker.filename_placeholder")
	pi.Prompt = t("filepicker.export_as") + " "
	pi.CharLimit = 255
	pi.SetValue(suggestedFilename)
	pi.SetStyles(ThemedTextInputStyles())

	fp := &SaveFilePicker{
		currentPath:   startDir,
		filenameInput: pi,
	}
	fp.readDir()
	fp.resize()
	return fp
}

func (m *SaveFilePicker) readDir() {
	m.cursor = 0
	m.offset = 0
	m.mouse.clicks = clickTracker{}
	files, err := os.ReadDir(m.currentPath)
	if err != nil {
		m.items = []fs.DirEntry{}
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
	// Only show directories - we're choosing a save location, not selecting a file
	dirs := files[:0]
	for _, f := range files {
		if f.IsDir() {
			dirs = append(dirs, f)
		}
	}
	m.items = dirs
}

// Init starts nothing.
func (m *SaveFilePicker) Init() tea.Cmd {
	return nil
}

// TakesText implements TextTaker.
func (m *SaveFilePicker) TakesText() bool { return m.editingFilename }

// resize fits the filename input to the input row.
func (m *SaveFilePicker) resize() {
	w, h := lsScreenSize(m.width, m.height)
	m.filenameInput.SetWidth(pickerInputWidth(pickerGeometry(w, h, "", nil), m.filenameInput.Prompt))
}

// Update handles the message, then scrolls the list as far as needed to
// keep the cursor in view.
func (m *SaveFilePicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	m.offset, _ = pickerWindowOf(m.offset, m.cursor, len(m.items), m.frame().listRows)
	return m, cmd
}

// update handles the size, the mouse and the keys.
func (m *SaveFilePicker) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resize()

	case tea.MouseWheelMsg:
		if !m.editingFilename {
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
		if m.editingFilename {
			return m.updateFilenameInput(msg)
		}
		return m.handleKey(msg)

	default: // pasted text
		if m.editingFilename {
			var cmd tea.Cmd
			m.filenameInput, cmd = m.filenameInput.Update(msg)
			return cmd
		}
	}
	return nil
}

// handleKey handles a key while browsing.
func (m *SaveFilePicker) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "up", "k":
		if len(m.items) > 0 {
			m.cursor = (m.cursor - 1 + len(m.items)) % len(m.items)
		}
	case keyDown, "j":
		if len(m.items) > 0 {
			m.cursor = (m.cursor + 1) % len(m.items)
		}
	case keyEnter:
		m.openSelected()
	case "s":
		// Start editing the filename
		m.editingFilename = true
		m.filenameInput.Focus()
	case "h":
		m.showHidden = !m.showHidden
		m.readDir()
	case "backspace":
		parentDir := filepath.Dir(m.currentPath)
		if parentDir != m.currentPath {
			m.currentPath = parentDir
			m.readDir()
		}
	case "~":
		if home, err := os.UserHomeDir(); err == nil {
			m.currentPath = home
			m.readDir()
		}
	case "esc", "q":
		return func() tea.Msg { return CancelFilePickerMsg{} }
	}
	return nil
}

// updateFilenameInput handles keys while the filename is being edited: enter
// confirms the save path, esc stops editing.
func (m *SaveFilePicker) updateFilenameInput(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case keyEnter:
		filename := m.filenameInput.Value()
		if filename == "" {
			return nil
		}
		savePath := filepath.Join(m.currentPath, filename)
		m.editingFilename = false
		return func() tea.Msg {
			return SaveFileSelectedMsg{Path: savePath}
		}
	case "esc":
		m.editingFilename = false
		return nil
	}
	var cmd tea.Cmd
	m.filenameInput, cmd = m.filenameInput.Update(msg)
	return cmd
}

// openSelected enters the highlighted directory.
func (m *SaveFilePicker) openSelected() {
	if m.cursor < 0 || m.cursor >= len(m.items) {
		return
	}
	selectedItem := m.items[m.cursor]
	if selectedItem.IsDir() {
		m.currentPath = filepath.Join(m.currentPath, selectedItem.Name())
		m.readDir()
	}
}

// help is the key help: how to finish the filename being typed, or how to
// browse.
func (m *SaveFilePicker) help() string {
	if m.editingFilename {
		return t("filepicker.save_editing_help")
	}
	return tpl("filepicker.save_help", map[string]any{"hidden": hiddenToggleLabel(m.showHidden)})
}

// frame lays the picker out at its current size.
func (m *SaveFilePicker) frame() pickerFrame {
	w, h := lsScreenSize(m.width, m.height)
	f := pickerGeometry(w, h, t("filepicker.save_title"), hintsFromHelp(m.help()))
	f.setWindow(m.offset, m.cursor, len(m.items))
	return f
}

// handleClick acts on a left click: it presses the key of a hint, starts
// editing the filename, scrolls with the scrollbar, or selects a directory
// (and enters it on a double click).
func (m *SaveFilePicker) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	f := m.frame()
	target := f.targetAt(msg.X, msg.Y, m.editingFilename)
	switch target.kind {
	case pickerTargetHint:
		return hintPressCmd(f.hints[target.index].Press)
	case pickerTargetInput:
		return hintPressCmd("s")
	case pickerTargetScrollbar:
		m.offset, m.cursor = pickerScroll(m.mouse.press(f, msg.Y), m.cursor, len(m.items), f.listRows)
	case pickerTargetEntry:
		m.cursor = target.index
		if m.mouse.clicks.Double(target.index, time.Now()) {
			m.openSelected()
		}
	case pickerTargetNone:
	}
	return nil
}

// Hover highlights what lies under the pointer (see Hoverer).
func (m *SaveFilePicker) Hover(x, y int) bool {
	return m.mouse.hover(m.frame(), m.editingFilename, x, y)
}

// PointerShape asks for the pointer hand over what a click acts on.
func (m *SaveFilePicker) PointerShape() string {
	return m.mouse.shape(m.frame(), m.editingFilename)
}

// View draws the picker at exactly its size: the directory, the filename
// and the subdirectories in a panel, and the key help. It only reads the
// model.
func (m *SaveFilePicker) View() tea.View {
	f := m.frame()
	hover := m.mouse.target(f, m.editingFilename)
	input := "  " + m.filenameInput.View()
	if !m.editingFilename {
		filename := m.filenameInput.Value()
		if filename == "" {
			filename = lsStyles.faint.Render(t("filepicker.no_filename"))
		}
		input = paintRow("  "+lsStyles.muted.Render(m.filenameInput.Prompt)+filename, f.listW, false, hover.kind == pickerTargetInput)
	}
	head := []string{pickerPathLine(m.currentPath, f.listW), input}

	var entries []string
	if len(m.items) == 0 {
		entries = pickerNote(t("filepicker.no_subdirs"), f.listW)
	}
	room := max(0, f.listW-pickerRowLead)
	for i := f.start; i < f.end; i++ {
		selected := i == m.cursor
		name := lsStyles.directory.Bold(selected).Render(fitLabel(m.items[i].Name()+"/", room))
		hovered := hover == pickerTarget{kind: pickerTargetEntry, index: i}
		entries = append(entries, paintRow(selectionMarker(selected)+" "+name, f.listW, selected, hovered))
	}
	return tea.NewView(f.render(head, entries, m.mouse.bar, hover))
}
