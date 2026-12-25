package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/tui"
)

// What repeats the text of an encrypted email used to go out in clear.
func TestAnswerToAnEncryptedEmailIsEncrypted(t *testing.T) {
	email := fetcher.Email{UID: 1, AccountID: "acct", From: "Ann <ann@example.com>", To: []string{"me@example.com"}, Subject: "Plan", Body: "The code is 1234"}
	for name, answer := range map[string]func(m *Model, smime, pgp bool) tea.Msg{
		"reply": func(_ *Model, smime, pgp bool) tea.Msg {
			return tui.ReplyToEmailMsg{Email: email, EncryptSMIME: smime, EncryptPGP: pgp}
		},
		"reply all": func(_ *Model, smime, pgp bool) tea.Msg {
			return tui.ReplyAllEmailMsg{Email: email, EncryptSMIME: smime, EncryptPGP: pgp}
		},
		"forward": func(m *Model, smime, pgp bool) tea.Msg {
			return send.LoadForwardAttachmentsCmd(m.config, tui.ForwardEmailMsg{Email: email, EncryptSMIME: smime, EncryptPGP: pgp}, "INBOX")()
		},
	} {
		for _, encrypted := range [][2]bool{{false, false}, {true, false}, {false, true}} {
			useFreshHome(t)
			m := newConfiguredModel(t)
			m.Update(answer(m, encrypted[0], encrypted[1]))
			composer := getCurrentComposer(m.current)
			if composer == nil {
				t.Fatalf("%s: the screen is a %T", name, m.current)
			}
			if draft := composer.ToDraft(); draft.EncryptSMIME != encrypted[0] || draft.EncryptPGP != encrypted[1] {
				t.Errorf("%s to an email encrypted with S/MIME %v, PGP %v: S/MIME is %v and PGP is %v", name, encrypted[0], encrypted[1], draft.EncryptSMIME, draft.EncryptPGP)
			}
		}
	}
}

// The user has to decide about an email that cannot be encrypted, so it must
// not reach the daemon, which would only fail once the composer is gone.
func TestEmailThatCannotBeEncryptedComesBack(t *testing.T) {
	useFreshHome(t)
	fake := newFakeService(true)
	useSlowService(t, fake)()
	m := newConfiguredModel(t)
	composer := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "ann@example.com", "Re: Plan", "Yes", true)
	m.current = composer
	msgs := startCmds(updateQuickly(t, m, tui.SendEmailMsg{To: "ann@example.com", Subject: "Re: Plan", Body: "Yes", AccountID: "acct", EncryptSMIME: true}))
	m.Update(awaitMsg[sendFinishedMsg](t, msgs, nil))
	if queued, _ := fake.counts(); queued != 0 || getCurrentComposer(m.current) != composer {
		t.Errorf("%d emails queued and the screen is a %T, want none and the composer", queued, m.current)
	}
	if toast := m.errorToast.Message; !strings.Contains(toast, "cannot encrypt") || !strings.Contains(toast, "ann@example.com") {
		t.Errorf("toast = %q, want it to say for whom the email cannot be encrypted", toast)
	}
}
