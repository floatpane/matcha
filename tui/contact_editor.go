package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
)

// ContactEditor is the add/edit contact screen.
type ContactEditor struct {
	nameInput     textinput.Model
	emailInput    textinput.Model
	focus         int // 0 = name, 1 = email
	width         int
	height        int
	isEditMode    bool
	originalEmail string

	suggestions        []config.Contact
	selectedSuggestion int
	showSuggestions    bool
	lastEmailValue     string

	// pointer is where the mouse pointer was last seen, for hover.
	pointer pointerPos
}

// NewContactEditor creates a new contact editor model.
func NewContactEditor() *ContactEditor {
	tiStyles := ThemedTextInputStyles()

	name := textinput.New()
	name.Placeholder = "e.g., Jane Smith"
	name.Prompt = "" // the label column names the field instead
	name.SetStyles(tiStyles)
	name.Focus()

	email := textinput.New()
	email.Placeholder = "e.g., jane@example.com"
	email.Prompt = "" // the label column names the field instead
	email.SetStyles(tiStyles)

	return &ContactEditor{
		nameInput:  name,
		emailInput: email,
		focus:      0,
	}
}

// SetEditMode pre-populates the editor with an existing contact's data.
func (m *ContactEditor) SetEditMode(originalEmail, name, email string) {
	m.isEditMode = true
	m.originalEmail = originalEmail
	m.nameInput.SetValue(name)
	m.emailInput.SetValue(email)
}

// Init initializes the contact editor model.
func (m *ContactEditor) Init() tea.Cmd {
	return textinput.Blink
}

// Update handles messages for the contact editor model.
func (m *ContactEditor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// Never hand the inputs a negative width: bubbles' textinput panics
		// rendering its placeholder on tiny terminals otherwise.
		w := editorInputWidth(m.width, m.height, contactLabels())
		m.nameInput.SetWidth(w)
		m.emailInput.SetWidth(w)
		return m, nil

	case tea.MouseClickMsg:
		return m, m.handleClick(msg)

	case tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		return m, nil

	case tea.KeyPressMsg:
		kb := config.Keybinds

		// Dismiss suggestions on esc; navigate to settings if no suggestions.
		if msg.String() == kb.Global.Cancel {
			if m.showSuggestions {
				m.showSuggestions = false
				m.suggestions = nil
				return m, nil
			}
			return m, func() tea.Msg { return GoToSettingsMsg{} }
		}

		if msg.String() == kb.Global.Quit && !IsTypeableKey(msg.String()) {
			return m, tea.Quit
		}

		// Navigate suggestions with the arrow keys when visible. Letters such
		// as j/k must keep reaching the email field.
		if m.showSuggestions && m.focus == 1 {
			switch msg.String() {
			case "up", "ctrl+p":
				if m.selectedSuggestion > 0 {
					m.selectedSuggestion--
				}
				return m, nil
			case keyDown, "ctrl+n":
				if m.selectedSuggestion < len(m.suggestions)-1 {
					m.selectedSuggestion++
				}
				return m, nil
			case keyEnter, "tab":
				if len(m.suggestions) > 0 {
					m.acceptSuggestion(m.selectedSuggestion)
					return m, nil
				}
			}
		}

		switch msg.String() {
		case "tab", keyShiftTab, "up", keyDown:
			if m.focus == 0 {
				m.focus = 1
				m.nameInput.Blur()
				m.emailInput.Focus()
			} else {
				m.focus = 0
				m.emailInput.Blur()
				m.nameInput.Focus()
				m.showSuggestions = false
				m.suggestions = nil
			}
			return m, nil

		case keyEnter:
			if m.focus == 0 {
				m.focus = 1
				m.nameInput.Blur()
				m.emailInput.Focus()
				return m, nil
			}
			// Submit from email field
			name := strings.TrimSpace(m.nameInput.Value())
			email := strings.TrimSpace(m.emailInput.Value())
			if name != "" && email != "" {
				isEdit := m.isEditMode
				orig := m.originalEmail
				return m, func() tea.Msg {
					return SaveContactMsg{
						Name:          name,
						Email:         email,
						OriginalEmail: orig,
						IsEdit:        isEdit,
					}
				}
			}
		}
	}

	// Update the focused input.
	if m.focus == 0 {
		m.nameInput, cmd = m.nameInput.Update(msg)
	} else {
		m.emailInput, cmd = m.emailInput.Update(msg)
		// Refresh unnamed-contact suggestions based on current email value.
		if current := m.emailInput.Value(); current != m.lastEmailValue {
			m.lastEmailValue = current
			query := strings.TrimSpace(current)
			if len(query) >= 2 {
				m.suggestions = config.SearchUnnamedContacts(query)
				m.showSuggestions = len(m.suggestions) > 0
				m.selectedSuggestion = 0
			} else {
				m.showSuggestions = false
				m.suggestions = nil
			}
		}
	}

	return m, cmd
}

// acceptSuggestion fills the email field with suggestion i and closes the
// suggestions.
func (m *ContactEditor) acceptSuggestion(i int) {
	m.emailInput.SetValue(m.suggestions[i].Email)
	m.showSuggestions = false
	m.suggestions = nil
	m.lastEmailValue = m.emailInput.Value()
}

// focusField focuses the name (0) or email (1) field, closing the
// suggestions when leaving the email field, as tab does.
func (m *ContactEditor) focusField(field int) tea.Cmd {
	if field == m.focus {
		return nil
	}
	m.focus = field
	if field == 0 {
		m.showSuggestions = false
		m.suggestions = nil
	}
	return focusFormInput([]*textinput.Model{&m.nameInput, &m.emailInput}, field)
}

// contactLabels are the contact editor's field labels, by focus index.
func contactLabels() []string {
	return []string{t("editor.name_label"), t("editor.email_label")}
}

// title is the card's title.
func (m *ContactEditor) title() string {
	if m.isEditMode {
		return t("editor.edit_contact")
	}
	return t("editor.add_contact")
}

// footerHints are the keys of the editor: moving between the fields,
// leaving and, on the email field, saving; or, while suggestions are shown,
// those of the suggestion list.
func (m *ContactEditor) footerHints() []keyHint {
	if m.suggesting() {
		return suggestionHints()
	}
	return editorHints(m.focus == 1)
}

// suggestionHints are the keys of the suggestion list: choosing a
// suggestion, taking it and closing the list, which is what the cancel key
// does while the list is open (it leaves the editor once the list is
// closed).
func suggestionHints() []keyHint {
	return formHints(
		[2]string{"↑/↓", t("key_hints.navigate")},
		[2]string{keyEnter, t("editor.accept")},
		[2]string{cancelKey(), t("editor.close_list")},
	)
}

// footer is the editor's row of key hints, kept as wide as the widest it
// gets so that the hints keep their place while the focus moves and the
// suggestions come and go.
func (m *ContactEditor) footer() formFooter {
	return footerOf(m.footerHints(), editorHints(true), suggestionHints())
}

// suggesting reports whether the suggestion box is shown.
func (m *ContactEditor) suggesting() bool {
	return m.showSuggestions && m.focus == 1 && len(m.suggestions) > 0
}

// contactLayout is where the contact editor draws, in screen cells: the
// card with the fields on its first two rows and, while suggestions are
// shown, the box listing them under the email field.
type contactLayout struct {
	formCard
	gutter int
	// box is the suggestion box, without its lines, drawn from boxX, boxY
	// (-1 without suggestions). It lists the suggestions from first on,
	// shown of them; its rows start at rowsX, rowsY and are rowsW wide.
	box                 Panel
	boxX, boxY          int
	first, shown        int
	rowsX, rowsY, rowsW int
}

// contactFields is the card's rows of fields, the name's and the email's,
// above the suggestions.
const contactFields = 2

// layout lays the editor out for the current size. The card is placed for
// its fields and grows downward while suggestions are shown, so the email
// field stays put as they come and go with the keys typed into it.
func (m *ContactEditor) layout() contactLayout {
	rows := contactFields
	if m.suggesting() {
		rows += len(m.suggestions) + 2 // and the box's border
	}
	c := placeGrowingFormCard(m.width, m.height, editorCardWidth, m.title(), contactFields, rows, m.footer())
	l := contactLayout{formCard: c, gutter: formGutter(contactLabels(), c.innerW), boxY: -1}
	if !m.suggesting() || c.innerH <= contactFields {
		return l
	}
	valueX := formValueX(l.gutter)
	l.box = Panel{Width: max(0, c.innerW-valueX), Height: min(len(m.suggestions)+2, c.innerH-contactFields)}
	l.boxX, l.boxY = c.innerX+valueX, c.innerY+contactFields
	x, y, w, h := l.box.Inner()
	l.shown = min(len(m.suggestions), h)
	l.first = max(0, m.selectedSuggestion-l.shown+1)
	l.rowsX, l.rowsY, l.rowsW = l.boxX+x, l.boxY+y, w
	return l
}

// suggestionAt returns the suggestion whose row is drawn at (x, y), or -1.
func (l contactLayout) suggestionAt(x, y int) int {
	i := y - l.rowsY
	if l.boxY < 0 || i < 0 || i >= l.shown || x < l.rowsX || x >= l.rowsX+l.rowsW {
		return -1
	}
	return l.first + i
}

// fieldAt returns the field whose row is drawn at (x, y), or -1.
func (l contactLayout) fieldAt(x, y int) int {
	if row := l.rowAt(x, y); row >= 0 && row < contactFields {
		return row
	}
	return -1
}

// contactHover is what hover lights up: the field row (unless focused), the
// suggestion (unless selected) and the clickable footer hint under the
// pointer, -1 for none.
type contactHover struct {
	field, suggestion, hint int
}

// hovered returns what hover draws with the pointer where it was last seen.
func (m *ContactEditor) hovered(l contactLayout) contactHover {
	h := contactHover{field: -1, suggestion: -1, hint: -1}
	if !m.pointer.inside {
		return h
	}
	x, y := m.pointer.x, m.pointer.y
	if f := l.fieldAt(x, y); f != m.focus {
		h.field = f
	}
	if s := l.suggestionAt(x, y); s != m.selectedSuggestion {
		h.suggestion = s
	}
	h.hint = l.screen.clickableHintAt(x, y)
	return h
}

// Hover implements Hoverer: it records the pointer and reports whether a
// field's label, a suggestion or a footer hint lit up or went dark.
func (m *ContactEditor) Hover(x, y int) bool {
	l := m.layout()
	before := m.hovered(l)
	if !m.pointer.set(x, y) {
		return false
	}
	return m.hovered(l) != before
}

// PointerShape implements PointerShaper: the hand over the fields, the
// suggestions and the hints a click presses.
func (m *ContactEditor) PointerShape() string {
	if !m.pointer.inside {
		return ""
	}
	l := m.layout()
	x, y := m.pointer.x, m.pointer.y
	if l.fieldAt(x, y) >= 0 || l.suggestionAt(x, y) >= 0 || l.screen.clickableHintAt(x, y) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// handleClick takes the suggestion clicked on, focuses the field clicked on
// or presses the key of a clicked footer hint.
func (m *ContactEditor) handleClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	l := m.layout()
	if i := l.suggestionAt(msg.X, msg.Y); i >= 0 {
		m.acceptSuggestion(i)
		return nil
	}
	if f := l.fieldAt(msg.X, msg.Y); f >= 0 {
		return m.focusField(f)
	}
	return l.screen.pressHintAt(msg.X, msg.Y)
}

// View renders the editor's card centred on the screen with the key hints
// on the last row, at exactly the screen's size once it is known.
func (m *ContactEditor) View() tea.View {
	l := m.layout()
	hover := m.hovered(l)
	labels := contactLabels()
	rows := []string{
		formFieldRow(labels[0], m.nameInput.View(), l.gutter, m.focus == 0, hover.field == 0),
		formFieldRow(labels[1], m.emailInput.View(), l.gutter, m.focus == 1, hover.field == 1),
	}
	if l.boxY >= 0 {
		box := l.box
		for i := l.first; i < l.first+l.shown; i++ {
			selected := i == m.selectedSuggestion
			row := selectionMarker(selected) + " " + m.suggestions[i].Email
			box.Lines = append(box.Lines, paintRow(row, l.rowsW, selected, i == hover.suggestion))
		}
		indent := strings.Repeat(" ", l.boxX-l.innerX)
		for _, line := range strings.Split(box.Render(), "\n") {
			rows = append(rows, indent+line)
		}
	}
	return tea.NewView(l.draw(rows, hover.hint))
}
