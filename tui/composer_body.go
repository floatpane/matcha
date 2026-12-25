package tui

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/spellcheck"
)

// The body editor and its scrolling.
//
// The textarea keeps its caret in view: every update (cursor blinks
// included) and every height change scroll its viewport back to the caret,
// and it has no way to set the scroll offset. To scroll with the wheel or the
// scrollbar without moving the caret, the body editor grows to its whole text
// (the textarea's DynamicHeight, which also counts the wrapped lines and keeps
// its viewport at the top) and the composer shows a window of bodyH of its
// rows from bodyScroll on. The window follows the caret whenever the caret
// moves.
//
// Rendering the editor costs as much as its text is long, while most frames
// leave it as it was (pointer moves, wheel scrolls, dialogs), so its rendered
// rows are kept until it changes (see bodyViewLines).

// composerUnsizedBodyRows is the body's height until the composer knows its
// size.
const composerUnsizedBodyRows = 10

// composerWheelRows is how many rows a wheel notch scrolls.
const composerWheelRows = 3

// bodyCaret is where the body's caret is in its text, and the width the text
// wraps at: when any of it changes, the body window scrolls to the caret.
type bodyCaret struct {
	line, col, lines, width int
}

// bodyViewKey is the state of the body editor that the composer reads back
// from it every frame and that its rendered rows show: the caret, the wrap
// width, the height and the focus. The rows are rendered again when it
// changes; the changes it does not show (edits that leave the caret where it
// was, cursor blinks, new styles) drop the rows instead (invalidateBodyView).
type bodyViewKey struct {
	caret   bodyCaret
	height  int
	focused bool
}

// newComposerBody builds the body editor: a composer editor that grows to
// its whole text (see above), at least composerUnsizedBodyRows tall until
// the layout says how many rows it gets.
func newComposerBody(placeholder, body string) textarea.Model {
	ta := newComposerEditor(placeholder)
	ta.DynamicHeight = true
	ta.MinHeight = composerUnsizedBodyRows
	ta.SetValue(lineBreaks(body))
	return ta
}

// lineBreaks makes "\n" of "\r\n", which files, links and pasted text can
// have and the editors take for two line breaks.
func lineBreaks(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// sizeBody makes the body window the given number of rows tall. The editor
// stays at least that tall; SetWidth makes it apply a new MinHeight at once.
func (m *Composer) sizeBody(rows int) {
	m.bodyH = max(rows, 1)
	if m.bodyInput.MinHeight != m.bodyH {
		m.bodyInput.MinHeight = m.bodyH
		m.bodyInput.SetWidth(m.bodyInput.Width())
	}
}

// maxBodyScroll is the scroll offset that shows the body's last row.
func (m *Composer) maxBodyScroll() int {
	return max(0, m.bodyInput.Height()-m.bodyH)
}

// scrollBodyBy scrolls the body window delta rows (up when negative),
// leaving the caret where it is.
func (m *Composer) scrollBodyBy(delta int) {
	m.scrollBodyTo(m.bodyScroll + delta)
}

// scrollBodyTo scrolls the body window to start at row top, clamped to the
// text, leaving the caret where it is. A spelling or emoji popup open at the
// caret closes once the window no longer shows the caret: it is not drawn
// then, and keys must not act on a popup nobody can see.
func (m *Composer) scrollBodyTo(top int) {
	m.bodyScroll = min(max(0, top), m.maxBodyScroll())
	if (m.spellShow || m.emojiShow) && !m.bodyCaretShown() {
		m.closeBodyPopups()
	}
}

// bodyCaretShown reports whether the body window shows the caret's row.
func (m *Composer) bodyCaretShown() bool {
	_, y, ok := editorCaret(m.bodyInput)
	return ok && y >= m.bodyScroll && y < m.bodyScroll+m.bodyH
}

// placeBodyWindow scrolls the body window to the caret when the caret moved
// (typing, keys, clicks, a new text) or the text rewrapped since the window
// last followed it, and keeps the window inside the text.
func (m *Composer) placeBodyWindow() {
	if caret := m.currentBodyCaret(); caret != m.bodyCaretAt {
		m.bodyCaretAt = caret
		if _, y, ok := editorCaret(m.bodyInput); ok {
			switch {
			case y < m.bodyScroll:
				m.bodyScroll = y
			case y >= m.bodyScroll+m.bodyH:
				m.bodyScroll = y - m.bodyH + 1
			}
		}
	}
	m.scrollBodyTo(m.bodyScroll)
}

// currentBodyCaret is where the body's caret is now, and the width its text
// wraps at.
func (m *Composer) currentBodyCaret() bodyCaret {
	return bodyCaret{
		line:  m.bodyInput.Line(),
		col:   m.bodyInput.Column(),
		lines: m.bodyInput.LineCount(),
		width: m.bodyInput.Width(),
	}
}

// editorCaret returns the cell of an editor's caret within its rendered
// rows. The textarea reports its caret only to programs that draw a real
// terminal cursor, so this asks a focused copy set up for one.
func editorCaret(ta textarea.Model) (x, y int, ok bool) {
	ta.SetVirtualCursor(false)
	ta.Focus()
	c := ta.Cursor()
	if c == nil {
		return 0, 0, false
	}
	return c.X, c.Y, true
}

// pageBodyKey pages the body on PgUp and PgDn while it has focus, and
// reports whether it took the key. The editor is as tall as its text, so
// its own paging would jump straight to the first or the last line.
func (m *Composer) pageBodyKey(msg tea.KeyPressMsg) bool {
	if m.focusIndex != focusBody {
		return false
	}
	switch {
	case key.Matches(msg, m.bodyInput.KeyMap.PageUp):
		m.pageBody(-1)
	case key.Matches(msg, m.bodyInput.KeyMap.PageDown):
		m.pageBody(1)
	default:
		return false
	}
	return true
}

// pageBody moves the body's caret a window's height up (dir -1) or down
// (dir 1) and scrolls the window as far, so a caret in view keeps its row on
// screen. Near either end of the text the caret stops on the first or the
// last row, and the window at that end.
func (m *Composer) pageBody(dir int) {
	ta := &m.bodyInput
	ta.ClearSelection()
	move := ta.CursorDown
	if dir < 0 {
		move = ta.CursorUp
	}
	for range m.bodyH {
		move()
	}
	m.invalidateBodyView()
	m.scrollBodyBy(dir * m.bodyH)
	m.updateSpellSuggestions()
	m.updateEmojiSuggestions()
}

// bodyViewLines returns the body editor's rendered rows. The editor renders
// its whole text, so the rows are kept and only rendered again once the
// editor changed (see bodyViewKey): frames that only move the pointer,
// scroll the window or show a dialog reuse them.
func (m *Composer) bodyViewLines() []string {
	now := bodyViewKey{caret: m.currentBodyCaret(), height: m.bodyInput.Height(), focused: m.bodyInput.Focused()}
	if m.bodyView == nil || now != m.bodyViewAt {
		m.bodyView = strings.Split(m.bodyInput.View(), "\n")
		m.bodyViewAt = now
	}
	return m.bodyView
}

// invalidateBodyView drops the body editor's rendered rows after a change
// that bodyViewKey does not show, so the next frame renders them again.
func (m *Composer) invalidateBodyView() {
	m.bodyView = nil
}

// bodyRows renders the body window, each row after the marker column. In
// the bare (borderless) layout the last column of the rows carries the
// scrollbar; on a card the card's border does.
func (m *Composer) bodyRows(l composerLayout) composerFrame {
	m.placeBodyWindow()
	lines := m.bodyViewLines()
	top := min(m.bodyScroll, len(lines))
	view := strings.Join(lines[top:min(top+m.bodyH, len(lines))], "\n")
	// An empty body shows its placeholder, which is no text to check: its
	// first letter, styled apart, would leave the rest of the word to be
	// underlined as misspelled.
	if !m.disableSpellcheck && m.spellChecker != nil && m.spellChecker.Loaded() && m.bodyInput.Value() != "" {
		view = spellcheck.Highlight(view, m.spellChecker, -1)
	}
	m.syncBodyBar()
	var bar []string
	if !l.card && l.sized() {
		m.bodyBar.Height = m.bodyH
		if m.bodyBar.Needed() {
			bar = m.bodyBar.Render()
		}
	}
	var fr composerFrame
	for i, line := range strings.Split(view, "\n") {
		row := " " + line
		if i < len(bar) {
			row = paintRow(row, l.innerW-1, false, false) + bar[i]
		}
		row = l.fitRow(row)
		fr.add(row, fieldHit(focusBody, l.rowSpan(row)))
	}
	return fr
}

// syncBodyBar points the body's scrollbar at the body window, lit while the
// pointer is over it.
func (m *Composer) syncBodyBar() {
	m.bodyBar.Total = m.bodyInput.Height()
	m.bodyBar.Visible = m.bodyH
	m.bodyBar.Offset = m.bodyScroll
	m.bodyBar.SetHovered(m.hover.kind == hitScrollTrack)
}

// bodyBarColumn is the composer column the body's scrollbar is drawn in:
// the card's right border, or the last column of the bare form's rows; -1
// when the form has no size.
func (l composerLayout) bodyBarColumn() int {
	switch {
	case l.card:
		return l.x + l.w - 1
	case l.sized():
		return l.innerX + l.innerW - 1
	}
	return -1
}

// addBodyBarHits makes the drawn body scrollbar clickable: a span over its
// cell on every body row, ahead of the row's other spans.
func (m *Composer) addBodyBarHits(l composerLayout) {
	x := l.bodyBarColumn()
	if x < 0 || !m.bodyBar.Needed() {
		return
	}
	for y := m.bodyRow; y < m.bodyRow+m.bodyH && y < len(m.rowHits); y++ {
		hit := composerHit{minX: x, maxX: x + 1, kind: hitScrollTrack, focus: focusBody, index: -1}
		m.rowHits[y] = append([]composerHit{hit}, m.rowHits[y]...)
	}
}

// pressBodyBar handles a press on the body's scrollbar at composer row y: a
// press on the thumb starts dragging it, one on the track jumps there.
func (m *Composer) pressBodyBar(y int) {
	m.syncBodyBar()
	m.scrollBodyTo(m.bodyBar.Press(y - m.bodyRow))
}

// dragBodyBar follows the pointer at composer row y while the body's
// scrollbar thumb is dragged.
func (m *Composer) dragBodyBar(y int) {
	if !m.bodyBar.Dragging() {
		return
	}
	m.syncBodyBar()
	m.scrollBodyTo(m.bodyBar.Drag(y - m.bodyRow))
}

// placeBodyCaret moves the body's caret to the text drawn at composer cell
// (x, y), or as near to it as the text goes.
func (m *Composer) placeBodyCaret(x, y int) {
	ta := &m.bodyInput
	ta.BeginSelection(x-m.bodyX, y-m.bodyRow+m.bodyScroll)
	ta.EndSelection() // a click selects nothing
	// Forget the column kept for up/down moves from where the caret was.
	ta.SetCursorColumn(ta.Column())
	m.invalidateBodyView() // a selection the click dropped
}
