package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// TestEmailsWithoutTextOpen: an empty body used to count as a failed fetch,
// so these emails never opened and their attachments were out of reach.
func TestEmailsWithoutTextOpen(t *testing.T) {
	const invite = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:20270101T100000Z\r\nDTEND:20270101T110000Z\r\nSUMMARY:Board meeting\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	for _, tc := range []struct {
		name, body, mimeType string
		attachments          []fetcher.Attachment
		want                 string
	}{
		{name: "scan", attachments: []fetcher.Attachment{{Filename: "scan.pdf", MIMEType: "application/pdf"}}, want: "scan.pdf"},
		{name: "invitation", attachments: []fetcher.Attachment{{MIMEType: "text/calendar", IsCalendarInvite: true, Data: []byte(invite)}}, want: "Board meeting"},
		{name: "subject only", body: "\r\n", mimeType: "text/plain", want: "Call me back"},
	} {
		for _, split := range []bool{false, true} {
			name := tc.name + ", full screen"
			if split {
				name = tc.name + ", preview"
			}
			t.Run(name, func(t *testing.T) {
				m := newMarkReadModel(t, []fetcher.Email{{UID: 5, AccountID: "acct", Subject: "Call me back", IsRead: true}})
				m.config.EnableSplitPane = split
				m.Update(tui.ViewEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX"})
				if split {
					m.Update(tui.PreviewBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Body: tc.body, BodyMIMEType: tc.mimeType, Attachments: tc.attachments})
				} else {
					m.Update(tui.EmailBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Body: tc.body, BodyMIMEType: tc.mimeType, Attachments: tc.attachments})
				}
				if screen := ansi.Strip(m.View().Content); !strings.Contains(screen, "(no text)") || !strings.Contains(screen, tc.want) {
					t.Errorf("want the email with %q and a note that it has no text, got:\n%s", tc.want, screen)
				}
			})
		}
	}
}

// TestCancelLeavesTheLoadingScreen: the server may take long to answer, or
// never do. What it sends after the user left must not replace what they are
// looking at by then.
func TestCancelLeavesTheLoadingScreen(t *testing.T) {
	m := newMarkReadModel(t, []fetcher.Email{{UID: 5, AccountID: "acct", Subject: "slow"}, {UID: 6, AccountID: "acct", Subject: "next"}})
	m.config.EnableSplitPane = false
	slow := tui.EmailBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Body: "late", BodyMIMEType: "text/plain"}
	failed := tui.EmailBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Err: errors.New("i/o timeout")}

	m.Update(tui.ViewEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.current != tea.Model(m.folderInbox) {
		t.Fatalf("esc on the loading screen leads to %T, want the email list", m.current)
	}
	m.Update(slow)
	if m.current != tea.Model(m.folderInbox) || m.store.FolderEmails["INBOX"][0].IsRead {
		t.Fatalf("an email that was given up opened late: the screen is a %T", m.current)
	}

	m.Update(tui.ViewEmailMsg{UID: 6, AccountID: "acct", Folder: "INBOX"})
	m.Update(slow)
	m.Update(failed)
	if _, loading := m.current.(tui.Status); !loading || m.showErrorNotif {
		t.Fatalf("the email given up before ended the wait for the next one: the screen is a %T, error %q", m.current, m.errorToast.Message)
	}
	m.Update(tui.EmailBodyFetchedMsg{UID: 6, AccountID: "acct", Folder: "INBOX", Body: "hello", BodyMIMEType: "text/plain"})
	if reader, ok := m.current.(*tui.EmailView); !ok || reader.GetEmail().UID != 6 {
		t.Fatalf("the email the user waits for did not open: the screen is a %T", m.current)
	}
}

// TestFailedPreviewCloses: it used to say that it is loading for good.
func TestFailedPreviewCloses(t *testing.T) {
	m := newMarkReadModel(t, []fetcher.Email{{UID: 5, AccountID: "acct", Subject: "hello", IsRead: true}})
	m.Update(tui.ViewEmailMsg{UID: 5, AccountID: "acct", Folder: "INBOX"})
	loading := func() bool { return strings.Contains(ansi.Strip(m.folderInbox.View().Content), "Loading") }
	refused := errors.New("connection refused")
	for _, other := range []tui.PreviewBodyFetchedMsg{
		{UID: 6, AccountID: "acct", Folder: "INBOX", Err: refused},
		{UID: 5, AccountID: "other", Folder: "INBOX", Err: refused},
		{UID: 5, AccountID: "acct", Folder: "Trash", Err: refused},
	} {
		m.Update(other)
		if !loading() {
			t.Fatalf("the failed fetch of UID %d of %s in %s closed the preview of another email", other.UID, other.AccountID, other.Folder)
		}
	}
	m.Update(tui.PreviewBodyFetchedMsg{UID: 5, AccountID: "acct", Folder: "INBOX", Err: errors.New("connection reset")})
	if loading() || !m.showErrorNotif || m.errorToast.Message != "connection reset" {
		t.Errorf("after the fetch failed: loading %v, error %q", loading(), m.errorToast.Message)
	}
}
