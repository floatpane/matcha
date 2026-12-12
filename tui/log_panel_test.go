package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestLogPanelTabsDoNotHideNewestLine: a tab measures zero cells when
// truncated but renders four wide, so an unexpanded tab made the line wrap
// and pushed the newest entry out of the panel.
func TestLogPanelTabsDoNotHideNewestLine(t *testing.T) {
	logger := &snapshotLogger{}
	logger.Write([]byte("first\n"))
	logger.Write([]byte("tabbed" + strings.Repeat("\t", 12) + "tail\x07\n"))
	logger.Write([]byte("newest\n"))

	panel := NewLogPanel(logger)
	panel.SetSize(40, 5)
	view := ansi.Strip(panel.View())
	lines := strings.Split(view, "\n")
	if len(lines) != 5 {
		t.Fatalf("panel is %d rows, want 5", len(lines))
	}
	if !strings.Contains(view, "newest") {
		t.Fatalf("newest log line hidden:\n%s", view)
	}
	for i, line := range lines {
		if w := ansi.StringWidth(line); w > 40 {
			t.Fatalf("row %d is %d wide", i, w)
		}
		if strings.ContainsAny(line, "\t\x07") {
			t.Fatalf("row %d still contains control characters: %q", i, line)
		}
	}
}

// The rule over the log panel is drawn in the border color. The rule is
// text, so the color has to be its foreground: a border color on a style
// without a border colors nothing, and the golden files, which strip
// colors, would not notice.
func TestLogPanelRuleUsesBorderColor(t *testing.T) {
	RebuildStyles()
	panel := NewLogPanel(&snapshotLogger{})
	panel.SetSize(40, 5)
	rule, _, _ := strings.Cut(panel.View(), "\n")
	if ansi.Strip(rule) != strings.Repeat("─", 40) {
		t.Fatalf("first row = %q, want the rule", ansi.Strip(rule))
	}
	border := ansi.Style{}.ForegroundColor(ui.Border).String()
	if !strings.Contains(rule, border) {
		t.Fatalf("rule = %q, want it drawn in the border color %q", rule, border)
	}
}
