package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// A reply to an HTML email used to quote its source.
func TestReplyQuotesTheTextOfAnHTMLEmail(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	email := fetcher.Email{
		AccountID: "acct", From: "Ann <ann@example.com>", To: []string{"me@example.com"},
		Body:         "<html><head><style>p { color: red }</style></head><body><p>Hello <b>there</b></p></body></html>",
		BodyMIMEType: "text/html",
	}
	for _, reply := range []tea.Msg{tui.ReplyToEmailMsg{Email: email}, tui.ReplyAllEmailMsg{Email: email}} {
		m.Update(reply)
		if got := getCurrentComposer(m.current).GetQuotedText(); !strings.HasSuffix(got, " wrote:\n> Hello there") {
			t.Errorf("%T quotes %q", reply, got)
		}
	}
}
