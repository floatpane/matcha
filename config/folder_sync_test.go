package config

import (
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
