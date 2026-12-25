package config

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestTwoProcessesKeepEachOthersDrafts: the app and the daemon both change the
// drafts. Each used to write back what it had read before the other's change,
// so a draft was lost or one that had been sent came back.
func TestTwoProcessesKeepEachOthersDrafts(t *testing.T) {
	const drafts = 60
	home := os.Getenv("MATCHA_TEST_HOME")
	name := "second"
	var second *exec.Cmd
	if home == "" {
		home, name = isolateHome(t), "first"
		second = exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
		second.Env = append(os.Environ(), "MATCHA_TEST_HOME="+home)
		if err := second.Start(); err != nil {
			t.Fatal(err)
		}
	} else {
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
	}

	// Both start once both are there.
	if err := SaveDraft(Draft{ID: name}); err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); GetDraft("first") == nil || GetDraft("second") == nil; time.Sleep(time.Millisecond) {
		if time.Since(start) > 30*time.Second {
			t.Fatal("the other process did not start")
		}
	}
	for i := range drafts {
		if err := SaveDraft(Draft{ID: fmt.Sprint(name, i)}); err != nil {
			t.Fatal(err)
		}
	}
	if second == nil {
		return
	}

	if err := second.Wait(); err != nil {
		t.Fatalf("second process: %v", err)
	}
	if got, want := len(GetAllDrafts()), 2+2*drafts; got != want {
		t.Errorf("%d of the %d drafts two processes saved are left", got, want)
	}
}

func TestLockOfAHangingProcessIsNotWaitedForForever(t *testing.T) {
	isolateHome(t)
	path, err := draftsFile()
	if err != nil {
		t.Fatal(err)
	}
	previous := processLockWait
	processLockWait = 20 * time.Millisecond
	t.Cleanup(func() { processLockWait = previous })
	defer lockProcesses(path)() // a lock taken twice, as by another process

	if err := SaveDraft(Draft{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if GetDraft("a") == nil {
		t.Error("the draft was not saved")
	}
}
