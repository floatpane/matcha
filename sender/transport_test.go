package sender

import (
	"bytes"
	"slices"
	"testing"

	"github.com/floatpane/matcha/config"
)

// POP3 accounts have no service provider, only the servers the user entered.
func TestDeliverRawUsesTheSMTPServerOfAPOP3Account(t *testing.T) {
	srv := startFakeSMTP(t, "")
	account := srv.account(t)
	account.Protocol, account.ServiceProvider = "pop3", ""
	raw := []byte("Subject: hi\r\n\r\nbody\r\n")
	if err := DeliverRaw(account, []string{"you@example.com"}, raw); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !bytes.Equal(srv.data, raw) {
		t.Errorf("the server received %q, want %q", srv.data, raw)
	}
}

func TestDeliverRawPrefersSMTPToJMAPIfConfigured(t *testing.T) {
	original := SubmitJMAP
	t.Cleanup(func() { SubmitJMAP = original })
	var from string
	var recipients []string
	SubmitJMAP = func(_ *config.Account, f string, r []string, _ []byte) error {
		from, recipients = f, r
		return nil
	}

	srv := startFakeSMTP(t, "")
	account := srv.account(t)
	account.Protocol, account.ServiceProvider = "jmap", ""
	account.SendAsEmail = "Me <alias@example.com>"
	deliver := func() {
		t.Helper()
		if err := DeliverRaw(account, []string{"Bob <bob@example.com>"}, []byte("Subject: hi\r\n\r\nbody\r\n")); err != nil {
			t.Fatal(err)
		}
	}
	deliver()
	if from != "" {
		t.Error("the email went through JMAP although an SMTP server is configured")
	}
	account.SMTPServer = ""
	deliver()
	if from != "alias@example.com" || !slices.Equal(recipients, []string{"bob@example.com"}) {
		t.Errorf("submitted from %q to %q, want bare addresses", from, recipients)
	}
}
