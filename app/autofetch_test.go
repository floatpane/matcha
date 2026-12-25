package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// foldersStartedMsg is what a recorded fetch of the folder lists reports.
type foldersStartedMsg struct{}

// newAutoFetchModel returns a model with the mail screen open on folder and a
// clock that the test moves.
func newAutoFetchModel(t *testing.T, folder string) (*Model, *time.Time) {
	t.Helper()
	useFreshHome(t)
	useFetchRecorder(t)
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	previousClock, previousFolders := wallClock, fetchFolders
	wallClock = func() time.Time { return clock }
	fetchFolders = func(*config.Config) tea.Cmd {
		return func() tea.Msg { return foldersStartedMsg{} }
	}
	t.Cleanup(func() { wallClock, fetchFolders = previousClock, previousFolders })

	m := newTestModel(t)
	m.config = &config.Config{}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Work"}, nil)
	m.folderInbox.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.current = m.folderInbox
	m.inboxOpen = true
	if folder != "INBOX" {
		m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	if got := m.folderInbox.GetCurrentFolder(); got != folder {
		t.Fatalf("showing %q, want %q", got, folder)
	}
	return m, &clock
}

// autoFetched runs one check for due mail and returns what it fetched.
func autoFetched(m *Model) []string {
	var got []string
	for _, msg := range runBatch(m.autoFetch()) {
		switch msg := msg.(type) {
		case fetchStartedMsg:
			got = append(got, msg.folder)
		case foldersStartedMsg:
			got = append(got, "folder list")
		}
	}
	slices.Sort(got)
	return got
}

func expectAutoFetch(t *testing.T, m *Model, when string, want ...string) {
	t.Helper()
	if got := autoFetched(m); !slices.Equal(got, want) {
		t.Fatalf("%s: fetched %q, want %q", when, got, want)
	}
	for _, folder := range want {
		if folder != "folder list" {
			m.Update(tui.FolderEmailsFetchedMsg{FolderName: folder})
		}
	}
}

func TestAutoFetchWhileIdle(t *testing.T) {
	m, clock := newAutoFetchModel(t, "Work")
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	expectAutoFetch(t, m, "right after a key")

	*clock = clock.Add(autoFetchIdle)
	expectAutoFetch(t, m, "idle", "INBOX", "Work", "folder list")
	*clock = clock.Add(4 * time.Minute)
	expectAutoFetch(t, m, "before the interval is over")
	*clock = clock.Add(time.Minute)
	expectAutoFetch(t, m, "after the interval", "INBOX", "Work", "folder list")

	*clock = clock.Add(5 * time.Minute)
	m.Update(tea.MouseMotionMsg{X: 5, Y: 5})
	expectAutoFetch(t, m, "the mouse just moved")
	*clock = clock.Add(8 * time.Hour) // the computer slept
	expectAutoFetch(t, m, "after hours", "INBOX", "Work", "folder list")

	m.config.AutoFetchMinutes = -1
	*clock = clock.Add(time.Hour)
	expectAutoFetch(t, m, "turned off")
	m.config.AutoFetchMinutes = 120
	expectAutoFetch(t, m, "with a longer interval")
}

func TestAutoFetchFetchesTheInboxOnce(t *testing.T) {
	m, _ := newAutoFetchModel(t, "INBOX")
	expectAutoFetch(t, m, "idle", "INBOX", "folder list")
}

// TestAutoFetchChecksEndWithTheInbox: checks from an inbox that was left must
// neither fetch nor go on next to those of the inbox opened after it.
func TestAutoFetchChecksEndWithTheInbox(t *testing.T) {
	m, _ := newAutoFetchModel(t, "INBOX")
	if _, cmd := m.Update(autoFetchMsg{gen: m.autoFetchGen - 1}); started(cmd) != 0 {
		t.Error("an outdated check fetched mail")
	}
	m.inboxOpen = false
	if _, cmd := m.Update(autoFetchMsg{gen: m.autoFetchGen}); started(cmd) != 0 {
		t.Error("mail was fetched with the inbox closed")
	}
}

// TestAutoFetchFailsQuietly: the user did not ask for it, so being offline
// shows no error and keeps the mail and folders on screen.
func TestAutoFetchFailsQuietly(t *testing.T) {
	m, clock := newAutoFetchModel(t, "INBOX")
	offline := map[string]error{"a": errors.New("offline")}
	m.store.FolderEmails["INBOX"] = []fetcher.Email{{UID: 1, AccountID: "a"}}

	autoFetched(m)
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Errors: offline})
	if m.showErrorNotif {
		t.Error("a failed automatic fetch shows an error")
	}
	if len(m.store.FolderEmails["INBOX"]) != 1 {
		t.Error("a failed automatic fetch lost the known mail")
	}
	incomplete := func() tea.Msg { return tui.FoldersFetchedMsg{Errors: offline} }
	if msg := quietly(incomplete)(); msg != nil {
		t.Errorf("an incomplete folder list was handed on: %#v", msg)
	}

	*clock = clock.Add(time.Hour)
	autoFetched(m)
	m.Update(tui.RequestRefreshMsg{FolderName: "INBOX"}) // queued behind it
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Errors: offline})
	if m.showErrorNotif {
		t.Error("the automatic fetch reported the error, not the refresh behind it")
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Errors: offline})
	if !m.showErrorNotif {
		t.Error("a refresh the user asked for failed without a word")
	}
}

// TestReturningToAFolderFetchesItAgain: a folder opened before used to be
// shown as it was then for the rest of the session.
func TestReturningToAFolderFetchesItAgain(t *testing.T) {
	m, clock := newAutoFetchModel(t, "INBOX")
	open := func(folder string) int {
		m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		for m.folderInbox.GetCurrentFolder() != folder {
			m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		}
		_, cmd := m.Update(tui.SwitchFolderMsg{FolderName: folder})
		n := started(cmd)
		m.Update(tui.FolderEmailsFetchedMsg{FolderName: folder, Emails: []fetcher.Email{{UID: 1}}})
		return n
	}
	if open("Work") != 1 {
		t.Fatal("a folder opened for the first time was not fetched")
	}
	if open("Work") != 0 {
		t.Error("a folder fetched just now was fetched again")
	}
	*clock = clock.Add(folderFreshFor)
	if open("Work") != 1 {
		t.Error("a folder opened again later was not fetched")
	}
}

// A folder whose first fetch failed used to be shown as empty for a minute, and
// longer without automatic fetching.
func TestReturningToAFolderThatCouldNotBeFetched(t *testing.T) {
	m, _ := newAutoFetchModel(t, "INBOX")
	m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	for m.folderInbox.GetCurrentFolder() != "Work" {
		m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	for range 2 {
		_, cmd := m.Update(tui.SwitchFolderMsg{FolderName: "Work"})
		if started(cmd) != 1 {
			t.Fatal("the folder was not fetched")
		}
		m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Work", Errors: map[string]error{"a": errors.New("timeout")}})
	}
}

// What the daemon has just synced needs no fetch from here.
func TestAutoFetchLeavesSyncedFoldersAlone(t *testing.T) {
	m, clock := newAutoFetchModel(t, "INBOX")
	m.config.Accounts = []config.Account{{ID: "a"}}
	fake := newFakeService(true)
	m.service = fake
	expectAutoFetch(t, m, "idle", "INBOX", "folder list")
	*clock = clock.Add(5 * time.Minute)
	daemonSynced(t, m, fake, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX", EmailCount: 1}, mailOf("a", 1, false))
	expectAutoFetch(t, m, "right after the daemon's sync")
}
