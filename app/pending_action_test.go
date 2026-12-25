package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

var (
	trashMail5 = fetcher.Email{UID: 5, AccountID: "a", Subject: "trash mail", IsRead: true}
	trashMail6 = fetcher.Email{UID: 6, AccountID: "a", Subject: "more trash", IsRead: true}
)

// serverFolderFetch is a folder fetch, begun after everything done so far,
// landing with what the server reports.
func serverFolderFetch(m *Model, folder string, emails ...fetcher.Email) {
	m.fetchFolder(folder)
	m.fetchStarted[folder] = time.Now().Add(time.Second) // later also on a coarse clock
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: folder, Emails: emails})
}

func requireTrashHolds(t *testing.T, m *Model, want int) {
	t.Helper()
	if n := inboxEmailCount(m.folderInbox); n != want {
		t.Fatalf("the list holds %d emails, want %d", n, want)
	}
	if n := len(m.store.FolderEmails["Trash"]); n != want {
		t.Fatalf("the store's Trash holds %d emails, want %d", n, want)
	}
}

// finishAction ends the grace period, runs the service call and hands its
// result to the model, returning what the model then asks for.
func finishAction(t *testing.T, m *Model) tea.Cmd {
	t.Helper()
	pa := m.actionManager.PendingAction()
	if pa == nil {
		t.Fatal("the action was not held for its grace period")
	}
	_, cmd := m.Update(tui.ActionGracePeriodExpiredMsg{JobID: pa.JobID})
	if cmd == nil {
		t.Fatal("the expired grace period released no action")
	}
	_, next := m.Update(cmd())
	return next
}

func TestFetchInGracePeriodKeepsDeletedMailOut(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})

	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 1)
	if len(m.store.Emails) != 1 || m.store.Emails[0].UID != 6 {
		t.Fatalf("store.Emails = %+v, want only UID 6", m.store.Emails)
	}
}

func TestFetchAfterActionKeepsMailOutUntilServerCaughtUp(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	finishAction(t, m)

	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 1)

	serverFolderFetch(m, "Trash", trashMail6)
	requireTrashHolds(t, m, 1)

	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 2)
}

func TestFetchWithoutTheMailInGracePeriodDoesNotReleaseIt(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})

	serverFolderFetch(m, "Trash", trashMail6)
	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 1)
}

func TestFetchOfAnotherFolderLeavesHeldMailAlone(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	finishAction(t, m)

	serverFolderFetch(m, "INBOX", fetcher.Email{UID: 5, AccountID: "a", IsRead: true})
	if n := len(m.store.FolderEmails["INBOX"]); n != 1 {
		t.Fatalf("INBOX holds %d emails, want its own UID 5", n)
	}
	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 1)
}

func TestMoveHidesMailOnlyInItsSourceFolder(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.MoveEmailToFolderMsg{UID: 5, AccountID: "a", SourceFolder: "Trash", DestFolder: "INBOX"})
	finishAction(t, m)

	serverFolderFetch(m, "INBOX", fetcher.Email{UID: 5, AccountID: "a", IsRead: true}, fetcher.Email{UID: 9, AccountID: "a", IsRead: true})
	if n := len(m.store.FolderEmails["INBOX"]); n != 2 {
		t.Fatalf("INBOX holds %d emails, want the moved one included", n)
	}
	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 1)
}

func TestUndoReleasesHeldMail(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 1)

	m.actionManager.RestorePendingAction()
	requireTrashHolds(t, m, 2)
	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 2)
}

func TestPaginationKeepsDeletedMailOut(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	finishAction(t, m)

	more := fetcher.Email{UID: 7, AccountID: "a", Subject: "older trash", IsRead: true}
	m.Update(tui.FolderEmailsAppendedMsg{FolderName: "Trash", AccountID: "a", Emails: []fetcher.Email{trashMail5, more}})
	requireTrashHolds(t, m, 2)
	for _, e := range m.store.FolderEmails["Trash"] {
		if e.UID == 5 {
			t.Fatal("the deleted email came back with the next page")
		}
	}
}

func TestFailedActionRefetchesAndReportsTheError(t *testing.T) {
	m, svc := newTrashShownModel(t)
	svc.err = errors.New("server said no")
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	requireTrashHolds(t, m, 1)
	m.config.Accounts = nil // the refetch finds no account, so it needs no server

	var refetched bool
	for _, msg := range runBatch(finishAction(t, m)) {
		if fetched, ok := msg.(tui.FolderEmailsFetchedMsg); ok && fetched.FolderName == "Trash" {
			refetched = true
		}
	}
	if !refetched {
		t.Fatal("the failed action did not refetch its folder")
	}
	if !m.showErrorNotif || !strings.Contains(m.errorToast.Message, "server said no") {
		t.Fatalf("toast = %+v (shown %t), want the error", m.errorToast, m.showErrorNotif)
	}

	serverFolderFetch(m, "Trash", trashMail5, trashMail6)
	requireTrashHolds(t, m, 2)
}

// TestFailedAccountsCachedMailKeepsDeletedMailOut: an account whose fetch
// fails keeps its previous mail, which comes from the disk cache when the
// folder was being refreshed; mail an action removed must stay out of it.
func TestFailedAccountsCachedMailKeepsDeletedMailOut(t *testing.T) {
	m, _ := newTrashShownModel(t)
	emailstore.SaveFolderEmailsToCache("Trash", m.store.FolderEmails["Trash"])
	delete(m.store.FolderEmails, "Trash") // a refresh is under way
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})

	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Trash", Errors: map[string]error{"a": errors.New("offline")}})
	for _, e := range m.store.FolderEmails["Trash"] {
		if e.UID == 5 {
			t.Fatal("the deleted email came back from the cache of an account whose fetch failed")
		}
	}
}
