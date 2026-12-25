package app

import (
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

var ctrlC = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}

// slowService is a mail service whose deletes and sends last until released.
// Like the daemon's client it closes once its calls have ended.
type slowService struct {
	*actionService
	release chan struct{}
}

func (s *slowService) DeleteEmails(account, folder string, uids []uint32) error {
	err := s.actionService.DeleteEmails(account, folder, uids)
	<-s.release
	s.record("deleted")
	return err
}

func (s *slowService) QueueEmail(string, []string, []string, []string, string, string, string, map[string][]byte, map[string][]byte, string, []string, bool, bool, bool, bool, int, []byte, string) (string, error) {
	<-s.release
	return "", nil
}

func (s *slowService) Close() error {
	<-s.release
	return nil
}

func (s *slowService) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// newSlowModel is a model that shows Trash and has a slowService.
func newSlowModel(t *testing.T) (*Model, *slowService) {
	t.Helper()
	m, svc := newTrashShownModel(t)
	slow := &slowService{actionService: svc, release: make(chan struct{})}
	m.service = daemonclient.StartServiceFunc(func() daemonclient.Service { return slow })
	m.updateSubordinates()
	return m, slow
}

// newRemovalUnderWay is a slow model with a delete under way.
func newRemovalUnderWay(t *testing.T) (*Model, *slowService) {
	t.Helper()
	m, svc := newSlowModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	_, call := m.Update(tui.ActionGracePeriodExpiredMsg{JobID: m.actionManager.PendingAction().JobID})
	startCmds(call)
	awaitCall(t, svc, "delete a/Trash")
	return m, svc
}

func awaitCall(t *testing.T, svc *slowService, call string) {
	t.Helper()
	eventually(t, "the mail server is asked for: "+call, func() bool { return slices.Contains(svc.recorded(), call) })
}

// finish runs m.Finish, which must return long before finishWait.
func finish(t *testing.T, m *Model) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		m.Finish()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Finish still waits")
	}
}

// A closed terminal window or a SIGTERM ends the program without a word to
// the model.
func TestFinishKeepsTheEmailBeingWritten(t *testing.T) {
	for name, open := range map[string]func(m *Model, email *tui.Composer){
		"on screen": func(m *Model, email *tui.Composer) { m.current = email },
		"beside the original": func(m *Model, email *tui.Composer) {
			m.current = tui.NewReplySplitView(fetcher.Email{}, email, config.SplitPaneHorizontal, true, 100, 30)
		},
		"behind the file picker": func(m *Model, email *tui.Composer) {
			m.current = email
			m.Update(tui.GoToFilePickerMsg{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			useFreshHome(t)
			m := newConfiguredModel(t)
			open(m, newEmail(m))
			finish(t, m)
			if got := draftSubjects(); !slices.Equal(got, []string{"Hi"}) {
				t.Errorf("Drafts holds %q, want the email", got)
			}
		})
	}
}

func TestFinishCommitsTheRemovalInItsUndoWindow(t *testing.T) {
	m, svc := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	m.Update(tui.MoveEmailToFolderMsg{UID: 6, AccountID: "a", SourceFolder: "Trash", DestFolder: "INBOX"})
	finish(t, m)
	slices.Sort(svc.calls)
	if want := []string{"delete a/Trash", "move a Trash->INBOX"}; !slices.Equal(svc.calls, want) {
		t.Errorf("the mail server was asked to %q, want %q", svc.calls, want)
	}
}

func TestFinishWaitsForTheRemovalUnderWay(t *testing.T) {
	m, svc := newRemovalUnderWay(t)
	time.AfterFunc(50*time.Millisecond, func() { close(svc.release) })
	finish(t, m)
	if got := svc.recorded(); !slices.Equal(got, []string{"delete a/Trash", "deleted"}) {
		t.Errorf("when Finish returned the mail server had got %q, want one delete that is done", got)
	}
}

// A removal that waits for the mail server gets one last try, whatever ends the
// program, and only one: the shell would have to wait for each.
func TestWaitingRemovalGetsOneLastTry(t *testing.T) {
	for name, end := range map[string]func(m *Model){
		"signal": func(*Model) {},
		"quit": func(m *Model) {
			_, cmd := m.Update(ctrlC)
			for _, msg := range runBatch(cmd) {
				m.Update(msg)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, svc := newOfflineRemoval(t)
			end(m)
			finish(t, m)
			if len(svc.calls) != 2 {
				t.Errorf("the mail server was asked %d times, want the first try and a last one", len(svc.calls))
			}
		})
	}
}

func TestFinishGivesUpOnAServerThatDoesNotAnswer(t *testing.T) {
	previous := finishWait
	finishWait = 10 * time.Millisecond
	t.Cleanup(func() { finishWait = previous })
	m, svc := newRemovalUnderWay(t)
	t.Cleanup(func() { close(svc.release) })
	finish(t, m)
}

// Closing the window right after Send must neither lose the email nor leave a
// draft of it once it is sent.
func TestFinishSendsTheEmailOnItsWay(t *testing.T) {
	for name, run := range map[string]func(cmd tea.Cmd){
		"waiting for the mail service": func(cmd tea.Cmd) { startCmds(cmd) },
		"not started":                  func(tea.Cmd) {},
	} {
		t.Run(name, func(t *testing.T) {
			useFreshHome(t)
			fake := newFakeService(false)
			release := useSlowService(t, fake)
			m := newConfiguredModel(t)
			run(sendFromComposer(t, m))
			time.AfterFunc(50*time.Millisecond, release)
			finish(t, m)
			if queued, _ := fake.counts(); queued != 1 || len(draftSubjects()) != 0 {
				t.Errorf("%d emails sent and Drafts holds %q, want the email sent and no draft", queued, draftSubjects())
			}
		})
	}
}

// Quitting used to end the program over a removal the mail server had not
// done yet, unless it was still in its undo window.
func TestQuitWaitsForTheRemovalUnderWay(t *testing.T) {
	m, svc := newRemovalUnderWay(t)
	quit := m.quit()
	steps, _ := nestedCmds(quit())
	if len(steps) != 2 || producesQuit(quit) {
		t.Fatalf("quitting takes %d steps and does not wait for the first, want the removal and then the end", len(steps))
	}
	close(svc.release)
	if done, ok := steps[0]().(tui.BatchEmailActionDoneMsg); !ok || done.Err != nil {
		t.Errorf("quitting first waits for %+v, want the removal", done)
	}
	if got := svc.recorded(); !slices.Equal(got, []string{"delete a/Trash", "deleted"}) {
		t.Errorf("the mail server got %q, want one delete", got)
	}
}

// A removal still to start must not wait for one that hangs: asking again to
// quit would drop it.
func TestQuitStartsARemovalNextToOneThatHangs(t *testing.T) {
	m, svc := newRemovalUnderWay(t)
	t.Cleanup(func() { close(svc.release) })
	m.Update(tui.ArchiveEmailMsg{UID: 6, AccountID: "a", Folder: "Trash"})
	_, cmd := m.Update(ctrlC)
	startCmds(cmd)
	awaitCall(t, svc, "archive a/Trash")
}

func TestAskingTwiceQuitsWithoutTheServer(t *testing.T) {
	for name, start := range map[string]func(t *testing.T) (*Model, *slowService){
		"removal under way": newRemovalUnderWay,
		"email being sent": func(t *testing.T) (*Model, *slowService) {
			m, svc := newSlowModel(t)
			msgs := startCmds(sendFromComposer(t, m))
			t.Cleanup(func() { awaitMsg[sendFinishedMsg](t, msgs, nil) }) // it writes to Drafts
			m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
			return m, svc
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, svc := start(t)
			t.Cleanup(func() { close(svc.release) })
			email := newEmail(m)
			m.current = email
			_, cmd := m.Update(ctrlC)
			startCmds(cmd)
			awaitCall(t, svc, "delete a/Trash")

			_, cmd = m.Update(ctrlC)
			if !producesQuit(cmd) {
				t.Error("the second ctrl+c did not quit at once")
			}
			email.SetSubject("Typed last")
			finish(t, m)
			if got := draftSubjects(); !slices.Contains(got, "Typed last") {
				t.Errorf("Drafts holds %q, want the email being written as it was in the end", got)
			}
			if got := draftSubjects(); name == "email being sent" && !slices.Contains(got, "Hi") {
				t.Errorf("Drafts holds %q, want the email that was not sent", got)
			}
		})
	}
}
