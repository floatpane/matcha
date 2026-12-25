package tui

import (
	"path/filepath"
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
	// composerChipMinName is the fewest cells an attachment chip cuts its
	// file name to so that two chips share a row; a chip whose name would
	// keep fewer gets a row of its own.
	composerChipMinName = 12
	// composerChipNameFloor is the fewest cells a file name keeps beside
	// its size; on a row narrower than that and the size, the chip shows
	// the name alone.
	composerChipNameFloor = 6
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
			b.WriteString(strings.Repeat(" ", cl.xs[i]-col))
			b.WriteString(c.text)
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
// cells (0 = unlimited) a label is cut so that two chips fit on a row,
// unless that leaves its file name fewer than composerChipMinName cells:
// the chip then takes the row.
func (m *Composer) attachmentChips(room int) []chip {
	whole, half := composerChipMaxLabel, composerChipMaxLabel
	if room > 0 {
		chrome := attachmentChipChrome()
		whole = max(1, min(composerChipMaxLabel, room-chrome))
		half = min(whole, (room-composerChipGap)/2-chrome)
	}
	chips := make([]chip, 0, m.attachmentCount()+1)
	for i := range m.attachmentCount() {
		name, size := m.attachmentLabelParts(i)
		w := half
		if w-ansi.StringWidth(size) < composerChipMinName {
			w = whole
		}
		chips = append(chips, m.attachmentChip(i, fitAttachmentLabel(name, size, w)))
	}
	return append(chips, m.attachChip())
}

// attachmentLabelParts splits the label of attachment i (see
// formatAttachmentName) into the file name and what follows it: " · " and
// the size, when the size is known. A forwarded attachment that cannot be
// sent says so in place of its size.
func (m *Composer) attachmentLabelParts(i int) (name, size string) {
	if i >= len(m.attachmentPaths) {
		att := m.forwardedAttachments()[i-len(m.attachmentPaths)]
		if forwardedAttachmentFailed(att) {
			return att.Filename, " · " + t("composer.attachment_failed")
		}
		return att.Filename, " · " + tfs(int64(len(att.Data)))
	}
	path := m.attachmentPaths[i]
	label, base := m.attachmentDisplayName(path), filepath.Base(path)
	if rest, ok := strings.CutPrefix(label, base); ok {
		return base, rest
	}
	return label, ""
}

// fitAttachmentLabel fits an attachment chip's label, the file name and
// its size, into w cells. The size is never cut, as a cut size reads as
// another size; the name is cut instead (see truncateFileName). Where the
// name would keep fewer than composerChipNameFloor cells, the label is the
// name alone.
func fitAttachmentLabel(name, size string, w int) string {
	if ansi.StringWidth(name+size) <= w {
		return name + size
	}
	if room := w - ansi.StringWidth(size); room >= composerChipNameFloor {
		return truncateFileName(name, room) + size
	}
	return truncateFileName(name, w)
}

// truncateFileName shortens a file name to at most w cells by cutting the
// middle of its stem, so that the start, the end of the stem, which tells
// numbered files apart, and the extension stay: "IMG_2041.jpg" in 9 cells
// is "IM…41.jpg".
func truncateFileName(name string, w int) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if ext == "" || stem == "" || ansi.StringWidth(ext)+3 > w {
		return truncateMiddle(name, w)
	}
	return truncateMiddle(stem, w-ansi.StringWidth(ext)) + ext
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
	if m.removeMarkShown(i) {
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

// removeMarkShown reports whether attachment chip i draws its ✕, in the
// frame being rendered or, between frames, in the one on screen: while
// the chip is selected or under the pointer. The ✕'s cells stay the
// chip's remove span either way (hover never changes the hit map), so a
// click there removes the attachment only while the ✕ shows.
func (m *Composer) removeMarkShown(i int) bool {
	return m.chipSelected(focusAttachment, i) ||
		m.hovered(hitChip, focusAttachment, i) || m.hovered(hitChipRemove, focusAttachment, i)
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
		return m.attachmentCount() == 0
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
		return toggleLabel("composer.encrypt_smime", "composer.encrypt_with", "S/MIME"), m.encryptSMIME
	case focusSignSMIME:
		return toggleLabel("composer.sign_smime", "composer.sign_with", "S/MIME"), m.signSMIME
	case focusSignPGP:
		return toggleLabel("composer.sign_pgp", "composer.sign_with", "PGP"), m.signPGP
	case focusEncryptPGP:
		return toggleLabel("composer.encrypt_pgp", "composer.encrypt_with", "PGP"), m.encryptPGP
	}
	return "", false
}

// toggleLabel is the chip label of a crypto toggle: the text a plugin set
// for the toggle's own key with matcha.ui.set_text, which named the toggle
// before toggles were chips, else its action worded with its method (see
// cryptoLabel).
func toggleLabel(key, action, method string) string {
	if text, ok := textOverride(key); ok {
		return text
	}
	return cryptoLabel(action, method)
}

// cryptoLabel words a crypto action (sign, encrypt) with its method.
func cryptoLabel(key, method string) string {
	return tpl(key, map[string]any{"method": method})
}

// removeAttachment drops attachment i, keeping the attachment cursor on
// the same file when it stays, else on its neighbour.
func (m *Composer) removeAttachment(i int) {
	if i < 0 || i >= m.attachmentCount() {
		return
	}
	// The lists are replaced, not changed: a draft being saved shares them.
	if i < len(m.attachmentPaths) {
		delete(m.attachmentNames, m.attachmentPaths[i])
		m.attachmentPaths = slices.Concat(m.attachmentPaths[:i], m.attachmentPaths[i+1:])
	} else {
		j := i - len(m.attachmentPaths)
		forwarded := *m.forwarded
		forwarded.Attachments = slices.Concat(forwarded.Attachments[:j], forwarded.Attachments[j+1:])
		m.forwarded = &forwarded
	}
	if i < m.attachmentCursor {
		m.attachmentCursor--
	}
	m.clampAttachmentCursor()
}

// truncateMiddle shortens s to at most w cells by putting an ellipsis in
// its middle, so both its start and its end stay readable.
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
