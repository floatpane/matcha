package send

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/tui"
)

type queueService struct {
	daemonclient.Service
	jobID   string
	draftID string
}

func (s *queueService) QueueEmail(_ string, _, _, _ []string, _, _, _ string, _, _ map[string][]byte, _ string, _ []string, _, _, _, _ bool, _ int, _ []byte, draftID string) (string, error) {
	s.draftID = draftID
	return s.jobID, nil
}

func queueMessage(t *testing.T, svc *queueService) tea.Msg {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	deps := &Dependencies{
		Service: svc,
		Config:  &config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}}},
	}
	return SendEmailCmd(deps, tui.SendEmailMsg{To: "b@example.com", Subject: "s", Body: "b", AccountID: "a", DraftID: "draft-1"})()
}

// The direct service sends at once and returns no job: there is nothing to
// undo, so the email must not be offered an undo window.
func TestSendEmailDirectSendHasNoUndoWindow(t *testing.T) {
	svc := &queueService{}
	msg := queueMessage(t, svc)
	if res, ok := msg.(tui.EmailResultMsg); !ok || res.Err != nil {
		t.Fatalf("a direct send returned %#v, want a successful EmailResultMsg", msg)
	}
}

func TestSendEmailQueuedJobOpensUndoWindowAndCarriesDraft(t *testing.T) {
	svc := &queueService{jobID: "job-1"}
	msg := queueMessage(t, svc)
	queued, ok := msg.(tui.EmailQueuedMsg)
	if !ok || queued.JobID != "job-1" || queued.DelaySeconds != 5 {
		t.Fatalf("a queued send returned %#v, want EmailQueuedMsg for job-1 with the 5s default delay", msg)
	}
	if svc.draftID != "draft-1" {
		t.Errorf("service got draft %q, want draft-1", svc.draftID)
	}
}
