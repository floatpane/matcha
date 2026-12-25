package config

import (
	"testing"

	"github.com/zalando/go-keyring"
)

// Accounts made from several addresses of one mailbox know of each other, so
// that each email in it is listed by the right one.
func TestAccountsWithOneLoginShareTheMailbox(t *testing.T) {
	isolateHome(t)
	keyring.MockInit()
	cfg := &Config{}
	for _, a := range []Account{
		{ID: "work", ServiceProvider: ProviderCustom, IMAPServer: "imap.work.example", Email: "me@icloud.com"},
		{ID: "icloud", ServiceProvider: "icloud", Email: "me@icloud.com", FetchEmail: "me@icloud.com"},
		{ID: "mac", ServiceProvider: "icloud", Email: "Me@icloud.com", FetchEmail: "me@mac.com"},
	} {
		cfg.AddAccount(a)
	}
	check := func(when string, cfg *Config, want map[string]Account) {
		t.Helper()
		for id, w := range want {
			if a := cfg.GetAccountByID(id); a.SharesMailbox != w.SharesMailbox || a.ListsRest != w.ListsRest {
				t.Errorf("%s: %s shares with %q (lists the rest: %v), want %q (%v)", when, id, a.SharesMailbox, a.ListsRest, w.SharesMailbox, w.ListsRest)
			}
		}
	}
	shared := map[string]Account{
		"work":   {ListsRest: true},
		"icloud": {SharesMailbox: "me@mac.com", ListsRest: true},
		"mac":    {SharesMailbox: "me@icloud.com"},
	}
	check("added", cfg, shared)

	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	check("loaded", loaded, shared)

	loaded.RemoveAccount("icloud")
	check("after removing the first", loaded, map[string]Account{"mac": {ListsRest: true}})
}
