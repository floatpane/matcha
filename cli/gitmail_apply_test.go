package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const greetPatch = `From: Ada Lovelace <ada@example.com>
Subject: [PATCH] greet: change the world

---
diff --git a/greet.txt b/greet.txt
--- a/greet.txt
+++ b/greet.txt
@@ -1,3 +1,3 @@
 hello
-world
+there
 bye
-- 
2.45.1
`

func TestRunApplyReadsFlagsAfterTheFile(t *testing.T) {
	t.Chdir(t.TempDir())
	const before, after = "hello\nworld\nbye\n", "hello\nthere\nbye\n"
	patch, repo := filepath.Join(t.TempDir(), "fix.patch"), t.TempDir()
	target := filepath.Join(repo, "greet.txt")
	for path, content := range map[string]string{patch: greetPatch, target: before} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{patch, "--repo", repo, "--check"}, before},
		{[]string{patch, "--repo", repo}, after},
		{[]string{"--repo", repo, patch, "--reverse"}, before},
	} {
		if err := RunApply(step.args); err != nil {
			t.Fatalf("matcha apply %v: %v", step.args, err)
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != step.want {
			t.Errorf("matcha apply %v left %q (%v), want %q", step.args, got, err, step.want)
		}
	}

	if err := RunApply([]string{patch, "second.patch", "--repo", repo}); err == nil || !strings.Contains(err.Error(), "second.patch") {
		t.Errorf("err = %v for a second patch file, want one that names it", err)
	}
}
