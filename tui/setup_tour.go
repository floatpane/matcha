package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/floatpane/bubble-overlay"
)

// The tour's fake mailbox and its tooltip.
const (
	// tourWidth x tourHeight is the size the tour draws at while the
	// screen's size is unknown.
	tourWidth, tourHeight = 80, 24
	// tourSidebarMinWidth is the narrowest screen the tour shows the folder
	// sidebar on.
	tourSidebarMinWidth = 60
	// tourTipWidth is the widest the tooltip gets.
	tourTipWidth = 50
	// tourTipPadX is the blank columns between the tooltip's border and
	// its text.
	tourTipPadX = 2
	// tourSenderMin and tourSenderMax bound the sender column of the inbox
	// rows, as in the real inbox.
	tourSenderMin, tourSenderMax = 10, 24
	// tourSubjectMin is the narrowest subject column kept before the date
	// column is left out.
	tourSubjectMin = 4
	// tourRowTrail is the blank cell after an inbox row's last column,
	// which keeps the date off the panel's right border, as in the real
	// inbox.
	tourRowTrail = 1
	// tourSteps is the number of the tour's tooltips.
	tourSteps = 5
)

// The fake account the tour's sidebar shows.
const (
	tourAccount = "Alex"
	tourAddress = "alex@matcha.email"
)

// tourFolders are the folders of the tour's sidebar, the inbox active.
var tourFolders = []struct {
	icon, name string
	unread     int
}{
	{"", "Inbox", 3},
	{"", "Sent", 0},
	{"", "Drafts", 1},
	{"", "Trash", 0},
	{"", "Archive", 0},
}

// tourTitleKeys are the i18n keys of the tour tooltips' titles, by tour
// step.
var tourTitleKeys = [tourSteps]string{
	"setup.tour_welcome_title",
	"setup.tour_navigate_title",
	"setup.tour_open_title",
	"setup.tour_read_title",
	"setup.tour_power_title",
}

// tourLayout is where the tour draws its parts, in screen cells.
// SetupGuide.tourLayout computes it for View, clicks and hover alike, so
// what a click hits is always what is drawn there.
type tourLayout struct {
	width, height int
	sidebarW      int // 0 when the sidebar is left out
	// tip is the tooltip without its lines: View draws its text rows, body,
	// then a blank row and, on row hintRow, the hints with their hover
	// state.
	tip        Panel
	body       setupText
	tipX, tipY int
	hintRow    int // -1 when the tooltip has no room for its hints
	hints      []keyHint
	hits       []hintHit // relative to hintX
	hintX      int
	hintY      int // the hints' screen row, -1 when not drawn
}

// tourLayout lays the tour out for the current size: the sidebar (on wide
// enough screens) and the inbox or the open email beside it, and the
// tooltip centred over them. A tooltip taller than the screen loses text
// rows from its end, never its hints.
func (m *SetupGuide) tourLayout() tourLayout {
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		w, h = tourWidth, tourHeight
	}
	l := tourLayout{width: w, height: h, hintRow: -1, hintY: -1, hints: m.tourHints()}
	if w >= tourSidebarMinWidth {
		l.sidebarW = sidebarWidth
	}

	step := min(max(0, m.showcaseTourStep), tourSteps-1)
	tip := Panel{
		Title:   t(tourTitleKeys[step]),
		Footer:  tpl("setup.tour_step", map[string]interface{}{"step": step + 1, "total": tourSteps}),
		Width:   min(tourTipWidth, w),
		Height:  h,
		Focused: true,
		PadX:    tourTipPadX,
	}
	_, _, innerW, room := tip.Inner()
	l.body = m.tourBody(innerW)
	l.body.rows = l.body.rows[:min(len(l.body.rows), max(0, room-2))]
	rows := len(l.body.rows)
	if room >= 2 {
		rows++ // a blank row above the hints
	}
	if room >= 1 {
		l.hintRow = rows
		rows++
	}
	tip.Height = h - room + rows
	l.tip = tip
	l.tipX, l.tipY = (w-tip.Width)/2, (h-tip.Height)/2

	if l.hintRow >= 0 {
		x, y, _, _ := tip.Inner()
		l.hits, _ = layoutHints(l.hints, innerW)
		l.hintX, l.hintY = l.tipX+x, l.tipY+y+l.hintRow
	}
	return l
}

// tourHints are the keys the current tooltip moves on with.
func (m *SetupGuide) tourHints() []keyHint {
	hint := func(key, desc string) keyHint {
		return keyHint{Key: key, Desc: desc, Press: key}
	}
	switch m.showcaseTourStep {
	case 1:
		return []keyHint{hint(keySpaceBar, t("setup.next"))}
	case 2:
		return []keyHint{hint(keyEnter, t("setup.open")), hint(keySpaceBar, t("setup.skip"))}
	case 4:
		return []keyHint{hint(keyEnter, t("setup.done"))}
	default:
		return []keyHint{hint(keyEnter, t("setup.next"))}
	}
}

// clickableHintAt returns the tooltip's hint drawn at (x, y), or -1.
func (l tourLayout) clickableHintAt(x, y int) int {
	if l.hintY < 0 || y != l.hintY {
		return -1
	}
	return hintAt(l.hits, x-l.hintX)
}

// pressHintAt returns the command pressing the key of the tooltip's hint
// drawn at (x, y), or nil.
func (l tourLayout) pressHintAt(x, y int) tea.Cmd {
	if i := l.clickableHintAt(x, y); i >= 0 {
		return pressKey(l.hints[i].Press)
	}
	return nil
}

// tourBody returns the text rows of the current tooltip, wrapped to inner
// cells.
func (m *SetupGuide) tourBody(inner int) setupText {
	var b setupText
	if inner <= 0 {
		return b
	}
	st := newSetupStyles()
	switch m.showcaseTourStep {
	case 0:
		b.para(st.body, "This is your inbox — all your emails appear here, sorted by date.", inner)
		b.blank()
		b.para(st.body, "Unread emails are bold and marked with a dot. Read emails are dimmed.", inner)
	case 1:
		b.para(st.body, "Move between emails with:", inner)
		b.blank()
		b.keyRows([][2]string{{"j ↓", t("setup.move_down")}, {"k ↑", t("setup.move_up")}})
		b.blank()
		b.para(st.body, "Try it — the selected row is spotlit above.", inner)
	case 2:
		b.para(st.body, "Press enter to open the selected email and read it.", inner)
		b.blank()
		b.keyRows([][2]string{{keyEnter, t("setup.open_email")}})
	case 3:
		b.para(st.body, "From the email view:", inner)
		b.blank()
		b.keyRows([][2]string{
			{"r", t("inbox.reply")}, {"a", t("inbox.archive")}, {"f", t("inbox.forward")}, {"d", t("inbox.delete")},
		})
	default:
		b.keyRows([][2]string{
			{"/", t("inbox.search")}, {"ctrl+k", t("key_hints.commands")}, {"?", t("setup.key_reference")},
		})
		b.blank()
		b.para(st.body, "You're ready. Your real inbox is one step away.", inner)
	}
	return b
}

// keyRows appends rows of keys (space-separated, each a chip) and what they
// do, the descriptions lined up in one muted column.
func (b *setupText) keyRows(rows [][2]string) {
	width := 0
	for _, row := range rows {
		width = max(width, keyChipsWidth(row[0]))
	}
	for _, row := range rows {
		b.add(func() string {
			pad := strings.Repeat(" ", width-keyChipsWidth(row[0]))
			return keyChips(row[0]) + pad + "   " + lipgloss.NewStyle().Foreground(ui.FgMuted).Render(row[1])
		})
	}
}

// keyChips draws keys (space-separated) as chips, a space apart.
func keyChips(keys string) string {
	chip := lipgloss.NewStyle().Foreground(ui.HoverFg).Background(ui.HoverBg).Padding(0, 1)
	chips := strings.Fields(keys)
	for i, k := range chips {
		chips[i] = chip.Render(k)
	}
	return strings.Join(chips, " ")
}

// keyChipsWidth returns the cells keyChips draws keys in: each key padded
// by a cell on either side, a space between the chips.
func keyChipsWidth(keys string) int {
	fields := strings.Fields(keys)
	width := max(0, len(fields)-1)
	for _, k := range fields {
		width += ansi.StringWidth(k) + 2
	}
	return width
}

// viewTour draws the tour at exactly its size: the fake mailbox (only the
// pane shown) with the tooltip over it.
func (m *SetupGuide) viewTour() string {
	l := m.tourLayout()
	paneW := l.width - l.sidebarW
	var pane string
	if m.showcaseMode == 1 {
		pane = m.viewTourEmailPane(paneW, l.height)
	} else {
		pane = m.viewTourInboxPane(paneW, l.height)
	}
	rows := strings.Split(pane, "\n")
	if l.sidebarW > 0 {
		sidebar := strings.Split(m.viewTourSidebar(l.sidebarW, l.height), "\n")
		for i := range rows {
			if i < len(sidebar) {
				rows[i] = sidebar[i] + rows[i]
			}
		}
	}

	tip := l.tip
	_, _, innerW, innerH := tip.Inner()
	tip.Lines = make([]string, innerH)
	copy(tip.Lines, l.body.render())
	if l.hintRow >= 0 {
		tip.Lines[l.hintRow], _ = renderHints(l.hints, innerW, m.tourHint(l))
	}
	screen := overlay.Block(strings.Join(rows, "\n"), strings.Split(tip.Render(), "\n"), l.tipY, l.tipX)
	return strings.Join(fitLines(strings.Split(screen, "\n"), l.width, l.height), "\n")
}

// viewTourSidebar draws the fake account's folders as the real sidebar
// does, w x h cells: the address, then a row per folder with its unread
// count, the inbox selected.
func (m *SetupGuide) viewTourSidebar(w, h int) string {
	p := Panel{Title: tourAccount, Width: w, Height: h}
	_, _, inner, _ := p.Inner()
	faint := lipgloss.NewStyle().Foreground(ui.FgFaint)
	p.Lines = []string{" " + faint.Render(tourAddress)}
	for i, f := range tourFolders {
		active := i == 0
		name := lipgloss.NewStyle().Foreground(ui.FgMuted).Render(f.name)
		if f.unread > 0 {
			name = lipgloss.NewStyle().Bold(true).Render(f.name)
		}
		count := ""
		if f.unread > 0 {
			count = fmt.Sprint(f.unread)
		}
		lead := selectionMarker(active) + f.icon + " " + name
		gap := max(1, inner-ansi.StringWidth(lead)-len(count)-1)
		row := lead + strings.Repeat(" ", gap) + faint.Render(count)
		p.Lines = append(p.Lines, paintRow(row, inner, active, false))
	}
	return p.Render()
}

// viewTourInboxPane draws the fake inbox as the real one looks, w x h
// cells: a row per email with the cursor's marker, the unread dot, and the
// sender, subject and date in aligned columns. While the tour shows how to
// move (steps 1 and 2) the other rows dim to spotlight the selected one.
func (m *SetupGuide) viewTourInboxPane(w, h int) string {
	unread := 0
	for _, e := range demoEmails {
		if !e.isRead {
			unread++
		}
	}
	p := Panel{
		Title:   t("inbox.title"),
		Info:    fmt.Sprintf("\U000f01ee %d  ● %d", len(demoEmails), unread),
		Footer:  fmt.Sprintf("%d/%d", m.showcaseCursor+1, len(demoEmails)),
		Width:   w,
		Height:  h,
		Focused: true,
	}
	_, _, inner, _ := p.Inner()
	cols := tourColumns(inner)
	spotlight := m.showcaseTourStep == 1 || m.showcaseTourStep == 2
	for i, e := range demoEmails {
		p.Lines = append(p.Lines, tourRow(e, cols, i == m.showcaseCursor, spotlight))
	}
	return p.Render()
}

// tourCols are the widths of the tour inbox's columns, inner the whole
// row's; date is 0 when the date column is left out.
type tourCols struct {
	inner, sender, subject, date int
}

// tourColumns sizes the columns of rows inner cells wide as the real inbox
// does: the gutter (marker, dot, space), a sender column of a quarter of
// the row within bounds, the subject taking the rest but the date's column
// at the right end, which goes first when the subject gets too narrow, and
// a blank last cell.
func tourColumns(inner int) tourCols {
	c := tourCols{inner: inner, sender: min(max(inner/4, tourSenderMin), tourSenderMax)}
	for _, e := range demoEmails {
		c.date = max(c.date, ansi.StringWidth(e.date))
	}
	c.subject = inner - 3 - c.sender - 2 - c.date - 2 - tourRowTrail
	if c.subject < tourSubjectMin {
		c.subject, c.date = c.subject+c.date+2, 0
	}
	c.subject = max(0, c.subject)
	return c
}

// tourRow draws one fake inbox row: unread mail bold with the accent dot,
// read mail muted, dates faint; the selected row on the selection colors.
func tourRow(e demoEmail, c tourCols, selected, spotlight bool) string {
	text := lipgloss.NewStyle().Foreground(ui.FgMuted)
	date := lipgloss.NewStyle().Foreground(ui.FgFaint)
	dot := " "
	if !e.isRead {
		text = lipgloss.NewStyle().Bold(true)
		date = lipgloss.NewStyle().Foreground(ui.FgMuted)
		dot = lipgloss.NewStyle().Foreground(ui.Accent).Render("●")
	}
	if spotlight && !selected {
		text = lipgloss.NewStyle().Foreground(ui.FgFaint)
		date = text
	}
	row := selectionMarker(selected) + dot + " " +
		text.Render(tourCell(e.from, c.sender)) + "  " + text.Render(tourCell(e.subject, c.subject))
	if c.date > 0 {
		row += "  " + date.Render(strings.Repeat(" ", c.date-ansi.StringWidth(e.date))+e.date)
	}
	return paintRow(row, c.inner, selected, false)
}

// tourCell fits text to exactly width cells: cut with an ellipsis, or
// padded.
func tourCell(text string, width int) string {
	text = fitLabel(text, width)
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}

// viewTourEmailPane draws the selected fake email open, w x h cells: its
// subject as the title, the sender and date (their labels padded to one
// width, so the values line up), then the body.
func (m *SetupGuide) viewTourEmailPane(w, h int) string {
	e := demoEmails[m.showcaseCursor]
	p := Panel{Title: e.subject, Footer: "esc " + t("setup.back_to_inbox"), Width: w, Height: h, Focused: true, PadX: 1}
	_, _, inner, _ := p.Inner()
	from, date := t("email_view.from")+":", t("email_view.date")+":"
	labelW := max(ansi.StringWidth(from), ansi.StringWidth(date)) + 2
	label := func(text string) string {
		pad := strings.Repeat(" ", labelW-ansi.StringWidth(text))
		return lipgloss.NewStyle().Foreground(ui.FgMuted).Render(text + pad)
	}
	p.Lines = []string{label(from) + e.bodyFrom, label(date) + e.date, ""}
	if inner > 0 {
		p.Lines = append(p.Lines, wrapLines(e.body, inner)...)
	}
	return p.Render()
}
