package fetcher

import (
	"cmp"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/config"
)

// fullSyncInterval is how often a folder is still fetched in full. The
// incremental sync is complete on its own; the daily full fetch only repairs
// drift, such as a read flag another writer of the cache overwrote.
const fullSyncInterval = 24 * time.Hour

// syncChunkSize is how many UIDs one header fetch of new mail asks for.
const syncChunkSize = 1000

var syncNow = time.Now

// SyncFolderEmails returns all of an account's emails in a folder, the same
// list FetchFolderEmails(account, folder, 0, 0) returns, but downloads only
// what changed since the last sync: headers of new mail, the flags that
// changed (CONDSTORE) and the folder's UID list (ESEARCH, a few KB). A full
// fetch of every header (16 MB for a 44k-message Gmail INBOX) runs into
// Gmail's IMAP bandwidth limit when it repeats, after which Gmail delays
// every command by seconds. The full fetch now happens on the first sync,
// when the folder's UIDVALIDITY changes, and once a day. Without CONDSTORE,
// the flags of all mail are fetched each time, or everything if the server does
// not send them all.
//
// The result is also written to the folder's email cache and sync state.
func SyncFolderEmails(account *config.Account, folder string) ([]Email, error) {
	began := time.Now()
	if hasBackendProvider(account) {
		emails, err := FetchFolderEmails(account, folder, 0, 0)
		if err != nil {
			return nil, err
		}
		if err := config.ReplaceAccountFolderEmails(folder, account.ID, ToCachedEmails(emails), began); err != nil {
			log.Printf("sync: could not cache %s: %v", folder, err)
		}
		return emails, nil
	}

	prev, hasPrev := config.LoadFolderSyncState(folder, account.ID)
	var known []Email
	if hasPrev {
		cached, _ := config.LoadFolderEmailCache(folder)
		for _, e := range FromCachedEmails(cached) {
			if e.AccountID == account.ID {
				known = append(known, e)
			}
		}
	}

	emails, state, err := syncIMAPFolder(account, folder, known, prev, hasPrev)
	if err != nil {
		return nil, err
	}

	if !hasPrev || prev.UIDValidity != state.UIDValidity {
		// The UIDs name other emails than before, or may do so.
		if err := config.RemoveFolderBodies(folder, account.ID); err != nil {
			log.Printf("sync: could not remove cached emails of %s: %v", folder, err)
			return emails, nil // the next sync tries again
		}
	}

	// The list is written before the state: if the state write is lost, the
	// next sync redoes some work but never misses mail.
	if err := config.ReplaceAccountFolderEmails(folder, account.ID, ToCachedEmails(emails), began); err != nil {
		log.Printf("sync: could not cache %s: %v", folder, err)
		return emails, nil
	}
	if err := config.SaveFolderSyncState(folder, account.ID, state); err != nil {
		log.Printf("sync: could not save sync state of %s: %v", folder, err)
	}
	return emails, nil
}

func syncIMAPFolder(account *config.Account, mailbox string, known []Email, prev config.FolderSyncState, hasPrev bool) ([]Email, config.FolderSyncState, error) {
	c, sel, err := openMailbox(account, mailbox, &imap.SelectOptions{CondStore: true})
	if err != nil {
		return nil, config.FolderSyncState{}, err
	}
	defer c.Close() //nolint:errcheck

	caps := c.Caps()
	now := syncNow()
	state := config.FolderSyncState{
		UIDValidity:   sel.UIDValidity,
		HighestModSeq: sel.HighestModSeq,
		Filter:        syncFilter(account),
		FullAt:        prev.FullAt,
	}

	full := needsFullSync(prev, hasPrev, sel, state.Filter, now)

	// A server without CONDSTORE, such as Outlook, cannot tell which flags
	// changed. It sends those of all mail, which also tells which mail is there.
	var since uint64
	if caps.Has(imap.CapCondStore) {
		since = min(prev.HighestModSeq, sel.HighestModSeq)
	}
	var flags map[uint32][]imap.Flag
	if !full && since == 0 {
		flags, err = fetchFlags(c.Client, 0)
		if err != nil && c.State() == imap.ConnStateLogout {
			return nil, config.FolderSyncState{}, err
		}
		// Mail may have been removed since the SELECT. An answer for even fewer
		// messages is incomplete: some servers send only the newest 1000 for one
		// command, or refuse it (RFC 9738).
		sel.NumMessages = min(sel.NumMessages, c.Mailbox().NumMessages)
		full = len(flags) < int(sel.NumMessages)
	}

	if full {
		emails, skipped, err := fetchSelectedEmails(c, account, mailbox, sel.NumMessages, 0, 0)
		if err != nil {
			return nil, config.FolderSyncState{}, err
		}
		c.keep()
		state.Skipped = skipped
		state.FullAt = now
		return emails, state, nil
	}

	// Every UID in the folder: what is gone and what is new. Mail another
	// program flagged \Deleted counts as gone until it removes the flag.
	present := make(map[uint32]struct{}, len(known))
	for uid, f := range flags {
		if !slices.Contains(f, imap.FlagDeleted) {
			present[uid] = struct{}{}
		}
	}
	if since > 0 {
		var searchOpts *imap.SearchOptions
		if caps.Has(imap.CapESearch) {
			searchOpts = &imap.SearchOptions{ReturnAll: true}
		}
		search := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagDeleted}}, searchOpts)
		if since < sel.HighestModSeq {
			// Sent together with the search, to save a round trip. This answer
			// has to be read first: until it is, go-imap may not read the other.
			flags, err = fetchFlags(c.Client, since)
			if err != nil {
				return nil, config.FolderSyncState{}, err
			}
		}
		uids, err := search.Wait()
		if err != nil {
			return nil, config.FolderSyncState{}, err
		}
		for _, uid := range uids.AllUIDs() {
			present[uint32(uid)] = struct{}{}
		}
	}

	// New mail is any UID not known yet, rather than UIDs past the last
	// UIDNEXT: mail lost from the cache by another writer is fetched again.
	seen := make(map[uint32]struct{}, len(known)+len(prev.Skipped))
	for _, e := range known {
		seen[e.UID] = struct{}{}
	}
	for _, uid := range prev.Skipped {
		if _, ok := present[uid]; ok {
			seen[uid] = struct{}{}
			state.Skipped = append(state.Skipped, uid)
		}
	}
	var newUIDs []uint32
	for uid := range present {
		if _, ok := seen[uid]; !ok {
			newUIDs = append(newUIDs, uid)
		}
	}
	slices.Sort(newUIDs)

	fresh, skipped, err := fetchEmailsByUID(c, account, mailbox, newUIDs)
	if err != nil {
		return nil, config.FolderSyncState{}, err
	}
	c.keep()
	state.Skipped = append(state.Skipped, skipped...)

	return mergeSync(known, present, flags, fresh), state, nil
}

// syncFilter names the account settings that decide which mail is skipped,
// so a change to them refetches the folder.
func syncFilter(account *config.Account) string {
	if account.CatchAll || account.SharesMailbox == "" {
		return "*"
	}
	return fmt.Sprintf("%s|%s|%s|%t", determineFetchEmail(account), account.GetSendAsEmail(), account.SharesMailbox, account.ListsRest)
}

// listedUnread returns how many of the unread emails the server counts in a
// folder the account lists there, as far as the last sync knows: the others are
// for another address of a shared mailbox.
func listedUnread(c *imapclient.Client, account *config.Account, folder string, unread uint32) uint32 {
	if unread == 0 {
		return 0
	}
	state, _ := config.LoadFolderSyncState(folder, account.ID)
	if len(state.Skipped) == 0 || state.Filter != syncFilter(account) {
		return unread
	}
	sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil || sel.UIDValidity != state.UIDValidity {
		return unread
	}
	unseen, err := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen, imap.FlagDeleted}}, nil).Wait()
	if err != nil {
		return unread
	}
	skipped := make(map[imap.UID]bool, len(state.Skipped))
	for _, uid := range state.Skipped {
		skipped[imap.UID(uid)] = true
	}
	unread = 0
	for _, uid := range unseen.AllUIDs() {
		if !skipped[uid] {
			unread++
		}
	}
	return unread
}

func needsFullSync(prev config.FolderSyncState, hasPrev bool, sel *imap.SelectData, filter string, now time.Time) bool {
	return !hasPrev ||
		sel.NumMessages == 0 || // nothing to fetch, and 1:* may be refused
		sel.UIDValidity == 0 || // the UIDs of this server do not last
		prev.UIDValidity != sel.UIDValidity ||
		prev.Filter != filter ||
		now.Sub(prev.FullAt) >= fullSyncInterval
}

// fetchEmailsByUID fetches headers of the given UIDs in chunks.
func fetchEmailsByUID(c *imapConn, account *config.Account, mailbox string, uids []uint32) ([]Email, []uint32, error) {
	if len(uids) == 0 {
		return nil, nil, nil
	}
	filter := newHeaderFilter(c.Client, account, mailbox)
	var emails []Email
	var skipped []uint32
	for start := 0; start < len(uids); start += syncChunkSize {
		chunk := uids[start:min(start+syncChunkSize, len(uids))]
		msgs, err := fetchEnvelopes(c, mailbox, uidsToUIDSet(chunk), filter.fetchOptions())
		if err != nil {
			return nil, nil, err
		}
		kept, left := filter.build(msgs)
		emails = append(emails, kept...)
		skipped = append(skipped, left...)
	}
	return emails, skipped, nil
}

// fetchFlags returns the flags of every message whose flags changed after
// modSeq, or of all messages if it is 0.
func fetchFlags(c *imapclient.Client, modSeq uint64) (map[uint32][]imap.Flag, error) {
	var all imap.UIDSet
	all.AddRange(1, 0) // 1:*
	msgs, err := c.Fetch(all, &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		ChangedSince: modSeq,
	}).Collect()
	if err != nil {
		return nil, err
	}
	flags := make(map[uint32][]imap.Flag, len(msgs))
	for _, msg := range msgs {
		flags[uint32(msg.UID)] = msg.Flags
	}
	return flags, nil
}

// mergeSync applies an incremental sync to the known emails: those no longer
// present are dropped, changed read flags are applied, and fresh emails are
// added (replacing a known copy). The result is sorted newest first.
func mergeSync(known []Email, present map[uint32]struct{}, flags map[uint32][]imap.Flag, fresh []Email) []Email {
	freshUIDs := make(map[uint32]struct{}, len(fresh))
	for _, e := range fresh {
		freshUIDs[e.UID] = struct{}{}
	}
	merged := make([]Email, 0, len(known)+len(fresh))
	for _, e := range known {
		if _, ok := present[e.UID]; !ok {
			continue
		}
		if _, ok := freshUIDs[e.UID]; ok {
			continue
		}
		if f, ok := flags[e.UID]; ok {
			e.IsRead = hasSeenFlag(f)
		}
		merged = append(merged, e)
	}
	merged = append(merged, fresh...)
	slices.SortStableFunc(merged, func(a, b Email) int {
		if c := b.Date.Compare(a.Date); c != 0 {
			return c
		}
		return cmp.Compare(b.UID, a.UID)
	})
	return merged
}

// ToCachedEmails converts emails to their folder-cache form.
func ToCachedEmails(emails []Email) []config.CachedEmail {
	cached := make([]config.CachedEmail, 0, len(emails))
	for _, e := range emails {
		cached = append(cached, config.CachedEmail{
			UID:        e.UID,
			From:       e.From,
			To:         e.To,
			ReplyTo:    e.ReplyTo,
			Subject:    e.Subject,
			Date:       e.Date,
			MessageID:  e.MessageID,
			InReplyTo:  e.InReplyTo,
			References: e.References,
			AccountID:  e.AccountID,
			IsRead:     e.IsRead,
		})
	}
	return cached
}

// FromCachedEmails converts folder-cache entries back to emails.
func FromCachedEmails(cached []config.CachedEmail) []Email {
	emails := make([]Email, 0, len(cached))
	for _, c := range cached {
		emails = append(emails, Email{
			UID:        c.UID,
			From:       c.From,
			To:         c.To,
			ReplyTo:    c.ReplyTo,
			Subject:    c.Subject,
			Date:       c.Date,
			MessageID:  c.MessageID,
			InReplyTo:  c.InReplyTo,
			References: c.References,
			AccountID:  c.AccountID,
			IsRead:     c.IsRead,
		})
	}
	return emails
}
