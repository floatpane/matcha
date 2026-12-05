package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// composerHitKind says what a click on a span of the composer does.
type composerHitKind int

const (
	// hitInert does nothing; it shadows the spans under it, such as the
	// border of the contact dropdown over the rows it covers.
	hitInert composerHitKind = iota
	// hitField focuses the field focus; on an attachment row it also
	// selects attachment index.
	hitField
	// hitLink follows link index (linkCcBcc, linkSwitchAccount).
	hitLink
	// hitButton presses the Send button.
	hitButton
	// hitSuggestion accepts contact suggestion index.
	hitSuggestion
	// hitAccount picks account index in the account picker.
	hitAccount
	// hitHint presses the key of footer hint index.
	hitHint
	// hitChip is a chip of the attachment and security row: attachment
	// index (focus focusAttachment), "+ Attach" (focusAttachment, index
	// -1) or the crypto toggle focus.
	hitChip
	// hitChipRemove is the ✕ of attachment chip index: a click removes the
	// attachment while the ✕ shows, else it is a click on the chip.
	hitChipRemove
	// hitScrollTrack is the body's scrollbar.
	hitScrollTrack
	// hitSpellItem and hitEmojiItem accept spelling or emoji suggestion
	// index from the popup at the body's caret.
	hitSpellItem
	hitEmojiItem
	// hitDialogButton presses button index (dialogYes, dialogNo) of the
	// open dialog.
	hitDialogButton
)

// The links drawn inside envelope rows.
const (
	// linkCcBcc reveals the hidden Cc and Bcc rows.
	linkCcBcc = iota
	// linkSwitchAccount opens the account picker.
	linkSwitchAccount
)

// composerHit is a clickable span of one rendered row: the columns
// [minX, maxX) in composer coordinates (relative to its top-left corner,
// card offset included). Hits are recorded while rendering, so hit-testing
// always matches the frame on screen. A row may hold several spans; the
// first one containing the pointer wins.
type composerHit struct {
	minX, maxX int
	kind       composerHitKind
	focus      int // the focus stop the span belongs to, or -1
	index      int // the attachment, link, suggestion, account or hint; -1 for none
}

// fieldHit is a span that focuses a field: a whole row, from its first
// column up to maxX.
func fieldHit(focus, maxX int) composerHit {
	return composerHit{maxX: maxX, kind: hitField, focus: focus, index: -1}
}

// hitAt returns the mouse target rendered at (x, y) in the last frame.
func (m *Composer) hitAt(x, y int) (composerHit, bool) {
	if y < 0 || y >= len(m.rowHits) {
		return composerHit{}, false
	}
	for _, h := range m.rowHits[y] {
		if x >= h.minX && x < h.maxX {
			return h, true
		}
	}
	return composerHit{}, false
}

// handleMouse handles the mouse messages that reach the composer: clicks,
// the wheel, and the drags and releases of its scrollbar. Pointer moves
// without a button come through Hover instead.
func (m *Composer) handleMouse(msg tea.MouseMsg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return m.handleMouseClick(msg)
	case tea.MouseWheelMsg:
		m.handleMouseWheel(msg)
	case tea.MouseMotionMsg:
		if msg.Button == tea.MouseLeft {
			m.dragBodyBar(msg.Y)
		}
	case tea.MouseReleaseMsg:
		m.bodyBar.Release()
	}
	return nil
}

// handleMouseClick maps a left click (relative to the composer's top-left
// corner) onto the element rendered there in the last frame.
func (m *Composer) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	if d := m.openDialog(); d != noDialog {
		return m.clickDialog(d, msg.X, msg.Y)
	}
	hit, ok := m.hitAt(msg.X, msg.Y)
	if !ok {
		return nil
	}
	switch hit.kind {
	case hitSuggestion:
		m.acceptContactSuggestion(hit.index)
	case hitSpellItem:
		m.spellSelected = hit.index
		m.acceptSpellSuggestion()
	case hitEmojiItem:
		m.emojiSelected = hit.index
		m.acceptEmojiSuggestion()
	case hitLink:
		return m.followLink(hit.index)
	case hitButton:
		return m.pressSend()
	case hitHint:
		return m.pressHint(hit.index)
	case hitChip:
		return m.clickChip(hit)
	case hitChipRemove:
		if !m.removeMarkShown(hit.index) {
			// No ✕ was drawn there: the cell reads as part of the chip.
			hit.kind = hitChip
			return m.clickChip(hit)
		}
		m.removeAttachment(hit.index)
	case hitScrollTrack:
		m.pressBodyBar(msg.Y)
	case hitField:
		cmd := m.clickField(hit)
		if hit.focus == focusBody && m.focusIndex == focusBody {
			m.placeBodyCaret(msg.X, msg.Y)
			m.updateSpellSuggestions()
			m.updateEmojiSuggestions()
		}
		return cmd
	default:
		// Inert spans, and the dialog's own, which need a dialog open.
	}
	return nil
}

// clickField focuses the field under a click and does what clicking that
// kind of field means: a From row with several accounts opens the account
// picker, an attachment row selects that attachment, a crypto toggle flips.
func (m *Composer) clickField(hit composerHit) tea.Cmd {
	if !slices.Contains(m.orderedFocusIndices(), hit.focus) {
		// A field that can't take focus, such as From with a single account.
		return nil
	}
	cmd := m.moveFocus(hit.focus)
	switch hit.focus {
	case focusFrom:
		if !m.isCatchAllAccount() {
			m.openAccountPicker()
		}
	case focusAttachment:
		if hit.index >= 0 {
			m.attachmentCursor = hit.index
		}
	case focusEncryptSMIME, focusSignSMIME, focusSignPGP, focusEncryptPGP:
		m.toggleCrypto(hit.focus)
	}
	return cmd
}

// clickChip does what a click on a chip means: "+ Attach" opens the file
// picker, as Enter on the attachments does; an attachment chip selects that
// attachment and a crypto chip flips its toggle.
func (m *Composer) clickChip(hit composerHit) tea.Cmd {
	if hit.focus == focusAttachment && hit.index < 0 {
		cmd := m.moveFocus(focusAttachment)
		return tea.Batch(cmd, func() tea.Msg { return GoToFilePickerMsg{} })
	}
	return m.clickField(hit)
}

// moveFocus focuses target the way a click does: the field being left is
// validated first, as when tabbing away from it.
func (m *Composer) moveFocus(target int) tea.Cmd {
	prev := m.focusIndex
	if prev == focusFrom && target != focusFrom {
		m.validateFromField()
	} else if prev != target {
		m.validateEmailField(prev)
	}
	return m.setFocusTo(target)
}

// followLink follows a link drawn inside an envelope row.
func (m *Composer) followLink(link int) tea.Cmd {
	switch link {
	case linkCcBcc:
		// The link is only drawn while the rows are hidden: same as the
		// command palette's Toggle CC/BCC.
		return m.toggleCcBcc()
	case linkSwitchAccount:
		cmd := m.moveFocus(focusFrom)
		m.openAccountPicker()
		return cmd
	}
	return nil
}

// pressSend does what Enter on the focused Send button does.
func (m *Composer) pressSend() tea.Cmd {
	cmd := m.moveFocus(focusSend)
	return tea.Batch(cmd, m.sendCmd())
}

// pressHint returns a command that presses the key of the footer hint i,
// so a click does exactly what typing the key does.
func (m *Composer) pressHint(i int) tea.Cmd {
	if i < 0 || i >= len(m.footerHints) {
		return nil
	}
	return hintPressCmd(m.footerHints[i].Press)
}

// handleMouseWheel scrolls the editor under the pointer, or else the
// focused one. The body scrolls its window and leaves the caret where it is;
// the open signature editor scrolls by moving its caret, which keeps its
// view in sync. Over the collapsed signature line the body scrolls. While
// the account picker is open the wheel moves its highlight instead, and
// the other dialogs ignore it.
func (m *Composer) handleMouseWheel(msg tea.MouseWheelMsg) {
	switch m.openDialog() {
	case noDialog:
	case dialogAccountPicker:
		m.wheelAccountPicker(msg.Button)
		return
	default:
		return
	}
	target := m.focusIndex
	if hit, ok := m.hitAt(msg.X, msg.Y); ok && hit.kind != hitInert && (hit.focus == focusBody || hit.focus == focusSignature) {
		target = hit.focus
	}
	if target == focusSignature && m.focusIndex != focusSignature {
		target = focusBody
	}
	var rows int
	switch msg.Button {
	case tea.MouseWheelUp:
		rows = -composerWheelRows
	case tea.MouseWheelDown:
		rows = composerWheelRows
	default:
		return
	}
	switch target {
	case focusBody:
		m.scrollBodyBy(rows)
	case focusSignature:
		move := m.signatureInput.CursorDown
		if rows < 0 {
			move = m.signatureInput.CursorUp
		}
		for range composerWheelRows {
			move()
		}
	}
}

// wheelAccountPicker moves the account picker's highlight a row per notch
// of the wheel.
func (m *Composer) wheelAccountPicker(button tea.MouseButton) {
	switch button {
	case tea.MouseWheelUp:
		m.moveAccountCursor(-1)
	case tea.MouseWheelDown:
		m.moveAccountCursor(1)
	default:
	}
}
