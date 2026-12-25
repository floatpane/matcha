package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	threading "github.com/floatpane/jwz-go"
)

// CachedFolders stores folder names for a single account.
type CachedFolders struct {
	AccountID string         `json:"account_id"`
	Folders   []string       `json:"folders"`
	Unread    map[string]int `json:"unread_counts,omitempty"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// FolderCache stores cached folders for all accounts.
type FolderCache struct {
	Accounts        []CachedFolders `json:"accounts"`
	ThreadedFolders map[string]bool `json:"threaded_folders,omitempty"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// folderCacheFile returns the full path to the folder cache file.
func folderCacheFile() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "folder_cache.json"), nil
}

// SaveFolderCache saves the folder cache to disk.
func SaveFolderCache(cache *FolderCache) error {
	path, err := folderCacheFile()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	return saveFolderCacheLocked(path, cache)
}

func saveFolderCacheLocked(path string, cache *FolderCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	cache.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return SecureWriteFile(path, data, 0600)
}

// LoadFolderCache loads the folder cache from disk.
func LoadFolderCache() (*FolderCache, error) {
	path, err := folderCacheFile()
	if err != nil {
		return nil, err
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	var cache FolderCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	return &cache, nil
}

// GetCachedFolders returns cached folder names for a specific account.
func GetCachedFolders(accountID string) ([]string, map[string]int) {
	cache, err := LoadFolderCache()
	if err != nil {
		return nil, nil
	}
	for _, acc := range cache.Accounts {
		if acc.AccountID == accountID {
			return acc.Folders, acc.Unread
		}
	}
	return nil, nil
}

// updateFolderCache runs fn on folder_cache.json under the file lock and
// saves the result when fn reports a change. Concurrent callers (one
// goroutine per account after a folder fetch, threading toggles, unread
// adjustments) therefore never lose each other's updates.
func updateFolderCache(fn func(cache *FolderCache) bool) error {
	path, err := folderCacheFile()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	cache := &FolderCache{}
	found, err := loadJSONForUpdate(path, cache, true)
	if err != nil {
		return err
	}
	if !found {
		cache = &FolderCache{}
	}
	if !fn(cache) {
		return nil
	}
	return saveFolderCacheLocked(path, cache)
}

// SaveAccountFolders saves folder names for a specific account, merging into
// the existing cache. The unread counts saved so far stay when unread is nil.
func SaveAccountFolders(accountID string, folders []string, unread map[string]int) error {
	return updateFolderCache(func(cache *FolderCache) bool {
		account := cachedAccount(cache, accountID)
		account.Folders, account.UpdatedAt = folders, time.Now()
		if unread != nil {
			account.Unread = unread
		}
		return true
	})
}

// SaveUnreadCounts saves the unread counts of an account's folders. Unlike
// SaveAccountFolders it leaves the folder list alone, which another window may
// know better.
func SaveUnreadCounts(accountID string, unread map[string]int) error {
	return updateFolderCache(func(cache *FolderCache) bool {
		cachedAccount(cache, accountID).Unread = unread
		return true
	})
}

// cachedAccount returns the account's entry of the cache, a new one if there
// is none.
func cachedAccount(cache *FolderCache, accountID string) *CachedFolders {
	i := slices.IndexFunc(cache.Accounts, func(account CachedFolders) bool { return account.AccountID == accountID })
	if i < 0 {
		i = len(cache.Accounts)
		cache.Accounts = append(cache.Accounts, CachedFolders{AccountID: accountID})
	}
	return &cache.Accounts[i]
}

func removeAccountFromFolderCache(accountID string) error {
	return updateFolderCache(func(cache *FolderCache) bool {
		filtered := cache.Accounts[:0]
		for _, account := range cache.Accounts {
			if account.AccountID != accountID {
				filtered = append(filtered, account)
			}
		}
		if len(filtered) == len(cache.Accounts) {
			return false
		}
		cache.Accounts = filtered
		return true
	})
}

// --- Per-folder email cache ---

// FolderEmailCache stores cached emails for a specific folder.
type FolderEmailCache struct {
	FolderName string        `json:"folder_name"`
	Emails     []CachedEmail `json:"emails"`
}

// folderEmailCacheDir returns the directory for folder email cache files.
func folderEmailCacheDir() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "folder_emails"), nil
}

// folderEmailCacheFile returns the file path for a folder's email cache.
func folderEmailCacheFile(folderName string) (string, error) {
	dir, err := folderEmailCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, cacheFileName(folderName)+".json"), nil
}

// cacheFileName returns the name under which data of a folder or an account is
// cached. It is a hash because two folders must never share a file, but their
// names may differ only in characters a file name cannot have or, on macOS and
// Windows, in upper and lower case.
func cacheFileName(name string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
}

// SaveFolderEmailCache saves emails for a folder to disk.
func SaveFolderEmailCache(folderName string, emails []CachedEmail) error {
	path, err := folderEmailCacheFile(folderName)
	if err != nil {
		return err
	}
	defer lockFile(path)()
	return saveFolderEmailCacheLocked(path, folderName, emails)
}

// saveFolderEmailCacheLocked writes a folder's email cache; the caller holds
// the file lock.
func saveFolderEmailCacheLocked(path, folderName string, emails []CachedEmail) error {
	return writeIfChanged(path, FolderEmailCache{FolderName: folderName, Emails: emails})
}

// writeIfChanged writes v to a cache file unless the file holds just that
// already, as after most syncs. The caller holds the file lock.
func writeIfChanged(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if old, err := SecureReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return SecureWriteFile(path, data, 0600)
}

// LoadFolderEmailCache loads cached emails for a folder from disk.
func LoadFolderEmailCache(folderName string) ([]CachedEmail, error) {
	path, err := folderEmailCacheFile(folderName)
	if err != nil {
		return nil, err
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	var cache FolderEmailCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	return cache.Emails, nil
}

// SetFolderEmailsRead marks an account's emails read or unread in a folder's
// cache.
func SetFolderEmailsRead(folderName, accountID string, uids []uint32, read bool) error {
	path, err := folderEmailCacheFile(folderName)
	if err != nil {
		return err
	}
	defer lockFile(path)()
	var cache FolderEmailCache
	found, err := loadJSONForUpdate(path, &cache, true)
	if err != nil || !found {
		return err
	}
	for i, e := range cache.Emails {
		if e.AccountID == accountID && slices.Contains(uids, e.UID) {
			cache.Emails[i].IsRead = read
		}
	}
	return saveFolderEmailCacheLocked(path, folderName, cache.Emails)
}

func removeAccountFromFolderEmailCaches(accountID string) error {
	dir, err := folderEmailCacheDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var errs []error
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue // skip in-flight temp files of atomic writes
		}
		if err := removeAccountFromFolderEmailFile(filepath.Join(dir, entry.Name()), accountID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func removeAccountFromFolderEmailFile(path, accountID string) error {
	defer lockFile(path)()
	var cache FolderEmailCache
	found, err := loadJSONForUpdate(path, &cache, false)
	if err != nil || !found {
		return err
	}

	filtered := cache.Emails[:0]
	for _, email := range cache.Emails {
		if email.AccountID != accountID {
			filtered = append(filtered, email)
		}
	}
	if len(filtered) == len(cache.Emails) {
		return nil
	}
	if len(filtered) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return saveFolderEmailCacheLocked(path, cache.FolderName, filtered)
}

func LoadFolderEmailHeaders(folderName string) ([]threading.EmailHeader, error) {
	emails, err := LoadFolderEmailCache(folderName)
	if err != nil {
		return nil, err
	}
	headers := make([]threading.EmailHeader, 0, len(emails))
	for _, email := range emails {
		headers = append(headers, threading.EmailHeader{
			ID:         email.MessageID,
			InReplyTo:  email.InReplyTo,
			References: email.References,
			Subject:    email.Subject,
			Date:       email.Date,
			EmailID:    cachedEmailID(email),
			Sender:     email.From,
		})
	}
	return headers, nil
}

// IsFolderThreaded returns the threading state for a folder. If the user has
// explicitly toggled threading for this folder, that override is returned.
// Otherwise defaultEnabled (from Config.EnableThreaded) is used.
func IsFolderThreaded(folderName string, defaultEnabled bool) bool {
	cache, err := LoadFolderCache()
	if err != nil || cache.ThreadedFolders == nil {
		return defaultEnabled
	}
	v, ok := cache.ThreadedFolders[folderName]
	if !ok {
		return defaultEnabled
	}
	return v
}

// SetFolderThreaded stores an explicit per-folder threading override.
func SetFolderThreaded(folderName string, threaded bool) error {
	return updateFolderCache(func(cache *FolderCache) bool {
		if cache.ThreadedFolders == nil {
			cache.ThreadedFolders = make(map[string]bool)
		}
		cache.ThreadedFolders[folderName] = threaded
		return true
	})
}

func cachedEmailID(email CachedEmail) string {
	return email.AccountID + ":" + formatUID(email.UID)
}

func formatUID(uid uint32) string {
	return strconv.FormatUint(uint64(uid), 10)
}
