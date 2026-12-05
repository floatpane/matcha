package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestSearchOverlayHoverBarSpansTheBox: the result under the pointer is lit
// across every cell between the search box's side borders, like the list's
// rows, from its first cell to its last, and the borders are left alone;
// the input above keeps its margin.
func TestSearchOverlayHoverBarSpansTheBox(t *testing.T) {
	inbox := newScrollInbox(t, 5)
	o := openSearchWithResults(t, inbox, "found", searchResultEmails(4))
	box := o.layout()
	_, iy, _, _ := box.panel.Inner()
	// The cells next to the side borders.
	left, right := box.x+1, box.x+box.panel.Width-2
	y := box.y + iy + box.first + 1
	for _, x := range []int{left, right, left + 5} {
		inbox.Hover(x, y)
		if got := o.hovered().result; got != 1 {
			t.Fatalf("the pointer at column %d of the second result's row hovers result %d", x, got)
		}
	}

	lines := strings.Split(inbox.View().Content, "\n")
	cells := cellsOnBackground(lines[y], ui.HoverBg)
	for x := box.x; x < box.x+box.panel.Width; x++ {
		if inside := x >= left && x <= right; cells[x] != inside {
			t.Fatalf("column %d of the hovered result painted %v, want %v: %q", x, cells[x], inside, ansi.Strip(lines[y]))
		}
	}

	input := ansi.Strip(lines[box.y+iy+box.input])
	col := strings.Index(input, "/ found")
	if col < 0 || ansi.StringWidth(input[:col]) != left+searchPadX {
		t.Fatalf("the input does not start %d cells in from the border: %q", searchPadX, input)
	}
}
