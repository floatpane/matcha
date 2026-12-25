package notify

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

// TestSend checks the command Send runs on each OS: macOS names the default
// sound only when sound is on, and Linux asks the notification server to
// suppress sound only when sound is off. The text comes from emails, so it
// must never act as an option, a script or markup.
func TestSend(t *testing.T) {
	const title, body = `--urgency="critical"`, `<b>Q&A</b> "now"`
	macOS := func(script string) []string {
		return []string{"osascript", "-e", "on run argv", "-e", script, "-e", "end run", "--", title, body}
	}
	linux := []string{"notify-send", "--app-name=Matcha", "--icon=mail-unread", "--category=email.arrived"}
	text := []string{"--", title, `&lt;b&gt;Q&amp;A&lt;/b&gt; "now"`}

	origGOOS, origExec := goos, execCommand
	t.Cleanup(func() { goos, execCommand = origGOOS, origExec })

	tests := []struct {
		goos  string
		sound bool
		want  []string
	}{
		{"darwin", true, macOS(`display notification (item 2 of argv) with title (item 1 of argv) sound name "default"`)},
		{"darwin", false, macOS(`display notification (item 2 of argv) with title (item 1 of argv)`)},
		{"linux", true, slices.Concat(linux, text)},
		{"linux", false, slices.Concat(linux, []string{"--hint=boolean:suppress-sound:true"}, text)},
	}
	for _, tt := range tests {
		goos = tt.goos
		var got []string
		execCommand = func(name string, args ...string) *exec.Cmd {
			got = append([]string{name}, args...)
			// Run the test binary with no tests instead of the real command.
			return exec.Command(os.Args[0], "-test.run=^$")
		}
		if err := Send(title, body, tt.sound); err != nil {
			t.Fatalf("Send on %s (sound=%v): %v", tt.goos, tt.sound, err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Send on %s (sound=%v) ran %q, want %q", tt.goos, tt.sound, got, tt.want)
		}
	}
}
