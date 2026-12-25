package send

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/tui"
)

type recordingService struct {
	daemonclient.Service
	queued bool
}

func (r *recordingService) QueueEmail(string, []string, []string, []string, string, string, string, map[string][]byte, map[string][]byte, string, []string, bool, bool, bool, bool, int, []byte, string) (string, error) {
	r.queued = true
	return "job", nil
}

// An unreadable attachment used to be logged and skipped, sending the email
// without it.
func TestSendEmailFailsOnUnreadableAttachment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	svc := &recordingService{}
	deps := &Dependencies{
		Service: svc,
		Config:  &config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}}},
	}
	missing := filepath.Join(t.TempDir(), "report.pdf")
	msg := SendEmailCmd(deps, tui.SendEmailMsg{
		To:              "b@example.com",
		Subject:         "report",
		Body:            "attached",
		AccountID:       "a",
		AttachmentPaths: []string{missing},
	})()
	res, ok := msg.(tui.EmailResultMsg)
	if !ok || res.Err == nil || !strings.Contains(res.Err.Error(), "report.pdf") {
		t.Fatalf("got %#v, want EmailResultMsg error naming the attachment", msg)
	}
	if svc.queued {
		t.Fatal("email was queued without its attachment")
	}
}

// Two files of the same name are two attachments.
func TestReadAttachmentsKeepsFilesOfTheSameName(t *testing.T) {
	paths := make([]string, 2)
	for i, content := range []string{"first", "second"} {
		paths[i] = filepath.Join(t.TempDir(), "report.pdf")
		if err := os.WriteFile(paths[i], []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	attachments := map[string][]byte{}
	if err := readAttachments(attachments, paths); err != nil {
		t.Fatal(err)
	}
	if len(attachments) != 2 || string(attachments["report.pdf"]) != "first" || string(attachments["report (2).pdf"]) != "second" {
		t.Errorf("attachments = %q", attachments)
	}
}
