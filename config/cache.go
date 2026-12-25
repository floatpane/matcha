package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CachedEmail stores essential email data for caching.
type CachedEmail struct {
	UID        uint32    `json:"uid"`
	From       string    `json:"from"`
	To         []string  `json:"to"`
	ReplyTo    []string  `json:"reply_to,omitempty"`
	Subject    string    `json:"subject"`
	Date       time.Time `json:"date"`
	MessageID  string    `json:"message_id"`
	InReplyTo  string    `json:"in_reply_to,omitempty"`
	References []string  `json:"references,omitempty"`
	AccountID  string    `json:"account_id"`
	IsRead     bool      `json:"is_read"`
}

// EmailCache stores cached emails for all accounts.
type EmailCache struct {
	Emails    []CachedEmail `json:"emails"`
	UpdatedAt time.Time     `json:"updated_at"`
}

// cacheFile returns the full path to the email cache file.
func cacheFile() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "email_cache.json"), nil
}

// SaveEmailCache saves emails to the cache file.
func SaveEmailCache(cache *EmailCache) error {
	path, err := cacheFile()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	return saveEmailCacheLocked(path, cache)
}

func saveEmailCacheLocked(path string, cache *EmailCache) error {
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

// LoadEmailCache loads emails from the cache file.
func LoadEmailCache() (*EmailCache, error) {
	path, err := cacheFile()
	if err != nil {
		return nil, err
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	var cache EmailCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	return &cache, nil
}

// HasEmailCache checks if a cache file exists.
func HasEmailCache() bool {
	path, err := cacheFile()
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// ClearEmailCache removes the cache file.
func ClearEmailCache() error {
	path, err := cacheFile()
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func removeAccountFromEmailCache(accountID string) error {
	path, err := cacheFile()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	var cache EmailCache
	if found, err := loadJSONForUpdate(path, &cache, true); err != nil || !found {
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
	cache.Emails = filtered
	return saveEmailCacheLocked(path, &cache)
}

// --- Contacts Cache ---

const legacyContactUsageKey = "__legacy__"

// ContactUsage stores per-account contact usage metadata.
type ContactUsage struct {
	LastUsed time.Time `json:"last_used"`
	UseCount int       `json:"use_count"`
}

// Contact stores a contact's name, email address, and per-account usage.
//
// For regular contacts, Email holds a single address and Addresses is empty.
// For mailing-list virtual contacts emitted by SearchContacts, Email is empty
// and Addresses holds the expanded list of recipients. Callers that need to
// distinguish the two cases should check len(Addresses) > 0.
type Contact struct {
	Name      string                  `json:"name"`
	Email     string                  `json:"email"`
	Addresses []string                `json:"addresses,omitempty"`
	Usage     map[string]ContactUsage `json:"usage_by_account"`
}

// UnmarshalJSON accepts both the current usage_by_account format and the
// legacy last_used/use_count fields so old contacts can be migrated.
func (c *Contact) UnmarshalJSON(data []byte) error {
	type contactAlias Contact
	aux := struct {
		*contactAlias
		LastUsed time.Time `json:"last_used"`
		UseCount int       `json:"use_count"`
	}{
		contactAlias: (*contactAlias)(c),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if c.Usage == nil {
		c.Usage = make(map[string]ContactUsage)
	}
	if len(c.Usage) == 0 && (!aux.LastUsed.IsZero() || aux.UseCount > 0) {
		c.Usage[legacyContactUsageKey] = ContactUsage{
			LastUsed: aux.LastUsed,
			UseCount: aux.UseCount,
		}
	}
	return nil
}

// ContactsCache stores all known contacts.
type ContactsCache struct {
	Contacts  []Contact `json:"contacts"`
	UpdatedAt time.Time `json:"updated_at"`
}

// GetContactsCachePath returns the full path to the contacts cache file.
func GetContactsCachePath() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "contacts.json"), nil
}

// SaveContactsCache saves contacts to the cache file.
func SaveContactsCache(cache *ContactsCache) error {
	path, err := GetContactsCachePath()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	return saveContactsCacheLocked(path, cache)
}

func saveContactsCacheLocked(path string, cache *ContactsCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	for i := range cache.Contacts {
		if cache.Contacts[i].Usage == nil {
			cache.Contacts[i].Usage = make(map[string]ContactUsage)
		}
	}
	cache.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return SecureWriteFile(path, data, 0600)
}

// LoadContactsCache loads contacts from the cache file.
func LoadContactsCache() (*ContactsCache, error) {
	path, err := GetContactsCachePath()
	if err != nil {
		return nil, err
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	var cache ContactsCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	return &cache, nil
}

func normalizeContactEmail(email string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(email), ",<>"))
}

// updateContacts runs fn on the contacts cache under the file lock and saves
// the result when fn reports a change. A missing file starts empty; a file
// that cannot be read or decoded is an error, never silently replaced.
func updateContacts(fn func(cache *ContactsCache) (changed bool, err error)) error {
	path, err := GetContactsCachePath()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	cache := &ContactsCache{Contacts: []Contact{}}
	found, err := loadJSONForUpdate(path, cache, false)
	if err != nil {
		return fmt.Errorf("contacts: %w", err)
	}
	if !found {
		cache = &ContactsCache{Contacts: []Contact{}}
	}
	changed, err := fn(cache)
	if err != nil || !changed {
		return err
	}
	return saveContactsCacheLocked(path, cache)
}

// AddContact adds or updates a global contact in the cache.
func AddContact(name, email string) error {
	return AddContactForAccount(name, email, "")
}

// AddContactForAccount adds or updates a contact in the cache for an account.
func AddContactForAccount(name, email, accountID string) error {
	if email == "" {
		return nil
	}

	email = normalizeContactEmail(email)
	name = strings.TrimSpace(name)

	return updateContacts(func(cache *ContactsCache) (bool, error) {
		addContactLocked(cache, name, email, accountID)
		return true, nil
	})
}

func addContactLocked(cache *ContactsCache, name, email, accountID string) {
	// Check if contact exists
	found := false
	for i, c := range cache.Contacts {
		if strings.EqualFold(c.Email, email) {
			// Normalize the stored email to a canonical lowercase form.
			cache.Contacts[i].Email = email
			if cache.Contacts[i].Usage == nil {
				cache.Contacts[i].Usage = make(map[string]ContactUsage)
			}
			usage := cache.Contacts[i].Usage[accountID]
			usage.UseCount++
			usage.LastUsed = time.Now()
			cache.Contacts[i].Usage[accountID] = usage
			// Update name if we have a better one
			if name != "" && (c.Name == "" || c.Name == email) {
				cache.Contacts[i].Name = name
			}
			found = true
			break
		}
	}

	if !found {
		cache.Contacts = append(cache.Contacts, Contact{
			Name:  name,
			Email: email,
			Usage: map[string]ContactUsage{
				accountID: {
					LastUsed: time.Now(),
					UseCount: 1,
				},
			},
		})
	}
}

func contactUsageForAccount(c Contact, accountID string) (ContactUsage, bool) {
	if len(c.Usage) == 0 {
		return ContactUsage{}, accountID == ""
	}
	if accountID != "" {
		if usage, ok := c.Usage[legacyContactUsageKey]; ok {
			return usage, true
		}
		usage, ok := c.Usage[accountID]
		return usage, ok
	}
	var aggregate ContactUsage
	for _, usage := range c.Usage {
		aggregate.UseCount += usage.UseCount
		if usage.LastUsed.After(aggregate.LastUsed) {
			aggregate.LastUsed = usage.LastUsed
		}
	}
	return aggregate, true
}

// ContactAggregateUsage returns a contact's total usage across accounts.
func ContactAggregateUsage(c Contact) ContactUsage {
	usage, _ := contactUsageForAccount(c, "")
	return usage
}

// SearchContacts searches for contacts matching the query across all accounts.
func SearchContacts(query string) []Contact {
	return SearchContactsForAccount(query, "")
}

// SearchContactsForAccount searches for contacts matching the query for an account.
func SearchContactsForAccount(query, accountID string) []Contact {
	cache, err := LoadContactsCache()
	if err != nil {
		return nil
	}

	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}

	var matches []Contact

	// Add mailing lists to matches if they match the query
	settings := loadContactSettings()
	allAccounts := settings.SuggestContactsFromAllAccounts
	for _, list := range settings.MailingLists {
		if strings.Contains(strings.ToLower(list.Name), query) {
			// Convert mailing list to a virtual contact. Addresses are
			// stored in a dedicated slice so the Email field keeps its
			// single-address invariant -- avoids corruption by
			// normalizeContactEmail and exact-match lookups in callers.
			addresses := append([]string(nil), list.Addresses...)
			matches = append(matches, Contact{
				Name:      list.Name,
				Addresses: addresses,
				Usage: map[string]ContactUsage{
					accountID: {
						UseCount: 9999, // Ensure lists appear at the top
						LastUsed: time.Now(),
					},
				},
			})
		}
	}

	// Contacts used with the sending account are offered. When
	// SuggestContactsFromAllAccounts is on, contacts from other accounts
	// follow, ranked by overall use.
	type ranked struct {
		contact  Contact
		own      bool
		useCount int
		lastUsed time.Time
	}
	rankedMatches := make([]ranked, 0, len(matches))
	for _, m := range matches {
		own, _ := contactUsageForAccount(m, accountID)
		rankedMatches = append(rankedMatches, ranked{contact: m, own: true, useCount: own.UseCount, lastUsed: own.LastUsed})
	}
	for _, c := range cache.Contacts {
		if !strings.Contains(strings.ToLower(c.Email), query) &&
			!strings.Contains(strings.ToLower(c.Name), query) {
			continue
		}
		usage, own := contactUsageForAccount(c, accountID)
		if !own {
			if !allAccounts {
				continue
			}
			usage, _ = contactUsageForAccount(c, "")
		}
		rankedMatches = append(rankedMatches, ranked{contact: c, own: own, useCount: usage.UseCount, lastUsed: usage.LastUsed})
	}
	sort.SliceStable(rankedMatches, func(i, j int) bool {
		if rankedMatches[i].own != rankedMatches[j].own {
			return rankedMatches[i].own
		}
		if rankedMatches[i].useCount != rankedMatches[j].useCount {
			return rankedMatches[i].useCount > rankedMatches[j].useCount
		}
		return rankedMatches[i].lastUsed.After(rankedMatches[j].lastUsed)
	})
	matches = make([]Contact, 0, len(rankedMatches))
	for _, r := range rankedMatches {
		matches = append(matches, r.contact)
	}

	// Limit to 5 suggestions
	if len(matches) > 5 {
		matches = matches[:5]
	}

	return matches
}

// contactSettings are the settings a contact search depends on.
type contactSettings struct {
	MailingLists                   []MailingList `json:"mailing_lists"`
	SuggestContactsFromAllAccounts bool          `json:"suggest_contacts_from_all_accounts"`
}

// loadContactSettings reads only these settings. A search runs for every
// letter typed into To, and LoadConfig would ask the keyring or pass_cmd for
// the password of every account each time.
func loadContactSettings() contactSettings {
	var settings contactSettings
	path, err := configFile()
	if err != nil {
		return settings
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return settings
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return contactSettings{}
	}
	return settings
}

// MigrateContactsCacheUsage expands legacy global contact usage to all accounts.
func MigrateContactsCacheUsage(accountIDs []string) error {
	path, err := GetContactsCachePath()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	var cache ContactsCache
	found, err := loadJSONForUpdate(path, &cache, false)
	if err != nil || !found {
		return err // nothing to migrate when there is no contacts file yet
	}

	changed := false
	for i := range cache.Contacts {
		if cache.Contacts[i].Usage == nil {
			cache.Contacts[i].Usage = make(map[string]ContactUsage)
			changed = true
		}
		legacyUsage, hasLegacy := cache.Contacts[i].Usage[legacyContactUsageKey]
		if !hasLegacy {
			continue
		}
		delete(cache.Contacts[i].Usage, legacyContactUsageKey)
		for _, accountID := range accountIDs {
			if accountID == "" {
				continue
			}
			if _, ok := cache.Contacts[i].Usage[accountID]; !ok {
				cache.Contacts[i].Usage[accountID] = legacyUsage
			}
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return saveContactsCacheLocked(path, &cache)
}

// GetNamedContacts returns all contacts with an explicit name, sorted alphabetically.
func GetNamedContacts() []Contact {
	cache, err := LoadContactsCache()
	if err != nil {
		return nil
	}
	var result []Contact
	for _, c := range cache.Contacts {
		name := strings.TrimSpace(c.Name)
		if name != "" && !strings.EqualFold(name, c.Email) {
			result = append(result, c)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result
}

// SearchUnnamedContacts returns up to 5 contacts without an explicit name,
// matching query against the email field, sorted by usage. Used for email
// field autofill in the contact editor.
func SearchUnnamedContacts(query string) []Contact {
	cache, err := LoadContactsCache()
	if err != nil {
		return nil
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	var matches []Contact
	for _, c := range cache.Contacts {
		name := strings.TrimSpace(c.Name)
		isUnnamed := name == "" || strings.EqualFold(name, c.Email)
		if !isUnnamed {
			continue
		}
		if strings.Contains(strings.ToLower(c.Email), query) {
			matches = append(matches, c)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		left := ContactAggregateUsage(matches[i])
		right := ContactAggregateUsage(matches[j])
		if left.UseCount != right.UseCount {
			return left.UseCount > right.UseCount
		}
		return left.LastUsed.After(right.LastUsed)
	})
	if len(matches) > 5 {
		matches = matches[:5]
	}
	return matches
}

// DeleteContact removes the contact with the given email from the cache.
func DeleteContact(email string) error {
	email = normalizeContactEmail(email)
	return updateExistingContacts(func(cache *ContactsCache) (bool, error) {
		filtered := cache.Contacts[:0]
		for _, c := range cache.Contacts {
			if !strings.EqualFold(c.Email, email) {
				filtered = append(filtered, c)
			}
		}
		cache.Contacts = filtered
		return true, nil
	})
}

// updateExistingContacts is updateContacts for operations that need an
// existing contacts file (a missing file is reported as an error).
func updateExistingContacts(fn func(cache *ContactsCache) (bool, error)) error {
	path, err := GetContactsCachePath()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	var cache ContactsCache
	found, err := loadJSONForUpdate(path, &cache, false)
	if err != nil {
		return err
	}
	if !found {
		return &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	changed, err := fn(&cache)
	if err != nil || !changed {
		return err
	}
	return saveContactsCacheLocked(path, &cache)
}

// UpdateContact updates the name and email of an existing contact identified
// by originalEmail. Returns an error if the contact is not found or if the
// new email collides with a different existing contact.
func UpdateContact(originalEmail, newName, newEmail string) error {
	originalEmail = normalizeContactEmail(originalEmail)
	newEmail = normalizeContactEmail(newEmail)
	newName = strings.TrimSpace(newName)

	return updateExistingContacts(func(cache *ContactsCache) (bool, error) {
		if !strings.EqualFold(originalEmail, newEmail) {
			for _, c := range cache.Contacts {
				if strings.EqualFold(c.Email, newEmail) {
					return false, errors.New("a contact with that email already exists")
				}
			}
		}

		for i, c := range cache.Contacts {
			if strings.EqualFold(c.Email, originalEmail) {
				cache.Contacts[i].Name = newName
				cache.Contacts[i].Email = newEmail
				return true, nil
			}
		}
		return false, errors.New("contact not found")
	})
}

func removeAccountFromContactsCache(accountID string) error {
	return updateContacts(func(cache *ContactsCache) (bool, error) {
		changed := false
		filtered := cache.Contacts[:0]
		for _, contact := range cache.Contacts {
			if _, ok := contact.Usage[accountID]; ok {
				delete(contact.Usage, accountID)
				changed = true
			}
			if len(contact.Usage) > 0 {
				filtered = append(filtered, contact)
			} else {
				changed = true
			}
		}
		cache.Contacts = filtered
		return changed, nil
	})
}

// --- Drafts Cache ---

// ForwardedAttachment is an attachment carried over from a forwarded email.
// Data is held in memory so the draft survives without the original file.
type ForwardedAttachment struct {
	Filename  string `json:"filename"`
	MIMEType  string `json:"mime_type,omitempty"`
	ContentID string `json:"content_id,omitempty"` // without angle brackets; set together with Inline
	Inline    bool   `json:"inline,omitempty"`
	Data      []byte `json:"data,omitempty"`
	// Err is set when the attachment could not be loaded from the server.
	// Sending is blocked until it is removed or the forward is retried.
	Err string `json:"err,omitempty"`
}

// ForwardedMessage is the original message appended to a forward. It is kept
// out of the editable body so its HTML is not run through Markdown.
type ForwardedMessage struct {
	HeaderHTML  string                `json:"header_html"`
	HeaderText  string                `json:"header_text"`
	HTML        string                `json:"html,omitempty"` // original HTML body, or the escaped plain-text body
	Text        string                `json:"text,omitempty"` // plain-text version of the original
	Attachments []ForwardedAttachment `json:"attachments,omitempty"`
}

// Draft stores a saved email draft.
type Draft struct {
	ID              string            `json:"id"`
	To              string            `json:"to"`
	Cc              string            `json:"cc,omitempty"`
	Bcc             string            `json:"bcc,omitempty"`
	Subject         string            `json:"subject"`
	Body            string            `json:"body"`
	AttachmentPaths []string          `json:"attachment_paths,omitempty"`
	AccountID       string            `json:"account_id"`
	FromOverride    string            `json:"from_override,omitempty"`
	InReplyTo       string            `json:"in_reply_to,omitempty"`
	References      []string          `json:"references,omitempty"`
	QuotedText      string            `json:"quoted_text,omitempty"`
	SignSMIME       bool              `json:"sign_smime,omitempty"`
	EncryptSMIME    bool              `json:"encrypt_smime,omitempty"`
	SignPGP         bool              `json:"sign_pgp,omitempty"`
	EncryptPGP      bool              `json:"encrypt_pgp,omitempty"`
	Forwarded       *ForwardedMessage `json:"forwarded,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// DraftsCache stores all saved drafts.
type DraftsCache struct {
	Drafts    []Draft   `json:"drafts"`
	UpdatedAt time.Time `json:"updated_at"`
}

// draftsFile returns the full path to the drafts cache file.
func draftsFile() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "drafts.json"), nil
}

// SaveDraftsCache saves drafts to the cache file.
func SaveDraftsCache(cache *DraftsCache) error {
	path, err := draftsFile()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	return saveDraftsCacheLocked(path, cache)
}

func saveDraftsCacheLocked(path string, cache *DraftsCache) error {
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

// LoadDraftsCache loads drafts from the cache file.
func LoadDraftsCache() (*DraftsCache, error) {
	path, err := draftsFile()
	if err != nil {
		return nil, err
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	var cache DraftsCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	return &cache, nil
}

// updateDrafts runs fn on the drafts cache under the file lock and saves the
// result. requireFile makes a missing file an error. A file that cannot be
// read or decoded is always an error, never silently replaced.
func updateDrafts(requireFile bool, fn func(cache *DraftsCache) bool) error {
	path, err := draftsFile()
	if err != nil {
		return err
	}
	defer lockFile(path)()
	cache := &DraftsCache{Drafts: []Draft{}}
	found, err := loadJSONForUpdate(path, cache, false)
	if err != nil {
		return fmt.Errorf("drafts: %w", err)
	}
	if !found {
		if requireFile {
			return &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		}
		cache = &DraftsCache{Drafts: []Draft{}}
	}
	if !fn(cache) {
		return nil
	}
	return saveDraftsCacheLocked(path, cache)
}

// SaveDraft saves or updates a draft.
func SaveDraft(draft Draft) error {
	return updateDrafts(false, func(cache *DraftsCache) bool {
		saveDraftLocked(cache, draft)
		return true
	})
}

func saveDraftLocked(cache *DraftsCache, draft Draft) {
	draft.UpdatedAt = time.Now()

	// Check if draft exists (update) or is new
	found := false
	for i, d := range cache.Drafts {
		if d.ID == draft.ID {
			cache.Drafts[i] = draft
			found = true
			break
		}
	}

	if !found {
		if draft.CreatedAt.IsZero() {
			draft.CreatedAt = time.Now()
		}
		cache.Drafts = append(cache.Drafts, draft)
	}
}

// DeleteDraft removes a draft by ID.
func DeleteDraft(id string) error {
	return updateDrafts(true, func(cache *DraftsCache) bool {
		var filtered []Draft
		for _, d := range cache.Drafts {
			if d.ID != id {
				filtered = append(filtered, d)
			}
		}
		cache.Drafts = filtered
		return true
	})
}

// GetDraft retrieves a draft by ID.
func GetDraft(id string) *Draft {
	cache, err := LoadDraftsCache()
	if err != nil {
		return nil
	}

	for _, d := range cache.Drafts {
		if d.ID == id {
			return &d
		}
	}
	return nil
}

// GetAllDrafts retrieves all drafts sorted by update time (newest first).
func GetAllDrafts() []Draft {
	cache, err := LoadDraftsCache()
	if err != nil {
		return nil
	}

	drafts := cache.Drafts
	sort.Slice(drafts, func(i, j int) bool {
		return drafts[i].UpdatedAt.After(drafts[j].UpdatedAt)
	})

	return drafts
}

// HasDrafts checks if there are any saved drafts.
func HasDrafts() bool {
	cache, err := LoadDraftsCache()
	if err != nil {
		return false
	}
	return len(cache.Drafts) > 0
}

func removeAccountFromDraftsCache(accountID string) error {
	return updateDrafts(false, func(cache *DraftsCache) bool {
		filtered := cache.Drafts[:0]
		for _, draft := range cache.Drafts {
			if draft.AccountID != accountID {
				filtered = append(filtered, draft)
			}
		}
		if len(filtered) == len(cache.Drafts) {
			return false
		}
		cache.Drafts = filtered
		return true
	})
}

// --- Email Body Cache ---

// CachedAttachment stores attachment metadata and, for inline attachments,
// the decoded payload needed to render CID images.
type CachedAttachment struct {
	Filename         string `json:"filename"`
	PartID           string `json:"part_id"`
	Encoding         string `json:"encoding,omitempty"`
	MIMEType         string `json:"mime_type,omitempty"`
	ContentID        string `json:"content_id,omitempty"`
	Inline           bool   `json:"inline,omitempty"`
	IsSMIMESignature bool   `json:"is_smime_signature,omitempty"`
	SMIMEVerified    bool   `json:"smime_verified,omitempty"`
	IsSMIMEEncrypted bool   `json:"is_smime_encrypted,omitempty"`
	IsPGPSignature   bool   `json:"is_pgp_signature,omitempty"`
	PGPVerified      bool   `json:"pgp_verified,omitempty"`
	IsPGPEncrypted   bool   `json:"is_pgp_encrypted,omitempty"`
	IsCalendarInvite bool   `json:"is_calendar_invite,omitempty"`
	CalendarData     []byte `json:"calendar_data,omitempty"` // Raw .ics data for calendar invites
	Data             []byte `json:"data,omitempty"`          // Decoded payload for inline attachments (e.g. CID images)
}

// bodyVersion goes up when emails are read in a better way. Those cached before
// that are fetched again.
const bodyVersion = 1

// CachedEmailBody stores the body and attachment metadata for a single email.
type CachedEmailBody struct {
	UID            uint32             `json:"uid"`
	AccountID      string             `json:"account_id"`
	Body           string             `json:"body"`
	BodyMIMEType   string             `json:"body_mime_type,omitempty"` // empty for cache rows written before MIME-type tracking; renderer falls back to legacy markdown→HTML pre-pass
	Attachments    []CachedAttachment `json:"attachments,omitempty"`
	Version        int                `json:"version,omitempty"` // the bodyVersion it was read with
	CachedAt       time.Time          `json:"cached_at"`
	LastAccessedAt time.Time          `json:"last_accessed_at"`
	SizeBytes      int                `json:"size_bytes"`
}

// EmailBodyCache stores cached email bodies for a folder.
type EmailBodyCache struct {
	FolderName string            `json:"folder_name"`
	Bodies     []CachedEmailBody `json:"bodies"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// bodyCacheDir returns the directory for body cache files.
func bodyCacheDir() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "email_bodies"), nil
}

// bodyBacheFile returns the file path for a folder's body cache.
func bodyCacheFile(folderName string) (string, error) {
	dir, err := bodyCacheDir()
	if err != nil {
		return "", err
	}
	safe := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(folderName)
	return filepath.Join(dir, safe+".json"), nil
}

// LoadEmailBodyCache loads the body cache for a folder.
func LoadEmailBodyCache(folderName string) (*EmailBodyCache, error) {
	path, err := bodyCacheFile(folderName)
	if err != nil {
		return nil, err
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	var cache EmailBodyCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	return &cache, nil
}

func writeBodyCacheFile(path string, cache *EmailBodyCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	cache.UpdatedAt = time.Now()
	data, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	return SecureWriteFile(path, data, 0600)
}

// updateBodyCacheFile runs fn on a folder's body cache under the file lock.
// fn returns whether the file changed; a cache left without bodies is
// removed. A body cache that cannot be decoded is discarded (it is only a
// cache), unless the vault is locked.
func updateBodyCacheFile(folderName string, fn func(cache *EmailBodyCache) bool) error {
	path, err := bodyCacheFile(folderName)
	if err != nil {
		return err
	}
	defer lockFile(path)()
	cache := &EmailBodyCache{FolderName: folderName}
	found, err := loadJSONForUpdate(path, cache, true)
	if err != nil {
		return err
	}
	if !found {
		cache = &EmailBodyCache{FolderName: folderName}
	}
	if !fn(cache) {
		return nil
	}
	if len(cache.Bodies) == 0 {
		if !found {
			return nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeBodyCacheFile(path, cache)
}

// GetCachedEmailBody returns the cached body for a specific email, or nil if
// not cached. It never touches the disk; the access time it records is
// persisted lazily (see FlushEmailBodyCache).
func GetCachedEmailBody(folderName string, uid uint32, accountID string, threshold int) *CachedEmailBody {
	lru := GetLRUInstance(threshold)
	body := lru.Get(folderName, uid, accountID)
	if body != nil && body.Version != bodyVersion {
		return nil
	}
	return body
}

func calculateEmailBodySize(body *CachedEmailBody) int {
	size := len(body.Body)
	for _, att := range body.Attachments {
		size += len(att.Filename)
		size += len(att.PartID)
		size += len(att.Encoding)
		size += len(att.MIMEType)
		size += len(att.ContentID)
		size += len(att.CalendarData)
		size += len(att.Data)
	}
	return size
}

// SaveEmailBody saves or updates a cached email body for a folder.
func SaveEmailBody(folderName string, body CachedEmailBody, threshold int) error {
	body.Version = bodyVersion
	body.CachedAt = time.Now()
	body.SizeBytes = calculateEmailBodySize(&body)

	lru := GetLRUInstance(threshold)
	lru.Put(folderName, body.UID, body.AccountID, &body)

	return nil
}

// FlushEmailBodyCache persists access times recorded by GetCachedEmailBody.
// Call it on shutdown; it is a no-op when the cache was never used.
func FlushEmailBodyCache() {
	lruMu.Lock()
	l := lru
	lruMu.Unlock()
	if l != nil {
		l.flushAccessTimes()
	}
}

// PruneEmailBodyCacheByAccount removes the cached bodies of folderName that no
// longer exist on the server. valid maps account ID -> UIDs still present in
// the folder; UIDs are only unique per account, so both are needed. Accounts
// that are absent from valid (e.g. whose fetch failed) are left untouched.
func PruneEmailBodyCacheByAccount(folderName string, valid map[string]map[uint32]bool, threshold int) error {
	keep := func(uid uint32, accountID string) bool {
		uids, covered := valid[accountID]
		return !covered || uids[uid]
	}
	return GetLRUInstance(threshold).pruneFolder(folderName, keep)
}

// PruneEmailBodyCache removes cached bodies for emails that are no longer in the folder.
// validUIDs is a map of UID -> AccountID for emails still present.
//
// Prefer PruneEmailBodyCacheByAccount: a UID-keyed map cannot represent two
// accounts that share a UID (normal for IMAP), so one of them used to lose its
// cached bodies on every fetch. Accounts that do not appear in validUIDs are
// left untouched.
func PruneEmailBodyCache(folderName string, validUIDs map[uint32]string, threshold int) error {
	valid := make(map[string]map[uint32]bool)
	for uid, accountID := range validUIDs {
		if valid[accountID] == nil {
			valid[accountID] = make(map[uint32]bool)
		}
		valid[accountID][uid] = true
	}
	return PruneEmailBodyCacheByAccount(folderName, valid, threshold)
}

func removeAccountFromEmailBodyCaches(accountID string) error {
	lruMu.Lock()
	l := lru
	lruMu.Unlock()
	if l != nil {
		l.removeAccount(accountID)
	}

	dir, err := bodyCacheDir()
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
		path := filepath.Join(dir, entry.Name())
		if err := removeAccountFromBodyFile(path, accountID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func removeAccountFromBodyFile(path, accountID string) error {
	defer lockFile(path)()
	var cache EmailBodyCache
	found, err := loadJSONForUpdate(path, &cache, false)
	if err != nil || !found {
		return err
	}
	filtered := cache.Bodies[:0]
	for _, body := range cache.Bodies {
		if body.AccountID != accountID {
			filtered = append(filtered, body)
		}
	}
	if len(filtered) == len(cache.Bodies) {
		return nil
	}
	if len(filtered) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	cache.Bodies = filtered
	return writeBodyCacheFile(path, &cache)
}

// CleanupAccountCache removes cached data associated with an account.
func CleanupAccountCache(accountID string) error {
	if accountID == "" {
		return nil
	}

	return errors.Join(
		removeAccountFromEmailCache(accountID),
		removeAccountFromFolderCache(accountID),
		removeAccountFromFolderEmailCaches(accountID),
		removeAccountFromEmailBodyCaches(accountID),
		removeAccountFromContactsCache(accountID),
		removeAccountFromDraftsCache(accountID),
	)
}
