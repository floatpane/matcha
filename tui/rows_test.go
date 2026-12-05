package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestPaintRowHasExactWidth(t *testing.T) {
	styled := lipgloss.NewStyle().Bold(true).Render("Subject") + " — " + lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("2h ago")
	for _, content := range []string{"", "x", "hello world", styled, "宽字符宽字符", strings.Repeat("long ", 40)} {
		for _, width := range []int{1, 2, 5, 17, 80} {
			for _, state := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
				row := paintRow(content, width, state[0], state[1])
				if w := ansi.StringWidth(row); w != width {
					t.Errorf("paintRow(%q, %d, %v) is %d cells wide", ansi.Strip(content), width, state, w)
				}
				if strings.Contains(row, "\n") {
					t.Errorf("paintRow(%q, %d) spans several lines", ansi.Strip(content), width)
				}
			}
		}
	}
	if got := paintRow("abc", 0, true, false); got != "" {
		t.Errorf("a zero-width row rendered %q", got)
	}
}

func TestPaintRowKeepsText(t *testing.T) {
	for _, state := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		if got := ansi.Strip(paintRow("abc", 6, state[0], state[1])); got != "abc   " {
			t.Errorf("state %v: plain text %q, want %q", state, got, "abc   ")
		}
		if got := ansi.Strip(paintRow("abcdefgh", 4, state[0], state[1])); got != "abcd" {
			t.Errorf("state %v: truncated text %q, want %q", state, got, "abcd")
		}
	}
	if got := paintRow("abc", 5, false, false); got != "abc  " {
		t.Errorf("an idle row should be left unstyled, got %q", got)
	}
}

func TestPaintRowColorsByState(t *testing.T) {
	selection := ansi.Style{}.BackgroundColor(ui.SelectionBg).String()
	hover := ansi.Style{}.BackgroundColor(ui.HoverBg).String()
	if sel := paintRow("a", 3, true, true); !strings.Contains(sel, selection) || strings.Contains(sel, hover) {
		t.Errorf("a selected row (even if hovered) should use the selection background: %q", sel)
	}
	if hov := paintRow("a", 3, false, true); !strings.Contains(hov, hover) {
		t.Errorf("a hovered row should use the hover background: %q", hov)
	}
}

// TestPaintRowPairsTextWithTheBackground checks that a painted row gives
// its plain text the token's text color: while the terminal background is
// unknown the selection and hover colors are only guesses, and the
// terminal's own text color may not read on them.
func TestPaintRowPairsTextWithTheBackground(t *testing.T) {
	for _, dark := range []bool{true, false} {
		useTerminalBackground(t, nil, dark)
		RebuildStyles()
		for _, state := range [][2]bool{{true, false}, {false, true}} {
			fg, bg := ui.SelectionFg, ui.SelectionBg
			if state[1] {
				fg, bg = ui.HoverFg, ui.HoverBg
			}
			if isNoColor(fg) {
				t.Fatalf("dark=%v state %v: no text color while the background is unknown", dark, state)
			}
			if c := contrast(fg, bg); c < 4.5 {
				t.Errorf("dark=%v state %v: text contrast %.2f on the painted row, want at least 4.5", dark, state, c)
			}
			row := paintRow("abc", 5, state[0], state[1])
			on := ansi.Style{}.ForegroundColor(fg).String() + ansi.Style{}.BackgroundColor(bg).String()
			if !strings.HasPrefix(row, on) {
				t.Errorf("dark=%v state %v: row %q does not start with its text and background colors", dark, state, row)
			}
		}
	}
}

// TestPaintColorsSurvivesInnerResets checks that the colors are re-applied
// after every SGR sequence of the content that clears them, and only then.
func TestPaintColorsSurvivesInnerResets(t *testing.T) {
	fg, bg := lipgloss.Color("#e4e4e4"), lipgloss.Color("#202020")
	fgOn := ansi.Style{}.ForegroundColor(fg).String()
	bgOn := ansi.Style{}.BackgroundColor(bg).String()
	content := lipgloss.NewStyle().Bold(true).Render("bold") + // ends with ESC[m
		"\x1b[mplain" +
		"\x1b[0;1mreset-bold" +
		"\x1b[38;5;0mblack-fg" + // the 0 is a color index, not a reset
		"\x1b[39mdefault-fg" +
		"\x1b[48;5;196minner-bg\x1b[49mafter" +
		"\x1b[38:2::0:0:0mcolon" +
		"\x1b[0;38;5;42mreset-then-green" + // the reset's foreground is set again
		"\x1b[;3mempty-param"
	out := paintColors(content, fg, bg)

	if got := ansi.Strip(out); got != ansi.Strip(content) {
		t.Fatalf("text changed: %q, want %q", got, ansi.Strip(content))
	}
	if !strings.HasPrefix(out, fgOn+bgOn) {
		t.Fatalf("output does not start with the colors: %q", out)
	}
	for _, want := range []string{
		"\x1b[m" + fgOn + bgOn + "plain",
		"\x1b[0;1m" + fgOn + bgOn + "reset-bold",
		"\x1b[38;5;0mblack-fg",
		"\x1b[39m" + fgOn + "default-fg",
		"\x1b[48;5;196minner-bg",
		"\x1b[49m" + bgOn + "after",
		"\x1b[38:2::0:0:0mcolon",
		"\x1b[0;38;5;42m" + bgOn + "reset-then-green",
		"\x1b[;3m" + fgOn + bgOn + "empty-param",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %q", want, out)
		}
	}
	// Up front, then after each reset of that color: the foreground after
	// lipgloss' trailing reset, ESC[m, ESC[0;1m, ESC[39m and ESC[;3m; the
	// background after those but ESC[39m, and ESC[49m and ESC[0;38;5;42m.
	if got := strings.Count(out, fgOn); got != 6 {
		t.Errorf("foreground applied %d times, want 6: %q", got, out)
	}
	if got := strings.Count(out, bgOn); got != 7 {
		t.Errorf("background applied %d times, want 7: %q", got, out)
	}
	if !strings.HasSuffix(out, "\x1b[39m\x1b[49m") {
		t.Errorf("output should end by restoring the default colors: %q", out)
	}
}

// TestPaintColorsKeepsOtherSequences checks that escape sequences other
// than colors, such as hyperlinks, pass through painting untouched.
func TestPaintColorsKeepsOtherSequences(t *testing.T) {
	link := ansi.SetHyperlink("https://example.com") + "link" + ansi.ResetHyperlink()
	out := paintColors("see "+link+" now", lightText, lipgloss.Color("236"))
	if !strings.Contains(out, link) {
		t.Fatalf("the hyperlink was altered: %q", out)
	}
	if got := ansi.Strip(out); got != "see link now" {
		t.Fatalf("text changed: %q", got)
	}
}

// TestPaintColorsWithoutColor checks that NoColor leaves the terminal's
// own color alone: nothing is written for it.
func TestPaintColorsWithoutColor(t *testing.T) {
	const s = "x\x1b[mY"
	if out := paintColors(s, nil, nil); out != s {
		t.Errorf("nil colors changed the string: %q", out)
	}
	if out := paintColors(s, lipgloss.NoColor{}, lipgloss.NoColor{}); out != s {
		t.Errorf("NoColor changed the string: %q", out)
	}
	bgOn := ansi.Style{}.BackgroundColor(lipgloss.Color("236")).String()
	want := bgOn + "x\x1b[m" + bgOn + "Y\x1b[49m"
	if out := paintColors(s, lipgloss.NoColor{}, lipgloss.Color("236")); out != want {
		t.Errorf("a background alone = %q, want %q (the text keeps the terminal's color)", out, want)
	}
}

// TestSGRResets checks which SGR sequences leave the foreground or the
// background at the terminal default, the cue for painting it again.
func TestSGRResets(t *testing.T) {
	cases := []struct {
		seq    string
		fg, bg bool
	}{
		{"\x1b[m", true, true},
		{"\x1b[0m", true, true},
		{"\x1b[;1m", true, true},
		{"\x9b0m", true, true},
		{"\x1b[39m", true, false},
		{"\x1b[49m", false, true},
		{"\x1b[39;49m", true, true},
		{"\x1b[0;38;5;42m", false, true},
		{"\x1b[0;48;2;1;2;3m", true, false},
		{"\x1b[0;31;41m", false, false},
		{"\x1b[0;97m", false, true},
		{"\x1b[0;38:5:42m", false, true},
		{"\x1b[38;5;0m", false, false},
		{"\x1b[48;2;0;0;0m", false, false},
		{"\x1b[1;3m", false, false},
		{"\x1b[?25h", false, false},
		{"\x1b]8;;https://example.com\x07", false, false},
		{"plain", false, false},
	}
	for _, c := range cases {
		if fg, bg := sgrResets(c.seq); fg != c.fg || bg != c.bg {
			t.Errorf("sgrResets(%q) = %v, %v; want %v, %v", c.seq, fg, bg, c.fg, c.bg)
		}
	}
}

func TestSelectionMarkerIsOneCell(t *testing.T) {
	if got := selectionMarker(false); got != " " {
		t.Errorf("unselected marker = %q, want a blank", got)
	}
	sel := selectionMarker(true)
	if ansi.Strip(sel) != selectionGlyph || ansi.StringWidth(sel) != 1 {
		t.Errorf("selected marker = %q, want the one-cell %q", sel, selectionGlyph)
	}
}
