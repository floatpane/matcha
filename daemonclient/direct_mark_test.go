package daemonclient

import (
	"context"
	"slices"
	"testing"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
)

// markProvider records every mark-read call it receives, and removes emails.
type markProvider struct {
	backend.Provider
	calls []string
	uids  [][]uint32
}

func (p *markProvider) DeleteEmails(context.Context, string, []uint32) error  { return nil }
func (p *markProvider) ArchiveEmails(context.Context, string, []uint32) error { return nil }
func (p *markProvider) MoveEmails(context.Context, []uint32, string, string) error {
	return nil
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

// TestDirectServiceTakesRemovedEmailsOffTheCache: the app opens with the
// cached list next time.
func TestDirectServiceTakesRemovedEmailsOffTheCache(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := newDirectService(&config.Config{})
	s.providers["a"] = &markProvider{}
	for name, remove := range map[string]func() error{
		"delete":  func() error { return s.DeleteEmails("a", "INBOX", []uint32{1}) },
		"archive": func() error { return s.ArchiveEmails("a", "INBOX", []uint32{1}) },
		"move":    func() error { return s.MoveEmails("a", []uint32{1}, "INBOX", "Work") },
	} {
		if err := config.SaveFolderEmailCache("INBOX", []config.CachedEmail{{UID: 1, AccountID: "a"}, {UID: 2, AccountID: "a"}}); err != nil {
			t.Fatal(err)
		}
		if err := remove(); err != nil {
			t.Fatal(err)
		}
		if cached, err := config.LoadFolderEmailCache("INBOX"); err != nil || len(cached) != 1 || cached[0].UID != 2 {
			t.Errorf("%s: the cache holds %+v (%v), want UID 2 only", name, cached, err)
		}
	}
}
