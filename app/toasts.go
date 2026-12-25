package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	overlay "github.com/floatpane/bubble-overlay"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/tui"
)

// Toasts. The root shows up to four at once: its own error/info toast, the
// delete/archive/move notice, the send notice and a plugin's notification.
// tui.RenderToast draws each of them, and they stack top-down in the
// top-right corner, over everything else (the command palette included).
// toastStack lays the stack out: View draws it, notificationRects keeps
// out-of-band images off it and the mouse is routed by it, so the three
// always agree.

// toastSlot is one of the toasts the root shows. The stack draws them in
// this order, top-down.
type toastSlot int

const (
	// toastSlotError is the root's own toast (showErrorCmd, showInfoCmd,
	// tui.InfoNotifyMsg), the newest message replacing the last.
	toastSlotError toastSlot = iota
	// toastSlotAction is the notice of a delete, archive or move still in
	// its grace period. It is above the send notice because the undo key
	// undoes it first.
	toastSlotAction
	// toastSlotSend is the send notice ("Sending email...").
	toastSlotSend
	// toastSlotPlugin is a plugin's notification (matcha.notify).
	toastSlotPlugin
)

// Toast geometry, in cells.
const (
	// toastMaxWidth is the width of every toast, border included, on
	// screens wide enough for it.
	toastMaxWidth = 44
	// toastMarginTop keeps the stack off the top of the views' area: over a
	// panel that fills the screen, a blank row of the panel then shows
	// between the panel's top border and the first toast's. On a screen too
	// short for the toasts to fit whole under it, the stack starts a row
	// higher (see toastTop).
	toastMarginTop = 2
	// toastMarginBottom keeps the stack off the bottom row of the views'
	// area, where most screens draw their key hints.
	toastMarginBottom = 1
	// toastMarginX keeps the stack off the right edge of the views' area
	// (the left one too on narrow screens): over a panel that fills the
	// screen, a blank cell of the panel then shows between the panel's
	// border and the toast's.
	toastMarginX = 2
	// toastMinWidth is the narrowest toast drawn inside the margins; on
	// screens too narrow for it toasts take the whole width.
	toastMinWidth = 16
)

// placedToast is a toast laid out on the screen: its slot, the toast, the
// cell of its top-left corner, its size and its footer hints (relative to
// its corner).
type placedToast struct {
	slot                    toastSlot
	toast                   tui.Toast
	row, col, width, height int
	hits                    []tui.ToastHit
}

// contains reports whether the screen cell (x, y) is inside the toast.
func (p placedToast) contains(x, y int) bool {
	return x >= p.col && x < p.col+p.width && y >= p.row && y < p.row+p.height
}

// hintAt returns the index of the toast's hint drawn at the screen cell
// (x, y), or -1 when none is.
func (p placedToast) hintAt(x, y int) int {
	return tui.ToastHitAt(p.hits, x-p.col, y-p.row)
}

// toastHint identifies the toast hint under the pointer: the toast's slot
// and the hint's index in its hits. The zero value is no hint.
type toastHint struct {
	slot  toastSlot
	index int
	on    bool
}

// slottedToast is a toast to show and the slot it shows in.
type slottedToast struct {
	slot  toastSlot
	toast tui.Toast
}

// visibleToasts returns the toasts showing, in stack order.
func (m *Model) visibleToasts() []slottedToast {
	var toasts []slottedToast
	if m.showErrorNotif {
		toasts = append(toasts, slottedToast{toastSlotError, m.errorToast})
	}
	actionNotice, sendNotice := m.actionManager.ActionNotice, m.sendNotice
	if actionNotice != "" || sendNotice != "" {
		// Only the notice the undo key undoes offers it (see update): the
		// pending delete, archive or move, else the email in its undo
		// window. While the user is typing the key types text instead, so
		// neither offers it then.
		typing := m.isTypingText()
		undoAction := !typing && m.actionManager.IsPending()
		undoSend := !typing && !m.actionManager.IsPending() && m.pendingJobID != ""
		if actionNotice != "" {
			toasts = append(toasts, slottedToast{toastSlotAction, noticeToast(actionNotice, undoAction)})
		}
		if sendNotice != "" {
			toasts = append(toasts, slottedToast{toastSlotSend, noticeToast(sendNotice, undoSend)})
		}
	}
	if m.showPluginNotif {
		toasts = append(toasts, slottedToast{toastSlotPlugin, m.pluginToast})
	}
	return toasts
}

// toastStack lays the visible toasts out: toastMaxWidth wide (narrower on
// small screens), toastTop cells below the top of the screen and
// toastMarginX left of its right edge, each right under the one before,
// and all of them above the bottom margin of the views' area (above the log
// panel, when it shows). Where they do not all fit whole, they are cut
// short (see toastHeights).
func (m *Model) toastStack() []placedToast {
	toasts := m.visibleToasts()
	if len(toasts) == 0 {
		return nil
	}
	width, col := m.toastColumns()
	top := m.toastTop(toasts, width)
	// The rows between the top and bottom margins: none on a tiny screen.
	rows := max(0, m.contentHeight()-top-toastMarginBottom)
	heights := toastHeights(toasts, width, rows)
	stack := make([]placedToast, 0, len(toasts))
	row := top
	for i, st := range toasts {
		if heights[i] == 0 {
			continue
		}
		height, hits := tui.LayoutToast(st.toast, width, heights[i])
		stack = append(stack, placedToast{slot: st.slot, toast: st.toast, row: row, col: col, width: width, height: height, hits: hits})
		row += height
	}
	return stack
}

// toastTop is the row the stack starts at: toastMarginTop, or a row higher
// when the toasts, width cells wide, would not all fit whole under that
// gap, which is only there for looks and so never cuts a toast short.
func (m *Model) toastTop(toasts []slottedToast, width int) int {
	need := 0
	for _, st := range toasts {
		_, full := tui.ToastHeights(st.toast, width)
		need += full
	}
	if need > m.contentHeight()-toastMarginTop-toastMarginBottom {
		return toastMarginTop - 1
	}
	return toastMarginTop
}

// toastHeights shares rows out among toasts width cells wide and returns
// the height each one gets, 0 for one left out. In stack order each toast
// first gets the fewest rows it can be cut to (tui.ToastHeights) while
// they last, and is left out when they do not; then the rows left go to
// them in the same order, each up to its whole height. So a long message
// is cut before it pushes the toasts under it off the screen, and a toast
// too tall for what is left does not take the shorter ones after it along.
func toastHeights(toasts []slottedToast, width, rows int) []int {
	heights := make([]int, len(toasts))
	growth := make([]int, len(toasts))
	for i, st := range toasts {
		least, full := tui.ToastHeights(st.toast, width)
		if least > 0 && least <= rows {
			heights[i], growth[i] = least, full-least
			rows -= least
		}
	}
	for i := range heights {
		grow := min(rows, growth[i])
		heights[i] += grow
		rows -= grow
	}
	return heights
}

// toastColumns returns the width of the toasts and the column they start
// at: toastMaxWidth, or the screen less its margins when that is narrower,
// toastMarginX cells left of the right edge.
func (m *Model) toastColumns() (width, col int) {
	width = min(toastMaxWidth, m.width-2*toastMarginX)
	if width < toastMinWidth {
		return max(0, m.width), 0
	}
	return width, m.width - toastMarginX - width
}

// toastAt returns the toast drawn at the screen cell (x, y), with the index
// of its hint there (-1 when the cell is on the toast but on no hint), and
// whether a toast is there at all.
func (m *Model) toastAt(x, y int) (toast placedToast, hint int, ok bool) {
	for _, p := range m.toastStack() {
		if p.contains(x, y) {
			return p, p.hintAt(x, y), true
		}
	}
	return placedToast{}, -1, false
}

// toastHintAt returns the toast hint drawn at the screen cell (x, y), and
// whether a toast is there at all.
func (m *Model) toastHintAt(x, y int) (hint toastHint, onToast bool) {
	p, index, ok := m.toastAt(x, y)
	if !ok || index < 0 {
		return toastHint{}, ok
	}
	return toastHint{slot: p.slot, index: index, on: true}, true
}

// pointerOnToast reports whether the pointer rests on a toast, which covers
// whatever lies under it.
func (m *Model) pointerOnToast() bool {
	if !m.pointerKnown {
		return false
	}
	_, onToast := m.toastHintAt(m.pointerX, m.pointerY)
	return onToast
}

// renderToasts draws the toast stack over content, the hint under the
// pointer lit, and records that hint as m.toastHover: a pointer move that
// lands on the same hint (or on none again) changes nothing drawn.
func (m *Model) renderToasts(content string) string {
	m.toastHover = toastHint{}
	for _, p := range m.toastStack() {
		hovered := -1
		if m.pointerKnown {
			hovered = p.hintAt(m.pointerX, m.pointerY)
		}
		if hovered >= 0 {
			m.toastHover = toastHint{slot: p.slot, index: hovered, on: true}
		}
		box, _ := tui.RenderToast(p.toast, p.width, p.height, hovered)
		content = overlay.Block(content, strings.Split(box, "\n"), p.row, p.col)
	}
	return content
}

// notificationRects returns the screen areas the toasts cover, as (row,
// column, rows, columns), so that out-of-band images are kept off them.
func (m *Model) notificationRects() [][4]int {
	stack := m.toastStack()
	rects := make([][4]int, 0, len(stack))
	for _, p := range stack {
		rects = append(rects, [4]int{p.row, p.col, p.height, p.width})
	}
	return rects
}

// clickToast handles a click on a toast. A left click on a hint does what
// the hint's key does, for that toast (close it, undo what it reports);
// any click on a toast stops there and never reaches what the toast
// covers. It reports false when the click is not on a toast.
func (m *Model) clickToast(click tea.MouseClickMsg) (tea.Cmd, bool) {
	p, index, ok := m.toastAt(click.X, click.Y)
	if !ok {
		return nil, false
	}
	if click.Button != tea.MouseLeft || index < 0 {
		return nil, true
	}
	switch p.hits[index].Action {
	case tui.ToastUndo:
		return m.undoToast(p.slot), true
	default: // tui.ToastClose
		m.closeToast(p.slot)
		return nil, true
	}
}

// closeToast hides the toast in slot, as the dismiss key does.
func (m *Model) closeToast(slot toastSlot) {
	switch slot {
	case toastSlotError:
		m.showErrorNotif = false
	case toastSlotPlugin:
		m.showPluginNotif = false
	default:
		// Notices cannot be closed: they go when what they report ends.
	}
}

// undoToast undoes what the notice in slot reports, as the undo key does:
// the delete, archive or move still in its grace period, or the email
// still in its undo window.
func (m *Model) undoToast(slot toastSlot) tea.Cmd {
	switch {
	case slot == toastSlotAction && m.actionManager.IsPending():
		m.actionManager.RestorePendingAction()
	case slot == toastSlotSend && m.pendingJobID != "":
		return m.undoSendCmd()
	}
	return nil
}

// undoSendCmd cancels the email in its undo window, for the undo key and
// the send notice's undo hint: the mail service drops it and UndoSendMsg
// brings back the screen it was sent from.
func (m *Model) undoSendCmd() tea.Cmd {
	jobID := m.pendingJobID
	svc := m.service // read on the UI goroutine; shutdownService may nil it
	m.pendingJobID = ""
	if svc == nil {
		return m.showErrorCmd("Could not undo: not connected to the mail service")
	}
	return func() tea.Msg {
		if err := svc.CancelEmail(jobID); err != nil {
			return undoFailedMsg{}
		}
		return tui.UndoSendMsg{JobID: jobID}
	}
}

// showErrorCmd shows msg in the root's toast as an error for 8 seconds.
func (m *Model) showErrorCmd(msg string) tea.Cmd {
	return m.showToastCmd(tui.ToastError, msg, 8*time.Second)
}

// showFetchErrorCmd shows that a fetch failed, unless another error is still on
// screen: without a connection every fetch fails, and would hide what became
// of an email the user removed.
func (m *Model) showFetchErrorCmd(msg string) tea.Cmd {
	if m.showErrorNotif && m.errorToast.Kind == tui.ToastError {
		return nil
	}
	return m.showErrorCmd(msg)
}

// showInfoCmd shows msg in the root's toast as information for 4 seconds.
func (m *Model) showInfoCmd(msg string) tea.Cmd {
	return m.showToastCmd(tui.ToastInfo, msg, 4*time.Second)
}

// showToastCmd shows msg in the root's own toast, replacing what it showed,
// closable with the dismiss key, and schedules its removal after d.
func (m *Model) showToastCmd(kind tui.ToastKind, msg string, d time.Duration) tea.Cmd {
	m.errorToast = tui.Toast{Kind: kind, Message: msg, CloseKey: config.Keybinds.Global.DismissNotification}
	return m.armErrorNotif(d)
}

// armErrorNotif shows the error/info toast and schedules its removal.
func (m *Model) armErrorNotif(d time.Duration) tea.Cmd {
	m.showErrorNotif = true
	m.errorNotifGen++
	gen := m.errorNotifGen
	return tea.Tick(d, func(time.Time) tea.Msg { return clearErrorNotifMsg{gen: gen} })
}

// pluginToast is the toast a plugin asked for (matcha.notify): its kind
// ("info" unless "warning" or "error"), title and message, closable with
// the dismiss key unless the plugin made it close only by itself.
func pluginToast(msg tui.PluginNotifyMsg) tui.Toast {
	toast := tui.Toast{Kind: tui.ToastInfo, Title: msg.Title, Message: msg.Message}
	switch msg.Kind {
	case "warning":
		toast.Kind = tui.ToastWarning
	case "error":
		toast.Kind = tui.ToastError
	}
	if msg.Closable {
		toast.CloseKey = config.Keybinds.Global.DismissNotification
	}
	return toast
}

// noticeToast turns a send or action notice into a toast whose title is the
// notice. While what a notice reports can be undone it ends with
// "(u to undo)", naming the configured undo key: the toast shows the
// notice without it and offers the undo as a footer hint instead, when
// canUndo.
func noticeToast(notice string, canUndo bool) tui.Toast {
	toast := tui.Toast{Kind: tui.ToastNotice, Title: notice}
	key := config.Keybinds.Composer.UndoSend
	if key == "" {
		return toast
	}
	if title, ok := strings.CutSuffix(notice, " ("+key+" to undo)"); ok {
		toast.Title = title
		if canUndo {
			toast.UndoKey = key
		}
	}
	return toast
}
