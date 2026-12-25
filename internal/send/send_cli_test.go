package send

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/floatpane/matcha/internal/testhome"
)

// Without quotes around the subject, everything after its first word used to be
// left out, the body too.
func TestRunSendCLIRefusesUnexpectedArguments(t *testing.T) {
	testhome.Use(t, t.TempDir())
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	code := 0
	RunSendCLI([]string{"--to", "a@example.com", "--subject", "Hello", "world", "--body", "text"}, func(c int) { code = c })
	if code != 1 || !strings.Contains(output.String(), "unexpected arguments: [world --body text]") {
		t.Errorf("exit code %d, want 1 and the arguments in %q", code, output.String())
	}
}
