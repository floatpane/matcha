package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/tui"
)

// Pointer hover. With all-motion mouse reporting the terminal reports every
// pointer move. Views that implement tui.Hoverer highlight what lies under
// the pointer and tui.PointerShaper picks the pointer shape. Moves arrive far
// more often than any other message, so they take a fast path (hover) that
// skips the usual update work and, when nothing changed, the render.

// hover handles a pointer move with no button held. It runs instead of
// reconcile: a move that changes nothing lets View reuse the last frame,
// skipping the image sync, the plugin hooks and the render. Only the pointer
// shape may still change.
func (m *Model) hover(x, y int) tea.Cmd {
	m.buttonHeld = false // the move proves the button is up
	m.trackPointer(x, y)
	if !m.routeHover(m.pointerX, m.pointerY) {
		m.reuseView = true
	}
	return m.pointerShapeCmd()
}

// trackPointer records where the pointer is. Over the log panel, below the
// views' area, it counts as having left the view.
func (m *Model) trackPointer(x, y int) {
	if x < 0 || y < 0 || y >= m.contentHeight() {
		x, y = -1, -1
	}
	m.pointerX, m.pointerY, m.pointerKnown = x, y, true
}

// notePointer keeps the pointer state current for the messages that take
// the full update path: mouse events tell where the pointer is and whether
// a button is held, and a key press clears hover until the pointer moves
// again, the way terminals hide the pointer while typing. A key pressed by
// clicking a key hint (tui.HintPressMsg) is no typing: the pointer is still
// over the hint, so it stays known and the hover stays.
func (m *Model) notePointer(msg tea.Msg) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		m.hidePointer()
	case tea.MouseClickMsg:
		m.trackPointer(msg.X, msg.Y)
		// A press on a toast stays there; any other may start a drag.
		m.buttonHeld = !m.pointerOnToast()
	case tea.MouseReleaseMsg:
		m.trackPointer(msg.X, msg.Y)
		m.buttonHeld = false
	case tea.MouseMsg:
		mouse := msg.Mouse()
		m.trackPointer(mouse.X, mouse.Y)
	}
}

// routeHover sends the pointer position to whatever is on top: the toasts,
// drawn over everything (they light the hint under the pointer), then the
// command palette while it is open (it is modal), else the current view
// when it shows hover. Over a toast the pointer has left what lies under
// it. It reports whether the screen changed.
func (m *Model) routeHover(x, y int) bool {
	hint, onToast := m.toastHintAt(x, y)
	changed := hint != m.toastHover
	if onToast {
		x, y = -1, -1
	}
	if m.palette.IsOpen() {
		return m.palette.Hover(x, y) || changed
	}
	if h, ok := m.current.(tui.Hoverer); ok {
		return h.Hover(x, y) || changed
	}
	return changed
}

// hidePointer clears hover on the palette and the view and forgets the
// pointer until it moves again.
func (m *Model) hidePointer() {
	if !m.pointerKnown {
		return
	}
	m.pointerKnown = false
	m.pointerX, m.pointerY = -1, -1
	if m.palette.IsOpen() {
		m.palette.Hover(-1, -1)
	}
	leave(m.current)
}

// leave tells view, when it shows hover, that the pointer is no longer over
// it: it stopped being current or went under the palette. Views keep the
// last position they were given, so without this one would come back still
// highlighting what was under the pointer when it went away.
func leave(view tea.Model) {
	if h, ok := view.(tui.Hoverer); ok {
		h.Hover(-1, -1)
	}
}

// rehover tells the current view where the pointer rests after it became
// current or the palette or a toast over it came or went: what lies under
// the pointer lights up without waiting for it to move, and a view the
// pointer is not over (it is hidden, or the open palette or a toast covers
// the view there) drops any hover it kept from before.
func (m *Model) rehover() {
	if !m.pointerKnown || m.palette.IsOpen() || m.pointerOnToast() {
		leave(m.current)
		return
	}
	if h, ok := m.current.(tui.Hoverer); ok {
		h.Hover(m.pointerX, m.pointerY)
	}
}

// pointerShape is the pointer shape asked for by whatever is on top; "" is
// the terminal's default, which a hidden pointer gets too. Over a toast it
// is the hand on a hint, which is clickable, and the default elsewhere.
func (m *Model) pointerShape() string {
	if !m.pointerKnown {
		return ""
	}
	if hint, onToast := m.toastHintAt(m.pointerX, m.pointerY); onToast {
		if hint.on {
			return "pointer"
		}
		return ""
	}
	if m.palette.IsOpen() {
		return m.palette.PointerShape()
	}
	if s, ok := m.current.(tui.PointerShaper); ok {
		return s.PointerShape()
	}
	return ""
}

// handOverTerminal returns run, which hands the terminal to another program
// (tea.ExecProcess: $EDITOR, git commit), after the command that restores
// the default pointer. Bubble Tea knows nothing of OSC 22 when it releases
// the terminal, so the program would otherwise run under the hand pointer
// a click left. The pointer is forgotten too: its next move after the
// program brings the right shape back.
func (m *Model) handOverTerminal(run tea.Cmd) tea.Cmd {
	m.hidePointer()
	return tea.Sequence(m.pointerShapes.Reset(), run)
}

// pointerShapeCmd switches the terminal's pointer (OSC 22) to the current
// shape, writing it only when it changed. Once quitting, the quit command has
// restored the default pointer and nothing may change it again.
func (m *Model) pointerShapeCmd() tea.Cmd {
	if m.quitting {
		return nil
	}
	return m.pointerShapes.Show(m.pointerShape())
}
