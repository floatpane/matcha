package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
)

// manyRecipients is a list of n addresses as a recipient field holds it.
func manyRecipients(n int) string {
	addresses := make([]string, n)
	for i := range addresses {
		addresses[i] = fmt.Sprintf("teammate%03d@corp.example.com", i)
	}
	return strings.Join(addresses, ", ")
}

// A long list of recipients stays whole however it gets into the composer.
// What a cut leaves of an address can be somebody else's.
func TestComposerKeepsLongRecipientLists(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "ada@example.com"}}
	list := manyRecipients(200)
	for name, compose := range map[string]func(t *testing.T) *Composer{
		"pasted": func(*testing.T) *Composer {
			c := NewComposerWithAccounts(accounts, "a1", "", "", "", true)
			for range 3 { // To, Cc and Bcc
				c.Update(tea.PasteMsg{Content: list})
				c.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			}
			return c
		},
		"mailing list": func(*testing.T) *Composer {
			c := NewComposerWithAccounts(accounts, "a1", "", "", "", true)
			c.SetCc(list)
			c.SetBcc(list)
			c.suggestions = []config.Contact{{Name: "Team", Addresses: strings.Split(list, ", ")}}
			c.showSuggestions = true
			c.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return c
		},
		"reopened draft": func(t *testing.T) *Composer {
			if err := config.SaveDraft(config.Draft{ID: "d1", To: list, Cc: list, Bcc: list, AccountID: "a1"}); err != nil {
				t.Fatal(err)
			}
			return NewComposerFromDraft(*config.GetDraft("d1"), accounts, true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			testhome.Use(t, t.TempDir())
			msg, ok := compose(t).sendCmd()().(SendEmailMsg)
			if !ok {
				t.Fatal("the email was not sent")
			}
			for field, got := range map[string]string{"To": msg.To, "Cc": msg.Cc, "Bcc": msg.Bcc} {
				if got != list {
					t.Errorf("%s was sent with %d characters, want all %d", field, len(got), len(list))
				}
			}
		})
	}
}

// Every other form keeps what is typed as well: a token, a path or a list
// saved cut short looks fine until it is used.
func TestFormsKeepLongValues(t *testing.T) {
	testhome.Use(t, t.TempDir())
	long := strings.Repeat("x", 2000)
	paste := tea.PasteMsg{Content: long}
	for name, submit := range map[string]func() string{
		"subject": func() string {
			c := NewComposer("", "bob@example.com", long, "", true)
			return c.sendCmd()().(SendEmailMsg).Subject
		},
		"plugin prompt": func() string {
			c := NewComposer("", "", "", "", true)
			c.ShowPluginPrompt("Instruction")
			c.Update(tea.KeyPressMsg{Text: long})
			_, cmd := c.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return cmd().(PluginPromptSubmitMsg).Value
		},
		"account token": func() string {
			m := NewLogin(true)
			m.focusField(inputPassword)
			m.Update(paste)
			return m.submitForm()().(Credentials).Password
		},
		"certificate path": func() string {
			s := newCryptoSettings(t, 80, 24)
			s.Update(paste)
			s.cryptoSetFocus(cryptoFieldSave)
			s.Update(settingsKey("enter"))
			return s.cfg.Accounts[0].SMIMECert
		},
		"patch recipients": func() string {
			p := NewPatchSend(nil)
			p.repoInput.SetValue(t.TempDir())
			p.commitInput.SetValue("HEAD")
			p.focusIndex = psFocusTo
			p.updateFocus()
			p.Update(paste)
			return p.sendPatch()().(patchCheckedMsg).send.To
		},
	} {
		if got := submit(); got != long {
			t.Errorf("%s: %d characters left of %d", name, len(got), len(long))
		}
	}
}

// A key lookup is a web request, and the recipients are checked on every key
// typed: in a long list only an address just added may be looked up.
func TestComposerLooksUpOnlyAddedPGPKeys(t *testing.T) {
	c := NewComposer("", manyRecipients(200), "", "", true)
	lookups, _ := c.refreshPGPKeyAvailability()().(tea.BatchMsg)
	if len(lookups) != 200 {
		t.Fatalf("%d keys looked up, want one for each of the 200 recipients", len(lookups))
	}
	if c.refreshPGPKeyAvailability() != nil {
		t.Error("the same recipients were looked up again")
	}
	for range 2 { // typing an address again is how to retry its lookup
		c.SetCc("bob@example.com")
		if c.refreshPGPKeyAvailability() == nil {
			t.Error("an added recipient was not looked up")
		}
		c.SetCc("")
		if c.refreshPGPKeyAvailability() != nil {
			t.Error("removing a recipient started a lookup")
		}
	}
}
