package tui

import (
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The composer's icons are Nerd Font glyphs, like the home screen's and the
// folders': private-use code points that terminals draw one cell wide.
// Emoji (📎, 🔒) and symbols a font may lack (✉, ✎) come out one or two cells
// wide depending on the terminal and its fallback fonts, which shifts the
// rest of their row.
const (
	// composerIconNew titles a new message: the home screen's Compose icon
	// (nf-cod-mail_read).
	composerIconNew = ""
	// composerIconAttachment leads an attachment chip (nf-fa-paperclip).
	composerIconAttachment = ""
	// composerIconSecurity leads the crypto toggles (nf-fa-lock).
	composerIconSecurity = ""
	// composerIconSignature marks the link that opens the collapsed
	// signature (nf-fa-pencil).
	composerIconSignature = ""
	// composerIconReply and composerIconForward title a reply and a
	// forward: the reader's icons for the keys that start them.
	composerIconReply   = emailReplyIcon
	composerIconForward = emailForwardIcon
	// composerIconSwitch leads the link that opens the account picker
	// (nf-fa-exchange).
	composerIconSwitch = ""
)

// composerStyleSet is the composer's look, built from the design tokens.
type composerStyleSet struct {
	// label draws an envelope label in the gutter; labelFocused the label of
	// the focused row and labelError the label of a row with an invalid
	// value.
	label, labelFocused, labelError lipgloss.Style
	// value draws text that is shown but not edited, such as the sending
	// address of a single account.
	value lipgloss.Style
	// faint draws secondary text: the collapsed signature, empty states.
	faint lipgloss.Style
	// link draws clickable words inside a row ("Cc · Bcc", the switch link),
	// linkHover them under the pointer.
	link, linkHover lipgloss.Style
	// errorText draws a field's validation error under it.
	errorText lipgloss.Style
	// send draws the Send button idle, sendFocused while it has focus and
	// sendHover under the pointer.
	send, sendFocused, sendHover lipgloss.Style
	// chip, chipHover and chipFocused draw the attachment and crypto chips
	// idle, under the pointer and selected.
	chip, chipHover, chipFocused lipgloss.Style
	// popupText and popupDetail draw the entries of the suggestion popups:
	// names and words, and the dim addresses and badges next to them.
	popupText, popupDetail lipgloss.Style
	// button and buttonHover draw a dialog button that does not accept
	// the dialog (the one that does looks like Send), idle and under the
	// pointer.
	button, buttonHover lipgloss.Style
	// check marks the account the message is sent from in the account
	// picker.
	check lipgloss.Style
}

// composerStyles is the active composer look. It is rebuilt with the tokens
// (see rebuildComposerStyles) because they change while the program runs:
// the terminal reports its background after the first frame and the user
// can switch themes.
var composerStyles = newComposerStyles()

// composerStyleGen counts rebuilds of composerStyles. The text inputs and
// editors of an open composer keep a copy of their styles, so each composer
// remembers the generation it applied and restyles them when it changes.
var composerStyleGen int

// newComposerStyles builds the composer look from the current tokens.
func newComposerStyles() composerStyleSet {
	base := lipgloss.NewStyle()
	return composerStyleSet{
		label:        base.Foreground(ui.FgMuted),
		labelFocused: base.Foreground(ui.AccentStrong).Bold(true),
		labelError:   base.Foreground(ui.Danger),
		value:        base.Foreground(ui.Fg),
		faint:        base.Foreground(ui.FgFaint),
		link:         base.Foreground(ui.FgFaint),
		linkHover:    base.Foreground(ui.AccentStrong),
		errorText:    base.Foreground(ui.Danger),
		send:         base.Foreground(ui.AccentStrong).Bold(true),
		sendFocused:  base.Foreground(ui.Contrast).Background(ui.Accent).Bold(true),
		sendHover:    base.Foreground(ui.AccentStrong).Background(ui.HoverBg).Bold(true),
		chip:         base.Foreground(ui.FgMuted).Background(ui.HoverBg),
		chipHover:    base.Foreground(ui.AccentStrong).Background(ui.HoverBg),
		chipFocused:  base.Foreground(ui.SelectionFg).Background(ui.SelectionBg).Bold(true),
		popupText:    base.Foreground(ui.Fg),
		popupDetail:  base.Foreground(ui.FgFaint),
		button:       base.Foreground(ui.FgMuted),
		buttonHover:  base.Foreground(ui.AccentStrong).Background(ui.HoverBg),
		check:        base.Foreground(ui.AccentStrong).Bold(true),
	}
}

// hoverLabel is label (a field label's style) under the pointer: shaded,
// in the text color unless it shows an error.
func (s composerStyleSet) hoverLabel(label lipgloss.Style, invalid bool) lipgloss.Style {
	label = label.Background(ui.HoverBg)
	if invalid {
		return label
	}
	return label.Foreground(ui.HoverFg)
}

// chipStyle is the look of a chip: focused (selected), under the pointer,
// or idle.
func (s composerStyleSet) chipStyle(focused, hovered bool) lipgloss.Style {
	switch {
	case focused:
		return s.chipFocused
	case hovered:
		return s.chipHover
	}
	return s.chip
}

// rebuildComposerStyles applies the current tokens to the composer look. It
// runs from RebuildStyles.
func rebuildComposerStyles() {
	composerStyles = newComposerStyles()
	composerStyleGen++
}

// composerInputStyles styles the envelope text inputs: the label in the
// gutter shows which field has focus, so the text keeps the terminal's
// color either way, and the cursor takes the accent.
func composerInputStyles() textinput.Styles {
	state := textinput.StyleState{
		Placeholder: lipgloss.NewStyle().Foreground(ui.FgFaint),
		Suggestion:  lipgloss.NewStyle().Foreground(ui.FgFaint),
		Prompt:      lipgloss.NewStyle(),
		Text:        lipgloss.NewStyle().Foreground(ui.Fg),
	}
	return textinput.Styles{
		Focused: state,
		Blurred: state,
		Cursor:  textinput.CursorStyle{Color: ui.Accent, Shape: tea.CursorBlock, Blink: true},
	}
}

// composerEditorStyles styles the body and signature editors like plain
// paper: no prompt, line numbers or highlighted cursor line, text in the
// terminal's color and an accent cursor.
func composerEditorStyles() textarea.Styles {
	state := textarea.StyleState{
		Base:        lipgloss.NewStyle(),
		CursorLine:  lipgloss.NewStyle(),
		EndOfBuffer: lipgloss.NewStyle().Foreground(ui.FgFaint),
		Placeholder: lipgloss.NewStyle().Foreground(ui.FgFaint),
		Prompt:      lipgloss.NewStyle(),
		Text:        lipgloss.NewStyle().Foreground(ui.Fg),
	}
	return textarea.Styles{
		Focused: state,
		Blurred: state,
		Cursor:  textarea.CursorStyle{Color: ui.Accent, Shape: tea.CursorBlock, Blink: true},
	}
}

// restyleInputs gives the composer's inputs and editors the current look
// when the styles were rebuilt since they were last styled.
func (m *Composer) restyleInputs() {
	if m.styleGen != composerStyleGen {
		m.styleInputs()
	}
}

// styleInputs gives the composer's inputs and editors the current look.
func (m *Composer) styleInputs() {
	m.styleGen = composerStyleGen
	inputs := composerInputStyles()
	for _, in := range []*textinput.Model{&m.toInput, &m.ccInput, &m.bccInput, &m.subjectInput, &m.fromInput, &m.pluginPromptInput} {
		in.SetStyles(inputs)
	}
	editors := composerEditorStyles()
	m.bodyInput.SetStyles(editors)
	m.signatureInput.SetStyles(editors)
	m.invalidateBodyView()
}
