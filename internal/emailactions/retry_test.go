package emailactions

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

var errOffline = io.ErrUnexpectedEOF

// deleteService records the emails it is asked to delete and answers err.
type deleteService struct {
	daemonclient.Service
	err     error
	deleted [][]uint32
}

func (s *deleteService) DeleteEmails(_, _ string, uids []uint32) error {
	s.deleted = append(s.deleted, uids)
	return s.err
}

// newRetryManager returns a manager of an INBOX with three unread emails whose
// service cannot reach the mail server.
func newRetryManager(t *testing.T) (*Manager, *fakeFolderInbox, *deleteService) {
	t.Helper()
	stubUnreadCache(t)
	t.Cleanup(emailstore.WaitForBackgroundWrites)
	mgr, fake := newCounterManager([]fetcher.Email{{UID: 1, AccountID: "acct-a"}, {UID: 2, AccountID: "acct-a"}, {UID: 3, AccountID: "acct-a"}}, 3)
	svc := &deleteService{err: errOffline}
	mgr.deps.Service = svc
	return mgr, fake, svc
}

// remove deletes an email of INBOX and lets its undo window pass.
func remove(mgr *Manager, uid uint32) (notice string) {
	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: uid, AccountID: "acct-a"}, emailstore.FolderInbox)
	_, notice = settle(mgr, mgr.ExecutePendingAction(pa))
	return notice
}

// settle runs cmd, which may be a single action, and hands back its result.
func settle(mgr *Manager, cmd tea.Cmd) (refetchFolder, notice string) {
	if cmd == nil {
		return "", ""
	}
	return mgr.ActionDone(cmd().(tui.BatchEmailActionDoneMsg))
}

func inbox(uids ...uint32) []fetcher.Email {
	emails := make([]fetcher.Email, len(uids))
	for i, uid := range uids {
		emails[i] = fetcher.Email{UID: uid, AccountID: "acct-a"}
	}
	return emails
}

func TestRemovalWaitsForTheMailServer(t *testing.T) {
	mgr, _, svc := newRetryManager(t)
	if notice := remove(mgr, 1); notice != "The mail server does not answer. Matcha will delete the email when it does (u to undo)" {
		t.Fatalf("notice = %q", notice)
	}

	offline := map[string]error{"acct-a": errOffline}
	if cmd := mgr.Retry(emailstore.FolderInbox, nil, offline); cmd != nil {
		t.Fatal("tried again after a fetch that failed too")
	}
	if cmd := mgr.Retry("Archive", inbox(1), nil); cmd != nil {
		t.Fatal("tried again after a fetch of another folder")
	}
	if got := mgr.FilterFetched(emailstore.FolderInbox, inbox(1, 2, 3), later(), nil); listsUID(got, 1) {
		t.Fatalf("the waiting removal lets its email back: %+v", got)
	}

	svc.err = nil
	cmd := mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil)
	if again := mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil); again != nil {
		t.Fatal("a second fetch ran the removal next to the running one")
	}
	if folder, notice := settle(mgr, cmd); folder != "" || notice != "" || len(svc.deleted) != 2 {
		t.Fatalf("%d attempts, refetch %q, notice %q, want a second, quiet one", len(svc.deleted), folder, notice)
	}
	if cmd := mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil); cmd != nil {
		t.Fatal("a removal that was done is tried again")
	}
}

func TestRemovalGivesUpAfterThreeAttempts(t *testing.T) {
	mgr, fake, svc := newRetryManager(t)
	remove(mgr, 1)
	if _, notice := settle(mgr, mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil)); notice != "" {
		t.Fatalf("the second failure told the user again: %q", notice)
	}
	_, notice := settle(mgr, mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil))
	if !strings.HasPrefix(notice, "Could not delete the email in 3 tries") || !strings.Contains(notice, errOffline.Error()) {
		t.Fatalf("notice of the last failure = %q", notice)
	}
	if len(fake.emails) != 3 || fake.unread[emailstore.FolderInbox] != 3 {
		t.Fatalf("the list shows %d emails and counts %d unread, want 3 each", len(fake.emails), fake.unread[emailstore.FolderInbox])
	}
	if cmd := mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil); cmd != nil || len(svc.deleted) != 3 {
		t.Fatalf("%d attempts, and more to come: %v; want 3", len(svc.deleted), cmd != nil)
	}
}

// TestRemovalWhoseAnswerWasLost: the connection can also break after the
// server did what it was told.
func TestRemovalWhoseAnswerWasLost(t *testing.T) {
	mgr, _, svc := newRetryManager(t)
	remove(mgr, 1)
	if cmd := mgr.Retry(emailstore.FolderInbox, inbox(2, 3), nil); cmd != nil {
		t.Fatal("removed the email again though the folder no longer lists it")
	}
	if cmd := mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil); cmd != nil || len(svc.deleted) != 1 {
		t.Fatal("the removal still waits")
	}

	// A folder never lists some of the mail a search finds in it, so that the
	// email is missing proves nothing.
	remove(mgr, 77)
	svc.err = nil
	settle(mgr, mgr.Retry(emailstore.FolderInbox, inbox(2, 3), nil))
	if last := svc.deleted[len(svc.deleted)-1]; !slices.Equal(last, []uint32{77}) || len(svc.deleted) != 3 {
		t.Fatalf("deleted %v, want 77 tried twice", svc.deleted)
	}
}

func TestRestoreWaitingTakesBackTheLastRemoval(t *testing.T) {
	mgr, fake, _ := newRetryManager(t)
	clock := fakeClock(t)
	remove(mgr, 1)
	*clock = clock.Add(time.Second)
	remove(mgr, 3)

	for _, want := range [][]uint32{{3, 2}, {3, 2, 1}} {
		if !mgr.RestoreWaiting() {
			t.Fatalf("nothing to take back, want %v listed", want)
		}
		got := make([]uint32, 0, len(fake.emails))
		for _, e := range fake.emails {
			got = append(got, e.UID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("listed %v, want %v", got, want)
		}
	}
	if mgr.RestoreWaiting() || mgr.Retry(emailstore.FolderInbox, inbox(1, 2, 3), nil) != nil {
		t.Fatal("a removal that was taken back still waits")
	}
}

// TestFlushReturnsWhatIsNotDone: a removal that waits needs another call, as its
// last one has failed, and one under way must not be sent twice.
func TestFlushReturnsWhatIsNotDone(t *testing.T) {
	mgr, fake, svc := newRetryManager(t)
	hold := func(uid uint32) *emailstore.PendingAction {
		pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: uid, AccountID: "acct-a"}, emailstore.FolderInbox)
		return pa
	}
	remove(mgr, 1) // waits
	svc.err = nil
	remove(mgr, 4) // done
	mgr.ExecutePendingAction(hold(3))()
	_ = mgr.StartActionGracePeriod(hold(2), "")

	svc.deleted, svc.err = nil, errOffline
	calls := mgr.Flush()
	for _, call := range calls {
		settle(mgr, call)
	}
	slices.SortFunc(svc.deleted, slices.Compare)
	if len(calls) != 3 || len(svc.deleted) != 2 || svc.deleted[0][0] != 1 || svc.deleted[1][0] != 2 {
		t.Fatalf("%d calls deleted %v, want 3: the waiting 1, the pending 2 and the one under way, sent before", len(calls), svc.deleted)
	}
	if again := mgr.Flush(); len(again) != 0 || len(fake.emails) != 2 {
		t.Fatalf("after the last try %d calls are left and the list shows %d emails, want none and the 2 that stay", len(again), len(fake.emails))
	}
}
