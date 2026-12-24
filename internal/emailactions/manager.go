package emailactions

import (
	"fmt"
	"slices"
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

// heldAction is an action whose emails fetches must not bring back: from the
// moment it is taken until a fetch shows the server caught up.
type heldAction struct {
	accountID string
	folder    string
	uids      []uint32
	unread    int       // unread emails it took off the folder's counter
	doneAt    time.Time // zero until the server call has finished
}

// Manager handles delete, archive, and move actions with an undo grace period.
type Manager struct {
	deps          Dependencies
	store         *emailstore.Store
	folderInbox   FolderInboxView
	pendingAction *emailstore.PendingAction
	held          map[string]*heldAction // by PendingAction.JobID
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
	m.held[pa.JobID] = &heldAction{accountID: pa.AccountID, folder: pa.FolderName, uids: pa.UIDs, unread: unread}
	return pa
}

// ActionDone settles the held action a finished server call belongs to. A
// failed one is released and the unread counts it took off are put back; the
// returned folder is the one to refetch so its emails come back from the
// server. After a success the action keeps hiding its emails until a fetch
// no longer lists them.
func (m *Manager) ActionDone(msg tui.BatchEmailActionDoneMsg) (refetchFolder string) {
	h, ok := m.held[msg.JobID]
	if !ok {
		return ""
	}
	if msg.Err == nil {
		h.doneAt = now()
		return ""
	}
	delete(m.held, msg.JobID)
	if m.folderInbox != nil && h.unread > 0 {
		for range h.unread {
			m.folderInbox.IncrementUnreadCount(h.folder)
		}
		adjustCachedUnread(h.accountID, h.folder, h.unread)
	}
	return h.folder
}

// FilterFetched removes from a complete fetch of folder the emails of held
// actions, and releases the finished ones the fetch no longer lists, as the
// server has caught up with them. Accounts in failed contributed nothing, so
// their absence proves nothing.
func (m *Manager) FilterFetched(folder string, emails []fetcher.Email, failed map[string]error) []fetcher.Email {
	return m.filter(folder, emails, failed, true)
}

// FilterPage removes from a page of folder the emails of held actions.
func (m *Manager) FilterPage(folder string, emails []fetcher.Email) []fetcher.Email {
	return m.filter(folder, emails, nil, false)
}

func (m *Manager) filter(folder string, emails []fetcher.Email, failed map[string]error, release bool) []fetcher.Email {
	hidden := make(map[string]map[uint32]bool)
	for id, h := range m.held {
		if h.folder != folder {
			continue
		}
		done := !h.doneAt.IsZero()
		if done && now().Sub(h.doneAt) > heldTimeout {
			delete(m.held, id)
			continue
		}
		listed := false
		for _, e := range emails {
			if e.AccountID == h.accountID && slices.Contains(h.uids, e.UID) {
				listed = true
				break
			}
		}
		if !listed && release && done && failed[h.accountID] == nil {
			delete(m.held, id)
			continue
		}
		if hidden[h.accountID] == nil {
			hidden[h.accountID] = make(map[uint32]bool)
		}
		for _, uid := range h.uids {
			hidden[h.accountID][uid] = true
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

func (m *Manager) ExecutePendingAction(pa *emailstore.PendingAction) tea.Cmd {
	switch pa.Kind {
	case actionKindDelete:
		return m.BatchDeleteEmailsCmd(pa.JobID, pa.UIDs, pa.AccountID, pa.FolderName, pa.Mailbox, len(pa.UIDs))
	case actionKindArchive:
		return m.BatchArchiveEmailsCmd(pa.JobID, pa.UIDs, pa.AccountID, pa.FolderName, pa.Mailbox, len(pa.UIDs))
	case actionKindMove:
		return m.BatchMoveEmailsCmd(pa.JobID, pa.UIDs, pa.AccountID, pa.FolderName, pa.DestFolder, len(pa.UIDs))
	}
	return nil
}

func (m *Manager) RestorePendingAction() {
	if m.pendingAction == nil {
		return
	}
	pa := m.pendingAction
	m.pendingAction = nil
	m.ActionNotice = ""
	delete(m.held, pa.JobID)

	// The folder's own list is always restored. store.Emails/EmailsByAcct and
	// the visible list mirror the folder currently shown, so they are only
	// rebuilt from it when that folder is on screen: the action may have
	// been handled while another folder was shown, and restoring the mirrors
	// after a folder switch put INBOX's emails under, e.g., Archive.
	stillInFolder := m.shows(pa.FolderName)
	if stillInFolder {
		m.store.SetFolder(pa.FolderName, pa.FolderSnap)
	} else {
		m.store.FolderEmails[pa.FolderName] = pa.FolderSnap
	}

	if m.folderInbox != nil {
		if stillInFolder {
			m.folderInbox.SetEmails(pa.FolderSnap, m.deps.Config.Accounts)
		}
		restored := 0
		for _, uid := range pa.UIDs {
			for _, e := range pa.FolderSnap {
				if e.UID == uid && e.AccountID == pa.AccountID {
					if !e.IsRead {
						m.folderInbox.IncrementUnreadCount(pa.FolderName)
						restored++
					}
					break
				}
			}
		}
		if restored > 0 {
			adjustCachedUnread(pa.AccountID, pa.FolderName, restored)
		}
	}
	emailstore.SaveFolderEmailsAsync(pa.FolderName, pa.FolderSnap)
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

func (m *Manager) HandleDeleteEmailMsg(msg tui.DeleteEmailMsg, folderName string) (*emailstore.PendingAction, string) {
	folderSnap := m.store.CloneFolder(folderName)

	unread := m.decrementFolderUnread(folderName, msg.AccountID, []uint32{msg.UID})
	if m.shows(folderName) {
		m.store.RemoveEmailFromStores(msg.UID, msg.AccountID)
	}
	m.store.RemoveFolderEmail(folderName, msg.UID, msg.AccountID)

	pa := emailstore.NewPendingAction(
		actionKindDelete,
		msg.AccountID,
		folderName,
		"",
		[]uint32{msg.UID},
		msg.Mailbox,
		folderSnap,
	)
	notice := fmt.Sprintf("Email deleted (%s to undo)", config.Keybinds.Composer.UndoSend)
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleArchiveEmailMsg(msg tui.ArchiveEmailMsg, folderName string) (*emailstore.PendingAction, string) {
	folderSnap := m.store.CloneFolder(folderName)

	unread := m.decrementFolderUnread(folderName, msg.AccountID, []uint32{msg.UID})
	if m.shows(folderName) {
		m.store.RemoveEmailFromStores(msg.UID, msg.AccountID)
	}
	m.store.RemoveFolderEmail(folderName, msg.UID, msg.AccountID)

	pa := emailstore.NewPendingAction(
		actionKindArchive,
		msg.AccountID,
		folderName,
		"",
		[]uint32{msg.UID},
		msg.Mailbox,
		folderSnap,
	)
	notice := fmt.Sprintf("Email archived (%s to undo)", config.Keybinds.Composer.UndoSend)
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleMoveEmailMsg(msg tui.MoveEmailToFolderMsg, folderName string) (*emailstore.PendingAction, string) {
	folderSnap := m.store.CloneFolder(folderName)

	if m.shows(folderName) {
		m.store.RemoveEmailFromStores(msg.UID, msg.AccountID)
	}
	m.store.RemoveFolderEmail(folderName, msg.UID, msg.AccountID)

	pa := emailstore.NewPendingAction(
		actionKindMove,
		msg.AccountID,
		folderName,
		msg.DestFolder,
		[]uint32{msg.UID},
		tui.MailboxKind(""),
		folderSnap,
	)
	notice := fmt.Sprintf("Email moved to %s (%s to undo)", msg.DestFolder, config.Keybinds.Composer.UndoSend)
	return m.hold(pa, 0), notice
}

func (m *Manager) HandleBatchDeleteEmailsMsg(msg tui.BatchDeleteEmailsMsg, folderName string) (*emailstore.PendingAction, string) {
	folderSnap := m.store.CloneFolder(folderName)

	unread := m.decrementFolderUnread(folderName, msg.AccountID, msg.UIDs)
	if m.shows(folderName) {
		for _, uid := range msg.UIDs {
			m.store.RemoveEmailFromStores(uid, msg.AccountID)
		}
	}
	m.store.RemoveFolderEmails(folderName, msg.AccountID, msg.UIDs)

	pa := emailstore.NewPendingAction(
		actionKindDelete,
		msg.AccountID,
		folderName,
		"",
		msg.UIDs,
		msg.Mailbox,
		folderSnap,
	)
	notice := fmt.Sprintf("%d emails deleted (%s to undo)", len(msg.UIDs), config.Keybinds.Composer.UndoSend)
	if len(msg.UIDs) == 1 {
		notice = fmt.Sprintf("Email deleted (%s to undo)", config.Keybinds.Composer.UndoSend)
	}
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleBatchArchiveEmailsMsg(msg tui.BatchArchiveEmailsMsg, folderName string) (*emailstore.PendingAction, string) {
	folderSnap := m.store.CloneFolder(folderName)

	unread := m.decrementFolderUnread(folderName, msg.AccountID, msg.UIDs)
	if m.shows(folderName) {
		for _, uid := range msg.UIDs {
			m.store.RemoveEmailFromStores(uid, msg.AccountID)
		}
	}
	m.store.RemoveFolderEmails(folderName, msg.AccountID, msg.UIDs)

	pa := emailstore.NewPendingAction(
		actionKindArchive,
		msg.AccountID,
		folderName,
		"",
		msg.UIDs,
		msg.Mailbox,
		folderSnap,
	)
	notice := fmt.Sprintf("%d emails archived (%s to undo)", len(msg.UIDs), config.Keybinds.Composer.UndoSend)
	if len(msg.UIDs) == 1 {
		notice = fmt.Sprintf("Email archived (%s to undo)", config.Keybinds.Composer.UndoSend)
	}
	return m.hold(pa, unread), notice
}

func (m *Manager) HandleBatchMoveEmailsMsg(msg tui.BatchMoveEmailsMsg, folderName string) (*emailstore.PendingAction, string) {
	folderSnap := m.store.CloneFolder(folderName)

	if m.shows(folderName) {
		for _, uid := range msg.UIDs {
			m.store.RemoveEmailFromStores(uid, msg.AccountID)
		}
	}
	m.store.RemoveFolderEmails(folderName, msg.AccountID, msg.UIDs)

	pa := emailstore.NewPendingAction(
		actionKindMove,
		msg.AccountID,
		folderName,
		msg.DestFolder,
		msg.UIDs,
		tui.MailboxKind(""),
		folderSnap,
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

// MarkEmailAsRead updates the folder count before the store loses the
// message's unread flag. A repeated open then leaves the count alone.
func (m *Manager) MarkEmailAsRead(folderName, accountID string, uid uint32) {
	m.decrementFolderUnread(folderName, accountID, []uint32{uid})
	m.store.MarkEmailAsReadInStores(uid, accountID, folderName)
}

// decrementFolderUnread takes the unread emails among uids off the
// folder's counter and returns how many there were.
func (m *Manager) decrementFolderUnread(folderName, accountID string, uids []uint32) int {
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

func (m *Manager) UpdateDependencies(deps Dependencies) {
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
