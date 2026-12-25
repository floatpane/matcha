package app

import (
	"bytes"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/sender"
	"github.com/floatpane/matcha/tui"
)

// Replying to all in a large group reaches everyone, in a message whose
// header lines are short enough for mail servers (RFC 5322 2.1.1).
func TestReplyAllReachesALargeGroup(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	group := make([]string, 60)
	for i := range group {
		group[i] = fmt.Sprintf("colleague%02d@corp.example.com", i)
	}
	m.Update(tui.ReplyAllEmailMsg{Email: fetcher.Email{
		From: "Boss <boss@corp.example.com>", To: append([]string{"me@example.com"}, group...), Subject: "Plan", AccountID: "acct",
	}})

	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) // from To around to Send
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	msgs := runBatch(cmd)
	i := slices.IndexFunc(msgs, func(msg tea.Msg) bool { _, ok := msg.(tui.SendEmailMsg); return ok })
	if i < 0 {
		t.Fatalf("the reply was not sent: %#v", msgs)
	}
	reply := msgs[i].(tui.SendEmailMsg)
	cc := send.SplitEmails(reply.Cc)
	if !slices.Equal(cc, group) {
		t.Fatalf("the reply goes to %d of %d people: %q", len(cc), len(group), cc)
	}

	raw, err := sender.BuildEmail(&m.config.Accounts[0], send.SplitEmails(reply.To), cc, nil, reply.Subject, reply.Body, "", nil, nil, "", nil, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	for line := range strings.SplitSeq(string(header), "\r\n") {
		if len(line) > 998 {
			t.Errorf("a header line is %d characters long: %.60q...", len(line), line)
		}
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	named, err := msg.Header.AddressList("Cc")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(named, group, func(a *mail.Address, want string) bool { return a.Address == want }) {
		t.Errorf("the message names %d of %d people in Cc: %v", len(named), len(group), named)
	}
}
