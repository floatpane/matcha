package tui

import (
	"image/color"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// selectionGlyph marks the selected row in its first cell.
const selectionGlyph = "▌"

// paintRow fits content to exactly width cells (truncating or padding with
// spaces) and paints the whole row with the selection colors when selected,
// or the hover colors when only hovered. It only colors: callers decide on
// bold text and reserve the first cell for selectionMarker, so a row never
// shifts when its state changes.
func paintRow(content string, width int, selected, hovered bool) string {
	if width <= 0 {
		return ""
	}
	row := ansi.Truncate(content, width, "")
	if pad := width - ansi.StringWidth(row); pad > 0 {
		row += strings.Repeat(" ", pad)
	}
	switch {
	case selected:
		return paintColors(row, ui.SelectionFg, ui.SelectionBg)
	case hovered:
		return paintColors(row, ui.HoverFg, ui.HoverBg)
	default:
		return row
	}
}

// selectionMarker returns the one-cell marker that leads every list row: an
// accent bar on the selected row, a blank otherwise.
func selectionMarker(selected bool) string {
	if !selected {
		return " "
	}
	return lipgloss.NewStyle().Foreground(ui.Accent).Render(selectionGlyph)
}

// paintColors paints all of s with the background bg and gives the text
// that sets no color of its own the foreground fg. Styled fragments inside s
// end with SGR resets that would also drop colors applied around them, so
// each color is re-applied after every sequence that resets it. Other escape
// sequences (hyperlinks, explicit colors of inner fragments) pass through
// untouched. A nil or NoColor fg or bg is left out.
func paintColors(s string, fg, bg color.Color) string {
	fgOn, bgOn := "", ""
	if !isNoColor(fg) {
		fgOn = ansi.Style{}.ForegroundColor(fg).String()
	}
	if !isNoColor(bg) {
		bgOn = ansi.Style{}.BackgroundColor(bg).String()
	}
	if fgOn == "" && bgOn == "" {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 2*(len(fgOn)+len(bgOn)))
	b.WriteString(fgOn)
	b.WriteString(bgOn)
	var state byte
	for len(s) > 0 {
		seq, _, n, newState := ansi.DecodeSequence(s, state, nil)
		b.WriteString(seq)
		resetFg, resetBg := sgrResets(seq)
		if resetFg {
			b.WriteString(fgOn)
		}
		if resetBg {
			b.WriteString(bgOn)
		}
		state = newState
		s = s[n:]
	}
	if fgOn != "" {
		b.WriteString(ansi.Style{}.ForegroundColor(nil).String())
	}
	if bgOn != "" {
		b.WriteString(ansi.Style{}.BackgroundColor(nil).String())
	}
	return b.String()
}

// sgrResets reports whether seq is an SGR sequence that leaves the
// foreground or the background at the terminal default: a full reset
// (ESC[m, ESC[0m, a 0 or empty parameter) clears both, 39 the foreground and
// 49 the background, unless a later parameter of the same sequence sets that
// color again. Parameters inside extended colors, such as the 0 of 38;5;0,
// are color values, not resets.
func sgrResets(seq string) (fg, bg bool) {
	params, ok := sgrParams(seq)
	if !ok {
		return false, false
	}
	fields := strings.Split(params, ";")
	for i := 0; i < len(fields); i++ {
		field, _, extended := strings.Cut(fields[i], ":")
		switch field {
		case "", "0", "00":
			fg, bg = true, true
		case "39":
			fg = true
		case "49":
			bg = true
		default:
			setsFg, setsBg := sgrSetsColor(field)
			fg, bg = fg && !setsFg, bg && !setsBg
			if !extended && (field == "38" || field == "48" || field == "58") {
				i += extendedColorArgs(fields[i+1:])
			}
		}
	}
	return fg, bg
}

// sgrSetsColor reports whether the SGR parameter p sets the foreground
// (30-38, 90-97) or the background (40-48, 100-107).
func sgrSetsColor(p string) (fg, bg bool) {
	n, err := strconv.Atoi(p)
	if err != nil {
		return false, false
	}
	fg = (n >= 30 && n <= 38) || (n >= 90 && n <= 97)
	bg = (n >= 40 && n <= 48) || (n >= 100 && n <= 107)
	return fg, bg
}

// extendedColorArgs returns how many of the following parameters belong to
// an extended color introduced by 38, 48 or 58: "5;n" or "2;r;g;b".
func extendedColorArgs(rest []string) int {
	if len(rest) == 0 {
		return 0
	}
	switch rest[0] {
	case "5":
		return min(2, len(rest))
	case "2":
		return min(4, len(rest))
	default:
		return 0
	}
}

// sgrParams returns the parameter string of an SGR (Select Graphic
// Rendition) sequence such as ESC[1;38;5;42m, and false for anything else.
func sgrParams(seq string) (string, bool) {
	var params string
	switch {
	case strings.HasPrefix(seq, "\x1b["):
		params = seq[2:]
	case strings.HasPrefix(seq, "\x9b"):
		params = seq[1:]
	default:
		return "", false
	}
	if !strings.HasSuffix(params, "m") {
		return "", false
	}
	params = params[:len(params)-1]
	for _, c := range params {
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return "", false // private or intermediate bytes: not plain SGR
		}
	}
	return params, true
}
