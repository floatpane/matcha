package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Hoverer is a view that highlights what lies under the mouse pointer. The
// root model calls Hover for every pointer move that holds no button, with
// absolute screen cells; (-1, -1) means the pointer left the view (it moved
// onto another area, or a key was pressed).
//
// Hover returns true only when what the view draws changed, so the root can
// skip rendering for the many moves that change nothing. Hover restyles
// cells that are already drawn: it never changes the layout or the areas
// that clicks hit. Views should store the position and resolve what is under
// it from their current layout when rendering, so content that scrolls under
// a resting pointer stays highlighted correctly.
type Hoverer interface {
	Hover(x, y int) bool
}

// PointerShaper is a view that asks for a mouse pointer shape (OSC 22) for
// what lies under the pointer: "pointer" over clickable things, "" for the
// terminal's default.
type PointerShaper interface {
	PointerShape() string
}

// pointerPos is where a view last saw the pointer.
type pointerPos struct {
	x, y int
	// inside is false until the pointer is seen and after it leaves.
	inside bool
}

// set records the pointer at (x, y), where negative coordinates mean it left,
// and reports whether the stored position changed.
func (p *pointerPos) set(x, y int) (changed bool) {
	if x < 0 || y < 0 {
		return p.clear()
	}
	if p.inside && p.x == x && p.y == y {
		return false
	}
	*p = pointerPos{x: x, y: y, inside: true}
	return true
}

// clear forgets the pointer and reports whether it was known.
func (p *pointerPos) clear() (changed bool) {
	if !p.inside {
		return false
	}
	*p = pointerPos{}
	return true
}

// doubleClickWindow is the longest gap between the two clicks of a double
// click.
const doubleClickWindow = 500 * time.Millisecond

// clickTracker recognizes double clicks: two clicks on the same target (a
// row index, say) within doubleClickWindow.
type clickTracker struct {
	at  time.Time
	key int
}

// Double records a click on key at now and reports whether it completes a
// double click. A completed double click resets the tracker, so a third click
// starts a new pair.
func (c *clickTracker) Double(key int, now time.Time) bool {
	gap := now.Sub(c.at)
	if !c.at.IsZero() && c.key == key && gap >= 0 && gap < doubleClickWindow {
		*c = clickTracker{}
		return true
	}
	c.at, c.key = now, key
	return false
}

// defaultPointerShape is the terminal's normal pointer.
const defaultPointerShape = "default"

// PointerShapes keeps the terminal's mouse pointer shape (OSC 22) in step
// with the shape the UI asks for, writing the sequence only when the shape
// changes. Terminals without OSC 22 support ignore it. The zero value
// assumes the default pointer.
//
// Bubble Tea runs every command in its own goroutine, so writes returned by
// consecutive updates can reach the terminal in either order, leaving it on
// a stale shape. Bubble Tea hands each write back to Update (as a
// tea.RawMsg) right after sending it to the terminal: the root model passes
// every message to Written, which tracks the writes still in flight and,
// once the last one has landed, rewrites the wanted shape if the terminal
// ended up on another one.
type PointerShapes struct {
	// want is the shape last asked for; "" is the default.
	want string
	// pending counts the writes not yet handed back to Written.
	pending int
}

// pointerShapeWrite is the payload of a pointer shape write: it prints as
// the OSC 22 sequence (Bubble Tea writes fmt.Sprint of it), and its type
// tells Written the write apart from other raw output.
type pointerShapeWrite string

// String returns the OSC 22 sequence that sets the pointer shape.
func (w pointerShapeWrite) String() string {
	return ansi.SetPointerShape(string(w))
}

// shapeName names a pointer shape, "" meaning the default one.
func shapeName(shape string) string {
	if shape == "" {
		return defaultPointerShape
	}
	return shape
}

// Show returns a command that switches the terminal's pointer to shape (""
// for the default), or nil when the terminal already shows it or a write of
// it is on its way.
func (s *PointerShapes) Show(shape string) tea.Cmd {
	shape = shapeName(shape)
	if shape == shapeName(s.want) {
		return nil
	}
	s.want = shape
	return s.write(shape)
}

// Reset returns a command that restores the default pointer, or nil when it
// already shows. Run it before quitting, or the shell keeps the last shape.
func (s *PointerShapes) Reset() tea.Cmd {
	return s.Show("")
}

// Written reports whether msg is one of the writes Show returned, handed
// back by Bubble Tea after sending it to the terminal, and handles it: when
// it was the last write in flight but not of the wanted shape (the writes
// landed out of order), it returns the command that writes the wanted shape
// again. Other messages are left alone.
func (s *PointerShapes) Written(msg tea.Msg) (tea.Cmd, bool) {
	raw, ok := msg.(tea.RawMsg)
	if !ok {
		return nil, false
	}
	written, ok := raw.Msg.(pointerShapeWrite)
	if !ok {
		return nil, false
	}
	s.pending = max(0, s.pending-1)
	if s.pending > 0 || string(written) == shapeName(s.want) {
		return nil, true
	}
	return s.write(shapeName(s.want)), true
}

// write returns the command that sends shape to the terminal.
func (s *PointerShapes) write(shape string) tea.Cmd {
	s.pending++
	return tea.Raw(pointerShapeWrite(shape))
}
