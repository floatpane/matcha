package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The boxed steps' card.
const (
	// setupCardWidth is the widest the card gets.
	setupCardWidth = 64
	// setupCardPadX is the blank columns between the card's border and its
	// text.
	setupCardPadX = 2
	// setupUnderRows are the rows under the card: a blank row and the
	// progress.
	setupUnderRows = 2
	// setupFeatureMinText is the narrowest a feature's text gets wrapped
	// to; narrower, it is cut instead.
	setupFeatureMinText = 12
)

// setupFeatures is what the features step lists.
var setupFeatures = []struct{ icon, text string }{
	{"📬", "Multiple accounts — IMAP, JMAP, POP3, and local Maildir"},
	{"🧵", "Threaded conversations and split-pane reading"},
	{"🔌", "Lua plugin system — automate, extend, and customise"},
	{"🎨", "Themes, including automatic sync with macOS appearance"},
	{"🔐", "PGP encryption and secure mode with master password"},
	{"✏️", "Spell-check with suggestions as you compose"},
	{"🔍", "Full-text search across all your mail"},
	{"📇", "Contacts sync from macOS Contacts"},
}

// setupStyles are the setup guide's text styles. They are built from the
// tokens while drawing, so a theme switch or the colors the terminal
// reports reach them.
type setupStyles struct {
	body, muted, faint, ok, err, warn lipgloss.Style
}

// newSetupStyles builds the setup guide's text styles from the tokens.
func newSetupStyles() setupStyles {
	return setupStyles{
		body:  lipgloss.NewStyle().Foreground(ui.Fg),
		muted: lipgloss.NewStyle().Foreground(ui.FgMuted),
		faint: lipgloss.NewStyle().Foreground(ui.FgFaint),
		ok:    lipgloss.NewStyle().Foreground(ui.Success).Bold(true),
		err:   lipgloss.NewStyle().Foreground(ui.Danger),
		warn:  lipgloss.NewStyle().Foreground(ui.Warning),
	}
}

// setupLayout is where a boxed step draws its parts, in screen cells.
// SetupGuide.layout computes it for View, clicks and hover alike, so what a
// click hits is always what is drawn there.
type setupLayout struct {
	formStack
	card    Panel     // without its lines
	body    setupText // the text rows, drawn above the options
	options []string  // the options drawn, the card's last rows
	// optionX, optionY is the first option row's first cell, optionW its
	// width.
	optionX, optionY, optionW int
}

// layout places the card (the home logo above it on the first step, the
// progress under it) and the footer for the current size. A card taller
// than the screen loses text rows from its end, never its options.
func (m *SetupGuide) layout() setupLayout {
	width, height := formSize(m.width, m.height)
	cardW := formCardWidth(width, setupCardWidth)
	rows := formCardRows(height)
	card := Panel{Title: m.stepTitle(), Width: cardW, Height: rows, PadX: setupCardPadX}
	_, _, innerW, room := card.Inner()

	l := setupLayout{options: m.options()}
	l.body = m.stepBody(innerW)
	if len(l.body.rows)+len(l.options) > room {
		l.body.rows = l.body.rows[:max(0, room-len(l.options))]
		l.options = l.options[:min(len(l.options), room-len(l.body.rows))]
	}
	card.Height = rows - room + len(l.body.rows) + len(l.options)
	l.card = card

	var logo homeLogo
	if m.step == setupStepWelcome {
		logo = logoFor(homeScreenLogo)
		if width > 0 {
			logo = logo.fit(width)
		}
	}
	l.formStack = stackForm(width, height, cardW, card.Height, setupUnderRows, logo, footerOf(m.footerHints()))
	x, y, _, _ := card.Inner()
	l.optionX, l.optionY, l.optionW = l.screen.cardX+x, l.screen.cardY+y+len(l.body.rows), innerW
	return l
}

// optionAt returns the option whose row is drawn at (x, y), or -1.
func (l setupLayout) optionAt(x, y int) int {
	i := y - l.optionY
	if i < 0 || i >= len(l.options) || x < l.optionX || x >= l.optionX+l.optionW {
		return -1
	}
	return i
}

// footerHints are the keys of the current step: moving between and
// choosing the options, or going on; and going back where that works.
// Nothing can be pressed while an install runs.
func (m *SetupGuide) footerHints() []keyHint {
	var hints []keyHint
	switch {
	case m.installing():
	case len(m.options()) > 0:
		hints = append(hints,
			keyHint{Key: "↑/↓", Desc: t("key_hints.navigate")},
			keyHint{Key: keyEnter, Desc: t("key_hints.select"), Press: keyEnter})
	case m.step == setupStepDone:
		hints = append(hints, keyHint{Key: keyEnter, Desc: t("setup.done"), Press: keyEnter})
	default:
		hints = append(hints, keyHint{Key: keyEnter, Desc: t("setup.next"), Press: keyEnter})
	}
	if m.canGoBack() {
		hints = append(hints, keyHint{Key: "←", Desc: t("setup.back"), Press: keyLeft})
	}
	return hints
}

// installing reports whether the current step's install is running.
func (m *SetupGuide) installing() bool {
	return (m.step == setupStepHelper && m.helperStatus == setupStatusRunning) ||
		(m.step == setupStepMailto && m.mailtoStatus == setupStatusRunning)
}

// options lists the current step's choices, which the cursor moves
// between: installing or skipping a helper, enabling the mouse or not.
func (m *SetupGuide) options() []string {
	switch {
	case m.step == setupStepHelper && m.helperStatus == setupStatusPending:
		return []string{t("setup.install_helper"), t("setup.skip_for_now")}
	case m.step == setupStepMailto && m.mailtoStatus == setupStatusPending:
		return []string{t("setup.setup_mailto"), t("setup.skip_for_now")}
	case m.step == setupStepMouse:
		return []string{t("setup.enable_mouse"), t("setup.keyboard_only")}
	default:
		return nil
	}
}

// setupTitleKeys are the i18n keys of the boxed steps' card titles, by
// step.
var setupTitleKeys = map[int]string{
	setupStepWelcome:  "setup.welcome_title",
	setupStepFeatures: "setup.features_title",
	setupStepHelper:   "setup.helper_title",
	setupStepMailto:   "setup.mailto_title",
	setupStepMouse:    "setup.mouse_title",
	setupStepDone:     "setup.done_title",
}

// stepTitle is the title of the current step's card.
func (m *SetupGuide) stepTitle() string {
	if key, ok := setupTitleKeys[m.step]; ok {
		return t(key)
	}
	return ""
}

// stepBody returns the text rows of the current step's card, wrapped to
// inner cells, ending with a blank row when options follow.
func (m *SetupGuide) stepBody(inner int) setupText {
	var b setupText
	if inner <= 0 {
		return b
	}
	st := newSetupStyles()
	switch m.step {
	case setupStepWelcome:
		b.para(st.body, "A fast, keyboard-driven email client that lives right in your terminal.", inner)
		b.blank()
		b.para(st.body, "Let's get you set up in a few steps.", inner)
	case setupStepFeatures:
		for _, f := range setupFeatures {
			b.feature(st, f.icon, f.text, inner)
		}
	case setupStepHelper:
		b.para(st.body, "The macOS helper adds a 🍵 icon to your menu bar that shows your unread count and posts native notifications — without opening a terminal.", inner)
		b.blank()
		m.helperStatusRows(&b, st, inner)
	case setupStepMailto:
		b.para(st.body, "Register Matcha as your default mailto: handler so clicking email links opens a compose window in your terminal automatically.", inner)
		b.blank()
		m.mailtoStatusRows(&b, st, inner)
	case setupStepMouse:
		b.para(st.body, "Would you like to enable mouse support? Click to select, scroll to navigate, double-click to open emails.", inner)
		b.blank()
		b.para(st.muted, "You can change this later in Settings → General.", inner)
		b.blank()
	case setupStepDone:
		b.line(lipgloss.NewStyle().Foreground(ui.Accent), "🍵")
		b.blank()
		b.para(st.body, "Matcha is ready. Your inbox awaits — enjoy the quiet.", inner)
	}
	return b
}

// helperStatusRows adds the helper install's state: the spinner while it
// runs, then how it went (the options stand for it while it is pending).
func (m *SetupGuide) helperStatusRows(b *setupText, st setupStyles, inner int) {
	switch m.helperStatus {
	case setupStatusRunning:
		m.spinnerRows(b, st, t("setup.installing_helper"), inner)
	case setupStatusDone:
		b.para(st.ok, "✓ "+t("setup.helper_installed"), inner)
	case setupStatusError:
		b.para(st.err, "✗ "+tpl("setup.install_failed", map[string]interface{}{"error": m.helperErr}), inner)
	case setupStatusSkipped:
		b.para(st.muted, t("setup.helper_skipped"), inner)
	default:
	}
}

// mailtoStatusRows adds the mailto setup's state, as helperStatusRows does
// for the helper, with what is left to do in Mail.app on macOS.
func (m *SetupGuide) mailtoStatusRows(b *setupText, st setupStyles, inner int) {
	switch m.mailtoStatus {
	case setupStatusRunning:
		m.spinnerRows(b, st, t("setup.setting_up"), inner)
	case setupStatusDone:
		b.para(st.ok, "✓ "+t("setup.mailto_configured"), inner)
		if m.isMac {
			b.para(st.warn, "→ Open Mail.app → Settings → General and set Default email reader to MatchaMail.", inner)
		}
	case setupStatusError:
		b.para(st.err, "✗ "+tpl("setup.setup_failed", map[string]interface{}{"error": m.mailtoErr}), inner)
	case setupStatusSkipped:
		b.para(st.muted, t("setup.mailto_skipped"), inner)
	default:
	}
}

// spinnerRows adds text after the spinner, wrapped to inner cells less the
// spinner's, its other rows lined up under its first. The spinner's frames
// end in a space, which parts them from the text.
func (m *SetupGuide) spinnerRows(b *setupText, st setupStyles, text string, inner int) {
	indent := ansi.StringWidth(m.spin.Spinner.Frames[0])
	for i, line := range wrapLines(text, max(1, inner-indent)) {
		if i == 0 {
			b.add(func() string { return m.spinnerView() + st.body.Render(line) })
			continue
		}
		b.add(func() string { return strings.Repeat(" ", indent) + st.body.Render(line) })
	}
}

// spinnerView draws the spinner in the accent. The style is set on a copy
// while drawing: the tokens change after the guide is built.
func (m *SetupGuide) spinnerView() string {
	spin := m.spin
	spin.Style = lipgloss.NewStyle().Foreground(ui.Accent)
	return spin.View()
}

// setupText collects the text rows of a card, each kept as the function
// that draws it: the layout, which hover and clicks compute on every
// pointer move, only needs to know how many rows there are, so only View
// styles them (see render).
type setupText struct {
	rows []func() string
}

// add appends a row drawn by draw.
func (b *setupText) add(draw func() string) {
	b.rows = append(b.rows, draw)
}

// line appends text as one row, in style.
func (b *setupText) line(style lipgloss.Style, text string) {
	b.add(func() string { return style.Render(text) })
}

// blank appends an empty row.
func (b *setupText) blank() {
	b.add(func() string { return "" })
}

// para appends text wrapped to width cells, each row in style.
func (b *setupText) para(style lipgloss.Style, text string, width int) {
	for _, line := range wrapLines(text, width) {
		b.line(style, line)
	}
}

// featureGap is the blank cells between a feature's icon and its text.
const featureGap = "  "

// feature appends a feature of the features step: its icon, then its text
// wrapped to width cells, continued under the text rather than the icon.
func (b *setupText) feature(st setupStyles, icon, text string, width int) {
	indent := ansi.StringWidth(icon) + len(featureGap)
	lead := func(first bool) string {
		if !first {
			return strings.Repeat(" ", indent)
		}
		return st.faint.Render(icon) + featureGap
	}
	if width-indent < setupFeatureMinText {
		b.add(func() string { return lead(true) + st.body.Render(text) })
		return
	}
	for i, line := range wrapLines(text, width-indent) {
		b.add(func() string { return lead(i == 0) + st.body.Render(line) })
	}
}

// render draws the rows.
func (b setupText) render() []string {
	rows := make([]string, len(b.rows))
	for i, draw := range b.rows {
		rows[i] = draw()
	}
	return rows
}

// viewBoxed draws a boxed step from its layout: the card (and its options),
// the logo, the progress and the footer.
func (m *SetupGuide) viewBoxed() string {
	l := m.layout()
	hover := m.hovered(l)
	rows := l.body.render()
	for i, option := range l.options {
		rows = append(rows, renderSetupOption(option, l.optionW, i == m.cursor, i == hover.option))
	}
	card := l.card
	card.Lines = rows
	canvas := l.screen.draw(strings.Split(card.Render(), "\n"), hover.hint)
	canvas.put(l.logoX, l.logoY, l.logo.render()...)
	if l.underY >= 0 {
		progress := m.viewProgress()
		x := max(0, (l.screen.width-ansi.StringWidth(progress))/2)
		canvas.put(x, l.underY+setupUnderRows-1, progress)
	}
	return canvas.render(l.screen.width)
}

// renderSetupOption draws one option row, width cells wide: the selection
// marker and the label, the whole row on the selection colors (and bold)
// under the cursor, or on the hover colors under the pointer.
func renderSetupOption(label string, width int, selected, hovered bool) string {
	if selected {
		label = lipgloss.NewStyle().Bold(true).Render(label)
	}
	return paintRow(selectionMarker(selected)+" "+label, width, selected, hovered)
}

// viewProgress draws a dot per step the platform shows: the current one in
// the accent, the others faint (filled once done).
func (m *SetupGuide) viewProgress() string {
	steps := []int{setupStepWelcome, setupStepFeatures, setupStepShowcase, setupStepMouse, setupStepDone}
	if m.isMac {
		steps = []int{setupStepWelcome, setupStepFeatures, setupStepHelper, setupStepMailto, setupStepShowcase, setupStepMouse, setupStepDone}
	} else if m.isLinux {
		steps = []int{setupStepWelcome, setupStepFeatures, setupStepMailto, setupStepShowcase, setupStepMouse, setupStepDone}
	}
	faint := lipgloss.NewStyle().Foreground(ui.FgFaint)
	dots := make([]string, len(steps))
	for i, s := range steps {
		switch {
		case s == m.step:
			dots[i] = lipgloss.NewStyle().Foreground(ui.Accent).Render("●")
		case s < m.step:
			dots[i] = faint.Render("◉")
		default:
			dots[i] = faint.Render("○")
		}
	}
	return strings.Join(dots, faint.Render(" · "))
}
