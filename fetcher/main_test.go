package fetcher

import (
	"testing"
	"time"

	"github.com/floatpane/matcha/internal/testhome"
)

// TestMain keeps the tests away from the developer's real matcha config and
// caches.
func TestMain(m *testing.M) {
	replyTimeout = 2 * time.Second // set once: tests leave connections behind that read it
	testhome.Main(m)
}
