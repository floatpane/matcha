package fetcher

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
)

func TestMergeSync(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC) }
	known := []Email{
		{UID: 1, Subject: "deleted", Date: day(1)},
		{UID: 2, Subject: "read elsewhere", Date: day(2)},
		{UID: 3, Subject: "unchanged", Date: day(3), IsRead: true},
	}
	present := map[uint32]struct{}{2: {}, 3: {}, 4: {}}
	flags := map[uint32]bool{2: true, 99: true} // 99: flag change of a mail we never listed
	fresh := []Email{{UID: 4, Subject: "new", Date: day(4)}}

	got := mergeSync(known, present, flags, fresh)

	want := []struct {
		uid  uint32
		read bool
	}{{4, false}, {3, true}, {2, true}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].UID != w.uid || got[i].IsRead != w.read {
			t.Fatalf("got[%d] = UID %d read %v, want UID %d read %v", i, got[i].UID, got[i].IsRead, w.uid, w.read)
		}
	}
}

func TestMergeSyncFreshReplacesKnownCopy(t *testing.T) {
	known := []Email{{UID: 5, Subject: "old copy"}}
	present := map[uint32]struct{}{5: {}}
	got := mergeSync(known, present, nil, []Email{{UID: 5, Subject: "new copy"}})
	if len(got) != 1 || got[0].Subject != "new copy" {
		t.Fatalf("got %+v", got)
	}
}

func TestNeedsFullSync(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	prev := config.FolderSyncState{UIDValidity: 7, HighestModSeq: 100, Filter: "a@x.com", FullAt: now.Add(-time.Hour)}
	sel := &imap.SelectData{UIDValidity: 7, HighestModSeq: 120}
	f := prev.Filter

	if needsFullSync(prev, true, sel, true, f, now) {
		t.Fatal("fresh state with CONDSTORE should sync incrementally")
	}
	cases := map[string]func() bool{
		"no state":         func() bool { return needsFullSync(prev, false, sel, true, f, now) },
		"no CONDSTORE":     func() bool { return needsFullSync(prev, true, sel, false, f, now) },
		"no HIGHESTMODSEQ": func() bool { return needsFullSync(prev, true, &imap.SelectData{UIDValidity: 7}, true, f, now) },
		"UIDVALIDITY change": func() bool {
			return needsFullSync(prev, true, &imap.SelectData{UIDValidity: 8, HighestModSeq: 120}, true, f, now)
		},
		"filter change": func() bool {
			return needsFullSync(prev, true, sel, true, syncFilter(&config.Account{Email: "a@x.com", CatchAll: true}), now)
		},
		"day since full": func() bool { return needsFullSync(prev, true, sel, true, f, now.Add(fullSyncInterval)) },
	}
	for name, full := range cases {
		if !full() {
			t.Errorf("%s: want full sync", name)
		}
	}
}

func TestCachedEmailRoundTripKeepsReplyTo(t *testing.T) {
	in := []Email{{UID: 1, ReplyTo: []string{"list@example.com"}, AccountID: "a"}}
	out := FromCachedEmails(ToCachedEmails(in))
	if len(out) != 1 || len(out[0].ReplyTo) != 1 || out[0].ReplyTo[0] != "list@example.com" {
		t.Fatalf("round trip = %+v", out)
	}
}

// TestSyncDoesNotCacheMailRemovedMeanwhile: the daemon syncs a folder while it
// removes an email from it.
func TestSyncDoesNotCacheMailRemovedMeanwhile(t *testing.T) {
	testhome.Use(t, t.TempDir())
	account, _ := startICloudIMAPServer(t)
	orig := syncNow
	t.Cleanup(func() { syncNow = orig })
	syncNow = func() time.Time { // called between opening the folder and listing it
		config.ForgetFolderEmails("INBOX", account.ID, []uint32{7617})
		return time.Now()
	}

	listed, err := SyncFolderEmails(account, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := config.LoadFolderEmailCache("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 3 || len(cached) != 2 {
		t.Fatalf("listed %d and cached %d emails, want 3 and 2", len(listed), len(cached))
	}
	for _, e := range cached {
		if e.UID == 7617 {
			t.Fatal("the sync cached the email that was removed while it ran")
		}
	}
}

// TestCacheFollowsMarksTheServerTook: the app opens with the cached list next
// time. A mark that did not reach the server must not get there: no sync would
// take it back before the next full one.
func TestCacheFollowsMarksTheServerTook(t *testing.T) {
	for name, tc := range map[string]struct {
		srv  *moveServer
		took bool
	}{
		"taken": {&moveServer{}, true},
		"lost":  {&moveServer{dropAt: "STORE"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			testhome.Use(t, t.TempDir())
			account := startMoveIMAPServer(t, tc.srv)
			if err := config.SaveFolderEmailCache("INBOX", []config.CachedEmail{{UID: 5, AccountID: account.ID}, {UID: 6, AccountID: account.ID}}); err != nil {
				t.Fatal(err)
			}
			if err := MarkEmailsAsReadInMailbox(t.Context(), account, "INBOX", []uint32{5}); (err == nil) != tc.took {
				t.Fatalf("setup: %v", err)
			}
			cached, err := config.LoadFolderEmailCache("INBOX")
			if err != nil {
				t.Fatal(err)
			}
			if cached[0].IsRead != tc.took || cached[1].IsRead {
				t.Fatalf("the cache holds %+v, want UID 5 read = %v", cached, tc.took)
			}
		})
	}
}

// A folder that is deleted and made again numbers its emails from the start,
// under a new UIDVALIDITY. The cached body of an old email must not be shown
// for the new one with its UID.
func TestRenumberedFolderLosesItsCachedBodies(t *testing.T) {
	testhome.Use(t, t.TempDir())
	user := imapmemserver.NewUser("user@example.com", "password")
	newFolder := func(folder string) {
		t.Helper()
		_ = user.Delete(folder)
		if err := user.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := user.Append(folder, strings.NewReader("To: user@example.com\r\n\r\nHi"), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	newFolder("Work")
	newFolder("Archive")
	account := serveMailbox(t, user, nil)

	const threshold = 1 << 20
	sync := func() {
		t.Helper()
		for _, folder := range []string{"Work", "Archive"} {
			if emails, err := SyncFolderEmails(account, folder); err != nil || len(emails) != 1 || emails[0].UID != 1 {
				t.Fatalf("sync of %s: %+v, %v; want the email with UID 1", folder, emails, err)
			}
		}
	}
	sync()
	for _, b := range []struct{ folder, accountID string }{{"Work", "a"}, {"Archive", "a"}, {"Work", "b"}} {
		if err := config.SaveEmailBody(b.folder, config.CachedEmailBody{UID: 1, AccountID: b.accountID, Body: "old"}, threshold); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	if config.GetCachedEmailBody("Work", 1, "a", threshold) == nil {
		t.Fatal("the body is gone although the folder is the same")
	}

	newFolder("Work")
	sync()
	if got := config.GetCachedEmailBody("Work", 1, "a", threshold); got != nil {
		t.Errorf("the new email shows the body of the old one, %q", got.Body)
	}
	if config.GetCachedEmailBody("Archive", 1, "a", threshold) == nil {
		t.Error("the body in another folder is gone")
	}
	if config.GetCachedEmailBody("Work", 1, "b", threshold) == nil {
		t.Error("the body of another account is gone")
	}
}
