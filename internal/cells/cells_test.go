package cells

import (
	"slices"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestLikeTheLibraries compares every pair of these pieces of text, so that
// each also comes before and after all the others.
func TestLikeTheLibraries(t *testing.T) {
	plain := []string{
		"", "some text", "  blanks  ", "\x1b[31mred\x1b[m", "\x1b[1;38;2;1;2;3mbold\x1b[0m",
		"\x1b]8;;https://example.com/a?b=c\alink\x1b]8;;\a", "\x1b]8;id=1;https://example.com\x1b\\link\x1b]8;;\x1b\\",
		"日本語", "│ …", "👨‍👩‍👧", "\u00a0", "\u200b",
	}
	other := []string{
		"\x1b[31m", "\x1b[22;23m", "\x1b]8;;https://example.com\a", "\x1b]8;;https://example.com/Ü\a", "\x1b]8;;https://exam",
		"\x1b[2J", "\x1b[4:3m", "\x1b]0;title\a", "\x1bP", "\x1b", "\x1b[3", "\t", "\r", "\a", "\x7f",
		"e\u0301", " \u0301", "\u0301", "1\ufe0f\u20e3", "a\u0903", "\u3000\u0301", "\u0600", "\x9b31m", "\xc3", "\xff",
	}
	for _, line := range plain {
		if _, ok := Measure(line); !ok {
			t.Errorf("%q is not plain", line)
		}
	}
	all := slices.Concat(plain, other)
	for _, a := range all {
		for _, b := range all {
			line := a + b
			width, ok := Measure(line)
			if want := ansi.StringWidth(line); width != want {
				t.Errorf("Measure(%q) = %d, want %d", line, width, want)
			}
			if ok && width > 0 && lipgloss.Wrap(line, width, "") != line {
				t.Errorf("%q is plain, but lipgloss changes it", line)
			}
			if got, want := Strip(line), ansi.Strip(line); got != want {
				t.Errorf("Strip(%q) = %q, want %q", line, got, want)
			}
		}
	}
}
