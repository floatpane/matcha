package notify

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

// TestSendMacOSSound checks the osascript command Send runs on macOS: the
// default sound is named only when sound is on.
func TestSendMacOSSound(t *testing.T) {
	origGOOS, origExec := goos, execCommand
	t.Cleanup(func() { goos, execCommand = origGOOS, origExec })
	goos = "darwin"

	tests := []struct {
		sound bool
		want  []string
	}{
		{true, []string{"osascript", "-e", `display notification "New mail" with title "Matcha" sound name "default"`}},
		{false, []string{"osascript", "-e", `display notification "New mail" with title "Matcha"`}},
	}
	for _, tt := range tests {
		var got []string
		execCommand = func(name string, args ...string) *exec.Cmd {
			got = append([]string{name}, args...)
			// Run the test binary with no tests instead of osascript.
			return exec.Command(os.Args[0], "-test.run=^$")
		}
		if err := Send("Matcha", "New mail", tt.sound); err != nil {
			t.Fatalf("Send(sound=%v): %v", tt.sound, err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Send(sound=%v) ran %q, want %q", tt.sound, got, tt.want)
		}
	}
}
