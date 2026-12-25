package notifications

import (
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
)

func TestCountUnreadDeduplicatesOverlappingStores(t *testing.T) {
	email := fetcher.Email{UID: 42, AccountID: "acct-a"}
	got := CountUnread(
		map[string][]fetcher.Email{
			"acct-a": {email},
		},
		map[string][]fetcher.Email{
			emailstore.FolderInbox: {email},
		},
	)

	if got != 1 {
		t.Fatalf("CountUnread() = %d, want 1", got)
	}
}

func TestSendNewMail(t *testing.T) {
	origSend := send
	t.Cleanup(func() { send = origSend })
	type shown struct {
		title, body string
		sound       bool
	}
	var got *shown
	send = func(title, body string, sound bool) error {
		got = &shown{title, body, sound}
		return nil
	}

	one := config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}}}
	two := config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}, {ID: "b", Email: "b@example.com"}}}
	silent, disabled := one, one
	silent.SilentNotifications = true
	disabled.DisableNotifications = true

	bob := fetcher.Email{From: "Bob Example <bob@example.com>", Subject: "Lunch?"}
	bare := fetcher.Email{From: "carol@example.com"}
	quoted := fetcher.Email{From: `"Doe, Jane" <jane@example.com>`, Subject: "Line\r\nbreak\x1b[31m"}
	for _, tc := range []struct {
		name    string
		cfg     config.Config
		arrived []fetcher.Email
		want    *shown
	}{
		{"one email", one, []fetcher.Email{bob}, &shown{"Bob Example", "Lunch?", true}},
		{"no name, no subject", one, []fetcher.Email{bare}, &shown{"carol@example.com", "(no subject)", true}},
		{"control characters", one, []fetcher.Email{quoted}, &shown{"Doe, Jane", "Line  break [31m", true}},
		{"several accounts", two, []fetcher.Email{bob}, &shown{"Bob Example", "Lunch?\na@example.com", true}},
		{"two emails", silent, []fetcher.Email{bob, bare}, &shown{"2 new emails", "Bob Example: Lunch?\ncarol@example.com: (no subject)", false}},
		{"many emails", one, []fetcher.Email{bob, bob, bob, bob, bob, bob}, &shown{"6 new emails", strings.Repeat("Bob Example: Lunch?\n", 4) + "and 2 more", true}},
		{"not fetched", one, nil, &shown{"Matcha", "New mail in INBOX (a@example.com)", true}},
		{"disabled", disabled, []fetcher.Email{bob}, nil},
	} {
		got = nil
		SendNewMail(&tc.cfg, NewMailEvent("a", "INBOX", tc.arrived))
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: showed %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
