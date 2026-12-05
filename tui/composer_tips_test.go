package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
)

// TestComposerTipsFollowTheLanguage writes the tip of the focused element
// in the user's language, the configured keys filled in, and draws it in
// the card's bottom border.
func TestComposerTipsFollowTheLanguage(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	english := map[int]string{}
	c := NewComposer("me@example.com", "you@example.com", "Hallo", "", false)
	c.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	focuses := []int{focusFrom, focusTo, focusSubject, focusBody, focusSignature, focusAttachment, focusSignPGP, focusSend}
	for _, f := range focuses {
		c.setFocusTo(f)
		english[f] = c.tipText()
	}
	if err := i18n.GetManager().SetLanguage("de"); err != nil {
		t.Fatal(err)
	}
	for _, f := range focuses {
		c.setFocusTo(f)
		got := c.tipText()
		if got == "" || got == english[f] || strings.Contains(got, "{") {
			t.Errorf("focus %d: tip %q, want the German wording of %q", f, got, english[f])
		}
	}
	c.setFocusTo(focusAttachment)
	if got := c.tipText(); !strings.Contains(got, config.Keybinds.Composer.Delete+": ") {
		t.Errorf("the attachments' tip does not name the remove key %q: %q", config.Keybinds.Composer.Delete, got)
	}
	c.setFocusTo(focusBody)
	c.spellShow, c.spellSuggestions = true, []string{"hallo"}
	if got, sk := c.tipText(), config.Keybinds.Composer; !strings.Contains(got, sk.SpellAccept+" ") || !strings.Contains(got, sk.SpellNext+"/"+sk.SpellPrev) {
		t.Errorf("the spelling tip does not name the spelling keys: %q", got)
	}
	c.spellShow, c.spellSuggestions = false, nil

	c.setFocusTo(focusSubject)
	tip := i18nT("composer.tip_subject")
	if frame := strings.Join(composerRows(t, c), "\n"); !strings.Contains(frame, tip) {
		t.Errorf("the card does not draw the tip %q:\n%s", tip, frame)
	}
}
