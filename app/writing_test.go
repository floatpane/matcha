package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// draftSubjects lists the subjects in Drafts.
func draftSubjects() []string {
	drafts := config.GetAllDrafts()
	subjects := make([]string, len(drafts))
	for i, d := range drafts {
		subjects[i] = d.Subject
	}
	return subjects
}

// breakDrafts makes every save of a draft fail.
func breakDrafts(t *testing.T) {
	t.Helper()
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
}

// What the user started before writing an email, and that ends only now, must
// not take the email off the screen, on its own or behind the file picker.
func TestNothingReplacesTheEmailBeingWritten(t *testing.T) {
	for name, tt := range map[string]struct {
		start  func(t *testing.T, m *Model) (ends tea.Msg)
		toast  string
		drafts []string
	}{
		"failed send": {func(t *testing.T, m *Model) tea.Msg {
			fake := newFakeService(false)
			fake.queueErr = errors.New("550 rejected")
			useSlowService(t, fake)()
			return awaitMsg[sendFinishedMsg](t, startSend(t, m, newEmail(m)), nil)
		}, "kept in Drafts", []string{"Hi"}},
		"undone send": {func(t *testing.T, m *Model) tea.Msg {
			useSlowService(t, newFakeService(true))()
			finishSend(t, m, startSend(t, m, newEmail(m)))
			return m.undoSendCmd()()
		}, "kept in Drafts", []string{"Hi"}},
		"forward": {func(*testing.T, *Model) tea.Msg {
			return tui.ForwardReadyMsg{Subject: "Fwd: Plan", AccountID: "acct"}
		}, "ready in Drafts", []string{"Fwd: Plan"}},
		"opened email": {func(*testing.T, *Model) tea.Msg {
			return tui.EmailBodyFetchedMsg{UID: 1, AccountID: "acct", Folder: "INBOX", Body: "Hello"}
		}, "", nil},
		"email that does not open": {func(*testing.T, *Model) tea.Msg {
			return tui.EmailBodyFetchedMsg{UID: 1, AccountID: "acct", Folder: "INBOX", Err: errors.New("offline")}
		}, "", nil},
		"authorization": {func(*testing.T, *Model) tea.Msg {
			return tui.OAuth2CompleteMsg{Err: errors.New("timed out")}
		}, "timed out", nil},
		"sent patch": {func(*testing.T, *Model) tea.Msg {
			return tui.EmailResultMsg{Warning: "not copied to Sent"}
		}, "not copied to Sent", nil},
		"failed patch": {func(*testing.T, *Model) tea.Msg {
			return tui.PatchGeneratedMsg{Err: errors.New("bad range")}
		}, "bad range", nil},
	} {
		for _, screen := range []string{"composer", "file picker"} {
			t.Run(name+"/"+screen, func(t *testing.T) {
				useFreshHome(t)
				m := newConfiguredModel(t)
				m.folderInbox = tui.NewFolderInbox([]string{"INBOX"}, m.config.Accounts)
				m.store.SetFolder("INBOX", []fetcher.Email{{UID: 1, AccountID: "acct", IsRead: true}})
				ends := tt.start(t, m)
				email := newEmail(m)
				m.current = email
				if screen == "file picker" {
					m.Update(tui.GoToFilePickerMsg{})
				}
				over := m.current

				m.Update(ends)
				if m.current != over {
					t.Errorf("the screen is a %T, want the %s", m.current, screen)
				}
				m.Update(tui.CancelFilePickerMsg{})
				if getCurrentComposer(m.current) != email {
					t.Errorf("the screen is a %T in the end, want the email", m.current)
				}
				if toast := m.errorToast.Message; !strings.Contains(toast, tt.toast) {
					t.Errorf("toast = %q, want it to say %q", toast, tt.toast)
				}
				if got := draftSubjects(); !slices.Equal(got, tt.drafts) {
					t.Errorf("Drafts holds %q, want %q", got, tt.drafts)
				}
			})
		}
	}
}

// A file picker goes back to the screen it covers, also when the undo window
// of an email sent before ends meanwhile.
func TestFilePickerGoesBackAfterTheUndoWindow(t *testing.T) {
	useFreshHome(t)
	useSlowService(t, newFakeService(true))()
	m := newConfiguredModel(t)
	reader := tui.NewEmailView(fetcher.Email{UID: 1, AccountID: "acct"}, 0, 100, 30, tui.MailboxInbox, true)
	email := newEmail(m)
	report := filepath.Join(t.TempDir(), "report.pdf")
	for _, tt := range []struct {
		screen     tea.Model
		open, pick tea.Msg
	}{
		{email, tui.GoToFilePickerMsg{}, tui.FileSelectedMsg{Paths: []string{report}}},
		{reader, tui.GoToSaveFilePickerMsg{Format: "eml"}, tui.CancelFilePickerMsg{}},
	} {
		finishSend(t, m, startSend(t, m, newEmail(m)))
		m.current = tt.screen
		m.Update(tt.open)
		m.Update(tui.EmailDelayExpiredMsg{JobID: "job"})
		m.Update(tt.pick)
		if m.current != tt.screen {
			t.Errorf("after the picker the screen is a %T, want the %T it covered", m.current, tt.screen)
		}
	}
	if got := email.GetAttachmentPaths(); !slices.Equal(got, []string{report}) {
		t.Errorf("the email has the attachments %q, want the picked file", got)
	}
}

// macOS picks files in its own dialog, with the composer still on screen.
func TestFilePickedOverTheComposerIsAttached(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	m.current = tui.NewEmailView(fetcher.Email{UID: 1, AccountID: "acct"}, 0, 100, 30, tui.MailboxInbox, true)
	m.Update(tui.GoToSendPatchMsg{})
	m.Update(tui.BackToInboxMsg{})
	email := newEmail(m)
	m.current = email
	m.Update(tui.FileSelectedMsg{Paths: []string{"report.pdf"}})
	if getCurrentComposer(m.current) != email || !slices.Equal(email.GetAttachmentPaths(), []string{"report.pdf"}) {
		t.Errorf("the screen is a %T and the email has the attachments %q", m.current, email.GetAttachmentPaths())
	}
}

// Undoing a send brings back the email it cancels: not another one sent
// since, nor the screen a file picker covered.
func TestUndoBringsBackTheEmailItCancels(t *testing.T) {
	for name, meanwhile := range map[string]func(t *testing.T, m *Model){
		"another email is sent": func(t *testing.T, m *Model) {
			msgs := startSend(t, m, newEmail(m))
			t.Cleanup(func() { awaitMsg[sendFinishedMsg](t, msgs, nil) }) // it writes to Drafts
		},
		"an email is exported": func(_ *testing.T, m *Model) {
			m.current = tui.NewEmailView(fetcher.Email{UID: 1, AccountID: "acct"}, 0, 100, 30, tui.MailboxInbox, true)
			m.Update(tui.GoToSaveFilePickerMsg{Format: "eml"})
			m.Update(tui.CancelFilePickerMsg{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			useFreshHome(t)
			useSlowService(t, newFakeService(true))()
			m := newConfiguredModel(t)
			email := newEmail(m)
			finishSend(t, m, startSend(t, m, email))
			meanwhile(t, m)
			m.Update(m.undoSendCmd()())
			if getCurrentComposer(m.current) != email {
				t.Errorf("after the undo the screen is a %T, not the email", m.current)
			}
		})
	}
}

// The command palette leaves the composer as esc does: the email is in Drafts.
func TestPaletteLeavesTheEmailInDrafts(t *testing.T) {
	for _, tt := range []struct {
		msg   tea.Msg
		shows string
	}{
		{tui.GoToInboxMsg{}, ""},
		{tui.GoToSendMsg{}, ""},
		{tui.GoToMarketplaceMsg{}, ""},
		{tui.GoToSettingsMsg{}, ""},
		{tui.GoToDraftsMsg{}, "Hi"},
		{tui.GoToChoiceMenuMsg{}, "Drafts"},
	} {
		t.Run(fmt.Sprintf("%T", tt.msg), func(t *testing.T) {
			useFreshHome(t)
			useFetchRecorder(t)
			useSlowService(t, newFakeService(true))
			m := newConfiguredModel(t)
			m.current = tui.NewComposerWithAccounts(m.config.Accounts, "acct", "", "", "", true)
			m.Update(tt.msg)
			if got := draftSubjects(); len(got) != 0 {
				t.Errorf("leaving an empty composer saved the drafts %q", got)
			}

			email := newEmail(m)
			m.current = email
			m.Update(tt.msg)
			if got := draftSubjects(); getCurrentComposer(m.current) == email || !slices.Equal(got, []string{"Hi"}) {
				t.Errorf("the screen is a %T and Drafts holds %q, want another screen and the email", m.current, got)
			}
			if screen := ansi.Strip(m.current.View().Content); !strings.Contains(screen, tt.shows) {
				t.Errorf("the screen does not show %q:\n%s", tt.shows, screen)
			}
		})
	}
}

func TestEmailStaysOnScreenWhenTheDraftCannotBeSaved(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	breakDrafts(t)
	email := newEmail(m)
	for name, leave := range map[string]tea.Msg{"palette": tui.GoToSettingsMsg{}, "esc": tui.DiscardDraftMsg{ComposerState: email}} {
		m.current, m.errorToast = email, tui.Toast{}
		m.Update(leave)
		if toast := m.errorToast.Message; getCurrentComposer(m.current) != email || !strings.Contains(toast, "Could not save draft") {
			t.Errorf("%s: the screen is a %T with the toast %q, want the email and the error", name, m.current, toast)
		}
	}
}

func TestQuitFromTheFilePickerKeepsTheEmail(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	m.current = newEmail(m)
	m.Update(tui.GoToFilePickerMsg{})
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if got := draftSubjects(); !m.quitting || !slices.Equal(got, []string{"Hi"}) {
		t.Errorf("quitting = %v, Drafts holds %q; want to quit with the email in Drafts", m.quitting, got)
	}
}
