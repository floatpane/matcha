package cli

import (
	"bytes"
	"mime"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testsmtp"
)

// sendPatch runs `matcha send-patch` on a repository whose last commit is
// titled "Fix the greeting", with two accounts of srv.
func sendPatch(t *testing.T, srv *testsmtp.Server, args ...string) error {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.name", "Ada Lovelace")
	git("config", "user.email", "ada@example.com")
	for _, title := range []string{"Start", "Fix the greeting"} {
		if err := os.WriteFile(filepath.Join(repo, "greet.txt"), []byte(title), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "greet.txt")
		git("commit", "-m", title)
	}

	first, second := srv.Account(), srv.Account()
	second.ID, second.Email = "work", "work@example.com"
	configLoadConfig = func() (*config.Config, error) {
		return &config.Config{Accounts: []config.Account{first, second}}, nil
	}
	t.Cleanup(func() { configLoadConfig = config.LoadConfig })
	return RunSendPatch(append([]string{"--repo", repo}, args...))
}

func TestSendPatchDoesWhatTheFlagsSay(t *testing.T) {
	for _, tc := range []struct {
		name, from, subject string
		args, to            []string
	}{
		{"defaults", "sender@example.com", "[PATCH] Fix the greeting", []string{"--to", "a@example.com"}, []string{"a@example.com"}},
		{"account", "work@example.com", "[PATCH] Fix the greeting", []string{"--to", "a@example.com", "--from", "work@example.com"}, []string{"a@example.com"}},
		{"two recipients", "sender@example.com", "[PATCH] Fix the greeting", []string{"--to", "a@example.com, b@example.com"}, []string{"a@example.com", "b@example.com"}},
		{"version", "sender@example.com", "[PATCH v2] Fix the greeting", []string{"--to", "a@example.com", "--version", "2"}, []string{"a@example.com"}},
		{"subject", "sender@example.com", "[PATCH] Better title", []string{"--to", "a@example.com", "--subject", "Better title"}, []string{"a@example.com"}},
		{"version and subject", "sender@example.com", "[PATCH v3] Better title", []string{"--to", "a@example.com", "--subject", "Better title", "--version", "3"}, []string{"a@example.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testsmtp.Start(t)
			err := sendPatch(t, srv, tc.args...)
			mails := srv.Mails()
			if err != nil || len(mails) != 1 {
				t.Fatalf("sent %d emails (%v), want 1", len(mails), err)
			}
			if mails[0].From != tc.from || !slices.Equal(mails[0].To, tc.to) {
				t.Errorf("sent from %s to %q, want %s and %q", mails[0].From, mails[0].To, tc.from, tc.to)
			}
			msg, err := mail.ReadMessage(strings.NewReader(mails[0].Data))
			if err != nil {
				t.Fatal(err)
			}
			if got := msg.Header.Get("Subject"); got != tc.subject {
				t.Errorf("Subject = %q, want %q", got, tc.subject)
			}
		})
	}
}

func TestSendPatchReportsWhatItCannotDo(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--to", "a@example.com", "--from", "wrok@example.com"}, "wrok@example.com"},
		{[]string{"--to", "a@example.com", "HEAD~2..HEAD", "--cc", "c@example.com"}, "HEAD~2..HEAD"},
	} {
		srv := testsmtp.Start(t)
		err := sendPatch(t, srv, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("send-patch %v: err = %v, want one that names %s", tc.args, err, tc.want)
		}
		if mails := srv.Mails(); len(mails) > 0 {
			t.Errorf("send-patch %v sent %+v", tc.args, mails)
		}
	}

	srv := testsmtp.Start(t)
	srv.RefuseAfter(0)
	if err := sendPatch(t, srv, "--to", "a@example.com"); err == nil {
		t.Error("send-patch succeeded although the server refused the email")
	}
}

func TestOverrideSubject(t *testing.T) {
	const rest = "\nMIME-Version: 1.0\n\nSubject: not a header\n"
	for _, tc := range []struct{ header, title, want string }{
		{"Subject: [PATCH] Old", "New", "[PATCH] New"},
		{"Subject: [RFC PATCH v2 1/3] Old [title]", "New", "[RFC PATCH v2 1/3] New"},
		{"Subject: [PATCH] A title so long that git folds it in the middle of the\n sentence, and\n again", "New", "[PATCH] New"},
		{"Subject: [PATCH] =?UTF-8?q?=C3=9Cber?=\n =?UTF-8?q?setzung?=", "New", "[PATCH] New"},
		{"Subject: Old [title]", "New", "New"},
		{"Subject: [PATCH] Old", "Übersetzung " + strings.Repeat("sehr ", 30) + "verbessern", "[PATCH] Übersetzung " + strings.Repeat("sehr ", 30) + "verbessern"},
	} {
		got := overrideSubject([]byte("From: a@example.com\n"+tc.header+rest), tc.title)
		msg, err := mail.ReadMessage(bytes.NewReader(got))
		if err != nil {
			t.Fatal(err)
		}
		if subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); err != nil || subject != tc.want {
			t.Errorf("%q became %q (%v), want %q", tc.header, subject, err, tc.want)
		}
		if !bytes.HasSuffix(got, []byte(rest)) {
			t.Errorf("%q: the rest of the email changed: %q", tc.header, got)
		}
	}
}
