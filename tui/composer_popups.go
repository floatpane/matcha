package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/floatpane/bubble-overlay"
	"github.com/floatpane/matcha/config"
)

// The composer's popups: the contact suggestions under the To field, and
// the spelling and emoji suggestions at the body's caret. They share one
// look, a bordered list whose selected entry is tinted and whose entry under
// the pointer is shaded, and a click on an entry accepts it.

// composerPopupMinInner is the narrowest popup content that still draws a
// border around it (see panelMinBorderWidth).
const composerPopupMinInner = panelMinBorderWidth - 2

// popupBox draws entries, one per row, in a bordered box inner cells wide
// inside: entry selected is tinted with an accent bar, entry hovered shaded.
func popupBox(entries []string, inner, selected, hovered int) []string {
	inner = max(inner, composerPopupMinInner)
	rows := make([]string, len(entries))
	for i, e := range entries {
		rows[i] = paintRow(selectionMarker(i == selected)+" "+e, inner, i == selected, i == hovered && i != selected)
	}
	box := Panel{Width: inner + 2, Height: len(rows) + 2, Lines: rows}
	return strings.Split(box.Render(), "\n")
}

// popupInner is the inner width of a popup for entries: the marker and a
// space before the widest entry, a space after it.
func popupInner(entries []string) int {
	w := 0
	for _, e := range entries {
		w = max(w, lipgloss.Width(e))
	}
	return w + 3
}

// hoveredIndex is the index of the entry of kind under the pointer, -1 for
// none.
func (m *Composer) hoveredIndex(kind composerHitKind) int {
	if m.hover.kind != kind {
		return -1
	}
	return m.hover.index
}

// popupSelection is the selected entry of the popup whose entries are spans
// of kind, -1 for another kind. Hovering it changes nothing: the selection
// tint wins over the hover shade.
func (m *Composer) popupSelection(kind composerHitKind) int {
	switch kind {
	case hitSuggestion:
		return m.selectedSuggestion
	case hitSpellItem:
		return m.spellSelected
	case hitEmojiItem:
		return m.emojiSelected
	default:
		return -1
	}
}

// addPopupHits makes a popup box drawn at (row, col), w columns wide and
// rows tall, clickable: its border shadows what is under it, and the entry
// on box row i+1 is the span of kind with index i.
func (m *Composer) addPopupHits(row, col, rows, w int, kind composerHitKind) {
	for i := range rows {
		r := row + i
		if r < 0 {
			continue
		}
		if r >= len(m.rowHits) {
			break
		}
		hit := composerHit{minX: col, maxX: col + w, kind: hitInert, focus: -1, index: -1}
		if i > 0 && i < rows-1 {
			hit.kind, hit.index = kind, i-1
		}
		m.rowHits[r] = append([]composerHit{hit}, m.rowHits[r]...)
	}
}

// overlaySuggestions draws the contact suggestions over the rows from row
// on, under the To field's input column (further left when they would not
// fit there), and makes them clickable.
func (m *Composer) overlaySuggestions(view string, l composerLayout, row int) string {
	room := 0 // unlimited
	if l.sized() {
		room = l.innerW
	}
	sw := suggestionDisplayWidth(room)
	entries := make([]string, len(m.suggestions))
	for i, s := range m.suggestions {
		entries[i] = styleSuggestion(s, suggestionDisplay(s, sw))
		if l.sized() {
			entries[i] = ansi.Truncate(entries[i], sw, "…")
		}
	}
	box := popupBox(entries, popupInner(entries), m.popupSelection(hitSuggestion), m.hoveredIndex(hitSuggestion))
	boxW := lipgloss.Width(box[0])
	col := l.innerX + l.valueX()
	if l.sized() {
		col = max(l.innerX, min(col, l.innerX+l.innerW-boxW))
	}
	m.addPopupHits(row, col, len(box), boxW, hitSuggestion)
	return overlay.Block(view, box, row, col)
}

// styleSuggestion draws a contact suggestion's text: the name in the text
// color and the address (or a list's members) dim; a bare address is all
// text color.
func styleSuggestion(s config.Contact, display string) string {
	st := composerStyles
	name := s.Name
	if len(s.Addresses) == 0 && name == s.Email {
		name = ""
	}
	if name == "" || !strings.HasPrefix(display, name) {
		return st.popupText.Render(display)
	}
	return st.popupText.Render(name) + st.popupDetail.Render(display[len(name):])
}

// closeBodyPopups closes the spelling and emoji suggestions open at the
// body's caret.
func (m *Composer) closeBodyPopups() {
	m.spellShow = false
	m.spellSuggestions = nil
	m.spellWord = ""
	m.emojiShow = false
	m.emojiSuggestions = nil
	m.emojiShortcode = ""
}

// overlayBodyPopups draws the spelling or emoji suggestions open at the
// body's caret.
func (m *Composer) overlayBodyPopups(view string) string {
	if m.focusIndex != focusBody {
		return view
	}
	if m.spellShow && len(m.spellSuggestions) > 0 {
		entries := make([]string, len(m.spellSuggestions))
		for i, s := range m.spellSuggestions {
			entries[i] = composerStyles.popupDetail.Render("abc") + " " + composerStyles.popupText.Render(s)
		}
		view = m.overlayBodyPopup(view, hitSpellItem, entries)
	}
	if m.emojiShow && len(m.emojiSuggestions) > 0 {
		entries := make([]string, len(m.emojiSuggestions))
		for i, s := range m.emojiSuggestions {
			entries[i] = composerStyles.popupText.Render(s)
		}
		view = m.overlayBodyPopup(view, hitEmojiItem, entries)
	}
	return view
}

// overlayBodyPopup floats a popup of entries (clicks on them are kind) at
// the body's caret: below it when there is room above the footer, else
// above it. Nothing shows while the caret is scrolled out of the body
// window.
func (m *Composer) overlayBodyPopup(view string, kind composerHitKind, entries []string) string {
	x, y, ok := editorCaret(m.bodyInput)
	y -= m.bodyScroll
	if !ok || y < 0 || y >= m.bodyH {
		return view
	}
	box := popupBox(entries, popupInner(entries), m.popupSelection(kind), m.hoveredIndex(kind))
	cursorRow := m.bodyRow + y
	row := cursorRow + 1
	if m.height > 0 && row+len(box) > m.height-1 {
		row = cursorRow - len(box)
		if row < 0 {
			row = max(m.height-1-len(box), 0)
		}
	}
	col := m.bodyX + x
	boxW := lipgloss.Width(box[0])
	if m.width > 0 && col+boxW > m.width {
		col = max(m.width-boxW, 0)
	}
	m.addPopupHits(row, col, len(box), boxW, kind)
	return overlay.Block(view, box, row, col)
}
