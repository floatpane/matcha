package send

import (
	"bytes"
	"net/mail"
	"regexp"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/tui"
)

type rawCapturingService struct {
	daemonclient.Service
	accountID string
	raw       []byte
}

func (r *rawCapturingService) QueueEmail(accountID string, _, _, _ []string, _, _, _ string, _, _ map[string][]byte, _ string, _ []string, _, _, _, _ bool, _ int, prebuiltRaw []byte, _ string) (string, error) {
	r.accountID = accountID
	r.raw = prebuiltRaw
	return "job", nil
}

func sendWithFromOverride(t *testing.T, fromOverride string) *rawCapturingService {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	svc := &rawCapturingService{}
	deps := &Dependencies{
		Service: svc,
		Config:  &config.Config{Accounts: []config.Account{{ID: "a", Email: "catchall@example.com", Name: "Owner"}}},
	}
	msg := SendEmailCmd(deps, tui.SendEmailMsg{
		To:           "b@example.com",
		Subject:      "hello",
		Body:         "body",
		AccountID:    "a",
		FromOverride: fromOverride,
	})()
	if _, ok := msg.(tui.EmailQueuedMsg); !ok {
		t.Fatalf("got %#v, want EmailQueuedMsg", msg)
	}
	return svc
}

// The service rebuilds a message from its own account config, so a From
// override only survives if the message is prebuilt locally.
func TestSendEmailFromOverridePrebuildsMessage(t *testing.T) {
	svc := sendWithFromOverride(t, "Alias <alias@example.com>")
	if svc.accountID != "a" {
		t.Fatalf("queued for account %q, want %q", svc.accountID, "a")
	}
	if len(svc.raw) == 0 {
		t.Fatal("no prebuilt message queued; the service would drop the From override")
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(svc.raw))
	if err != nil {
		t.Fatalf("parse prebuilt message: %v", err)
	}
	from, err := mail.ParseAddress(parsed.Header.Get("From"))
	if err != nil {
		t.Fatalf("parse From %q: %v", parsed.Header.Get("From"), err)
	}
	if from.Address != "alias@example.com" || from.Name != "Alias" {
		t.Fatalf("From = %v, want Alias <alias@example.com>", from)
	}
	if id := parsed.Header.Get("Message-ID"); !regexp.MustCompile(`^<[0-9a-f]+@example\.com>$`).MatchString(id) {
		t.Fatalf("Message-ID = %q, want <hex@example.com>", id)
	}
}

// A catch-all composer always fills its From field, with the account's own
// address unless the user changed it; only a changed one needs building here.
func TestSendEmailWithoutOverrideIsNotPrebuilt(t *testing.T) {
	for _, from := range []string{"", "Owner <catchall@example.com>"} {
		if svc := sendWithFromOverride(t, from); svc.raw != nil {
			t.Fatalf("From %q: got prebuilt message %q, want none", from, svc.raw)
		}
	}
}
