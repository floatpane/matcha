package daemon

import (
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/notify"
)

// Seams for tests, which must not reach a server or the desktop.
var (
	syncFolderEmails = fetcher.SyncFolderEmails
	sendNotification = notify.Send
)

// folderMail is the mail the daemon has seen in one account's folder. The
// folder's cache cannot tell what is new: the app writes it too, and leaves
// out mail that is about to be deleted.
type folderMail struct {
	mu     sync.Mutex  // held while syncing, so syncs of a folder never overlap
	queued atomic.Bool // set while a sync for new mail waits for its turn
	seen   map[uint64]struct{}
	// highest is the highest UID the folder had at the last sync.
	highest uint32
}

func (d *Daemon) folderMail(key string) *folderMail {
	d.foldersMu.Lock()
	defer d.foldersMu.Unlock()
	f, ok := d.folders[key]
	if !ok {
		f = &folderMail{}
		d.folders[key] = f
	}
	return f
}

// mailKey identifies an email for good: unlike its UID, the Message-ID stays
// the same when the email is moved out and back or the server renumbers.
func mailKey(messageID string, uid uint32) uint64 {
	h := fnv.New64a()
	if messageID == "" {
		messageID = fmt.Sprint(uid)
	}
	_, _ = io.WriteString(h, messageID)
	return h.Sum64()
}

// syncFolder syncs a folder and its cache, and reports how many unread emails
// arrived since the last sync. Before the first one, the cache stands in for
// it, so mail that came while the daemon was not running counts too; with no
// cache either, the folder is new to Matcha and none of its mail is news.
func (d *Daemon) syncFolder(acct *config.Account, folder string) (total, arrived int, err error) {
	f := d.folderMail(subscriptionKey(acct.ID, folder))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queued.Store(false)

	if f.seen == nil {
		cached, _ := config.LoadFolderEmailCache(folder)
		for _, e := range cached {
			if e.AccountID == acct.ID {
				f.add(e.MessageID, e.UID)
				f.highest = max(f.highest, e.UID)
			}
		}
	}
	// A folder that was empty has nothing cached either, but was synced.
	_, synced := config.LoadFolderSyncState(folder, acct.ID)
	first := f.seen == nil && !synced

	emails, err := syncFolderEmails(acct, folder)
	if err != nil {
		return 0, 0, err
	}
	if first {
		f.seen = make(map[uint64]struct{}, len(emails)) // even if there are none
	}
	highest := f.highest
	f.highest = 0
	for _, e := range emails {
		f.highest = max(f.highest, e.UID)
		// The UIDs of an IMAP folder only grow: a lower one was there before,
		// left out by other settings of the account.
		if f.add(e.MessageID, e.UID) && !e.IsRead && !first && (e.UID > highest || !acct.IsIMAP()) {
			arrived++
		}
	}
	return len(emails), arrived, nil
}

// add records an email and reports whether it had not been seen before.
func (f *folderMail) add(messageID string, uid uint32) bool {
	if f.seen == nil {
		f.seen = make(map[uint64]struct{})
	}
	key := mailKey(messageID, uid)
	_, known := f.seen[key]
	f.seen[key] = struct{}{}
	return !known
}

// announceNewMail makes new mail in a folder known. An app that shows the
// folder sends the notification itself; in any other case, whether no app is
// open or it shows something else, the daemon does.
func (d *Daemon) announceNewMail(acct *config.Account, folder string) {
	if d.hasSubscriber(acct.ID, folder) {
		d.broadcastToSubscribers(acct.ID, folder, daemonrpc.EventNewMail, daemonrpc.NewMailEvent{
			AccountID: acct.ID,
			Folder:    folder,
		})
		return
	}

	d.mu.RLock()
	cfg := d.config
	d.mu.RUnlock()
	if cfg.DisableNotifications {
		return
	}
	go func() {
		if err := sendNotification("Matcha", fmt.Sprintf("New mail in %s (%s)", folder, acct.Email), !cfg.SilentNotifications); err != nil {
			log.Printf("daemon: could not show a notification: %v", err)
		}
	}()
}

func subscriptionKey(accountID, folder string) string {
	return accountID + ":" + folder
}

func (d *Daemon) hasSubscriber(accountID, folder string) bool {
	key := subscriptionKey(accountID, folder)
	clients := d.server.Clients()
	d.subMu.RLock()
	defer d.subMu.RUnlock()
	return slices.ContainsFunc(clients, func(conn *daemonrpc.Conn) bool {
		_, ok := d.subscriptions[conn][key]
		return ok
	})
}
