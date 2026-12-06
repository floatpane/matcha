package plugin

import (
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func loadBundled(t *testing.T, name string) *Manager {
	t.Helper()
	setTestHome(t)
	m := newTestManager()
	t.Cleanup(m.Close)
	m.loadPlugin(name, "../plugins/"+name+".lua")
	if n, ok := m.TakePendingNotification(); ok {
		t.Fatalf("loading %s: %s", name, n.Message)
	}
	return m
}

func TestBundledBodyRenderPlugins(t *testing.T) {
	cases := []struct {
		plugin, body, want string
	}{
		{"otp_code", "<p>Your verification code is <b>482 913</b>.</p>", "4 8 2 9 1 3"},
		{"otp_code", "Enter 4821 to verify your email", "4 8 2 1"},
		{"otp_code", "Please do a code review on PR #1234 today", ""},
		{"otp_code", "Questions about your code? Call 555-123-4567", ""},
		{"link_guard", `<a href="https://paypa1-secure.com/x">www.paypal.com</a>`, "says paypal.com but goes elsewhere"},
		{"link_guard", `<a href="http://192.168.1.1/">Login</a>`, "raw IP address"},
		{"link_guard", `<a href="https://github.com/a">README.md</a>`, "all clear"},
		{"meeting_join", "Join https://meet.google.com/abc-defg-hij now", "Google Meet"},
		{"meeting_join", "https://us02web.zoom.us/j/881?pwd=x Meeting ID: 881 234 Passcode: 9k2Lq", "9k2Lq"},
		{"quote_fold", "Sounds good!\n\nOn Mon, Jun 1, 2026 Jane <j@x.com>\nwrote:\n> a\n> b\n> c\n> d", "6 quoted lines hidden"},
		{"quote_fold", "\x1b[1mHey\x1b[0m\n\n\x1b[2m> a\x1b[0m\n> b\n> c\n> d", "4 quoted lines hidden"},
		{"quote_fold", "---- Forwarded message ----\nFrom: Bob\nDate: today\n\nbody\n1\n2\n3", ""},
	}
	for _, tc := range cases {
		m := loadBundled(t, tc.plugin)
		email := m.EmailToTable(1, "a@x.com", nil, "hi", time.Now(), false, "acc", "INBOX")
		got := m.CallBodyRenderHook(email, tc.body, tc.body)
		if tc.want == "" {
			if got != tc.body {
				t.Errorf("%s changed %q into %q", tc.plugin, tc.body, got)
			}
		} else if !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q missing %q in %q", tc.plugin, tc.body, tc.want, got)
		}
	}
}

func TestBundledFollowUp(t *testing.T) {
	m := loadBundled(t, "follow_up")
	email := m.EmailToTable(7, "Jane <j@x.com>", nil, "Budget", time.Now(), false, "acc", "INBOX")
	m.CallKeyBinding(m.Bindings(StatusInbox)[0], email)
	m.CallHook(HookEmailViewed, email)
	if got := m.StatusText(StatusEmailView); got != "⚑ follow up in 3 days" {
		t.Fatalf("status = %q", got)
	}
	m.CallSendHook(HookEmailSendAfter, "j@x.com", "", "RE: Budget", "acc")
	m.CallHook(HookEmailViewed, email)
	if got := m.StatusText(StatusEmailView); got != "" {
		t.Fatalf("reply should clear follow-up, status = %q", got)
	}
}

func TestBundledSnippets(t *testing.T) {
	m := loadBundled(t, "snippets")
	state := m.LuaState().NewTable()
	state.RawSetString("body", lua.LString("Hello"))
	state.RawSetString("to", lua.LString("john.smith@x.com"))
	run := func(input string) {
		m.CallKeyBinding(m.Bindings(StatusComposer)[0], state)
		p, ok := m.TakePendingPrompt()
		if !ok {
			t.Fatal("expected prompt")
		}
		m.ResolvePrompt(p, input)
	}
	run("+sig Cheers\\nJohn")
	run("sig")
	if got := m.TakePendingFields()["body"]; got != "Hello\nCheers\nJohn" {
		t.Fatalf("body = %q", got)
	}
	run("ac")
	if got := m.TakePendingFields()["body"]; !strings.HasPrefix(got, "Hello\nHi John,") {
		t.Fatalf("body = %q", got)
	}
}
