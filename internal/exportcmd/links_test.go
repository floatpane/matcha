package exportcmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/floatpane/matcha/tui"
)

func TestOpenLinkCmd(t *testing.T) {
	const raw = "https://example.org/a%20b?x=1&next=$HOME;v=2#here"
	var calls []string
	launch := func(s string) error {
		calls = append(calls, s)
		return nil
	}
	if msg := openLinkCmd(raw, launch)(); msg != nil || len(calls) != 1 || calls[0] != raw {
		t.Fatalf("got %v, calls %q", msg, calls)
	}
	for _, invalid := range []string{"file:///tmp", "javascript:alert(1)", "//example.org", "http:///x", "https://:80", "https://host/a\n", "https://host/?a=%zz", "https://host/\u009b"} {
		if _, ok := openLinkCmd(invalid, launch)().(tui.NotifyMsg); !ok || len(calls) != 1 {
			t.Fatalf("did not reject %q, calls %q", invalid, calls)
		}
	}
	failure := func(string) error { return errors.New("launcher missing") }
	if msg, ok := openLinkCmd(raw, failure)().(tui.NotifyMsg); !ok || !strings.Contains(msg.Message, "launcher missing") {
		t.Fatalf("missing launcher error: %v", msg)
	}
}
