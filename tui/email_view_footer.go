package tui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// Icons of the email reader's key hints (nerd font glyphs).
const (
	emailReplyIcon       = ""
	emailForwardIcon     = ""
	emailDeleteIcon      = ""
	emailArchiveIcon     = ""
	emailAttachmentsIcon = ""
	emailBackIcon        = ""
	emailApplyPatchIcon  = ""
	emailSendPatchIcon   = ""
	emailLinkIcon        = ""
	emailImagesIcon      = ""
	emailCopyIcon        = ""
)

// emailRemoteLoadingNote stands in the footer while remote images load.
const emailRemoteLoadingNote = "loading remote images…"

// emailSizeGap separates an attachment's name from its size.
const emailSizeGap = "   "

// emailFooterRows is the most rows the footer wraps to: the hints that do
// not fit in them are dropped, an ellipsis marking the cut, so a narrow
// view keeps its rows for the email.
const emailFooterRows = 2

// emailHintLine is one row of the footer: its hints and where each is
// drawn, in cells from the row's start (hits[i] belongs to hints[i]).
type emailHintLine struct {
	hints []keyHint
	hits  []hintHit
}

// emailHintKey is everything the footer's hints are made of (see
// hintsFor) besides the key bindings, which emailLayoutKey holds. The
// chrome is keyed on it: comparing it costs nothing, while building the
// hints allocates, and the pointer is hit-tested on every move.
type emailHintKey struct {
	attachmentsFocused, readOnly, preview, attachments, patch     bool
	links                                                         bool
	images, remoteLoading, remoteShown, remoteFound, remoteFailed bool
	pluginStatus                                                  string
	pluginBindingsSet                                             int
}

// hintKey returns what the footer's hints are made of now.
func (m *EmailView) hintKey() emailHintKey {
	return emailHintKey{
		attachmentsFocused: m.focusOnAttachments,
		readOnly:           m.readOnly,
		preview:            m.isPreviewMode,
		attachments:        len(m.email.Attachments) > 0,
		links:              len(m.links) > 0,
		patch:              m.isPatch && m.patchInfo != nil && m.patchInfo.HasDiff,
		images:             m.imagesSupported,
		remoteLoading:      m.remoteImagesLoading,
		remoteShown:        m.showRemoteImages,
		remoteFound:        m.remoteImageCount > 0,
		remoteFailed:       len(m.remoteFailed) > 0,
		pluginStatus:       m.pluginStatus,
		pluginBindingsSet:  m.pluginBindingsSet,
	}
}

// helpHints returns the footer's hints for the current focus and state,
// with the wording the help bar always had.
func (m *EmailView) helpHints() []keyHint {
	return m.hintsFor(m.focusOnAttachments)
}

// hintsFor returns the footer's hints with the attachment list focused or
// not. The layout makes room for both (see footerLayout). What the email's
// remote images need leads: a narrow footer is cut after two rows, and the
// keys that act on the email are the same for every email, while whether
// it holds remote images to load is not.
func (m *EmailView) hintsFor(attachmentsFocused bool) []keyHint {
	kb := config.Keybinds
	switch {
	case attachmentsFocused:
		hints := hintsFromEntries([]helpEntry{
			helpItem("", navArrowsLabel(), "navigate"),
			helpItem("", keyEnter, "download"),
			helpItem("", m.attachmentsBackKey(), "back to email body"),
		})
		return m.withPluginStatus(hints)
	case m.readOnly:
		entries := []helpEntry{
			helpItem("", navArrowsLabel(), "scroll"),
			helpItem("", joinKeys(kbKey(kb.Global.Cancel, "esc"), replySplitSwitchKey), "back to reply"),
		}
		if m.imagesSupported {
			entries = append(entries, helpItem("", kbKey(kb.Email.ToggleImages, "i"), "toggle images"))
		}
		return hintsFromEntries(entries)
	}
	hints := m.remoteImageHints()
	hints = append(hints, hintsFromEntries(m.actionEntries())...)
	if m.imagesSupported {
		hints = append(hints, hintsFromEntries([]helpEntry{helpItem(emailImagesIcon, kbKey(kb.Email.ToggleImages, "i"), "toggle images")})...)
	}
	for _, pk := range m.pluginKeyBindings {
		hints = append(hints, keyHint{Key: pk.Key, Desc: pk.Description, Press: pressForLabel(pk.Key)})
	}
	return m.withPluginStatus(hints)
}

// actionEntries are the hints for what the email can be done with: answer,
// delete or archive it, focus its attachments, leave it, apply or send a
// patch. In the split preview the inbox owns the back key (it closes the
// preview and its own footer says so), so the hint for it is left out.
func (m *EmailView) actionEntries() []helpEntry {
	kb := config.Keybinds
	entries := []helpEntry{
		helpItem(emailReplyIcon, kbKey(kb.Email.Reply, "r"), "reply"),
		helpItem(emailForwardIcon, kbKey(kb.Email.ReplyAll, "shift+r"), "reply all"),
		helpItem(emailForwardIcon, kbKey(kb.Email.Forward, "f"), "forward"),
		helpItem(emailDeleteIcon, kbKey(kb.Email.Delete, "d"), "delete"),
		helpItem(emailArchiveIcon, kbKey(kb.Email.Archive, "a"), "archive"),
	}
	if len(m.links) > 0 {
		entries = append(entries, helpItem(emailLinkIcon, openLinkKey(), "open link"))
	}
	if len(m.email.Attachments) > 0 {
		entries = append(entries, helpItem(emailAttachmentsIcon, kbKey(kb.Email.FocusAttachments, "tab"), "focus attachments"))
	}
	if !m.isPreviewMode {
		entries = append(entries, helpItem(emailBackIcon, kbKey(kb.Global.Cancel, "esc"), "back to inbox"))
	}
	if m.isPatch && m.patchInfo != nil && m.patchInfo.HasDiff {
		entries = append(entries, helpItem(emailApplyPatchIcon, kbKey(kb.Email.ApplyPatch, "p"), "apply patch"))
	}
	return append(entries,
		helpItem(emailSendPatchIcon, kbKey(kb.Email.SendPatch, "P"), "send patch"),
		helpItem(emailCopyIcon, kbKey(kb.Email.YankBody, "y"), "yank body"),
		helpItem(emailCopyIcon, kbKey(kb.Email.YankHeaders, "Y"), "yank headers"),
	)
}

// remoteImageHints is the hint for the email's remote images, when the
// terminal can show images: loading them (or retrying the ones that
// failed), or a note that they are loading.
func (m *EmailView) remoteImageHints() []keyHint {
	if !m.imagesSupported {
		return nil
	}
	var entry helpEntry
	switch {
	case m.remoteImagesLoading:
		return []keyHint{{Desc: emailRemoteLoadingNote}}
	case !m.showRemoteImages && m.remoteImageCount > 0:
		entry = helpItem(emailImagesIcon, m.loadRemoteImagesKey(), "load remote images")
	case m.showRemoteImages && len(m.remoteFailed) > 0:
		entry = helpItem(emailImagesIcon, m.loadRemoteImagesKey(), "retry remote images")
	default:
		return nil
	}
	return hintsFromEntries([]helpEntry{entry})
}

// withPluginStatus ends hints with the plugins' status text, if any, as a
// hint that cannot be clicked.
func (m *EmailView) withPluginStatus(hints []keyHint) []keyHint {
	if m.pluginStatus == "" {
		return hints
	}
	return append(hints, keyHint{Desc: m.pluginStatus})
}

// attachmentsBackKey names the keys that return from the attachment list
// to the body. In the split preview the back key closes the preview
// instead (the inbox takes it), so only the focus key is named there: a
// click on the hint presses its first key.
func (m *EmailView) attachmentsBackKey() string {
	kb := config.Keybinds
	focus := kbKey(kb.Email.FocusAttachments, "tab")
	if m.isPreviewMode {
		return focus
	}
	return joinKeys(kbKey(kb.Global.Cancel, "esc"), focus)
}

// footerLayout lays the footer out on as many rows as it takes in either
// focus, the hints on its bottom rows. A click on an attachment focuses the
// list, which changes the hints (in the read-only reader of a reply split
// too); were the footer to change height, the attachment rows would move
// under the pointer between the two clicks of a double click.
func (m *EmailView) footerLayout(hints []keyHint, width int, compact bool) []emailHintLine {
	lines := footerLines(hints, width, compact)
	rows := len(lines)
	if len(m.email.Attachments) > 0 {
		rows = max(rows, len(footerLines(m.hintsFor(!m.focusOnAttachments), width, compact)))
	}
	if pad := rows - len(lines); pad > 0 {
		lines = append(make([]emailHintLine, pad), lines...)
	}
	return lines
}

// footerLines lays the hints out on rows width cells wide (unlimited when
// width is 0 or less): on up to emailFooterRows rows, a hint never split
// across rows, the last row dropping the hints that do not fit; or on one
// such row when compact.
func footerLines(hints []keyHint, width int, compact bool) []emailHintLine {
	if len(hints) == 0 {
		return nil
	}
	if compact || width <= 0 {
		hits, _ := layoutHints(hints, width)
		return []emailHintLine{{hints: hints, hits: hits}}
	}
	rows := wrapHints(hints, width)
	if len(rows) > emailFooterRows {
		rows = append(rows[:emailFooterRows-1], slices.Concat(rows[emailFooterRows-1:]...))
	}
	lines := make([]emailHintLine, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, emailHintLine{hints: row, hits: hintLineHits(row, width)})
	}
	return lines
}

// wrapHints splits hints into rows of at most width cells, joined by the
// help separator; a hint wider than a row gets a row of its own.
func wrapHints(hints []keyHint, width int) [][]keyHint {
	separator := ansi.StringWidth(helpSeparator)
	var rows [][]keyHint
	row := make([]keyHint, 0, len(hints))
	used := 0
	for _, h := range hints {
		w := ansi.StringWidth(hintText(h))
		if len(row) > 0 && used+separator+w > width {
			rows = append(rows, row)
			row, used = nil, 0
		}
		if len(row) > 0 {
			used += separator
		}
		row = append(row, h)
		used += w
	}
	return append(rows, row)
}

// overWide reports whether the first hint of a footer row is too wide for
// it, which the row then shows cut short, alone (see renderHintLine).
func overWide(hints []keyHint, width int) bool {
	return width > 0 && len(hints) > 0 && ansi.StringWidth(hintText(hints[0])) > width
}

// hintLineHits returns where the hints of a footer row are drawn.
func hintLineHits(hints []keyHint, width int) []hintHit {
	if overWide(hints, width) {
		return []hintHit{{X0: 0, X1: width, Press: hints[0].Press}}
	}
	hits, _ := layoutHints(hints, width)
	return hits
}

// renderHintLine draws a footer row with its hovered hint (an index into
// line.hints, -1 for none) in the accent. A row whose first hint is too
// wide for it shows as much of that hint as fits, cut with an ellipsis,
// rather than the bare ellipsis renderHints leaves for a hint it drops.
func renderHintLine(line emailHintLine, width, hovered int) string {
	if overWide(line.hints, width) {
		return ansi.Truncate(styleHint(line.hints[0], hovered == 0), width, hintEllipsis)
	}
	s, _ := renderHints(line.hints, width, hovered)
	return s
}

// footerRows draws the footer rows from the body's left edge, the hint
// under the pointer (when it is on one) in the accent.
func (m *EmailView) footerRows(lines []emailHintLine) []string {
	pad := strings.Repeat(" ", m.bodyLeft())
	rows := make([]string, len(lines))
	for i, line := range lines {
		hovered := -1
		if m.hover.kind == emailTargetHint && m.hover.line == i {
			hovered = m.hover.index
		}
		rows[i] = pad + renderHintLine(line, m.chromeWidth(), hovered)
	}
	return rows
}

// attachmentRows is the height of the attachment block: a rule and a row
// per attachment, or a single row when compact; none without attachments.
func (m *EmailView) attachmentRows(compact bool) int {
	switch n := len(m.email.Attachments); {
	case n == 0:
		return 0
	case compact:
		return 1
	default:
		return n + 1
	}
}

// cursorAttachment returns the attachment under the cursor, kept inside
// the list.
func (m *EmailView) cursorAttachment() int {
	return min(max(0, m.attachmentCursor), max(0, len(m.email.Attachments)-1))
}

// paintAttachments draws the attachment block: a rule, then a row per
// attachment ("📎 name   size") with the row states of every list (the
// cursor row selected while the list has the focus, the row under the
// pointer hovered); compact, the single row of the attachment under the
// cursor with its position in the list.
func (m *EmailView) paintAttachments(compact bool) []string {
	atts := m.email.Attachments
	if len(atts) == 0 {
		return nil
	}
	hovered := -1
	if m.hover.kind == emailTargetAttachment {
		hovered = m.hover.index
	}
	// The text of a row fits between the cursor marker in its first cell
	// and the margin the header and the footer keep at the right edge.
	room := m.width - 1 - m.bodyLeft() - ansi.StringWidth(emailAttachmentGlyph+" ")
	if compact {
		i := m.cursorAttachment()
		position := " (" + strconv.Itoa(i+1) + "/" + strconv.Itoa(len(atts)) + ")"
		// The name gives way so the position stays in sight.
		name := ansi.Truncate(normalizeInboxRowText(atts[i].Filename), max(1, room-ansi.StringWidth(position)), hintEllipsis)
		return []string{m.attachmentRow(i, emailAttachmentGlyph+" "+name, position, hovered == i)}
	}
	sizes := make([]string, len(atts))
	nameWidth, sizeWidth := 0, 0
	for i, att := range atts {
		if len(att.Data) > 0 {
			sizes[i] = tfs(int64(len(att.Data)))
		}
		nameWidth = max(nameWidth, ansi.StringWidth(normalizeInboxRowText(att.Filename)))
		sizeWidth = max(sizeWidth, ansi.StringWidth(sizes[i]))
	}
	if sizeWidth > 0 {
		nameWidth = min(nameWidth, room-len(emailSizeGap)-sizeWidth)
	}
	nameWidth = max(1, min(nameWidth, room))
	rows := []string{strings.Repeat(" ", m.bodyLeft()) + m.rule(m.chromeWidth())}
	for i, att := range atts {
		name := ansi.Truncate(normalizeInboxRowText(att.Filename), nameWidth, hintEllipsis)
		size := ""
		if sizes[i] != "" {
			name += strings.Repeat(" ", nameWidth-ansi.StringWidth(name))
			size = emailSizeGap + sizes[i]
		}
		rows = append(rows, m.attachmentRow(i, emailAttachmentGlyph+" "+name, size, hovered == i))
	}
	return rows
}

// attachmentRow paints the row of attachment i across the view's width:
// the cursor marker, the label (bold on the selected row) and a faint
// note after it.
func (m *EmailView) attachmentRow(i int, label, note string, hovered bool) string {
	selected := m.focusOnAttachments && i == m.cursorAttachment()
	if selected {
		label = emailViewStyles.selected.Render(label)
	}
	if note != "" {
		label += emailViewStyles.faint.Render(note)
	}
	return paintRow(selectionMarker(selected)+label, m.width, selected, hovered && !selected)
}
