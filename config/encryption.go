package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/floatpane/go-secretbox"
)

const secureMetaFile = "secure.meta"

// legacyMeta is the secure.meta format written before go-secretbox was
// integrated. It is read-only; the first successful unlock auto-migrates it.
type legacyMeta struct {
	Salt          string `json:"salt"`
	Sentinel      string `json:"sentinel"`
	Argon2Time    uint32 `json:"argon2_time"`
	Argon2Memory  uint32 `json:"argon2_memory"`
	Argon2Threads uint8  `json:"argon2_threads"`
}

// legacySentinel is the plaintext the old code encrypted as the verification token.
const legacySentinel = "matcha-verified"

var (
	vaultMu     sync.Mutex
	cachedVault *secretbox.Vault
)

// ErrLocked is returned when a process that has not been unlocked with the
// password (such as the daemon) reads or writes data while encryption is on.
var ErrLocked = errors.New("matcha data is encrypted and locked")

// getVault returns the shared Vault instance, creating it on first call.
func getVault() *secretbox.Vault {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	if cachedVault == nil {
		path, _ := secureMetaPath()
		cachedVault = secretbox.NewVault(path)
	}
	return cachedVault
}

func setVault(v *secretbox.Vault) {
	vaultMu.Lock()
	cachedVault = v
	vaultMu.Unlock()
}

// secureMetaPath returns the path to the secure.meta file.
func secureMetaPath() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, secureMetaFile), nil
}

// IsSecureModeEnabled checks whether encryption is active by looking for secure.meta.
func IsSecureModeEnabled() bool {
	return getVault().Initialized()
}

// Encrypt encrypts plaintext using AES-256-GCM. The nonce is prepended to the ciphertext.
func Encrypt(plaintext, key []byte) ([]byte, error) {
	return secretbox.AESGCM{}.Encrypt(plaintext, key)
}

// Decrypt decrypts ciphertext produced by Encrypt using AES-256-GCM.
func Decrypt(ciphertext, key []byte) ([]byte, error) {
	plain, err := secretbox.AESGCM{}.Decrypt(ciphertext, key)
	if errors.Is(err, secretbox.ErrDecrypt) {
		return nil, fmt.Errorf("decryption: %w", err)
	}
	return plain, err
}

// DeriveKey derives an AES-256 key from a password and salt using Argon2id.
func DeriveKey(password string, salt []byte) []byte {
	return secretbox.NewArgon2id(secretbox.DefaultArgon2id).DeriveKey(password, salt, 32)
}

// SetSessionKey is kept for API compatibility. VerifyPassword unlocks the vault
// internally, so callers that pass the returned key back through SetSessionKey
// are no-ops — the vault is already in the correct state.
func SetSessionKey(_ []byte) {}

// GetSessionKey returns the current session key, or nil if the vault is locked.
// The caller must not modify the returned slice.
func GetSessionKey() []byte {
	return getVault().Key()
}

// ClearSessionKey removes the session key from memory.
func ClearSessionKey() {
	getVault().Lock()
}

// VerifyPassword checks the password against the stored sentinel, unlocks the
// vault and encrypts what is still plain text (see finishEncryption). Returns
// the derived key for callers that store it via SetSessionKey.
func VerifyPassword(password string) ([]byte, error) {
	v := getVault()

	if err := migrateLegacyMeta(password); err != nil {
		return nil, err
	}

	// migrateLegacyMeta may have left the vault unlocked via Init; skip Unlock
	// in that case to avoid a redundant (and slow) Argon2id call.
	if v.Locked() {
		if err := v.Unlock(password); err != nil {
			if errors.Is(err, secretbox.ErrWrongPassword) {
				return nil, errors.New("incorrect password")
			}
			return nil, fmt.Errorf("could not read secure metadata: %w", err)
		}
	}
	if err := finishEncryption(); err != nil {
		v.Lock() // so that the next attempt checks the password again
		return nil, err
	}
	return v.Key(), nil
}

// EnableSecureMode sets up encryption with the given password. It creates the
// vault, encrypts all existing data files and moves the passwords from the OS
// keyring into the encrypted config. If the process dies on the way, the next
// VerifyPassword finishes the job.
func EnableSecureMode(password string, cfg *Config) error {
	// Cached email bodies are removed, not encrypted: before there is a vault,
	// so that a crash cannot leave them in plain text, and after it for any
	// saved meanwhile.
	if err := removeBodies(); err != nil {
		return fmt.Errorf("could not remove cached emails: %w", err)
	}
	if err := createVault(password); err != nil {
		return fmt.Errorf("could not initialise secure vault: %w", err)
	}
	err := removeBodies()
	if err == nil {
		err = encryptData(cfg)
	}
	if err != nil {
		// secure.meta may only go once no file needs it any more. config.json
		// never does here: it is the last file to be encrypted.
		if undoErr := DisableSecureMode(nil); undoErr != nil {
			return fmt.Errorf("failed to encrypt existing files: %w; encryption stays on: %w", err, undoErr)
		}
		return fmt.Errorf("failed to encrypt existing files: %w", err)
	}
	return nil
}

// createVault creates secure.meta and unlocks the vault. The file is built
// under another name first: a crash or a full disk would otherwise leave an
// incomplete one, which no password opens.
func createVault(password string) error {
	if IsSecureModeEnabled() {
		return errors.New("encryption is already on")
	}
	path, err := secureMetaPath()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	_ = os.Remove(tmp)   // left by a crash; Init would refuse to replace it
	defer os.Remove(tmp) //nolint:errcheck
	if err := secretbox.NewVault(tmp).Init(password); err != nil {
		return err
	}
	meta, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, meta, 0o600); err != nil {
		return err
	}
	v := secretbox.NewVault(path)
	if err := v.Unlock(password); err != nil {
		return err
	}
	setVault(v)
	return nil
}

// encryptData encrypts every data file that is still plain text, config.json
// last. That one is saved from cfg, which has the passwords; they are deleted
// from the OS keyring once they are on disk.
func encryptData(cfg *Config) error {
	if err := reEncryptCacheFiles(); err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	if err := SaveConfig(cfg); err != nil {
		return err
	}
	for _, acc := range cfg.Accounts {
		// A password the config lacks, because the keyring did not answer
		// when it was loaded, stays where ResolvePassword finds it.
		if acc.Password != "" && acc.PassCmd == "" {
			deleteSecret(acc.Email)
		}
		if acc.SMTPPassword != "" {
			deleteSecret(acc.Email + ":smtp-password")
		}
		if acc.PGPPIN != "" {
			deleteSecret(acc.Email + ":pgp-pin")
		}
	}
	return nil
}

// finishEncryption encrypts what is plain text although encryption is on:
// Matcha was stopped while encryption was being turned on or off, or the
// daemon was in the middle of writing a file when it was turned on.
//
// ponytail: every unlock reads all data files; look at their first bytes only
// if that ever gets slow.
func finishEncryption() error {
	path, err := configFile()
	if err != nil {
		return err
	}
	var cfg *Config
	if data, err := os.ReadFile(path); err == nil && utf8.Valid(data) {
		if cfg, err = parseConfig(path, data, false); err != nil {
			return err
		}
	}
	return encryptData(cfg)
}

// DisableSecureMode decrypts all files back to plain JSON and removes secure.meta.
// The config must be passed so passwords can be restored to the OS keyring. If
// the process dies on the way, the next VerifyPassword encrypts all files again.
func DisableSecureMode(cfg *Config) error {
	if cfg != nil {
		// The encrypted config is the only place that has the passwords.
		if err := storeSecrets(cfg.Accounts); err != nil {
			return err
		}
	}
	// Cached email bodies are removed, not decrypted, and also when this
	// fails: one saved meanwhile may be plain text while encryption stays on.
	defer func() {
		if err := removeBodies(); err != nil {
			log.Printf("matcha: could not remove cached emails: %v", err)
		}
	}()
	v := getVault()
	if v.Locked() {
		return ErrLocked
	}
	path, err := secureMetaPath()
	if err != nil {
		return err
	}

	// The rest of this process gets a locked vault: a file it encrypted after
	// its turn here would be lost with secure.meta.
	setVault(nil)
	err = decryptDataFiles(v, cfg != nil)
	if err == nil && cfg != nil {
		// Without a secure.meta of its own, this vault makes SaveConfig write
		// plain JSON and restore keyring passwords.
		setVault(secretbox.NewVault(""))
		err = SaveConfig(cfg)
	}
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil {
		setVault(v)
		if undoErr := encryptData(cfg); undoErr != nil {
			log.Printf("matcha: could not encrypt all files again: %v", undoErr)
		}
		return fmt.Errorf("failed to decrypt existing files: %w", err)
	}
	v.Lock()
	setVault(nil)
	return nil
}

// decryptDataFiles decrypts every data file with v, except config.json when
// skipConfig is set.
func decryptDataFiles(v *secretbox.Vault, skipConfig bool) error {
	files, err := collectDataFiles()
	if err != nil {
		return err
	}
	cfgPath, _ := configFile()
	for _, f := range files {
		if skipConfig && f == cfgPath {
			continue
		}
		if err := decryptDataFile(v, f); err != nil {
			return err
		}
	}
	return nil
}

func decryptDataFile(v *secretbox.Vault, path string) error {
	defer lockFile(path)()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	plain, err := v.Decrypt(data)
	if err != nil {
		return nil // file may not be encrypted
	}
	return writeDataFile(path, plain, 0o600)
}

// SecureReadFile reads a file, decrypting it if the vault is unlocked. With
// encryption on and the vault locked it returns ErrLocked rather than the
// ciphertext.
func SecureReadFile(path string) ([]byte, error) {
	v := getVault()
	if !v.Locked() {
		data, err := v.ReadFile(path)
		if errors.Is(err, secretbox.ErrDecrypt) {
			err = fmt.Errorf("%s: %w", path, err)
		}
		return data, err
	}
	if v.Initialized() {
		return nil, fmt.Errorf("%s: %w", path, ErrLocked)
	}
	return os.ReadFile(path)
}

// SecureWriteFile writes data to a file, encrypting it if the vault is unlocked.
// With encryption on and the vault locked it returns ErrLocked rather than
// writing plaintext. The write is atomic (temp file + rename): concurrent
// readers never see a truncated file, which they would otherwise treat as
// empty and overwrite.
func SecureWriteFile(path string, data []byte, perm os.FileMode) error {
	v := getVault()
	if v.Locked() {
		if v.Initialized() {
			return fmt.Errorf("%s: %w", path, ErrLocked)
		}
	} else {
		if !v.Initialized() {
			// Another matcha turned encryption off, and the key went with
			// secure.meta: nothing could read the file any more.
			return fmt.Errorf("%s: encryption was turned off in another matcha, please restart", path)
		}
		enc, err := v.Encrypt(data)
		if err != nil {
			return err
		}
		data = enc
	}
	return writeFileAtomic(path, data, perm)
}

// reEncryptCacheFiles reads all plain data files (excluding config.json) and
// writes them encrypted via the unlocked vault.
func reEncryptCacheFiles() error {
	files, err := collectDataFiles()
	if err != nil {
		return err
	}
	cfgPath, _ := configFile()
	for _, f := range files {
		if f == cfgPath {
			continue
		}
		if err := encryptDataFile(f); err != nil {
			return err
		}
	}
	return nil
}

// encryptDataFile encrypts one plain data file in place. Writers running
// since the vault was unlocked already encrypt, so a file that is not text
// (which encrypted bytes never are) is left alone instead of being encrypted
// twice.
func encryptDataFile(path string) error {
	defer lockFile(path)()
	data, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(data) {
		return nil
	}
	return secureWriteDataFile(path, data, 0o600)
}

// collectDataFiles returns paths to all data files that should be encrypted/decrypted.
func collectDataFiles() ([]string, error) {
	var files []string

	cfgDir, err := configDir()
	if err != nil {
		return nil, err
	}
	files = append(files, filepath.Join(cfgDir, "config.json"), filepath.Join(cfgDir, "signature.txt"))

	cDir, err := cacheDir()
	if err != nil {
		return nil, err
	}

	for _, f := range cacheFiles {
		files = append(files, filepath.Join(cDir, f))
	}

	for _, f := range cacheDirectories {
		dir := filepath.Join(cDir, f)
		if entries, err := os.ReadDir(dir); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() {
					// filepath.Base strips any directory components from the
					// entry name, preventing traversal via crafted filenames.
					files = append(files, filepath.Join(dir, filepath.Base(entry.Name())))
				}
			}
		}
	}

	sigDir := filepath.Join(cfgDir, "signatures")
	if entries, err := os.ReadDir(sigDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				files = append(files, filepath.Join(sigDir, filepath.Base(entry.Name())))
			}
		}
	}

	return files, nil
}

// migrateLegacyMeta detects a pre-go-secretbox secure.meta and converts it.
// It verifies the password via the old sentinel, decrypts all existing files
// with the old key, rewrites metadata in the new format, and re-encrypts.
// A wrong password during migration returns errors.New("incorrect password").
// If the file is absent or already in the new format, it is a no-op.
func migrateLegacyMeta(password string) error {
	path, err := secureMetaPath()
	if err != nil || path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	// Old format has "argon2_time"; new format does not.
	var probe struct {
		ArgonTime uint32 `json:"argon2_time"`
	}
	if json.Unmarshal(data, &probe) != nil || probe.ArgonTime == 0 {
		return nil // already new format
	}

	var old legacyMeta
	if err := json.Unmarshal(data, &old); err != nil {
		return fmt.Errorf("corrupt legacy metadata: %w", err)
	}
	salt, err := base64.StdEncoding.DecodeString(old.Salt)
	if err != nil {
		return fmt.Errorf("corrupt legacy salt: %w", err)
	}

	// Derive old key and verify password via the legacy sentinel.
	oldKDF := secretbox.NewArgon2id(secretbox.Argon2idParams{
		Time:    old.Argon2Time,
		Memory:  old.Argon2Memory,
		Threads: old.Argon2Threads,
	})
	oldKey := oldKDF.DeriveKey(password, salt, 32)
	defer zeroSlice(oldKey)

	sentinelCipher, err := base64.StdEncoding.DecodeString(old.Sentinel)
	if err != nil {
		return fmt.Errorf("corrupt legacy sentinel: %w", err)
	}
	plain, err := secretbox.AESGCM{}.Decrypt(sentinelCipher, oldKey)
	if err != nil || string(plain) != legacySentinel {
		return errors.New("incorrect password")
	}

	// Decrypt every data file with the old key before we touch the vault.
	type decryptedFile struct {
		path string
		perm os.FileMode
		data []byte
	}
	files, _ := collectDataFiles()
	var pending []decryptedFile
	for _, f := range files {
		enc, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		pt, err := secretbox.AESGCM{}.Decrypt(enc, oldKey)
		if err != nil {
			continue // not encrypted or not with this key
		}
		perm := os.FileMode(0o600)
		if info, err := os.Stat(f); err == nil {
			perm = info.Mode().Perm()
		}
		pending = append(pending, decryptedFile{f, perm, pt})
	}

	// Remove old meta and initialise the new-format vault.
	_ = os.Remove(path)
	v := getVault()
	if err := v.Init(password); err != nil {
		return fmt.Errorf("migration: vault init: %w", err)
	}

	// Re-encrypt with the new vault key.
	for _, p := range pending {
		_ = v.WriteFile(p.path, p.data, p.perm)
	}
	return nil
}

// secureWriteDataFile validates path is within app directories then delegates
// to SecureWriteFile (which encrypts when the vault is unlocked).
func secureWriteDataFile(path string, data []byte, perm os.FileMode) error {
	cfgDir, err := configDir()
	if err != nil {
		return err
	}
	cDir, err := cacheDir()
	if err != nil {
		return err
	}
	clean := filepath.Clean(path)
	if !isUnder(clean, cfgDir) && !isUnder(clean, cDir) {
		return fmt.Errorf("config: refusing write outside app directories: %s", clean)
	}
	return SecureWriteFile(clean, data, perm)
}

// writeDataFile writes data to path only if path is within the application's
// config or cache directories. It cleans the path first. This breaks the taint
// flow for any directory-entry–derived paths returned by collectDataFiles.
func writeDataFile(path string, data []byte, perm os.FileMode) error {
	cfgDir, err := configDir()
	if err != nil {
		return err
	}
	cDir, err := cacheDir()
	if err != nil {
		return err
	}
	clean := filepath.Clean(path)
	if !isUnder(clean, cfgDir) && !isUnder(clean, cDir) {
		return fmt.Errorf("config: refusing write outside app directories: %s", clean)
	}
	return writeFileAtomic(clean, data, perm)
}

// isUnder reports whether path is inside (or equal to) base.
// Uses filepath.Rel so it is OS-path-separator aware.
func isUnder(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func zeroSlice(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
