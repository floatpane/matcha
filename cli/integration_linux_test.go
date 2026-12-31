package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatpane/matcha/internal/testhome"
)

func TestLinuxHandlerExecutable(t *testing.T) {
	home := t.TempDir()
	testhome.Use(t, home)
	t.Chdir(home)
	writeExecutable := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(filepath.Join(home, "xdg-mime"))
	exe := filepath.Join(home, "Cellar", "matcha", "1.9.0", "bin", "matcha")
	next := filepath.Join(home, "Cellar", "matcha", "1.9.1", "bin", "matcha")
	writeExecutable(exe)
	writeExecutable(next)

	for _, tc := range []struct {
		name    string
		dir     string
		target  string
		useLink bool
	}{
		{"upgrade", filepath.Join(home, "bin"), exe, true},
		{"different install", filepath.Join(home, "other"), next, false},
		{"relative path", "relative", exe, false},
		{"space", filepath.Join(home, "my bin"), exe, false},
		{"field code", filepath.Join(home, "%u"), exe, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Mkdir(tc.dir, 0750); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(tc.dir, "matcha")
			if err := os.Symlink(tc.target, link); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", tc.dir+":"+home)
			if err := setupMailtoLinux(io.Discard, exe); err != nil {
				t.Fatal(err)
			}
			if err := setupProtocolLinux(io.Discard, exe); err != nil {
				t.Fatal(err)
			}

			want, target := exe, exe
			if tc.useLink {
				want, target = link, next
				// Homebrew retargets the symlink when it upgrades the package.
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(next, link); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"matcha.desktop", "matcha-protocol.desktop"} {
				data, err := os.ReadFile(filepath.Join(home, ".local", "share", "applications", name))
				if err != nil {
					t.Fatal(err)
				}
				_, rest, _ := strings.Cut(string(data), "\nExec=")
				command, _, _ := strings.Cut(rest, "\n")
				if command != want+" %u" {
					t.Errorf("%s: got Exec=%q, want %q", name, command, want+" %u")
				}
				got, err := filepath.EvalSymlinks(strings.TrimSuffix(command, " %u"))
				if err != nil || got != target {
					t.Errorf("%s: executable resolves to %q, %v; want %q", name, got, err, target)
				}
			}
		})
	}
}
