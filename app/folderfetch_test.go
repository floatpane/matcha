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

// fetchStartedMsg is what a recorded fetch reports when it runs.
type fetchStartedMsg struct{ folder string }

// useFetchRecorder replaces the folder fetch with one that only reports that
// it ran.
func useFetchRecorder(t *testing.T) {
	t.Helper()
	previous := fetchFolderEmails
	fetchFolderEmails = func(_ *config.Config, folder string) tea.Cmd {
		return func() tea.Msg { return fetchStartedMsg{folder} }
	}
	t.Cleanup(func() { fetchFolderEmails = previous })
}

// started runs cmds and counts the folder fetches among what they do, so a
// fetch only counts when the command that starts it is handed back.
func started(cmds ...tea.Cmd) int {
	n := 0
	for _, cmd := range cmds {
		for _, msg := range runBatch(cmd) {
			if _, ok := msg.(fetchStartedMsg); ok {
				n++
			}
		}
	}
	return n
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
	useFetchRecorder(t)
	m := newFetchTestModel(t)

	newMail := daemonEvent(t, daemonrpc.EventNewMail, daemonrpc.NewMailEvent{AccountID: "a", Folder: "INBOX"})
	if n := started(m.handleDaemonEvent(newMail)...); n != 0 {
		t.Fatalf("new mail started %d fetches, want none: the sync that follows fetches", n)
	}
}

func TestSyncCompleteWhileFetchingQueuesOneFollowUp(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})

	n := started(m.handleDaemonEvent(sync)...)
	n += started(m.handleDaemonEvent(sync)...)
	n += started(m.handleDaemonEvent(sync)...)
	if n != 1 {
		t.Fatalf("%d fetches of INBOX ran at once, want 1", n)
	}

	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"}); started(cmd) != 1 {
		t.Fatal("the first result did not start exactly 1 follow-up")
	}
	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"}); started(cmd) != 0 {
		t.Fatal("the follow-up's result started another fetch")
	}
	if n := started(m.handleDaemonEvent(sync)...); n != 1 {
		t.Fatalf("%d fetches after the folder went idle, want a new one", n)
	}
}

func TestFetchResultStartsFollowUpWithoutFolderScreen(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})
	if n := started(m.handleDaemonEvent(sync)...) + started(m.handleDaemonEvent(sync)...); n != 1 {
		t.Fatalf("%d fetches at once, want 1", n)
	}

	m.folderInbox = nil
	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"}); started(cmd) != 1 {
		t.Fatal("the queued follow-up did not start without a folder screen")
	}
}

func TestFetchResultForAnotherFolderStartsItsFollowUp(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})
	started(m.handleDaemonEvent(sync)...)
	started(m.handleDaemonEvent(sync)...)

	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Errors: map[string]error{"a": nil}}); started(cmd) != 1 {
		t.Fatal("the queued follow-up did not start")
	}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Archive"}, nil)
	started(m.fetchFolder("Archive"))
	started(m.fetchFolder("Archive"))
	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "Archive"}); started(cmd) != 1 {
		t.Fatal("a result for a folder not on screen did not start its follow-up")
	}
}

func TestStaleFetchDoesNotBlockNewOnes(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	m := newFetchTestModel(t)
	sync := daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"})

	started(m.handleDaemonEvent(sync)...)
	m.fetchStarted["INBOX"] = time.Now().Add(-fetchStaleAfter - time.Second)
	if n := started(m.handleDaemonEvent(sync)...); n != 1 {
		t.Fatalf("%d fetches with the first one hung past the limit, want a new one", n)
	}
}

func TestQueuedRefreshKeepsIndicatorUntilFollowUpReturns(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	m := newFetchTestModel(t)
	started(m.handleDaemonEvent(daemonEvent(t, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{AccountID: "a", Folder: "INBOX"}))...)

	if _, cmd := m.Update(tui.RequestRefreshMsg{FolderName: "INBOX"}); started(cmd) != 0 {
		t.Fatal("the refresh ran next to the running fetch instead of queueing")
	}
	if _, cmd := m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"}); started(cmd) != 1 {
		t.Fatal("the refresh did not run after the first fetch returned")
	}
	if !refreshing(m) {
		t.Fatal("refresh indicator ended while the queued refresh was still to return")
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if refreshing(m) {
		t.Fatal("refresh indicator still on after the last fetch returned")
	}
}
