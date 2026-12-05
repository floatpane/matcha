package tui

import (
	"charm.land/lipgloss/v2"
)

// inboxStyleSet holds the styles the mail screen draws its text with. They
// are built from the design tokens, which change while the program runs
// (the terminal reports its background, the user switches themes), so
// RebuildStyles rebuilds them through rebuildInboxStyles; every row of
// every frame shares them instead of building its own.
type inboxStyleSet struct {
	// unread and read draw the sender and subject of a row, unreadDate
	// and readDate its date.
	unread, read, unreadDate, readDate lipgloss.Style
	// account draws the account column of the ALL tab.
	account lipgloss.Style
	// muted draws secondary text: idle tabs, the empty and loading states,
	// the footer status, the overlays' notes.
	muted lipgloss.Style
	// accent draws accent text: the active folder's unread count, the busy
	// glyph; activeTab the label of the selected account tab.
	accent, activeTab lipgloss.Style
	// folderUnread and folderRead draw folder names, folderCount the
	// unread counts of folders and account tabs.
	folderUnread, folderRead, folderCount lipgloss.Style
	// unreadMark and visualMark are the marks drawn in a row's second cell
	// for an unread email and a row picked in visual mode.
	unreadMark, visualMark string
}

// inboxStyles are the styles the mail screen draws with.
var inboxStyles = buildInboxStyles()

// focusedBorderColor and unfocusedBorderColor color the separator between
// the panes of a reply split view: the focused pane's border and the other
// one's. They follow the tokens like inboxStyles.
var (
	focusedBorderColor   = ui.BorderFocus
	unfocusedBorderColor = ui.Border
)

// buildInboxStyles derives the mail screen's styles from the current tokens.
func buildInboxStyles() inboxStyleSet {
	mark := lipgloss.NewStyle().Foreground(ui.Accent)
	return inboxStyleSet{
		unread:       lipgloss.NewStyle().Foreground(ui.Fg).Bold(true),
		read:         lipgloss.NewStyle().Foreground(ui.FgMuted),
		unreadDate:   lipgloss.NewStyle().Foreground(ui.FgMuted),
		readDate:     lipgloss.NewStyle().Foreground(ui.FgFaint),
		account:      lipgloss.NewStyle().Foreground(ui.FgFaint),
		muted:        lipgloss.NewStyle().Foreground(ui.FgMuted),
		accent:       lipgloss.NewStyle().Foreground(ui.AccentStrong),
		activeTab:    lipgloss.NewStyle().Foreground(ui.AccentStrong).Bold(true),
		folderUnread: lipgloss.NewStyle().Foreground(ui.Fg).Bold(true),
		folderRead:   lipgloss.NewStyle().Foreground(ui.FgMuted),
		folderCount:  lipgloss.NewStyle().Foreground(ui.FgFaint),
		unreadMark:   mark.Render(inboxUnreadGlyph),
		visualMark:   mark.Render(inboxVisualGlyph),
	}
}

// rebuildInboxStyles rebuilds the mail screen's styles and border colors
// from the tokens. RebuildStyles calls it once the tokens are rebuilt.
func rebuildInboxStyles() {
	inboxStyles = buildInboxStyles()
	focusedBorderColor = ui.BorderFocus
	unfocusedBorderColor = ui.Border
}
