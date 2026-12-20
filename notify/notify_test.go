package notify

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

// TestSendSound checks the command Send runs on each OS: macOS names the
// default sound only when sound is on, and Linux asks the notification
// server to suppress sound only when sound is off.
func TestSendSound(t *testing.T) {
	origGOOS, origExec := goos, execCommand
	t.Cleanup(func() { goos, execCommand = origGOOS, origExec })

	tests := []struct {
		goos  string
		sound bool
		want  []string
	}{
		{"darwin", true, []string{"osascript", "-e", `display notification "New mail" with title "Matcha" sound name "default"`}},
		{"darwin", false, []string{"osascript", "-e", `display notification "New mail" with title "Matcha"`}},
		{"linux", true, []string{"notify-send", "Matcha", "New mail"}},
		{"linux", false, []string{"notify-send", "--hint=boolean:suppress-sound:true", "Matcha", "New mail"}},
	}
	for _, tt := range tests {
		goos = tt.goos
		var got []string
		execCommand = func(name string, args ...string) *exec.Cmd {
			got = append([]string{name}, args...)
			// Run the test binary with no tests instead of the real command.
			return exec.Command(os.Args[0], "-test.run=^$")
		}
		if err := Send("Matcha", "New mail", tt.sound); err != nil {
			t.Fatalf("Send on %s (sound=%v): %v", tt.goos, tt.sound, err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Send on %s (sound=%v) ran %q, want %q", tt.goos, tt.sound, got, tt.want)
		}
	}
}
