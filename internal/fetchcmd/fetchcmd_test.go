package fetchcmd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/floatpane/matcha/tui"
)

func testConfig(ids ...string) *config.Config {
	cfg := &config.Config{}
	for _, id := range ids {
		cfg.Accounts = append(cfg.Accounts, config.Account{ID: id, Email: id + "@example.com", SC: &config.SessionCache{}})
	}
	return cfg
}

// A panic while fetching/parsing a body (e.g. a malformed S/MIME payload)
// must come back as an error message, not crash the program.
func TestBodyCmdsRecoverPanics(t *testing.T) {
	orig := fetchFolderEmailBody
	t.Cleanup(func() { fetchFolderEmailBody = orig })
	fetchFolderEmailBody = func(*config.Account, string, uint32) (string, string, []fetcher.Attachment, error) {
		panic("index out of range [2] with length 2")
	}
	cfg := testConfig("a")

	msg := FetchFolderEmailBodyCmd(cfg, 7, "a", "Work", tui.MailboxInbox)()
	body, ok := msg.(tui.EmailBodyFetchedMsg)
	if !ok || body.Err == nil {
		t.Fatalf("FetchFolderEmailBodyCmd = %#v, want EmailBodyFetchedMsg with Err", msg)
	}
	if body.UID != 7 || body.AccountID != "a" || body.Folder != "Work" {
		t.Errorf("identity not preserved: %+v", body)
	}

	msg = FetchPreviewBodyCmd(cfg, 7, "a", "Work")()
	preview, ok := msg.(tui.PreviewBodyFetchedMsg)
	if !ok || preview.Err == nil || preview.Folder != "Work" {
		t.Fatalf("FetchPreviewBodyCmd = %#v, want PreviewBodyFetchedMsg with Err and Folder", msg)
	}
}

func TestBodyCmdsCarryFolder(t *testing.T) {
	orig := fetchFolderEmailBody
	t.Cleanup(func() { fetchFolderEmailBody = orig })
	fetchFolderEmailBody = func(_ *config.Account, folder string, _ uint32) (string, string, []fetcher.Attachment, error) {
		return "body from " + folder, "text/plain", nil, nil
	}
	cfg := testConfig("a")
	preview := FetchPreviewBodyCmd(cfg, 1, "a", "Archive")().(tui.PreviewBodyFetchedMsg)
	if preview.Folder != "Archive" || preview.Body != "body from Archive" {
		t.Errorf("preview = %+v", preview)
	}
	full := FetchFolderEmailBodyCmd(cfg, 1, "a", "Archive", tui.MailboxInbox)().(tui.EmailBodyFetchedMsg)
	if full.Folder != "Archive" {
		t.Errorf("full = %+v", full)
	}
}

// A failing account must be reported, not silently turned into "no emails".
func TestFetchFolderEmailsReportsErrors(t *testing.T) {
	stubFolderSync(t)
	now := time.Now()
	fetchFolderEmails = func(acc *config.Account, _ string, _, _ uint32) ([]fetcher.Email, error) {
		if acc.ID == "down" {
			return nil, errors.New("dial tcp: connection refused")
		}
		return []fetcher.Email{
			{UID: 1, AccountID: acc.ID, Date: now.Add(-time.Hour)},
			{UID: 2, AccountID: acc.ID, Date: now},
		}, nil
	}

	msg := FetchFolderEmailsCmd(testConfig("up", "down"), "INBOX")().(tui.FolderEmailsFetchedMsg)
	if msg.Errors["down"] == nil {
		t.Fatalf("expected error for account 'down', got %v", msg.Errors)
	}
	if _, ok := msg.Errors["up"]; ok {
		t.Fatalf("unexpected error for account 'up'")
	}
	if len(msg.Emails) != 2 || msg.Emails[0].UID != 2 {
		t.Fatalf("emails not sorted newest first: %+v", msg.Emails)
	}

	ok := FetchFolderEmailsCmd(testConfig("up"), "INBOX")().(tui.FolderEmailsFetchedMsg)
	if ok.Errors != nil {
		t.Fatalf("Errors should be nil when every account succeeds, got %v", ok.Errors)
	}
}

// A folder only some accounts have is not fetched from the others, which
// would fail to find it (issue #1801).
func TestFetchFolderEmailsSkipsAccountsWithoutFolder(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if err := config.SaveAccountFolders("a", []string{"INBOX", "Folder A"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveAccountFolders("b", []string{"INBOX"}, nil); err != nil {
		t.Fatal(err)
	}
	stubFolderSync(t)
	var mu sync.Mutex
	var fetched []string
	fetchFolderEmails = func(acc *config.Account, _ string, _, _ uint32) ([]fetcher.Email, error) {
		mu.Lock()
		defer mu.Unlock()
		fetched = append(fetched, acc.ID)
		return nil, nil
	}

	msg := FetchFolderEmailsCmd(testConfig("a", "b", "uncached"), "Folder A")().(tui.FolderEmailsFetchedMsg)
	slices.Sort(fetched)
	if want := []string{"a", "uncached"}; !slices.Equal(fetched, want) {
		t.Fatalf("fetched Folder A from %v, want %v", fetched, want)
	}
	if msg.Errors != nil {
		t.Fatalf("Errors = %v, want none", msg.Errors)
	}

	fetched = nil
	FetchFolderEmailsCmd(testConfig("a", "b"), "INBOX")()
	if len(fetched) != 2 {
		t.Fatalf("fetched INBOX from %v, want every account", fetched)
	}
}

func TestMergeFoldersNamesEachFolderOnce(t *testing.T) {
	accounts := testConfig("a", "b").Accounts
	merged := MergeFolders(accounts, map[string][]fetcher.Folder{
		"a": {{Name: "INBOX"}, {Name: "Work"}},
		"b": {{Name: "INBOX"}, {Name: "Family"}},
	})
	names := make([]string, len(merged))
	for i, f := range merged {
		names[i] = f.Name
	}
	if want := []string{"INBOX", "Work", "Family"}; !slices.Equal(names, want) {
		t.Fatalf("MergeFolders lists %q, want %q", names, want)
	}
}

// Commands must not alias cfg.Accounts: the UI goroutine can remove an
// account (shifting the slice in place) while the command runs.
func TestCommandsSnapshotAccounts(t *testing.T) {
	stubFolderSync(t)
	seen := make(chan string, 4)
	fetchFolderEmails = func(acc *config.Account, _ string, _, _ uint32) ([]fetcher.Email, error) {
		seen <- acc.ID
		return nil, nil
	}
	cfg := testConfig("a", "b", "c")
	cmd := FetchFolderEmailsCmd(cfg, "INBOX")
	cfg.Accounts = append(cfg.Accounts[:0], cfg.Accounts[1:]...) // delete "a" in place
	_ = cmd()
	close(seen)
	ids := map[string]bool{}
	for id := range seen {
		ids[id] = true
	}
	if !ids["a"] || !ids["b"] || !ids["c"] || len(ids) != 3 {
		t.Fatalf("command saw accounts %v, want the snapshot a,b,c", ids)
	}
}

// stubFolderSync restores the fetch seams after the test and routes the full
// folder sync through the fetchFolderEmails stub the test installs.
func stubFolderSync(t *testing.T) {
	t.Helper()
	origFetch, origSync := fetchFolderEmails, syncFolderEmails
	t.Cleanup(func() { fetchFolderEmails, syncFolderEmails = origFetch, origSync })
	syncFolderEmails = func(acc *config.Account, folder string) ([]fetcher.Email, error) {
		return fetchFolderEmails(acc, folder, InitialEmailLimit, 0)
	}
}

type searchStub struct {
	backend.Provider
	err error
}

func (s searchStub) Search(context.Context, string, backend.SearchQuery) ([]backend.Email, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []backend.Email{{UID: 1, AccountID: "up"}}, nil
}

// TestSearchNamesTheAccountsItCouldNotSearch: such an account just had no
// matches, so its mail seemed not to exist.
func TestSearchNamesTheAccountsItCouldNotSearch(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if err := config.SaveAccountFolders("elsewhere", []string{"INBOX"}, nil); err != nil {
		t.Fatal(err)
	}
	providers := map[string]backend.Provider{
		"up":        searchStub{},
		"down":      searchStub{err: errors.New("connection reset")},
		"pop":       searchStub{err: backend.ErrNotSupported},
		"elsewhere": searchStub{err: errors.New("no such folder")},
	}
	for name, tc := range map[string]struct {
		accounts []string
		found    int
		failed   []string
	}{
		"all fine":              {[]string{"up"}, 1, nil},
		"one down":              {[]string{"up", "down"}, 1, []string{"down@example.com: connection reset"}},
		"only one that can not": {[]string{"pop"}, 0, []string{"pop@example.com: " + backend.ErrNotSupported.Error()}},
		"two":                   {[]string{"down", "pop", "gone"}, 0, []string{"down@example.com", "pop@example.com", "gone@example.com"}},
		"without the folder":    {[]string{"up", "elsewhere"}, 1, nil},
	} {
		t.Run(name, func(t *testing.T) {
			resolve := func(a *config.Account) backend.Provider { return providers[a.ID] }
			msg := SearchEmailsCmd(testConfig(tc.accounts...), resolve, backend.ParseSearchQuery("x"), "Work", "")().(tui.SearchResultsMsg)
			if len(msg.Emails) != tc.found || (msg.Err != nil) != (tc.failed != nil) {
				t.Fatalf("found %d, err %v; want %d and failures %q", len(msg.Emails), msg.Err, tc.found, tc.failed)
			}
			for _, want := range tc.failed {
				if !strings.Contains(msg.Err.Error(), want) {
					t.Errorf("err = %v, want it to name %q", msg.Err, want)
				}
			}
		})
	}
}
