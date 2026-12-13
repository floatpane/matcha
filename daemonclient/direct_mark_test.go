package daemonclient

import (
	"context"
	"slices"
	"testing"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

// markProvider records every mark-read call it receives.
type markProvider struct {
	backend.Provider
	calls []string
	uids  [][]uint32
}

func (p *markProvider) MarkAsRead(_ context.Context, _ string, uids []uint32) error {
	p.calls = append(p.calls, "read")
	p.uids = append(p.uids, uids)
	return nil
}

func (p *markProvider) MarkAsUnread(_ context.Context, _ string, uids []uint32) error {
	p.calls = append(p.calls, "unread")
	p.uids = append(p.uids, uids)
	return nil
}

// TestDirectServiceMarksAListWithOneProviderCall: a list of emails is one
// call (one connection), not one call per email.
func TestDirectServiceMarksAListWithOneProviderCall(t *testing.T) {
	cases := map[string]func(*directService) error{
		"read":   func(s *directService) error { return s.MarkRead("a", "INBOX", []uint32{1, 2, 3}) },
		"unread": func(s *directService) error { return s.MarkUnread("a", "INBOX", []uint32{1, 2, 3}) },
	}
	for want, call := range cases {
		t.Run(want, func(t *testing.T) {
			s := newDirectService(&config.Config{})
			p := &markProvider{}
			s.providers["a"] = p

			if err := call(s); err != nil {
				t.Fatal(err)
			}
			if len(p.calls) != 1 || p.calls[0] != want {
				t.Fatalf("provider calls = %v, want one %q call", p.calls, want)
			}
			if !slices.Equal(p.uids[0], []uint32{1, 2, 3}) {
				t.Errorf("uids = %v, want [1 2 3]", p.uids[0])
			}
		})
	}
}
