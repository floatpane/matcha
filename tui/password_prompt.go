package tui

import (
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// The password prompt's card: wide enough for the title and a long
// password, and never wider than the screen.
const promptCardWidth = 44

// passwordCharLimit is shared by the prompt and the settings page that sets
// the password: if they cut a long password at different lengths, it could
// not be entered again to unlock the app.
const passwordCharLimit = 256

// promptLockIcon leads the card's title.
const promptLockIcon = ""

// PasswordPrompt asks the user for their encryption password to unlock the
// app: the home screen's logo above a card holding the masked input, the
// last error under it and clickable key hints on the last row, all centred.
type PasswordPrompt struct {
	input     textinput.Model
	spin      spinner.Model
	err       string
	width     int
	height    int
	verifying bool
	pointer   pointerPos
}

// NewPasswordPrompt creates a new password prompt screen.
func NewPasswordPrompt() *PasswordPrompt {
	ti := textinput.New()
	ti.Placeholder = t("password_prompt.enter_password")
	ti.EchoMode = textinput.EchoPassword
	ti.EchoCharacter = '*'
	ti.Prompt = "" // the card's focus marker leads the input instead
	ti.CharLimit = passwordCharLimit
	ti.Focus()
	ti.SetStyles(ThemedTextInputStyles())

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	return &PasswordPrompt{
		input: ti,
		spin:  sp,
	}
}

func (m *PasswordPrompt) Init() tea.Cmd {
	return textinput.Blink
}

func (m *PasswordPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.SetWidth(m.inputWidth())
		return m, nil

	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		return m, m.layout().screen.pressHintAt(msg.X, msg.Y)

	case tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		return m, nil

	case spinner.TickMsg:
		if !m.verifying {
			return m, nil // the spinner stops once the answer is in
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case tea.KeyPressMsg:
		if msg.String() == keyCtrlC {
			return m, tea.Quit
		}
		if m.verifying {
			// The input is hidden while the password is checked; another
			// enter would start a second verification.
			return m, nil
		}
		if msg.String() == keyEnter {
			password := m.input.Value()
			if password == "" {
				m.err = t("password_prompt.error_empty")
				return m, nil
			}
			m.verifying = true
			return m, tea.Batch(verifyPasswordCmd(password), m.spin.Tick)
		}
		// Clear error on new input
		if m.err != "" {
			m.err = ""
		}

	case PasswordVerifiedMsg:
		if msg.Err != nil {
			m.err = msg.Err.Error()
			m.verifying = false
			m.input.SetValue("")
			return m, nil
		}
		// Password correct — key is in msg.Key
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// Hover implements Hoverer: it records the pointer and reports whether a
// footer hint lit up or went dark.
func (m *PasswordPrompt) Hover(x, y int) bool {
	s := m.layout().screen
	before := m.hoveredHint(s)
	if !m.pointer.set(x, y) {
		return false
	}
	return m.hoveredHint(s) != before
}

// PointerShape implements PointerShaper: the hand over the hints a click
// presses.
func (m *PasswordPrompt) PointerShape() string {
	if m.hoveredHint(m.layout().screen) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// hoveredHint returns the clickable footer hint under the pointer, or -1.
func (m *PasswordPrompt) hoveredHint(s formScreen) int {
	if !m.pointer.inside {
		return -1
	}
	return s.clickableHintAt(m.pointer.x, m.pointer.y)
}

// promptCardHeight returns the card's height on a screen height rows tall
// (0 or less: unknown) with the card cardW cells wide: a bordered card
// around the input row, or the input row alone when there is no room for
// the border. The row under the card is kept for the error first, so a
// short screen drops the border rather than the error: a wrong password is
// always told. Only a one-row screen keeps just the input.
func promptCardHeight(height, cardW int) int {
	rows := formCardRows(height)
	if rows > 1 {
		rows-- // the error's row
	}
	if rows >= panelMinBorderHeight && cardW >= panelMinBorderWidth {
		return panelMinBorderHeight
	}
	return min(1, rows)
}

// layout places the logo, the card, the error row under it and the footer
// for the current size (see stackForm). While the password is checked the
// footer keeps only its quit hint (see keepQuitHint).
func (m *PasswordPrompt) layout() formStack {
	cardW := formCardWidth(m.width, promptCardWidth)
	cardH := promptCardHeight(m.height, cardW)
	logo := logoFor(homeScreenLogo)
	if m.width > 0 {
		logo = logo.fit(m.width)
	}
	l := stackForm(m.width, m.height, cardW, cardH, 1, logo, footerOf(hintsFromHelp(t("password_prompt.help"))))
	if m.verifying {
		keepQuitHint(&l.screen)
	}
	return l
}

// keepQuitHint leaves only the quit hint in the footer of s, where it was
// drawn: while the password is checked enter does nothing, so its hint
// goes, and the quit hint staying in place means a second click where the
// unlock hint was does not quit. A footer without the quit hint drawn is
// left empty.
func keepQuitHint(s *formScreen) {
	for i, h := range s.hints {
		if h.Press != keyCtrlC || i >= len(s.hits) {
			continue
		}
		hit := s.hits[i]
		s.footerX += hit.X0
		hit.X0, hit.X1 = 0, hit.X1-hit.X0
		s.hints, s.hits = s.hints[i:i+1], []hintHit{hit}
		return
	}
	s.hints, s.hits = nil, nil
}

// inputWidth is the width the input is given so that the card's row (the
// focus marker, a space, the input and its cursor cell) fills the card.
func (m *PasswordPrompt) inputWidth() int {
	cardW := formCardWidth(m.width, promptCardWidth)
	card := Panel{Width: cardW, Height: promptCardHeight(m.height, cardW), PadX: formCardPadX}
	_, _, inner, _ := card.Inner()
	return max(1, inner-formRowLead-1)
}

// View draws the prompt from its layout, at exactly the screen's size once
// it is known.
func (m *PasswordPrompt) View() tea.View {
	l := m.layout()
	s := l.screen
	canvas := s.draw(m.renderCard(s), m.hoveredHint(s))
	canvas.put(l.logoX, l.logoY, l.logo.render()...)
	if l.underY >= 0 && m.err != "" {
		status := ansi.Truncate("✗ "+labelSpaces.Replace(m.err), s.width, "…")
		x := (s.width - ansi.StringWidth(status)) / 2
		canvas.put(x, l.underY, lipgloss.NewStyle().Foreground(ui.Danger).Render(status))
	}
	return tea.NewView(canvas.render(s.width))
}

// renderCard draws the card: the lock title in the focused border around
// the input, or the spinner while the password is being checked.
func (m *PasswordPrompt) renderCard(s formScreen) []string {
	row := selectionMarker(true) + " " + m.input.View()
	if m.verifying {
		// Styled here rather than in the constructor: the tokens change
		// after views are built.
		spin := m.spin
		spin.Style = lipgloss.NewStyle().Foreground(ui.Accent)
		row = "  " + spin.View() + formNote(t("password_prompt.verifying"))
	}
	card := Panel{
		Title:   promptLockIcon + " " + t("password_prompt.title"),
		Width:   s.cardW,
		Height:  s.cardH,
		Focused: true,
		PadX:    formCardPadX,
		Lines:   []string{row},
	}
	return strings.Split(card.Render(), "\n")
}

// verifyPasswordCmd runs password verification in a goroutine.
func verifyPasswordCmd(password string) tea.Cmd {
	return func() tea.Msg {
		key, err := config.VerifyPassword(password)
		return PasswordVerifiedMsg{Key: key, Err: err}
	}
}
