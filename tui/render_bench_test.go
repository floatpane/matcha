package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

func BenchmarkLogPanelView(b *testing.B) {
	logger := &snapshotLogger{}
	for range 10 {
		logger.Write([]byte("benchmark log line " + strings.Repeat("x", 40) + "\n"))
	}
	panel := NewLogPanel(logger)
	panel.SetSize(80, 12)

	b.ReportAllocs()
	for b.Loop() {
		_ = panel.View()
	}
}

func BenchmarkSearchOverlayView(b *testing.B) {
	overlay := NewSearchOverlay(80, 24)
	emails := make([]fetcher.Email, 10)
	for i := range emails {
		emails[i] = fetcher.Email{
			UID:     uint32(i),
			From:    "sender@example.com",
			Subject: "Benchmark email subject",
			Date:    time.Now(),
		}
	}
	overlay.results = emails
	overlay.rows = searchRows(emails)
	overlay.done = true

	b.ReportAllocs()
	for b.Loop() {
		_ = overlay.View()
	}
}

func BenchmarkInboxConstruction(b *testing.B) {
	accounts := []config.Account{{ID: "a", Email: "a@example.com"}}
	emails := make([]fetcher.Email, 500)
	for i := range emails {
		emails[i] = fetcher.Email{
			UID:       uint32(i),
			From:      "bench@example.com",
			Subject:   "Subject line " + strings.Repeat("y", 20),
			Date:      time.Now().Add(-time.Duration(i) * time.Minute),
			AccountID: "a",
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = NewInbox(emails, accounts)
	}
}

// inboxBenchEmails returns n emails of one account with distinct senders and
// subjects, the newest first.
func inboxBenchEmails(n int) []fetcher.Email {
	emails := make([]fetcher.Email, n)
	for i := range emails {
		emails[i] = fetcher.Email{
			UID:       uint32(i + 1),
			AccountID: "a",
			From:      fmt.Sprintf("Sender %d <sender%d@example.com>", i, i),
			Subject:   fmt.Sprintf("Subject line %d %s", i, strings.Repeat("y", 30)),
			Date:      time.Now().Add(-time.Duration(i) * time.Minute),
			IsRead:    i%3 == 0,
		}
	}
	return emails
}

// BenchmarkInboxSetEmails5000 measures rebuilding the list of an existing
// inbox from 5000 emails, as each folder load, refresh and tab switch does.
func BenchmarkInboxSetEmails5000(b *testing.B) {
	accounts := []config.Account{{ID: "a", Email: "a@example.com"}}
	emails := inboxBenchEmails(5000)
	inbox := NewInbox(emails, accounts)
	b.ReportAllocs()
	for i := 1; b.Loop(); i++ {
		inbox.SetEmails(emails[i%2:], accounts) // other emails than it lists
	}
}

// BenchmarkComposerHoverLongBody renders the composer as the pointer moves
// over a reply to a 2000-line thread. The body's rendering is reused while
// it stays as it was, so a frame should cost about what it costs with a
// short body.
func BenchmarkComposerHoverLongBody(b *testing.B) {
	c := newSizedComposer(100, 40)
	c.setFocusTo(focusBody)
	c.SetBody(numberedLines(2000))
	_ = c.View()

	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		c.Hover(i%100, i%40)
		_ = c.View()
	}
}
