package testhome

import (
	"os"
	"strings"
	"testing"
)

func TestIsolateCoversEveryHomeVariable(t *testing.T) {
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, "/real/"+key)
	}
	cleanup, err := Isolate()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	home, err := os.UserHomeDir()
	if err != nil || home == "/real/HOME" || home == "/real/USERPROFILE" {
		t.Fatalf("os.UserHomeDir() = %q, %v; want the temporary home", home, err)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		if v := os.Getenv(key); v == "/real/"+key {
			t.Errorf("%s still points at the real profile", key)
		}
	}
	if os.Getenv("XDG_CONFIG_HOME") != "" {
		t.Error("XDG_CONFIG_HOME was not cleared")
	}
}

func TestUsePointsEveryHomeVariableAtDirUntilTheTestEnds(t *testing.T) {
	keys := []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"}
	for _, key := range keys {
		t.Setenv(key, "/shared/"+key)
	}
	dir := t.TempDir()
	t.Run("use", func(t *testing.T) {
		Use(t, dir)
		if home, err := os.UserHomeDir(); err != nil || home != dir {
			t.Fatalf("os.UserHomeDir() = %q, %v; want %q", home, err, dir)
		}
		for _, key := range keys {
			if v := os.Getenv(key); !strings.HasPrefix(v, dir) {
				t.Errorf("%s = %q, want a path in %q", key, v, dir)
			}
		}
	})
	for _, key := range keys {
		if v := os.Getenv(key); v != "/shared/"+key {
			t.Errorf("%s = %q once the test ended, want it restored", key, v)
		}
	}
}
