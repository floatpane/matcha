package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/floatpane/matcha/internal/testhome"
)

// TestMatcha runs matcha itself when TestCommandLineErrors starts this program.
func TestMatcha(t *testing.T) {
	args := os.Getenv("MATCHA_TEST_ARGS")
	if args == "" {
		t.Skip("only for TestCommandLineErrors")
	}
	os.Args = append([]string{"matcha"}, strings.Fields(args)...)
	main()
}

func TestCommandLineErrors(t *testing.T) {
	testhome.Use(t, t.TempDir())
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1") // a broken check must not start a real update
	for args, want := range map[string]string{
		"lisst INBOX":     `unknown command "lisst"`,
		"--lgos":          `unknown command "--lgos"`,
		"contacts":        "usage: matcha contacts <export|sync>",
		"contacts exprt":  "usage: matcha contacts <export|sync>",
		"update --help":   "matcha update takes no arguments",
		"dict add en de":  "matcha dict add <language-code>",
		"install one two": "usage: matcha install",
		"config one two":  "usage: matcha config",
	} {
		var stderr bytes.Buffer
		cmd := exec.Command(os.Args[0], "-test.run=^TestMatcha$")
		cmd.Env = append(os.Environ(), "MATCHA_TEST_ARGS="+args)
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("matcha %s: %v with %q, want exit status 1 and %q", args, err, stderr.String(), want)
		}
	}
}
