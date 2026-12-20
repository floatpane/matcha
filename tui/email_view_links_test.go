package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
)

func TestBodyLinks(t *testing.T) {
	text := "See \x1b]8;;https://a.example/x?y=1\x07here\x1b]8;;\x07, then https://b.example/p. " +
		"Also (https://c.example/q) and https://a.example/x?y=1 again, https://w.example/Foo_(bar) " +
		"and mailto:me@example.com, javascript:alert(1)."
	want := []string{"https://a.example/x?y=1", "https://b.example/p", "https://c.example/q", "https://w.example/Foo_(bar)"}
	if got := bodyLinks(text); !slices.Equal(got, want) {
		t.Fatalf("bodyLinks = %q, want %q", got, want)
	}
}

func TestOpenLinkKeyOffersLinksInPalette(t *testing.T) {
	ev := NewEmailView(fetcher.Email{
		Body:         `<p>Read <a href="https://example.com/post">the post</a> or https://example.org/</p>`,
		BodyMIMEType: "text/html",
	}, 0, 80, 24, MailboxInbox, true)
	if !ev.HasLinks() {
		t.Fatal("email with links reports none")
	}
	_, cmd := ev.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if cmd == nil {
		t.Fatal("o did nothing")
	}
	msg := cmd()
	open, ok := msg.(OpenPaletteMsg)
	if !ok {
		t.Fatalf("o sent %T, want OpenPaletteMsg", msg)
	}
	urls := make([]string, 0, len(open.Commands))
	for _, c := range open.Commands {
		urls = append(urls, c.Title)
		if got := c.Action().(OpenLinkMsg).URL; got != c.Title {
			t.Fatalf("command %q opens %q", c.Title, got)
		}
	}
	if want := []string{"https://example.com/post", "https://example.org/"}; !slices.Equal(urls, want) {
		t.Fatalf("palette lists %q, want %q", urls, want)
	}
}

func TestOpenLinkKeyWithoutLinksNotifies(t *testing.T) {
	ev := NewEmailView(fetcher.Email{Body: "no links here", BodyMIMEType: "text/plain"}, 0, 80, 24, MailboxInbox, true)
	_, cmd := ev.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if cmd == nil {
		t.Fatal("o did nothing")
	}
	msg := cmd()
	if _, ok := msg.(InfoNotifyMsg); !ok {
		t.Fatalf("o sent %T, want InfoNotifyMsg", msg)
	}
}

func TestLinksMsgListsLinks(t *testing.T) {
	ev := NewEmailView(fetcher.Email{Body: "see https://example.com/", BodyMIMEType: "text/plain"}, 0, 80, 24, MailboxInbox, true)
	msg := ev.LinksMsg()
	open, ok := msg.(OpenPaletteMsg)
	if !ok || len(open.Commands) != 1 || open.Commands[0].Title != "https://example.com/" {
		t.Fatalf("LinksMsg = %+v", msg)
	}
}
