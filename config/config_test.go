package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/internal/testhome"
	"github.com/zalando/go-keyring"
)

// TestSaveAndLoadConfig verifies that the config can be saved to and loaded from a file correctly.
func TestSaveAndLoadConfig(t *testing.T) {
	// Use an in-memory mock keyring so tests do not interact with the host OS keyring
	keyring.MockInit()

	// Create a temporary directory for the test to avoid interfering with actual user config.
	tempDir := t.TempDir()

	// Temporarily override the user home directory to our temp directory.
	// This ensures that our config file is written to a predictable, temporary location.
	t.Setenv("HOME", tempDir)

	// Define a sample configuration to save with multiple accounts.
	expectedConfig := &Config{
		Accounts: []Account{
			{
				ID:              "test-id-1",
				Name:            "Test User",
				Email:           "test@example.com",
				Password:        "supersecret",
				ServiceProvider: "gmail",
				SendAsEmail:     "alias@example.com",
				SC:              &SessionCache{},
			},
			{
				ID:              "test-id-2",
				Name:            "Custom User",
				Email:           "custom@example.com",
				Password:        "customsecret",
				ServiceProvider: "custom",
				IMAPServer:      "imap.custom.com",
				IMAPPort:        993,
				SMTPServer:      "smtp.custom.com",
				SMTPPort:        587,
				CatchAll:        true,
				SC:              &SessionCache{},
			},
		},
	}

	// Attempt to save the configuration.
	err := SaveConfig(expectedConfig)
	if err != nil {
		t.Fatalf("SaveConfig() failed: %v", err)
	}

	// Attempt to load the configuration back.
	loadedConfig, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() failed: %v", err)
	}

	// Compare the loaded configuration with the original one.
	// reflect.DeepEqual is used for a deep comparison of the structs.
	if !reflect.DeepEqual(loadedConfig, expectedConfig) {
		t.Errorf("Loaded config does not match expected config.\nGot:  %+v\nWant: %+v", loadedConfig, expectedConfig)
	}
}

// Matcha does not start with a config it cannot load, so the error has to
// lead to the mistake.
func TestLoadConfigErrorsSayWhere(t *testing.T) {
	testhome.Use(t, t.TempDir())
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for data, want := range map[string]string{
		"{\n  \"accounts\": [\n    {\"id\": \"1\"},\n  ]\n}": "line 4: ",
		"{":            "line 1: ",
		`{"theme": 5}`: "theme",
		`{"accounts": [{"name": "Work", "pgp_key_source": "usb"}]}`: `account "Work": invalid pgp_key_source "usb"`,
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), want) {
			t.Errorf("LoadConfig of %s: err = %v; want it to name %s and to contain %q", data, err, path, want)
		}
	}
}

func TestHasSeenSetupGuidePersistence(t *testing.T) {
	keyring.MockInit()
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	cfg := &Config{
		Accounts: []Account{
			{
				ID:              "test-id",
				Name:            "Test",
				Email:           "test@example.com",
				Password:        "secret",
				ServiceProvider: "gmail",
				SC:              &SessionCache{},
			},
		},
		HasSeenSetupGuide: true,
	}

	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig() failed: %v", err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() failed: %v", err)
	}

	if !loaded.HasSeenSetupGuide {
		t.Error("HasSeenSetupGuide should be true after load, got false")
	}
}

// TestAutoLoadRemoteImagesIsOffByDefault checks how the choice to load
// remote images without asking is stored (TestSaveLoadConfigRoundTripsEveryField
// checks that it is kept, in plain and in secure mode): a config file from
// before the option existed loads with it off, and the option is saved as
// auto_load_remote_images while it is on and left out of the file while it
// is off.
func TestAutoLoadRemoteImagesIsOffByDefault(t *testing.T) {
	testhome.Use(t, t.TempDir())
	keyring.MockInit()
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"accounts":[{"id":"a1","email":"a@example.com"}],"disable_images":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() failed: %v", err)
	}
	if cfg.AutoLoadRemoteImages || !cfg.DisableImages {
		t.Fatalf("an old config loaded with auto_load_remote_images %v, disable_images %v", cfg.AutoLoadRemoteImages, cfg.DisableImages)
	}

	for _, on := range []bool{false, true} {
		cfg.AutoLoadRemoteImages = on
		if err := SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
		var saved map[string]any
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &saved) != nil {
			t.Fatalf("the saved config cannot be read (%v): %s", err, data)
		}
		if value, present := saved["auto_load_remote_images"]; present != on || (on && value != true) {
			t.Fatalf("with the option %v the file holds auto_load_remote_images %v (present: %v)", on, value, present)
		}
	}
}

// TestAccountGetIMAPServer tests the logic that determines the IMAP server address.
func TestAccountGetIMAPServer(t *testing.T) {
	testCases := []struct {
		name    string
		account Account
		want    string
	}{
		{"Gmail", Account{ServiceProvider: "gmail"}, "imap.gmail.com"},
		{"iCloud", Account{ServiceProvider: "icloud"}, "imap.mail.me.com"},
		{"Custom", Account{ServiceProvider: "custom", IMAPServer: "imap.custom.com"}, "imap.custom.com"},
		{"Unsupported", Account{ServiceProvider: "yahoo"}, ""},
		{"Empty", Account{ServiceProvider: ""}, ""},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.account.GetIMAPServer()
			if got != tc.want {
				t.Errorf("GetIMAPServer() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestAccountGetSMTPServer tests the logic that determines the SMTP server address.
func TestAccountGetSMTPServer(t *testing.T) {
	testCases := []struct {
		name    string
		account Account
		want    string
	}{
		{"Gmail", Account{ServiceProvider: "gmail"}, "smtp.gmail.com"},
		{"iCloud", Account{ServiceProvider: "icloud"}, "smtp.mail.me.com"},
		{"Custom", Account{ServiceProvider: "custom", SMTPServer: "smtp.custom.com"}, "smtp.custom.com"},
		{"POP3", Account{Protocol: "pop3", SMTPServer: "smtp.custom.com"}, "smtp.custom.com"},
		{"Unsupported", Account{ServiceProvider: "yahoo"}, ""},
		{"Empty", Account{ServiceProvider: ""}, ""},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.account.GetSMTPServer()
			if got != tc.want {
				t.Errorf("GetSMTPServer() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestConfigAddRemoveAccount tests adding and removing accounts from config.
func TestConfigAddRemoveAccount(t *testing.T) {
	// Use an in-memory mock keyring to test the deletion step cleanly
	keyring.MockInit()

	cfg := &Config{}

	// Add an account
	account := Account{
		Name:            "Test",
		Email:           "test@example.com",
		ServiceProvider: "gmail",
	}
	cfg.AddAccount(account)

	if len(cfg.Accounts) != 1 {
		t.Fatalf("Expected 1 account, got %d", len(cfg.Accounts))
	}

	// Check that ID was auto-generated
	if cfg.Accounts[0].ID == "" {
		t.Error("Expected account ID to be auto-generated")
	}

	// Remove the account
	accountID := cfg.Accounts[0].ID
	removed := cfg.RemoveAccount(accountID)
	if !removed {
		t.Error("RemoveAccount should return true when account exists")
	}

	if len(cfg.Accounts) != 0 {
		t.Fatalf("Expected 0 accounts after removal, got %d", len(cfg.Accounts))
	}

	// Try to remove non-existent account
	removed = cfg.RemoveAccount("non-existent")
	if removed {
		t.Error("RemoveAccount should return false for non-existent account")
	}
}

// A keyring that does not work used to lose passwords without a word.
func TestSaveConfigReportsPasswordsTheKeyringRefused(t *testing.T) {
	testhome.Use(t, t.TempDir())
	keyring.MockInitWithError(errors.New("no Secret Service"))
	t.Cleanup(keyring.MockInit)
	cfg := &Config{Accounts: []Account{
		{ID: "1", Email: "me@example.com", Password: "secret", SMTPPassword: "secret"},
		{ID: "2", Email: "cmd@example.com", Password: "secret", PassCmd: "echo secret"},
	}}
	err := SaveConfig(cfg)
	if !errors.Is(err, ErrKeyring) {
		t.Fatalf("SaveConfig: err = %v, want ErrKeyring", err)
	}
	if want := "of me@example.com: no Secret Service"; !strings.HasSuffix(err.Error(), want) {
		t.Errorf("err = %q, want it to end with %q", err, want)
	}
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Accounts) != 2 {
		t.Errorf("%d accounts saved, want both", len(loaded.Accounts))
	}
}

// The passwords an old version, or the user, left in config.json used to be
// deleted there although the keyring had not taken them.
func TestPlainPasswordsStayUntilTheKeyringTakesThem(t *testing.T) {
	testhome.Use(t, t.TempDir())
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	plain := `{"accounts":[{"id":"1","email":"me@example.com","password":"imap-secret","smtp_password":"smtp-secret"}]}`
	if err := os.WriteFile(path, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	load := func() *Config {
		t.Helper()
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if acc := cfg.Accounts[0]; acc.Password != "imap-secret" || acc.SMTPPassword != "smtp-secret" {
			t.Fatalf("passwords = %q, %q", acc.Password, acc.SMTPPassword)
		}
		return cfg
	}

	keyring.MockInitWithError(errors.New("keyring is locked"))
	t.Cleanup(keyring.MockInit)
	load()
	cfg := load() // the next start

	// Saving something else keeps them, but writes no other password.
	cfg.Theme = "Rose"
	cfg.AddAccount(Account{ID: "2", Email: "new@example.com", Password: "new-secret"})
	if err := SaveConfig(cfg); !errors.Is(err, ErrKeyring) {
		t.Errorf("SaveConfig: err = %v, want ErrKeyring", err)
	}
	if saved := load(); saved.Theme != "Rose" || len(saved.Accounts) != 2 {
		t.Errorf("saved config = %+v, want the theme and both accounts", saved)
	}
	if got, err := os.ReadFile(path); err != nil || strings.Contains(string(got), "new-secret") {
		t.Errorf("config.json = %s, %v; want no new password in plain text", got, err)
	}

	keyring.MockInit()
	load()
	if got, err := os.ReadFile(path); err != nil || strings.Contains(string(got), "secret") {
		t.Fatalf("config.json = %s, %v; want the passwords moved to the keyring", got, err)
	}
	load()
}

// The SMTP password of a removed account used to stay, and was used again
// when the address was added later.
func TestRemoveAccountDeletesItsPasswords(t *testing.T) {
	testhome.Use(t, t.TempDir())
	keyring.MockInit()
	cfg := &Config{Accounts: []Account{
		{ID: "1", Email: "me@example.com", Password: "secret", SMTPPassword: "secret", PGPKeySource: "yubikey", PGPPIN: "123456"},
		{ID: "2", Email: "other@example.com", Password: "secret"},
	}}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.RemoveAccount("1")
	left, err := keyring.ListUsers(keyringServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(left, []string{"other@example.com"}) {
		t.Errorf("the keyring still has %v", left)
	}
}

// TestConfigGetAccountByID tests retrieving accounts by ID.
func TestConfigGetAccountByID(t *testing.T) {
	cfg := &Config{
		Accounts: []Account{
			{ID: "id-1", Email: "test1@example.com"},
			{ID: "id-2", Email: "test2@example.com"},
		},
	}

	account := cfg.GetAccountByID("id-1")
	if account == nil {
		t.Fatal("Expected to find account with id-1")
	}
	if account.Email != "test1@example.com" {
		t.Errorf("Expected email test1@example.com, got %s", account.Email)
	}

	// Non-existent ID
	account = cfg.GetAccountByID("non-existent")
	if account != nil {
		t.Error("Expected nil for non-existent account ID")
	}
}

// TestConfigGetAccountByEmail tests retrieving accounts by email.
func TestConfigGetAccountByEmail(t *testing.T) {
	cfg := &Config{
		Accounts: []Account{
			{ID: "id-1", Email: "test1@example.com"},
			{ID: "id-2", Email: "test2@example.com"},
		},
	}

	account := cfg.GetAccountByEmail("test2@example.com")
	if account == nil {
		t.Fatal("Expected to find account with test2@example.com")
	}
	if account.ID != "id-2" {
		t.Errorf("Expected ID id-2, got %s", account.ID)
	}

	// Non-existent email
	account = cfg.GetAccountByEmail("nonexistent@example.com")
	if account != nil {
		t.Error("Expected nil for non-existent account email")
	}
}

func TestAddContactNormalizesEmailAndDeduplicates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if err := AddContactForAccount("Alice", "Alice@Example.com", "account-1"); err != nil {
		t.Fatalf("AddContactForAccount() failed: %v", err)
	}
	if err := AddContactForAccount("", "alice@example.com", "account-1"); err != nil {
		t.Fatalf("AddContactForAccount() failed: %v", err)
	}

	cache, err := LoadContactsCache()
	if err != nil {
		t.Fatalf("LoadContactsCache() failed: %v", err)
	}

	if len(cache.Contacts) != 1 {
		t.Fatalf("Expected 1 contact after deduplication, got %d", len(cache.Contacts))
	}

	contact := cache.Contacts[0]
	if contact.Email != "alice@example.com" {
		t.Errorf("Expected normalized email alice@example.com, got %s", contact.Email)
	}
	usage := contact.Usage["account-1"]
	if usage.UseCount != 2 {
		t.Errorf("Expected UseCount 2 after duplicate add, got %d", usage.UseCount)
	}
}

func TestMigrateContactsCacheUsageExpandsLegacyUsage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	lastUsed := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	path, err := GetContactsCachePath()
	if err != nil {
		t.Fatalf("GetContactsCachePath() failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatalf("MkdirAll() failed: %v", err)
	}
	legacyJSON := `{"contacts":[{"name":"Alice","email":"alice@example.com","last_used":"` + lastUsed.Format(time.RFC3339) + `","use_count":7}]}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0600); err != nil {
		t.Fatalf("WriteFile() failed: %v", err)
	}

	if err := MigrateContactsCacheUsage([]string{"account-1", "account-2"}); err != nil {
		t.Fatalf("MigrateContactsCacheUsage() failed: %v", err)
	}

	cache, err := LoadContactsCache()
	if err != nil {
		t.Fatalf("LoadContactsCache() failed: %v", err)
	}
	if len(cache.Contacts) != 1 {
		t.Fatalf("Expected 1 contact, got %d", len(cache.Contacts))
	}
	for _, accountID := range []string{"account-1", "account-2"} {
		usage, ok := cache.Contacts[0].Usage[accountID]
		if !ok {
			t.Fatalf("Expected usage for %s", accountID)
		}
		if usage.UseCount != 7 || !usage.LastUsed.Equal(lastUsed) {
			t.Fatalf("Unexpected usage for %s: %+v", accountID, usage)
		}
	}
	if _, ok := cache.Contacts[0].Usage[legacyContactUsageKey]; ok {
		t.Fatal("Legacy usage key should be removed after migration")
	}
}

func TestSearchContactsForAccountFiltersAndSortsByUsage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	now := time.Now()
	cache := &ContactsCache{Contacts: []Contact{
		{
			Name:  "Alice",
			Email: "alice@example.com",
			Usage: map[string]ContactUsage{
				"account-1": {UseCount: 1, LastUsed: now},
			},
		},
		{
			Name:  "Alicia",
			Email: "alicia@example.com",
			Usage: map[string]ContactUsage{
				"account-2": {UseCount: 9, LastUsed: now.Add(time.Hour)},
			},
		},
		{
			Name:  "Alina",
			Email: "alina@example.com",
			Usage: map[string]ContactUsage{
				"account-1": {UseCount: 3, LastUsed: now.Add(-time.Hour)},
			},
		},
	}}
	if err := SaveContactsCache(cache); err != nil {
		t.Fatalf("SaveContactsCache() failed: %v", err)
	}

	// By default only contacts of the sending account are offered.
	matches := SearchContactsForAccount("ali", "account-1")
	if len(matches) != 2 {
		t.Fatalf("Expected 2 account-1 matches, got %d", len(matches))
	}
	if matches[0].Email != "alina@example.com" {
		t.Fatalf("Expected highest account-1 usage first, got %s", matches[0].Email)
	}

	// With the option on, contacts of the sending account come first, then
	// contacts from other accounts, even when those are used far more often.
	if err := SaveConfig(&Config{SuggestContactsFromAllAccounts: true}); err != nil {
		t.Fatalf("SaveConfig() failed: %v", err)
	}
	matches = SearchContactsForAccount("ali", "account-1")
	if len(matches) != 3 {
		t.Fatalf("Expected 3 matches, got %d", len(matches))
	}
	want := []string{"alina@example.com", "alice@example.com", "alicia@example.com"}
	for i, email := range want {
		if matches[i].Email != email {
			t.Fatalf("matches[%d] = %s, want %s", i, matches[i].Email, email)
		}
	}
}

// A search runs for every letter typed into To, so it must not run the
// accounts' pass_cmd, which can take long or ask the user for something.
func TestSearchContactsAsksForNoPassword(t *testing.T) {
	isolateHome(t)
	t.Chdir(t.TempDir())
	err := SaveConfig(&Config{
		Accounts:     []Account{{ID: "a1", Email: "me@example.com", PassCmd: "echo secret | tee asked"}},
		MailingLists: []MailingList{{Name: "Team", Addresses: []string{"ann@example.com"}}},
	})
	if err == nil {
		err = AddContactForAccount("Tea Shop", "tea@example.com", "a1")
	}
	if err != nil {
		t.Fatal(err)
	}
	if matches := SearchContactsForAccount("tea", "a1"); len(matches) != 2 || matches[0].Name != "Team" {
		t.Fatalf("matches = %+v, want the mailing list and the contact", matches)
	}
	if _, err := os.Stat("asked"); err == nil {
		t.Error("the search ran pass_cmd")
	}
}

func TestCleanupAccountCacheRemovesOnlyTargetAccountData(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	now := time.Now()
	emailFor := func(accountID string, uid uint32) CachedEmail {
		return CachedEmail{
			UID:       uid,
			From:      accountID + "@example.com",
			Subject:   "subject",
			Date:      now,
			AccountID: accountID,
		}
	}

	if err := SaveEmailCache(&EmailCache{Emails: []CachedEmail{
		emailFor("account-1", 1),
		emailFor("account-2", 2),
	}}); err != nil {
		t.Fatalf("SaveEmailCache() failed: %v", err)
	}
	if err := SaveFolderCache(&FolderCache{Accounts: []CachedFolders{
		{AccountID: "account-1", Folders: []string{"INBOX"}},
		{AccountID: "account-2", Folders: []string{"INBOX", "Sent"}},
	}}); err != nil {
		t.Fatalf("SaveFolderCache() failed: %v", err)
	}
	if err := SaveFolderEmailCache("INBOX", []CachedEmail{
		emailFor("account-1", 1),
		emailFor("account-2", 2),
	}); err != nil {
		t.Fatalf("SaveFolderEmailCache(INBOX) failed: %v", err)
	}
	if err := SaveFolderEmailCache("OnlyDeleted", []CachedEmail{
		emailFor("account-1", 3),
	}); err != nil {
		t.Fatalf("SaveFolderEmailCache(OnlyDeleted) failed: %v", err)
	}
	if err := SaveDraftsCache(&DraftsCache{Drafts: []Draft{
		{ID: "draft-1", AccountID: "account-1", Subject: "delete"},
		{ID: "draft-2", AccountID: "account-2", Subject: "keep"},
	}}); err != nil {
		t.Fatalf("SaveDraftsCache() failed: %v", err)
	}
	if err := SaveContactsCache(&ContactsCache{Contacts: []Contact{
		{
			Name:  "Shared",
			Email: "shared@example.com",
			Usage: map[string]ContactUsage{
				"account-1": {UseCount: 1, LastUsed: now},
				"account-2": {UseCount: 2, LastUsed: now},
			},
		},
		{
			Name:  "Only Deleted",
			Email: "deleted@example.com",
			Usage: map[string]ContactUsage{
				"account-1": {UseCount: 1, LastUsed: now},
			},
		},
	}}); err != nil {
		t.Fatalf("SaveContactsCache() failed: %v", err)
	}
	if err := SaveEmailBody("INBOX", CachedEmailBody{
		UID:       1,
		AccountID: "account-1",
		Body:      "delete",
	}, 1<<20); err != nil {
		t.Fatalf("SaveEmailBody(account-1) failed: %v", err)
	}
	if err := SaveEmailBody("INBOX", CachedEmailBody{
		UID:       2,
		AccountID: "account-2",
		Body:      "keep",
	}, 1<<20); err != nil {
		t.Fatalf("SaveEmailBody(account-2) failed: %v", err)
	}
	if err := SaveEmailBody("OnlyDeleted", CachedEmailBody{
		UID:       3,
		AccountID: "account-1",
		Body:      "delete",
	}, 1<<20); err != nil {
		t.Fatalf("SaveEmailBody(OnlyDeleted) failed: %v", err)
	}

	if err := CleanupAccountCache("account-1"); err != nil {
		t.Fatalf("CleanupAccountCache() failed: %v", err)
	}

	emailCache, err := LoadEmailCache()
	if err != nil {
		t.Fatalf("LoadEmailCache() failed: %v", err)
	}
	if len(emailCache.Emails) != 1 || emailCache.Emails[0].AccountID != "account-2" {
		t.Fatalf("Unexpected email cache after cleanup: %+v", emailCache.Emails)
	}

	folderCache, err := LoadFolderCache()
	if err != nil {
		t.Fatalf("LoadFolderCache() failed: %v", err)
	}
	if len(folderCache.Accounts) != 1 || folderCache.Accounts[0].AccountID != "account-2" {
		t.Fatalf("Unexpected folder cache after cleanup: %+v", folderCache.Accounts)
	}

	folderEmails, err := LoadFolderEmailCache("INBOX")
	if err != nil {
		t.Fatalf("LoadFolderEmailCache(INBOX) failed: %v", err)
	}
	if len(folderEmails) != 1 || folderEmails[0].AccountID != "account-2" {
		t.Fatalf("Unexpected folder emails after cleanup: %+v", folderEmails)
	}
	onlyDeletedFolderPath, err := folderEmailCacheFile("OnlyDeleted")
	if err != nil {
		t.Fatalf("folderEmailCacheFile() failed: %v", err)
	}
	if _, err := os.Stat(onlyDeletedFolderPath); !os.IsNotExist(err) {
		t.Fatalf("Expected folder email cache with only deleted account to be removed, stat err=%v", err)
	}

	draftsCache, err := LoadDraftsCache()
	if err != nil {
		t.Fatalf("LoadDraftsCache() failed: %v", err)
	}
	if len(draftsCache.Drafts) != 1 || draftsCache.Drafts[0].AccountID != "account-2" {
		t.Fatalf("Unexpected drafts after cleanup: %+v", draftsCache.Drafts)
	}

	contactsCache, err := LoadContactsCache()
	if err != nil {
		t.Fatalf("LoadContactsCache() failed: %v", err)
	}
	if len(contactsCache.Contacts) != 1 || contactsCache.Contacts[0].Email != "shared@example.com" {
		t.Fatalf("Unexpected contacts after cleanup: %+v", contactsCache.Contacts)
	}
	if _, ok := contactsCache.Contacts[0].Usage["account-1"]; ok {
		t.Fatal("Deleted account usage should be removed from shared contact")
	}
	if _, ok := contactsCache.Contacts[0].Usage["account-2"]; !ok {
		t.Fatal("Remaining account usage should stay on shared contact")
	}

	bodyCache, err := LoadEmailBodyCache("INBOX")
	if err != nil {
		t.Fatalf("LoadEmailBodyCache(INBOX) failed: %v", err)
	}
	if len(bodyCache.Bodies) != 1 || bodyCache.Bodies[0].AccountID != "account-2" {
		t.Fatalf("Unexpected body cache after cleanup: %+v", bodyCache.Bodies)
	}
	onlyDeletedBodyPath, err := bodyCacheFile("OnlyDeleted")
	if err != nil {
		t.Fatalf("bodyCacheFile() failed: %v", err)
	}
	if _, err := os.Stat(onlyDeletedBodyPath); !os.IsNotExist(err) {
		t.Fatalf("Expected body cache with only deleted account to be removed, stat err=%v", err)
	}
}

// TestConfigHasAccounts tests the HasAccounts method.
func TestConfigHasAccounts(t *testing.T) {
	cfg := &Config{}
	if cfg.HasAccounts() {
		t.Error("Expected HasAccounts to return false for empty config")
	}

	cfg.AddAccount(Account{Email: "test@example.com"})
	if !cfg.HasAccounts() {
		t.Error("Expected HasAccounts to return true after adding account")
	}
}

// TestAccountGetPorts tests the port retrieval methods.
func TestAccountGetPorts(t *testing.T) {
	// Gmail account should use default ports
	gmailAccount := Account{ServiceProvider: "gmail"}
	if gmailAccount.GetIMAPPort() != 993 {
		t.Errorf("Expected Gmail IMAP port 993, got %d", gmailAccount.GetIMAPPort())
	}
	if gmailAccount.GetSMTPPort() != 587 {
		t.Errorf("Expected Gmail SMTP port 587, got %d", gmailAccount.GetSMTPPort())
	}

	// Custom account with custom ports
	customAccount := Account{
		ServiceProvider: "custom",
		IMAPPort:        1993,
		SMTPPort:        1587,
	}
	if customAccount.GetIMAPPort() != 1993 {
		t.Errorf("Expected custom IMAP port 1993, got %d", customAccount.GetIMAPPort())
	}
	if customAccount.GetSMTPPort() != 1587 {
		t.Errorf("Expected custom SMTP port 1587, got %d", customAccount.GetSMTPPort())
	}

	pop3Account := Account{Protocol: "pop3", SMTPPort: 465}
	if pop3Account.GetSMTPPort() != 465 {
		t.Errorf("Expected POP3 account SMTP port 465, got %d", pop3Account.GetSMTPPort())
	}

	// Custom account with default ports (0 means use default)
	customDefaultAccount := Account{ServiceProvider: "custom"}
	if customDefaultAccount.GetIMAPPort() != 993 {
		t.Errorf("Expected default IMAP port 993 for custom with no port, got %d", customDefaultAccount.GetIMAPPort())
	}
	if customDefaultAccount.GetSMTPPort() != 587 {
		t.Errorf("Expected default SMTP port 587 for custom with no port, got %d", customDefaultAccount.GetSMTPPort())
	}
}

func TestAccountSendIdentityHelpers(t *testing.T) {
	t.Run("send as takes precedence", func(t *testing.T) {
		account := Account{
			Name:        "Alias User",
			Email:       "login@gmail.com",
			FetchEmail:  "inbox@gmail.com",
			SendAsEmail: "alias@example.com",
		}

		if got := account.GetFetchEmail(); got != "inbox@gmail.com" {
			t.Fatalf("GetFetchEmail() = %q, want %q", got, "inbox@gmail.com")
		}
		if got := account.GetSendAsEmail(); got != "alias@example.com" {
			t.Fatalf("GetSendAsEmail() = %q, want %q", got, "alias@example.com")
		}
		if got := account.FormatFromHeader(); got != "Alias User <alias@example.com>" {
			t.Fatalf("FormatFromHeader() = %q, want %q", got, "Alias User <alias@example.com>")
		}
	})

	t.Run("send as falls back to fetch then login", func(t *testing.T) {
		account := Account{
			Name:       "Fallback User",
			Email:      "login@gmail.com",
			FetchEmail: "inbox@gmail.com",
		}
		if got := account.GetSendAsEmail(); got != "inbox@gmail.com" {
			t.Fatalf("GetSendAsEmail() = %q, want %q", got, "inbox@gmail.com")
		}

		account.FetchEmail = ""
		if got := account.GetSendAsEmail(); got != "login@gmail.com" {
			t.Fatalf("GetSendAsEmail() = %q, want %q", got, "login@gmail.com")
		}
	})

	t.Run("format from header avoids double wrapping", func(t *testing.T) {
		account := Account{
			Name:        "Account Name",
			SendAsEmail: "Custom Name <custom@example.com>",
		}
		if got := account.FormatFromHeader(); got != "Custom Name <custom@example.com>" {
			t.Fatalf("FormatFromHeader() = %q, want %q", got, "Custom Name <custom@example.com>")
		}
	})
}

func TestFormatFromHeaderQuotesNames(t *testing.T) {
	for want, account := range map[string]Account{
		`"Doe, Jane" <me@example.com>`:       {Name: "Doe, Jane", Email: "me@example.com"},
		`"ACME: Support" <help@example.com>`: {Name: "Me", Email: "me@example.com", SendAsEmail: "ACME: Support <help@example.com>"},
	} {
		if got := account.FormatFromHeader(); got != want {
			t.Errorf("FormatFromHeader() = %q, want %q", got, want)
		}
	}
}

func TestTranslateDateFormat(t *testing.T) {
	testCases := []struct {
		name   string
		input  string
		want   string
		sample string // expected output of time.Format for a fixed sample instant
	}{
		{"EU preset", DateFormatEU, "02/01/2006 15:04", "17/04/2026 09:05"},
		{"US preset", DateFormatUS, "01/02/2006 03:04 PM", "04/17/2026 09:05 AM"},
		{"ISO preset", DateFormatISO, "2006-01-02 15:04", "2026-04-17 09:05"},
		{"seconds", "HH:MM:SS", "15:04:05", "09:05:00"},
		{"explicit minutes", "YYYY-MM-DD HH:mm", "2006-01-02 15:04", "2026-04-17 09:05"},
		{"2-digit year", "DD/MM/YY", "02/01/06", "17/04/26"},
		{"literal passthrough", "some text", "some text", "some text"},
	}

	sample := time.Date(2026, 4, 17, 9, 5, 0, 0, time.UTC)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := translateDateFormat(tc.input)
			if got != tc.want {
				t.Fatalf("translateDateFormat(%q) = %q, want %q", tc.input, got, tc.want)
			}
			if rendered := sample.Format(got); rendered != tc.sample {
				t.Fatalf("sample.Format(%q) = %q, want %q", got, rendered, tc.sample)
			}
		})
	}
}

func TestConfigGetDateFormatDefault(t *testing.T) {
	c := &Config{}
	got := c.GetDateFormat()
	want := translateDateFormat(DateFormatEU)
	if got != want {
		t.Fatalf("GetDateFormat() with empty DateFormat = %q, want %q", got, want)
	}
}

func TestConfigGetDateFormatCustom(t *testing.T) {
	c := &Config{DateFormat: "DD/MM/YYYY HH:MM"}
	if got, want := c.GetDateFormat(), "02/01/2006 15:04"; got != want {
		t.Fatalf("GetDateFormat() = %q, want %q", got, want)
	}
}

// TestPassCmd verifies that pass_cmd is persisted to JSON, that the password is resolved
// from the command at load time, and that no password is written to the keyring.
func TestPassCmd(t *testing.T) {
	keyring.MockInit()
	t.Setenv("HOME", t.TempDir())

	cfg := &Config{
		Accounts: []Account{
			{
				ID:              "pass-id-1",
				Name:            "PassCmd User",
				Email:           "pass@example.com",
				PassCmd:         "echo supersecret",
				ServiceProvider: "custom",
				SC:              &SessionCache{},
			},
		},
	}

	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig() failed: %v", err)
	}

	// The JSON on disk must contain pass_cmd and must NOT contain a password field.
	cfgPath, err := configFile()
	if err != nil {
		t.Fatalf("configFile() failed: %v", err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile() failed: %v", err)
	}
	var disk map[string]any
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("Unmarshal() failed: %v", err)
	}
	accounts := disk["accounts"].([]any)
	diskAcc := accounts[0].(map[string]any)
	if diskAcc["pass_cmd"] != "echo supersecret" {
		t.Errorf("expected pass_cmd in JSON, got %v", diskAcc["pass_cmd"])
	}
	if _, ok := diskAcc["password"]; ok {
		t.Error("password must not appear in JSON when pass_cmd is set")
	}

	// Keyring must not have been written for this account.
	if _, err := keyring.Get(keyringServiceName, "pass@example.com"); err == nil {
		t.Error("keyring entry must not be created when pass_cmd is set")
	}

	// On reload, Password must be populated by running the command.
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() failed: %v", err)
	}
	acc := loaded.Accounts[0]
	if acc.PassCmd != "echo supersecret" {
		t.Errorf("PassCmd not preserved: got %q", acc.PassCmd)
	}
	if acc.Password != "supersecret" {
		t.Errorf("Password not resolved from pass_cmd: got %q", acc.Password)
	}
}

// TestResolvePassword covers the lazy password retry from #1674: a pass_cmd or
// keyring lookup that failed at load time (no gpg-agent, keyring daemon not up)
// left Password empty and every subsequent login failed with the server's
// "Empty username or password". ResolvePassword retries at connect time.
func TestResolvePassword(t *testing.T) {
	keyring.MockInit()
	t.Setenv("HOME", t.TempDir())

	t.Run("cached password wins", func(t *testing.T) {
		acc := &Account{Email: "a@example.com", Password: "cached", PassCmd: "echo fromcmd"}
		if got := acc.ResolvePassword(); got != "cached" {
			t.Errorf("ResolvePassword() = %q, want %q", got, "cached")
		}
	})

	t.Run("re-runs pass_cmd when empty", func(t *testing.T) {
		acc := &Account{Email: "b@example.com", PassCmd: "echo fromcmd"}
		if got := acc.ResolvePassword(); got != "fromcmd" {
			t.Errorf("ResolvePassword() = %q, want %q", got, "fromcmd")
		}
	})

	t.Run("failing pass_cmd yields empty", func(t *testing.T) {
		acc := &Account{Email: "c@example.com", PassCmd: "exit 1"}
		if got := acc.ResolvePassword(); got != "" {
			t.Errorf("ResolvePassword() = %q, want empty", got)
		}
	})

	t.Run("falls back to keyring", func(t *testing.T) {
		if err := keyring.Set(keyringServiceName, "d@example.com", "fromkeyring"); err != nil {
			t.Fatalf("keyring.Set() failed: %v", err)
		}
		acc := &Account{Email: "d@example.com"}
		if got := acc.ResolvePassword(); got != "fromkeyring" {
			t.Errorf("ResolvePassword() = %q, want %q", got, "fromkeyring")
		}
	})

	t.Run("oauth2 accounts resolve to empty", func(t *testing.T) {
		acc := &Account{Email: "e@example.com", AuthMethod: "oauth2", PassCmd: "echo fromcmd"}
		if got := acc.ResolvePassword(); got != "" {
			t.Errorf("ResolvePassword() = %q, want empty", got)
		}
	})
}
