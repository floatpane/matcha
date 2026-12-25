package emailactions

import (
	"fmt"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/tui"
)

const (
	actionKindDelete  = "delete"
	actionKindArchive = "archive"
	actionKindMove    = "move"
)

// Dependencies provides the runtime services required by the email action
// manager.
type Dependencies struct {
	Service daemonclient.Service
	Config  *config.Config
}

// FolderInboxView is the subset of *tui.FolderInbox used by the action manager.
type FolderInboxView interface {
	SetEmails(emails []fetcher.Email, accounts []config.Account)
	RemoveEmails(folder string, uids []uint32, accountID string)
	RestoreHits(uids []uint32, accountID string)
	IncrementUnreadCount(folder string)
	DecrementUnreadCount(folder string)
	GetFolders() []string
	GetUnreadCountsCopy() map[string]int
	GetCurrentFolder() string
}

// adjustCachedUnread persists a per-account unread delta in the background.
// It is a variable so tests can observe it without touching the disk.
var adjustCachedUnread = func(accountID, folder string, delta int) {
	go func() {
		_ = config.AdjustCachedUnread(accountID, folder, delta)
	}()
}

// heldTimeout is how long after its server call finished an action keeps
// hiding its emails from fetches that still list them. It is a variable so
// tests can shorten it.
// ponytail: the server may take longer than this to reflect the action;
// the mail then reappears until it does. Raise it if that is ever reported.
var heldTimeout = 2 * time.Minute

// now is time.Now, replaceable in tests.
var now = time.Now

// maxAttempts is how often an action is tried while the mail server cannot be
// reached before its emails come back.
const maxAttempts = 3

// heldAction is an action whose emails fetches must not bring back: from the
// moment it is taken until a fetch shows the server caught up.
type heldAction struct {
	*emailstore.PendingAction
	unread   int       // unread emails it took off the folder's counter
	call     tea.Cmd   // the latest server call
	attempts int       // server calls that did not reach the mail server
	waiting  time.Time // since when it waits to be tried again, zero if it does not
	doneAt   time.Time // zero until the server call has finished
	gone     bool      // a fetch that started after doneAt did not list them
}

// listedIn reports whether emails holds one of the action's.
func (h *heldAction) listedIn(emails []fetcher.Email) bool {
	return slices.ContainsFunc(emails, func(e fetcher.Email) bool {
		return e.AccountID == h.AccountID && slices.Contains(h.UIDs, e.UID)
	})
}

// Manager handles delete, archive, and move actions with an undo grace period.
type Manager struct {
	deps          Dependencies
	store         *emailstore.Store
	folderInbox   FolderInboxView
	pendingAction *emailstore.PendingAction
	held          map[string]*heldAction // by PendingAction.JobID
	ending        bool                   // see Flush
	ActionNotice  string
}

func NewManager(deps Dependencies, store *emailstore.Store, folderInbox FolderInboxView) *Manager {
	return &Manager{
		deps:        deps,
		store:       store,
		folderInbox: folderInbox,
		held:        make(map[string]*heldAction),
	}
}

// hold starts keeping the emails of pa out of fetched folder lists. unread
// is the number of unread emails the action took off the folder's counter.
func (m *Manager) hold(pa *emailstore.PendingAction, unread int) *emailstore.PendingAction {
	m.held[pa.JobID] = &heldAction{PendingAction: pa, unread: unread}
	return pa
}

// ActionDone settles the held action a finished server call belongs to. After
// a success the action keeps hiding its emails until a fetch no longer lists
// them. If the mail server could not be reached it goes on hiding them and
// waits for Retry, up to maxAttempts. Any other failure, and one after Flush,
// puts them back. After a failure it returns the folder to refetch and what to
// tell the user, if anything.
func (m *Manager) ActionDone(msg tui.BatchEmailActionDoneMsg) (refetchFolder, notice string) {
	h, ok := m.held[msg.JobID]
	if !ok {
		return "", ""
	}
	if msg.Err == nil {
		h.doneAt = now()
		return "", ""
	}
	what := "the email"
	if len(h.UIDs) > 1 {
		what = fmt.Sprintf("%d emails", len(h.UIDs))
	}
	if daemonclient.IsUnreachable(msg.Err) && !m.ending {
		h.attempts++
		if h.attempts < maxAttempts {
			h.waiting = now()
			if h.attempts == 1 {
				notice = fmt.Sprintf("The mail server does not answer. Matcha will %s %s when it does (%s to undo)", h.Kind, what, config.Keybinds.Composer.UndoSend)
			}
			return h.FolderName, notice
		}
		what += fmt.Sprintf(" in %d tries", maxAttempts)
	}
	m.restore(h.PendingAction)
	return h.FolderName, fmt.Sprintf("Could not %s %s: %v", h.Kind, what, msg.Err)
}

// Retry runs the actions in folder again that wait for the mail server, now
// that a fetch of it got an answer. Emails that the folder listed before and
// that are missing from the fetch need no other attempt: the last one reached
// the server, and only its answer was lost.
func (m *Manager) Retry(folder string, emails []fetcher.Email, failed map[string]error) tea.Cmd {
	var cmds []tea.Cmd
	for _, h := range m.held {
		if h.waiting.IsZero() || h.FolderName != folder || failed[h.AccountID] != nil {
			continue
		}
		h.waiting = time.Time{}
		if len(h.Emails) > 0 && !h.listedIn(emails) {
			h.doneAt = now()
			continue
		}
		cmds = append(cmds, m.ExecutePendingAction(h.PendingAction))
	}
	return tea.Batch(cmds...)
}

// FilterFetched removes from a complete fetch of folder the emails of held
// actions. started is when the fetch began, zero if that is not known: one
// that began before an action was done may still list its emails, however late
// it lands. Once a newer one no longer lists them the server has caught up,
// and what later ones list is shown. Accounts in failed contributed nothing,
// so their absence proves nothing.
func (m *Manager) FilterFetched(folder string, emails []fetcher.Email, started time.Time, failed map[string]error) []fetcher.Email {
	return m.filter(folder, emails, started, failed)
}

// FilterPage removes the emails of held actions from any other list of
// folder's emails: a page, search results or a cached list. When it was asked
// for is not known, so it is taken to be heldTimeout old.
func (m *Manager) FilterPage(folder string, emails []fetcher.Email) []fetcher.Email {
	return m.filter(folder, emails, now().Add(-heldTimeout), nil)
}

func (m *Manager) filter(folder string, emails []fetcher.Email, started time.Time, failed map[string]error) []fetcher.Email {
	hidden := make(map[string]map[uint32]bool)
	for id, h := range m.held {
		if h.FolderName != folder {
			continue
		}
		if !h.doneAt.IsZero() && started.After(h.doneAt) {
			if now().Sub(h.doneAt) > heldTimeout {
				delete(m.held, id)
				continue
			}
			if failed[h.AccountID] == nil && !h.listedIn(emails) {
				h.gone = true
			}
			if h.gone {
				continue
			}
		}
		if hidden[h.AccountID] == nil {
			hidden[h.AccountID] = make(map[uint32]bool)
		}
		for _, uid := range h.UIDs {
			hidden[h.AccountID][uid] = true
		}
	}
	if len(hidden) == 0 {
		return emails
	}
	return slices.DeleteFunc(slices.Clone(emails), func(e fetcher.Email) bool {
		return hidden[e.AccountID][e.UID]
	})
}

func (m *Manager) PendingAction() *emailstore.PendingAction {
	return m.pendingAction
}

func (m *Manager) IsPending() bool {
	return m.pendingAction != nil
}

func (m *Manager) StartActionGracePeriod(pa *emailstore.PendingAction, notice string) tea.Cmd {
	m.pendingAction = pa
	m.ActionNotice = notice
	delay := time.Duration(m.deps.Config.GetUndoDelaySeconds()) * time.Second
	return tea.Tick(delay, func(t time.Time) tea.Msg {
		return tui.ActionGracePeriodExpiredMsg{JobID: pa.JobID}
	})
}

func (m *Manager) FlushPendingAction() tea.Cmd {
	if m.pendingAction == nil {
		return nil
	}
	pa := m.pendingAction
	m.pendingAction = nil
	m.ActionNotice = ""
	return m.ExecutePendingAction(pa)
}

// Flush returns the server calls of the actions that are not done, for a
// program that is about to end: of the pending one, of those under way and, one
// last time, of those that wait for the mail server. An action whose call fails
// from now on is not tried again.
func (m *Manager) Flush() []tea.Cmd {
	m.ending = true
	m.FlushPendingAction()
	var calls []tea.Cmd
	for _, h := range m.held {
		if !h.waiting.IsZero() {
			h.waiting = time.Time{}
			m.ExecutePendingAction(h.PendingAction)
		}
		if h.doneAt.IsZero() {
			calls = append(calls, h.call)
		}
	}
	return calls
}

// ExecutePendingAction returns the server call of an action. That of a held one
// is made once, however often it is called: one under way is waited for.
func (m *Manager) ExecutePendingAction(pa *emailstore.PendingAction) tea.Cmd {
	var call tea.Cmd
	switch pa.Kind {
	case actionKindDelete:
		call = m.BatchDeleteEmailsCmd(pa.JobID, pa.UIDs, pa.AccountID, pa.FolderName, pa.Mailbox, len(pa.UIDs))
	case actionKindArchive:
		call = m.BatchArchiveEmailsCmd(pa.JobID, pa.UIDs, pa.AccountID, pa.FolderName, pa.Mailbox, len(pa.UIDs))
	case actionKindMove:
		call = m.BatchMoveEmailsCmd(pa.JobID, pa.UIDs, pa.AccountID, pa.FolderName, pa.DestFolder, len(pa.UIDs))
	}
	if h, ok := m.held[pa.JobID]; ok {
		call = sync.OnceValue(call)
		h.call = call
	}
	return call
}

func (m *Manager) RestorePendingAction() {
	if m.pendingAction == nil {
		return
	}
	pa := m.pendingAction
	m.pendingAction = nil
	m.ActionNotice = ""
	m.restore(pa)
}

// RestoreWaiting takes back the action that began to wait for the mail server
// last, and reports whether there was one.
func (m *Manager) RestoreWaiting() bool {
	var last *heldAction
	for _, h := range m.held {
		if !h.waiting.IsZero() && (last == nil || h.waiting.After(last.waiting)) {
			last = h
		}
	}
	if last == nil {
		return false
	}
	m.restore(last.PendingAction)
	return true
}

// restore puts the emails of an action back where take took them from.
func (m *Manager) restore(pa *emailstore.PendingAction) {
	h := m.held[pa.JobID]
	delete(m.held, pa.JobID)

	// Only the action's own emails go back, into the list as it is now: a
	// fetch may have changed the rest of it meanwhile.
	list := slices.Concat(m.store.FolderEmails[pa.FolderName], pa.Emails)
	emailstore.SortNewestFirst(list)

	// The folder's own list is always restored. store.Emails/EmailsByAcct and
	// the visible list mirror the folder currently shown, so they are only
	// rebuilt from it when that folder is on screen: the action may have
	// been handled while another folder was shown, and restoring the mirrors
	// after a folder switch put INBOX's emails under, e.g., Archive.
	stillInFolder := m.shows(pa.FolderName)
	if stillInFolder {
		m.store.SetFolder(pa.FolderName, list)
	} else {
		m.store.FolderEmails[pa.FolderName] = list
	}

	if m.folderInbox != nil {
		if stillInFolder {
			m.folderInbox.RestoreHits(pa.UIDs, pa.AccountID)
			m.folderInbox.SetEmails(list, m.deps.Config.Accounts)
		}
		if h != nil && h.unread > 0 {
			for range h.unread {
				m.folderInbox.IncrementUnreadCount(pa.FolderName)
			}
			adjustCachedUnread(pa.AccountID, pa.FolderName, h.unread)
		}
	}
	emailstore.SaveFolderEmailsAsync(pa.FolderName, list)
}

func (m *Manager) OnGracePeriodExpired(msg tui.ActionGracePeriodExpiredMsg) tea.Cmd {
	if m.pendingAction != nil && m.pendingAction.JobID == msg.JobID {
		pa := m.pendingAction
		m.pendingAction = nil
		m.ActionNotice = ""
		return m.ExecutePendingAction(pa)
	}
	return nil
}

// shows reports whether folderName is the folder on screen, the one
// store.Emails and store.EmailsByAcct mirror once it has loaded.
func (m *Manager) shows(folderName string) bool {
	return m.folderInbox == nil || m.folderInbox.GetCurrentFolder() == folderName
}

// take removes emails from the stores and the screen, and returns the ones the
// folder's list had.
func (m *Manager) take(folderName, accountID string, uids []uint32) []fetcher.Email {
	if m.shows(folderName) {
		for _, uid := range uids {
			m.store.RemoveEmailFromStores(uid, accountID)
		}
	}
	if m.folderInbox != nil {
		m.folderInbox.RemoveEmails(folderName, uids, accountID)
	}
	return m.store.RemoveFolderEmails(folderName, accountID, uids)
}

func (m *Manager) HandleDeleteEmailMsg(msg tui.DeleteEmailMsg, folderName string) (*emailstore.PendingAction, string) {
	unread := m.decrementFolderUnreadForRemoved(folderName, msg.AccountID, []uint32{msg.UID})

	pa := emailstore.NewPendingAction(
		actionKindDelete,
		msg.AccountID,
		folderName,
		"",
		[]uint32{msg.UID},
		msg.Mailbox,
		m.take(folderName, msg.AccountID, []uint32{msg.UID}),
	)
	notice := fmt.Sprintf("Email deleted (%s to undo)", config.Keybinds.Composer.UndoSend)
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleArchiveEmailMsg(msg tui.ArchiveEmailMsg, folderName string) (*emailstore.PendingAction, string) {
	unread := m.decrementFolderUnreadForRemoved(folderName, msg.AccountID, []uint32{msg.UID})

	pa := emailstore.NewPendingAction(
		actionKindArchive,
		msg.AccountID,
		folderName,
		"",
		[]uint32{msg.UID},
		msg.Mailbox,
		m.take(folderName, msg.AccountID, []uint32{msg.UID}),
	)
	notice := fmt.Sprintf("Email archived (%s to undo)", config.Keybinds.Composer.UndoSend)
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleMoveEmailMsg(msg tui.MoveEmailToFolderMsg, folderName string) (*emailstore.PendingAction, string) {
	pa := emailstore.NewPendingAction(
		actionKindMove,
		msg.AccountID,
		folderName,
		msg.DestFolder,
		[]uint32{msg.UID},
		tui.MailboxKind(""),
		m.take(folderName, msg.AccountID, []uint32{msg.UID}),
	)
	notice := fmt.Sprintf("Email moved to %s (%s to undo)", msg.DestFolder, config.Keybinds.Composer.UndoSend)
	return m.hold(pa, 0), notice
}

func (m *Manager) HandleBatchDeleteEmailsMsg(msg tui.BatchDeleteEmailsMsg, folderName string) (*emailstore.PendingAction, string) {
	unread := m.decrementFolderUnreadForRemoved(folderName, msg.AccountID, msg.UIDs)

	pa := emailstore.NewPendingAction(
		actionKindDelete,
		msg.AccountID,
		folderName,
		"",
		msg.UIDs,
		msg.Mailbox,
		m.take(folderName, msg.AccountID, msg.UIDs),
	)
	notice := fmt.Sprintf("%d emails deleted (%s to undo)", len(msg.UIDs), config.Keybinds.Composer.UndoSend)
	if len(msg.UIDs) == 1 {
		notice = fmt.Sprintf("Email deleted (%s to undo)", config.Keybinds.Composer.UndoSend)
	}
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleBatchArchiveEmailsMsg(msg tui.BatchArchiveEmailsMsg, folderName string) (*emailstore.PendingAction, string) {
	unread := m.decrementFolderUnreadForRemoved(folderName, msg.AccountID, msg.UIDs)

	pa := emailstore.NewPendingAction(
		actionKindArchive,
		msg.AccountID,
		folderName,
		"",
		msg.UIDs,
		msg.Mailbox,
		m.take(folderName, msg.AccountID, msg.UIDs),
	)
	notice := fmt.Sprintf("%d emails archived (%s to undo)", len(msg.UIDs), config.Keybinds.Composer.UndoSend)
	if len(msg.UIDs) == 1 {
		notice = fmt.Sprintf("Email archived (%s to undo)", config.Keybinds.Composer.UndoSend)
	}
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleBatchMoveEmailsMsg(msg tui.BatchMoveEmailsMsg, folderName string) (*emailstore.PendingAction, string) {
	pa := emailstore.NewPendingAction(
		actionKindMove,
		msg.AccountID,
		folderName,
		msg.DestFolder,
		msg.UIDs,
		tui.MailboxKind(""),
		m.take(folderName, msg.AccountID, msg.UIDs),
	)
	notice := fmt.Sprintf("%d emails moved to %s (%s to undo)", len(msg.UIDs), msg.DestFolder, config.Keybinds.Composer.UndoSend)
	if len(msg.UIDs) == 1 {
		notice = fmt.Sprintf("Email moved to %s (%s to undo)", msg.DestFolder, config.Keybinds.Composer.UndoSend)
	}
	return m.hold(pa, 0), notice
}

func (m *Manager) BatchDeleteEmailsCmd(jobID string, uids []uint32, accountID, folderName string, mailbox tui.MailboxKind, count int) tea.Cmd {
	// Read the service now, on the UI goroutine: the command runs on another
	// goroutine while UpdateDependencies may replace m.deps.
	svc := m.deps.Service
	return func() tea.Msg {
		if svc == nil {
			return tui.BatchEmailActionDoneMsg{
				JobID:        jobID,
				Count:        count,
				SuccessCount: 0,
				FailureCount: count,
				Action:       actionKindDelete,
				Mailbox:      mailbox,
				Err:          fmt.Errorf("service not initialized"),
			}
		}

		err := svc.DeleteEmails(accountID, folderName, uids)
		successCount, failureCount := count, 0
		if err != nil {
			successCount, failureCount = 0, count
		}

		return tui.BatchEmailActionDoneMsg{
			JobID:        jobID,
			Count:        count,
			SuccessCount: successCount,
			FailureCount: failureCount,
			Action:       actionKindDelete,
			Mailbox:      mailbox,
			Err:          err,
		}
	}
}

func (m *Manager) BatchArchiveEmailsCmd(jobID string, uids []uint32, accountID, folderName string, mailbox tui.MailboxKind, count int) tea.Cmd {
	svc := m.deps.Service // see BatchDeleteEmailsCmd
	return func() tea.Msg {
		if svc == nil {
			return tui.BatchEmailActionDoneMsg{
				JobID:        jobID,
				Count:        count,
				SuccessCount: 0,
				FailureCount: count,
				Action:       actionKindArchive,
				Mailbox:      mailbox,
				Err:          fmt.Errorf("service not initialized"),
			}
		}

		err := svc.ArchiveEmails(accountID, folderName, uids)
		successCount, failureCount := count, 0
		if err != nil {
			successCount, failureCount = 0, count
		}

		return tui.BatchEmailActionDoneMsg{
			JobID:        jobID,
			Count:        count,
			SuccessCount: successCount,
			FailureCount: failureCount,
			Action:       actionKindArchive,
			Mailbox:      mailbox,
			Err:          err,
		}
	}
}

func (m *Manager) BatchMoveEmailsCmd(jobID string, uids []uint32, accountID, sourceFolder, destFolder string, count int) tea.Cmd {
	svc := m.deps.Service // see BatchDeleteEmailsCmd
	return func() tea.Msg {
		if svc == nil {
			return tui.BatchEmailActionDoneMsg{
				JobID:        jobID,
				Count:        count,
				SuccessCount: 0,
				FailureCount: count,
				Action:       actionKindMove,
				Err:          fmt.Errorf("service not initialized"),
			}
		}

		err := svc.MoveEmails(accountID, uids, sourceFolder, destFolder)
		successCount, failureCount := count, 0
		if err != nil {
			successCount, failureCount = 0, count
		}

		return tui.BatchEmailActionDoneMsg{
			JobID:        jobID,
			Count:        count,
			SuccessCount: successCount,
			FailureCount: failureCount,
			Action:       actionKindMove,
			Err:          err,
		}
	}
}

// decrementFolderUnreadForRemoved takes the unread emails among uids off the
// folder's counter and returns how many there were.
func (m *Manager) decrementFolderUnreadForRemoved(folderName, accountID string, uids []uint32) int {
	if m.folderInbox == nil || len(uids) == 0 || m.store == nil {
		return 0
	}

	emails, ok := m.store.FolderEmails[folderName]
	if !ok {
		return 0
	}

	decremented := 0
	for _, uid := range uids {
		for _, e := range emails {
			if e.UID == uid && e.AccountID == accountID {
				if !e.IsRead {
					m.folderInbox.DecrementUnreadCount(folderName)
					decremented++
				}
				break
			}
		}
	}

	// Persist only this account's delta. Saving the folder inbox's merged
	// folder list and summed counts as this account's cache entry inflated the
	// unread counts on the next start (they are summed across accounts).
	if decremented > 0 {
		adjustCachedUnread(accountID, folderName, -decremented)
	}
	return decremented
}

func (m *Manager) SetFolderInbox(folderInbox FolderInboxView) {
	m.folderInbox = folderInbox
}

// UpdateDependencies keeps the last service while there is none: an action
// still in its undo window when the inbox is left runs through it (services
// handle calls made after Close).
func (m *Manager) UpdateDependencies(deps Dependencies) {
	if deps.Service == nil {
		deps.Service = m.deps.Service
	}
	m.deps = deps
}

func (m *Manager) UpdateStore(store *emailstore.Store) {
	m.store = store
}

func (m *Manager) ClearPendingAction() {
	if m.pendingAction != nil {
		delete(m.held, m.pendingAction.JobID)
	}
	m.pendingAction = nil
	m.ActionNotice = ""
}
