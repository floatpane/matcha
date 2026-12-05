package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
)

// MailingListEditor displays the screen to add or edit a mailing list.
type MailingListEditor struct {
	nameInput  textinput.Model
	addrInput  textinput.Model
	focus      int // 0 = name, 1 = addresses
	width      int
	height     int
	isEditMode bool
	editIndex  int // index of the mailing list being edited

	// pointer is where the mouse pointer was last seen, for hover.
	pointer pointerPos
}

// NewMailingListEditor creates a new mailing list editor model.
func NewMailingListEditor() *MailingListEditor {
	tiStyles := ThemedTextInputStyles()

	name := textinput.New()
	name.Placeholder = "e.g., Team"
	name.Prompt = "" // the label column names the field instead
	name.SetStyles(tiStyles)
	name.Focus()

	addr := textinput.New()
	addr.Placeholder = "e.g., alice@example.com, bob@example.com"
	addr.Prompt = "" // the label column names the field instead
	addr.SetStyles(tiStyles)

	return &MailingListEditor{
		nameInput: name,
		addrInput: addr,
		focus:     0,
		editIndex: -1,
	}
}

// SetEditMode sets the editor to edit an existing mailing list.
func (m *MailingListEditor) SetEditMode(index int, name, addresses string) {
	m.isEditMode = true
	m.editIndex = index
	m.nameInput.SetValue(name)
	m.addrInput.SetValue(addresses)
}

// Init initializes the mailing list editor model.
func (m *MailingListEditor) Init() tea.Cmd {
	return textinput.Blink
}

// Update handles messages for the mailing list editor model.
func (m *MailingListEditor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// Never hand the inputs a negative width: bubbles' textinput panics
		// rendering its placeholder on tiny terminals otherwise.
		w := editorInputWidth(m.width, m.height, mailingListLabels())
		m.nameInput.SetWidth(w)
		m.addrInput.SetWidth(w)
		return m, nil

	case tea.MouseClickMsg:
		return m, m.handleClick(msg)

	case tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		return m, nil

	case tea.KeyPressMsg:
		kb := config.Keybinds
		switch msg.String() {
		case kb.Global.Quit:
			if IsTypeableKey(msg.String()) {
				break
			}
			return m, tea.Quit
		case kb.Global.Cancel:
			return m, func() tea.Msg { return GoToSettingsMsg{} }
		case "tab", keyShiftTab, "up", keyDown:
			if m.focus == 0 {
				m.focus = 1
				m.nameInput.Blur()
				m.addrInput.Focus()
			} else {
				m.focus = 0
				m.addrInput.Blur()
				m.nameInput.Focus()
			}
			return m, nil
		case keyEnter:
			if m.focus == 0 {
				m.focus = 1
				m.nameInput.Blur()
				m.addrInput.Focus()
				return m, nil
			}
			// Submit on second field
			name := strings.TrimSpace(m.nameInput.Value())
			addrs := strings.TrimSpace(m.addrInput.Value())
			if name != "" && addrs != "" {
				editIdx := m.editIndex
				return m, func() tea.Msg {
					return SaveMailingListMsg{
						Name:      name,
						Addresses: addrs,
						EditIndex: editIdx,
					}
				}
			}
		}
	}

	if m.focus == 0 {
		m.nameInput, cmd = m.nameInput.Update(msg)
	} else {
		m.addrInput, cmd = m.addrInput.Update(msg)
	}

	return m, cmd
}

// mailingListLabels are the editor's field labels, by focus index.
func mailingListLabels() []string {
	return []string{t("editor.name_label"), t("editor.addresses_label")}
}

// title is the card's title.
func (m *MailingListEditor) title() string {
	if m.isEditMode {
		return t("editor.edit_mailing_list")
	}
	return t("editor.add_mailing_list")
}

// mailingListLayout is where the editor draws, in screen cells: the card
// with the two fields and a note on how to list addresses.
type mailingListLayout struct {
	formCard
	gutter int
}

// layout lays the editor out for the current size. Enter saves on the
// addresses field only, so the footer keeps room for that hint while the
// name field is focused.
func (m *MailingListEditor) layout() mailingListLayout {
	footer := footerOf(editorHints(m.focus == 1), editorHints(true))
	c := placeFormCard(m.width, m.height, editorCardWidth, m.title(), 3, footer)
	return mailingListLayout{formCard: c, gutter: formGutter(mailingListLabels(), c.innerW)}
}

// fieldAt returns the field whose row is drawn at (x, y), or -1.
func (l mailingListLayout) fieldAt(x, y int) int {
	if row := l.rowAt(x, y); row >= 0 && row < 2 {
		return row
	}
	return -1
}

// focusField focuses the name (0) or addresses (1) field.
func (m *MailingListEditor) focusField(field int) tea.Cmd {
	if field == m.focus {
		return nil
	}
	m.focus = field
	return focusFormInput([]*textinput.Model{&m.nameInput, &m.addrInput}, field)
}

// hovered returns the field (unless focused) and the clickable footer hint
// under the pointer, -1 for none.
func (m *MailingListEditor) hovered(l mailingListLayout) (field, hint int) {
	if !m.pointer.inside {
		return -1, -1
	}
	x, y := m.pointer.x, m.pointer.y
	field = l.fieldAt(x, y)
	if field == m.focus {
		field = -1
	}
	return field, l.screen.clickableHintAt(x, y)
}

// Hover implements Hoverer: it records the pointer and reports whether a
// field's label or a footer hint lit up or went dark.
func (m *MailingListEditor) Hover(x, y int) bool {
	l := m.layout()
	field, hint := m.hovered(l)
	if !m.pointer.set(x, y) {
		return false
	}
	nowField, nowHint := m.hovered(l)
	return nowField != field || nowHint != hint
}

// PointerShape implements PointerShaper: the hand over the fields and the
// hints a click presses.
func (m *MailingListEditor) PointerShape() string {
	if !m.pointer.inside {
		return ""
	}
	l := m.layout()
	if l.fieldAt(m.pointer.x, m.pointer.y) >= 0 || l.screen.clickableHintAt(m.pointer.x, m.pointer.y) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// handleClick focuses the field clicked on or presses the key of a clicked
// footer hint.
func (m *MailingListEditor) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	l := m.layout()
	if f := l.fieldAt(msg.X, msg.Y); f >= 0 {
		return m.focusField(f)
	}
	return l.screen.pressHintAt(msg.X, msg.Y)
}

// View renders the editor's card centred on the screen with the key hints
// on the last row, at exactly the screen's size once it is known. The note
// under the fields ends in an ellipsis when too long for a narrow card.
func (m *MailingListEditor) View() tea.View {
	l := m.layout()
	field, hint := m.hovered(l)
	labels := mailingListLabels()
	noteX := formValueX(l.gutter)
	rows := []string{
		formFieldRow(labels[0], m.nameInput.View(), l.gutter, m.focus == 0, field == 0),
		formFieldRow(labels[1], m.addrInput.View(), l.gutter, m.focus == 1, field == 1),
		strings.Repeat(" ", noteX) + formNote(fitLabel(t("editor.addresses_note"), l.innerW-noteX)),
	}
	return tea.NewView(l.draw(rows, hint))
}
