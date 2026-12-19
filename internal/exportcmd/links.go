package exportcmd

import (
	"fmt"
	"os/exec"
	"runtime"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/tui"
	"github.com/floatpane/matcha/view"
)

// OpenLinkCmd opens a selected email link in the system browser.
func OpenLinkCmd(raw string) tea.Cmd {
	return openLinkCmd(raw, launchBrowser)
}

func openLinkCmd(raw string, launch func(string) error) tea.Cmd {
	return func() tea.Msg {
		if view.HTTPLinkHost(raw) == "" {
			return tui.NotifyMsg{Message: "Invalid HTTP or HTTPS link"}
		}
		if err := launch(raw); err != nil {
			return tui.NotifyMsg{Message: fmt.Sprintf("Failed to open link: %v", err)}
		}
		return nil
	}
}

func launchBrowser(raw string) error {
	switch runtime.GOOS {
	case goosDarwin:
		return exec.Command("open", raw).Run() //nolint:noctx
	case goosLinux:
		return exec.Command("xdg-open", raw).Run() //nolint:noctx
	case goosWindows:
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", raw).Run() //nolint:noctx
	default:
		return fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
}
