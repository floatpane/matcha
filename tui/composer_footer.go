package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// footerRow renders the row under the form: clickable key hints on the left
// and the Send button at the right end, spanning the form's width. It
// records the drawn hints in m.footerHints and returns its spans relative
// to the form's left column.
func (m *Composer) footerRow(l composerLayout) (string, []composerHit) {
	send := m.sendButton()
	sendW := lipgloss.Width(send)
	room := 0 // unlimited
	if l.sized() {
		room = l.w - 1 - sendW - composerLabelGap
	}
	m.footerHints = nil
	text, hits := "", []hintHit(nil)
	if !l.sized() || room > 0 {
		m.footerHints = m.composerHints(room)
		hovered := -1
		if m.hover.kind == hitHint {
			hovered = m.hover.index
		}
		text, hits = renderHints(m.footerHints, room, hovered)
	}

	spans := make([]composerHit, 0, len(hits)+1)
	for i, h := range hits {
		if h.Press != "" {
			spans = append(spans, composerHit{minX: 1 + h.X0, maxX: 1 + h.X1, kind: hitHint, focus: -1, index: i})
		}
	}
	row := " " + text + strings.Repeat(" ", composerLabelGap)
	if l.sized() {
		if l.w < sendW {
			// No room for the whole button: keep what fits of it.
			return ansi.Truncate(send, l.w, ""), nil
		}
		row = paintRow(row, l.w-sendW, false, false)
	}
	sendX := lipgloss.Width(row)
	spans = append(spans, composerHit{minX: sendX, maxX: sendX + sendW, kind: hitButton, focus: focusSend, index: -1})
	return row + send, spans
}

// sendButton draws the Send button: accent text, shaded under the pointer,
// a solid accent pill while it has focus.
func (m *Composer) sendButton() string {
	label := " " + t("composer.send") + " "
	switch {
	case m.focusIndex == focusSend:
		return composerStyles.sendFocused.Render(label)
	case m.hovered(hitButton, focusSend, -1):
		return composerStyles.sendHover.Render(label)
	}
	return composerStyles.send.Render(label)
}

// composerHints returns the footer hints: composer.help, worded with the
// user's keys, then the plugins' key bindings and status. When they are
// wider than width (0 = unlimited), the help's plain notes such as
// "Markdown/HTML" make room for the keys first; renderHints cuts the rest.
func (m *Composer) composerHints(width int) []keyHint {
	help := hintsFromHelp(keybindHelp("composer.help"))
	extra := make([]keyHint, 0, len(m.pluginKeyBindings)+1)
	for _, pk := range m.pluginKeyBindings {
		extra = append(extra, keyHint{Key: pk.Key, Desc: pk.Description, Press: pressForLabel(pk.Key)})
	}
	if m.pluginStatus != "" {
		extra = append(extra, keyHint{Desc: m.pluginStatus})
	}
	if width > 0 && !hintsFit(append(slices.Clip(help), extra...), width) {
		help = slices.DeleteFunc(help, func(h keyHint) bool { return h.Key == "" })
	}
	return append(help, extra...)
}

// hintsFit reports whether hints fit in width cells on one line.
func hintsFit(hints []keyHint, width int) bool {
	texts := make([]string, len(hints))
	for i, h := range hints {
		texts[i] = hintText(h)
	}
	return fittingHints(texts, width) == len(hints)
}
