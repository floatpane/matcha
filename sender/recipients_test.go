package sender

import (
	"bytes"
	"net/mail"
	"slices"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
)

// Mail servers refuse names in MAIL FROM and RCPT TO.
func TestSendEmailGivesTheServerBareAddresses(t *testing.T) {
	srv := startFakeSMTP(t, "")
	account := srv.account(t)
	account.SendAsEmail = "Doe, Jane <me@example.com>"

	raw, err := SendEmail(account, []string{`"Doe, John" <john@example.com>`}, []string{"Ann <ann@example.com>"}, []string{`"b o b"@example.com`}, "s", "b", "", nil, nil, "", nil, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.mailFrom != "<me@example.com>" {
		t.Errorf("MAIL FROM:%s", srv.mailFrom)
	}
	if want := []string{"<john@example.com>", "<ann@example.com>", `<"b o b"@example.com>`}; !slices.Equal(srv.recipients, want) {
		t.Errorf("RCPT TO:%q, want %q", srv.recipients, want)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{"From": "Doe, Jane", "To": "Doe, John", "Cc": "Ann"} {
		if got, err := msg.Header.AddressList(header); err != nil || len(got) != 1 || got[0].Name != want {
			t.Errorf("%s names %v (%v), want %s", header, got, err, want)
		}
	}
}

func TestSendEmailReportsInvalidRecipientsBeforeSending(t *testing.T) {
	srv := startFakeSMTP(t, "")
	err := DeliverRaw(srv.account(t), []string{"bob@example.com", "alice"}, []byte("Subject: hi\r\n\r\nbody\r\n"))
	if err == nil || !strings.Contains(err.Error(), `invalid recipient "alice"`) {
		t.Errorf("err = %v, want one naming alice", err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.mailFrom != "" {
		t.Error("the server was contacted")
	}
}

func TestBuildEmailFromNamesOfAnyKind(t *testing.T) {
	for _, name := range []string{"Smith, Jane", "Müller, Jörg", "ACME: Support", "Jane [ACME]", `Jane "JJ" Doe`} {
		raw, err := BuildEmail(&config.Account{Name: name, Email: "me@example.com"}, []string{"bob@example.com"}, nil, nil, "s", "b", "", nil, nil, "", nil, false, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if from, err := msg.Header.AddressList("From"); err != nil || len(from) != 1 || from[0].Name != name {
			t.Errorf("%q became From: %s (%v)", name, msg.Header.Get("From"), err)
		}
	}
}
