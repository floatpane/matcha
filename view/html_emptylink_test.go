package view

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestImageOnlyLinkDoesNotPrintURL(t *testing.T) {
	t.Setenv("TERM", "foot")
	t.Setenv("TERM_PROGRAM", "")
	const target = "https://click.example.com/?qs=VERYLONGTRACKINGTOKEN"
	body := `<p>Hi <a href="https://shop.example.com/">shop now</a></p>` +
		`<a href="` + target + `"><img src="https://img.example.com/ribbon.png" alt="Holiday Ribbon"></a>` +
		`<a href="https://empty.example.com/">&nbsp;</a>`
	out, _, err := ProcessBody(body, "text/html", lipgloss.NewStyle(), lipgloss.NewStyle(), lipgloss.NewStyle(), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "VERYLONGTRACKINGTOKEN") || strings.Contains(out, "empty.example.com") {
		t.Fatalf("empty link printed its URL:\n%q", out)
	}
	if !strings.Contains(out, "shop now") || !strings.Contains(out, "\x1b]8;;https://shop.example.com/") {
		t.Fatalf("text link missing or not OSC 8:\n%q", out)
	}
}
