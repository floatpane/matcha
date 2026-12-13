package fetcher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
)

var stalledCallSites = map[string]struct {
	caps string
	call func(context.Context, *config.Account) error
}{
	"MarkEmailsAsReadInMailbox": {"", func(ctx context.Context, a *config.Account) error {
		return MarkEmailsAsReadInMailbox(ctx, a, "INBOX", []uint32{5})
	}},
	"MarkEmailsAsUnreadInMailbox": {"", func(ctx context.Context, a *config.Account) error {
		return MarkEmailsAsUnreadInMailbox(ctx, a, "INBOX", []uint32{5})
	}},
	"DeleteEmailFromMailbox": {"MOVE UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return DeleteEmailFromMailbox(ctx, a, "INBOX", 5)
	}},
	"DeleteEmailsFromMailbox": {"MOVE UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return DeleteEmailsFromMailbox(ctx, a, "INBOX", []uint32{5, 6})
	}},
	"ArchiveEmailFromMailbox": {"MOVE UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return ArchiveEmailFromMailbox(ctx, a, "INBOX", 5)
	}},
	"ArchiveEmailsFromMailbox": {"MOVE UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return ArchiveEmailsFromMailbox(ctx, a, "INBOX", []uint32{5, 6})
	}},
	"MoveEmailsToFolder": {"MOVE UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return MoveEmailsToFolder(ctx, a, []uint32{5}, "INBOX", "Projects")
	}},
	"MoveEmailToFolder": {"MOVE UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return MoveEmailToFolder(ctx, a, 5, "INBOX", "Projects")
	}},
	"DeleteEmailFromMailbox in trash": {"UIDPLUS", func(ctx context.Context, a *config.Account) error {
		return DeleteEmailFromMailbox(ctx, a, "Trash", 5)
	}},
}

// TestStalledServerWriteActionsHonourContext: a server that accepts the
// command but never replies must not hang the action past its context.
func TestStalledServerWriteActionsHonourContext(t *testing.T) {
	for name, site := range stalledCallSites {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: site.caps, hang: true}
			account := startMoveIMAPServer(t, srv)

			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()

			start := time.Now()
			errc := make(chan error, 1)
			go func() { errc <- site.call(ctx, account) }()

			select {
			case err := <-errc:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("err = %v, want context.DeadlineExceeded", err)
				}
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("returned after %s, want ~200ms", elapsed)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("action still blocked on a stalled server after its context expired")
			}

			srv.commands(t) // fails if the connection is never closed
		})
	}
}

// TestStalledLoginHonoursContext: a server that never answers LOGIN must not
// hang the action past its context either.
func TestStalledLoginHonoursContext(t *testing.T) {
	srv := &moveServer{hangLogin: true}
	account := startMoveIMAPServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	errc := make(chan error, 1)
	go func() { errc <- MarkEmailsAsReadInMailbox(ctx, account, "INBOX", []uint32{5}) }()
	select {
	case err := <-errc:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("action still blocked on a stalled LOGIN after its context expired")
	}
}
