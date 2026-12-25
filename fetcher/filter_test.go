package fetcher

import (
	"slices"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/config"
)

// An account used to hide the mail whose headers do not name its address,
// such as mail to a list or in Bcc, and its own drafts.
func TestAccountListsItsWholeMailbox(t *testing.T) {
	section := buildDeliveryHeaderSection()
	var msgs []*imapclient.FetchMessageBuffer
	add := func(subject, from, delivered string, to ...string) {
		address := func(s string) imap.Address {
			mailbox, host, _ := strings.Cut(s, "@")
			return imap.Address{Mailbox: mailbox, Host: host}
		}
		env := &imap.Envelope{Subject: subject, From: []imap.Address{address(from)}}
		for _, a := range to {
			env.To = append(env.To, address(a))
		}
		msg := &imapclient.FetchMessageBuffer{UID: imap.UID(len(msgs) + 1), Envelope: env}
		if delivered != "" {
			msg.BodySection = []imapclient.FetchBodySectionBuffer{{Section: section, Bytes: []byte("Delivered-To: " + delivered + "\r\n\r\n")}}
		}
		msgs = append(msgs, msg)
	}
	add("to icloud", "ann@x.example", "", "me@icloud.com")
	add("to mac", "ann@x.example", "", "me@mac.com")
	add("to both", "ann@x.example", "", "me@mac.com", "me@icloud.com")
	add("forwarded to mac", "ann@x.example", "me@mac.com", "old@school.example")
	add("list", "ann@x.example", "", "list@lists.example")
	add("bcc", "ann@x.example", "")
	add("draft", "me@icloud.com", "", "ann@x.example")
	add("draft as alias", "alias@icloud.com", "", "ann@x.example")
	add("draft as mac", "me@mac.com", "", "ann@x.example")
	all := []string{"to icloud", "to mac", "to both", "forwarded to mac", "list", "bcc", "draft", "draft as alias", "draft as mac"}

	cfg := &config.Config{}
	cfg.AddAccount(config.Account{ID: "icloud", ServiceProvider: "icloud", Email: "me@icloud.com"})
	cfg.AddAccount(config.Account{ID: "mac", ServiceProvider: "icloud", Email: "me@icloud.com", FetchEmail: "me@mac.com"})
	cfg.AddAccount(config.Account{ID: "catch-all", ServiceProvider: "icloud", Email: "me@icloud.com", FetchEmail: "x@mac.com", CatchAll: true})
	cfg.AddAccount(config.Account{ID: "work", ServiceProvider: "icloud", Email: "me@work.example"})
	for _, tc := range []struct {
		account string
		sent    bool
		want    []string
	}{
		{"work", false, all},
		{"catch-all", false, all},
		{"icloud", false, []string{"to icloud", "to both", "list", "bcc", "draft", "draft as alias", "draft as mac"}},
		{"mac", false, []string{"to mac", "to both", "forwarded to mac"}},
		{"work", true, all},
		{"mac", true, []string{"draft as mac"}},
		{"icloud", true, []string{"to icloud", "to mac", "to both", "forwarded to mac", "list", "bcc", "draft", "draft as alias"}},
	} {
		account := cfg.GetAccountByID(tc.account)
		var got []string
		for _, e := range filterAndBuildBatchEmails(msgs, determineFetchEmail(account), account, tc.sent, section) {
			got = append(got, e.Subject)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s (sent folder: %v) lists\n     %q\nwant %q", tc.account, tc.sent, got, tc.want)
		}
	}
}
