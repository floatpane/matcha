package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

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

// freshVault gives the test its own home directory and a vault that points
// into it.
func freshVault(t *testing.T) {
	t.Helper()
	isolateHome(t)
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
