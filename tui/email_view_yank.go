package tui

import (
	"fmt"
	"mime"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/view"
)

var blankLinesRe = regexp.MustCompile(`\n{3,}`)

// yankBodyText is the email body as plain text: the raw body for plain-text
// mail, otherwise the rendered body without images or wrapping.
func (m *EmailView) yankBodyText() string {
	body := m.email.Body
	if !strings.HasPrefix(m.email.BodyMIMEType, "text/plain") {
		if rendered, err := view.RenderBody(body, m.email.BodyMIMEType, nil, H1Style, H2Style, BodyStyle, view.RenderOptions{DisableImages: true}); err == nil {
			body = rendered.Text
		}
		body = ansi.Strip(body)
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "")
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.TrimSpace(blankLinesRe.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// yankHeadersText is the email's From, To, Subject and Date headers.
func (m *EmailView) yankHeadersText() string {
	dec := new(mime.WordDecoder)
	decode := func(s string) string {
		if d, err := dec.DecodeHeader(s); err == nil {
			s = d
		}
		return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", " ").Replace(s))
	}
	date := ""
	if !m.email.Date.IsZero() {
		date = m.email.Date.Format(time.RFC1123Z)
	}
	return fmt.Sprintf("From: %s\nTo: %s\nSubject: %s\nDate: %s",
		decode(m.email.From), decode(strings.Join(m.email.To, ", ")), decode(m.email.Subject), date)
}

// copyToClipboard copies text off the UI thread. Without a system clipboard
// tool (no xclip/wl-copy, or over SSH) it falls back to the terminal's
// clipboard (OSC 52).
func copyToClipboard(text, done string) tea.Cmd {
	return func() tea.Msg {
		if err := clipboard.WriteAll(text); err != nil {
			return tea.BatchMsg{tea.SetClipboard(text), func() tea.Msg { return InfoNotifyMsg{Message: done, Duration: 3} }}
		}
		return InfoNotifyMsg{Message: done, Duration: 3}
	}
}

// PasteClipboard answers the paste key in a text field drawn over another
// view with a tea.PasteMsg, which finds its way to the field. The field's own
// answer cannot be told from a message for the view below.
func PasteClipboard() tea.Msg {
	text, _ := clipboard.ReadAll()
	return tea.PasteMsg{Content: text}
}
