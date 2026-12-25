package app

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// newPrefetchModel is a model that shows INBOX. downloaded are the emails it
// downloads before they are opened; fail returns the error for a UID.
func newPrefetchModel(t *testing.T, fail func(uid uint32) error) (m *Model, downloaded *[]uint32) {
	t.Helper()
	useFreshHome(t)
	previous := prefetchEmailBody
	t.Cleanup(func() { prefetchEmailBody = previous })
	downloaded = new([]uint32)
	prefetchEmailBody = func(_ *config.Account, folder string, uid uint32) (string, string, []fetcher.Attachment, error) {
		*downloaded = append(*downloaded, uid)
		if err := fail(uid); err != nil {
			return "", "", nil, err
		}
		return fmt.Sprintf("body of %s %d", folder, uid), "text/plain", nil, nil
	}

	accounts := []config.Account{{ID: "a", Email: "me@example.com"}, {ID: "pop3", Protocol: "pop3"}, {ID: "down"}}
	m = newTestModel(t)
	m.config = &config.Config{Accounts: accounts}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Trash"}, accounts)
	m.current = m.folderInbox
	m.inboxOpen = true
	m.updateSubordinates()
	return m, downloaded
}

func noFailure(uint32) error { return nil }

// unreadEmails returns emails with the given UIDs.
func unreadEmails(uids ...uint32) []fetcher.Email {
	emails := make([]fetcher.Email, 0, len(uids))
	for _, uid := range uids {
		emails = append(emails, fetcher.Email{UID: uid, AccountID: "a", Subject: fmt.Sprint(uid)})
	}
	return emails
}

// runPrefetch runs cmd and returns the email it downloaded ahead, if any.
func runPrefetch(cmd tea.Cmd) *prefetchedMsg {
	for _, msg := range runBatch(cmd) {
		if msg, ok := msg.(prefetchedMsg); ok {
			return &msg
		}
	}
	return nil
}

// runPrefetches runs cmd and all that follows from the emails it downloads.
func runPrefetches(m *Model, cmd tea.Cmd) {
	for msg := runPrefetch(cmd); msg != nil; msg = runPrefetch(cmd) {
		_, cmd = m.Update(*msg)
	}
	backgroundWrites.Wait()
}

func TestNewestUnreadEmailsAreDownloadedAhead(t *testing.T) {
	m, downloaded := newPrefetchModel(t, func(uid uint32) error {
		if uid == 27 {
			return fetcher.ErrNotPrefetched
		}
		return nil
	})
	const threshold = 1 << 20
	if err := config.SaveEmailBody("INBOX", config.CachedEmailBody{UID: 28, AccountID: "a", Body: "cached"}, threshold); err != nil {
		t.Fatal(err)
	}
	emails := unreadEmails(30, 29, 28, 27, 26, 25, 24, 23, 22, 21, 20, 19, 18)
	emails[1].IsRead = true
	for _, accountID := range []string{"pop3", "down"} {
		emails = slices.Insert(emails, 0, fetcher.Email{UID: 99, AccountID: accountID})
	}
	fetched := tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: emails, Errors: map[string]error{"down": errors.New("offline")}}

	_, cmd := m.Update(fetched)
	runPrefetches(m, cmd)
	// The ten newest without 28, which is cached.
	if want := []uint32{30, 27, 26, 25, 24, 23, 22, 21, 20}; !slices.Equal(*downloaded, want) {
		t.Fatalf("downloaded %v, want %v", *downloaded, want)
	}
	if got := config.GetCachedEmailBody("INBOX", 30, "a", threshold); got == nil || got.Body != "body of INBOX 30" {
		t.Errorf("cached body of UID 30 = %+v", got)
	}
	for _, email := range m.store.FolderEmails["INBOX"] {
		if email.IsRead != (email.UID == 29) {
			t.Errorf("UID %d is read: %v", email.UID, email.IsRead)
		}
	}

	// None is tried again, but new mail is.
	*downloaded = nil
	fetched.Emails = slices.Insert(emails, 0, unreadEmails(31)...)
	_, cmd = m.Update(fetched)
	runPrefetches(m, cmd)
	if want := []uint32{31}; !slices.Equal(*downloaded, want) {
		t.Fatalf("downloaded %v after new mail, want %v", *downloaded, want)
	}
}

func TestOneEmailIsDownloadedAheadAtATime(t *testing.T) {
	m, _ := newPrefetchModel(t, noFailure)
	fetched := tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: unreadEmails(2, 1)}
	_, first := m.Update(fetched)
	if _, cmd := m.Update(fetched); runPrefetch(cmd) != nil {
		t.Fatal("a second download started next to the first one")
	}
	msg := runPrefetch(first)
	if msg == nil {
		t.Fatal("no download started")
	}
	if _, cmd := m.Update(*msg); runPrefetch(cmd) == nil {
		t.Fatal("no download followed the first one")
	}
}

func TestDownloadingAheadStops(t *testing.T) {
	refused := func(uint32) error { return errors.New("too many connections") }
	tests := []struct {
		name string
		fail func(uid uint32) error
		stop func(m *Model)
	}{
		{"in another folder", noFailure, func(m *Model) { m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab}) }},
		{"in the menu", noFailure, func(m *Model) { m.shutdownService() }},
		{"when quitting", noFailure, func(m *Model) { m.requestQuit() }},
		{"when quitting waits for an email to be sent", noFailure, func(m *Model) {
			m.sendsInFlight = map[uint64]*tui.Composer{1: nil}
			m.requestQuit()
		}},
		{"after an error", refused, func(*Model) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := newPrefetchModel(t, tt.fail)
			_, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: unreadEmails(2, 1)})
			msg := runPrefetch(cmd)
			if msg == nil {
				t.Fatal("no download started")
			}
			tt.stop(m)
			if _, cmd := m.Update(*msg); runPrefetch(cmd) != nil {
				t.Fatal("another download started")
			}
		})
	}
}

func TestDownloadingAheadWaitsForTheUser(t *testing.T) {
	for _, splitPane := range []bool{false, true} {
		t.Run(fmt.Sprintf("split pane %v", splitPane), func(t *testing.T) {
			m, _ := newPrefetchModel(t, noFailure)
			m.config.EnableSplitPane = splitPane
			_, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: unreadEmails(3, 2, 1)})
			msg := runPrefetch(cmd)
			if msg == nil {
				t.Fatal("no download started")
			}

			m.Update(tui.ViewEmailMsg{UID: 1, AccountID: "a", Folder: "INBOX"})
			if _, cmd := m.Update(*msg); runPrefetch(cmd) != nil {
				t.Fatal("a download started while the user waits for an email")
			}

			var arrived tea.Msg = tui.EmailBodyFetchedMsg{UID: 1, AccountID: "a", Folder: "INBOX", Body: "Hi", BodyMIMEType: "text/plain"}
			if splitPane {
				arrived = tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Folder: "INBOX", Body: "Hi", BodyMIMEType: "text/plain"}
			}
			if _, cmd := m.Update(arrived); runPrefetch(cmd) == nil {
				t.Fatal("no download started after the email arrived")
			}
		})
	}
}

func TestBodyOfARemovedAccountIsNotCached(t *testing.T) {
	m, _ := newPrefetchModel(t, noFailure)
	_, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: unreadEmails(1)})
	msg := runPrefetch(cmd)
	if msg == nil {
		t.Fatal("no download started")
	}
	m.config.Accounts = nil
	m.Update(*msg)
	backgroundWrites.Wait()
	if config.GetCachedEmailBody("INBOX", 1, "a", 1<<20) != nil {
		t.Error("the body was cached although its account is gone")
	}
}
