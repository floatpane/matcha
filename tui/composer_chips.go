package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The attachment and security row: one chip per attachment (a paperclip,
// "name · size", ✕), a "+ Attach" chip, and the crypto toggles as chips
// after a lock ("Sign PGP ✓  Encrypt PGP ○"). Every chip is clickable; each
// toggle is still a focus stop of its own.

const (
	// composerChipGap is the blank space between two chips.
	composerChipGap = 2
	// composerChipMaxLabel caps the name and size an attachment chip shows.
	composerChipMaxLabel = 32
	// composerChipMinLabel is the shortest label attachment chips shrink to
	// so that two of them share a row; below it, one chip gets the row.
	composerChipMinLabel = 12
	// attachmentChipLead and attachmentChipTail are what an attachment chip
	// draws around its label: the paperclip before it and the ✕ that
	// removes it after it, each padded with a space on both sides.
	attachmentChipLead = " " + composerIconAttachment + " "
	attachmentChipTail = " ✕ "
)

// attachmentChipChrome is the width an attachment chip adds to its label.
func attachmentChipChrome() int {
	return ansi.StringWidth(attachmentChipLead + attachmentChipTail)
}

// chip is a drawn chip, or a group of chips, with its mouse spans relative
// to its first cell.
type chip struct {
	text  string
	width int
	spans []composerHit
}

// newChip makes a chip of text whose whole width is the span hit.
func newChip(text string, hit composerHit) chip {
	w := lipgloss.Width(text)
	hit.minX, hit.maxX = 0, w
	return chip{text: text, width: w, spans: []composerHit{hit}}
}

// chipLine is a row of chips, each at its column.
type chipLine struct {
	chips []chip
	xs    []int
	// end is the column after the last chip.
	end int
}

// place puts c at column x of the row.
func (cl *chipLine) place(c chip, x int) {
	cl.chips = append(cl.chips, c)
	cl.xs = append(cl.xs, x)
	cl.end = x + c.width
}

// flowChips lays chips out from the left in rows of room cells (0 means
// unlimited), starting a new row when the next chip does not fit.
func flowChips(chips []chip, room int) []chipLine {
	lines := []chipLine{{}}
	for _, c := range chips {
		cur := &lines[len(lines)-1]
		x := 0
		if len(cur.chips) > 0 {
			x = cur.end + composerChipGap
		}
		if room > 0 && len(cur.chips) > 0 && x+c.width > room {
			lines = append(lines, chipLine{})
			cur, x = &lines[len(lines)-1], 0
		}
		cur.place(c, x)
	}
	return lines
}

// joinChips puts lead and then chips side by side into one chip.
func joinChips(lead string, chips []chip) chip {
	var b strings.Builder
	b.WriteString(lead)
	x := lipgloss.Width(lead)
	spans := make([]composerHit, 0, len(chips))
	for i, c := range chips {
		if i > 0 {
			b.WriteString(strings.Repeat(" ", composerChipGap))
			x += composerChipGap
		}
		b.WriteString(c.text)
		spans = append(spans, shiftHits(c.spans, x)...)
		x += c.width
	}
	return chip{text: b.String(), width: x, spans: spans}
}

// extraRows renders the attachment and security row: attachments and
// "+ Attach" from the left, wrapping onto more rows when they do not fit,
// and the crypto toggles at the right end of the last row, or of a row of
// their own when there is no room left there.
func (m *Composer) extraRows(l composerLayout) composerFrame {
	room := 0 // unlimited
	if l.sized() {
		// Between the marker column and the right margin.
		room = max(l.innerW-2, 1)
	}
	lines := flowChips(m.attachmentChips(room), room)
	if sec, ok := m.securityChips(); ok {
		last := &lines[len(lines)-1]
		x := last.end + composerChipGap
		if room > 0 {
			x = room - sec.width
			if x < last.end+composerChipGap {
				lines = append(lines, chipLine{})
				last, x = &lines[len(lines)-1], max(0, x)
			}
		}
		last.place(sec, x)
	}

	var fr composerFrame
	for _, cl := range lines {
		var b strings.Builder
		b.WriteString(" ") // the marker column
		spans := make([]composerHit, 0, len(cl.chips))
		col := 0
		for i, c := range cl.chips {
			b.WriteString(strings.Repeat(" ", cl.xs[i]-col) + c.text)
			spans = append(spans, shiftHits(c.spans, 1+cl.xs[i])...)
			col = cl.xs[i] + c.width
		}
		row := l.fitRow(b.String())
		fr.add(row, clipHits(spans, l.rowSpan(row))...)
	}
	return fr
}

// clipHits drops the parts of spans past column w, where a row was cut.
func clipHits(spans []composerHit, w int) []composerHit {
	clipped := spans[:0]
	for _, s := range spans {
		s.maxX = min(s.maxX, w)
		if s.minX < s.maxX {
			clipped = append(clipped, s)
		}
	}
	return clipped
}

// attachmentChips draws a chip per attachment, then "+ Attach". In room
// cells (0 = unlimited) labels are cut so that two chips fit on a row, or
// when even short labels would not, so that one does.
func (m *Composer) attachmentChips(room int) []chip {
	maxLabel := composerChipMaxLabel
	if room > 0 {
		chrome := attachmentChipChrome()
		half := (room-composerChipGap)/2 - chrome
		if half < composerChipMinLabel {
			half = room - chrome
		}
		maxLabel = max(1, min(maxLabel, half))
	}
	chips := make([]chip, 0, len(m.attachmentPaths)+1)
	for i, path := range m.attachmentPaths {
		chips = append(chips, m.attachmentChip(i, truncateMiddle(m.attachmentDisplayName(path), maxLabel)))
	}
	return append(chips, m.attachChip())
}

// attachmentChip draws attachment i: attachmentChipLead, label and
// attachmentChipTail. The ✕ removes the attachment; it shows while the chip
// is hovered or selected, and its cell stays blank otherwise, so hover never
// moves anything.
func (m *Composer) attachmentChip(i int, label string) chip {
	selected := m.chipSelected(focusAttachment, i)
	overRemove := m.hovered(hitChipRemove, focusAttachment, i)
	hovered := overRemove || m.hovered(hitChip, focusAttachment, i)
	style := composerStyles.chipStyle(selected, hovered)
	mark := " "
	if selected || hovered {
		mark = "✕"
	}
	markStyle := style
	if overRemove {
		markStyle = style.Foreground(ui.Danger)
	}
	body := style.Render(attachmentChipLead + label + " ")
	remove := markStyle.Render(mark) + style.Render(" ")
	w, rw := lipgloss.Width(body), lipgloss.Width(remove)
	return chip{
		text:  body + remove,
		width: w + rw,
		spans: []composerHit{
			{minX: 0, maxX: w, kind: hitChip, focus: focusAttachment, index: i},
			{minX: w, maxX: w + rw, kind: hitChipRemove, focus: focusAttachment, index: i},
		},
	}
}

// attachChip draws "+ Attach", which opens the file picker.
func (m *Composer) attachChip() chip {
	focused := m.chipSelected(focusAttachment, -1)
	style := composerStyles.chipStyle(focused, m.hovered(hitChip, focusAttachment, -1))
	text := style.Render(" + " + t("composer.attach") + " ")
	return newChip(text, composerHit{kind: hitChip, focus: focusAttachment, index: -1})
}

// chipSelected reports whether the chip of focus stop f and index i (see
// hitChip) is drawn selected: the focused crypto toggle, the attachment
// under the cursor while the attachments have focus, or "+ Attach" then
// when nothing is attached yet. A selected chip looks the same under the
// pointer.
func (m *Composer) chipSelected(f, i int) bool {
	switch {
	case m.focusIndex != f:
		return false
	case f != focusAttachment:
		return true
	case i < 0:
		return len(m.attachmentPaths) == 0
	}
	return i == m.attachmentCursor
}

// securityChips draws the visible crypto toggles as one group after a lock,
// or reports false when there are none.
func (m *Composer) securityChips() (chip, bool) {
	toggles := m.visibleCryptoToggles()
	if len(toggles) == 0 {
		return chip{}, false
	}
	chips := make([]chip, len(toggles))
	for i, f := range toggles {
		chips[i] = m.toggleChip(f)
	}
	return joinChips(composerStyles.faint.Render(composerIconSecurity)+" ", chips), true
}

// toggleChip draws crypto toggle f: its label, then ✓ when it is on or ○
// when it is off.
func (m *Composer) toggleChip(f int) chip {
	label, on := m.toggleState(f)
	focused := m.chipSelected(f, -1)
	style := composerStyles.chipStyle(focused, m.hovered(hitChip, f, -1))
	mark := style.Render("○")
	if on {
		markStyle := style
		if !focused {
			markStyle = style.Foreground(ui.AccentStrong)
		}
		mark = markStyle.Render("✓")
	}
	text := style.Render(" "+label+" ") + mark + style.Render(" ")
	return newChip(text, composerHit{kind: hitChip, focus: f, index: -1})
}

// toggleState returns the chip label of crypto toggle f and whether it is
// on.
func (m *Composer) toggleState(f int) (string, bool) {
	switch f {
	case focusEncryptSMIME:
		return cryptoLabel("composer.encrypt_with", "S/MIME"), m.encryptSMIME
	case focusSignSMIME:
		return cryptoLabel("composer.sign_with", "S/MIME"), m.signSMIME
	case focusSignPGP:
		return cryptoLabel("composer.sign_with", "PGP"), m.signPGP
	case focusEncryptPGP:
		return cryptoLabel("composer.encrypt_with", "PGP"), m.encryptPGP
	}
	return "", false
}

// cryptoLabel words a crypto action (sign, encrypt) with its method.
func cryptoLabel(key, method string) string {
	return tpl(key, map[string]interface{}{"method": method})
}

// removeAttachment drops attachment i, keeping the attachment cursor on
// the same file when it stays, else on its neighbour.
func (m *Composer) removeAttachment(i int) {
	if i < 0 || i >= len(m.attachmentPaths) {
		return
	}
	delete(m.attachmentNames, m.attachmentPaths[i])
	m.attachmentPaths = slices.Delete(m.attachmentPaths, i, i+1)
	if i < m.attachmentCursor {
		m.attachmentCursor--
	}
	m.clampAttachmentCursor()
}

// truncateMiddle shortens s to at most w cells by putting an ellipsis in
// its middle, so both the start of a file name and its end (the extension
// and size) stay readable.
func truncateMiddle(s string, w int) string {
	n := ansi.StringWidth(s)
	if n <= w {
		return s
	}
	if w < 3 {
		return ansi.Truncate(s, w, "")
	}
	head := (w - 1) / 2
	tail := w - 1 - head
	return ansi.Truncate(s, head, "") + "…" + ansi.TruncateLeft(s, n-tail, "")
}
