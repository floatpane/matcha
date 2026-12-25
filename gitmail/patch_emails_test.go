package gitmail_test

import (
	"bytes"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/gitmail"
)

// newRepo returns a repository with one commit and a function that runs git
// there.
func newRepo(t *testing.T, name string) (dir string, git func(args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir = t.TempDir()
	git = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init")
	git("config", "user.name", name)
	git("config", "user.email", strings.ToLower(name)+"@example.com")
	git("config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "text"), []byte("start\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "text")
	git("commit", "-m", "Start")
	return dir, git
}

// What is sent must give the same commits as the ones it was made from.
func TestPatchEmailsSurviveGitAm(t *testing.T) {
	t.Setenv("GIT_AUTHOR_DATE", "2020-01-01T12:00:00Z")
	dir, git := newRepo(t, "Sender")
	// A user may have set these for git send-email.
	for _, setting := range []string{"format.from=true", "format.thread=deep", "format.attach=x", "format.coverLetter=true"} {
		name, value, _ := strings.Cut(setting, "=")
		git("config", name, value)
	}
	for _, commit := range []struct{ author, message, text string }{
		{"Sender <sender@example.com>", "Written by the sender", "one\n"},
		{"Андрей Чернов <andriy@example.org>", "Written by somebody with a long name", "two\n"},
		{"Doe, Jane <jane@example.org>", "Fix\n\nTo: is no header here.\n.\n\nCc: stable@example.org", "three\n"},
		{"Sender <sender@example.com>", "Text that mail servers would change", "Größe\r\nno newline" + strings.Repeat("-", 2000)},
	} {
		if err := os.WriteFile(filepath.Join(dir, "text"), []byte(commit.text), 0o600); err != nil {
			t.Fatal(err)
		}
		git("commit", "-am", commit.message, "--author", commit.author)
	}

	mbox, err := gitmail.GeneratePatch(dir, "HEAD~4..HEAD")
	if err != nil {
		t.Fatal(err)
	}
	emails, err := gitmail.PatchEmails(mbox, "Sender <sender@example.com>")
	if err != nil || len(emails) != 4 {
		t.Fatalf("got %d emails (%v) for 4 patches", len(emails), err)
	}

	_, gitOther := newRepo(t, "Maintainer")
	var first string
	for i, email := range emails {
		for line := range strings.SplitSeq(string(email), "\r\n") {
			if len(line) > 998 || strings.ContainsAny(line, "\r\n") {
				t.Errorf("mail servers may change this line of email %d: %.80q", i+1, line)
			}
		}
		msg, err := mail.ReadMessage(bytes.NewReader(email))
		if err != nil {
			t.Fatal(err)
		}
		if from := msg.Header.Get("From"); from != "Sender <sender@example.com>" {
			t.Errorf("email %d is from %q, want the sender", i+1, from)
		}
		if date, err := msg.Header.Date(); err != nil || time.Since(date).Abs() > time.Minute {
			t.Errorf("email %d is dated %s (%v), want now", i+1, date, err)
		}
		if replyTo := msg.Header.Get("In-Reply-To"); replyTo != first || msg.Header.Get("References") != first {
			t.Errorf("email %d replies to %q, want %q", i+1, replyTo, first)
		}
		if i == 0 {
			first = msg.Header.Get("Message-ID")
		}

		file := filepath.Join(t.TempDir(), "patch.eml")
		if err := os.WriteFile(file, email, 0o600); err != nil {
			t.Fatal(err)
		}
		gitOther("am", file)
	}
	for _, format := range []string{"%an <%ae>", "%B", "%T"} {
		if got, want := gitOther("log", "-4", "--format="+format), git("log", "-4", "--format="+format); got != want {
			t.Errorf("git am made %s\nwant %s", got, want)
		}
	}
}
