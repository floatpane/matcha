package notify

import (
	"os/exec"
	"runtime"
	"strings"
)

// goos and execCommand are seams for tests.
var (
	goos        = runtime.GOOS
	execCommand = exec.Command
)

// escapeMarkup keeps the notification server from reading text as markup,
// which the body (not the title) may contain.
var escapeMarkup = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Send delivers a desktop notification for new mail with the given title and
// body, which may hold any text, such as the subject of an email.
// On macOS it uses osascript and plays the default sound when sound is
// true; on Linux it uses notify-send and asks the notification server to
// suppress sound when sound is false.
func Send(title, body string, sound bool) error {
	switch goos {
	case "darwin":
		// The text is passed as arguments, never as part of the script.
		script := "display notification (item 2 of argv) with title (item 1 of argv)"
		if sound {
			script += ` sound name "default"`
		}
		return execCommand("osascript", "-e", "on run argv", "-e", script, "-e", "end run", "--", title, body).Run()
	case "linux":
		args := []string{"--app-name=Matcha", "--icon=mail-unread", "--category=email.arrived"}
		if !sound {
			args = append(args, "--hint=boolean:suppress-sound:true")
		}
		// After "--", a title that starts with a dash is not an option.
		return execCommand("notify-send", append(args, "--", title, escapeMarkup.Replace(body))...).Run()
	default:
		return nil
	}
}
