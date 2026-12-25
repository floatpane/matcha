package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two windows are open. The one that was opened first used to write back its
// old settings, and an account added in the other was gone.
func TestSaveConfigKeepsWhatAnotherWindowChanged(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "encrypted"}[encrypted], func(t *testing.T) {
			freshVault(t)
			start := &Config{HideTips: true, DateFormat: "a", Accounts: []Account{
				{ID: "both", Email: "both@example.com", Name: "Old", Password: "secret"},
				{ID: "deleted-here", Email: "a@example.com"}, {ID: "deleted-there", Email: "b@example.com"},
			}}
			if encrypted {
				if err := EnableSecureMode("password", start); err != nil {
					t.Fatal(err)
				}
			} else if err := SaveConfig(start); err != nil {
				t.Fatal(err)
			}
			load := func() *Config {
				t.Helper()
				cfg, err := LoadConfig()
				if err != nil {
					t.Fatal(err)
				}
				return cfg
			}
			save := func(cfg *Config) {
				t.Helper()
				if err := SaveConfig(cfg); err != nil {
					t.Fatal(err)
				}
			}
			here, there := load(), load()

			there.AddAccount(Account{ID: "added-there", Email: "c@example.com"})
			there.RemoveAccount("deleted-there")
			there.GetAccountByID("both").Signature = "Bye"
			there.Theme, there.HideTips = "Rose", false
			save(there)
			here.AddAccount(Account{ID: "added-here", Email: "d@example.com"})
			here.RemoveAccount("deleted-here")
			here.GetAccountByID("both").Name = "New"
			save(here)
			here.DateFormat = "b" // a second change must not undo the others either
			save(here)

			got := load()
			ids := make([]string, 0, len(got.Accounts))
			for _, a := range got.Accounts {
				ids = append(ids, a.ID)
			}
			if want := "both added-here added-there"; strings.Join(ids, " ") != want {
				t.Errorf("accounts = %q, want %q", ids, want)
			}
			if a := got.GetAccountByID("both"); a == nil || a.Name != "New" || a.Signature != "Bye" || a.Password != "secret" {
				t.Errorf("the account changed in both windows is %+v", a)
			}
			if got.Theme != "Rose" || got.HideTips || got.DateFormat != "b" {
				t.Errorf("theme %q, hide tips %v, date format %q", got.Theme, got.HideTips, got.DateFormat)
			}
		})
	}
}

// Settings of a newer version, and what the user edits while Matcha runs, stay
// in the file. A file with a typo is not replaced.
func TestSaveConfigKeepsWhatIsOnlyInTheFile(t *testing.T) {
	freshVault(t)
	path, err := configFile()
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"future": {"b": 1, "a": 2}, "accounts": [{"id": "1", "email": "a@example.com", "future": true}]}`)
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	write(`{"future": {"b": 1, "a": 2}, "undo_delay_seconds": 30, "accounts": [{"id": "1", "email": "a@example.com", "future": true}]}`)
	cfg.Theme = "Rose"
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{
  "accounts": [
    {
      "id": "1",
      "email": "a@example.com",
      "future": true
    }
  ],
  "theme": "Rose",
  "future": {
    "b": 1,
    "a": 2
  },
  "undo_delay_seconds": 30
}`
	if string(data) != want {
		t.Errorf("the file is now\n%s\nwant\n%s", data, want)
	}

	write(`{"theme": "Rose",}`)
	if err := SaveConfig(cfg); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("saving over a file with a typo returned %v, want an error that names it", err)
	}
	if data, _ := os.ReadFile(path); string(data) != `{"theme": "Rose",}` {
		t.Errorf("the file with the typo was replaced by %s", data)
	}
}
