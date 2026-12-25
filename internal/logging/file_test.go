package logging

import (
	"os"
	"runtime"
	"testing"

	"github.com/floatpane/matcha/internal/testhome"
)

func TestOpenFileAppendsAndRotates(t *testing.T) {
	testhome.Use(t, t.TempDir())
	write := func(text string) {
		t.Helper()
		f := OpenFile("test.log")
		if f == nil {
			t.Fatal("OpenFile = nil")
		}
		defer f.Close()
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		data, _ := os.ReadFile(FilePath(name))
		return string(data)
	}

	write("a")
	write("b")
	if got := read("test.log"); got != "ab" {
		t.Fatalf("log = %q, want both writes", got)
	}
	info, err := os.Stat(FilePath("test.log"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}

	if err := os.Truncate(FilePath("test.log"), maxFileSize+1); err != nil {
		t.Fatal(err)
	}
	write("c")
	if got := read("test.log"); got != "c" {
		t.Errorf("log after rotation = %d bytes, want only the new write", len(got))
	}
	if got := read("test.log.1"); len(got) != maxFileSize+1 {
		t.Errorf("rotated log = %d bytes, want the old log", len(got))
	}
}
