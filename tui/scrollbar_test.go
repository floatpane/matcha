package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// scrollbarCases enumerates track heights, viewport sizes and content sizes
// (including a huge one) that need scrolling.
func scrollbarCases() []Scrollbar {
	var cases []Scrollbar
	for height := 1; height <= 12; height++ {
		for _, visible := range []int{1, 2, 3, 5, 9, 10, 24} {
			for _, total := range []int{visible + 1, visible + 2, 2 * visible, 3*visible + 1, 100, 1_000_000_000} {
				if total <= visible {
					continue
				}
				cases = append(cases, Scrollbar{Total: total, Visible: visible, Height: height})
			}
		}
	}
	return cases
}

func TestScrollbarThumbGeometry(t *testing.T) {
	for _, sb := range scrollbarCases() {
		maxOffset := sb.MaxOffset()
		want := max(1, int(math.Round(float64(sb.Height)*float64(sb.Visible)/float64(sb.Total))))
		if sb.Height > 1 {
			want = min(want, sb.Height-1)
		}
		offsets := []int{0, 1, maxOffset / 3, maxOffset / 2, maxOffset - 1, maxOffset}
		slices.Sort(offsets)
		prevStart := 0
		for _, off := range slices.Compact(offsets) {
			sb.Offset = off
			name := fmt.Sprintf("total=%d visible=%d height=%d offset=%d", sb.Total, sb.Visible, sb.Height, off)
			start, size := sb.Thumb()
			if size != want {
				t.Errorf("%s: thumb size %d, want %d", name, size, want)
			}
			if start < 0 || start+size > sb.Height {
				t.Fatalf("%s: thumb [%d,%d) leaves the track", name, start, start+size)
			}
			if start < prevStart {
				t.Errorf("%s: thumb moved up from %d to %d while scrolling down", name, prevStart, start)
			}
			prevStart = start
			room := sb.Height - size
			switch {
			case off == 0 && start != 0:
				t.Errorf("%s: thumb starts at %d at the top of the content", name, start)
			case off == maxOffset && start != room:
				t.Errorf("%s: thumb ends at %d at the bottom of the content, want %d", name, start+size, sb.Height)
			case off > 0 && off < maxOffset && room >= 2 && (start == 0 || start == room):
				t.Errorf("%s: thumb at %d touches an end while content is hidden on both sides", name, start)
			}
		}
	}
}

func TestScrollbarExactThumbs(t *testing.T) {
	cases := []struct {
		total, visible, height, offset int
		start, size                    int
	}{
		{100, 10, 10, 0, 0, 1},
		{100, 10, 10, 90, 9, 1},
		{100, 10, 10, 45, 5, 1},
		{20, 10, 10, 5, 3, 5},
		{20, 10, 10, 10, 5, 5},
		{11, 10, 10, 1, 1, 9}, // nearly everything visible: still movable
		{50, 10, 1, 25, 0, 1}, // a one-cell track
		{50, 10, 3, 1, 1, 1},  // scrolled by one row: off the top
		{50, 10, 3, 39, 1, 1}, // one row from the end: off the bottom
		{1_000_000_000, 10, 20, 1, 1, 1},
		{100, 10, 10, -5, 0, 1}, // offsets out of range are clamped
		{100, 10, 10, 1000, 9, 1},
	}
	for _, c := range cases {
		sb := Scrollbar{Total: c.total, Visible: c.visible, Height: c.height, Offset: c.offset}
		if start, size := sb.Thumb(); start != c.start || size != c.size {
			t.Errorf("%+v: thumb (%d, %d), want (%d, %d)", c, start, size, c.start, c.size)
		}
	}
}

func TestScrollbarNotNeeded(t *testing.T) {
	for _, sb := range []Scrollbar{
		{Total: 5, Visible: 10, Height: 4},
		{Total: 10, Visible: 10, Height: 4},
		{Total: 0, Visible: 0, Height: 4},
		{Total: 50, Visible: 0, Height: 4},
		{Total: 50, Visible: 10, Height: 0},
	} {
		if sb.Needed() {
			t.Errorf("%+v: reports scrolling is needed", sb)
		}
		if got := sb.Press(1); got != sb.Offset || sb.Dragging() {
			t.Errorf("%+v: a press on an idle bar scrolled to %d or started a drag", sb, got)
		}
		cells := sb.Render()
		if len(cells) != max(0, sb.Height) {
			t.Fatalf("%+v: %d cells, want %d", sb, len(cells), sb.Height)
		}
		for i, cell := range cells {
			if ansi.Strip(cell) != scrollTrackGlyph {
				t.Errorf("%+v: cell %d = %q, want the plain track", sb, i, ansi.Strip(cell))
			}
		}
	}
}

func TestScrollbarRender(t *testing.T) {
	for _, sb := range scrollbarCases() {
		sb.Offset = sb.MaxOffset() / 2
		cells := sb.Render()
		if len(cells) != sb.Height {
			t.Fatalf("%+v: rendered %d cells, want %d", sb, len(cells), sb.Height)
		}
		start, size := sb.Thumb()
		var got, want strings.Builder
		for i, cell := range cells {
			if w := ansi.StringWidth(cell); w != 1 {
				t.Fatalf("%+v: cell %d is %d cells wide", sb, i, w)
			}
			got.WriteString(ansi.Strip(cell))
			if i >= start && i < start+size {
				want.WriteString(scrollThumbGlyph)
			} else {
				want.WriteString(scrollTrackGlyph)
			}
		}
		if got.String() != want.String() {
			t.Errorf("%+v: rendered %q, want %q", sb, got.String(), want.String())
		}
	}
}

func TestScrollbarThumbHighlightsOnHoverAndDrag(t *testing.T) {
	sb := Scrollbar{Total: 100, Visible: 10, Height: 10}
	idle := strings.Join(sb.Render(), "")
	if !sb.SetHovered(true) {
		t.Fatal("hovering a visible bar should report a change")
	}
	if sb.SetHovered(true) {
		t.Fatal("hovering again changed nothing but reported a change")
	}
	hovered := strings.Join(sb.Render(), "")
	if hovered == idle {
		t.Fatal("the thumb looks the same while hovered")
	}
	sb.SetHovered(false)
	sb.Press(0)
	if dragged := strings.Join(sb.Render(), ""); dragged != hovered {
		t.Fatal("a dragged thumb should look like a hovered one")
	}
	if sb.SetHovered(true) {
		t.Fatal("hovering during a drag does not change the look")
	}

	idleBar := Scrollbar{Total: 5, Visible: 10, Height: 10}
	if idleBar.SetHovered(true) {
		t.Fatal("hovering a bar with nothing to scroll changes nothing")
	}
}

// TestScrollbarColors checks that the track is always drawn in the Border
// color and the thumb in FgFaint, or Accent while hovered: the bar owns its
// colors, so a highlighted thumb stands out from the track even where the
// bar replaces a focused (accent) panel border.
func TestScrollbarColors(t *testing.T) {
	track := lipgloss.NewStyle().Foreground(ui.Border).Render(scrollTrackGlyph)
	idleThumb := lipgloss.NewStyle().Foreground(ui.FgFaint).Render(scrollThumbGlyph)
	hotThumb := lipgloss.NewStyle().Foreground(ui.Accent).Render(scrollThumbGlyph)

	sb := Scrollbar{Total: 100, Visible: 10, Height: 10} // thumb on the first cell
	if cells := sb.Render(); cells[0] != idleThumb || cells[9] != track {
		t.Errorf("idle bar: thumb %q and track %q, want %q and %q", cells[0], cells[9], idleThumb, track)
	}
	sb.SetHovered(true)
	if cells := sb.Render(); cells[0] != hotThumb || cells[9] != track {
		t.Errorf("hovered bar: thumb %q and track %q, want %q and %q", cells[0], cells[9], hotThumb, track)
	}
}

func TestScrollbarPressOnTrackJumps(t *testing.T) {
	sb := Scrollbar{Total: 100, Visible: 10, Height: 10}
	got := sb.Press(5)
	if got != 50 || sb.Offset != 50 {
		t.Fatalf("press on row 5 scrolled to %d (Offset %d), want 50", got, sb.Offset)
	}
	if start, _ := sb.Thumb(); start != 5 {
		t.Fatalf("after the jump the thumb is at %d, want under the pointer at 5", start)
	}
	if !sb.Dragging() {
		t.Fatal("a press on the track should start dragging")
	}

	big := Scrollbar{Total: 20, Visible: 10, Height: 10} // thumb of 5 cells at 0..4
	if got := big.Press(9); got != big.MaxOffset() {
		t.Fatalf("press at the bottom of the track scrolled to %d, want the end %d", got, big.MaxOffset())
	}
	big.Release()
	big.Offset = 0
	if got := big.Press(6); got != 8 {
		t.Fatalf("press at row 6 scrolled to %d, want 8 (thumb centered on the pointer)", got)
	}
	if start, size := big.Thumb(); start+size/2 != 6 {
		t.Fatalf("thumb [%d,%d) is not centered on row 6", start, start+size)
	}
}

func TestScrollbarPressOnThumbKeepsGrabPoint(t *testing.T) {
	sb := Scrollbar{Total: 20, Visible: 10, Height: 10} // thumb at 0..4
	if got := sb.Press(2); got != 0 {
		t.Fatalf("press on the thumb scrolled to %d, want no change", got)
	}
	if got := sb.Drag(4); got != 4 {
		t.Fatalf("dragging the grabbed row from 2 to 4 scrolled to %d, want 4", got)
	}
	if start, _ := sb.Thumb(); start != 2 {
		t.Fatalf("thumb at %d after moving it down two rows, want 2", start)
	}
	if !sb.Release() || sb.Dragging() {
		t.Fatal("release should end the drag")
	}
	if sb.Release() {
		t.Fatal("a second release reported a change")
	}
	if got := sb.Drag(9); got != 4 {
		t.Fatalf("motion without a press scrolled to %d", got)
	}
}

func TestScrollbarDragRoundTrip(t *testing.T) {
	for _, sb := range scrollbarCases() {
		name := fmt.Sprintf("total=%d visible=%d height=%d", sb.Total, sb.Visible, sb.Height)
		start, size := sb.Thumb()
		room := sb.Height - size
		if room == 0 {
			continue // a one-cell track: the thumb fills it and cannot move
		}
		sb.Press(start + size - 1) // grab the thumb's last row
		if got := sb.Drag(sb.Height - 1); got != sb.MaxOffset() {
			t.Errorf("%s: dragging to the last cell scrolled to %d, want %d", name, got, sb.MaxOffset())
		}
		if got := sb.Drag(0); got != 0 {
			t.Errorf("%s: dragging to the first cell scrolled to %d, want 0", name, got)
		}
		if got := sb.Drag(-50); got != 0 {
			t.Errorf("%s: dragging above the track scrolled to %d, want 0", name, got)
		}
		if got := sb.Drag(sb.Height + 50); got != sb.MaxOffset() {
			t.Errorf("%s: dragging below the track scrolled to %d, want %d", name, got, sb.MaxOffset())
		}

		// Every thumb position the drag can reach is drawn where the
		// pointer put it.
		if room > sb.MaxOffset() {
			continue // fewer offsets than positions: not every cell is reachable
		}
		grab := size - 1
		for top := 0; top <= room; top++ {
			sb.Drag(top + grab)
			if got, _ := sb.Thumb(); got != top {
				t.Errorf("%s: dragged the thumb to %d but it is drawn at %d", name, top, got)
			}
		}
		sb.Release()
	}
}
