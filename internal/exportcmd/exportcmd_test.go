package exportcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

func TestSanitizeFilenameTruncatesCJKOnUTF8Boundary(t *testing.T) {
	name := strings.Repeat("文", 100) + ".txt"

	got := SanitizeFilename(name)

	if !utf8.ValidString(got) {
		t.Fatalf("SanitizeFilename returned invalid UTF-8: %q", got)
	}
	if len(got) > 255 {
		t.Fatalf("SanitizeFilename returned %d bytes, want at most 255", len(got))
	}
	if filepath.Ext(got) != ".txt" {
		t.Fatalf("SanitizeFilename lost extension: got %q", got)
	}
}

func TestSanitizeFilenameTruncatesEmojiOnUTF8Boundary(t *testing.T) {
	name := strings.Repeat("🚀", 80) + ".log"

	got := SanitizeFilename(name)

	if !utf8.ValidString(got) {
		t.Fatalf("SanitizeFilename returned invalid UTF-8: %q", got)
	}
	if len(got) > 255 {
		t.Fatalf("SanitizeFilename returned %d bytes, want at most 255", len(got))
	}
	if filepath.Ext(got) != ".log" {
		t.Fatalf("SanitizeFilename lost extension: got %q", got)
	}
}

func TestExportEmailCmdWritesPlainText(t *testing.T) {
	raw := []byte("From: a@example.com\r\n" +
		"Subject: Hi\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=b\r\n" +
		"\r\n" +
		"--b\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"Just the text.\r\n" +
		"--b\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"\r\n" +
		"<p>Just the <b>text</b>.</p>\r\n" +
		"--b--\r\n")

	orig := fetchRawMessage
	t.Cleanup(func() { fetchRawMessage = orig })
	fetchRawMessage = func(_ *config.Account, folder string, uid uint32) ([]byte, error) {
		if folder != "Archive" || uid != 7 {
			t.Errorf("fetched %s/%d, want Archive/7", folder, uid)
		}
		return raw, nil
	}

	cfg := &config.Config{Accounts: []config.Account{{ID: "a"}}}
	path := filepath.Join(t.TempDir(), "Hi.txt")
	res := ExportEmailCmd(cfg, fetcher.Email{UID: 7}, "a", "Archive", "text", path)().(tui.EmailExportedMsg)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "Just the text.\n" {
		t.Fatalf("exported %q, want %q", got, "Just the text.\n")
	}
}
