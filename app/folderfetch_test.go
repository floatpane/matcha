package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/tui"
)

// useFetchRecorder replaces the folder fetch with one that records the folders
// it was asked for and does nothing else.
func useFetchRecorder(t *testing.T) *[]string {
	t.Helper()
	var fetched []string
	previous := fetchFolderEmails
	fetchFolderEmails = func(_ *config.Config, folder string) tea.Cmd {
		fetched = append(fetched, folder)
		return func() tea.Msg { return nil }
	}
	t.Cleanup(func() { fetchFolderEmails = previous })
	return &fetched
}

func newFetchTestModel(t *testing.T) *Model {
	t.Helper()
	m := newTestModel(t)
	m.config = &config.Config{}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX"}, nil)
	m.current = m.folderInbox
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

func refreshing(m *Model) bool {
	return strings.Contains(ansi.Strip(m.View().Content), "Refreshing")
}

func daemonEvent(t *testing.T, typ string, data any) *daemonrpc.Event {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return &daemonrpc.Event{Type: typ, Data: raw}
}

func TestDaemonNewMailDoesNotFetchTheShownFolder(t *testing.T) {
	useFreshHome(t)
	fetched := useFetchRecorder(t)
	m := newFetchTestModel(t)

	m.handleDaemonEvent(daemonEvent(t, daemonrpc.EventNewMail, daemonrpc.NewMailEvent{AccountID: "a", Folder: "INBOX"}))
	if len(*fetched) != 0 {
		t.Fatalf("new mail started %d fetches (%v), want none: the sync that follows fetches", len(*fetched), *fetched)
	}
}

func TestSyncCompleteWhileFetchingQueuesOneFollowUp(t *testing.T) {
	useFreshHome(t)
	fetched := useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})

	m.handleDaemonEvent(sync)
	m.handleDaemonEvent(sync)
	m.handleDaemonEvent(sync)
	if len(*fetched) != 1 {
		t.Fatalf("%d fetches of INBOX ran at once, want 1", len(*fetched))
	}

	_, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	runBatch(cmd)
	if len(*fetched) != 2 {
		t.Fatalf("%d fetches after the first result, want exactly 1 follow-up (2 in all)", len(*fetched))
	}

	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if len(*fetched) != 2 {
		t.Fatalf("%d fetches after the follow-up result, want no more than 2", len(*fetched))
	}

	m.handleDaemonEvent(sync)
	if len(*fetched) != 3 {
		t.Fatalf("%d fetches after the folder went idle, want a new one (3 in all)", len(*fetched))
	}
}

func TestFetchResultStartsFollowUpWithoutFolderScreen(t *testing.T) {
	useFreshHome(t)
	fetched := useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})
	m.handleDaemonEvent(sync)
	m.handleDaemonEvent(sync)
	if len(*fetched) != 1 {
		t.Fatalf("%d fetches at once, want 1", len(*fetched))
	}

	m.folderInbox = nil
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if len(*fetched) != 2 {
		t.Fatalf("%d fetches, want the queued follow-up to start even without a folder screen (2)", len(*fetched))
	}
}

func TestStaleFetchDoesNotBlockNewOnes(t *testing.T) {
	useFreshHome(t)
	fetched := useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})

	m.handleDaemonEvent(sync)
	m.fetchStarted["INBOX"] = time.Now().Add(-fetchStaleAfter - time.Second)
	m.handleDaemonEvent(sync)
	if len(*fetched) != 2 {
		t.Fatalf("%d fetches with the first one hung past the limit, want a new one (2)", len(*fetched))
	}
}

func TestQueuedRefreshKeepsIndicatorUntilFollowUpReturns(t *testing.T) {
	useFreshHome(t)
	fetched := useFetchRecorder(t)
	m := newFetchTestModel(t)
	m.handleDaemonEvent(daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"}))

	m.Update(tui.RequestRefreshMsg{FolderName: "INBOX"})
	if len(*fetched) != 1 {
		t.Fatalf("%d fetches, want the refresh queued behind the running one (1)", len(*fetched))
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if len(*fetched) != 2 {
		t.Fatalf("%d fetches, want the refresh to run after the first returns (2)", len(*fetched))
	}
	if !refreshing(m) {
		t.Fatal("refresh indicator ended while the queued refresh was still to return")
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if refreshing(m) {
		t.Fatal("refresh indicator still on after the last fetch returned")
	}
}
