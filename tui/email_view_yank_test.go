package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/fetcher"
)

// TestYankText copies HTML as unwrapped plain text without markup, keeps
// plain text as sent, and decodes encoded headers.
func TestYankText(t *testing.T) {
	long := strings.Repeat("word ", 40)
	html := fetcher.Email{
		Body:         "<p>" + long + "</p><p>\u00a0</p><p>\u00a0</p><p>\u00a0</p><p>bye</p>",
		BodyMIMEType: "text/html",
	}
	ev := NewEmailView(html, 0, 40, 20, MailboxInbox, false)
	got := ev.yankBodyText()
	if !strings.Contains(got, strings.TrimSpace(long)) {
		t.Errorf("HTML body was wrapped or lost:\n%q", got)
	}
	if strings.Contains(got, "<p>") || strings.Contains(got, "\x1b") || strings.Contains(got, "\n\n\n") {
		t.Errorf("HTML body kept markup, escapes or blank runs:\n%q", got)
	}

	plain := fetcher.Email{Body: "hi\r\n\r\n\r\n\r\nthere  \r\n", BodyMIMEType: "text/plain; charset=utf-8"}
	ev = NewEmailView(plain, 0, 40, 20, MailboxInbox, false)
	if got := ev.yankBodyText(); got != "hi\n\nthere" {
		t.Errorf("plain body = %q", got)
	}

	ev.email.From = "=?UTF-8?B?SsO8cmdlbg==?= <j@example.com>"
	ev.email.To = []string{"a@example.com", "b@example.com"}
	ev.email.Subject = "Hello"
	ev.email.Date = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := "From: Jürgen <j@example.com>\nTo: a@example.com, b@example.com\nSubject: Hello\nDate: Fri, 02 Jan 2026 03:04:05 +0000"
	if got := ev.yankHeadersText(); got != want {
		t.Errorf("headers =\n%s\nwant\n%s", got, want)
	}
}
