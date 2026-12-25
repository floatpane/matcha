package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/floatpane/matcha/internal/testhome"
)

func isolateCache(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
}

func TestFolderSyncStateRoundTrip(t *testing.T) {
	isolateCache(t)
	if _, ok := LoadFolderSyncState("INBOX", "a"); ok {
		t.Fatal("state before any save")
	}
	want := FolderSyncState{UIDValidity: 7, HighestModSeq: 42, Skipped: []uint32{3}, FullAt: time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)}
	if err := SaveFolderSyncState("INBOX", "a", want); err != nil {
		t.Fatal(err)
	}
	if err := SaveFolderSyncState("INBOX", "b", FolderSyncState{UIDValidity: 9}); err != nil {
		t.Fatal(err)
	}
	got, ok := LoadFolderSyncState("INBOX", "a")
	if !ok || got.UIDValidity != 7 || got.HighestModSeq != 42 || len(got.Skipped) != 1 || !got.FullAt.Equal(want.FullAt) {
		t.Fatalf("got %+v, %v", got, ok)
	}
	if b, ok := LoadFolderSyncState("INBOX", "b"); !ok || b.UIDValidity != 9 {
		t.Fatalf("account b = %+v, %v", b, ok)
	}
}

func TestFolderSyncStateIsEncrypted(t *testing.T) {
	isolateCache(t)
	if err := SaveFolderSyncState("INBOX", "a", FolderSyncState{UIDValidity: 7}); err != nil {
		t.Fatal(err)
	}
	path, err := folderSyncFile("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	files, err := collectDataFiles()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(files, path) {
		t.Fatalf("%s missing from data files %v", path, files)
	}
}

func TestReplaceAccountFolderEmails(t *testing.T) {
	isolateCache(t)
	day := func(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC) }
	if err := SaveFolderEmailCache("INBOX", []CachedEmail{
		{UID: 1, AccountID: "a", Subject: "a gone", Date: day(1)},
		{UID: 1, AccountID: "b", Subject: "b kept", Date: day(2)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceAccountFolderEmails("INBOX", "a", []CachedEmail{
		{UID: 2, AccountID: "a", Subject: "a new", Date: day(3)},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFolderEmailCache("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Subject != "a new" || got[1].Subject != "b kept" {
		t.Fatalf("got %+v", got)
	}
}

// requireCached checks which emails a folder's cache holds, as account and UID.
func requireCached(t *testing.T, folder string, want ...string) {
	t.Helper()
	cached, err := LoadFolderEmailCache(folder)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(cached))
	for i, e := range cached {
		got[i] = e.AccountID + e.Subject
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("%s holds %q, want %q", folder, got, want)
	}
}

func TestForgetFolderEmails(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if err := SaveFolderEmailCache("INBOX", []CachedEmail{
		{UID: 1, AccountID: "a", Subject: "1"},
		{UID: 2, AccountID: "a", Subject: "2"},
		{UID: 3, AccountID: "a", Subject: "3"},
		{UID: 1, AccountID: "b", Subject: "1"},
	}); err != nil {
		t.Fatal(err)
	}
	ForgetFolderEmails("INBOX", "a", []uint32{1, 3, 77})
	requireCached(t, "INBOX", "a2", "b1")

	ForgetFolderEmails("Archive", "a", []uint32{2})
	if _, err := LoadFolderEmailCache("Archive"); err == nil {
		t.Error("a folder that was not cached is now")
	}
}

// TestRunningSyncDoesNotBringEmailsBack: a sync that listed the folder before
// an email was removed writes that list afterwards.
func TestRunningSyncDoesNotBringEmailsBack(t *testing.T) {
	testhome.Use(t, t.TempDir())
	ForgetFolderEmails("INBOX", "a", []uint32{1})
	before, after := time.Now().Add(-time.Minute), time.Now().Add(time.Minute)
	list := func(account string) []CachedEmail {
		return []CachedEmail{{UID: 1, AccountID: account, Subject: "1"}, {UID: 2, AccountID: account, Subject: "2"}}
	}
	for _, sync := range []struct {
		account string
		began   time.Time
		want    []string
	}{
		{"a", before, []string{"a2"}},
		{"b", before, []string{"a2", "b1", "b2"}},
		{"a", after, []string{"a1", "a2", "b1", "b2"}}, // the server has it again
	} {
		if err := ReplaceAccountFolderEmails("INBOX", sync.account, list(sync.account), sync.began); err != nil {
			t.Fatal(err)
		}
		requireCached(t, "INBOX", sync.want...)
	}
}

// writtenSince returns which cache files of INBOX were written since the last
// call: their emails, their sync state.
func writtenSince(t *testing.T) (written []string) {
	t.Helper()
	long := time.Unix(1_000_000_000, 0)
	for name, file := range map[string]func(string) (string, error){"list": folderEmailCacheFile, "state": folderSyncFile} {
		path, err := file("INBOX")
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(long) {
			written = append(written, name)
		}
		if err := os.Chtimes(path, long, long); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(written)
	return written
}

// TestSyncWritesOnlyChanges: every sync used to write the whole list, megabytes
// for a large folder, also when nothing had changed.
func TestSyncWritesOnlyChanges(t *testing.T) {
	testhome.Use(t, t.TempDir())
	sync := func(account string, read bool, modSeq uint64) {
		t.Helper()
		// As a server sends it, with a zone that a file gives back in another
		// form. Both accounts have mail of the same time.
		date := time.Date(2026, 1, 1, 12, 0, 0, 0, time.FixedZone("", 0))
		if err := ReplaceAccountFolderEmails("INBOX", account, []CachedEmail{
			{UID: 1, AccountID: account, Date: date, IsRead: read},
			{UID: 2, AccountID: account, Date: date},
		}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := SaveFolderSyncState("INBOX", account, FolderSyncState{HighestModSeq: modSeq, Skipped: []uint32{7}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		name, account string
		read          bool
		modSeq        uint64
		want          []string
	}{
		{"the first account", "a", false, 1, []string{"list", "state"}},
		{"another account", "b", false, 1, []string{"list", "state"}},
		{"nothing new for the first", "a", false, 1, nil},
		{"nothing new for the other", "b", false, 1, nil},
		{"a change that no email shows", "b", false, 2, []string{"state"}},
		{"an email was read", "a", true, 2, []string{"list", "state"}},
	} {
		sync(step.account, step.read, step.modSeq)
		if got := writtenSince(t); !slices.Equal(got, step.want) {
			t.Errorf("%s: wrote %q, want %q", step.name, got, step.want)
		}
	}
}

func TestSetFolderEmailsRead(t *testing.T) {
	testhome.Use(t, t.TempDir())
	mark := func(uids []uint32, read bool) {
		t.Helper()
		if err := SetFolderEmailsRead("INBOX", "a", uids, read); err != nil {
			t.Fatal(err)
		}
	}
	mark([]uint32{1}, true)
	if _, err := LoadFolderEmailCache("INBOX"); err == nil {
		t.Error("a folder that was not cached is now")
	}

	if err := SaveFolderEmailCache("INBOX", []CachedEmail{{UID: 1, AccountID: "a"}, {UID: 2, AccountID: "a"}, {UID: 1, AccountID: "b"}}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		uids []uint32
		read bool
		want []bool
	}{
		{[]uint32{1, 77}, true, []bool{true, false, false}},
		{[]uint32{2}, true, []bool{true, true, false}},
		{[]uint32{1}, false, []bool{false, true, false}},
	} {
		mark(step.uids, step.read)
		cached, err := LoadFolderEmailCache("INBOX")
		if err != nil {
			t.Fatal(err)
		}
		if got := []bool{cached[0].IsRead, cached[1].IsRead, cached[2].IsRead}; !slices.Equal(got, step.want) {
			t.Errorf("marking %v read=%v: read = %v, want %v", step.uids, step.read, got, step.want)
		}
	}
}
