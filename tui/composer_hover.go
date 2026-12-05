package tui

import "slices"

// hoverTarget names an element of the composer the pointer can be over: the
// kind, focus stop and index of its hit spans, wherever they are drawn.
type hoverTarget struct {
	kind         composerHitKind
	focus, index int
}

// noHover is the target when the pointer is over nothing that hover
// restyles.
var noHover = hoverTarget{kind: hitInert, focus: -1, index: -1}

// target is the element a span belongs to.
func (h composerHit) target() hoverTarget {
	return hoverTarget{kind: h.kind, focus: h.focus, index: h.index}
}

// Hover records the pointer at (x, y) in composer cells ((-1, -1) when it
// left) and reports whether that changes what the composer draws (see
// Hoverer). It never moves focus: what lies under the pointer is looked up
// in the hit map of the frame on screen.
func (m *Composer) Hover(x, y int) bool {
	element, lit := m.hoverLook()
	// A move without a button held proves the button is up, even when the
	// release that ends a scrollbar drag got lost.
	m.bodyBar.Release()
	m.pointer.set(x, y)
	nowElement, nowLit := m.hoverLook()
	return nowElement != element || nowLit != lit
}

// hoverLook is what hover changes in the frame with the pointer where it
// is: the element drawn hovered, and whether the body's scrollbar thumb is
// lit, as it is while dragged or under the pointer. Over the scrollbar that
// thumb is the only change, so a drag that ends under the pointer changes
// nothing.
func (m *Composer) hoverLook() (element hoverTarget, barLit bool) {
	element = m.hoverStyleTarget()
	barLit = m.bodyBar.Needed() && (m.bodyBar.Dragging() || element.kind == hitScrollTrack)
	if element.kind == hitScrollTrack {
		element = noHover
	}
	return element, barLit
}

// PointerShape asks for the text cursor over the fields that take typing
// and the hand over everything else that reacts to a click (see
// PointerShaper).
func (m *Composer) PointerShape() string {
	hit, ok := m.pointedHit()
	switch {
	case !ok || hit.kind == hitInert || hit.kind == hitScrollTrack:
		return ""
	case hit.kind == hitHint:
		if m.hintClickable(hit.index) {
			return "pointer"
		}
		return ""
	case hit.kind != hitField:
		return "pointer"
	case !slices.Contains(m.orderedFocusIndices(), hit.focus):
		return ""
	case m.takesTyping(hit.focus):
		return "text"
	}
	return "pointer"
}

// pointedHit returns the span under the pointer in the last frame.
func (m *Composer) pointedHit() (composerHit, bool) {
	if !m.pointer.inside {
		return composerHit{}, false
	}
	return m.hitAt(m.pointer.x, m.pointer.y)
}

// hoverStyleTarget is the element under the pointer when hovering it
// changes how it is drawn, else noHover.
func (m *Composer) hoverStyleTarget() hoverTarget {
	hit, ok := m.pointedHit()
	if !ok || !m.hoverRestyles(hit) {
		return noHover
	}
	return hit.target()
}

// hoverRestyles reports whether the pointer over span hit changes how the
// composer draws it. Elements drawn selected or focused already wear their
// strongest look (the focused Send button, the selected chip or popup
// entry, the highlighted account), fields light up only when a click
// would focus them, and the footer's notes are not clickable.
func (m *Composer) hoverRestyles(hit composerHit) bool {
	switch hit.kind {
	case hitInert:
		return false
	case hitField:
		return m.fieldHoverable(hit.focus)
	case hitChip:
		return !m.chipSelected(hit.focus, hit.index)
	case hitButton:
		return m.focusIndex != focusSend
	case hitSuggestion, hitSpellItem, hitEmojiItem:
		return hit.index != m.popupSelection(hit.kind)
	case hitAccount:
		return hit.index != m.accountPickerCursor
	case hitHint:
		return m.hintClickable(hit.index)
	default:
		return true
	}
}

// fieldHoverable reports whether the pointer over a row of field f
// restyles it. The field must be one a click focuses, other than the
// focused one, and have a hover look on screen: an envelope field's label,
// drawn while the gutter fits, or the link at the end of the collapsed
// signature, drawn while its row has room for it. The body has none.
func (m *Composer) fieldHoverable(f int) bool {
	if f == m.focusIndex || !slices.Contains(m.orderedFocusIndices(), f) {
		return false
	}
	switch f {
	case focusFrom, focusTo, focusCc, focusBcc, focusSubject:
		return m.formLayout().gutter > 0
	case focusSignature:
		return m.formLayout().signatureLinkShown()
	}
	return false
}

// hovered reports whether the element with that kind, focus stop and index
// is drawn hovered in the frame being rendered.
func (m *Composer) hovered(kind composerHitKind, focus, index int) bool {
	return m.hover == hoverTarget{kind: kind, focus: focus, index: index}
}

// hintClickable reports whether footer hint i presses a key.
func (m *Composer) hintClickable(i int) bool {
	return i >= 0 && i < len(m.footerHints) && m.footerHints[i].Press != ""
}

// takesTyping reports whether the field at focus stop f is edited by typing
// (rather than chosen or toggled by a click).
func (m *Composer) takesTyping(f int) bool {
	switch f {
	case focusTo, focusCc, focusBcc, focusSubject, focusBody:
		return true
	case focusFrom:
		return m.isCatchAllAccount()
	case focusSignature:
		// Collapsed, the signature is a single line a click opens.
		return m.focusIndex == focusSignature
	}
	return false
}
