package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/tui"
)

func draftSaved(id string) bool {
	cache, err := config.LoadDraftsCache()
	return err == nil && slices.ContainsFunc(cache.Drafts, func(d config.Draft) bool { return d.ID == id })
}

// sendSavedDraft saves a draft, sends it from a composer and returns its ID
// once the send command has finished.
func sendSavedDraft(t *testing.T, m *Model, release func()) (draftID string) {
	t.Helper()
	composer := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Hi", "Body", true)
	draft := composer.ToDraft()
	if err := config.SaveDraft(draft); err != nil {
		t.Fatal(err)
	}
	composer.SetDraftID(draft.ID)
	m.current = composer
	msgs := startCmds(updateQuickly(t, m, tui.SendEmailMsg{To: "you@example.com", Subject: "Hi", Body: "Body", AccountID: "acct"}))
	release()
	m.Update(awaitMsg[sendFinishedMsg](t, msgs, nil))
	return draft.ID
}

// In daemon mode the app is not told when the send succeeds, so it must not
// delete the draft when the undo window ends: the daemon does, after the
// email went out.
func TestDelayExpiryLeavesTheDraftToTheDaemon(t *testing.T) {
	useFreshHome(t)
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	draftID := sendSavedDraft(t, m, release)
	if m.pendingJobID != "job" {
		t.Fatalf("pendingJobID = %q, want the queued job", m.pendingJobID)
	}

	m.Update(tui.EmailDelayExpiredMsg{JobID: "job"})
	backgroundWrites.Wait()

	if !draftSaved(draftID) {
		t.Fatal("the draft was deleted when the undo window ended, before the daemon sent the email")
	}
	if got := fake.draftIDsQueued(); !slices.Equal(got, []string{draftID}) {
		t.Fatalf("the daemon was told draft %q, want %q", got, draftID)
	}
	if m.pendingDraftID != "" {
		t.Errorf("pendingDraftID = %q after the undo window, want it cleared", m.pendingDraftID)
	}
}

// With no daemon the email is sent before the app hears back (it reports no
// job), so its draft goes once the notice is over, as before.
func TestDirectSendDeletesTheDraftOnSuccess(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	composer := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Hi", "Body", true)
	draft := composer.ToDraft()
	if err := config.SaveDraft(draft); err != nil {
		t.Fatal(err)
	}
	composer.SetDraftID(draft.ID)
	m.current = composer
	m.pendingDraftID = draft.ID
	m.previousModel = composer

	m.Update(tui.EmailQueuedMsg{JobID: "", DelaySeconds: 5})
	m.Update(tui.EmailDelayExpiredMsg{JobID: ""})
	backgroundWrites.Wait()

	if draftSaved(draft.ID) {
		t.Fatal("the draft of an email that was sent survived")
	}
	if m.current != composer {
		t.Fatal("the end of the notice moved the user away from what they were doing")
	}
}

// failingCancelService cannot cancel: the email has already left.
type failingCancelService struct{ daemonclient.Service }

func (failingCancelService) CancelEmail(string) error { return errors.New("job not found") }

// A failed undo means the email probably went out. It used to come back as a
// failed send, which restored the composer and invited a duplicate.
func TestFailedUndoDoesNotRestoreTheComposer(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	composer := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Hi", "Body", true)
	m.previousModel = composer
	m.current = m.newHomeMenu()
	m.service = failingCancelService{}
	m.pendingJobID = "job"
	m.pendingDraftID = "draft-1"
	m.sendNotice = "Message sent (u to undo)"

	for _, msg := range runBatch(m.undoSendCmd()) {
		m.Update(msg)
	}

	if getCurrentComposer(m.current) != nil {
		t.Fatal("a failed undo brought the composer back")
	}
	if !m.showErrorNotif {
		t.Fatal("a failed undo showed no toast")
	}
	toast := m.errorToast.Message
	if strings.Contains(toast, "Failed to send") || !strings.Contains(toast, "may have already been sent") {
		t.Fatalf("toast = %q, want it to say the email may have already been sent", toast)
	}
	if m.sendNotice != "" || m.pendingDraftID != "" || m.previousModel != nil {
		t.Errorf("state left behind: notice %q, draft %q, previous model %T", m.sendNotice, m.pendingDraftID, m.previousModel)
	}
}
