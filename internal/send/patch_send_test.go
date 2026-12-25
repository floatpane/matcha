package send

import (
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testsmtp"
	"github.com/floatpane/matcha/tui"
)

// sendSeries sends a patch for each of two commits from the patch form.
func sendSeries(t *testing.T, srv *testsmtp.Server) tui.EmailResultMsg {
	t.Helper()
	dir := t.TempDir()
	gitInit(t, dir)
	for _, message := range []string{"Start", "One\n\nCc: trailer@example.org", "Two\n\nCc: trailer@example.org"} {
		if err := os.WriteFile(filepath.Join(dir, "text"), []byte(message), 0o600); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "add", "text")
		gitRun(t, dir, "commit", "-m", message)
	}
	deps := &Dependencies{Config: &config.Config{Accounts: []config.Account{srv.Account()}}}
	form := tui.SendPatchMsg{To: "Jane Dev <jane@example.com>, list@example.com", Cc: "maintainer@example.com", RepoDir: dir, CommitRange: "HEAD~2..HEAD", AccountID: "test"}
	generated := SendPatchCmd(deps, form)().(tui.PatchGeneratedMsg)
	if generated.Err != nil {
		t.Fatal(generated.Err)
	}
	return SendRawPatchCmd(deps, form, generated.RawPatch)().(tui.EmailResultMsg)
}

func TestSendRawPatchSendsEachPatchToEverybody(t *testing.T) {
	srv := testsmtp.Start(t)
	if result := sendSeries(t, srv); result.Err != nil {
		t.Fatal(result.Err)
	}
	mails := srv.Mails()
	if len(mails) != 2 {
		t.Fatalf("sent %d emails for 2 patches", len(mails))
	}
	for i, subject := range []string{"[PATCH 1/2] One", "[PATCH 2/2] Two"} {
		if want := []string{"jane@example.com", "list@example.com", "maintainer@example.com"}; !slices.Equal(mails[i].To, want) {
			t.Errorf("patch %d went to %q, want %q", i+1, mails[i].To, want)
		}
		msg, err := mail.ReadMessage(strings.NewReader(mails[i].Data))
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{
			"From":    "Test Sender <sender@example.com>",
			"To":      "Jane Dev <jane@example.com>, list@example.com",
			"Cc":      "maintainer@example.com",
			"Subject": subject,
		} {
			if got := msg.Header.Get(name); got != want {
				t.Errorf("patch %d has %s: %q, want %q", i+1, name, got, want)
			}
		}
		if !strings.Contains(mails[i].Data, "\n\nFrom: Test User <test@example.com>\n\nCc: trailer@example.org\n") {
			t.Errorf("patch %d lost its author or the commit message:\n%s", i+1, mails[i].Data)
		}
	}
}

func TestSendRawPatchSaysWhatWasSentWhenASeriesFails(t *testing.T) {
	srv := testsmtp.Start(t)
	srv.RefuseAfter(1)
	if err := sendSeries(t, srv).Err; err == nil || !strings.Contains(err.Error(), "sent 1 of 2 patches") {
		t.Errorf("err = %v, want one that says that 1 of 2 patches was sent", err)
	}
}

// git format-patch and git send-email name the author of a commit that somebody
// else sends at the start of the text.
func TestApplyPatchCmdTakesTheAuthorFromTheText(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "greet.txt"), []byte("hello\nworld\nbye\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	staged, ok := ApplyPatchCmd(dir, tui.ApplyPatchMsg{
		RawEmail: "From: Doe, Jane <jane@example.org>\n\n" + patchEmailBody,
		Subject:  "[PATCH] fix greeting",
		From:     "List <list@example.com>",
	})().(tui.PatchStagedMsg)
	if !ok {
		t.Fatal("the patch was not staged")
	}
	if out, err := commitPatchCommand(dir, staged).CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	if author := gitLogAuthor(t, dir); author != "Doe, Jane <jane@example.org>" {
		t.Errorf("author = %q, want the one in the text", author)
	}
	if message := gitLogFullMessage(t, dir); !strings.HasPrefix(message, "fix greeting\n\nFix the greeting") {
		t.Errorf("the commit message is %q", message)
	}
}
