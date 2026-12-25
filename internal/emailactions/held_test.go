package emailactions

import (
	"errors"
	"testing"
	"time"

	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

func listsUID(emails []fetcher.Email, uid uint32) bool {
	for _, e := range emails {
		if e.UID == uid {
			return true
		}
	}
	return false
}

func fakeClock(t *testing.T) *time.Time {
	t.Helper()
	clock := time.Unix(1_000_000, 0)
	orig := now
	t.Cleanup(func() { now = orig })
	now = func() time.Time { return clock }
	return &clock
}

// later is when a fetch begins that began after everything done so far, also
// where the clock is coarse.
func later() time.Time { return now().Add(time.Second) }

func TestHeldMailStaysOutOfFetchesUntilServerCaughtUp(t *testing.T) {
	stubUnreadCache(t)
	fakeClock(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a", IsRead: true}, {UID: 2, AccountID: "acct-a", IsRead: true}}
	mgr, _ := newCounterManager(emails, 0)
	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 1, AccountID: "acct-a"}, emailstore.FolderInbox)

	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); listsUID(got, 1) || !listsUID(got, 2) {
		t.Fatalf("during the grace period the fetch shows %+v", got)
	}
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails[1:], later(), nil); listsUID(got, 1) {
		t.Fatalf("a fetch without the mail released it before the action ran: %+v", got)
	}

	if folder, notice := mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID}); folder != "" || notice != "" {
		t.Fatalf("a successful action asked to refetch %q and told the user %q", folder, notice)
	}
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); listsUID(got, 1) {
		t.Fatalf("after the action the server still lists the mail and the fetch shows %+v", got)
	}
	if got := mgr.FilterFetched("Other", emails, later(), nil); !listsUID(got, 1) {
		t.Fatalf("another folder's fetch lost the mail: %+v", got)
	}
	mgr.FilterFetched(emailstore.FolderInbox, emails[1:], later(), nil)
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); !listsUID(got, 1) {
		t.Fatalf("a released action still hides the mail: %+v", got)
	}
}

func TestFetchWithoutTheAccountDoesNotReleaseHeldMail(t *testing.T) {
	stubUnreadCache(t)
	fakeClock(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a", IsRead: true}}
	mgr, _ := newCounterManager(emails, 0)
	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 1, AccountID: "acct-a"}, emailstore.FolderInbox)
	mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID})

	mgr.FilterFetched(emailstore.FolderInbox, nil, later(), map[string]error{"acct-a": errors.New("offline")})
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); listsUID(got, 1) {
		t.Fatalf("a failed account's fetch released the mail: %+v", got)
	}
}

// TestOldAnswersNeitherReleaseNorShowHeldMail: what was asked for before the
// server call ended may still list the mail, however late it lands.
func TestOldAnswersNeitherReleaseNorShowHeldMail(t *testing.T) {
	stubUnreadCache(t)
	clock := fakeClock(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a", IsRead: true}}
	mgr, _ := newCounterManager(emails, 0)
	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 1, AccountID: "acct-a"}, emailstore.FolderInbox)
	before := now()
	*clock = clock.Add(time.Second)
	mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID})

	mgr.FilterFetched(emailstore.FolderInbox, nil, before, nil)
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); listsUID(got, 1) {
		t.Fatalf("a fetch begun before the action was done released the mail: %+v", got)
	}

	mgr.FilterFetched(emailstore.FolderInbox, nil, later(), nil) // the server has caught up
	for name, got := range map[string][]fetcher.Email{
		"a fetch begun before":            mgr.FilterFetched(emailstore.FolderInbox, emails, before, nil),
		"a fetch begun nobody knows when": mgr.FilterFetched(emailstore.FolderInbox, emails, time.Time{}, nil),
		"a page":                          mgr.FilterPage(emailstore.FolderInbox, emails),
	} {
		if len(got) != 0 {
			t.Errorf("%s brought the mail back", name)
		}
	}

	*clock = clock.Add(2 * heldTimeout)
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, before, nil); len(got) != 0 {
		t.Error("a fetch that took longer than the timeout brought the mail back")
	}
}

func TestPageFilterNeverReleases(t *testing.T) {
	stubUnreadCache(t)
	fakeClock(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a", IsRead: true}}
	mgr, _ := newCounterManager(emails, 0)
	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 1, AccountID: "acct-a"}, emailstore.FolderInbox)
	mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID})

	if got := mgr.FilterPage(emailstore.FolderInbox, []fetcher.Email{{UID: 3, AccountID: "acct-a"}}); len(got) != 1 {
		t.Fatalf("an unrelated page was filtered: %+v", got)
	}
	if got := mgr.FilterPage(emailstore.FolderInbox, emails); len(got) != 0 {
		t.Fatalf("a page listing the mail shows %+v", got)
	}
	if got := mgr.FilterPage(emailstore.FolderInbox, emails); len(got) != 0 {
		t.Fatalf("a page without the mail released it: %+v", got)
	}
}

func TestHeldMailIsReleasedAfterTheSafetyTimeout(t *testing.T) {
	stubUnreadCache(t)
	clock := fakeClock(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a", IsRead: true}}
	mgr, _ := newCounterManager(emails, 0)
	pa, _ := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 1, AccountID: "acct-a"}, emailstore.FolderInbox)
	*clock = clock.Add(10 * heldTimeout) // grace period and server call: never limited
	mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID})

	*clock = clock.Add(heldTimeout)
	if got := mgr.FilterPage(emailstore.FolderInbox, emails); len(got) != 0 {
		t.Fatalf("the mail came back before the timeout: %+v", got)
	}
	*clock = clock.Add(time.Second)
	if got := mgr.FilterPage(emailstore.FolderInbox, emails); len(got) != 1 {
		t.Fatalf("the mail is still hidden after the timeout: %+v", got)
	}
	if len(mgr.held) != 0 {
		t.Fatalf("%d actions still held", len(mgr.held))
	}
}

func TestUndoReleasesHeldMail(t *testing.T) {
	stubUnreadCache(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a", IsRead: true}}
	mgr, _ := newCounterManager(emails, 0)
	pa, notice := mgr.HandleDeleteEmailMsg(tui.DeleteEmailMsg{UID: 1, AccountID: "acct-a"}, emailstore.FolderInbox)
	_ = mgr.StartActionGracePeriod(pa, notice)
	mgr.RestorePendingAction()
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); len(got) != 1 {
		t.Fatalf("an undone action still hides the mail: %+v", got)
	}
}

func TestFailedActionRestoresUnreadCountsAndReleasesMail(t *testing.T) {
	deltas := stubUnreadCache(t)
	emails := []fetcher.Email{{UID: 1, AccountID: "acct-a"}, {UID: 2, AccountID: "acct-a"}, {UID: 3, AccountID: "acct-a", IsRead: true}}
	mgr, fake := newCounterManager(emails, 5)
	pa, _ := mgr.HandleBatchDeleteEmailsMsg(tui.BatchDeleteEmailsMsg{UIDs: []uint32{1, 2, 3}, AccountID: "acct-a"}, emailstore.FolderInbox)
	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 3 {
		t.Fatalf("precondition: unread count = %d, want 3", got)
	}

	folder, notice := mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID, Err: errors.New("boom")})
	if folder != emailstore.FolderInbox || notice != "Could not delete 3 emails: boom" {
		t.Fatalf("refetch folder = %q, notice = %q, want INBOX and the error", folder, notice)
	}
	if got := mgr.store.FolderEmails[emailstore.FolderInbox]; len(got) != 3 || len(fake.emails) != 3 {
		t.Fatalf("after the failure the store holds %d emails and the list %d, want 3", len(got), len(fake.emails))
	}
	if got := fake.GetUnreadCountsCopy()[emailstore.FolderInbox]; got != 5 {
		t.Fatalf("unread count after the failure = %d, want 5", got)
	}
	want := []unreadDelta{{"acct-a", emailstore.FolderInbox, -2}, {"acct-a", emailstore.FolderInbox, 2}}
	if len(*deltas) != 2 || (*deltas)[0] != want[0] || (*deltas)[1] != want[1] {
		t.Fatalf("cached unread deltas = %+v, want %+v", *deltas, want)
	}
	if got := mgr.FilterFetched(emailstore.FolderInbox, emails, later(), nil); len(got) != 3 {
		t.Fatalf("a failed action still hides mail: %+v", got)
	}
	if again, _ := mgr.ActionDone(tui.BatchEmailActionDoneMsg{JobID: pa.JobID, Err: errors.New("boom")}); again != "" || len(*deltas) != 2 {
		t.Fatalf("a settled action was rolled back twice: %q, %+v", again, *deltas)
	}
}

func TestExecutedActionReportsItsJobID(t *testing.T) {
	mgr, _ := newCounterManager(nil, 0)
	for _, kind := range []string{actionKindDelete, actionKindArchive, actionKindMove} {
		pa := emailstore.NewPendingAction(kind, "acct-a", emailstore.FolderInbox, "Archive", []uint32{1}, tui.MailboxInbox, nil)
		done, ok := mgr.ExecutePendingAction(pa)().(tui.BatchEmailActionDoneMsg)
		if !ok || done.JobID != pa.JobID || done.Err == nil {
			t.Fatalf("%s result = %+v, want the error of a missing service tagged %q", kind, done, pa.JobID)
		}
	}
}
