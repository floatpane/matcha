package tui

import (
	"math"

	"charm.land/lipgloss/v2"
)

// Scrollbar glyphs: a thin track and a heavy thumb, so the thumb stays
// readable when the bar replaces a panel's right border.
const (
	scrollTrackGlyph = "│"
	scrollThumbGlyph = "┃"
)

// Scrollbar is the vertical scrollbar every scrollable view shares. The
// owning view fills in Total (rows of content), Visible (rows on screen) and
// Offset (first visible row) before drawing or hit-testing it, and Height
// (cells of track) unless a Panel draws it, which sizes the track itself
// (see Panel.ScrollTrack). The mouse methods return the offset the view
// should scroll to, and the view clamps and applies it.
type Scrollbar struct {
	Total, Visible, Offset, Height int

	hovered, dragging bool
	// grab is the row of the thumb the pointer holds while dragging,
	// relative to the thumb's top.
	grab int
}

// Needed reports whether there is anything to scroll; when not, the bar
// draws as a plain track.
func (s *Scrollbar) Needed() bool {
	return s.Total > s.Visible && s.Height > 0 && s.Visible > 0
}

// MaxOffset returns the offset that shows the last row of content.
func (s *Scrollbar) MaxOffset() int {
	return max(0, s.Total-s.Visible)
}

// offset returns Offset clamped to the scrollable range.
func (s *Scrollbar) offset() int {
	return min(max(0, s.Offset), s.MaxOffset())
}

// thumbSize returns the thumb length: proportional to the visible share of
// the content, at least one cell, and one cell short of the track whenever
// scrolling is possible so the thumb always has room to show its position.
func (s *Scrollbar) thumbSize() int {
	if s.Height <= 0 {
		return 0
	}
	if !s.Needed() {
		return s.Height
	}
	size := int(math.Round(float64(s.Height) * float64(s.Visible) / float64(s.Total)))
	if s.Height > 1 {
		size = min(size, s.Height-1)
	}
	return min(max(1, size), s.Height)
}

// Thumb returns the thumb's first cell and length in track cells. The
// position is proportional to the offset; the thumb touches the top only at
// offset 0 and the bottom only at MaxOffset (when the track has room for
// that distinction), so the user can tell whether more content is hidden.
func (s *Scrollbar) Thumb() (start, size int) {
	size = s.thumbSize()
	room := s.Height - size
	maxOffset := s.MaxOffset()
	if !s.Needed() || room <= 0 || maxOffset == 0 {
		return 0, size
	}
	off := s.offset()
	start = int(math.Round(float64(off) * float64(room) / float64(maxOffset)))
	if room >= 2 {
		if off > 0 {
			start = max(start, 1)
		}
		if off < maxOffset {
			start = min(start, room-1)
		}
	}
	return start, size
}

// offsetForTop maps a thumb position (its first cell) back to the offset
// that draws the thumb there, clamped to the scrollable range.
func (s *Scrollbar) offsetForTop(top int) int {
	room := s.Height - s.thumbSize()
	if room <= 0 {
		return s.offset()
	}
	top = min(max(0, top), room)
	return int(math.Round(float64(top) * float64(s.MaxOffset()) / float64(room)))
}

// Render draws the track as exactly Height one-cell strings, top to bottom:
// the track glyph in the Border color and the thumb in FgFaint, or Accent
// while hovered or dragged. The track keeps the Border color even on a
// focused (accent) panel border, so the thumb always stands out from it.
// When there is nothing to scroll, every cell is track.
func (s *Scrollbar) Render() []string {
	if s.Height <= 0 {
		return nil
	}
	trackCell := lipgloss.NewStyle().Foreground(ui.Border).Render(scrollTrackGlyph)
	cells := make([]string, s.Height)
	for i := range cells {
		cells[i] = trackCell
	}
	if !s.Needed() {
		return cells
	}
	thumbColor := ui.FgFaint
	if s.hovered || s.dragging {
		thumbColor = ui.Accent
	}
	thumbCell := lipgloss.NewStyle().Foreground(thumbColor).Render(scrollThumbGlyph)
	start, size := s.Thumb()
	for i := start; i < start+size && i < len(cells); i++ {
		cells[i] = thumbCell
	}
	return cells
}

// SetHovered records whether the pointer is over the bar and reports whether
// that changes what Render draws (a hidden or dragged thumb looks the same
// either way).
func (s *Scrollbar) SetHovered(hovered bool) (changed bool) {
	if s.hovered == hovered {
		return false
	}
	s.hovered = hovered
	return s.Needed() && !s.dragging
}

// Hovered reports whether the pointer is over the bar.
func (s *Scrollbar) Hovered() bool { return s.hovered }

// Dragging reports whether the thumb is being dragged.
func (s *Scrollbar) Dragging() bool { return s.dragging }

// Press handles a left button press at row y of the track (relative to its
// top) and returns the offset to scroll to. A press on the thumb starts a
// drag that keeps the grabbed point under the pointer; a press elsewhere on
// the track jumps so the thumb centers on the pointer and starts dragging
// from the thumb's center.
func (s *Scrollbar) Press(y int) (offset int) {
	if !s.Needed() {
		return s.offset()
	}
	y = min(max(0, y), s.Height-1)
	start, size := s.Thumb()
	s.dragging = true
	if y >= start && y < start+size {
		s.grab = y - start
		return s.offset()
	}
	s.grab = size / 2
	s.Offset = s.offsetForTop(y - s.grab)
	return s.Offset
}

// Drag handles pointer motion with the button held at row y of the track
// and returns the offset to scroll to. It does nothing unless a Press
// started a drag.
func (s *Scrollbar) Drag(y int) (offset int) {
	if !s.dragging || !s.Needed() {
		return s.offset()
	}
	s.Offset = s.offsetForTop(y - s.grab)
	return s.Offset
}

// Release ends a drag and reports whether one was in progress (the thumb may
// change color).
func (s *Scrollbar) Release() (changed bool) {
	if !s.dragging {
		return false
	}
	s.dragging = false
	return true
}
