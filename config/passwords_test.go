package config

import (
	"os"
	"testing"

	"github.com/zalando/go-keyring"
)

// A password that was not looked up must not get lost, whatever is saved from
// a config without passwords.
func TestSavingAConfigWithoutPasswordsKeepsThem(t *testing.T) {
	const password = "correct horse battery"
	load := func(t *testing.T) *Config {
		t.Helper()
		cfg, err := LoadConfigWithoutPasswords()
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	// encrypt turns encryption on and leaves the passwords in the file only.
	encrypt := func(t *testing.T, cfg *Config) {
		t.Helper()
		if err := EnableSecureMode(password, cfg); err != nil {
			t.Fatal(err)
		}
		keyring.MockInit()
	}

	for name, save := range map[string]func(t *testing.T, saved *Config) error{
		"a setting": func(t *testing.T, _ *Config) error {
			cfg := load(t)
			cfg.Theme = "Rose"
			return SaveConfig(cfg)
		},
		"another account removed": func(t *testing.T, _ *Config) error {
			cfg := load(t)
			cfg.RemoveAccount("other")
			return SaveConfig(cfg)
		},
		"another account with the same login removed": func(t *testing.T, saved *Config) error {
			saved.AddAccount(Account{ID: "alias", Email: "me@example.com", FetchEmail: "alias@example.com", Password: "imap"})
			if err := SaveConfig(saved); err != nil {
				return err
			}
			cfg := load(t)
			cfg.RemoveAccount("alias")
			return SaveConfig(cfg)
		},
		"another account's plain-text password moved to the keyring": func(t *testing.T, _ *Config) error {
			path, err := configFile()
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(`{"accounts":[
				{"id":"other","email":"other@example.com","password":"other"},
				{"id":"me","email":"me@example.com","pgp_key_source":"yubikey"}]}`), 0o600); err != nil {
				return err
			}
			load(t)
			return nil
		},
		"encryption turned on": func(t *testing.T, _ *Config) error {
			encrypt(t, load(t))
			return nil
		},
		"a setting with encryption on": func(t *testing.T, saved *Config) error {
			encrypt(t, saved)
			cfg := load(t)
			cfg.Theme = "Rose"
			return SaveConfig(cfg)
		},
		"encryption turned off": func(t *testing.T, saved *Config) error {
			encrypt(t, saved)
			return DisableSecureMode(load(t))
		},
	} {
		t.Run(name, func(t *testing.T) {
			freshVault(t)
			saved := &Config{Accounts: []Account{
				{ID: "other", Email: "other@example.com", Password: "other"},
				{ID: "me", Email: "me@example.com", Password: "imap", SMTPPassword: "smtp", PGPKeySource: "yubikey", PGPPIN: "123456"},
			}}
			if err := SaveConfig(saved); err != nil {
				t.Fatal(err)
			}
			if err := save(t, saved); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfig()
			if err != nil {
				t.Fatal(err)
			}
			if a := cfg.GetAccountByID("me"); a.Password != "imap" || a.SMTPPassword != "smtp" || a.PGPPIN != "123456" {
				t.Errorf("password %q, SMTP password %q, PIN %q; want all three kept", a.Password, a.SMTPPassword, a.PGPPIN)
			}
		})
	}
}
