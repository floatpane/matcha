package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/floatpane/matcha/internal/testsmtp"
	"github.com/zalando/go-keyring"
)

func TestSendPatchSendsASeries(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	testhome.Use(t, t.TempDir())
	keyring.MockInit()
	srv := testsmtp.Start(t)
	if err := config.SaveConfig(&config.Config{Accounts: []config.Account{srv.Account()}}); err != nil {
		t.Fatal(err)
	}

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
	for _, message := range []string{"Start", "One\n\nCc: trailer@example.org", "Two"} {
		if err := os.WriteFile(filepath.Join(repo, "text"), []byte(message), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "text")
		git("commit", "-m", message)
	}
	sendPatches := func(args ...string) error {
		return RunSendPatch(append([]string{"--repo", repo, "--range", "HEAD~2..HEAD", "--to", "Jane Dev <jane@example.com>", "--cc", "maintainer@example.com"}, args...))
	}

	if err := sendPatches("--subject", "Other title"); err == nil || len(srv.Mails()) > 0 {
		t.Errorf("err = %v and %d emails for one subject and two patches, want an error and none", err, len(srv.Mails()))
	}

	if err := sendPatches(); err != nil {
		t.Fatal(err)
	}
	mails := srv.Mails()
	if len(mails) != 2 {
		t.Fatalf("sent %d emails for 2 patches", len(mails))
	}
	for i, email := range mails {
		if want := []string{"jane@example.com", "maintainer@example.com"}; !slices.Equal(email.To, want) {
			t.Errorf("patch %d went to %q, want %q", i+1, email.To, want)
		}
		if header, _, _ := strings.Cut(email.Data, "\n\n"); !strings.Contains(header, "\nCc: maintainer@example.com\n") {
			t.Errorf("patch %d has no Cc header:\n%s", i+1, header)
		}
	}
	if !strings.Contains(mails[0].Data, "\nCc: trailer@example.org\n") {
		t.Errorf("the commit message was changed:\n%s", mails[0].Data)
	}
}
