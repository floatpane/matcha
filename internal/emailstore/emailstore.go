package emailstore

import (
	"cmp"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/httpclient"
	"github.com/floatpane/matcha/tui"
)

const (
	InitialEmailLimit = 0
	PaginationLimit   = 50
	MaxCacheEmails    = 100
	FolderInbox       = "INBOX"
)

const (
	ActionKindDelete  = "delete"
	ActionKindArchive = "archive"
	ActionKindMove    = "move"
)

// PendingAction holds context for an undoable email action (delete, archive,
// move) while it sits in its grace period.
type PendingAction struct {
	JobID      string
	Kind       string
	UIDs       []uint32
	AccountID  string
	FolderName string
	DestFolder string
	Mailbox    tui.MailboxKind
	// Emails are the ones the action took off the folder's list, for an undo.
	Emails []fetcher.Email
}

// PendingExport holds context for an in-progress email export while the save
// file picker is open (non-macOS platforms).
type PendingExport struct {
	Email   fetcher.Email
	Account string
	Folder  string
	Mailbox tui.MailboxKind
	Format  string
}

// Store centralizes all in-memory email storage and helper operations.
type Store struct {
	Emails       []fetcher.Email
	EmailsByAcct map[string][]fetcher.Email
	FolderEmails map[string][]fetcher.Email

	// Unread is the number of unread emails, by account and folder. The sidebar
	// draws this very map. The methods that change a folder's list change its
	// number as well, so no caller counts on its own.
	Unread map[string]map[string]int
	// unreadAt is when SetUnread was last called for a folder: what the mail
	// server was asked for before that is older than the number.
	unreadAt map[accountFolder]time.Time

	// mirrorFolder is the folder Emails and EmailsByAcct mirror, as of the
	// last SetFolder.
	mirrorFolder string

	// marks are the emails marked read or unread here, see ApplyMarks.
	// ponytail: kept until the program ends, about 100 bytes for each email.
	marks map[markedEmail]mark
}

type markedEmail struct {
	folder, accountID string
	uid               uint32
}

type mark struct {
	read bool
	at   time.Time
}

type accountFolder struct{ accountID, folder string }

func NewStore() *Store {
	return &Store{
		Emails:       []fetcher.Email{},
		EmailsByAcct: make(map[string][]fetcher.Email),
		FolderEmails: make(map[string][]fetcher.Email),
		marks:        make(map[markedEmail]mark),
		Unread:       make(map[string]map[string]int),
		unreadAt:     make(map[accountFolder]time.Time),
	}
}

// SetUnread sets the number of unread emails in an account's folder.
func (s *Store) SetUnread(accountID, folder string, count int) {
	s.unreadAt[accountFolder{accountID, folder}] = time.Now()
	if s.Unread[accountID] == nil {
		s.Unread[accountID] = make(map[string]int)
	}
	if count = max(0, count); count != s.Unread[accountID][folder] {
		s.Unread[accountID][folder] = count
		s.saveUnread(accountID)
	}
}

// AddUnread adds count, which may be negative, to the number of unread emails
// in an account's folder.
func (s *Store) AddUnread(accountID, folder string, count int) {
	if count != 0 {
		s.SetUnread(accountID, folder, s.Unread[accountID][folder]+count)
	}
}

// SetAccountUnread takes the numbers of an account's folders from the mail
// server, except where the one here is newer than the question.
func (s *Store) SetAccountUnread(accountID string, counts map[string]int, asked time.Time) {
	for folder := range counts {
		if s.unreadAt[accountFolder{accountID, folder}].After(asked) {
			counts[folder] = s.Unread[accountID][folder]
		}
	}
	s.Unread[accountID] = counts
	s.saveUnread(accountID)
}

func (s *Store) saveUnread(accountID string) {
	counts := maps.Clone(s.Unread[accountID])
	saveLatest(accountFolder{accountID: accountID}, func() {
		if err := config.SaveUnreadCounts(accountID, counts); err != nil {
			log.Printf("Error saving unread counts for %s: %v", accountID, err)
		}
	})
}

// CountUnread returns the number of unread emails of every account in emails,
// also of those that have none.
func CountUnread(emails []fetcher.Email) map[string]int {
	counts := make(map[string]int)
	for _, e := range emails {
		unread := 0
		if !e.IsRead {
			unread = 1
		}
		counts[e.AccountID] += unread
	}
	return counts
}

func (s *Store) SetFolder(folderName string, emails []fetcher.Email) {
	if s.FolderEmails == nil {
		s.FolderEmails = make(map[string][]fetcher.Email)
	}
	s.FolderEmails[folderName] = emails
	s.mirrorFolder = folderName
	s.EmailsByAcct = make(map[string][]fetcher.Email)
	for _, e := range emails {
		s.EmailsByAcct[e.AccountID] = append(s.EmailsByAcct[e.AccountID], e)
	}
	// Not from EmailsByAcct: emails are mostly sorted already, which is quick.
	s.Emails = slices.Clone(emails)
	SortNewestFirst(s.Emails)
}

func (s *Store) AppendToFolder(folderName string, emails []fetcher.Email) {
	if s.FolderEmails == nil {
		s.FolderEmails = make(map[string][]fetcher.Email)
	}
	s.FolderEmails[folderName] = append(s.FolderEmails[folderName], emails...)
	for _, e := range emails {
		s.Emails = append(s.Emails, e)
		s.EmailsByAcct[e.AccountID] = append(s.EmailsByAcct[e.AccountID], e)
	}
}

func (s *Store) MergeRefreshed(refreshed map[string][]fetcher.Email) {
	for accID, fresh := range refreshed {
		refreshedUIDs := make(map[uint32]struct{}, len(fresh))
		for _, e := range fresh {
			refreshedUIDs[e.UID] = struct{}{}
		}
		if existing, ok := s.EmailsByAcct[accID]; ok {
			for _, e := range existing {
				if _, found := refreshedUIDs[e.UID]; !found {
					fresh = append(fresh, e)
				}
			}
		}
		s.EmailsByAcct[accID] = fresh
	}
	s.Emails = FlattenAndSort(s.EmailsByAcct)
}

func (s *Store) RemoveAccount(accountID string) {
	delete(s.EmailsByAcct, accountID)
	delete(s.Unread, accountID)
	s.Emails = FlattenAndSort(s.EmailsByAcct)
}

func (s *Store) GetEmailByIndex(index int) *fetcher.Email {
	if index >= 0 && index < len(s.Emails) {
		return &s.Emails[index]
	}
	return nil
}

func (s *Store) GetEmailByUIDAndAccount(uid uint32, accountID string) *fetcher.Email {
	for i := range s.Emails {
		if s.Emails[i].UID == uid && s.Emails[i].AccountID == accountID {
			return &s.Emails[i]
		}
	}
	return nil
}

func (s *Store) GetEmailIndex(uid uint32, accountID string) int {
	for i := range s.Emails {
		if s.Emails[i].UID == uid && s.Emails[i].AccountID == accountID {
			return i
		}
	}
	return -1
}

func (s *Store) UpdateEmailBodyByUID(uid uint32, accountID string, body, bodyMIMEType string, attachments []fetcher.Attachment) {
	for i := range s.Emails {
		if s.Emails[i].UID == uid && s.Emails[i].AccountID == accountID {
			s.Emails[i].Body = body
			s.Emails[i].BodyMIMEType = bodyMIMEType
			s.Emails[i].Attachments = attachments
			break
		}
	}
	if emails, ok := s.EmailsByAcct[accountID]; ok {
		for i := range emails {
			if emails[i].UID == uid {
				emails[i].Body = body
				emails[i].BodyMIMEType = bodyMIMEType
				emails[i].Attachments = attachments
				break
			}
		}
	}
}

func (s *Store) AddEmailToStoresIfMissing(email fetcher.Email, _ tui.MailboxKind) {
	if s.GetEmailByUIDAndAccount(email.UID, email.AccountID) != nil {
		return
	}
	if s.EmailsByAcct == nil {
		s.EmailsByAcct = make(map[string][]fetcher.Email)
	}
	s.EmailsByAcct[email.AccountID] = append(s.EmailsByAcct[email.AccountID], email)
	s.Emails = FlattenAndSort(s.EmailsByAcct)
}

// MarkEmailAsReadInStores marks the email in folder read. UIDs are only unique
// per folder, so only that folder's list, and the mirrors while they show it,
// change.
func (s *Store) MarkEmailAsReadInStores(uid uint32, accountID, folder string) {
	s.setRead(uid, accountID, folder, true)
}

// MarkEmailAsUnreadInStores is MarkEmailAsReadInStores for marking unread.
func (s *Store) MarkEmailAsUnreadInStores(uid uint32, accountID, folder string) {
	s.setRead(uid, accountID, folder, false)
}

func (s *Store) setRead(uid uint32, accountID, folder string, read bool) {
	s.marks[markedEmail{folder, accountID, uid}] = mark{read, time.Now()}
	if s.mirrorFolder == folder {
		for i := range s.Emails {
			if s.Emails[i].UID == uid && s.Emails[i].AccountID == accountID {
				s.Emails[i].IsRead = read
				break
			}
		}
		emails := s.EmailsByAcct[accountID]
		for i := range emails {
			if emails[i].UID == uid {
				emails[i].IsRead = read
				break
			}
		}
	}
	folderEmails := s.FolderEmails[folder]
	for i := range folderEmails {
		if folderEmails[i].UID == uid && folderEmails[i].AccountID == accountID {
			if folderEmails[i].IsRead == read {
				return
			}
			folderEmails[i].IsRead = read
			if read {
				s.AddUnread(accountID, folder, -1)
			} else {
				s.AddUnread(accountID, folder, 1)
			}
			return
		}
	}
}

// ApplyMarks keeps what was marked read or unread here in emails, a list of
// folder that was asked for at asked, if the server may not have known it then.
// A mark can be on its way there for as long as its command may run.
func (s *Store) ApplyMarks(folder string, emails []fetcher.Email, asked time.Time) {
	for id, m := range s.marks {
		if id.folder != folder || asked.After(m.at.Add(httpclient.MailActionTimeout)) {
			continue
		}
		for i := range emails {
			if emails[i].UID == id.uid && emails[i].AccountID == id.accountID {
				emails[i].IsRead = m.read
			}
		}
	}
}

// Holds reports whether a folder's list has just these emails of an account,
// with the same ones read. Nothing else about an email changes, but a server can
// give its UID to another one.
func (s *Store) Holds(folder, accountID string, emails []fetcher.Email) bool {
	known := s.FolderEmails[folder]
	n := 0
	for i := range known {
		if known[i].AccountID != accountID {
			continue
		}
		if n == len(emails) || known[i].UID != emails[n].UID || known[i].IsRead != emails[n].IsRead || known[i].MessageID != emails[n].MessageID {
			return false
		}
		n++
	}
	return n == len(emails)
}

// RemoveEmailsFromStores takes emails off the lists that mirror the folder
// shown.
func (s *Store) RemoveEmailsFromStores(uids []uint32, accountID string) {
	removed := fetcher.WithUIDs(accountID, uids)
	s.Emails = slices.DeleteFunc(slices.Clone(s.Emails), removed)
	if emails, ok := s.EmailsByAcct[accountID]; ok {
		s.EmailsByAcct[accountID] = slices.DeleteFunc(slices.Clone(emails), removed)
	}
}

// RemoveFolderEmails takes emails off a folder's list and returns them.
func (s *Store) RemoveFolderEmails(folderName, accountID string, uids []uint32) []fetcher.Email {
	emails, ok := s.FolderEmails[folderName]
	if !ok {
		return nil
	}
	isRemoved := fetcher.WithUIDs(accountID, uids)
	var filtered, removed []fetcher.Email
	for _, e := range emails {
		if !isRemoved(e) {
			filtered = append(filtered, e)
		} else {
			removed = append(removed, e)
		}
	}
	s.FolderEmails[folderName] = filtered
	s.AddUnread(accountID, folderName, -CountUnread(removed)[accountID])
	return removed
}

// RestoreFolderEmails puts emails that RemoveFolderEmails returned back into a
// folder's list and returns the list. Only they go back, into the list as it is
// now: a fetch may have changed the rest of it meanwhile.
func (s *Store) RestoreFolderEmails(folderName, accountID string, emails []fetcher.Email) []fetcher.Email {
	list := slices.Concat(s.FolderEmails[folderName], emails)
	SortNewestFirst(list)
	s.FolderEmails[folderName] = list
	s.AddUnread(accountID, folderName, CountUnread(emails)[accountID])
	return list
}

// FlattenAndSort merges per-account lists into one list sorted newest first.
// It runs on the UI goroutine for every folder load, so it must stay
// O(n log n): the previous exchange sort took ~0.8s for 20k emails.
func FlattenAndSort(emailsByAccount map[string][]fetcher.Email) []fetcher.Email {
	var allEmails []fetcher.Email
	for _, emails := range emailsByAccount {
		allEmails = append(allEmails, emails...)
	}
	SortNewestFirst(allEmails)
	return allEmails
}

// SortNewestFirst sorts emails by date, newest first (UID descending breaks ties).
func SortNewestFirst(emails []fetcher.Email) {
	slices.SortStableFunc(emails, func(a, b fetcher.Email) int {
		if c := b.Date.Compare(a.Date); c != 0 {
			return c
		}
		return cmp.Compare(b.UID, a.UID)
	})
}

// emailKey identifies an email across accounts (UIDs are per account/folder).
func emailKey(e fetcher.Email) string {
	return e.AccountID + ":" + strconv.FormatUint(uint64(e.UID), 10)
}

// NewEmails returns the emails of fetched that arrived after previous was
// fetched. Use it to fire "email received" plugin hooks only for those instead
// of for every email on every refresh.
//
// Not every unknown email is a new one. The UIDs of an IMAP account only grow,
// so one below the highest known was left out before, as the account's
// settings said. An account with no emails in previous may be listed for the
// first time: then only those of the last day count.
func NewEmails(previous, fetched []fetcher.Email, isIMAP func(accountID string) bool) []fetcher.Email {
	known := make(map[string]struct{}, len(previous))
	highest := make(map[string]uint32)
	for _, e := range previous {
		known[emailKey(e)] = struct{}{}
		highest[e.AccountID] = max(highest[e.AccountID], e.UID)
	}
	var fresh []fetcher.Email
	for _, e := range fetched {
		if _, ok := known[emailKey(e)]; ok {
			continue
		}
		last, listed := highest[e.AccountID]
		if !listed && time.Since(e.Date) > 24*time.Hour || listed && e.UID < last && isIMAP(e.AccountID) {
			continue
		}
		fresh = append(fresh, e)
	}
	return fresh
}

// MergeFolderFetch combines a folder fetch result with the previously known
// emails of the accounts whose fetch failed, so a transient error (offline,
// expired login) does not blank those accounts' emails. The result is sorted
// newest first. With no failures it returns fetched unchanged.
func MergeFolderFetch(previous, fetched []fetcher.Email, failed map[string]error) []fetcher.Email {
	if len(failed) == 0 {
		return fetched
	}
	merged := slices.Clone(fetched)
	for _, e := range previous {
		if _, ok := failed[e.AccountID]; ok {
			merged = append(merged, e)
		}
	}
	SortNewestFirst(merged)
	return merged
}

// PruneFolderBodies drops the cached bodies of emails that emails, a folder's
// list, no longer holds, in the background. accountIDs are the configured
// accounts; accounts in failed are left untouched (their fetch did not tell us
// which emails still exist).
func PruneFolderBodies(folderName string, emails []fetcher.Email, failed map[string]error, accountIDs []string) {
	valid := make(map[string]map[uint32]bool, len(accountIDs))
	for _, id := range accountIDs {
		if _, bad := failed[id]; !bad {
			valid[id] = make(map[uint32]bool)
		}
	}
	for _, e := range emails {
		if uids, ok := valid[e.AccountID]; ok {
			uids[e.UID] = true
		}
	}
	backgroundWrites.Go(func() {
		if err := config.PruneEmailBodyCacheByAccount(folderName, valid); err != nil {
			log.Printf("Error pruning body cache for %s: %v", folderName, err)
		}
	})
}

// backgroundWrites tracks the cache writes started in the background.
var backgroundWrites sync.WaitGroup

// WaitForBackgroundWrites blocks until the cache writes started in the
// background so far have finished, for tests that remove their home
// directory afterwards.
func WaitForBackgroundWrites() {
	backgroundWrites.Wait()
}

// folderSaves orders background saves of the same account's unread counts: each snapshot gets a sequence number and a save is
// skipped when a newer snapshot is queued, so a stale snapshot can never
// overwrite a newer one. writeMu serializes the check-and-write so an older
// save cannot land after a newer one.
var folderSaves = struct {
	sync.Mutex
	writeMu sync.Mutex
	seq     map[accountFolder]uint64
}{seq: make(map[accountFolder]uint64)}

// saveLatest runs save in the background, unless a newer one for key is queued
// by then.
func saveLatest(key accountFolder, save func()) {
	folderSaves.Lock()
	folderSaves.seq[key]++
	n := folderSaves.seq[key]
	folderSaves.Unlock()

	backgroundWrites.Go(func() {
		folderSaves.writeMu.Lock()
		defer folderSaves.writeMu.Unlock()
		folderSaves.Lock()
		latest := folderSaves.seq[key] == n
		folderSaves.Unlock()
		if latest {
			save()
		}
	})
}

func FilterUnique(existing, incoming []fetcher.Email) []fetcher.Email {
	seen := make(map[uint32]struct{})
	for _, e := range existing {
		seen[e.UID] = struct{}{}
	}
	var unique []fetcher.Email
	for _, e := range incoming {
		if _, ok := seen[e.UID]; !ok {
			unique = append(unique, e)
		}
	}
	return unique
}

func EmailsToCache(emails []fetcher.Email) []config.CachedEmail {
	return fetcher.ToCachedEmails(emails)
}

func CacheToEmails(cached []config.CachedEmail) []fetcher.Email {
	return fetcher.FromCachedEmails(cached)
}

func SaveFolderEmailsToCache(folderName string, emails []fetcher.Email) {
	cached := EmailsToCache(emails)
	if err := config.SaveFolderEmailCache(folderName, cached); err != nil {
		log.Printf("Error saving folder email cache for %s: %v", folderName, err)
	}
}

func LoadFolderEmailsFromCache(folderName string) []fetcher.Email {
	cached, err := config.LoadFolderEmailCache(folderName)
	if err != nil {
		return nil
	}
	return CacheToEmails(cached)
}

// actionSeq keeps job IDs unique where the clock is coarse.
var actionSeq atomic.Uint64

func NewPendingAction(kind, accountID, folderName, destFolder string, uids []uint32, mailbox tui.MailboxKind, emails []fetcher.Email) *PendingAction {
	return &PendingAction{
		JobID:      fmt.Sprintf("action-%d-%d", time.Now().UnixNano(), actionSeq.Add(1)),
		Kind:       kind,
		UIDs:       uids,
		AccountID:  accountID,
		FolderName: folderName,
		DestFolder: destFolder,
		Mailbox:    mailbox,
		Emails:     emails,
	}
}
