// Package cells measures and cleans styled terminal text. It does what the
// ansi package does, but takes a fraction of the time for the usual text of a
// long email: ASCII with colors and links.
package cells

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Measure returns the width of line in cells, like ansi.StringWidth. plain
// reports that lipgloss leaves the line as it is where it fits: the line has
// no control characters, and no escape sequences but colors and links, which
// it switches off again.
func Measure(line string) (width int, plain bool) {
	plain = true
	colored, linked := false, false
	for i := 0; i < len(line); {
		c := line[i]
		if c >= ' ' && c < 0x7f && (i+1 == len(line) || line[i+1] < utf8.RuneSelf) {
			width++
			i++
			continue
		}
		if end, link, on := sequence(line, i); end > 0 {
			if link {
				linked = on
			} else {
				colored = on
			}
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		if r < ' ' || r == 0x7f || r == utf8.RuneError {
			return width + ansi.StringWidth(line[i:]), false
		}
		cluster, w := ansi.FirstGraphemeCluster(line[i:], ansi.GraphemeWidth)
		if len(cluster) > size && (r < utf8.RuneSelf || unicode.IsSpace(r) || !utf8.ValidString(cluster)) {
			plain = false // ansi.Wrap takes these apart
		}
		width += w
		i += len(cluster)
	}
	return width, plain && !colored && !linked
}

// Strip removes the escape sequences from text, like ansi.Strip.
func Strip(text string) string {
	if !utf8.ValidString(text) {
		return ansi.Strip(text)
	}
	var b strings.Builder
	start := 0
	for i := 0; i < len(text); {
		if text[i] != ansi.ESC {
			i++
			continue
		}
		end, _, _ := sequence(text, i)
		if end < 0 {
			return ansi.Strip(text)
		}
		b.WriteString(text[start:i])
		i, start = end, end
	}
	b.WriteString(text[start:])
	return b.String()
}

// sequence returns the end of the escape sequence at text[start] if it is one
// for a color or a link, and whether it switches it on. Anything else has the
// end -1.
func sequence(text string, start int) (end int, link, on bool) {
	switch rest := text[start:]; {
	case strings.HasPrefix(rest, "\x1b["):
		n := 2
		for n < len(rest) && (rest[n] >= '0' && rest[n] <= '9' || rest[n] == ';') {
			n++
		}
		if n < len(rest) && rest[n] == 'm' {
			return start + n + 1, false, strings.Trim(rest[2:n], "0") != ""
		}
	case strings.HasPrefix(rest, "\x1b]8;"):
		n := 4
		for n < len(rest) && rest[n] >= ' ' && rest[n] < 0x7f {
			n++
		}
		on = rest[4:n] != ";"
		if strings.HasPrefix(rest[n:], "\a") {
			return start + n + 1, true, on
		}
		if strings.HasPrefix(rest[n:], "\x1b\\") {
			return start + n + 2, true, on
		}
	}
	return -1, false, false
}
