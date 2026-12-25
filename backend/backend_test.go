package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

func TestIsUnreachable(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{refused, true},
		{&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "imap.example.com"}}, true},
		{fmt.Errorf("jmap auth: %w", &url.Error{Op: "Get", URL: "https://jmap.example.com", Err: refused}), true},
		{fmt.Errorf("authentication error: %w", io.ErrUnexpectedEOF), true},
		{io.EOF, true},
		{fmt.Errorf("%w: %w", context.DeadlineExceeded, errors.New("some command")), true},
		{fmt.Errorf("authentication error: %w", &imap.Error{Type: imap.StatusResponseTypeNo, Text: "connection refused"}), false},
		{&fs.PathError{Op: "rename", Path: "cur/1", Err: syscall.ENOENT}, false}, // maildir
		{ErrNotSupported, false},
		{nil, false},
	} {
		if got := IsUnreachable(tt.err); got != tt.want {
			t.Errorf("IsUnreachable(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}

func TestParseSearchQuery(t *testing.T) {
	q := ParseSearchQuery(`from:alice@example.com to:bob@example.com subject:report body:revenue since:2026-01-01 before:2026-02-01 larger:10240`)
	if q.From != "alice@example.com" || q.To != "bob@example.com" || q.Subject != "report" || q.Body != "revenue" {
		t.Fatalf("parsed fields = %+v", q)
	}
	if !q.Since.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || !q.Before.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("parsed dates = since:%v before:%v", q.Since, q.Before)
	}
	if q.LargerThan != 10240 || q.Raw == "" {
		t.Fatalf("parsed size/raw = larger:%d raw:%q", q.LargerThan, q.Raw)
	}
}

func TestParseSearchQueryBareTerms(t *testing.T) {
	for input, want := range map[string][]string{
		"quarterly revenue update":                 {"quarterly", "revenue", "update"},
		"from:alice@example.com quarterly revenue": {"quarterly", "revenue"},
		`"quarterly revenue" 'last update' is:new`: {"quarterly revenue", "last update", "is:new"},
		// An apostrophe is no quote.
		"don't panic":              {"don't", "panic"},
		"O'Brien's 'don't panic'":  {"O'Brien's", "don't panic"},
		"5' cable for dogs' toys":  {"5'", "cable", "for", "dogs'", "toys"},
		"'tis the season's":        {"'tis", "the", "season's"},
		`5" pipe "not closed here`: {`5"`, "pipe", "not closed here"},
	} {
		if q := ParseSearchQuery(input); !slices.Equal(q.Text, want) || q.Body != "" {
			t.Errorf("ParseSearchQuery(%q) = Text:%q Body:%q, want Text:%q", input, q.Text, q.Body, want)
		}
	}
	if q := ParseSearchQuery("from:o'brien subject:invoice"); q.From != "o'brien" || q.Subject != "invoice" {
		t.Errorf("From:%q Subject:%q, want o'brien and invoice", q.From, q.Subject)
	}
}

func TestParseSearchQueryQuotedValues(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		from    string
		subject string
		body    string
		text    []string
	}{
		{
			name:    "double quoted subject",
			input:   `subject:"quarterly report"`,
			subject: "quarterly report",
		},
		{
			name:  "bare terms after field",
			input: `from:alice quarterly revenue`,
			from:  "alice",
			text:  []string{"quarterly", "revenue"},
		},
		{
			name:  "body prefix beside bare terms",
			input: `body:foo bar baz`,
			body:  "foo",
			text:  []string{"bar", "baz"},
		},
		{
			name:    "single quoted subject",
			input:   `subject:'quarterly report'`,
			subject: "quarterly report",
		},
		{
			name:    "mixed quoted and unquoted",
			input:   `from:alice subject:"quarterly report" revenue`,
			from:    "alice",
			subject: "quarterly report",
			text:    []string{"revenue"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := ParseSearchQuery(tt.input)
			if q.From != tt.from || q.Subject != tt.subject || q.Body != tt.body || !slices.Equal(q.Text, tt.text) {
				t.Fatalf("ParseSearchQuery(%q) = From:%q Subject:%q Body:%q Text:%q, want From:%q Subject:%q Body:%q Text:%q", tt.input, q.From, q.Subject, q.Body, q.Text, tt.from, tt.subject, tt.body, tt.text)
			}
		})
	}
}
