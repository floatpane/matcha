package app

import (
	"slices"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// actionService records the folder each delete, archive and move was sent to
// and fails them with err when set.
type actionService struct {
	daemonclient.Service
	mu    sync.Mutex
	calls []string
	err   error
}

func (s *actionService) record(call string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
}

func (s *actionService) DeleteEmails(account, folder string, uids []uint32) error {
	s.record("delete " + account + "/" + folder)
	return s.err
}

func (s *actionService) ArchiveEmails(account, folder string, uids []uint32) error {
	s.record("archive " + account + "/" + folder)
	return s.err
}

func (s *actionService) MoveEmails(account string, uids []uint32, src, dst string) error {
	s.record("move " + account + " " + src + "->" + dst)
	return s.err
}

func (s *actionService) Close() error { return nil }

// newTrashShownModel is a model whose list shows Trash while INBOX also holds
// an email with the same UID, as when the user tabbed over to Trash after
// pressing a key in INBOX.
func newTrashShownModel(t *testing.T) (*Model, *actionService) {
	t.Helper()
	useFreshHome(t)
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	m := newTestModel(t)
	m.config = &config.Config{Accounts: accounts}
	svc := &actionService{}
	m.service = svc
	// Read mail: an unread one would also update the unread cache on a goroutine
	// that the test cannot wait for before its home directory goes.
	inbox := []fetcher.Email{{UID: 5, AccountID: "a", Subject: "inbox mail", IsRead: true}}
	trash := []fetcher.Email{{UID: 5, AccountID: "a", Subject: "trash mail", IsRead: true}, {UID: 6, AccountID: "a", Subject: "more trash", IsRead: true}}
	m.store.FolderEmails["INBOX"] = inbox
	m.store.FolderEmails["Trash"] = trash
	m.store.Emails = slices.Clone(trash)
	m.store.EmailsByAcct["a"] = slices.Clone(trash)
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Trash"}, accounts)
	m.folderInbox.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if got := m.folderInbox.GetCurrentFolder(); got != "Trash" {
		t.Fatalf("the list shows %q, want Trash", got)
	}
	m.folderInbox.SetEmails(trash, accounts)
	m.current = m.folderInbox
	m.updateSubordinates()
	return m, svc
}

// expireAction ends the grace period of the pending action and runs the
// service call it releases.
func expireAction(t *testing.T, m *Model) {
	t.Helper()
	pa := m.actionManager.PendingAction()
	if pa == nil {
		t.Fatal("the action was not held for its grace period")
	}
	_, cmd := m.Update(tui.ActionGracePeriodExpiredMsg{JobID: pa.JobID})
	if cmd == nil {
		t.Fatal("the expired grace period released no action")
	}
	cmd()
}

func requireUntouchedTrash(t *testing.T, m *Model) {
	t.Helper()
	if n := inboxEmailCount(m.folderInbox); n != 2 {
		t.Fatalf("the list of Trash holds %d emails, want both of its own", n)
	}
	if len(m.store.Emails) != 2 || len(m.store.EmailsByAcct["a"]) != 2 {
		t.Fatalf("the stores mirroring Trash lost emails: %d and %d left", len(m.store.Emails), len(m.store.EmailsByAcct["a"]))
	}
	if n := len(m.store.FolderEmails["Trash"]); n != 2 {
		t.Fatalf("Trash lost emails: %d left", n)
	}
}

func TestActionsRunInTheFolderTheyWereIssuedIn(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.Msg
		want string
	}{
		{"delete", tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "INBOX"}, "delete a/INBOX"},
		{"archive", tui.ArchiveEmailMsg{UID: 5, AccountID: "a", Folder: "INBOX"}, "archive a/INBOX"},
		{"batch delete", tui.BatchDeleteEmailsMsg{UIDs: []uint32{5}, AccountID: "a", Folder: "INBOX"}, "delete a/INBOX"},
		{"batch archive", tui.BatchArchiveEmailsMsg{UIDs: []uint32{5}, AccountID: "a", Folder: "INBOX"}, "archive a/INBOX"},
		{"move", tui.MoveEmailToFolderMsg{UID: 5, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Archive"}, "move a INBOX->Archive"},
		{"batch move", tui.BatchMoveEmailsMsg{UIDs: []uint32{5}, AccountID: "a", SourceFolder: "INBOX", DestFolder: "Archive"}, "move a INBOX->Archive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, svc := newTrashShownModel(t)
			m.Update(tt.msg)
			pa := m.actionManager.PendingAction()
			if pa == nil {
				t.Fatal("the action was not held for its grace period")
			}
			if pa.FolderName != "INBOX" {
				t.Fatalf("the action is held on folder %q, want INBOX", pa.FolderName)
			}
			requireUntouchedTrash(t, m)
			expireAction(t, m)
			if !slices.Equal(svc.calls, []string{tt.want}) {
				t.Fatalf("service calls = %v, want [%s]", svc.calls, tt.want)
			}
			requireUntouchedTrash(t, m)
		})
	}
}

func TestActionInTheShownFolderRemovesItsRow(t *testing.T) {
	m, svc := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "Trash"})
	if n := inboxEmailCount(m.folderInbox); n != 1 {
		t.Fatalf("the list holds %d emails after deleting one, want 1", n)
	}
	if len(m.store.Emails) != 1 || len(m.store.FolderEmails["Trash"]) != 1 {
		t.Fatalf("the stores hold %d and %d emails after deleting one, want 1", len(m.store.Emails), len(m.store.FolderEmails["Trash"]))
	}
	expireAction(t, m)
	if !slices.Equal(svc.calls, []string{"delete a/Trash"}) {
		t.Fatalf("service calls = %v, want [delete a/Trash]", svc.calls)
	}
}

func TestStaleViewEmailIsIgnored(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.config.EnableSplitPane = true
	before := m.current
	stale := fetcher.Email{UID: 5, AccountID: "a", Subject: "inbox mail"}
	_, cmd := m.Update(tui.ViewEmailMsg{UID: 5, AccountID: "a", Folder: "INBOX", Email: &stale})
	if cmd != nil {
		t.Fatalf("a message from another folder's list issued %d messages", len(runBatch(cmd)))
	}
	if m.current != before || m.folderInbox.HasSplitPreview() {
		t.Fatal("a message from another folder's list opened an email")
	}
	if len(m.store.Emails) != 2 {
		t.Fatalf("the store holds %d emails, want the 2 of Trash", len(m.store.Emails))
	}
}

func TestViewEmailInTheShownFolderPreviewsIt(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.config.EnableSplitPane = true
	_, cmd := m.Update(tui.ViewEmailMsg{UID: 6, AccountID: "a", Folder: "Trash"})
	var preview *tui.UpdatePreviewMsg
	for _, msg := range runBatch(cmd) {
		if p, ok := msg.(tui.UpdatePreviewMsg); ok {
			preview = &p
		}
	}
	if preview == nil || preview.Folder != "Trash" || preview.UID != 6 {
		t.Fatalf("preview request = %+v, want UID 6 of Trash", preview)
	}
}

func TestPreviewRequestFetchesFromItsFolder(t *testing.T) {
	m, _ := newTrashShownModel(t)
	body := config.CachedEmailBody{UID: 777, AccountID: "a", Body: "from inbox"}
	if err := config.SaveEmailBody("INBOX", body, m.config.GetBodyCacheThreshold()); err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(tui.UpdatePreviewMsg{UID: 777, AccountID: "a", Folder: "INBOX"})
	msgs := runBatch(cmd)
	if len(msgs) != 1 {
		t.Fatalf("preview request issued %v, want the cached INBOX body", msgs)
	}
	if got, ok := msgs[0].(tui.PreviewBodyFetchedMsg); !ok || got.Folder != "INBOX" || got.Body != "from inbox" {
		t.Fatalf("preview request issued %+v, want the cached INBOX body", msgs[0])
	}
}

// TestUndoInTheActionsFolderRestoresItsOwnEmails: an action handled while
// another folder was shown, then undone back in its own folder, must leave
// the stores mirroring that folder, not the one shown when it was handled.
func TestUndoInTheActionsFolderRestoresItsOwnEmails(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "INBOX"})
	m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if got := m.folderInbox.GetCurrentFolder(); got != "INBOX" {
		t.Fatalf("the list shows %q, want INBOX", got)
	}
	m.fetchCurrentFolderEmails("INBOX")
	m.actionManager.RestorePendingAction()

	if len(m.store.Emails) != 1 || m.store.Emails[0].Subject != "inbox mail" {
		t.Fatalf("after undo in INBOX the store holds %+v, want INBOX's one email", m.store.Emails)
	}
	if got := m.store.GetEmailByUIDAndAccount(5, "a"); got == nil || got.Subject != "inbox mail" {
		t.Fatalf("UID 5 resolves to %+v, want INBOX's email", got)
	}
	if n := inboxEmailCount(m.folderInbox); n != 1 {
		t.Fatalf("after undo the list holds %d emails, want INBOX's one", n)
	}
}

// TestActionsAfterOpeningTheInboxWithARunningService: the service can start
// before the inbox opens (a send from the menu), and the inbox opened then
// must still reach the action manager.
func TestActionsAfterOpeningTheInboxWithARunningService(t *testing.T) {
	useFreshHome(t)
	m := newTestModel(t)
	m.config = &config.Config{Accounts: []config.Account{{ID: "a", Email: "me@example.com"}}}
	m.service = &actionService{}
	m.updateSubordinates() // what starting the service from the menu does
	m.Update(tui.GoToInboxMsg{})

	inbox := []fetcher.Email{{UID: 5, AccountID: "a", Subject: "read", IsRead: true}}
	m.store.SetFolder("INBOX", inbox)
	m.folderInbox.SetEmails(inbox, m.config.Accounts)
	m.Update(tui.DeleteEmailMsg{UID: 5, AccountID: "a", Folder: "INBOX"})
	if n := inboxEmailCount(m.folderInbox); n != 0 || len(m.store.Emails) != 0 {
		t.Fatalf("after the delete the list holds %d and the store %d emails, want none", n, len(m.store.Emails))
	}
}

// blockBodyCache makes the body cache lookup wait until the returned release
// function is called, as a slow disk would. It reports each lookup on the
// returned channel.
func blockBodyCache(t *testing.T, body *config.CachedEmailBody) (<-chan struct{}, func()) {
	t.Helper()
	entered := make(chan struct{}, 4)
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	previous := cachedEmailBody
	cachedEmailBody = func(string, uint32, string, int) *config.CachedEmailBody {
		entered <- struct{}{}
		<-gate
		return body
	}
	t.Cleanup(func() {
		release()
		cachedEmailBody = previous
	})
	return entered, release
}

// updateReturnsWhileCacheBlocked runs Update and fails if it does not return
// while the body cache lookup is still blocked.
func updateReturnsWhileCacheBlocked(t *testing.T, m *Model, msg tea.Msg) tea.Cmd {
	t.Helper()
	done := make(chan tea.Cmd, 1)
	go func() {
		_, cmd := m.Update(msg)
		done <- cmd
	}()
	select {
	case cmd := <-done:
		return cmd
	case <-time.After(2 * time.Second):
		t.Fatal("Update waited for the body cache instead of leaving the lookup to a command")
		return nil
	}
}

func TestPreviewDoesNotLoadTheBodyCacheInUpdate(t *testing.T) {
	m, _ := newTrashShownModel(t)
	body := &config.CachedEmailBody{UID: 6, AccountID: "a", Body: "cached", BodyMIMEType: "text/plain"}
	_, release := blockBodyCache(t, body)

	cmd := updateReturnsWhileCacheBlocked(t, m, tui.UpdatePreviewMsg{UID: 6, AccountID: "a", Folder: "Trash"})
	release()
	msgs := runBatch(cmd)
	if len(msgs) != 1 {
		t.Fatalf("preview request issued %v, want the cached body", msgs)
	}
	got, ok := msgs[0].(tui.PreviewBodyFetchedMsg)
	if !ok || got.UID != 6 || got.AccountID != "a" || got.Folder != "Trash" || got.Body != "cached" || got.BodyMIMEType != "text/plain" || got.Err != nil {
		t.Fatalf("preview request issued %+v, want the cached Trash body of UID 6", msgs[0])
	}
}

func TestViewEmailDoesNotLoadTheBodyCacheInUpdate(t *testing.T) {
	m, _ := newTrashShownModel(t)
	body := &config.CachedEmailBody{UID: 6, AccountID: "a", Body: "cached", BodyMIMEType: "text/plain"}
	_, release := blockBodyCache(t, body)

	cmd := updateReturnsWhileCacheBlocked(t, m, tui.ViewEmailMsg{UID: 6, AccountID: "a", Folder: "Trash", Mailbox: tui.MailboxInbox})
	release()
	for _, msg := range runBatch(cmd) {
		if got, ok := msg.(tui.EmailBodyFetchedMsg); ok {
			if got.UID != 6 || got.AccountID != "a" || got.Folder != "Trash" || got.Mailbox != tui.MailboxInbox || got.Body != "cached" || got.BodyMIMEType != "text/plain" || got.Err != nil {
				t.Fatalf("view request issued %+v, want the cached Trash body of UID 6", got)
			}
			return
		}
	}
	t.Fatal("view request never issued the cached body")
}

// TestQuickFolderSwitchesListOnlyTheLastFolder: a folder that was only passed
// on the way must not have its emails listed under the next one, where a key
// would act on another email with the same UID.
func TestQuickFolderSwitchesListOnlyTheLastFolder(t *testing.T) {
	useFreshHome(t)
	useFetchRecorder(t)
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	m := newTestModel(t)
	m.config = &config.Config{Accounts: accounts}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Bills", "Contracts"}, accounts)
	m.current = m.folderInbox
	m.updateSubordinates()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.store.FolderEmails["Bills"] = []fetcher.Email{{UID: 7, AccountID: "a", Subject: "a bill", IsRead: true}}

	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	_, toBills := m.Update(tab)
	_, toContracts := m.Update(tab) // Contracts has no emails yet: it is still loading
	for _, cmd := range []tea.Cmd{toContracts, toBills} {
		for _, msg := range runBatch(cmd) {
			m.Update(msg)
		}
	}
	if got := m.folderInbox.GetCurrentFolder(); got != "Contracts" {
		t.Fatalf("showing %q, want Contracts", got)
	}
	if e := m.folderInbox.GetInbox().GetSelectedEmail(); e != nil {
		t.Fatalf("%q of Bills is listed under Contracts", e.Subject)
	}
}

// TestFolderListWithoutTheOpenFolder: when the open folder is missing from a
// new list, because it was removed or its account could not be reached, the
// app used to take the listed emails for the first folder's.
func TestFolderListWithoutTheOpenFolder(t *testing.T) {
	m, _ := newTrashShownModel(t)
	m.Update(tui.FoldersFetchedMsg{
		MergedFolders:    []fetcher.Folder{{Name: "INBOX"}, {Name: "Work"}},
		FoldersByAccount: map[string][]fetcher.Folder{"a": {{Name: "INBOX"}, {Name: "Work"}}},
	})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	var deletedIn []string
	for _, msg := range runBatch(cmd) {
		if del, ok := msg.(tui.DeleteEmailMsg); ok {
			deletedIn = append(deletedIn, del.Folder)
		}
	}
	if !slices.Equal(deletedIn, []string{"Trash"}) {
		t.Fatalf("delete on an email of Trash acts on %q", deletedIn)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if got := m.folderInbox.GetCurrentFolder(); got != "INBOX" {
		t.Errorf("the next folder key opens %q, want the first folder", got)
	}
}

func TestCachedBodyIsNotSavedAgain(t *testing.T) {
	m, _ := newTrashShownModel(t)
	_, release := blockBodyCache(t, &config.CachedEmailBody{UID: 6, AccountID: "a", Body: "cached", BodyMIMEType: "text/plain"})
	release()

	shown := 0
	for _, open := range []tea.Msg{
		tui.UpdatePreviewMsg{UID: 6, AccountID: "a", Folder: "Trash"},
		tui.ViewEmailMsg{UID: 6, AccountID: "a", Folder: "Trash"},
	} {
		_, cmd := m.Update(open)
		for _, msg := range runBatch(cmd) {
			switch msg.(type) {
			case tui.PreviewBodyFetchedMsg, tui.EmailBodyFetchedMsg:
				m.Update(msg)
				shown++
			}
		}
	}
	if shown != 2 {
		t.Fatalf("%d of 2 cached bodies were shown", shown)
	}
	backgroundWrites.Wait()
	// The lookup above is a stub: only a save puts the body on the disk.
	if config.GetCachedEmailBody("Trash", 6, "a", 1<<20) != nil {
		t.Error("a body from the cache was written to it again")
	}
}
