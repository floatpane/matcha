package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/floatpane/matcha/theme"
)

const (
	// themePreviewMaxWidth caps the preview box width.
	themePreviewMaxWidth = 60
	// themePreviewMinWidth is the narrowest pane that still gets a preview.
	themePreviewMinWidth = 24
)

func (m *Settings) updateTheme(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	themes := m.themes

	switch msg.String() {
	case "up", "k":
		if len(themes) > 0 {
			m.themeCursor = (m.themeCursor - 1 + len(themes)) % len(themes)
		}
	case keyDown, "j":
		if len(themes) > 0 {
			m.themeCursor = (m.themeCursor + 1) % len(themes)
		}
	case keyEnter, "space", keyRight, "l":
		if m.themeCursor < len(themes) {
			selected := themes[m.themeCursor]
			theme.SetTheme(selected.Name)
			RebuildStyles()
			m.refreshSignatures() // their previews are drawn in the theme's colors
			m.cfg.Theme = selected.Name
			return m, m.saveConfig()
		}
	}
	return m, nil
}

// themePage lists the themes, previewing the highlighted one below them
// when the panel, width cells wide inside, has room for it. The rows are
// drawn when shown.
func (m *Settings) themePage(width int) settingsPage {
	themes, active, selected := m.themes, theme.ActiveTheme.Name, m.pageSelection(m.themeCursor)
	page := settingsPage{
		key:      "theme",
		bodyLen:  len(themes),
		focusTop: m.themeCursor,
		focusBot: m.themeCursor,
		rows:     true,
		selected: selected,
		help:     t("settings_theme.help"),
	}
	page.line = func(i int) string {
		rest := ""
		if themes[i].Name == active {
			rest = " " + lsStyles.accent.Render("("+t("settings_theme.current")+")")
		}
		return settingsRow(themes[i].Name, rest, i == selected)
	}

	previewTheme := theme.ActiveTheme
	if m.themeCursor >= 0 && m.themeCursor < len(m.themes) {
		previewTheme = m.themes[m.themeCursor]
	}
	if previewWidth := min(settingsTextWidth(width), themePreviewMaxWidth); previewWidth >= themePreviewMinWidth {
		page.extra = "\n" + renderThemePreview(previewTheme, previewWidth)
	}
	if !m.cfg.HideTips {
		page.note = lsStyles.tip.Render("Tip: Custom themes can be added as JSON files in ~/.config/matcha/themes/")
	}
	return page
}

// renderThemePreview renders a small mockup showing how a theme looks. The
// box is previewWidth cells wide in total (border and padding included).
func renderThemePreview(t theme.Theme, previewWidth int) string {
	previewWidth = min(previewWidth, themePreviewMaxWidth)

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.AccentDark).
		Padding(1, 2).
		Width(previewWidth)
	inner := max(1, previewWidth-box.GetHorizontalFrameSize())

	accent := lipgloss.NewStyle().Foreground(t.Accent)
	accentBold := lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
	secondary := lipgloss.NewStyle().Foreground(t.Secondary)
	muted := lipgloss.NewStyle().Foreground(t.MutedText)
	dim := lipgloss.NewStyle().Foreground(t.DimText)
	danger := lipgloss.NewStyle().Foreground(t.Danger)
	warn := lipgloss.NewStyle().Foreground(t.Warning)
	tip := lipgloss.NewStyle().Foreground(t.Tip).Italic(true)
	link := lipgloss.NewStyle().Foreground(t.Link)
	title := lipgloss.NewStyle().Foreground(t.AccentText).Background(t.AccentDark).Padding(0, 1)
	activeTab := lipgloss.NewStyle().Foreground(t.Accent).Bold(true).Underline(true)
	activeFolder := lipgloss.NewStyle().Background(t.Accent).Foreground(t.Contrast).Bold(true).Padding(0, 1)

	var b strings.Builder

	b.WriteString(title.Render("Preview: " + t.Name))
	b.WriteString("\n\n")
	b.WriteString(activeTab.Render("Inbox"))
	b.WriteString("  ")
	b.WriteString(secondary.Render("Sent"))
	b.WriteString("  ")
	b.WriteString(secondary.Render("Drafts"))
	b.WriteString("\n")
	b.WriteString(secondary.Render(strings.Repeat("─", inner)))
	b.WriteString("\n")

	b.WriteString(accentBold.Render("▌ "))
	b.WriteString(dim.Render("Alice  "))
	b.WriteString(accent.Render("Meeting tomorrow"))
	b.WriteString("  ")
	b.WriteString(muted.Render("2m ago"))
	b.WriteString("\n")
	b.WriteString("  ")
	b.WriteString(dim.Render("Bob    "))
	b.WriteString(secondary.Render("Re: Project update"))
	b.WriteString("  ")
	b.WriteString(muted.Render("1h ago"))
	b.WriteString("\n")
	b.WriteString("  ")
	b.WriteString(dim.Render("Carol  "))
	b.WriteString(secondary.Render("Quick question"))
	b.WriteString("    ")
	b.WriteString(muted.Render("3h ago"))
	b.WriteString("\n\n")

	b.WriteString(accentBold.Render("Folders"))
	b.WriteString("\n")
	b.WriteString(activeFolder.Render(" INBOX "))
	b.WriteString("  ")
	b.WriteString(secondary.Render("Sent"))
	b.WriteString("  ")
	b.WriteString(secondary.Render("Trash"))
	b.WriteString("\n\n")

	b.WriteString(accentBold.Render("Success: "))
	b.WriteString(accent.Render("Email sent!"))
	b.WriteString("\n")
	b.WriteString(danger.Render("Error: "))
	b.WriteString(danger.Render("Connection failed"))
	b.WriteString("\n")
	b.WriteString(warn.Render("Update available: v2.0"))
	b.WriteString("\n")
	b.WriteString(tip.Render("Tip: Press ? for help"))
	b.WriteString("\n")
	b.WriteString(link.Render("https://example.com"))

	// Truncate instead of wrapping so the mockup keeps its shape (and height)
	// in narrow panes.
	return box.Render(truncateLines(b.String(), inner))
}
