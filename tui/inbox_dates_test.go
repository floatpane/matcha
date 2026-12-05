package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// recentEmails returns emails of account a1 that came the given time ago,
// newest first as given, with long subjects that every row cuts.
func recentEmails(ages ...time.Duration) []fetcher.Email {
	now := time.Now()
	emails := make([]fetcher.Email, len(ages))
	for i, age := range ages {
		emails[i] = fetcher.Email{
			UID:       uint32(i + 1),
			From:      fmt.Sprintf("Sender %d <s%d@example.com>", i+1, i+1),
			Subject:   fmt.Sprintf("Subject number %d %s", i+1, strings.Repeat("x", 80)),
			Date:      now.Add(-age),
			AccountID: "a1",
		}
	}
	return emails
}

// inboxRowText is the row of the email list showing needle in the frame
// the folder inbox draws now, without styles and without the panel's
// borders.
func inboxRowText(t *testing.T, fi *FolderInbox, needle string) string {
	t.Helper()
	in := fi.inboxPaneRect()
	x, _, w, _ := fi.inbox.listPanel().Inner()
	for _, line := range strings.Split(ansi.Strip(fi.View().Content), "\n") {
		if row := ansi.Cut(line, in.x+x, in.x+x+w); strings.Contains(row, needle) {
			return row
		}
	}
	t.Fatalf("no row shows %q", needle)
	return ""
}

// TestInboxNarrowRowsCompactDates: on the 53-cell rows of an 80x24 mail
// screen, recent emails are dated in the compact form ("6h"), so the
// subject keeps more room than the full form ("6 hours ago") would leave
// it; 100-cell rows keep the full form.
func TestInboxNarrowRowsCompactDates(t *testing.T) {
	ages := []time.Duration{6*time.Hour + time.Minute, 37 * time.Minute, 50 * time.Hour}
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, recentEmails(ages...), 80, 24)
	if w := fi.inbox.list.Width(); w != 53 {
		t.Fatalf("the rows are %d cells wide, want 53", w)
	}
	row := inboxRowText(t, fi, "Sender 1 ")
	short := tn("time.short_hour", 6, nil)
	if !strings.HasSuffix(row, " "+short+" ") || strings.Contains(row, tn("time.hour_ago", 6, nil)) {
		t.Fatalf("the narrow row does not end in the compact date %q: %q", short, row)
	}
	full := 0
	for _, age := range ages {
		full = max(full, ansi.StringWidth(formatInboxDate(time.Now().Add(-age), "", false)))
	}
	start := strings.Index(row, "Subject number 1")
	head, _, ok := strings.Cut(row[start:], "…")
	if !ok {
		t.Fatalf("the subject is not cut: %q", row)
	}
	if got, fullRoom := ansi.StringWidth(head)+1, inboxRowColumns(53, 0, full).subject; got <= fullRoom {
		t.Fatalf("the subject gets %d cells, no more than the %d the full dates leave it: %q", got, fullRoom, row)
	}

	wide := NewInbox(recentEmails(ages...), one)
	wide.SetSize(102, 10)
	if w := wide.list.Width(); w != 100 {
		t.Fatalf("the wide rows are %d cells wide, want 100", w)
	}
	long := tn("time.hour_ago", 6, nil)
	if row := strings.Split(ansi.Strip(wide.View().Content), "\n")[1]; !strings.Contains(row, " "+long+" ") {
		t.Fatalf("the wide row lost the full date %q: %q", long, row)
	}
}

// TestCompactRowDates: the compact form dates a recent email in the short
// relative form, and an email older than a week in the user's layout
// without its time (and without its year in this year); with detailed
// dates on, every date reads the same in both forms.
func TestCompactRowDates(t *testing.T) {
	const layout = "02/01/2006 15:04"
	now := time.Now()
	old, lastYear := now.AddDate(0, 0, -30), now.AddDate(-1, 0, 0)
	recent := now.Add(-6 * time.Hour)
	for _, when := range []time.Time{old, recent} {
		full := formatRowDate(when, layout, true, false)
		if compact := formatRowDate(when, layout, true, true); compact != full {
			t.Errorf("%v with detailed dates: compact %q, full %q", when, compact, full)
		}
	}
	oldLayout := "02/01"
	if old.Year() != now.Year() {
		oldLayout = "02/01/2006"
	}
	if got, want := formatRowDate(old, layout, false, true), old.Format(oldLayout); got != want {
		t.Errorf("an email of a month ago is dated %q in the compact form, want %q", got, want)
	}
	if got, want := formatRowDate(lastYear, layout, false, true), lastYear.Format("02/01/2006"); got != want {
		t.Errorf("an email of last year is dated %q in the compact form, want %q", got, want)
	}
	if got, want := formatRowDate(recent, "", false, true), tn("time.short_hour", 6, nil); got != want {
		t.Errorf("a recent email is dated %q in the compact form, want %q", got, want)
	}
}

// TestCompactDateLayout: the compact layout keeps the day and the month,
// and the year when asked, in the layout's order and with its separators;
// it drops the time of day, the weekday and the separator they leave at
// the end, keeps a unit glued to the last number, and leaves whole a
// layout without a day and a month.
func TestCompactDateLayout(t *testing.T) {
	for _, tc := range []struct{ layout, short, long string }{
		{"02/01/2006 15:04", "02/01", "02/01/2006"},
		{"01/02/2006 03:04 PM", "01/02", "01/02/2006"},
		{"2006-01-02 15:04", "01-02", "2006-01-02"},
		{"02.01.2006 15:04", "02.01", "02.01.2006"},
		{"2006年01月02日 15:04", "01月02日", "2006年01月02日"},
		{"Monday, 02 January 2006 15:04:05 -0700", "02 January", "02 January 2006"},
		{"Jan 02, 2006", "Jan 02", "Jan 02, 2006"},
		{"15:04", "15:04", "15:04"},
		{"", "", ""},
	} {
		if got := compactDateLayout(tc.layout, false); got != tc.short {
			t.Errorf("compactDateLayout(%q, false) = %q, want %q", tc.layout, got, tc.short)
		}
		if got := compactDateLayout(tc.layout, true); got != tc.long {
			t.Errorf("compactDateLayout(%q, true) = %q, want %q", tc.layout, got, tc.long)
		}
	}
}

// TestInboxNarrowRowsCompactAbsoluteDates: under the layout the app passes
// by default (config's DD/MM/YYYY HH:MM), an email older than a week no
// longer widens the narrow rows' date column to the whole layout: its row
// shows the compact date, and the subjects keep more room than the full
// dates would leave them on the 53-cell rows of an 80x24 mail screen.
func TestInboxNarrowRowsCompactAbsoluteDates(t *testing.T) {
	layout := (&config.Config{}).GetDateFormat()
	ages := []time.Duration{6*time.Hour + time.Minute, 37 * time.Minute, 50 * time.Hour, 20 * 24 * time.Hour}
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, recentEmails(ages...), 80, 24)
	fi.SetDateFormat(layout)
	if w := fi.inbox.list.Width(); w != 53 {
		t.Fatalf("the rows are %d cells wide, want 53", w)
	}

	old := time.Now().Add(-ages[3])
	compact := old.Format("02/01")
	if old.Year() != time.Now().Year() {
		compact = old.Format("02/01/2006")
	}
	if row := inboxRowText(t, fi, "Sender 4 "); !strings.HasSuffix(row, " "+compact+" ") {
		t.Fatalf("the old email's narrow row does not end in %q: %q", compact, row)
	}

	full := 0
	for _, age := range ages {
		full = max(full, ansi.StringWidth(formatInboxDate(time.Now().Add(-age), layout, false)))
	}
	row := inboxRowText(t, fi, "Sender 1 ")
	_, subject, found := strings.Cut(row, "Subject number 1")
	head, _, ok := strings.Cut("Subject number 1"+subject, "…")
	if !found || !ok {
		t.Fatalf("the subject is not cut: %q", row)
	}
	if got, fullRoom := ansi.StringWidth(head)+1, inboxRowColumns(53, 0, full).subject; got <= fullRoom {
		t.Fatalf("the subject gets %d cells, no more than the %d the full dates leave it: %q", got, fullRoom, row)
	}
}

// TestInboxCompactDateColumnStays: narrow rows measure their date column
// in the compact form over the whole list, so scrolling the widest compact
// date ("now") into view moves neither where the subjects are cut.
func TestInboxCompactDateColumnStays(t *testing.T) {
	RebuildStyles()
	ages := []time.Duration{10 * time.Second}
	for h := 1; h <= 9; h++ {
		ages = append(ages, time.Duration(h)*time.Hour+time.Minute)
	}
	inbox := NewInbox(recentEmails(ages...), []config.Account{{ID: "a1", Email: "me@example.com"}})
	inbox.SetSize(60, 8)
	if !compactRowDates(inbox.list.Width()) {
		t.Fatalf("rows %d cells wide are not narrow", inbox.list.Width())
	}

	// cut returns the cell where the row of subject is cut, in the frame
	// drawn now.
	cut := func(subject string) int {
		t.Helper()
		for _, line := range strings.Split(ansi.Strip(inbox.View().Content), "\n") {
			if strings.Contains(line, subject) {
				head, _, _ := strings.Cut(line, "…")
				return ansi.StringWidth(head)
			}
		}
		t.Fatalf("%q is not on screen", subject)
		return 0
	}
	// The window first shows rows dated "1h" and later only, then the
	// first row, dated "now".
	inbox.scrollTo(3)
	before := cut("Subject number 5 ")
	inbox.scrollTo(0)
	if after := cut("Subject number 5 "); after != before {
		t.Fatalf("scrolling the widest date into view moved the cut from %d to %d", before, after)
	}
}
