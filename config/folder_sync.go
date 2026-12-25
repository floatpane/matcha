package config

import (
	"cmp"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// FolderSyncState is what an incremental IMAP sync of one account's folder
// remembers between runs. It lives beside the folder's email cache, in its
// own small file, so the many writers of the email list never touch it.
type FolderSyncState struct {
	UIDValidity   uint32 `json:"uid_validity"`
	HighestModSeq uint64 `json:"highest_modseq"`
	// Skipped are UIDs fetched but left out of the list (mail for another
	// address of a shared mailbox), so they are not fetched again.
	Skipped []uint32 `json:"skipped,omitempty"`
	// Filter is the address filter Skipped was built with; when the account's
	// fetch address or catch-all setting changes, the folder is fetched in full.
	Filter string `json:"filter,omitempty"`
	// FullAt is when the folder was last fetched in full.
	FullAt time.Time `json:"full_at"`
}

func folderSyncFile(folderName string) (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "folder_sync", sanitizeFolderName(folderName)+".json"), nil
}

// loadFolderSyncStates reads a folder's sync states. A state that cannot be
// decoded is dropped (it only costs a full fetch), unless it is encrypted
// and the vault is locked; see loadJSONForUpdate.
func loadFolderSyncStates(path string) (map[string]FolderSyncState, error) {
	states := map[string]FolderSyncState{}
	found, err := loadJSONForUpdate(path, &states, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return map[string]FolderSyncState{}, nil
	}
	return states, nil
}

// LoadFolderSyncState returns the sync state of one account's folder, or
// false when there is none.
func LoadFolderSyncState(folderName, accountID string) (FolderSyncState, bool) {
	path, err := folderSyncFile(folderName)
	if err != nil {
		return FolderSyncState{}, false
	}
	defer lockFile(path)()
	states, err := loadFolderSyncStates(path)
	if err != nil {
		return FolderSyncState{}, false
	}
	st, ok := states[accountID]
	return st, ok
}

// SaveFolderSyncState stores the sync state of one account's folder.
func SaveFolderSyncState(folderName, accountID string, state FolderSyncState) error {
	path, err := folderSyncFile(folderName)
	if err != nil {
		return err
	}
	defer lockFile(path)()
	states, err := loadFolderSyncStates(path)
	if err != nil {
		return err
	}
	states[accountID] = state
	return writeIfChanged(path, states)
}

// ReplaceAccountFolderEmails replaces one account's emails in a folder's
// cache, keeping the other accounts' emails, sorted newest first. began is when
// the sync that lists emails started: what was removed since is left out.
func ReplaceAccountFolderEmails(folderName, accountID string, emails []CachedEmail, began time.Time) error {
	path, err := folderEmailCacheFile(folderName)
	if err != nil {
		return err
	}
	defer lockFile(path)()
	var cache FolderEmailCache
	if _, err := loadJSONForUpdate(path, &cache, true); err != nil {
		return err
	}
	merged := make([]CachedEmail, 0, len(cache.Emails)+len(emails))
	for _, e := range cache.Emails {
		if e.AccountID != accountID {
			merged = append(merged, e)
		}
	}
	for _, e := range emails {
		if at, removed := removedEmails.Load(removedEmail{path, accountID, e.UID}); !removed || at.(time.Time).Before(began) {
			merged = append(merged, e)
		}
	}
	// Accounts often have mail of the same time. Its order must not depend on
	// which of them was synced last, or the list would seem to have changed.
	slices.SortStableFunc(merged, func(a, b CachedEmail) int {
		return cmp.Or(b.Date.Compare(a.Date), cmp.Compare(b.UID, a.UID), cmp.Compare(a.AccountID, b.AccountID))
	})
	return saveFolderEmailCacheLocked(path, folderName, merged)
}

// removedEmails is when ForgetFolderEmails was called for an email.
// ponytail: kept until the process ends, about 100 bytes for each email.
var removedEmails sync.Map // removedEmail -> time.Time

type removedEmail struct {
	path, accountID string
	uid             uint32
}

// ForgetFolderEmails takes emails that were just removed from a folder on the
// server off its cache, and keeps syncs that are running, and may have listed
// them before, from putting them back.
func ForgetFolderEmails(folderName, accountID string, uids []uint32) {
	path, err := folderEmailCacheFile(folderName)
	if err != nil {
		return
	}
	defer lockFile(path)()
	for _, uid := range uids {
		removedEmails.Store(removedEmail{path, accountID, uid}, time.Now())
	}
	var cache FolderEmailCache
	found, err := loadJSONForUpdate(path, &cache, true)
	if found {
		kept := slices.DeleteFunc(cache.Emails, func(e CachedEmail) bool {
			return e.AccountID == accountID && slices.Contains(uids, e.UID)
		})
		if len(kept) < len(cache.Emails) {
			err = saveFolderEmailCacheLocked(path, folderName, kept)
		}
	}
	if err != nil {
		log.Printf("config: could not take removed emails off %s: %v", path, err)
	}
}
