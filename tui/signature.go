package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
)

// signatureCardWidth is the widest the signature editor's card gets.
const signatureCardWidth = 76

// signatureNoteRows are the card's rows above the text area: the note and
// a blank row.
const signatureNoteRows = 2

// signatureDefaultRows is the text area's height while the screen's size is
// unknown.
const signatureDefaultRows = 10

// SignatureEditor displays the signature editing screen: a card holding a
// note and the text area, filling the screen above the footer.
type SignatureEditor struct {
	textarea  textarea.Model
	accountID string
	width     int
	height    int

	// pointer is where the mouse pointer was last seen, for hover.
	pointer pointerPos
}

// NewSignatureEditor creates a new signature editor model.
func NewSignatureEditor(accountID string) *SignatureEditor {
	ta := textarea.New()
	ta.Placeholder = "Enter your email signature...\n\nExample:\nBest regards,\nDrew"
	// The card frames the text: no prompt bar or line numbers inside it.
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.SetStyles(ThemedTextAreaStyles())
	ta.Focus()

	// Load existing signature
	if accountID != "" {
		if sig, err := config.LoadRawAccountSignature(&config.Account{ID: accountID}); err == nil && sig != "" {
			ta.SetValue(sig)
		}
	} else {
		if sig, err := config.LoadSignature(); err == nil && sig != "" {
			ta.SetValue(sig)
		}
	}

	m := &SignatureEditor{
		textarea:  ta,
		accountID: accountID,
	}
	m.sizeTextarea()
	return m
}

// sizeTextarea gives the text area the card's rows under the note at the
// current size (its natural size while that is unknown), each at least one
// cell. It runs after the prompt and the line numbers are turned off, which
// the text area measures when it is sized.
func (m *SignatureEditor) sizeTextarea() {
	l := m.layout()
	m.textarea.SetWidth(max(1, l.innerW))
	m.textarea.SetHeight(max(1, l.textRows))
}

// Init initializes the signature editor model.
func (m *SignatureEditor) Init() tea.Cmd {
	return textarea.Blink
}

// Update handles messages for the signature editor model.
func (m *SignatureEditor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.sizeTextarea()
		return m, nil

	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		return m, m.layout().screen.pressHintAt(msg.X, msg.Y)

	case tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		return m, nil

	case tea.KeyPressMsg:
		switch msg.String() {
		case keyCtrlC:
			return m, tea.Quit
		case "esc":
			// Save, then go back to settings. A failed save is reported and
			// keeps the editor open so the text isn't lost.
			signature := m.textarea.Value()
			accountID := m.accountID
			return m, func() tea.Msg {
				var err error
				if accountID != "" {
					err = config.SaveSignatureForAccount(accountID, signature)
				} else {
					err = config.SaveSignature(signature)
				}
				if err != nil {
					return NotifyMsg{Message: fmt.Sprintf("Could not save signature: %v", err)}
				}
				return GoToSettingsMsg{}
			}
		}
	}

	m.textarea, cmd = m.textarea.Update(msg)
	return m, cmd
}

// signatureLayout is where the editor draws, in screen cells: the card,
// whether its note is drawn and how many rows the text area gets.
type signatureLayout struct {
	formCard
	note     bool
	textRows int
}

// layout lays the editor out for the current size: the card takes every
// row above the footer (its natural height while the size is unknown), the
// text area all of its rows but the note's, which goes first on a short
// screen.
func (m *SignatureEditor) layout() signatureLayout {
	rows := unlimitedRows
	if m.width <= 0 || m.height <= 0 {
		rows = signatureNoteRows + signatureDefaultRows
	}
	c := placeFormCard(m.width, m.height, signatureCardWidth, t("editor.signature_title"), rows, footerOf(m.footerHints()))
	l := signatureLayout{formCard: c, textRows: c.innerH}
	if c.innerH > signatureNoteRows {
		l.note, l.textRows = true, c.innerH-signatureNoteRows
	}
	return l
}

// footerHints is the editor's one key: saving and going back.
func (m *SignatureEditor) footerHints() []keyHint {
	return formHints([2]string{"esc", t("editor.save_back")})
}

// hoveredHint returns the clickable footer hint under the pointer, or -1.
func (m *SignatureEditor) hoveredHint(l signatureLayout) int {
	if !m.pointer.inside {
		return -1
	}
	return l.screen.clickableHintAt(m.pointer.x, m.pointer.y)
}

// Hover implements Hoverer: it records the pointer and reports whether the
// footer hint lit up or went dark.
func (m *SignatureEditor) Hover(x, y int) bool {
	l := m.layout()
	before := m.hoveredHint(l)
	if !m.pointer.set(x, y) {
		return false
	}
	return m.hoveredHint(l) != before
}

// PointerShape implements PointerShaper: the hand over the footer hint.
func (m *SignatureEditor) PointerShape() string {
	if m.hoveredHint(m.layout()) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// View renders the signature editor's card centred on the screen with the
// key hint on the last row, at exactly the screen's size once it is known.
// A note too long for a narrow card ends in an ellipsis.
func (m *SignatureEditor) View() tea.View {
	l := m.layout()
	var rows []string
	if l.note {
		rows = append(rows, formNote(fitLabel(t("editor.signature_note"), l.innerW)), "")
	}
	rows = append(rows, strings.Split(m.textarea.View(), "\n")...)
	return tea.NewView(l.draw(rows, m.hoveredHint(l)))
}
