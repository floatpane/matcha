package notify

import (
	"fmt"
	"os/exec"
	"runtime"
)

// goos and execCommand are seams for tests.
var (
	goos        = runtime.GOOS
	execCommand = exec.Command
)

// Send delivers a desktop notification with the given title and body.
// On macOS it uses osascript and plays the default sound when sound is
// true; on Linux it uses notify-send and asks the notification server to
// suppress sound when sound is false.
func Send(title, body string, sound bool) error {
	switch goos {
	case "darwin":
		script := fmt.Sprintf(`display notification %q with title %q`, body, title)
		if sound {
			script += ` sound name "default"`
		}
		return execCommand("osascript", "-e", script).Run()
	case "linux":
		args := []string{title, body}
		if !sound {
			args = append([]string{"--hint=boolean:suppress-sound:true"}, args...)
		}
		return execCommand("notify-send", args...).Run()
	default:
		return nil
	}
}
