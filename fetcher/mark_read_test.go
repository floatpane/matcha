package fetcher

import (
	"context"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
)

// TestMarkingManyEmailsUsesOneConnectionAndOneStore: the flag change for a
// whole list is one STORE over one connection, not a connection per email.
func TestMarkingManyEmailsUsesOneConnectionAndOneStore(t *testing.T) {
	uids := []uint32{5, 9, 10, 11, 40}
	set := uidsToUIDSet(uids).String()
	cases := map[string]struct {
		call func(*config.Account) error
		want string
	}{
		"read": {
			call: func(a *config.Account) error {
				return MarkEmailsAsReadInMailbox(context.Background(), a, "INBOX", uids)
			},
			want: "UID STORE " + set + " +FLAGS.SILENT (\\SEEN)",
		},
		"unread": {
			call: func(a *config.Account) error {
				return MarkEmailsAsUnreadInMailbox(context.Background(), a, "INBOX", uids)
			},
			want: "UID STORE " + set + " -FLAGS.SILENT (\\SEEN)",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{}
			account := startMoveIMAPServer(t, srv)

			if err := tc.call(account); err != nil {
				t.Fatalf("mark: %v", err)
			}
			cmds := srv.commands(t)
			if n := srv.count("LOGIN"); n != 1 {
				t.Errorf("%d connections for %d emails, want 1", n, len(uids))
			}
			got := srv.mutations(t)
			if len(got) != 1 || strings.ToUpper(got[0]) != tc.want {
				t.Errorf("mutations = %q, want exactly %q (all: %q)", got, tc.want, cmds)
			}
		})
	}
}

func TestMarkingNoEmailsTouchesNothing(t *testing.T) {
	srv := &moveServer{}
	account := startMoveIMAPServer(t, srv)

	if err := MarkEmailsAsReadInMailbox(context.Background(), account, "INBOX", nil); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if cmds := srv.commands(t); len(cmds) != 0 {
		t.Errorf("commands = %q, want none", cmds)
	}
}
