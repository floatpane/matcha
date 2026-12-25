package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/floatpane/matcha/config"
)

// RunConfig handles `matcha config [plugin_name]`.
func RunConfig(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: matcha config [plugin_name]")
	}

	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}

	cfgDir, err := config.GetConfigDir()
	if err != nil {
		return fmt.Errorf("cannot find config directory: %w", err)
	}

	var target string
	if len(args) == 0 {
		target = filepath.Join(cfgDir, "config.json")
	} else {
		name := args[0]
		// Add .lua extension if not present
		if filepath.Ext(name) != ".lua" {
			name += ".lua"
		}
		target = filepath.Join(cfgDir, "plugins", name)
	}

	if _, err := os.Stat(target); os.IsNotExist(err) {
		return fmt.Errorf("file not found: %s", target)
	}

	cmd := exec.Command(editor, target) //nolint:noctx
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
