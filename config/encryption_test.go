package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatpane/go-secretbox"
	"github.com/zalando/go-keyring"
)

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
	salt := make([]byte, 32)

	plaintext := []byte("hello")
	key := DeriveKey("password", salt)

	ciphertext, err := Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	got, err := Decrypt(ciphertext, key)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if !bytes.Equal(got, plaintext) {
		t.Errorf("mismatch: got %q, want %q", got, plaintext)
	}
}

func TestEncryptDecrypt_EmptyPlaintext(t *testing.T) {
	salt := make([]byte, 32)
	key := DeriveKey("password", salt)

	ciphertext, err := Encrypt([]byte{}, key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	got, err := Decrypt(ciphertext, key)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if len(got) != 0 {
		t.Errorf("expected empty plaintext, got %q", got)
	}
}

func TestEncryptDecrypt_LongPassword(t *testing.T) {
	salt := make([]byte, 32)

	plaintext := []byte("hello")
	key := DeriveKey(strings.Repeat("x", 10000), salt)

	ciphertext, err := Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	got, err := Decrypt(ciphertext, key)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if !bytes.Equal(got, plaintext) {
		t.Errorf("mismatch: got %q, want %q", got, plaintext)
	}
}

func TestEncryptDecrypt_LongPlaintext(t *testing.T) {
	salt := make([]byte, 32)

	plaintext := bytes.Repeat([]byte("hello"), 1<<20)
	key := DeriveKey("password", salt)

	ciphertext, err := Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	got, err := Decrypt(ciphertext, key)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if !bytes.Equal(got, plaintext) {
		t.Error("long plaintext round-trip mismatch")
	}
}

func TestEncrypt_NonceIsRandom(t *testing.T) {
	salt := make([]byte, 32)

	plaintext := []byte("hello")
	key := DeriveKey("password", salt)

	c1, err := Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt 1: %v", err)
	}
	c2, err := Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt 2: %v", err)
	}

	if bytes.Equal(c1, c2) {
		t.Error("two Encrypt calls produced identical ciphertext")
	}
}

func TestDecrypt_WrongKey(t *testing.T) {
	s1 := make([]byte, 32)
	s2 := bytes.Repeat([]byte{1}, 32)

	k1 := DeriveKey("p1", s1)
	k2 := DeriveKey("p2", s2)

	ciphertext, err := Encrypt([]byte("hello"), k1)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	if _, err := Decrypt(ciphertext, k2); err == nil {
		t.Error("Decrypt with wrong key should return an error")
	}
}

func TestDecrypt_CorruptedCiphertext(t *testing.T) {
	salt := make([]byte, 32)

	plaintext := []byte("hello")
	key := DeriveKey("password", salt)

	ciphertext, err := Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	ciphertext[0] ^= 0xff

	if _, err := Decrypt(ciphertext, key); err == nil {
		t.Error("Decrypt with corrupted ciphertext should return an error")
	}
}

func TestDeriveKey_Deterministic(t *testing.T) {
	salt := make([]byte, 32)

	k1 := DeriveKey("password", salt)
	k2 := DeriveKey("password", salt)

	if !bytes.Equal(k1, k2) {
		t.Error("DeriveKey should be deterministic for the same input")
	}
}

func TestDeriveKey_DifferentPasswords(t *testing.T) {
	salt := make([]byte, 32)

	k1 := DeriveKey("password1", salt)
	k2 := DeriveKey("password2", salt)

	if bytes.Equal(k1, k2) {
		t.Error("different passwords should produce different keys")
	}
}

func TestDeriveKey_DifferentSalts(t *testing.T) {
	s1 := make([]byte, 32)
	s2 := bytes.Repeat([]byte{1}, 32)

	k1 := DeriveKey("password", s1)
	k2 := DeriveKey("password", s2)

	if bytes.Equal(k1, k2) {
		t.Error("different salts should produce different keys")
	}
}

// freshVault gives the test its own home directory, which it returns, and a
// vault that points into it.
func freshVault(t *testing.T) string {
	t.Helper()
	home := isolateHome(t)
	keyring.MockInit()
	vaultMu.Lock()
	cachedVault = nil
	vaultMu.Unlock()
	t.Cleanup(func() {
		ClearSessionKey()
		vaultMu.Lock()
		cachedVault = nil
		vaultMu.Unlock()
	})
	return home
}

// A process that shares the data directory but never got the password (the
// daemon) used to parse the encrypted config as JSON ("could not parse config
// file: invalid character") and write its caches back in plain text.
func TestLockedProcessCannotReadOrWriteEncryptedData(t *testing.T) {
	freshVault(t)
	if err := SaveAccountFolders("a", []string{"INBOX"}, nil); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Accounts: []Account{{ID: "a", Email: "user@example.com", Password: "imap-secret", SC: &SessionCache{}}}}
	if err := EnableSecureMode("correct horse battery", cfg); err != nil {
		t.Fatal(err)
	}

	ClearSessionKey()
	if _, err := LoadConfig(); !errors.Is(err, ErrLocked) {
		t.Fatalf("LoadConfig while locked: err = %v, want ErrLocked", err)
	}
	if err := SaveAccountFolders("a", []string{"INBOX", "Sent"}, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("SaveAccountFolders while locked: err = %v, want ErrLocked", err)
	}
	path, err := folderCacheFile()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if json.Valid(raw) {
		t.Fatalf("folder cache was written in plain text while encryption is on: %s", raw)
	}

	if _, err := VerifyPassword("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig after unlock: %v", err)
	}
	if got.Accounts[0].Password != "imap-secret" {
		t.Fatalf("password = %q", got.Accounts[0].Password)
	}
	if folders, _ := GetCachedFolders("a"); len(folders) != 1 || folders[0] != "INBOX" {
		t.Fatalf("folders after unlock = %v, want [INBOX]", folders)
	}
}

// The passwords are only in the encrypted config, so without a keyring that
// takes them encryption has to stay on.
func TestDisableSecureModeNeedsTheKeyring(t *testing.T) {
	freshVault(t)
	keyring.MockInitWithError(errors.New("no Secret Service"))
	t.Cleanup(keyring.MockInit)
	cfg := &Config{Accounts: []Account{{ID: "a", Email: "user@example.com", Password: "imap-secret", SC: &SessionCache{}}}}
	if err := EnableSecureMode("correct horse battery", cfg); err != nil {
		t.Fatal(err)
	}
	password := func() string {
		t.Helper()
		got, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		return got.Accounts[0].Password
	}

	if err := DisableSecureMode(cfg); !errors.Is(err, ErrKeyring) {
		t.Errorf("DisableSecureMode: err = %v, want ErrKeyring", err)
	}
	if !IsSecureModeEnabled() || password() != "imap-secret" {
		t.Fatalf("encryption on: %v, password %q; want both kept", IsSecureModeEnabled(), password())
	}

	keyring.MockInit()
	if err := DisableSecureMode(cfg); err != nil {
		t.Fatal(err)
	}
	if IsSecureModeEnabled() || password() != "imap-secret" {
		t.Fatalf("encryption on: %v, password %q; want it off and the password kept", IsSecureModeEnabled(), password())
	}
}

// A cache written while EnableSecureMode runs is already encrypted; the
// encryption pass used to encrypt it a second time, leaving it unreadable.
func TestEncryptionPassSkipsFilesAlreadyEncrypted(t *testing.T) {
	freshVault(t)
	if err := getVault().Init("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if err := SaveAccountFolders("a", []string{"INBOX"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := reEncryptCacheFiles(); err != nil {
		t.Fatal(err)
	}
	if folders, _ := GetCachedFolders("a"); len(folders) != 1 || folders[0] != "INBOX" {
		t.Fatalf("folders = %v, want [INBOX]", folders)
	}
}

func TestDecryptionErrorNamesTheFile(t *testing.T) {
	freshVault(t)
	if err := getVault().Init("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("LoadConfig: err = %v, want one that names %s", err, path)
	}
}

func TestEnableWhileWritingThenDisableKeepsData(t *testing.T) {
	freshVault(t)
	if err := SaveAccountFolders("a", []string{"INBOX"}, nil); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Accounts: []Account{{ID: "a", Email: "user@example.com", Password: "imap-secret", SC: &SessionCache{}}}}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = SaveAccountFolders("a", []string{"INBOX"}, nil)
		}
	}()
	err := EnableSecureMode("correct horse battery", cfg)
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if folders, _ := GetCachedFolders("a"); len(folders) != 1 {
		t.Fatalf("folders after enabling = %v, want [INBOX]", folders)
	}

	if err := DisableSecureMode(cfg); err != nil {
		t.Fatal(err)
	}
	if IsSecureModeEnabled() {
		t.Fatal("secure mode still enabled")
	}
	got, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig after disabling: %v", err)
	}
	if got.Accounts[0].Password != "imap-secret" {
		t.Fatalf("password = %q", got.Accounts[0].Password)
	}
	if folders, _ := GetCachedFolders("a"); len(folders) != 1 {
		t.Fatalf("folders after disabling = %v, want [INBOX]", folders)
	}
}

// A list that was cached in plain text, by a daemon that had not noticed yet
// that encryption is on, must not stay so because nothing in it has changed.
func TestUnchangedListIsStillEncrypted(t *testing.T) {
	freshVault(t)
	path, err := folderEmailCacheFile("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	save := func() []byte {
		t.Helper()
		if err := SaveFolderEmailCache("INBOX", []CachedEmail{{UID: 1, AccountID: "a", Subject: "secret"}}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	save()
	if err := getVault().Init("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	encrypted := save()
	if json.Valid(encrypted) {
		t.Fatalf("the list is in plain text while encryption is on: %s", encrypted)
	}
	if !bytes.Equal(save(), encrypted) { // it would differ, with another nonce
		t.Error("an unchanged list was encrypted and written again")
	}
}

const (
	testPassword = "correct horse battery"
	// dataMark is in every file that saveOneOfEach writes.
	dataMark = "readable-text"
)

// saveOneOfEach writes every kind of data file.
func saveOneOfEach(t *testing.T) *Config {
	t.Helper()
	cfg := &Config{
		MailingLists: []MailingList{{Name: dataMark}},
		Accounts: []Account{{
			ID: "a", Email: "user@example.com", Password: "imap-secret", SMTPPassword: "smtp-secret",
			PGPKeySource: "yubikey", PGPPIN: "123456", SC: &SessionCache{},
		}},
	}
	emails := []CachedEmail{{UID: 1, AccountID: "a", Subject: dataMark}}
	for _, err := range []error{
		SaveConfig(cfg),
		SaveSignature(dataMark),
		SaveSignatureForAccount("a", dataMark),
		SaveEmailCache(&EmailCache{Emails: emails}),
		AddContact(dataMark, "bob@example.com"),
		SaveDraft(Draft{ID: "d", Subject: dataMark}),
		SaveAccountFolders("a", []string{dataMark}, nil),
		SaveFolderEmailCache("INBOX", emails),
		SaveEmailBody("INBOX", CachedEmailBody{UID: 1, AccountID: "a", Body: dataMark}, 1<<20),
		SaveFolderSyncState("INBOX", "a", FolderSyncState{Filter: dataMark}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

// checkOneOfEach checks that everything saveOneOfEach wrote can be read and
// changed, and that no file is plain text while encryption is on.
func checkOneOfEach(t *testing.T, home, when string) {
	t.Helper()
	cfg, err := LoadConfig()
	if err != nil {
		t.Errorf("%s: LoadConfig: %v", when, err)
	} else if a := cfg.Accounts[0]; a.Password != "imap-secret" || a.SMTPPassword != "smtp-secret" || a.PGPPIN != "123456" {
		t.Errorf("%s: passwords = %q, %q, PIN = %q", when, a.Password, a.SMTPPassword, a.PGPPIN)
	}
	encrypted := IsSecureModeEnabled()
	for path, raw := range filesIn(t, home) {
		name := filepath.Base(path)
		if name == "keybinds.json" || strings.HasPrefix(name, secureMetaFile) || strings.HasPrefix(name, ".") {
			continue // never encrypted, or the temporary file of a write that was cut off
		}
		data, err := SecureReadFile(path)
		if err != nil || !bytes.Contains(data, []byte(dataMark)) {
			t.Errorf("%s: %s = %q, %v", when, name, data, err)
		}
		if encrypted && strings.Contains(raw, dataMark) {
			t.Errorf("%s: %s is plain text although encryption is on", when, name)
		}
	}
	if err := SaveDraft(Draft{ID: "later"}); err != nil {
		t.Errorf("%s: SaveDraft: %v", when, err)
	}
	if err := AddContact("Eve", "eve@example.com"); err != nil {
		t.Errorf("%s: AddContact: %v", when, err)
	}
}

func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if err == nil && d.Name() == "locks" {
				return filepath.SkipDir // on Windows nobody can read a file while it is locked
			}
			return err
		}
		data, err := os.ReadFile(path)
		if len(data) > 0 { // empty files hold no data
			files[path] = string(data)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func keyringEntries(t *testing.T) map[string]string {
	t.Helper()
	keys, err := keyring.ListUsers(keyringServiceName)
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string]string)
	for _, key := range keys {
		if entries[key], err = keyring.Get(keyringServiceName, key); err != nil {
			t.Fatal(err)
		}
	}
	return entries
}

func replaceRenameFile(t *testing.T, fn func(from, to string) error) {
	t.Helper()
	renameFile = fn
	t.Cleanup(func() { renameFile = os.Rename })
}

// Matcha can be killed at any moment while encryption is turned on or off.
// Files that were encrypted by then used to be lost with secure.meta, and
// files that were still plain text could not be used any more.
func TestUnlockRecoversFromBeingKilledWhileSwitchingEncryption(t *testing.T) {
	home := freshVault(t)
	cfg := saveOneOfEach(t)

	// What a kill just before each write leaves behind.
	type remains struct {
		when           string
		files, entries map[string]string
	}
	var kills []remains
	turning := "on"
	replaceRenameFile(t, func(from, to string) error {
		when := fmt.Sprintf("killed while turning encryption %s, before writing %s", turning, filepath.Base(to))
		kills = append(kills, remains{when, filesIn(t, home), keyringEntries(t)})
		return os.Rename(from, to)
	})
	if err := EnableSecureMode(testPassword, cfg); err != nil {
		t.Fatal(err)
	}
	turning = "off"
	if err := DisableSecureMode(cfg); err != nil {
		t.Fatal(err)
	}
	renameFile = os.Rename

	var unlocked *secretbox.Vault // kept, as deriving its key is slow
	for _, left := range kills {
		if err := os.RemoveAll(home); err != nil {
			t.Fatal(err)
		}
		for path, data := range left.files {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		keyring.MockInit()
		for key, secret := range left.entries {
			if err := keyring.Set(keyringServiceName, key, secret); err != nil {
				t.Fatal(err)
			}
		}

		setVault(nil)
		if !IsSecureModeEnabled() {
			checkOneOfEach(t, home, left.when)
			// What the kill left behind must not be in the way.
			if err := EnableSecureMode(testPassword, cfg); err != nil {
				t.Errorf("%s: EnableSecureMode: %v", left.when, err)
			}
			continue
		}
		if unlocked != nil {
			setVault(unlocked)
		}
		if _, err := VerifyPassword(testPassword); err != nil {
			t.Errorf("%s: VerifyPassword: %v", left.when, err)
			continue
		}
		unlocked = getVault()
		checkOneOfEach(t, home, left.when)
	}
	if unlocked == nil {
		t.Fatal("no kill left encryption on")
	}
}

// A file that cannot be written (full disk, read-only directory) must leave
// everything as it was. Turning encryption on used to delete secure.meta then,
// although some files were encrypted already.
func TestSwitchingEncryptionThatFailsKeepsEverything(t *testing.T) {
	home := freshVault(t)
	cfg := saveOneOfEach(t)
	inbox := cacheFileName("INBOX") + ".json"
	var cannotWrite func(name string) bool
	replaceRenameFile(t, func(from, to string) error {
		if cannotWrite(filepath.Base(to)) {
			return errors.New("no space left on device")
		}
		return os.Rename(from, to)
	})
	nothing := func(string) bool { return false }
	only := func(file string) func(string) bool {
		return func(name string) bool { return name == file }
	}
	since := func(file string) func(string) bool {
		reached := false
		return func(name string) bool {
			reached = reached || name == file
			return reached
		}
	}
	unlock := func() {
		t.Helper()
		setVault(nil)
		if _, err := VerifyPassword(testPassword); err != nil {
			t.Fatal(err)
		}
	}

	for _, file := range []string{secureMetaFile, inbox, "config.json"} {
		cannotWrite = only(file)
		if err := EnableSecureMode(testPassword, cfg); err == nil {
			t.Fatalf("EnableSecureMode returned no error, but could not write %s", file)
		}
		cannotWrite = nothing
		if IsSecureModeEnabled() {
			t.Fatalf("encryption is on although %s could not be written", file)
		}
		checkOneOfEach(t, home, "turning encryption on failed at "+file)
	}

	cannotWrite = since(inbox) // so that it cannot be undone either
	if err := EnableSecureMode(testPassword, cfg); err == nil {
		t.Fatal("EnableSecureMode returned no error on a full disk")
	}
	cannotWrite = nothing
	unlock()
	checkOneOfEach(t, home, "turning encryption on failed and could not be undone")

	for _, file := range []string{inbox, "config.json"} {
		cannotWrite = only(file)
		if err := DisableSecureMode(cfg); err == nil {
			t.Fatalf("DisableSecureMode returned no error, but could not write %s", file)
		}
		cannotWrite = nothing
		if !IsSecureModeEnabled() {
			t.Fatalf("encryption is off although %s could not be written", file)
		}
		checkOneOfEach(t, home, "turning encryption off failed at "+file)
	}

	cannotWrite = since(inbox)
	if err := DisableSecureMode(cfg); err == nil {
		t.Fatal("DisableSecureMode returned no error on a full disk")
	}
	cannotWrite = nothing
	unlock()
	checkOneOfEach(t, home, "turning encryption off failed and could not be undone")
}

// With encryption on, the passwords are in the encrypted config instead of
// the OS keyring.
func TestEncryptionMovesPasswordsOutOfTheKeyring(t *testing.T) {
	freshVault(t)
	cfg := saveOneOfEach(t)
	before := keyringEntries(t)
	// The keyring did not answer when this account was loaded, so it is the
	// only one that knows the password.
	cfg.Accounts = append(cfg.Accounts, Account{ID: "b", Email: "b@example.com"})
	if err := keyring.Set(keyringServiceName, "b@example.com", "secret"); err != nil {
		t.Fatal(err)
	}

	if err := EnableSecureMode(testPassword, cfg); err != nil {
		t.Fatal(err)
	}
	if got, want := keyringEntries(t), map[string]string{"b@example.com": "secret"}; !maps.Equal(got, want) {
		t.Errorf("keyring with encryption on = %v, want %v", got, want)
	}
	if got := cfg.Accounts[1].ResolvePassword(); got != "secret" {
		t.Errorf("password that stayed in the keyring = %q, want %q", got, "secret")
	}

	if err := DisableSecureMode(cfg); err != nil {
		t.Fatal(err)
	}
	before["b@example.com"] = "secret"
	if got := keyringEntries(t); !maps.Equal(got, before) {
		t.Errorf("keyring with encryption off again = %v, want %v", got, before)
	}
}

// unlockedVault turns encryption on for the files written from now on,
// without the slow key derivation.
func unlockedVault(t *testing.T) *secretbox.Vault {
	t.Helper()
	freshVault(t)
	path, err := secureMetaPath()
	if err != nil {
		t.Fatal(err)
	}
	fast := secretbox.NewArgon2id(secretbox.Argon2idParams{Time: 1, Memory: 8, Threads: 1})
	v := secretbox.NewVault(path, secretbox.WithKDF(fast))
	if err := v.Init(testPassword); err != nil {
		t.Fatal(err)
	}
	setVault(v)
	return v
}

// The encrypted config is the only place that has the PIN, also when pass_cmd
// provides the password.
func TestEncryptedConfigKeepsPINOfPassCmdAccount(t *testing.T) {
	unlockedVault(t)
	if err := SaveConfig(&Config{Accounts: []Account{{
		ID: "a", Email: "user@example.com", PassCmd: "echo secret", PGPKeySource: "yubikey", PGPPIN: "123456",
	}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Accounts[0].PGPPIN; got != "123456" {
		t.Fatalf("PIN = %q, want 123456", got)
	}
}

// Encrypting a file again that another key encrypted (from a backup, or
// another computer) would leave it unreadable for the right key as well.
func TestUnlockLeavesFilesOfAnotherKeyAlone(t *testing.T) {
	unlockedVault(t)
	path, err := draftsFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveDraft(Draft{ID: "d"}); err != nil {
		t.Fatal(err)
	}
	foreign, err := Encrypt([]byte(`{"drafts":[]}`), bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, foreign, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyPassword(testPassword); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, foreign) {
		t.Fatalf("the file was changed: %q, %v", got, err)
	}
}

// An unlock that cannot finish the encryption says why, and asks for the
// password again.
func TestUnlockReportsConfigItCannotEncrypt(t *testing.T) {
	v := unlockedVault(t)
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"accounts": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyPassword(testPassword); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("VerifyPassword: err = %v, want one that names %s", err, path)
	}
	if !v.Locked() {
		t.Fatal("the vault stayed unlocked: the next attempt would accept any password")
	}
}

// Another matcha that is still open when encryption is turned off has a key
// that opens nothing once secure.meta is gone.
func TestNothingIsEncryptedWithoutSecureMeta(t *testing.T) {
	unlockedVault(t)
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	const plain = `{"accounts":[]}`
	if err := os.WriteFile(path, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	meta, err := secureMetaPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(&Config{}); err == nil {
		t.Error("SaveConfig returned no error")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != plain {
		t.Fatalf("config.json = %q, %v; want it left alone", got, err)
	}
}

// Cached email bodies are not converted when encryption is turned on or off.
// None may stay behind in plain text, also not one that is saved meanwhile.
func TestSwitchingEncryptionRemovesCachedBodies(t *testing.T) {
	freshVault(t)
	const threshold = 1 << 20
	cfg := &Config{Accounts: []Account{{ID: "a", Email: "user@example.com", Password: "imap-secret", SC: &SessionCache{}}}}
	save := func(uid uint32) error {
		return SaveEmailBody("INBOX", CachedEmailBody{UID: uid, AccountID: "a", Body: "readable-text"}, threshold)
	}
	readable := func() (n int) {
		dir, err := bodyCacheDir()
		if err != nil {
			t.Fatal(err)
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, _ error) error {
			if raw, err := os.ReadFile(path); err == nil && strings.Contains(string(raw), "readable-text") {
				n++
			}
			return nil
		})
		return n
	}
	whileSaving := func(fn func(*Config) error) {
		t.Helper()
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for uid := uint32(1); ; uid++ {
				select {
				case <-stop:
					return
				default:
					_ = save(uid)
				}
			}
		}()
		err := fn(cfg)
		close(stop)
		<-done
		if err != nil {
			t.Fatal(err)
		}
	}

	if err := save(1); err != nil {
		t.Fatal(err)
	}
	if n := readable(); n != 1 {
		t.Fatalf("%d plain bodies without encryption, want 1", n)
	}
	whileSaving(func(cfg *Config) error { return EnableSecureMode("correct horse battery", cfg) })
	if n := readable(); n != 0 {
		t.Errorf("%d bodies are plain text although encryption is on", n)
	}
	if err := save(1); err != nil {
		t.Fatal(err)
	}
	if GetCachedEmailBody("INBOX", 1, "a", threshold) == nil {
		t.Error("a body saved with encryption on cannot be read")
	}

	// Turning encryption off fails when the config cannot be saved, and
	// encryption stays on.
	whileSaving(func(cfg *Config) error {
		path, err := configFile()
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		if err := DisableSecureMode(cfg); err == nil || !IsSecureModeEnabled() {
			t.Errorf("DisableSecureMode without a writable config: err = %v, encryption on = %v", err, IsSecureModeEnabled())
		}
		return os.Remove(path)
	})
	if n := readable(); n != 0 {
		t.Errorf("%d bodies are plain text although encryption is still on", n)
	}
}
