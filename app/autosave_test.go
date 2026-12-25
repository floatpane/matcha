package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// newWritingModel is a model that saves drafts right after a change.
func newWritingModel(t *testing.T) *Model {
	t.Helper()
	useFreshHome(t)
	previous := autosaveDelay
	autosaveDelay = time.Millisecond
	t.Cleanup(func() { autosaveDelay = previous })
	m := newConfiguredModel(t)
	m.config.DisableSpellcheck = true // it downloads a dictionary
	return m
}

// write changes the body of the email on screen and returns the message that
// says when to save it.
func write(t *testing.T, m *Model, body string) autosaveMsg {
	t.Helper()
	_, cmd := m.Update(tui.EditorFinishedMsg{Body: body})
	return awaitMsg[autosaveMsg](t, startCmds(cmd), nil)
}

// startAutosave returns the save that due asks for, still to be done.
func startAutosave(m *Model, due autosaveMsg) tea.Cmd {
	_, save := m.Update(due)
	return save
}

func finishAutosave(t *testing.T, m *Model, save tea.Cmd) {
	t.Helper()
	m.Update(awaitMsg[autosavedMsg](t, startCmds(save), nil))
}

func requireDraft(t *testing.T, body string) {
	t.Helper()
	drafts := config.GetAllDrafts()
	if len(drafts) != 1 || drafts[0].Body != body {
		t.Fatalf("Drafts holds %+v, want one email with the text %q", drafts, body)
	}
}

func requireNoDraft(t *testing.T) {
	t.Helper()
	if drafts := config.GetAllDrafts(); len(drafts) != 0 {
		t.Fatalf("Drafts holds %+v, want nothing", drafts)
	}
}

var receivedEmail = fetcher.Email{UID: 1, AccountID: "acct", From: "Ann <ann@example.com>", To: []string{"me@example.com", "bob@example.com"}, Subject: "Plan", Body: "Hello", MessageID: "<1@example.com>"}

func TestTextIsSavedWhileItIsWritten(t *testing.T) {
	for name, opens := range map[string]tea.Msg{
		"new email": tui.GoToSendMsg{},
		"reply":     tui.ReplyToEmailMsg{Email: receivedEmail},
	} {
		t.Run(name, func(t *testing.T) {
			m := newWritingModel(t)
			m.config.ShowOriginalOnReply = true
			m.Update(opens)
			finishAutosave(t, m, startAutosave(m, write(t, m, "An hour")))
			requireDraft(t, "An hour")
			if m.autosaving {
				t.Error("an email that was just saved is due to be saved again")
			}

			due := write(t, m, "An hour of typing")
			m.Update(tui.GoToFilePickerMsg{})
			finishAutosave(t, m, startAutosave(m, due))
			requireDraft(t, "An hour of typing")
		})
	}
}

// An email that was only opened is not worth a draft, whatever fills it in.
func TestUntouchedEmailsAreNotAutosaved(t *testing.T) {
	for name, opens := range map[string]tea.Msg{
		"new email": tui.GoToSendMsg{},
		"filled in": tui.GoToSendMsg{To: "Ann <ann@example.com>", Subject: "Plan", Body: "Hello"},
		"reply":     tui.ReplyToEmailMsg{Email: receivedEmail},
		"reply all": tui.ReplyAllEmailMsg{Email: receivedEmail},
		"forward":   tui.ForwardReadyMsg{Subject: "Fwd: Plan", Forwarded: config.ForwardedMessage{Attachments: []config.ForwardedAttachment{{Filename: "a.pdf", Data: []byte("pdf")}}}},
		"draft":     tui.OpenDraftMsg{Draft: config.Draft{ID: "1", To: "Ann <ann@example.com>", Body: "Hello"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, original := range []bool{false, true} {
				m := newWritingModel(t)
				m.config.ShowOriginalOnReply = original
				m.Update(opens)
				for range 5 {
					m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
				}
				if getCurrentComposer(m.current) == nil || m.autosaving {
					t.Errorf("the screen is a %T; an autosave is due: %v, want none", m.current, m.autosaving)
				}
			}
		})
	}
}

// An autosave can be late. It must neither replace newer text nor leave a draft
// of an email that was sent.
func TestLateAutosaveChangesNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		end  func(t *testing.T, m *Model, composer *tui.Composer)
		want func(t *testing.T)
	}{
		"left": {func(_ *testing.T, m *Model, composer *tui.Composer) {
			composer.SetBody("Hello Ann")
			m.Update(tui.DiscardDraftMsg{ComposerState: composer})
		}, func(t *testing.T) { t.Helper(); requireDraft(t, "Hello Ann") }},
		"sent": {func(t *testing.T, m *Model, composer *tui.Composer) {
			t.Helper()
			finishSend(t, m, startSend(t, m, composer))
		}, requireNoDraft},
	} {
		for _, late := range []string{"due", "to be done", "under way"} {
			t.Run(name+"/"+late, func(t *testing.T) {
				m := newWritingModel(t)
				useSlowService(t, newFakeService(false))()
				m.Update(tui.GoToSendMsg{To: "you@example.com"})
				due := write(t, m, "Hello")
				composer := getCurrentComposer(m.current)
				var save tea.Cmd
				if late != "due" {
					save = startAutosave(m, due)
				}
				if late == "under way" {
					startCmds(save)
				}
				tt.end(t, m, composer)
				tt.want(t)

				if late == "due" {
					if save = startAutosave(m, due); m.autosaving {
						t.Error("an email that is no longer on screen is saved")
					}
				}
				runBatch(save)
				tt.want(t)
			})
		}
	}
}

func TestLeavingAnEmptyComposerLeavesNoDraft(t *testing.T) {
	leave := map[string][]tea.Msg{
		"esc":     {tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: 'y', Text: "y"}},
		"palette": {tui.GoToChoiceMenuMsg{}},
		"quit":    {tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}},
	}
	for name, keys := range leave {
		for emptied, before := range map[string]string{"untouched": "", "emptied": "Hello"} {
			t.Run(name+"/"+emptied, func(t *testing.T) {
				m := newWritingModel(t)
				m.Update(tui.GoToSendMsg{})
				if before != "" {
					finishAutosave(t, m, startAutosave(m, write(t, m, before)))
					requireDraft(t, before)
					m.Update(tui.EditorFinishedMsg{})
				}
				for _, key := range keys {
					_, cmd := m.Update(key)
					for _, msg := range runBatch(cmd) {
						m.Update(msg)
					}
				}
				if getCurrentComposer(m.current) != nil && !m.quitting {
					t.Fatal("the composer is still on screen")
				}
				requireNoDraft(t)
			})
		}
	}
}

func TestFailedAutosaveIsTriedAgain(t *testing.T) {
	m := newWritingModel(t)
	breakDrafts(t)
	m.Update(tui.GoToSendMsg{})
	finishAutosave(t, m, startAutosave(m, write(t, m, "Hello")))
	dir, err := config.GetCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "drafts.json")); err != nil {
		t.Fatal(err)
	}
	if !m.autosaving {
		t.Fatal("no autosave is due after a failed one")
	}
	finishAutosave(t, m, startAutosave(m, autosaveMsg{getCurrentComposer(m.current)}))
	requireDraft(t, "Hello")
}
