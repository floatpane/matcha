package tui

import (
	"testing"

	"github.com/floatpane/matcha/fetcher"
)

// A newsletter sent as one long picture must keep its width under Kitty,
// where images scroll with the text, instead of being shrunk to fit one
// screen. Sixel images are drawn only while wholly visible, so they still
// have to fit the body.
func TestTallImagesScrollOnlyWhereTheyCanBeClipped(t *testing.T) {
	for _, env := range []string{"KITTY_WINDOW_ID", "TERM_PROGRAM", "TMUX", "ZELLIJ", "SIXEL"} {
		t.Setenv(env, "")
	}
	email := fetcher.Email{Body: "<p>hi</p>", BodyMIMEType: "text/html"}

	t.Setenv("TERM", "xterm-kitty")
	ev := NewEmailView(email, 0, 80, 24, MailboxInbox, false)
	if b := ev.imageBounds(); b.MaxRows <= ev.viewport.Height() {
		t.Errorf("kitty: images limited to %d rows, the height of the body", b.MaxRows)
	}

	t.Setenv("TERM", "foot")
	ev = NewEmailView(email, 0, 80, 24, MailboxInbox, false)
	if b := ev.imageBounds(); b.MaxRows > ev.viewport.Height() {
		t.Errorf("sixel: images may be %d rows, taller than the %d-row body", b.MaxRows, ev.viewport.Height())
	}
}
