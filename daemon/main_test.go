package daemon

import (
	"testing"

	"github.com/floatpane/matcha/internal/testhome"
)

// TestMain keeps the tests away from the developer's real matcha config and
// caches, and from the desktop.
func TestMain(m *testing.M) {
	notifyDesktop = func(string, string, bool) error { return nil }
	testhome.Main(m)
}
