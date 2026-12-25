package tui

import (
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
)

// openedReply is a reply with attachments as the app opens it.
func openedReply() *Composer {
	c := NewComposerWithAccounts([]config.Account{{ID: "a", Email: "me@example.com"}}, "a", "Ann <ann@example.com>", "Re: Plan", "", true)
	c.SetForwarded(&config.ForwardedMessage{Attachments: []config.ForwardedAttachment{{Filename: "a.pdf", Data: []byte("a")}, {Filename: "b.pdf", Data: []byte("b")}}})
	c.addAttachments([]string{"one.txt", "two.txt"})
	c.SetSpellcheckOptions(true, true)
	c.Init()
	return c
}

func TestUnsavedTellsWhetherTheEmailChanged(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(c *Composer)
		want   bool
	}{
		"nothing": {func(*Composer) {}, false},
		"moving through the fields": {func(c *Composer) {
			for range 6 {
				c.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			}
		}, false},
		"back on screen":  {func(c *Composer) { c.SetBody("Hello"); c.Init() }, true},
		"typed recipient": {func(c *Composer) { c.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}) }, true},
		"body":            {func(c *Composer) { c.SetBody("Hello") }, true},
		"signature":       {func(c *Composer) { c.signatureInput.SetValue("Ann") }, true},
		"encryption":      {func(c *Composer) { c.encryptPGP = true }, true},
		"file":            {func(c *Composer) { c.removeAttachment(0) }, true},
		"forwarded file":  {func(c *Composer) { c.removeAttachment(2) }, true},
		"everything gone": {func(c *Composer) {
			c.SetTo("")
			c.SetSubject("")
			for range 4 {
				c.removeAttachment(0)
			}
		}, false},
	} {
		c := openedReply()
		tt.change(c)
		if got := c.Unsaved(); got != tt.want {
			t.Errorf("%s: Unsaved = %v, want %v", name, got, tt.want)
		}
		c.MarkSaved(c.ToDraft())
		if c.Unsaved() {
			t.Errorf("%s: still unsaved after it was saved", name)
		}
	}
}

// A draft is written while the user goes on with the email.
func TestDraftDoesNotChangeWithTheComposer(t *testing.T) {
	c := openedReply()
	draft := c.ToDraft()
	before, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	c.removeAttachment(2)
	c.removeAttachment(0)
	c.addAttachments([]string{"three.txt"})
	after, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the draft became %s, want %s", after, before)
	}
}

func TestDraftKeepsTheSignatureOfTheEmail(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if err := config.SaveSignature("Regards, Ann"); err != nil {
		t.Fatal(err)
	}
	for _, signature := range []string{"", "Cheers"} {
		c := NewComposer("", "you@example.com", "Hi", "Body", true)
		c.signatureInput.SetValue(signature)
		data, err := json.Marshal(c.ToDraft())
		if err != nil {
			t.Fatal(err)
		}
		var draft config.Draft
		if err := json.Unmarshal(data, &draft); err != nil {
			t.Fatal(err)
		}
		if got := NewComposerFromDraft(draft, nil, true).GetSignature(); got != signature {
			t.Errorf("the draft of an email signed %q reopens with %q", signature, got)
		}
	}
	if got := NewComposerFromDraft(config.Draft{ID: "old"}, nil, true).GetSignature(); got != "Regards, Ann" {
		t.Errorf("a draft without a signature of its own reopens with %q, want the account's", got)
	}
}
