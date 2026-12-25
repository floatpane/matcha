package daemonclient

import (
	"log"
	"os"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemon"
	"github.com/floatpane/matcha/internal/testhome"
)

// TestMain keeps the tests away from the developer's real matcha config. The
// test binary is also the daemon that StartDaemon runs in a test.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		if err := daemon.New(&config.Config{}).Run(); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}
	testhome.Main(m)
}
