package tui

import "charm.land/lipgloss/v2"

// emailViewStyleSet holds the styles the email reader draws its header,
// attachment rows and invite card with. They are built from the design
// tokens, which change while the program runs (the terminal reports its
// background, the user switches themes), so RebuildStyles rebuilds them
// through rebuildEmailViewStyles instead of every frame building its own.
type emailViewStyleSet struct {
	// subject draws the subject, sender the sender's name (or bare
	// address), address the addresses and the recipients, faint the date,
	// the arrow, the separators and the attachment sizes.
	subject, sender, address, faint lipgloss.Style
	// rule draws the rules under the header and above the attachments.
	rule lipgloss.Style
	// good, bad and patch draw the badges: verified or decrypted mail,
	// failed checks, and git patches. Good news is told in the accent made
	// readable as text (AccentStrong): the raw accent, which Success is,
	// can be too pale to read on a light terminal.
	good, bad, patch lipgloss.Style
	// selected draws the name of the attachment under the cursor while the
	// attachment list has the focus.
	selected lipgloss.Style
	// rsvp draws the invite card's line of RSVP keys.
	rsvp lipgloss.Style
}

// emailViewStyles are the styles the email reader draws with, and
// emailViewStyleGen counts their rebuilds: the reader keeps its rendered
// header while the count stays the same (see emailLayoutKey).
var (
	emailViewStyles   = buildEmailViewStyles()
	emailViewStyleGen int
)

// buildEmailViewStyles derives the email reader's styles from the current
// tokens.
func buildEmailViewStyles() emailViewStyleSet {
	return emailViewStyleSet{
		subject:  lipgloss.NewStyle().Foreground(ui.Fg).Bold(true),
		sender:   lipgloss.NewStyle().Foreground(ui.Fg).Bold(true),
		address:  lipgloss.NewStyle().Foreground(ui.FgMuted),
		faint:    lipgloss.NewStyle().Foreground(ui.FgFaint),
		rule:     lipgloss.NewStyle().Foreground(ui.Border),
		good:     lipgloss.NewStyle().Foreground(ui.AccentStrong),
		bad:      lipgloss.NewStyle().Foreground(ui.Danger),
		patch:    lipgloss.NewStyle().Foreground(ui.AccentStrong),
		selected: lipgloss.NewStyle().Bold(true),
		rsvp:     lipgloss.NewStyle().Foreground(ui.FgMuted).Italic(true),
	}
}

// rebuildEmailViewStyles rebuilds the email reader's styles from the
// tokens. RebuildStyles calls it once the tokens are rebuilt.
func rebuildEmailViewStyles() {
	emailViewStyles = buildEmailViewStyles()
	emailViewStyleGen++
}
