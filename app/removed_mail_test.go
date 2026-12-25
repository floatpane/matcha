package app

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

// removals are the messages that take an email out of Trash, one for each way
// to do it.
func removals(uid uint32) map[string]tea.Msg {
	uids := []uint32{uid}
	return map[string]tea.Msg{
		"delete":        tui.DeleteEmailMsg{UID: uid, AccountID: "a", Folder: "Trash"},
		"archive":       tui.ArchiveEmailMsg{UID: uid, AccountID: "a", Folder: "Trash"},
		"move":          tui.MoveEmailToFolderMsg{UID: uid, AccountID: "a", SourceFolder: "Trash", DestFolder: "INBOX"},
		"batch delete":  tui.BatchDeleteEmailsMsg{UIDs: uids, AccountID: "a", Folder: "Trash"},
		"batch archive": tui.BatchArchiveEmailsMsg{UIDs: uids, AccountID: "a", Folder: "Trash"},
		"batch move":    tui.BatchMoveEmailsMsg{UIDs: uids, AccountID: "a", SourceFolder: "Trash", DestFolder: "INBOX"},
	}
}

// requireListed checks the UIDs on screen, in their order.
func requireListed(t *testing.T, m *Model, when string, want ...uint32) {
	t.Helper()
	var got []uint32
	for e := m.folderInbox.GetInbox().GetEmailAtIndex(0); e != nil; e = m.folderInbox.GetInbox().GetEmailAtIndex(len(got)) {
		got = append(got, e.UID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s the list shows %v, want %v", when, got, want)
	}
}

func typeText(m *Model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// TestRemovedSearchHitLeavesTheResults: the results of a search used to keep
// an email that was removed, and the next key removed it again.
func TestRemovedSearchHitLeavesTheResults(t *testing.T) {
	// A search also finds mail the folder does not list, such as mail for
	// another address of a shared mailbox.
	unlisted := fetcher.Email{UID: 8, AccountID: "a", Subject: "unlisted trash", IsRead: true}
	for uid, left := range map[uint32][]uint32{5: {8, 6}, 8: {5, 6}} {
		for name, removal := range removals(uid) {
			t.Run(fmt.Sprintf("%s UID %d", name, uid), func(t *testing.T) {
				m, _ := newTrashShownModel(t)
				m.Update(tui.ApplySearchResultsMsg{Emails: []fetcher.Email{trashMail5, unlisted, trashMail6}})
				m.Update(removal)
				requireListed(t, m, "after the removal", left...)
				typeText(m, "u")
				requireListed(t, m, "after the undo", 5, 8, 6)
			})
		}
	}
}

func TestSearchDoesNotFindRemovedMail(t *testing.T) {
	m, _ := newTrashShownModel(t)
	search := func() {
		typeText(m, "/trash")
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m.Update(tui.SearchResultsMsg{Query: backend.ParseSearchQuery("trash"), Emails: []fetcher.Email{trashMail5, trashMail6}})
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		for _, msg := range runBatch(cmd) {
			m.Update(msg)
		}
	}
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	search()
	requireListed(t, m, "in the undo window", 6)
	finishAction(t, m)
	search()
	requireListed(t, m, "while the server may still find it", 6)
}

// TestRemovalClosesTheSplitPreview: the preview used to stay open on the
// removed email, and a key pressed there removed it again.
func TestRemovalClosesTheSplitPreview(t *testing.T) {
	for name, removal := range removals(5) {
		t.Run(name, func(t *testing.T) {
			m, _ := newTrashShownModel(t)
			m.folderInbox.OpenSplitPreview(5, "a", nil)
			m.Update(tui.PreviewBodyFetchedMsg{UID: 5, AccountID: "a", Folder: "Trash", Body: "text", BodyMIMEType: "text/plain"})
			if !m.folderInbox.HasSplitPreview() {
				t.Fatal("setup: no preview")
			}
			m.Update(removal)
			if uid := m.folderInbox.GetPreviewedUID(); uid != 0 {
				t.Fatalf("still previewing UID %d", uid)
			}
		})
	}
}

// TestUndoKeepsWhatChangedMeanwhile: undo used to put back the folder as it
// was before the removal: empty while it was being refreshed, else without the
// mail that had arrived and with the mail that was deleted elsewhere since.
func TestUndoKeepsWhatChangedMeanwhile(t *testing.T) {
	useFetchRecorder(t)
	mail := func(uid uint32) fetcher.Email {
		return fetcher.Email{UID: uid, AccountID: "a", IsRead: true, Date: time.Date(2026, 1, int(uid), 0, 0, 0, 0, time.UTC)}
	}
	for name, tc := range map[string]struct {
		lands bool
		want  []uint32
	}{
		"before the refresh lands": {false, []uint32{7, 6, 5}},
		"after the refresh landed": {true, []uint32{9, 6, 5}},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := newTrashShownModel(t)
			serverFolderFetch(m, "Trash", mail(7), mail(6), mail(5))
			m.Update(tui.RequestRefreshMsg{FolderName: "Trash"})
			m.Update(tui.DeleteEmailMsg{UID: 6, AccountID: "a", Folder: "Trash"})
			if tc.lands {
				serverFolderFetch(m, "Trash", mail(9), mail(6), mail(5))
			}
			typeText(m, "u")
			requireListed(t, m, "after the undo", tc.want...)
			emailstore.WaitForBackgroundWrites()
			for place, emails := range map[string][]fetcher.Email{
				"store": m.store.FolderEmails["Trash"],
				"cache": emailstore.LoadFolderEmailsFromCache("Trash"),
			} {
				if len(emails) != len(tc.want) {
					t.Errorf("the %s holds %d emails after the undo, want %v", place, len(emails), tc.want)
				}
			}
		})
	}
}

// TestRemovalRunsAfterLeavingTheInbox: settings saved from the menu in the
// undo window used to take the mail service away from the removal.
func TestRemovalRunsAfterLeavingTheInbox(t *testing.T) {
	m, svc := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.service != nil {
		t.Fatal("setup: the service still runs")
	}
	m.Update(tui.ConfigSavedMsg{})
	expireAction(t, m)
	if !slices.Equal(svc.calls, []string{"delete a/Trash"}) {
		t.Fatalf("service calls = %q, want the delete", svc.calls)
	}
}

// TestLateAnswersDoNotBringRemovedMailBack: what was asked for before the
// removal still lists the email, also when it lands after a newer fetch.
func TestLateAnswersDoNotBringRemovedMailBack(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	finishAction(t, m)
	serverFolderFetch(m, "Trash", trashMail6)

	m.Update(tui.FolderEmailsAppendedMsg{FolderName: "Trash", AccountID: "a", Emails: []fetcher.Email{trashMail5}})
	requireListed(t, m, "after an old page", 6)
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Trash", Emails: []fetcher.Email{trashMail5, trashMail6}})
	requireListed(t, m, "after a fetch that hung", 6)
}

var errOffline = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")}

// newOfflineRemoval is a model that shows Trash and could not delete its UID 5,
// as the mail server is out of reach.
func newOfflineRemoval(t *testing.T) (*Model, *actionService) {
	t.Helper()
	useFetchRecorder(t)
	m, svc := newTrashShownModel(t)
	svc.err = errOffline
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	finishAction(t, m)
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Trash", Errors: map[string]error{"a": errOffline}})
	m.Update(tui.FolderEmailsPageFailedMsg{FolderName: "Trash", Err: errOffline})
	requireListed(t, m, "while offline", 6)
	return m, svc
}

// backOnline lands a fetch of Trash that still lists UID 5 and runs what the
// model asks for then.
func backOnline(m *Model, svc *actionService) {
	svc.err = nil
	_, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Trash", Emails: []fetcher.Email{trashMail5, trashMail6}})
	for _, msg := range runBatch(cmd) {
		m.Update(msg)
	}
}

// TestRemovalIsTriedAgainAfterBeingOffline: it used to be dropped, so the
// email came back with the next fetch, and what the user was told was replaced
// at once by the fetches that failed for the same reason.
func TestRemovalIsTriedAgainAfterBeingOffline(t *testing.T) {
	m, svc := newOfflineRemoval(t)
	if !m.showErrorNotif || !strings.Contains(m.errorToast.Message, "Matcha will delete the email") {
		t.Fatalf("toast = %q, want that the removal is tried again", m.errorToast.Message)
	}
	backOnline(m, svc)
	requireListed(t, m, "back online", 6)
	if !slices.Equal(svc.calls, []string{"delete a/Trash", "delete a/Trash"}) {
		t.Fatalf("service calls = %q, want the delete twice", svc.calls)
	}
}

func TestUndoTakesBackARemovalThatWaits(t *testing.T) {
	m, svc := newOfflineRemoval(t)
	typeText(m, "u")
	requireListed(t, m, "after the undo", 6, 5)
	backOnline(m, svc)
	requireListed(t, m, "back online", 5, 6)
	if len(svc.calls) != 1 {
		t.Fatalf("service calls = %q, want none after the undo", svc.calls)
	}
}

func TestQuitTriesARemovalThatWaitsOnceMore(t *testing.T) {
	m, svc := newOfflineRemoval(t)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	msgs := runBatch(cmd)
	if len(svc.calls) != 2 {
		t.Fatalf("service calls = %q, want another try before the end", svc.calls)
	}
	if _, quit := msgs[len(msgs)-1].(tea.QuitMsg); !quit {
		t.Fatalf("the last message is %T, want the end of the program", msgs[len(msgs)-1])
	}
}

// TestRefusedRemovalComesBackWithTheReason, also when the fetch that follows is
// refused as well.
func TestRefusedRemovalComesBackWithTheReason(t *testing.T) {
	useFetchRecorder(t)
	m, svc := newTrashShownModel(t)
	svc.err = errors.New("read-only mailbox")
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	finishAction(t, m)
	requireListed(t, m, "right after the refusal", 6, 5)
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Trash", Errors: map[string]error{"a": svc.err}})
	if m.errorToast.Message != "Could not delete the email: read-only mailbox" {
		t.Fatalf("toast = %q, want the reason", m.errorToast.Message)
	}
	backOnline(m, svc)
	if len(svc.calls) != 1 {
		t.Fatalf("service calls = %q, want no other try", svc.calls)
	}
}

// TestListsFromDiskLeaveOutRemovedMail: while an email waits to be removed, a
// sync can write it back to the cache that a folder opens with.
func TestListsFromDiskLeaveOutRemovedMail(t *testing.T) {
	for name, open := range map[string]func(*Model){
		"entering the inbox": func(m *Model) { m.Update(tui.GoToInboxMsg{}) },
		"opening the folder": func(m *Model) {
			m.service = nil // nothing to watch the folder with
			m.Update(tui.SwitchFolderMsg{FolderName: "INBOX"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			useFetchRecorder(t)
			m, _ := newTrashShownModel(t)
			m.Update(tea.KeyPressMsg{Code: tea.KeyTab}) // to INBOX, which holds UID 5 only
			m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "INBOX"})
			emailstore.WaitForBackgroundWrites()
			emailstore.SaveFolderEmailsToCache("INBOX", []fetcher.Email{{UID: 5, AccountID: "a", Subject: "removed"}, {UID: 7, AccountID: "a", Subject: "kept"}})
			delete(m.store.FolderEmails, "INBOX")

			open(m)
			requireListed(t, m, "opened from disk", 7)
		})
	}
}
