package tui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/testhome"
)

// useAliceKeys gives a test a home with a PGP key and an S/MIME certificate
// for alice@example.com, and an account that can encrypt.
func useAliceKeys(t *testing.T) []config.Account {
	t.Helper()
	testhome.Use(t, t.TempDir())
	dir, err := config.GetConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pgp/alice@example.com.asc", "certs/alice@example.com.pem"} {
		path := filepath.Join(dir, key)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []config.Account{{ID: "a", Email: "me@example.com", PGPPublicKey: "me.asc", SMIMECert: "me.pem", SMIMEKey: "me.key"}}
}

// settle hands c the keys that cmd finds.
func settle(c *Composer, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, cmd := range msg {
			settle(c, cmd)
		}
	case pgpKeyFoundMsg:
		c.Update(msg)
	}
}

// Encryption used to be offered for typed recipients only: not in a reply, nor
// for a contact picked from the suggestions.
func TestEncryptionIsOfferedForEveryRecipientWithAKey(t *testing.T) {
	accounts := useAliceKeys(t)
	open := func(to string) *Composer {
		c := NewComposerWithAccounts(accounts, "a", to, "Hi", "Body", true)
		c.SetSpellcheckOptions(true, true)
		c.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
		return c
	}
	suggest := func() *Composer {
		c := open("")
		c.suggestions, c.showSuggestions = []config.Contact{{Name: "Alice", Email: "alice@example.com"}}, true
		c.View()
		return c
	}
	for name, enter := range map[string]func() (*Composer, tea.Cmd){
		"typed": func() (*Composer, tea.Cmd) {
			c := open("alice@example.co")
			_, cmd := c.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
			return c, cmd
		},
		"reply": func() (*Composer, tea.Cmd) {
			c := open("Alice <alice@example.com>")
			return c, c.Init()
		},
		"picked with a key": func() (*Composer, tea.Cmd) {
			c := suggest()
			_, cmd := c.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return c, cmd
		},
		"picked with the mouse": func() (*Composer, tea.Cmd) {
			c := suggest()
			rows := composerRows(t, c)
			y := rowWith(t, rows, "alice@example.com")
			_, cmd := c.Update(tea.MouseClickMsg{X: columnOf(rows[y], "alice@example.com"), Y: y, Button: tea.MouseLeft})
			return c, cmd
		},
		"other account": func() (*Composer, tea.Cmd) {
			c := NewComposerWithAccounts(append(accounts, config.Account{ID: "b", Email: "b@example.com"}), "b", "alice@example.com", "Hi", "Body", true)
			c.openAccountPicker()
			c.Update(tea.KeyPressMsg{Code: tea.KeyUp})
			_, cmd := c.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return c, cmd
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, cmd := enter()
			settle(c, cmd)
			if got := c.visibleCryptoToggles(); !slices.Contains(got, focusEncryptPGP) || !slices.Contains(got, focusEncryptSMIME) {
				t.Errorf("To is %q and the composer offers %v, want both kinds of encryption", c.GetTo(), got)
			}
		})
	}
}

// An email whose keys were still being downloaded, or could not be, used to go
// out in clear although the user had asked for encryption.
func TestEmailIsSentAsTheEncryptionToggleShows(t *testing.T) {
	c := NewComposerWithAccounts(useAliceKeys(t), "a", "alice@example.com, bob@example.com", "Hi", "Body", true)
	check := func(when string, want bool) {
		t.Helper()
		msg, ok := c.sendCmd()().(SendEmailMsg)
		if _, shown := c.toggleState(focusEncryptPGP); !ok || msg.EncryptPGP != want || shown != want {
			t.Errorf("%s: the toggle is on: %v, and the email goes out encrypted: %v, want %v", when, shown, msg.EncryptPGP, want)
		}
	}
	check("at first", false)
	c.toggleCrypto(focusEncryptPGP)
	check("while asked about the missing keys", false)
	c.answerDialog(dialogWKDConfirm, true)
	check("during the download", true)
	c.Update(pgpKeyInstalledMsg{email: "bob@example.com"})
	check("after it failed", true)
	c.toggleCrypto(focusEncryptPGP)
	check("switched off", false)
}

func TestAnswersSayWhetherTheEmailWasEncrypted(t *testing.T) {
	kb := config.Keybinds.Email
	for _, tt := range []struct {
		mark       fetcher.Attachment
		smime, pgp bool
	}{
		{fetcher.Attachment{Filename: "a.pdf"}, false, false},
		{fetcher.Attachment{Filename: "smime-status.internal", IsSMIMEEncrypted: true}, true, false},
		{fetcher.Attachment{Filename: "pgp-status.internal", IsPGPEncrypted: true}, false, true},
	} {
		v := NewEmailView(fetcher.Email{UID: 1, Body: "Hello", Attachments: []fetcher.Attachment{tt.mark}}, 0, 100, 30, MailboxInbox, true)
		for _, key := range []string{kb.Reply, kb.ReplyAll, kb.Forward} {
			msg, _ := v.handleComposeAction(key)
			var smime, pgp bool
			switch msg := msg.(type) {
			case ReplyToEmailMsg:
				smime, pgp = msg.EncryptSMIME, msg.EncryptPGP
			case ReplyAllEmailMsg:
				smime, pgp = msg.EncryptSMIME, msg.EncryptPGP
			case ForwardEmailMsg:
				smime, pgp = msg.EncryptSMIME, msg.EncryptPGP
			default:
				t.Fatalf("%q sent a %T", key, msg)
			}
			if smime != tt.smime || pgp != tt.pgp {
				t.Errorf("%s, %T: S/MIME %v, PGP %v; want %v, %v", tt.mark.Filename, msg, smime, pgp, tt.smime, tt.pgp)
			}
		}
	}
}
