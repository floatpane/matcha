package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/daemonrpc"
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
}

// newEmail opens a composer on an email that is not in Drafts.
func newEmail(m *Model) *tui.Composer {
	return tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Hi", "Body", true)
}

// startSend sends the email in composer, as its Send button does.
func startSend(t *testing.T, m *Model, composer *tui.Composer) <-chan tea.Msg {
	t.Helper()
	m.current = composer
	return startCmds(updateQuickly(t, m, tui.SendEmailMsg{
		To: composer.GetTo(), Subject: composer.GetSubject(), Body: composer.GetBody(),
		AttachmentPaths: composer.GetAttachmentPaths(), AccountID: "acct",
	}))
}

// finishSend hands m the outcome of a send once its command has finished.
func finishSend(t *testing.T, m *Model, msgs <-chan tea.Msg) {
	t.Helper()
	m.Update(awaitMsg[sendFinishedMsg](t, msgs, nil))
}

// An email the daemon could not send used to be gone, unless it had been
// opened from Drafts. It must be there, with the headers of a reply and the
// attachments of a forward, and the error and the home screen must lead to it.
func TestEmailTheDaemonCannotSendIsKeptInDrafts(t *testing.T) {
	for name, fill := range map[string]func(*tui.Composer){
		"new": func(*tui.Composer) {},
		"reply": func(c *tui.Composer) {
			c.SetReplyContext("<2@example.com>", []string{"<1@example.com>", "<2@example.com>"})
			c.SetQuotedText("\n\nAnn wrote:\n> Hello")
		},
		"forward": func(c *tui.Composer) {
			c.SetForwarded(&config.ForwardedMessage{
				HTML:        "<p>Hello</p>",
				Attachments: []config.ForwardedAttachment{{Filename: "a.pdf", Data: []byte("pdf")}},
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			useFreshHome(t)
			useSlowService(t, newFakeService(true))()
			m := newConfiguredModel(t)
			composer := newEmail(m)
			fill(composer)
			finishSend(t, m, startSend(t, m, composer))
			m.Update(tui.EmailDelayExpiredMsg{JobID: "job"})
			data, err := json.Marshal(daemonrpc.SendFailedEvent{JobID: "job", Subject: "Hi", Error: "550 rejected"})
			if err != nil {
				t.Fatal(err)
			}
			m.Update(serviceEventMsg{svc: m.service, event: &daemonrpc.Event{Type: daemonrpc.EventSendFailed, Data: data}})

			drafts := config.GetAllDrafts()
			if len(drafts) != 1 {
				t.Fatalf("Drafts holds %d emails after the failed send, want the one that failed", len(drafts))
			}
			draft := drafts[0]
			draft.CreatedAt, draft.UpdatedAt = time.Time{}, time.Time{}
			if want := composer.ToDraft(); !reflect.DeepEqual(draft, want) {
				t.Errorf("draft = %+v, want %+v", draft, want)
			}
			if toast := m.errorToast.Message; !strings.Contains(toast, "kept in Drafts") {
				t.Errorf("toast = %q, want it to say where the email is", toast)
			}
			if home := ansi.Strip(m.current.View().Content); !strings.Contains(home, "Drafts") {
				t.Errorf("the home screen does not list Drafts:\n%s", home)
			}
		})
	}
}

// The daemon deletes the draft of an email it has sent, so a draft written
// after the daemon got the email could stay for good.
func TestDraftIsSavedBeforeTheDaemonGetsTheEmail(t *testing.T) {
	useFreshHome(t)
	fake := newFakeService(true)
	fake.onQueue = config.DeleteDraft // fails when there is no draft yet
	useSlowService(t, fake)()
	m := newConfiguredModel(t)
	finishSend(t, m, startSend(t, m, newEmail(m)))

	if queued, _ := fake.counts(); queued != 1 {
		t.Fatal("the daemon got the email before its draft was saved")
	}
	if drafts := config.GetAllDrafts(); len(drafts) != 0 {
		t.Fatalf("the email was sent, but Drafts holds %+v", drafts)
	}
}

// Without the daemon the email has been sent once the app hears back, so its
// draft goes then: a user who quits would never see the notice end.
func TestDirectSendDeletesTheDraftOnSuccess(t *testing.T) {
	for name, quit := range map[string]bool{"sent": false, "sent while quitting": true} {
		t.Run(name, func(t *testing.T) {
			useFreshHome(t)
			release := useSlowService(t, newFakeService(false))
			m := newConfiguredModel(t)
			composer := newEmail(m)
			if err := config.SaveDraft(composer.ToDraft()); err != nil {
				t.Fatal(err)
			}
			msgs := startSend(t, m, composer)
			if quit {
				m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
			}
			release()
			finishSend(t, m, msgs)

			if m.quitting != quit {
				t.Errorf("quitting = %v, want %v", m.quitting, quit)
			}
			if draftSaved(composer.GetDraftID()) {
				t.Error("the draft of an email that was sent survived")
			}
			next := newEmail(m)
			m.current = next
			m.Update(tui.EmailDelayExpiredMsg{})
			if m.current != next {
				t.Error("the end of the notice moved the user away from what they were doing")
			}
		})
	}
}

// With two emails being sent, the one that goes out must leave the draft of
// the one that fails, whose composer is gone by then.
func TestDirectSendDeletesOnlyItsOwnDraft(t *testing.T) {
	useFreshHome(t)
	fake := newFakeService(false)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	sent, failed := newEmail(m), newEmail(m)
	fake.onQueue = func(draftID string) error {
		if draftID == failed.GetDraftID() {
			return errors.New("550 rejected")
		}
		return nil
	}
	sentMsgs, failedMsgs := startSend(t, m, sent), startSend(t, m, failed)
	release()
	finishSend(t, m, sentMsgs)
	m.Update(tui.EmailDelayExpiredMsg{}) // the notice of the sent email ends
	finishSend(t, m, failedMsgs)

	if draftSaved(sent.GetDraftID()) || !draftSaved(failed.GetDraftID()) {
		t.Errorf("Drafts holds %+v, want only the email that failed", config.GetAllDrafts())
	}
	if toast := m.errorToast.Message; !strings.Contains(toast, "kept in Drafts") {
		t.Errorf("toast = %q, want it to say where the email is", toast)
	}
}

// An email that cannot be handed over, here because an attachment is gone,
// comes back in the composer. It is in Drafts as well until it is sent.
func TestFailedSendKeepsTheDraftUntilSentAgain(t *testing.T) {
	useFreshHome(t)
	useSlowService(t, newFakeService(false))()
	m := newConfiguredModel(t)
	composer := newEmail(m)
	attachment := filepath.Join(t.TempDir(), "report.pdf")
	composer.Update(tui.FileSelectedMsg{Paths: []string{attachment}})
	finishSend(t, m, startSend(t, m, composer))

	if getCurrentComposer(m.current) != composer {
		t.Fatalf("after the failed send the screen is a %T, want the composer", m.current)
	}
	draft := config.GetDraft(composer.GetDraftID())
	if draft == nil || !slices.Equal(draft.AttachmentPaths, []string{attachment}) {
		t.Fatalf("draft = %+v, want the email with its attachment", draft)
	}
	if toast := m.errorToast.Message; !strings.Contains(toast, "kept in Drafts") || !strings.Contains(toast, "report.pdf") {
		t.Errorf("toast = %q, want it to say why the email was not sent and where it is", toast)
	}

	if err := os.WriteFile(attachment, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	finishSend(t, m, startSend(t, m, composer))
	if drafts := config.GetAllDrafts(); len(drafts) != 0 {
		t.Errorf("the email was sent, but Drafts holds %+v", drafts)
	}
}

// An email that is undone, changed and sent again stays one draft.
func TestUndoneSendKeepsOneDraft(t *testing.T) {
	useFreshHome(t)
	fake := newFakeService(true)
	useSlowService(t, fake)()
	m := newConfiguredModel(t)
	composer := newEmail(m)
	finishSend(t, m, startSend(t, m, composer))
	for _, msg := range runBatch(m.undoSendCmd()) {
		m.Update(msg)
	}
	if getCurrentComposer(m.current) != composer {
		t.Fatalf("after the undo the screen is a %T, want the composer", m.current)
	}
	composer.SetBody("Changed")
	finishSend(t, m, startSend(t, m, composer))

	if drafts := config.GetAllDrafts(); len(drafts) != 1 || drafts[0].Body != "Changed" {
		t.Errorf("Drafts holds %+v, want only the changed email", drafts)
	}
	id := composer.GetDraftID()
	if got := fake.draftIDsQueued(); !slices.Equal(got, []string{id, id}) {
		t.Errorf("the daemon was told drafts %q, want %q both times", got, id)
	}
}

// A draft that cannot be saved would leave nothing of an email that is not
// sent either, so the email stays in the composer.
func TestEmailIsNotSentWithoutADraft(t *testing.T) {
	useFreshHome(t)
	fake := newFakeService(true)
	useSlowService(t, fake)()
	m := newConfiguredModel(t)
	dir, err := config.GetCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "drafts.json"), []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	composer := newEmail(m)
	finishSend(t, m, startSend(t, m, composer))

	if queued, _ := fake.counts(); queued != 0 || getCurrentComposer(m.current) != composer {
		t.Fatalf("%d emails queued and the screen is a %T, want none and the composer", queued, m.current)
	}
	if toast := m.errorToast.Message; !strings.Contains(toast, "could not save draft") || strings.Contains(toast, "kept in Drafts") {
		t.Errorf("toast = %q, want it to say that the draft could not be saved", toast)
	}
}

// A patch has no draft its failed send could point to.
func TestFailedPatchSendDoesNotMentionDrafts(t *testing.T) {
	m := newConfiguredModel(t)
	form := tui.NewPatchSend(m.config.Accounts)
	m.previousModel, m.current = form, tui.NewStatus("Generating and sending patch...")
	m.Update(tui.EmailResultMsg{Err: errors.New("550 rejected")})
	if toast := m.errorToast.Message; m.current != form || toast != "Failed to send: 550 rejected" {
		t.Fatalf("the screen is a %T with the toast %q, want the form and only the error", m.current, toast)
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
	if m.sendNotice != "" || m.previousModel != nil {
		t.Errorf("state left behind: notice %q, previous model %T", m.sendNotice, m.previousModel)
	}
}
