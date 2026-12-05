package tui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// toastCases are toasts of every kind, with and without a title, message
// and hints, short and long, and with text from outside that carries
// escape sequences, tabs and line breaks.
var toastCases = map[string]Toast{
	"error":         {Kind: ToastError, Message: "Could not refresh INBOX for 1 account(s); showing cached mail", CloseKey: "x"},
	"info no hints": {Kind: ToastInfo, Message: "Opened in browser"},
	"notice undo":   {Kind: ToastNotice, Title: "3 emails moved to Archive", UndoKey: "u"},
	"both hints":    {Kind: ToastNotice, Title: "Email deleted", UndoKey: "ctrl+z", CloseKey: "esc"},
	"warning title": {Kind: ToastWarning, Title: "Storage Alert from a plugin with a rather long title", Message: "Disk almost full", CloseKey: "x"},
	"long word":     {Kind: ToastInfo, Message: "Saved to /home/user/Downloads/a-very-long-attachment-file-name-that-wraps.pdf", CloseKey: "x"},
	"huge message":  {Kind: ToastError, Message: strings.Repeat("the server said something rather long ", 40), CloseKey: "x"},
	"outside text": {
		Kind: ToastWarning, Title: "\x1b[31mred\x1b[0m\ttitle\r\n",
		Message: "line one\r\nline\ttwo \x1b[1mbold\x1b[0m\rthree 宽字符 wide", CloseKey: "x",
	},
	"empty": {},
}

// uncut is more rows than any toast takes: a toast given that many is
// drawn whole.
const uncut = 100

// toastRows renders t whole at width and returns its rows with styling
// stripped.
func toastRows(t Toast, width, hovered int) []string {
	box, _ := RenderToast(t, width, uncut, hovered)
	return strings.Split(ansi.Strip(box), "\n")
}

// rowText returns the text of a toast row (styling stripped) between its
// side borders and padding, without trailing blanks.
func rowText(row string) string {
	return strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(row, "│ "), " │"), " ")
}

// assertToastBox fails unless box is drawn as a closed box exactly width
// cells wide on every row, its text inside the side borders and padding,
// and as tall and with the same hits as LayoutToast says at maxHeight.
func assertToastBox(t *testing.T, label string, toast Toast, width, maxHeight int, box string, hits []ToastHit) {
	t.Helper()
	rows := strings.Split(box, "\n")
	if height, layoutHits := LayoutToast(toast, width, maxHeight); len(rows) != height || !slices.Equal(hits, layoutHits) {
		t.Errorf("%s: %d rows and hits %v drawn, LayoutToast says %d and %v", label, len(rows), hits, height, layoutHits)
	}
	for i, row := range rows {
		if w := ansi.StringWidth(row); w != width {
			t.Errorf("%s: row %d is %d cells, want %d: %q", label, i, w, width, ansi.Strip(row))
		}
	}
	plain := strings.Split(ansi.Strip(box), "\n")
	last := len(plain) - 1
	if !strings.HasPrefix(plain[0], "╭") || !strings.HasSuffix(plain[0], "╮") ||
		!strings.HasPrefix(plain[last], "╰") || !strings.HasSuffix(plain[last], "╯") {
		t.Errorf("%s: the box is not closed:\n%s", label, strings.Join(plain, "\n"))
	}
	for _, row := range plain[1:last] {
		if !strings.HasPrefix(row, "│ ") || !strings.HasSuffix(row, " │") {
			t.Errorf("%s: row %q is not inside the box's sides and padding", label, row)
		}
	}
}

// TestToastRendersExactBox checks that every toast is drawn whole as a
// closed box exactly width cells wide, as tall as LayoutToast and
// ToastHeights say, with the same hits, at every width from 20 to 60.
func TestToastRendersExactBox(t *testing.T) {
	for name, toast := range toastCases {
		for width := 20; width <= 60; width++ {
			label := fmt.Sprintf("%s at %d", name, width)
			box, hits := RenderToast(toast, width, uncut, -1)
			assertToastBox(t, label, toast, width, uncut, box, hits)
			if _, full := ToastHeights(toast, width); strings.Count(box, "\n")+1 != full {
				t.Errorf("%s: %d rows drawn, ToastHeights says %d whole", label, strings.Count(box, "\n")+1, full)
			}
		}
	}
}

// TestToastIsCutToFit draws every toast at every height from none to more
// than it takes, at widths 20 to 60. Below its least height (ToastHeights)
// nothing is drawn; from there it is a closed box as tall as allowed, or
// whole, that keeps its title's first line, its message's first line and
// its footer, a cut text ending with an ellipsis.
func TestToastIsCutToFit(t *testing.T) {
	for name, toast := range toastCases {
		for width := 20; width <= 60; width++ {
			least, full := ToastHeights(toast, width)
			whole := toastRows(toast, width, -1)
			text := toast.layout(width)    // wrapped, not cut
			below := 1 + text.footerRows() // the footer and the bottom border
			for maxHeight := 0; maxHeight <= full+1; maxHeight++ {
				label := fmt.Sprintf("%s at %d, %d rows", name, width, maxHeight)
				box, hits := RenderToast(toast, width, maxHeight, -1)
				if maxHeight < least {
					if height, _ := LayoutToast(toast, width, maxHeight); box != "" || hits != nil || height != 0 {
						t.Errorf("%s: drawn below its least height %d", label, least)
					}
					continue
				}
				assertToastBox(t, label, toast, width, maxHeight, box, hits)
				rows := strings.Split(ansi.Strip(box), "\n")
				if len(rows) != min(maxHeight, full) {
					t.Errorf("%s: %d rows drawn, want %d", label, len(rows), min(maxHeight, full))
					continue
				}
				if !slices.Equal(rows[len(rows)-below:], whole[len(whole)-below:]) {
					t.Errorf("%s: footer %q, want the whole toast's %q", label, rows[len(rows)-below:], whole[len(whole)-below:])
				}
				drawn := rows[1 : len(rows)-below]
				if !drawsLine(drawn[:1], text.title[0], text.inner) {
					t.Errorf("%s: the first row %q is not the title's first line", label, drawn[0])
				}
				if len(text.message) > 0 && !drawsLine(drawn, text.message[0], text.inner) {
					t.Errorf("%s: the message's first line is not drawn: %q", label, drawn)
				}
				if len(rows) < full && !slices.ContainsFunc(drawn, func(row string) bool {
					return strings.HasSuffix(rowText(row), hintEllipsis)
				}) {
					t.Errorf("%s: cut to %q without an ellipsis", label, drawn)
				}
			}
		}
	}
}

// drawsLine reports whether one of rows shows line, whole or cut short
// with an ellipsis in a box inner cells wide.
func drawsLine(rows []string, line string, inner int) bool {
	line = strings.TrimRight(line, " ")
	cut := ansi.Truncate(line, inner-1, "") + hintEllipsis
	return slices.ContainsFunc(rows, func(row string) bool {
		text := rowText(row)
		return text == line || text == cut
	})
}

// TestToastCutKeepsTheMessageFirst checks the order in which a cut toast
// gives up rows: its title's second line first, then its message's last
// lines.
func TestToastCutKeepsTheMessageFirst(t *testing.T) {
	huge := toastCases["huge message"]
	whole := toastRows(huge, 40, -1)
	box, _ := RenderToast(huge, 40, 7, -1)
	rows := strings.Split(ansi.Strip(box), "\n")
	if len(rows) != 7 || !slices.Equal(rows[:4], whole[:4]) || !strings.HasSuffix(rowText(rows[4]), hintEllipsis) {
		t.Errorf("a huge message cut to 7 rows should keep its first three lines, the last ending with an ellipsis:\n%s", strings.Join(rows, "\n"))
	}

	long := Toast{
		Kind: ToastWarning, Title: toastCases["warning title"].Title,
		Message: "Disk almost full: free some space or the next sync will fail", CloseKey: "x",
	}
	if text := long.layout(30); len(text.title) < 2 || len(text.message) < 2 {
		t.Fatalf("at 30 the toast should take two title lines and more message lines, got %q and %q", text.title, text.message)
	}
	whole = toastRows(long, 30, -1)
	box, _ = RenderToast(long, 30, len(whole)-1, -1)
	rows = strings.Split(ansi.Strip(box), "\n")
	// whole is the top border, the two title lines, then the message lines,
	// the footer and the bottom border, which the cut toast keeps.
	if len(rows) != len(whole)-1 || !strings.HasSuffix(rowText(rows[1]), hintEllipsis) || !slices.Equal(rows[2:], whole[3:]) {
		t.Errorf("a long title and message one row short should lose the title's second line, not a message line:\n%s", strings.Join(rows, "\n"))
	}
}

// TestToastTooNarrowDrawsNothing checks the fallback below toastMinWidth.
func TestToastTooNarrowDrawsNothing(t *testing.T) {
	toast := toastCases["error"]
	for width := -1; width < toastMinWidth; width++ {
		box, hits := RenderToast(toast, width, uncut, -1)
		height, _ := LayoutToast(toast, width, uncut)
		if box != "" || hits != nil || height != 0 {
			t.Errorf("width %d: drew %q (%d rows, hits %v), want nothing", width, box, height, hits)
		}
	}
	if box, _ := RenderToast(toast, toastMinWidth, uncut, -1); ansi.StringWidth(strings.Split(box, "\n")[0]) != toastMinWidth {
		t.Errorf("the narrowest toast is not drawn at its width: %q", box)
	}
}

// TestToastWrapsTextAtWords checks the title line (icon, then the title
// hanging under itself) and that the message is wrapped at spaces, keeps
// every word in order, and ends with an ellipsis when it is too long.
func TestToastWrapsTextAtWords(t *testing.T) {
	toast := toastCases["error"]
	for width := 20; width <= 60; width++ {
		rows := toastRows(toast, width, -1)
		inner := width - 4
		if want := toastIconError + " Error"; rowText(rows[1]) != want {
			t.Errorf("width %d: title row %q, want %q", width, rows[1], want)
		}
		var words []string
		for _, row := range rows[2 : len(rows)-2] {
			line := rowText(row)
			if ansi.StringWidth(line) > inner {
				t.Errorf("width %d: message line %q is wider than %d", width, line, inner)
			}
			words = append(words, strings.Fields(line)...)
		}
		if got, want := strings.Join(words, " "), toast.Message; got != want {
			t.Errorf("width %d: message drawn as %q, want every word of %q in order", width, got, want)
		}
	}

	long := toastRows(toastCases["warning title"], 30, -1)
	if !strings.HasPrefix(long[2], "│   ") {
		t.Errorf("the title's second line %q does not hang under the title", long[2])
	}
	huge := toastRows(toastCases["huge message"], 40, -1)
	if len(huge) != 2+1+toastMaxMessageLines+1 {
		t.Errorf("a huge message took %d rows, want it cut to %d lines", len(huge), toastMaxMessageLines)
	}
	if last := rowText(huge[len(huge)-3]); !strings.HasSuffix(last, hintEllipsis) {
		t.Errorf("the cut message ends with %q, want an ellipsis", last)
	}
}

// TestToastHitsAreWhereTheHintsAreDrawn checks that each hit spans exactly
// its hint's text in the footer row and maps back to it with ToastHitAt,
// at every width from 20 to 60.
func TestToastHitsAreWhereTheHintsAreDrawn(t *testing.T) {
	toast := toastCases["both hints"]
	texts := []string{"ctrl+z: undo", "esc: close"}
	actions := []ToastAction{ToastUndo, ToastClose}
	for width := 20; width <= 60; width++ {
		box, hits := RenderToast(toast, width, uncut, -1)
		rows := strings.Split(ansi.Strip(box), "\n")
		if len(hits) == 0 {
			t.Fatalf("width %d: no hint drawn", width)
		}
		for i, hit := range hits {
			cells := []rune(rows[hit.Row])
			if got := string(cells[hit.X0:hit.X1]); got != texts[i] || hit.Action != actions[i] {
				t.Errorf("width %d: hit %d spans %q (%v), want %q (%v)", width, i, got, hit.Action, texts[i], actions[i])
			}
			if hit.X0 < 2 || hit.X1 > width-2 {
				t.Errorf("width %d: hit %v reaches outside the box's text", width, hit)
			}
			for x := hit.X0; x < hit.X1; x++ {
				if got := ToastHitAt(hits, x, hit.Row); got != i {
					t.Errorf("width %d: ToastHitAt(%d, %d) = %d, want %d", width, x, hit.Row, got, i)
				}
			}
			if got := ToastHitAt(hits, hit.X0, hit.Row-1); got != -1 {
				t.Errorf("width %d: the row above the footer hits hint %d", width, got)
			}
		}
		if got := ToastHitAt(hits, 0, hits[0].Row); got != -1 {
			t.Errorf("width %d: the border hits hint %d", width, got)
		}
	}
	if _, hits := RenderToast(toastCases["info no hints"], 40, uncut, -1); len(hits) != 0 {
		t.Errorf("a toast without keys has hits %v", hits)
	}
}

// TestToastHoverOnlyRestyles checks that the hovered hint changes colors
// and nothing else.
func TestToastHoverOnlyRestyles(t *testing.T) {
	toast := toastCases["both hints"]
	plain, _ := RenderToast(toast, 40, uncut, -1)
	for i := range 2 {
		hovered, hits := RenderToast(toast, 40, uncut, i)
		if hovered == plain || ansi.Strip(hovered) != ansi.Strip(plain) {
			t.Errorf("hovering hint %d should restyle it and nothing else", i)
		}
		footer := strings.Split(hovered, "\n")[hits[i].Row]
		accent := lipgloss.NewStyle().Foreground(ui.AccentStrong).Render("x")
		if !strings.Contains(footer, strings.TrimSuffix(accent, "x\x1b[m")) {
			t.Errorf("the hovered hint %d is not drawn in the accent: %q", i, footer)
		}
	}
}

// TestToastKindsTakeTheirColors checks the border and title color of every
// kind, and the default titles.
func TestToastKindsTakeTheirColors(t *testing.T) {
	cases := []struct {
		kind          ToastKind
		border, title color.Color
		name          string
	}{
		{ToastError, ui.Danger, ui.Danger, "Error"},
		{ToastWarning, ui.Warning, ui.Warning, "Warning"},
		{ToastInfo, ui.Accent, ui.AccentStrong, "Info"},
		{ToastNotice, ui.Accent, ui.AccentStrong, "Info"},
	}
	for _, c := range cases {
		box, _ := RenderToast(Toast{Kind: c.kind}, 30, uncut, -1)
		rows := strings.Split(box, "\n")
		borderStyle := lipgloss.NewStyle().Foreground(c.border).Render("╭")
		if !strings.HasPrefix(rows[0], strings.TrimSuffix(borderStyle, "╭\x1b[m")) {
			t.Errorf("kind %d: top border %q is not in its color", c.kind, rows[0])
		}
		titleStyle := lipgloss.NewStyle().Foreground(c.title).Bold(true).Render("x")
		if !strings.Contains(rows[1], strings.TrimSuffix(titleStyle, "x\x1b[m")) {
			t.Errorf("kind %d: title row %q is not bold in its color", c.kind, rows[1])
		}
		if got := ansi.Strip(rows[1]); !strings.Contains(got, " "+c.name+" ") {
			t.Errorf("kind %d: title row %q, want the default title %q", c.kind, got, c.name)
		}
	}
}

// TestToastTextIsTranslatedInEveryLocale checks the toast's own keys. Its
// close hint is described with the shared key_hints.close, which
// TestKeyHintsAreTranslatedInEveryLocale checks.
func TestToastTextIsTranslatedInEveryLocale(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	type locale struct {
		Language string `json:"language"`
		Messages struct {
			Toast map[string]string `json:"toast"`
		} `json:"messages"`
	}
	english := map[string]string{"warning": "Warning", "info": "Info", "undo": "undo"}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l locale
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for key, en := range english {
			text := strings.TrimSpace(l.Messages.Toast[key])
			switch {
			case text == "":
				t.Errorf("%s: toast.%s is missing", l.Language, key)
			case l.Language == "en" && text != en:
				t.Errorf("en: toast.%s is %q, want %q", key, text, en)
			case l.Language != "en" && text == en:
				t.Errorf("%s: toast.%s is not translated", l.Language, key)
			}
		}
	}
}
