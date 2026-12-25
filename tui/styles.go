package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ASCII logo for Matcha displayed during loading screens
const asciiLogo = `
                	__       __
   ____ ___  ____ _/ /______/ /_  ____ _
  / __ '__ \/ __ '/ __/ ___/ __ \/ __ '/
 / / / / / / /_/ / /_/ /__/ / / / /_/ /
/_/ /_/ /_/\__,_/\__/\___/_/ /_/\__,_/
`

var (
	DialogBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#25A065")).
			Padding(1, 2).
			BorderTop(true).
			BorderLeft(true).
			BorderRight(true).
			BorderBottom(true)

	HelpStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	TipStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Italic(true)
	SuccessStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
	InfoStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)

	H1Style = lipgloss.NewStyle().
		Foreground(lipgloss.Color("42")).
		Bold(true).
		Align(lipgloss.Center)

	H2Style = lipgloss.NewStyle().
		Foreground(lipgloss.Color("42")).
		Bold(false). // Less bold
		Align(lipgloss.Center)

	// BodyStyle draws email text, which is never bold.
	BodyStyle = lipgloss.NewStyle()
)

var DocStyle = lipgloss.NewStyle().Margin(1, 2)

// Status is the loading screen: the logo and a spinner with a message,
// centred like the home screen once the screen size is known. It is a value
// type (the root compares and copies it as one).
type Status struct {
	spinner spinner.Model
	message string
	width   int
	height  int
}

func NewStatus(msg string) Status {
	s := spinner.New()
	s.Spinner = spinner.Dot
	return Status{spinner: s, message: msg}
}

func (m Status) Init() tea.Cmd { return m.spinner.Tick }

// TakesText implements TextTaker.
func (m Status) TakesText() bool { return false }

func (m Status) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
		return m, nil
	}
	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	return m, cmd
}

func (m Status) View() tea.View {
	// Styled here rather than in NewStatus: the tokens change after views
	// are built (the terminal reports its colors, the theme switches).
	m.spinner.Style = lipgloss.NewStyle().Foreground(ui.Accent)
	if m.width > 0 && m.height > 0 {
		return tea.NewView(m.centred())
	}

	// The size is not known yet: the logo and the spinner line as they
	// always looked. renderLogo checks the plugin banner override (set via
	// matcha.ui.set_banner) and falls back to the default asciiLogo.
	styledLogo := renderLogo(asciiLogo)

	spinnerLine := fmt.Sprintf("   %s %s", m.spinner.View(), m.message)

	return tea.NewView(fmt.Sprintf("%s\n%s\n\n", styledLogo, spinnerLine))
}

// centred draws the loading screen at exactly its size: the logo with the
// home screen's gradient (or a plugin banner) and, a blank row below it, the
// spinner line, both centred. The logo is left out when the screen is too
// short for it, or too narrow for the default logo (a banner is cut).
func (m Status) centred() string {
	spin := m.spinner.View() + m.message // the spinner's frames end with a blank
	spin = ansi.Truncate(spin, m.width, "…")
	logo := logoFor(loadingScreenLogo).fit(m.width)
	if len(logo.lines)+2 > m.height {
		logo = homeLogo{}
	}
	block := 1
	if len(logo.lines) > 0 {
		block += len(logo.lines) + 1
	}
	top := (m.height - block) / 2
	rows := make([]string, m.height)
	logoX := strings.Repeat(" ", (m.width-logo.width)/2)
	for i, line := range logo.render() {
		rows[top+i] = logoX + line
	}
	rows[top+block-1] = strings.Repeat(" ", (m.width-ansi.StringWidth(spin))/2) + spin
	return strings.Join(fitLines(rows, m.width, m.height), "\n")
}
