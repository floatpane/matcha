package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// emailTargetKind is the kind of thing a cell of the email view shows, for
// the mouse.
type emailTargetKind int

const (
	emailTargetNone emailTargetKind = iota
	// emailTargetBody is the body's text and emailTargetScrollbar its
	// scrollbar.
	emailTargetBody
	emailTargetScrollbar
	// emailTargetAttachment is an attachment's row and emailTargetHint a
	// footer hint that a click presses.
	emailTargetAttachment
	emailTargetHint
)

// emailTarget is what a cell of the view shows: its kind and, for an
// attachment, which one (index); for a hint, its footer row (line) and its
// index on that row.
type emailTarget struct {
	kind        emailTargetKind
	index, line int
}

// targetAt resolves the cell (x, y), relative to the view, from the layout
// as it is now. Clicks and the pointer's highlight both go through it, so
// they always agree with what is drawn. The scrollbar may lie outside the
// view, on the border of the host's panel (see emailFrame).
func (m *EmailView) targetAt(x, y int) emailTarget {
	if x < 0 || y < 0 || y >= m.height {
		return emailTarget{}
	}
	c := m.chrome()
	top, rows := c.bodyTop(), m.viewport.Height()
	inBody := y >= top && y < top+rows
	switch {
	case inBody && x == m.scrollbarColumn() && m.scrollbarShown():
		return emailTarget{kind: emailTargetScrollbar}
	case x >= m.width || y < top:
		return emailTarget{}
	case inBody:
		return emailTarget{kind: emailTargetBody}
	case y >= c.footerTop(rows):
		return m.footerTarget(c, x, y-c.footerTop(rows))
	}
	return m.attachmentTarget(c, y-c.attachmentsTop(rows))
}

// attachmentTarget resolves the given row of the attachment list: the attachment
// on it, or nothing on the block's rule above it. The compact block's
// single row is the attachment under the cursor.
func (m *EmailView) attachmentTarget(c *emailChrome, row int) emailTarget {
	switch {
	case row < 0 || c.attachmentRows == 0:
		return emailTarget{}
	case c.compactAttachments:
		if row == 0 {
			return emailTarget{kind: emailTargetAttachment, index: m.cursorAttachment()}
		}
	case row < len(m.email.Attachments):
		return emailTarget{kind: emailTargetAttachment, index: row}
	}
	return emailTarget{}
}

// footerTarget resolves column x of footer row line: the hint drawn there
// when a click on it presses a key.
func (m *EmailView) footerTarget(c *emailChrome, x, line int) emailTarget {
	if line < 0 || line >= len(c.footer) {
		return emailTarget{}
	}
	hits := c.footer[line].hits
	if i := hintAt(hits, x-m.bodyLeft()); i >= 0 && hits[i].Press != "" {
		return emailTarget{kind: emailTargetHint, line: line, index: i}
	}
	return emailTarget{}
}

// handleMouseClick acts on a left click: on an attachment it focuses the
// list and selects that attachment (a double click downloads it), on a
// footer hint it presses the hint's key, and on the scrollbar it scrolls
// and starts dragging the thumb. Anywhere else in the view it returns the
// focus to the body; clicks outside the view (on the log panel under it)
// are ignored. Coordinates are the screen's: the view subtracts its
// offsets.
func (m *EmailView) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	x, y := msg.X-m.columnOffset, msg.Y-m.rowOffset
	target := m.targetAt(x, y)
	if target.kind == emailTargetNone && (x < 0 || y < 0 || x >= m.width || y >= m.height) {
		return nil
	}
	if target.kind != emailTargetAttachment {
		m.clicks = clickTracker{}
	}
	switch target.kind {
	case emailTargetScrollbar:
		m.syncScrollbar()
		m.viewport.SetYOffset(m.scroll.Press(y - m.bodyTop()))
		return nil
	case emailTargetAttachment:
		return m.clickAttachment(target.index)
	case emailTargetHint:
		return hintPressCmd(m.chrome().footer[target.line].hits[target.index].Press)
	default:
		m.focusOnAttachments = false
		m.syncLayout()
		return nil
	}
}

// clickAttachment focuses the attachment list on attachment i; the second
// click of a double click on it downloads it, like Enter.
func (m *EmailView) clickAttachment(i int) tea.Cmd {
	m.focusOnAttachments = true
	m.attachmentCursor = i
	m.syncLayout()
	if m.clicks.Double(i, time.Now()) {
		return m.downloadAttachmentCmd()
	}
	return nil
}

// handleMouseMotion drags the scrollbar's thumb while the left button that
// pressed it is held; the hosts keep sending the motion here while the
// pointer strays off the view, so the drag follows it. Motion without a
// button is a hover.
func (m *EmailView) handleMouseMotion(msg tea.MouseMotionMsg) {
	if msg.Button == tea.MouseNone {
		m.Hover(msg.X, msg.Y)
		return
	}
	if msg.Button != tea.MouseLeft || !m.scroll.Dragging() {
		return
	}
	m.syncScrollbar()
	m.viewport.SetYOffset(m.scroll.Drag(msg.Y - m.rowOffset - m.bodyTop()))
}

// Hover records the pointer at (x, y) in screen cells ((-1, -1) when it
// left) and reports whether that changes what the view draws: the
// highlight of an attachment row, of a footer hint or of the scrollbar's
// thumb. Motion without a button proves the button is up, so it also ends
// a drag whose release was lost. The pointer is hit-tested against the
// layout as View will draw it, brought up to date first.
func (m *EmailView) Hover(x, y int) bool {
	ended := m.scroll.Release()
	relaid := m.syncLayout()
	if x < 0 || y < 0 {
		m.pointer.clear()
	} else {
		m.pointer.set(x-m.columnOffset, y-m.rowOffset)
	}
	return m.resolveHover() || ended || relaid
}

// resolveHover works out what the pointer is over from the layout as it is
// now, and reports whether its highlight changed. The selected attachment
// row draws no hover (its selection shows), so the pointer over it counts
// as over nothing: moving onto it changes nothing drawn.
func (m *EmailView) resolveHover() bool {
	target := emailTarget{}
	if m.pointer.inside {
		target = m.targetAt(m.pointer.x, m.pointer.y)
	}
	overBar := target.kind == emailTargetScrollbar
	selected := target.kind == emailTargetAttachment && m.focusOnAttachments && target.index == m.cursorAttachment()
	if (target.kind != emailTargetAttachment && target.kind != emailTargetHint) || selected {
		target = emailTarget{}
	}
	changed := target != m.hover
	m.hover = target
	m.syncScrollbar()
	if m.scroll.SetHovered(overBar) {
		changed = true
	}
	return changed
}

// PointerShape asks for the hand pointer over what a click acts on: an
// attachment, a footer hint or the scrollbar.
func (m *EmailView) PointerShape() string {
	if !m.pointer.inside {
		return ""
	}
	switch m.targetAt(m.pointer.x, m.pointer.y).kind {
	case emailTargetScrollbar, emailTargetAttachment, emailTargetHint:
		return pointerShapeHand
	default:
		return ""
	}
}
