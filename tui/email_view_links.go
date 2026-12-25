package tui

import (
	"net/url"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/cells"
)

var (
	// osc8Open is the start of a terminal hyperlink, its target captured.
	osc8Open = regexp.MustCompile(`\x1b\]8;[^;\x07\x1b]*;([^\x07\x1b]+)(?:\x07|\x1b\\)`)
	// webURL is a web address written out in text.
	webURL = regexp.MustCompile("https?://[^\\s<>\"'`]+")
)

// OpenLinkMsg asks the app to open URL in the system's browser.
type OpenLinkMsg struct {
	URL string
}

// bodyLinks returns the distinct web links of a rendered body, in reading
// order: the targets of its hyperlinks and the addresses written out in it.
func bodyLinks(text string) []string {
	// Spell each hyperlink's target out where it starts, so both kinds are
	// found in one pass, in order.
	text = cells.Strip(osc8Open.ReplaceAllString(text, " $1 "))
	var links []string
	seen := make(map[string]bool)
	for _, u := range webURL.FindAllString(text, -1) {
		u = strings.TrimRight(u, ".,;:!?]}*")
		if strings.HasSuffix(u, ")") && !strings.Contains(u, "(") {
			u = strings.TrimRight(u, ")")
		}
		if p, err := url.Parse(u); err != nil || p.Host == "" || seen[u] {
			continue
		}
		seen[u] = true
		links = append(links, u)
	}
	return links
}

// openLinkCmd offers the email's links in the palette (see LinksMsg).
func (m *EmailView) openLinkCmd() tea.Cmd {
	msg := m.LinksMsg()
	return func() tea.Msg { return msg }
}

// LinksMsg opens the palette on the email's links, where the user sees the
// whole address before opening it, or says the email has none.
func (m *EmailView) LinksMsg() tea.Msg {
	if len(m.links) == 0 {
		return InfoNotifyMsg{Message: "This email has no links", Duration: 3}
	}
	cmds := make([]PaletteCommand, len(m.links))
	for i, u := range m.links {
		cmds[i] = PaletteCommand{Title: u, Action: func() tea.Msg { return OpenLinkMsg{URL: u} }}
	}
	return OpenPaletteMsg{Commands: cmds}
}

// HasLinks reports whether the email's body has web links to open.
func (m *EmailView) HasLinks() bool {
	return len(m.links) > 0
}

func openLinkKey() string {
	return kbKey(config.Keybinds.Email.OpenLink, "o")
}
