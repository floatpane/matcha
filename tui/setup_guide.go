package tui

import (
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
)

const (
	setupStepWelcome  = iota
	setupStepFeatures // what Matcha can do
	setupStepHelper   // macOS-only
	setupStepMailto   // macOS + Linux
	setupStepShowcase // interactive inbox demo
	setupStepMouse    // ask about mouse support
	setupStepDone
)

type setupActionStatus int

const (
	setupStatusPending setupActionStatus = iota
	setupStatusRunning
	setupStatusDone
	setupStatusError
	setupStatusSkipped
)

// SetupGuide is the first-run wizard shown to new users.
type SetupGuide struct {
	step    int
	isMac   bool
	isLinux bool
	width   int
	height  int

	// Per-step statuses
	helperStatus setupActionStatus
	helperErr    string
	mailtoStatus setupActionStatus
	mailtoErr    string

	// Cursor for yes/no options (0 = Yes, 1 = Skip)
	cursor int

	// Showcase step state
	showcaseCursor   int // selected row in fake inbox
	showcaseMode     int // 0 = inbox list, 1 = email detail
	showcaseTourStep int // 0-4, which tooltip is showing

	// Spinner for background ops
	spin spinner.Model

	// pointer is where the mouse pointer was last seen, for hover.
	pointer pointerPos

	// Callbacks injected from main
	doInstallHelper func() error
	doSetupMailto   func() error
}

type demoEmail struct {
	from     string
	subject  string
	date     string
	isRead   bool
	bodyFrom string
	body     string
}

var demoEmails = []demoEmail{
	{
		from: "Sarah Chen", subject: "Q4 roadmap — let's sync",
		date: "10:24 AM", isRead: false,
		bodyFrom: "Sarah Chen <sarah@work.io>",
		body:     "Hey,\n\nHere's a quick summary of where we landed on the Q4\nroadmap. A few items still need sign-off before end of week.\n\nCan we hop on a call Thursday afternoon?\n\n— Sarah",
	},
	{
		from: "GitHub", subject: "[matcha] PR #1448 merged",
		date: "9:15 AM", isRead: false,
		bodyFrom: "GitHub <noreply@github.com>",
		body:     "PR #1448 \"feat: startup guide\" was merged into master\nby @drew.\n\nView on GitHub →\ngithub.com/floatpane/matcha/pull/1448",
	},
	{
		from: "Mom", subject: "Dinner on Sunday?",
		date: "Yesterday", isRead: true,
		bodyFrom: "Mom <mom@home.net>",
		body:     "Hi honey,\n\nAre you free for dinner this Sunday?\nI'm making that pasta you like.\n\nLove, Mom ❤️",
	},
	{
		from: "Stripe", subject: "Your receipt from Fly.io",
		date: "Mon", isRead: true,
		bodyFrom: "Stripe <receipts@stripe.com>",
		body:     "Receipt  #INV-2026-0089\nAmount:   $19.00\nDate:     June 3, 2026\nCard:     •••• 4242\n\nThank you for your business.",
	},
	{
		from: "Linear", subject: "[Bug] Cursor stuck in setup guide",
		date: "Mon", isRead: false,
		bodyFrom: "Linear <notify@linear.app>",
		body:     "IMP-421 has been assigned to you.\n\nTitle:    Cursor stuck in typewriter animation\nPriority: High\nStatus:   In Progress\n\nView on Linear →",
	},
}

type setupGuideHelperDoneMsg struct{ err error }
type setupGuideMailtoDoneMsg struct{ err error }

// NewSetupGuide creates the first-run wizard. Pass nil callbacks for
// platforms where the corresponding feature is unavailable.
func NewSetupGuide(isMac, isLinux bool, installHelper, setupMailto func() error) *SetupGuide {
	sp := spinner.New()
	sp.Spinner = spinner.Dot // styled while drawing: the tokens change after start-up

	return &SetupGuide{
		step:            setupStepWelcome,
		isMac:           isMac,
		isLinux:         isLinux,
		spin:            sp,
		doInstallHelper: installHelper,
		doSetupMailto:   setupMailto,
	}
}

// Init starts nothing: the spinner only turns while an install runs (see
// startInstall), so an idle guide is not redrawn ten times a second.
func (m *SetupGuide) Init() tea.Cmd {
	return nil
}

// TakesText implements TextTaker.
func (m *SetupGuide) TakesText() bool { return false }

func (m *SetupGuide) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case spinner.TickMsg:
		if !m.installing() {
			return m, nil // the spinner stops once the install is over
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case setupGuideHelperDoneMsg:
		if msg.err != nil {
			m.helperStatus = setupStatusError
			m.helperErr = msg.err.Error()
		} else {
			m.helperStatus = setupStatusDone
		}
		return m, nil

	case setupGuideMailtoDoneMsg:
		if msg.err != nil {
			m.mailtoStatus = setupStatusError
			m.mailtoErr = msg.err.Error()
		} else {
			m.mailtoStatus = setupStatusDone
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseClickMsg:
		return m.handleClick(msg)
	}
	return m, nil
}

// startInstall runs install in the background, reporting its outcome with
// done, and turns the spinner while it runs.
func (m *SetupGuide) startInstall(install func() error, done func(error) tea.Msg) tea.Cmd {
	return tea.Batch(func() tea.Msg { return done(install()) }, m.spin.Tick)
}

func (m *SetupGuide) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == keyLeft && m.canGoBack() {
		m.goBack()
		return m, nil
	}
	switch m.step {
	case setupStepWelcome, setupStepFeatures:
		if msg.String() == keyEnter || msg.String() == keySpaceBar {
			m.advanceStep()
			return m, nil
		}

	case setupStepHelper:
		return m.handleHelperKey(msg)

	case setupStepMailto:
		return m.handleMailtoKey(msg)

	case setupStepShowcase:
		m.handleShowcaseKey(msg)

	case setupStepMouse:
		return m.handleMouseKey(msg)

	case setupStepDone:
		if msg.String() == keyEnter || msg.String() == keySpaceBar {
			return m, func() tea.Msg { return SetupGuideDoneMsg{} }
		}
	}

	return m, nil
}

func (m *SetupGuide) handleHelperKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.helperStatus == setupStatusRunning {
		return m, nil
	}
	if m.helperStatus != setupStatusPending {
		switch msg.String() {
		case keyEnter, keySpaceBar:
			m.advanceStep()
		case "q", keyCtrlC:
			return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
		}
		return m, nil
	}
	switch msg.String() {
	case "up", "k":
		m.cursor = 0
	case keyDown, "j":
		m.cursor = 1
	case keyEnter:
		if m.cursor == 0 && m.doInstallHelper != nil {
			m.helperStatus = setupStatusRunning
			return m, m.startInstall(m.doInstallHelper, func(err error) tea.Msg {
				return setupGuideHelperDoneMsg{err: err}
			})
		}
		if m.cursor == 1 {
			m.helperStatus = setupStatusSkipped
			m.advanceStep()
		}
	case "q", keyCtrlC:
		return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
	}
	return m, nil
}

func (m *SetupGuide) handleMailtoKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.mailtoStatus == setupStatusRunning {
		return m, nil
	}
	if m.mailtoStatus != setupStatusPending {
		switch msg.String() {
		case keyEnter, keySpaceBar:
			m.advanceStep()
		case "q", keyCtrlC:
			return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
		}
		return m, nil
	}
	switch msg.String() {
	case "up", "k":
		m.cursor = 0
	case keyDown, "j":
		m.cursor = 1
	case keyEnter:
		if m.cursor == 0 && m.doSetupMailto != nil {
			m.mailtoStatus = setupStatusRunning
			return m, m.startInstall(m.doSetupMailto, func(err error) tea.Msg {
				return setupGuideMailtoDoneMsg{err: err}
			})
		}
		if m.cursor == 1 {
			m.mailtoStatus = setupStatusSkipped
			m.advanceStep()
		}
	case "q", keyCtrlC:
		return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
	}
	return m, nil
}

func (m *SetupGuide) handleShowcaseKey(msg tea.KeyPressMsg) {
	switch m.showcaseTourStep {
	case 0: // overview — any key advances
		if msg.String() == keyEnter || msg.String() == keySpaceBar {
			m.showcaseTourStep = 1
		}
	case 1: // navigation — j/k live, space/enter to advance
		switch msg.String() {
		case "up", "k":
			if m.showcaseCursor > 0 {
				m.showcaseCursor--
			}
		case keyDown, "j":
			if m.showcaseCursor < len(demoEmails)-1 {
				m.showcaseCursor++
			}
		case keyEnter, keySpaceBar:
			m.showcaseTourStep = 2
		}
	case 2: // opening — enter opens email, space skips to commands
		switch msg.String() {
		case "up", "k":
			if m.showcaseCursor > 0 {
				m.showcaseCursor--
			}
		case keyDown, "j":
			if m.showcaseCursor < len(demoEmails)-1 {
				m.showcaseCursor++
			}
		case keyEnter:
			m.showcaseMode = 1
			m.showcaseTourStep = 3
		case keySpaceBar:
			m.showcaseTourStep = 4
		}
	case 3: // email view — any key returns to inbox + advances
		if msg.String() == keyEnter || msg.String() == keySpaceBar || msg.String() == "esc" {
			m.showcaseMode = 0
			m.showcaseTourStep = 4
		}
	case 4: // commands — any key finishes
		if msg.String() == keyEnter || msg.String() == keySpaceBar {
			m.advanceStep()
		}
	}
}

// handleMouseKey answers the mouse step: y or n directly, or enter on the
// option under the cursor (enable, unless the cursor moved to the other).
func (m *SetupGuide) handleMouseKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		m.cursor = 0
	case keyDown, "j":
		m.cursor = 1
	case "y", "Y":
		return m, m.chooseMouse(true)
	case "n", "N":
		return m, m.chooseMouse(false)
	case keyEnter:
		return m, m.chooseMouse(m.cursor == 0)
	case "q", keyCtrlC:
		return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
	}
	return m, nil
}

// chooseMouse moves on from the mouse step with the answer given.
func (m *SetupGuide) chooseMouse(enabled bool) tea.Cmd {
	m.advanceStep()
	return func() tea.Msg { return MouseSupportChosenMsg{Enabled: enabled} }
}

func (m *SetupGuide) advanceStep() {
	m.cursor = 0
	next := m.step + 1

	// Skip helper step on non-macOS
	if next == setupStepHelper && !m.isMac {
		next++
	}
	// Skip mailto step on unsupported OS
	if next == setupStepMailto && !m.isMac && !m.isLinux {
		next++
	}

	m.step = next
}

// canGoBack reports whether the back key works on the current step: on
// every boxed step but the first, unless an install is running. The tour
// has keys of its own.
func (m *SetupGuide) canGoBack() bool {
	switch m.step {
	case setupStepWelcome, setupStepShowcase:
		return false
	case setupStepHelper:
		return m.helperStatus != setupStatusRunning
	case setupStepMailto:
		return m.mailtoStatus != setupStatusRunning
	default:
		return true
	}
}

// goBack returns to the step before the current one, skipping the steps
// this platform leaves out as advanceStep does going forward. Going back to
// the tour starts it over.
func (m *SetupGuide) goBack() {
	m.cursor = 0
	prev := m.step - 1
	if prev == setupStepMailto && !m.isMac && !m.isLinux {
		prev--
	}
	if prev == setupStepHelper && !m.isMac {
		prev--
	}
	if prev == setupStepShowcase {
		m.showcaseCursor, m.showcaseMode, m.showcaseTourStep = 0, 0, 0
	}
	m.step = max(setupStepWelcome, prev)
}

// handleClick acts on a left click: an option of a boxed step is chosen as
// enter on it chooses it, a footer hint or a hint of the tour's tooltip
// presses its key.
func (m *SetupGuide) handleClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	if m.step == setupStepShowcase {
		return m, m.tourLayout().pressHintAt(msg.X, msg.Y)
	}
	l := m.layout()
	if i := l.optionAt(msg.X, msg.Y); i >= 0 {
		m.cursor = i
		return m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	return m, l.screen.pressHintAt(msg.X, msg.Y)
}

// setupHover is what hover lights up: the option and the clickable hint (of
// the footer, or of the tour's tooltip) under the pointer, -1 for none.
type setupHover struct {
	option, hint int
}

// hovered returns what hover draws on a boxed step laid out as l with the
// pointer where it was last seen.
func (m *SetupGuide) hovered(l setupLayout) setupHover {
	h := setupHover{option: -1, hint: -1}
	if !m.pointer.inside {
		return h
	}
	x, y := m.pointer.x, m.pointer.y
	if i := l.optionAt(x, y); i != m.cursor {
		h.option = i // the cursor's option looks the same hovered or not
	}
	h.hint = l.screen.clickableHintAt(x, y)
	return h
}

// tourHint returns the tooltip's hint under the pointer on the tour laid
// out as l, or -1.
func (m *SetupGuide) tourHint(l tourLayout) int {
	if !m.pointer.inside {
		return -1
	}
	return l.clickableHintAt(m.pointer.x, m.pointer.y)
}

// Hover implements Hoverer: it records the pointer and reports whether an
// option or a hint lit up or went dark. The step is laid out once for both
// looks, before and after the move.
func (m *SetupGuide) Hover(x, y int) bool {
	if m.step == setupStepShowcase {
		l := m.tourLayout()
		before := m.tourHint(l)
		return m.pointer.set(x, y) && m.tourHint(l) != before
	}
	l := m.layout()
	before := m.hovered(l)
	return m.pointer.set(x, y) && m.hovered(l) != before
}

// PointerShape implements PointerShaper: the hand over the options and the
// hints a click presses.
func (m *SetupGuide) PointerShape() string {
	if !m.pointer.inside {
		return ""
	}
	if m.step == setupStepShowcase {
		if m.tourHint(m.tourLayout()) >= 0 {
			return pointerShapeHand
		}
		return ""
	}
	x, y := m.pointer.x, m.pointer.y
	l := m.layout()
	if l.optionAt(x, y) >= 0 || l.screen.clickableHintAt(x, y) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// View draws the current step: the tour over the whole screen, or a boxed
// step's card, at exactly the screen's size once it is known.
func (m *SetupGuide) View() tea.View {
	if m.step == setupStepShowcase {
		return tea.NewView(m.viewTour())
	}
	return tea.NewView(m.viewBoxed())
}
