package app

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/internal/fetchcmd"
	"github.com/floatpane/matcha/plugin"
	"github.com/floatpane/matcha/tui"
)

// enterInbox starts the app with the accounts a and b and opens the inbox.
func enterInbox(t *testing.T) *Model {
	t.Helper()
	useFetchRecorder(t)
	useSlowService(t, newFakeService(false)) // never the real one
	plugins := plugin.NewManager()
	t.Cleanup(plugins.Close)
	m := NewModel(&config.Config{
		Accounts:          []config.Account{{ID: "a", Email: "a@example.com"}, {ID: "b", Email: "b@example.com"}},
		HasSeenSetupGuide: true,
	}, nil, plugins, false, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(tui.GoToInboxMsg{})
	return m
}

// newUnreadModel shows INBOX, where account a has the emails 1 and 2 unread
// and 3 read, and b has 1 unread. Its server counts 5 in Work.
func newUnreadModel(t *testing.T) *Model {
	t.Helper()
	useFreshHome(t)
	m := enterInbox(t)
	folders := func(inbox, work uint32) []fetcher.Folder {
		return []fetcher.Folder{{Name: "INBOX", Unread: inbox}, {Name: "Work", Unread: work}}
	}
	m.Update(foldersFetched(m, map[string][]fetcher.Folder{"a": folders(2, 0), "b": folders(1, 5)}))
	serverFolderFetch(m, "INBOX", unreadMail("a", 1), unreadMail("a", 2), readMail("a", 3), unreadMail("b", 1))
	requireUnread(t, m, "setup: the sidebar shows", "Inbox 3, Work 5")
	return m
}

func unreadMail(accountID string, uid uint32) fetcher.Email {
	return fetcher.Email{UID: uid, AccountID: accountID, Date: time.Date(2026, 1, int(uid), 0, 0, 0, 0, time.UTC)}
}

func readMail(accountID string, uid uint32) fetcher.Email {
	e := unreadMail(accountID, uid)
	e.IsRead = true
	return e
}

func foldersFetched(m *Model, folders map[string][]fetcher.Folder) tui.FoldersFetchedMsg {
	return tui.FoldersFetchedMsg{FoldersByAccount: folders, MergedFolders: fetchcmd.MergeFolders(m.config.Accounts, folders)}
}

var sidebarRow = regexp.MustCompile(`(Inbox|Archive|Work) +(\d*)`)

// requireUnread checks the folders in the sidebar and the numbers next to them.
func requireUnread(t *testing.T, m *Model, when, want string) {
	t.Helper()
	var rows []string
	for line := range strings.SplitSeq(ansi.Strip(m.folderInbox.View().Content), "\n") {
		if row := sidebarRow.FindStringSubmatch(ansi.Cut(line, 0, 25)); row != nil {
			rows = append(rows, strings.TrimSpace(row[1]+" "+row[2]))
		}
	}
	if got := strings.Join(rows, ", "); got != want {
		t.Fatalf("%s %q, want %q", when, got, want)
	}
}

// openEmail opens an email of INBOX and goes back to the list.
func openEmail(m *Model, accountID string, uid uint32) {
	m.Update(tui.ViewEmailMsg{UID: uid, AccountID: accountID, Folder: "INBOX"})
	m.Update(tui.EmailBodyFetchedMsg{UID: uid, AccountID: accountID, Folder: "INBOX", Body: "text", BodyMIMEType: "text/plain"})
	m.Update(tui.BackToInboxMsg{})
}

// TestEveryAccountHasItsOwnNumbers covers issue #1801: with several accounts,
// the tab of each one showed the numbers of all of them together.
func TestEveryAccountHasItsOwnNumbers(t *testing.T) {
	useFreshHome(t)
	m := enterInbox(t)
	m.Update(foldersFetched(m, map[string][]fetcher.Folder{
		"a": {{Name: "INBOX", Unread: 3}, {Name: "Archive", Unread: 6}},
		"b": {{Name: "INBOX"}, {Name: "Archive", Unread: 100}, {Name: "Work", Unread: 1}},
	}))
	for _, tab := range []struct{ name, want string }{
		{"All Accounts shows", "Inbox 3, Archive 106, Work 1"},
		{"the tab of a shows", "Inbox 3, Archive 6"},
		{"the tab of b shows", "Inbox, Archive 100, Work 1"},
	} {
		requireUnread(t, m, tab.name, tab.want)
		m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	}
}

// TestReadingThenArchiving covers issue #1872: opening an unread email did not
// change the number, and neither did archiving it after that.
func TestReadingThenArchiving(t *testing.T) {
	for name, tc := range map[string]struct{ read, left string }{
		"archive both unread": {"", "Inbox 1, Work 5"},
		"read one":            {"1", "Inbox 1, Work 5"},
		"read both":           {"12", "Inbox 1, Work 5"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newUnreadModel(t)
			for _, uid := range tc.read {
				openEmail(m, "a", uint32(uid-'0'))
			}
			for uid := uint32(1); uid <= 2; uid++ {
				m.Update(tui.ArchiveEmailMsg{UID: uid, AccountID: "a", Folder: "INBOX"})
			}
			requireUnread(t, m, "with only the email of b unread the sidebar shows", tc.left)
		})
	}
}

// TestEachChangeOfAReadStateCountsOnce goes through every way to change it.
func TestEachChangeOfAReadStateCountsOnce(t *testing.T) {
	runPlugin := func(code string) func(*Model) {
		return func(m *Model) {
			if err := m.plugins.LuaState().DoString(`require("matcha").` + code); err != nil {
				panic(err)
			}
			m.pluginFlagCmds()
		}
	}
	for name, tc := range map[string]struct {
		change func(*Model)
		want   string
	}{
		"opening": {func(m *Model) { openEmail(m, "a", 1) }, "Inbox 2, Work 5"},
		"opening in the split preview": {func(m *Model) {
			m.config.EnableSplitPane = true
			m.Update(tui.ViewEmailMsg{UID: 1, AccountID: "a", Folder: "INBOX"})
		}, "Inbox 2, Work 5"},
		"a plugin marks it read":           {runPlugin(`mark_read(1, "a", "INBOX")`), "Inbox 2, Work 5"},
		"a plugin marks a read one unread": {runPlugin(`mark_unread(3, "a", "INBOX")`), "Inbox 4, Work 5"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newUnreadModel(t)
			tc.change(m)
			requireUnread(t, m, "after the change the sidebar shows", tc.want)
			tc.change(m)
			requireUnread(t, m, "after the same change again it shows", tc.want)
			m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			requireUnread(t, m, "the other account shows", "Inbox 1, Work 5")
		})
	}
}

// TestFetchedFolderCorrectsItsNumber: r fetches the folder, and then the number
// is what the list shows. Account a's server counts mail that its list leaves
// out, as it is for another address.
func TestFetchedFolderCorrectsItsNumber(t *testing.T) {
	useFreshHome(t)
	m := enterInbox(t)
	m.Update(foldersFetched(m, map[string][]fetcher.Folder{"a": {{Name: "INBOX", Unread: 40}}, "b": {{Name: "INBOX", Unread: 9}}}))
	requireUnread(t, m, "before the fetch the sidebar shows", "Inbox 49")

	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX", Emails: []fetcher.Email{unreadMail("a", 1)}, Errors: map[string]error{"b": errors.New("offline")}})
	requireUnread(t, m, "with b offline the sidebar shows", "Inbox 10")

	m.Update(tui.DeleteEmailMsg{UID: 1, AccountID: "a", Folder: "INBOX"})
	serverFolderFetch(m, "INBOX", unreadMail("a", 1), unreadMail("a", 4), unreadMail("b", 1))
	requireUnread(t, m, "while the server still lists the removed email the sidebar shows", "Inbox 2")
	typeText(m, "u")
	requireUnread(t, m, "after the undo it shows", "Inbox 3")

	serverFolderFetch(m, "INBOX", readMail("a", 1), readMail("b", 1))
	requireUnread(t, m, "with everything read elsewhere it shows", "Inbox")
}

// TestMovingUnreadMail: it is counted where it goes to, also when that folder
// is fetched before the server has moved it.
func TestMovingUnreadMail(t *testing.T) {
	for name, move := range map[string]tea.Msg{
		"one":   tui.MoveEmailToFolderMsg{UID: 1, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Work"},
		"batch": tui.BatchMoveEmailsMsg{UIDs: []uint32{1, 3}, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Work"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newUnreadModel(t)
			svc := &actionService{}
			m.service = svc
			m.updateSubordinates()

			m.Update(move)
			requireUnread(t, m, "after the move the sidebar shows", "Inbox 2, Work 6")
			serverFolderFetch(m, "Work")
			requireUnread(t, m, "after a fetch without the email it shows", "Inbox 2, Work 1")
			typeText(m, "u")
			requireUnread(t, m, "after the undo it shows", "Inbox 3, Work")

			m.Update(move)
			finishAction(t, m)
			serverFolderFetch(m, "Work", unreadMail("a", 9), readMail("a", 10))
			requireUnread(t, m, "once the server has moved it the sidebar shows", "Inbox 2, Work 1")

			svc.err = errors.New("no such mailbox")
			m.Update(tui.MoveEmailToFolderMsg{UID: 2, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Work"})
			requireUnread(t, m, "after another move it shows", "Inbox 1, Work 2")
			finishAction(t, m)
			requireUnread(t, m, "after the server refused that it shows", "Inbox 2, Work 1")
		})
	}
}

// TestPageAfterARemoval: the list then asks for more mail from one email too
// early and gets one that it already has.
func TestPageAfterARemoval(t *testing.T) {
	m := newUnreadModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 3, AccountID: "a", Folder: "INBOX"})
	m.Update(tui.FolderEmailsAppendedMsg{FolderName: "INBOX", AccountID: "a", Emails: []fetcher.Email{unreadMail("a", 1)}})
	m.Update(tui.MoveEmailToFolderMsg{UID: 1, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Work"})
	requireUnread(t, m, "after moving that email the sidebar shows", "Inbox 2, Work 6")
}

// TestNumbersOfTheServerDoNotUndoNewerOnes: the server is asked for the numbers
// of all folders at once, and its answer can land after an email was read. It
// also counts an email there that the user is removing.
func TestNumbersOfTheServerDoNotUndoNewerOnes(t *testing.T) {
	m := newUnreadModel(t)
	answer := foldersFetched(m, map[string][]fetcher.Folder{"a": {{Name: "INBOX", Unread: 8}, {Name: "Work", Unread: 4}}})
	answer.Asked = time.Now().Add(-time.Second)
	openEmail(m, "a", 1)
	m.Update(answer)
	requireUnread(t, m, "after an old answer the sidebar shows", "Inbox 2, Work 9")

	answer.Asked = time.Now().Add(time.Second)
	m.Update(tui.MoveEmailToFolderMsg{UID: 2, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Work"})
	m.Update(answer)
	requireUnread(t, m, "after a new one it shows", "Inbox 8, Work 10")

	m.service = &actionService{}
	m.updateSubordinates()
	typeText(m, "u")
	m.Update(tui.DeleteEmailMsg{UID: 2, AccountID: "a", Folder: "INBOX"})
	finishAction(t, m)
	answer.Asked = time.Now().Add(time.Second)
	m.Update(answer)
	requireUnread(t, m, "with the email removed before the server was asked it shows", "Inbox 9, Work 9")
}

// TestFoldersWithoutNumbersKeepTheirs: Maildir and POP3 do not say how many
// emails are unread.
func TestFoldersWithoutNumbersKeepTheirs(t *testing.T) {
	for _, protocol := range []string{"maildir", "pop3"} {
		m := newUnreadModel(t)
		m.config.Accounts[0].Protocol = protocol
		answer := foldersFetched(m, map[string][]fetcher.Folder{"a": {{Name: "INBOX"}, {Name: "Work"}}})
		answer.Asked = time.Now().Add(time.Second)
		m.Update(answer)
		requireUnread(t, m, protocol+": the sidebar shows", "Inbox 3, Work 5")
	}
}

// TestNumbersOfAListSyncedMeanwhile: the daemon goes on syncing INBOX while the
// app is closed.
func TestNumbersOfAListSyncedMeanwhile(t *testing.T) {
	newUnreadModel(t)
	backgroundWrites.Wait()
	emailstore.WaitForBackgroundWrites()
	emailstore.SaveFolderEmailsToCache("INBOX", []fetcher.Email{unreadMail("a", 1), unreadMail("a", 2), unreadMail("a", 4), readMail("b", 1)})
	m := enterInbox(t)
	requireUnread(t, m, "after the start the sidebar shows", "Inbox 3, Work 5")
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	requireUnread(t, m, "the tab of a shows", "Inbox 3, Work")
}

// TestUnreadNumbersAfterARestart: every account gets its own numbers back.
func TestUnreadNumbersAfterARestart(t *testing.T) {
	m := newUnreadModel(t)
	openEmail(m, "a", 1)
	m.Update(tui.MoveEmailToFolderMsg{UID: 2, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Work"})
	requireUnread(t, m, "before the restart the sidebar shows", "Inbox 1, Work 6")
	backgroundWrites.Wait()
	emailstore.WaitForBackgroundWrites()

	m = enterInbox(t)
	requireUnread(t, m, "after the restart it shows", "Inbox 1, Work 6")
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	requireUnread(t, m, "the tab of a shows", "Inbox, Work 1")
}
