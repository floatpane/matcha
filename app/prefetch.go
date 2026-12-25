package app

import (
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/loglevel"
	"github.com/floatpane/matcha/tui"
)

// prefetchLimit is how many of a folder's newest unread emails are downloaded
// before they are opened.
const prefetchLimit = 10

type prefetchState struct {
	folder  string              // the open folder after it was fetched, or "" when there is nothing to do
	failed  map[string]error    // the accounts for which that fetch failed
	running bool                // while an email is on its way
	tried   map[prefetchID]bool // in this session
}

// prefetchID names an email: a UID is only unique within an account's folder.
type prefetchID struct {
	uid               uint32
	accountID, folder string
}

// prefetchedMsg is the result for one email. The body is empty if it was cached
// already or is only downloaded when the email is opened.
type prefetchedMsg struct {
	prefetchID
	body, mimeType string
	attachments    []fetcher.Attachment
	err            error
}

// prefetchEmailBody downloads an email before it is opened (a seam for tests).
var prefetchEmailBody = fetcher.PrefetchEmailBody

// prefetchNext downloads the next of the newest unread emails into the cache,
// so that they open at once. It is called after every message: one email
// follows the other, but none starts while the user waits for one.
func (m *Model) prefetchNext() tea.Cmd {
	p := &m.prefetch
	if p.folder == "" || p.running {
		return nil
	}
	if m.quitting || m.quitAfterSend || !m.inboxOpen || m.folderInbox.GetCurrentFolder() != p.folder {
		p.folder = ""
		return nil
	}
	_, loading := m.current.(tui.Status)
	if loading || m.folderInbox.GetPreviewedUID() != 0 && !m.folderInbox.HasSplitPreview() {
		return nil
	}

	emails := m.store.FolderEmails[p.folder]
	for i, unread := 0, 0; i < len(emails) && unread < prefetchLimit; i++ {
		email := &emails[i]
		if email.IsRead || p.failed[email.AccountID] != nil {
			continue
		}
		account := m.config.GetAccountByID(email.AccountID)
		if account == nil || account.Protocol != "" && account.Protocol != "imap" {
			continue
		}
		unread++
		id := prefetchID{email.UID, email.AccountID, p.folder}
		if p.tried[id] {
			continue
		}
		if p.tried == nil {
			p.tried = make(map[prefetchID]bool)
		}
		p.tried[id] = true
		p.running = true
		return m.prefetchCmd(*account, id)
	}
	p.folder = ""
	return nil
}

func (m *Model) prefetchCmd(account config.Account, id prefetchID) tea.Cmd {
	msg := prefetchedMsg{prefetchID: id}
	return m.cachedBodyCmd(id.folder, id.uid, id.accountID,
		func(*config.CachedEmailBody, []fetcher.Attachment) tea.Msg { return msg },
		func() tea.Msg {
			msg.body, msg.mimeType, msg.attachments, msg.err = prefetchEmailBody(&account, id.folder, id.uid)
			return msg
		})
}

func (m *Model) prefetched(msg prefetchedMsg) {
	m.prefetch.running = false
	if msg.err != nil && !errors.Is(msg.err, fetcher.ErrNotPrefetched) {
		// The server is gone or refuses more connections. The others wait
		// until the folder can be fetched again.
		loglevel.Debugf("prefetch of UID %d in %s: %v", msg.uid, msg.folder, msg.err)
		m.prefetch.folder = ""
	}
	if msg.body != "" && m.config.GetAccountByID(msg.accountID) != nil {
		m.cacheEmailBody(msg.folder, msg.uid, msg.accountID, msg.body, msg.mimeType, msg.attachments)
	}
}
