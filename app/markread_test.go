package app

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// newMarkReadModel shows INBOX in split-pane mode while Trash also holds a
// mail with UID 5.
func newMarkReadModel(t *testing.T, inbox []fetcher.Email) *Model {
	t.Helper()
	useFreshHome(t)
	m := newConfiguredModel(t)
	m.config.EnableSplitPane = true
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Trash"}, m.config.Accounts)
	m.folderInbox.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.store.FolderEmails["Trash"] = []fetcher.Email{{UID: 5, AccountID: "acct", Subject: "trash mail"}}
	m.setFolderInboxEmails("INBOX", inbox)
	m.current = m.folderInbox
	m.updateSubordinates()
	return m
}

// markedRead returns the mark-as-read results among what cmd issues.
func markedRead(cmd tea.Cmd) []tui.EmailMarkedReadMsg {
	var marked []tui.EmailMarkedReadMsg
	for _, msg := range runBatch(cmd) {
		if r, ok := msg.(tui.EmailMarkedReadMsg); ok {
			marked = append(marked, r)
		}
	}
	return marked
}

func TestFailedMarkReadShowsAnError(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.Msg
		want string
	}{
		{"read", tui.EmailMarkedReadMsg{UID: 5, AccountID: "acct", Err: errors.New("connection reset")}, "Could not mark the email as read: connection reset"},
		{"unread", tui.EmailMarkedUnreadMsg{UID: 5, AccountID: "acct", Err: errors.New("connection reset")}, "Could not mark the email as unread: connection reset"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Update(tt.msg)
			if !m.showErrorNotif || m.errorToast.Kind != tui.ToastError || m.errorToast.Message != tt.want {
				t.Fatalf("toast shown = %v, kind %v, message %q; want an error %q", m.showErrorNotif, m.errorToast.Kind, m.errorToast.Message, tt.want)
			}
		})
	}
}

func TestSuccessfulMarkReadShowsNoError(t *testing.T) {
	m := newTestModel(t)
	m.Update(tui.EmailMarkedReadMsg{UID: 5, AccountID: "acct"})
	m.Update(tui.EmailMarkedUnreadMsg{UID: 5, AccountID: "acct"})
	if m.showErrorNotif {
		t.Fatalf("a successful mark showed %q", m.errorToast.Message)
	}
}

func TestSplitViewMarksOnlyUnreadEmailsRead(t *testing.T) {
	read := fetcher.Email{UID: 4, AccountID: "acct", Subject: "read", IsRead: true}
	unread := fetcher.Email{UID: 5, AccountID: "acct", Subject: "unread"}

	t.Run("view an unread email", func(t *testing.T) {
		m := newMarkReadModel(t, []fetcher.Email{read, unread})
		_, cmd := m.Update(tui.ViewEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Email: &unread})
		if got := markedRead(cmd); len(got) != 1 {
			t.Fatalf("viewing an unread email issued %d mark-as-read commands, want 1", len(got))
		}
		if !m.store.FolderEmails["INBOX"][1].IsRead {
			t.Fatal("the opened email is not read in INBOX")
		}
		if m.store.FolderEmails["Trash"][0].IsRead {
			t.Fatal("opening INBOX's UID 5 marked Trash's UID 5 read")
		}
	})

	t.Run("view a read email", func(t *testing.T) {
		m := newMarkReadModel(t, []fetcher.Email{read, unread})
		_, cmd := m.Update(tui.ViewEmailMsg{UID: 4, AccountID: "acct", Folder: "INBOX", Email: &read})
		if got := markedRead(cmd); len(got) != 0 {
			t.Fatalf("viewing a read email issued %d mark-as-read commands, want none", len(got))
		}
	})

	for _, email := range []fetcher.Email{read, unread} {
		t.Run("back to split from "+email.Subject, func(t *testing.T) {
			m := newMarkReadModel(t, []fetcher.Email{read, unread})
			m.current = tui.NewEmailView(email, 0, 100, 30, tui.MailboxInbox, false)
			m.current.(*tui.EmailView).SetFolder("INBOX")
			_, cmd := m.Update(tui.OpenSplitFromFullscreenMsg{})
			want := 0
			if !email.IsRead {
				want = 1
			}
			if got := markedRead(cmd); len(got) != want {
				t.Fatalf("returning to the split view issued %d mark-as-read commands, want %d", len(got), want)
			}
		})
	}
}

func TestOpenThenArchiveUpdatesFolderUnreadOnce(t *testing.T) {
	for _, view := range []string{"split", "fullscreen"} {
		t.Run(view, func(t *testing.T) {
			unread := fetcher.Email{UID: 5, AccountID: "acct", Subject: "unread"}
			m := newMarkReadModel(t, []fetcher.Email{unread})
			m.config.EnableSplitPane = view == "split"
			m.folderInbox.SetUnreadCounts(map[string]int{"INBOX": 2, "Trash": 1})
			checkCounts := func(step string) {
				t.Helper()
				counts := m.folderInbox.GetUnreadCountsCopy()
				if counts["INBOX"] != 1 || counts["Trash"] != 1 {
					t.Fatalf("after %s: unread counts = %v, want INBOX 1 and Trash 1", step, counts)
				}
			}

			if m.config.EnableSplitPane {
				msg := tui.ViewEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Email: &unread}
				m.Update(msg)
				checkCounts("opening")
				// A second view event can carry the same stale unread snapshot.
				m.Update(msg)
				checkCounts("reopening")
			} else {
				m.Update(tui.EmailBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Body: "hello"})
				checkCounts("opening")
			}
			m.Update(tui.ArchiveEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX"})
			checkCounts("archiving")
		})
	}
}

func TestSuppressedAutoReadLeavesTheEmailUnread(t *testing.T) {
	unread := fetcher.Email{UID: 5, AccountID: "acct", Subject: "unread"}
	m := newMarkReadModel(t, []fetcher.Email{unread})
	cmd := m.markEmailReadAndQueue("acct", 5, "INBOX", true)
	if cmd != nil || m.store.FolderEmails["INBOX"][0].IsRead {
		t.Fatal("a suppressed auto-read still marked the email read")
	}
}
