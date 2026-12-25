package emailstore

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

func mkEmails(n int, accounts ...string) []fetcher.Email {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]fetcher.Email, 0, n)
	for i := range n {
		out = append(out, fetcher.Email{
			UID:       uint32(i),
			AccountID: accounts[i%len(accounts)],
			Subject:   fmt.Sprint(i),
			Date:      base.Add(time.Duration(i) * time.Minute),
		})
	}
	return out
}

// SetFolder runs on the UI goroutine for every folder load; the old O(n²)
// sort took ~0.8s for 20k emails. Compare growth rather than wall time so the
// check holds under -race and on slow machines: 8x the input must cost far
// less than the 64x a quadratic sort needs.
func TestSetFolderSortsLargeFoldersQuickly(t *testing.T) {
	measure := func(n int) time.Duration {
		best := time.Duration(1<<63 - 1)
		for range 3 {
			emails := mkEmails(n, "a", "b")
			s := NewStore()
			start := time.Now()
			s.SetFolder("INBOX", emails)
			best = min(best, time.Since(start))
			if len(s.Emails) != n {
				t.Fatalf("len = %d, want %d", len(s.Emails), n)
			}
			for i := 1; i < len(s.Emails); i++ {
				if s.Emails[i].Date.After(s.Emails[i-1].Date) {
					t.Fatalf("not sorted newest first at %d", i)
				}
			}
		}
		return best
	}
	small, large := measure(4000), measure(32000)
	if ratio := float64(large) / float64(max(small, time.Microsecond)); ratio > 32 {
		t.Fatalf("SetFolder scales quadratically: 4k=%v 32k=%v (x%.0f)", small, large, ratio)
	}
}

func TestNewEmailsAreThoseThatJustArrived(t *testing.T) {
	now := time.Now()
	old := now.AddDate(0, -1, 0)
	prev := []fetcher.Email{{UID: 5, AccountID: "imap"}, {UID: 7, AccountID: "imap"}, {UID: 7, AccountID: "jmap"}}
	fetched := []fetcher.Email{
		{UID: 5, AccountID: "imap", Subject: "known"},
		{UID: 6, AccountID: "imap", Subject: "left out before", Date: now},
		{UID: 8, AccountID: "imap", Subject: "new, sent long ago", Date: old},
		{UID: 6, AccountID: "jmap", Subject: "new, in any order", Date: old},
		{UID: 1, AccountID: "added", Subject: "from before the first fetch", Date: old},
		{UID: 2, AccountID: "added", Subject: "first in an empty folder", Date: now},
	}
	want := []string{"new, sent long ago", "new, in any order", "first in an empty folder"}
	got := NewEmails(prev, fetched, func(accountID string) bool { return accountID != "jmap" })
	if !slices.EqualFunc(got, want, func(e fetcher.Email, subject string) bool { return e.Subject == subject }) {
		t.Fatalf("NewEmails = %+v, want %q", got, want)
	}
}

// A failed account keeps its previously known emails instead of vanishing.
func TestMergeFolderFetchKeepsFailedAccounts(t *testing.T) {
	now := time.Now()
	prev := []fetcher.Email{
		{UID: 1, AccountID: "up", Date: now.Add(-3 * time.Hour)},
		{UID: 9, AccountID: "down", Date: now.Add(-time.Hour)},
	}
	fetched := []fetcher.Email{{UID: 2, AccountID: "up", Date: now}}
	got := MergeFolderFetch(prev, fetched, map[string]error{"down": errors.New("offline")})
	if len(got) != 2 || got[0].UID != 2 || got[1].UID != 9 {
		t.Fatalf("MergeFolderFetch = %+v", got)
	}
	if same := MergeFolderFetch(prev, fetched, nil); len(same) != 1 {
		t.Fatalf("no failures should return fetched as is, got %+v", same)
	}
}

// Bodies of an account whose fetch failed must survive the prune, and two
// accounts sharing a UID must both keep theirs.
func TestPruneFolderBodiesSkipsFailedAccounts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	const th = 100 * 1024 * 1024
	for _, acct := range []string{"a", "b", "down"} {
		if err := config.SaveEmailBody("INBOX", config.CachedEmailBody{UID: 1, AccountID: acct, Body: "x"}, th); err != nil {
			t.Fatal(err)
		}
	}
	_ = config.SaveEmailBody("INBOX", config.CachedEmailBody{UID: 2, AccountID: "a", Body: "deleted on server"}, th)

	emails := []fetcher.Email{{UID: 1, AccountID: "a"}, {UID: 1, AccountID: "b"}}
	PruneFolderBodies("INBOX", emails, map[string]error{"down": errors.New("offline")}, []string{"a", "b", "down"})
	WaitForBackgroundWrites()
	if config.GetCachedEmailBody("INBOX", 2, "a", th) != nil {
		t.Error("stale body for a/2 was not pruned")
	}
	for _, acct := range []string{"a", "b", "down"} {
		if config.GetCachedEmailBody("INBOX", 1, acct, th) == nil {
			t.Errorf("body for %s/1 was pruned", acct)
		}
	}
}

// newStoreWithSameUID holds UID 5 of account "a" with the given read state in
// INBOX and in Trash, the mirrors (Emails, EmailsByAcct) showing mirrored.
func newStoreWithSameUID(mirrored string, isRead bool) *Store {
	s := NewStore()
	for _, folder := range []string{"INBOX", "Trash"} {
		if folder != mirrored {
			s.SetFolder(folder, []fetcher.Email{{UID: 5, AccountID: "a", IsRead: isRead}})
		}
	}
	s.SetFolder(mirrored, []fetcher.Email{{UID: 5, AccountID: "a", IsRead: isRead}})
	return s
}

// requireFolderRead checks the read state of UID 5 in folder's own list.
func requireFolderRead(t *testing.T, s *Store, folder string, want bool) {
	t.Helper()
	if got := s.FolderEmails[folder][0].IsRead; got != want {
		t.Errorf("%s: IsRead = %v, want %v", folder, got, want)
	}
}

// requireMirrorsRead checks the read state of UID 5 in the mirrors.
func requireMirrorsRead(t *testing.T, s *Store, want bool) {
	t.Helper()
	if got := s.Emails[0].IsRead; got != want {
		t.Errorf("Emails: IsRead = %v, want %v", got, want)
	}
	if got := s.EmailsByAcct["a"][0].IsRead; got != want {
		t.Errorf("EmailsByAcct: IsRead = %v, want %v", got, want)
	}
}

func TestMarkReadLeavesTheSameUIDInOtherFoldersAlone(t *testing.T) {
	s := newStoreWithSameUID("Trash", false)
	s.MarkEmailAsReadInStores(5, "a", "INBOX")

	requireFolderRead(t, s, "INBOX", true)
	requireFolderRead(t, s, "Trash", false)
	requireMirrorsRead(t, s, false)
}

func TestMarkReadUpdatesTheMirrorsOfItsFolder(t *testing.T) {
	s := newStoreWithSameUID("INBOX", false)
	s.MarkEmailAsReadInStores(5, "a", "INBOX")

	requireFolderRead(t, s, "INBOX", true)
	requireFolderRead(t, s, "Trash", false)
	requireMirrorsRead(t, s, true)
}

func TestMarkUnreadLeavesTheSameUIDInOtherFoldersAlone(t *testing.T) {
	s := newStoreWithSameUID("Trash", true)
	s.MarkEmailAsUnreadInStores(5, "a", "INBOX")

	requireFolderRead(t, s, "INBOX", false)
	requireFolderRead(t, s, "Trash", true)
	requireMirrorsRead(t, s, true)
}

func TestMarkUnreadUpdatesTheMirrorsOfItsFolder(t *testing.T) {
	s := newStoreWithSameUID("INBOX", true)
	s.MarkEmailAsUnreadInStores(5, "a", "INBOX")

	requireFolderRead(t, s, "INBOX", false)
	requireFolderRead(t, s, "Trash", true)
	requireMirrorsRead(t, s, false)
}

// TestMarksWinOverListsMadeBeforeTheServerKnew: such lists used to show an
// email that was just read as unread again.
func TestMarksWinOverListsMadeBeforeTheServerKnew(t *testing.T) {
	s := newStoreWithSameUID("INBOX", false)
	marked := time.Now()
	s.MarkEmailAsReadInStores(5, "a", "INBOX")
	for name, tc := range map[string]struct {
		folder, account string
		asked           time.Time
		want            bool
	}{
		"asked for before":              {"INBOX", "a", marked.Add(-time.Hour), true},
		"asked for nobody knows when":   {"INBOX", "a", time.Time{}, true},
		"the mark may be on its way":    {"INBOX", "a", marked.Add(time.Second), true},
		"the server knew":               {"INBOX", "a", marked.Add(time.Hour), false},
		"same UID, but another folder":  {"Trash", "a", marked, false},
		"same UID, but another account": {"INBOX", "b", marked, false},
	} {
		list := []fetcher.Email{{UID: 5, AccountID: tc.account}}
		if s.ApplyMarks(tc.folder, list, tc.asked); list[0].IsRead != tc.want {
			t.Errorf("%s: read = %v, want %v", name, list[0].IsRead, tc.want)
		}
	}

	s.MarkEmailAsUnreadInStores(5, "a", "INBOX")
	list := []fetcher.Email{{UID: 5, AccountID: "a", IsRead: true}}
	if s.ApplyMarks("INBOX", list, marked); list[0].IsRead {
		t.Error("marked unread after it was marked read, and shown as read")
	}
}

func TestHoldsJustTheseEmailsOfAnAccount(t *testing.T) {
	a := func(uid uint32, read bool, id string) fetcher.Email {
		return fetcher.Email{UID: uid, AccountID: "a", IsRead: read, MessageID: id}
	}
	s := NewStore()
	s.SetFolder("INBOX", []fetcher.Email{a(3, false, "three"), {UID: 9, AccountID: "b"}, a(1, true, "one")})
	for name, tc := range map[string]struct {
		emails []fetcher.Email
		want   bool
	}{
		"the same":             {[]fetcher.Email{a(3, false, "three"), a(1, true, "one")}, true},
		"one more":             {[]fetcher.Email{a(4, false, "four"), a(3, false, "three"), a(1, true, "one")}, false},
		"one less":             {[]fetcher.Email{a(3, false, "three")}, false},
		"none":                 {nil, false},
		"one was read":         {[]fetcher.Email{a(3, true, "three"), a(1, true, "one")}, false},
		"another in its place": {[]fetcher.Email{a(3, false, "three"), a(1, true, "other")}, false},
	} {
		if got := s.Holds("INBOX", "a", tc.emails); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
