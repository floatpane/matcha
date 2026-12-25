package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// TestReplyAddresses replies to emails of the first account and checks who
// the reply goes to and which address it comes from.
func TestReplyAddresses(t *testing.T) {
	me := config.Account{ID: "me", Name: "Me", Email: "me@example.com"}
	work := config.Account{ID: "work", Name: "Me", Email: "me@work.example"}
	gmail := config.Account{ID: "gmail", Name: "Me", Email: "me@gmail.com", ServiceProvider: config.ProviderGmail}
	catchAll := config.Account{ID: "all", Name: "Me", Email: "me@mine.example", CatchAll: true}
	twoDomains := config.Account{ID: "two", Name: "Me", Email: "login", FetchEmail: "me@mine.example", SendAsEmail: "Me <me@mine.org>", CatchAll: true}

	for _, tc := range []struct {
		name     string
		accounts []config.Account
		email    fetcher.Email
		from, to string
		cc       string // of a reply-all
	}{
		{
			name:     "catch-all: delivered to an alias that is not the first recipient",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: "Carol <carol@corp.example>", To: []string{"bob@elsewhere.example", "Sales@Mine.example"}},
			from:     "Me <Sales@Mine.example>", to: "Carol <carol@corp.example>", cc: "bob@elsewhere.example",
		},
		{
			name:     "catch-all: delivered to an alias on the domain of Send-as",
			accounts: []config.Account{twoDomains},
			email:    fetcher.Email{From: "carol@corp.example", To: []string{"bob@elsewhere.example", "sales@mine.org"}},
			from:     "Me <sales@mine.org>", to: "carol@corp.example", cc: "bob@elsewhere.example",
		},
		{
			name:     "catch-all: sent to a colleague and the user",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: "carol@corp.example", To: []string{"ann@mine.example", "me@mine.example"}},
			from:     "Me <me@mine.example>", to: "carol@corp.example", cc: "ann@mine.example",
		},
		{
			name:     "catch-all: no recipient on the domain",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: "carol@corp.example", To: []string{"list@lists.example", "bob@notmine.example"}},
			from:     "Me <me@mine.example>", to: "carol@corp.example", cc: "list@lists.example, bob@notmine.example",
		},
		{
			name:     "catch-all: no recipients",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: "carol@corp.example"},
			from:     "Me <me@mine.example>", to: "carol@corp.example",
		},
		{
			name:     "catch-all: own email sent from an alias",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: "Me <sales@mine.example>", ReplyTo: []string{"sales@mine.example"}, To: []string{"carol@corp.example"}},
			from:     "Me <sales@mine.example>", to: "carol@corp.example",
		},
		{
			name:     "catch-all: own email sent from an alias, From as in the raw header",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: `"Me" <sales@mine.example>`, To: []string{"carol@corp.example"}},
			from:     "Me <sales@mine.example>", to: "carol@corp.example",
		},
		{
			name:     "catch-all: email of someone else on the domain",
			accounts: []config.Account{catchAll},
			email:    fetcher.Email{From: "Ann <ann@mine.example>", ReplyTo: []string{"ann@mine.example"}, To: []string{"carol@corp.example"}},
			from:     "Me <me@mine.example>", to: "ann@mine.example", cc: "carol@corp.example",
		},
		{
			name:     "own email",
			accounts: []config.Account{me},
			email:    fetcher.Email{From: "Me <me@example.com>", ReplyTo: []string{"me@example.com"}, To: []string{"bob@x.example", "carol@x.example", "ME@example.com"}},
			from:     "Me <me@example.com>", to: "bob@x.example, carol@x.example",
		},
		{
			name:     "own email without Reply-To, under a name that does not parse",
			accounts: []config.Account{me},
			email:    fetcher.Email{From: "Doe, Jane <me@example.com>", To: []string{"bob@x.example"}},
			from:     "Me <me@example.com>", to: "bob@x.example",
		},
		{
			name:     "own email to oneself",
			accounts: []config.Account{me},
			email:    fetcher.Email{From: "Me <me@example.com>", ReplyTo: []string{"me@example.com"}, To: []string{"", "me@example.com"}},
			from:     "Me <me@example.com>", to: "me@example.com",
		},
		{
			name:     "form sent under the user's address for a customer",
			accounts: []config.Account{me},
			email:    fetcher.Email{From: "Me <me@example.com>", ReplyTo: []string{"customer@x.example"}, To: []string{"me@example.com", "bob@x.example"}},
			from:     "Me <me@example.com>", to: "customer@x.example", cc: "bob@x.example",
		},
		{
			name:     "own email from a variant of a Gmail address",
			accounts: []config.Account{gmail},
			email:    fetcher.Email{From: "Me <m.e+news@gmail.com>", To: []string{"bob@x.example", "me+copy@gmail.com"}},
			from:     "Me <me@gmail.com>", to: "bob@x.example",
		},
		{
			name:     "email to a variant of a Gmail address",
			accounts: []config.Account{gmail},
			email:    fetcher.Email{From: "ann@x.example", To: []string{"me+shop@gmail.com", "bob@x.example"}},
			from:     "Me <me@gmail.com>", to: "ann@x.example", cc: "bob@x.example",
		},
		{
			name:     "email from another account of the user",
			accounts: []config.Account{me, work},
			email:    fetcher.Email{From: "Me <me@work.example>", ReplyTo: []string{"me@work.example"}, To: []string{"me@example.com", "bob@x.example"}},
			from:     "Me <me@example.com>", to: "me@work.example", cc: "bob@x.example",
		},
		{
			name:     "own email to another account of the user",
			accounts: []config.Account{work, me},
			email:    fetcher.Email{From: "Me <me@work.example>", ReplyTo: []string{"me@work.example"}, To: []string{"me@example.com", "bob@x.example"}},
			from:     "Me <me@work.example>", to: "me@example.com, bob@x.example",
		},
		{
			name:     "Reply-To addresses that are also recipients",
			accounts: []config.Account{me},
			email:    fetcher.Email{From: "Ann <ann@x.example>", ReplyTo: []string{"List@x.example", "ann@x.example"}, To: []string{"list@x.example", "me@example.com", "ann@x.example", "bob@x.example"}},
			from:     "Me <me@example.com>", to: "List@x.example, ann@x.example", cc: "bob@x.example",
		},
		{
			name:     "sender who is also a recipient, under a name that does not parse",
			accounts: []config.Account{me},
			email:    fetcher.Email{From: "Doe, Jane <jane@x.example>", To: []string{"jane@x.example", "me@example.com", "bob@x.example"}},
			from:     "Me <me@example.com>", to: "Doe, Jane <jane@x.example>", cc: "bob@x.example",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.config = &config.Config{Accounts: tc.accounts}
			tc.email.AccountID = tc.accounts[0].ID
			check := func(msg tea.Msg, wantCc string) {
				t.Helper()
				m.Update(msg)
				composer := getCurrentComposer(m.current)
				if composer == nil {
					t.Fatalf("%T opened no composer: the screen is a %T", msg, m.current)
				}
				from, to, cc := composer.ToDraft().FromOverride, composer.GetTo(), composer.GetCc()
				if from != tc.from || to != tc.to || cc != wantCc {
					t.Errorf("%T:\n got From %q To %q Cc %q\nwant From %q To %q Cc %q", msg, from, to, cc, tc.from, tc.to, wantCc)
				}
			}
			check(tui.ReplyToEmailMsg{Email: tc.email}, "")
			check(tui.ReplyAllEmailMsg{Email: tc.email}, tc.cc)
		})
	}
}
