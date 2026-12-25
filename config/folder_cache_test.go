package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// folderCacheTestSetup redirects HOME to a per-test temp directory so
// cacheDir() resolves under the temp tree and the cache file does not
// collide with the user's real ~/.cache/matcha state. USERPROFILE is set
// for the same reason on Windows, where os.UserHomeDir() reads it instead
// of HOME.
func folderCacheTestSetup(t *testing.T) string {
	t.Helper()
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	return tempDir
}

func TestSaveLoadFolderCache_RoundTrip(t *testing.T) {
	folderCacheTestSetup(t)

	expected := &FolderCache{
		Accounts: []CachedFolders{
			{AccountID: "acct-1", Folders: []string{"INBOX", "Sent", "Drafts"}},
			{AccountID: "acct-2", Folders: []string{"INBOX", "Archive"}},
		},
	}

	if err := SaveFolderCache(expected); err != nil {
		t.Fatalf("SaveFolderCache: %v", err)
	}

	got, err := LoadFolderCache()
	if err != nil {
		t.Fatalf("LoadFolderCache: %v", err)
	}

	if len(got.Accounts) != len(expected.Accounts) {
		t.Fatalf("accounts: got %d, want %d", len(got.Accounts), len(expected.Accounts))
	}
	for i, acc := range got.Accounts {
		if acc.AccountID != expected.Accounts[i].AccountID {
			t.Errorf("account %d ID: got %q, want %q", i, acc.AccountID, expected.Accounts[i].AccountID)
		}
		if !reflect.DeepEqual(acc.Folders, expected.Accounts[i].Folders) {
			t.Errorf("account %d folders: got %v, want %v", i, acc.Folders, expected.Accounts[i].Folders)
		}
	}

	// SaveFolderCache stamps UpdatedAt at write time; round-trip should preserve a non-zero value.
	if got.UpdatedAt.IsZero() {
		t.Error("UpdatedAt should be set after SaveFolderCache")
	}
}

func TestSaveAccountFolders_InvalidatesExistingEntry(t *testing.T) {
	folderCacheTestSetup(t)

	if err := SaveAccountFolders("acct-1", []string{"INBOX", "Sent"}, nil); err != nil {
		t.Fatalf("first SaveAccountFolders: %v", err)
	}

	// Overwriting the same accountID must replace the folder list, not append.
	if err := SaveAccountFolders("acct-1", []string{"INBOX", "Trash"}, nil); err != nil {
		t.Fatalf("second SaveAccountFolders: %v", err)
	}

	folders, _ := GetCachedFolders("acct-1")
	want := []string{"INBOX", "Trash"}
	sort.Strings(folders)
	sort.Strings(want)
	if !reflect.DeepEqual(folders, want) {
		t.Errorf("after overwrite: got %v, want %v", folders, want)
	}

	cache, err := LoadFolderCache()
	if err != nil {
		t.Fatalf("LoadFolderCache: %v", err)
	}
	if len(cache.Accounts) != 1 {
		t.Errorf("accounts: got %d, want 1 (overwrite must not duplicate)", len(cache.Accounts))
	}
}

func TestSaveAccountFolders_AddsNewAccount(t *testing.T) {
	folderCacheTestSetup(t)

	if err := SaveAccountFolders("acct-1", []string{"INBOX"}, nil); err != nil {
		t.Fatalf("SaveAccountFolders acct-1: %v", err)
	}
	if err := SaveAccountFolders("acct-2", []string{"INBOX", "Spam"}, nil); err != nil {
		t.Fatalf("SaveAccountFolders acct-2: %v", err)
	}

	cache, err := LoadFolderCache()
	if err != nil {
		t.Fatalf("LoadFolderCache: %v", err)
	}
	if len(cache.Accounts) != 2 {
		t.Errorf("accounts: got %d, want 2", len(cache.Accounts))
	}
	if folders, _ := GetCachedFolders("acct-1"); !reflect.DeepEqual(folders, []string{"INBOX"}) {
		t.Errorf("acct-1: got %v", folders)
	}
	if folders, _ := GetCachedFolders("acct-2"); !reflect.DeepEqual(folders, []string{"INBOX", "Spam"}) {
		t.Errorf("acct-2: got %v", folders)
	}
}

func TestLoadFolderCache_CorruptFileReturnsError(t *testing.T) {
	folderCacheTestSetup(t)

	path, err := folderCacheFile()
	if err != nil {
		t.Fatalf("folderCacheFile: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not valid json"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cache, err := LoadFolderCache()
	if err == nil {
		t.Errorf("LoadFolderCache should fail on corrupt JSON; got cache=%+v", cache)
	}
}

func TestSaveAccountFolders_RecoversFromCorruptCache(t *testing.T) {
	folderCacheTestSetup(t)

	path, err := folderCacheFile()
	if err != nil {
		t.Fatalf("folderCacheFile: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte("garbage"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// SaveAccountFolders treats a load error as "start fresh" (see the
	// `cache = &FolderCache{}` fall-back) so a corrupt file must be
	// silently replaced with a valid one, not fail the whole save.
	if err := SaveAccountFolders("acct-1", []string{"INBOX"}, nil); err != nil {
		t.Fatalf("SaveAccountFolders should recover from corrupt cache: %v", err)
	}
	if folders, _ := GetCachedFolders("acct-1"); !reflect.DeepEqual(folders, []string{"INBOX"}) {
		t.Errorf("after recovery: got %v, want [INBOX]", folders)
	}
}

func TestSaveFolderCache_EmptyAccounts(t *testing.T) {
	folderCacheTestSetup(t)

	empty := &FolderCache{Accounts: []CachedFolders{}}
	if err := SaveFolderCache(empty); err != nil {
		t.Fatalf("SaveFolderCache(empty): %v", err)
	}
	got, err := LoadFolderCache()
	if err != nil {
		t.Fatalf("LoadFolderCache: %v", err)
	}
	if len(got.Accounts) != 0 {
		t.Errorf("accounts: got %d, want 0", len(got.Accounts))
	}
}

func TestSaveAccountFolders_EmptyFolderList(t *testing.T) {
	folderCacheTestSetup(t)

	if err := SaveAccountFolders("acct-1", nil, nil); err != nil {
		t.Fatalf("SaveAccountFolders nil folders: %v", err)
	}
	if err := SaveAccountFolders("acct-2", []string{}, nil); err != nil {
		t.Fatalf("SaveAccountFolders empty folders: %v", err)
	}

	if folders, _ := GetCachedFolders("acct-1"); len(folders) != 0 {
		t.Errorf("acct-1: got %v, want empty", folders)
	}
	if folders, _ := GetCachedFolders("acct-2"); len(folders) != 0 {
		t.Errorf("acct-2: got %v, want empty", folders)
	}

	// Both accounts should still be tracked even though their folder
	// lists are empty -- the write itself is meaningful (it records
	// "we asked the server and got nothing").
	cache, err := LoadFolderCache()
	if err != nil {
		t.Fatalf("LoadFolderCache: %v", err)
	}
	if len(cache.Accounts) != 2 {
		t.Errorf("accounts: got %d, want 2", len(cache.Accounts))
	}
}

func TestGetCachedFolders_MissingAccount(t *testing.T) {
	folderCacheTestSetup(t)

	if err := SaveAccountFolders("acct-1", []string{"INBOX"}, nil); err != nil {
		t.Fatalf("SaveAccountFolders: %v", err)
	}
	if folders, _ := GetCachedFolders("missing"); folders != nil {
		t.Errorf("missing account: got %v, want nil", folders)
	}
}

func TestGetCachedFolders_NoCacheFile(t *testing.T) {
	folderCacheTestSetup(t)

	// No cache file has been written yet.
	if folders, _ := GetCachedFolders("acct-1"); folders != nil {
		t.Errorf("no cache file: got %v, want nil", folders)
	}
}

// Two folders must never share a file: one would show the mail of the other.
func TestFoldersDoNotShareCacheFiles(t *testing.T) {
	folderCacheTestSetup(t)

	folders := []string{
		"Work/2024", "Work 2024", "Work_2024", `Work\2024`, "Work:2024", // became one name in earlier versions
		"work/2024", // is the same name as the first one on macOS and Windows
		"AUX", "a?*<>|\"b", "../../Work", strings.Repeat("収", 100),
	}
	seen := make(map[string]string)
	for _, folder := range folders {
		if err := SaveFolderEmailCache(folder, []CachedEmail{{UID: 1, AccountID: "a", Subject: folder}}); err != nil {
			t.Fatalf("SaveFolderEmailCache(%q): %v", folder, err)
		}
		if err := SaveFolderSyncState(folder, "a", FolderSyncState{Filter: folder}); err != nil {
			t.Fatalf("SaveFolderSyncState(%q): %v", folder, err)
		}
		if err := SaveEmailBody(folder, CachedEmailBody{UID: 1, AccountID: "a", Body: folder}, 1<<20); err != nil {
			t.Fatalf("SaveEmailBody(%q): %v", folder, err)
		}
		path, err := folderEmailCacheFile(folder)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.ToLower(filepath.Base(path))
		if other, ok := seen[name]; ok {
			t.Errorf("%q and %q are both cached in %s", other, folder, name)
		}
		seen[name] = folder
	}

	for _, folder := range folders {
		if emails, err := LoadFolderEmailCache(folder); err != nil || len(emails) != 1 || emails[0].Subject != folder {
			t.Errorf("list of %q = %+v, %v", folder, emails, err)
		}
		if state, ok := LoadFolderSyncState(folder, "a"); !ok || state.Filter != folder {
			t.Errorf("sync state of %q = %+v, %v", folder, state, ok)
		}
		if body := GetCachedEmailBody(folder, 1, "a", 1<<20); body == nil || body.Body != folder {
			t.Errorf("body of the email in %q = %+v", folder, body)
		}
	}
}

// Earlier versions named the files after the folders, and some folders got the
// same name.
func TestCacheFilesOfEarlierVersionsAreReplaced(t *testing.T) {
	folderCacheTestSetup(t)

	cache, err := cacheDir()
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"folder_emails/INBOX.json":     `{"folder_name":"INBOX","emails":[{"uid":1,"account_id":"a"}]}`,
		"folder_emails/Work_2024.json": `{"folder_name":"Work/2024","emails":[{"uid":1,"account_id":"a"}]}`,
		"folder_sync/INBOX.json":       `{"a":{"uid_validity":7}}`,
		"folder_sync/Work_2024.json":   `{"a":{"uid_validity":7}}`,
		"email_bodies/INBOX.json":      `{"folder_name":"INBOX","bodies":[{"uid":1,"account_id":"a","body":"x"}]}`,
	} {
		path := filepath.Join(cache, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := SaveFolderEmailCache("Sent", []CachedEmail{{UID: 1, AccountID: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := SaveEmailBody("Sent", CachedEmailBody{UID: 1, AccountID: "a", Body: "x"}, 1<<20); err != nil {
		t.Fatal(err)
	}

	if err := MigrateCacheFiles(); err != nil {
		t.Fatal(err)
	}
	RemoveOldCacheFiles()

	for _, folder := range []string{"INBOX", "Sent"} {
		if emails, err := LoadFolderEmailCache(folder); err != nil || len(emails) != 1 {
			t.Errorf("list of %s = %+v, %v", folder, emails, err)
		}
	}
	if state, ok := LoadFolderSyncState("INBOX", "a"); !ok || state.UIDValidity != 7 {
		t.Errorf("sync state of INBOX = %+v, %v", state, ok)
	}
	if GetCachedEmailBody("Sent", 1, "a", 1<<20) == nil {
		t.Error("a new body was removed")
	}
	var files []string
	_ = filepath.WalkDir(cache, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && filepath.Ext(path) == ".json" {
			files = append(files, path)
		}
		return err
	})
	if len(files) != 4 { // the lists of two folders, a sync state and a body
		t.Errorf("files left: %q", files)
	}
}
