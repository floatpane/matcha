package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// panelLines renders p and returns its rows with styling stripped.
func panelLines(p Panel) []string {
	return strings.Split(ansi.Strip(p.Render()), "\n")
}

// assertPanelSize fails unless out is exactly width x height cells.
func assertPanelSize(t *testing.T, name, out string, width, height int) {
	t.Helper()
	if height <= 0 {
		if out != "" {
			t.Errorf("%s: rendered %q for a panel without rows", name, out)
		}
		return
	}
	lines := strings.Split(out, "\n")
	if len(lines) != height {
		t.Errorf("%s: %d rows, want %d", name, len(lines), height)
	}
	for i, line := range lines {
		if w := ansi.StringWidth(line); w != max(0, width) {
			t.Errorf("%s: row %d is %d cells, want %d: %q", name, i, w, width, ansi.Strip(line))
		}
	}
}

// rightColumn returns the last cell of every content row of a bordered
// panel, styling stripped.
func rightColumn(p Panel) string {
	lines := panelLines(p)
	var column strings.Builder
	for _, line := range lines[1 : len(lines)-1] {
		r := []rune(line)
		column.WriteRune(r[len(r)-1])
	}
	return column.String()
}

func TestPanelRendersExactSize(t *testing.T) {
	styled := lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render("styled row that is rather long")
	contents := [][]string{
		nil,
		{"one"},
		{"a", "b\nc", styled, strings.Repeat("wide 宽 ", 30)},
		strings.Split(strings.Repeat("row\n", 40), "\n"),
	}
	// Labels may carry tabs and line breaks (a folded mail subject keeps
	// its tab), which must not widen the border.
	labels := [][3]string{
		{"Inbox — a long folder title", "12 unread", "3/40"},
		{"Re:\tfolded\r\nsubject", "12\tunread\r", "3\n40"},
	}
	for width := -1; width <= 42; width++ {
		for height := -1; height <= 9; height++ {
			for ci, lines := range contents {
				for li, label := range labels {
					for _, padX := range []int{0, 1, 5} {
						p := Panel{
							Title: label[0], Info: label[1], Footer: label[2],
							Width: width, Height: height, PadX: padX, Lines: lines,
							Scroll:   &Scrollbar{Total: 40, Visible: max(1, height-2), Offset: 3},
							Dividers: []int{1},
						}
						name := fmt.Sprintf("%dx%d content=%d labels=%d padX=%d", width, height, ci, li, padX)
						assertPanelSize(t, name, p.Render(), width, height)
						p.Focused, p.Scroll, p.Dividers = true, nil, nil
						assertPanelSize(t, name+" focused", p.Render(), width, height)
					}
				}
			}
		}
	}
}

// TestPanelLabelsTurnTabsAndBreaksIntoSpaces checks that labels keep their
// words when tabs and line breaks become spaces.
func TestPanelLabelsTurnTabsAndBreaksIntoSpaces(t *testing.T) {
	p := Panel{Title: "Re:\tlunch\r\nplans", Info: "a\tb", Footer: "1\r2", Width: 30, Height: 3}
	lines := panelLines(p)
	if want := "╭─ Re: lunch plans ──── a b ─╮"; lines[0] != want {
		t.Errorf("top border %q, want %q", lines[0], want)
	}
	if want := "╰" + strings.Repeat("─", 22) + " 1 2 ─╯"; lines[2] != want {
		t.Errorf("bottom border %q, want %q", lines[2], want)
	}
}

func TestPanelBorderLabels(t *testing.T) {
	dashes := func(n int) string { return strings.Repeat("─", n) }
	cases := []struct {
		title, info, footer string
		width               int
		top, bottom         string
	}{
		{"Inbox", "12 new", "3/9", 24, "╭─ Inbox " + dashes(5) + " 12 new ─╮", "╰" + dashes(16) + " 3/9 ─╯"},
		{"Inbox", "", "", 12, "╭─ Inbox " + dashes(2) + "╮", "╰" + dashes(10) + "╯"},
		{"", "info", "", 12, "╭" + dashes(3) + " info ─╮", "╰" + dashes(10) + "╯"},
		{"Inbox", "12 new", "", 14, "╭─ Inbox " + dashes(4) + "╮", "╰" + dashes(12) + "╯"}, // the title wins
		{"A rather long title", "info", "", 14, "╭─ A rathe… ─╮", "╰" + dashes(12) + "╯"},
		{"Inbox", "info", "footer", 8, "╭─ I… ─╮", "╰─ f… ─╯"},
		{"Title", "", "", 9, "╭─ Ti… ─╮", "╰" + dashes(7) + "╯"},
	}
	for _, c := range cases {
		p := Panel{Title: c.title, Info: c.info, Footer: c.footer, Width: c.width, Height: 3}
		lines := panelLines(p)
		if lines[0] != c.top {
			t.Errorf("%+v: top %q, want %q", c, lines[0], c.top)
		}
		if lines[len(lines)-1] != c.bottom {
			t.Errorf("%+v: bottom %q, want %q", c, lines[len(lines)-1], c.bottom)
		}
	}
}

func TestPanelContent(t *testing.T) {
	p := Panel{Width: 12, Height: 5, PadX: 1, Lines: []string{"hello", "a much longer line", "x\ny"}}
	got := panelLines(p)
	want := []string{
		"╭" + strings.Repeat("─", 10) + "╮",
		"│ hello    │",
		"│ a much l │",
		"│ x        │",
		"╰" + strings.Repeat("─", 10) + "╯",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("content rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if x, y, w, h := p.Inner(); x != 2 || y != 1 || w != 8 || h != 3 {
		t.Fatalf("Inner() = (%d,%d,%d,%d), want (2,1,8,3)", x, y, w, h)
	}
}

func TestPanelScrollbarReplacesRightBorder(t *testing.T) {
	sb := &Scrollbar{Total: 100, Visible: 5, Offset: 0, Height: 5}
	p := Panel{Width: 10, Height: 7, Scroll: sb}
	if got := rightColumn(p); got != "┃││││" {
		t.Fatalf("right border with a scrollbar at the top = %q, want %q", got, "┃││││")
	}
	lines := panelLines(p)
	if lines[0][len(lines[0])-len("╮"):] != "╮" || lines[6][len(lines[6])-len("╯"):] != "╯" {
		t.Fatal("the scrollbar must leave the corners alone")
	}
	if p.ScrollbarColumn() != 9 {
		t.Fatalf("ScrollbarColumn() = %d, want 9", p.ScrollbarColumn())
	}
	if row, ok := p.HitScrollbar(9, 3); !ok || row != 2 {
		t.Fatalf("HitScrollbar(9, 3) = %d, %v; want track row 2", row, ok)
	}
	for _, miss := range [][2]int{{8, 3}, {9, 0}, {9, 6}} {
		if _, ok := p.HitScrollbar(miss[0], miss[1]); ok {
			t.Errorf("HitScrollbar%v hit outside the track", miss)
		}
	}

	sb.Total = 3 // everything fits: no scrollbar
	lines = panelLines(p)
	for _, line := range lines[1 : len(lines)-1] {
		if !strings.HasSuffix(line, "│") || strings.Contains(line, "┃") {
			t.Fatalf("a panel with nothing to scroll drew a thumb: %q", line)
		}
	}
	if _, ok := p.HitScrollbar(9, 3); ok {
		t.Fatal("a hidden scrollbar should not be hit")
	}
}

// TestPanelOwnsTheScrollbarTrack checks that the panel sizes the scrollbar
// track to the rows it draws it on, whatever height the view left in it, in
// Render, HitScrollbar and ScrollTrack alike, so the mouse acts on the track
// as drawn even before the first render at a new size.
func TestPanelOwnsTheScrollbarTrack(t *testing.T) {
	sb := &Scrollbar{Total: 100, Visible: 5, Height: 40} // a stale height
	p := Panel{Width: 10, Height: 7, Scroll: sb}
	row, ok := p.HitScrollbar(9, 5)
	if !ok || row != 4 || sb.Height != 5 {
		t.Fatalf("HitScrollbar(9, 5) = %d, %v with a track of %d; want row 4 of 5", row, ok, sb.Height)
	}
	if got := sb.Press(row); got != 95 {
		t.Fatalf("a press on the last track row scrolled to %d, want the end (95)", got)
	}
	if got := rightColumn(p); got != "││││┃" {
		t.Fatalf("at the end of the content the thumb should be on the last content row: %q", got)
	}

	sb.Height = 40
	if top, height := p.ScrollTrack(); top != 1 || height != 5 || sb.Height != 5 {
		t.Fatalf("ScrollTrack() = %d, %d leaving a track of %d; want 1, 5 and 5", top, height, sb.Height)
	}
	sb.Height = 40
	p.Render()
	if sb.Height != 5 {
		t.Fatalf("Render left a track of %d, want the 5 rows it drew", sb.Height)
	}

	small := Panel{Width: 6, Height: 7, Scroll: sb} // borderless: no track
	if top, height := small.ScrollTrack(); top != 0 || height != 0 || sb.Height != 0 {
		t.Fatalf("a borderless panel's track is %d, %d (scrollbar %d), want none", top, height, sb.Height)
	}
}

// TestPanelScrollbarHoverWorksBeforeTheFirstRender checks that a view can
// hit-test and highlight a scrollbar it has not drawn yet: the hit sizes
// the track, so SetHovered sees a bar that needs drawing.
func TestPanelScrollbarHoverWorksBeforeTheFirstRender(t *testing.T) {
	sb := &Scrollbar{Total: 100, Visible: 5}
	p := Panel{Width: 10, Height: 7, Scroll: sb}
	if _, ok := p.HitScrollbar(9, 1); !ok {
		t.Fatal("the pointer on the thumb missed the scrollbar")
	}
	if !sb.SetHovered(true) {
		t.Fatal("hovering the scrollbar should change what is drawn")
	}
}

// TestFocusedPanelScrollbarStandsOut checks that the scrollbar keeps its
// own colors on a focused (accent) border: the track in Border, so the
// highlighted (accent) thumb stands out from it.
func TestFocusedPanelScrollbarStandsOut(t *testing.T) {
	sb := &Scrollbar{Total: 100, Visible: 5}
	p := Panel{Width: 10, Height: 7, Scroll: sb, Focused: true}
	if _, ok := p.HitScrollbar(9, 1); !ok || !sb.SetHovered(true) {
		t.Fatal("hovering the thumb should highlight it")
	}
	rows := strings.Split(p.Render(), "\n")
	thumb := lipgloss.NewStyle().Foreground(ui.Accent).Render(scrollThumbGlyph)
	track := lipgloss.NewStyle().Foreground(ui.Border).Render(scrollTrackGlyph)
	if !strings.HasSuffix(rows[1], thumb) {
		t.Errorf("hovered thumb = %q, want %q", rows[1], thumb)
	}
	for _, row := range rows[2:6] {
		if !strings.HasSuffix(row, track) {
			t.Errorf("track cell of a focused panel = %q, want the Border color %q", row, track)
		}
	}
}

// TestPanelDividersAndPartialScrollbar checks a panel split into sections,
// like the composer's card: divider rows are drawn as rules joined to the
// side borders, and the scrollbar spans only the rows ScrollTop and
// ScrollRows give it.
func TestPanelDividersAndPartialScrollbar(t *testing.T) {
	sb := &Scrollbar{Total: 100, Visible: 3, Offset: 97}
	p := Panel{
		Width: 10, Height: 9, Scroll: sb, ScrollTop: 2, ScrollRows: 3, Dividers: []int{1, 5},
		Lines: []string{"to", "hidden", "b1", "b2", "b3", "hidden", "send"},
	}
	lines := panelLines(p)
	want := []string{
		"╭────────╮",
		"│to      │",
		"├────────┤",
		"│b1      │",
		"│b2      │",
		"│b3      ┃",
		"├────────┤",
		"│send    │",
		"╰────────╯",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sectioned panel:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if top, height := p.ScrollTrack(); top != 3 || height != 3 {
		t.Fatalf("ScrollTrack() = %d, %d; want 3, 3", top, height)
	}
	if row, ok := p.HitScrollbar(9, 5); !ok || row != 2 {
		t.Fatalf("HitScrollbar(9, 5) = %d, %v; want track row 2", row, ok)
	}
	for _, y := range []int{1, 2, 6, 7} {
		if _, ok := p.HitScrollbar(9, y); ok {
			t.Errorf("HitScrollbar(9, %d) hit a row outside the track", y)
		}
	}

	borderless := Panel{Width: 6, Height: 3, Dividers: []int{1}, Lines: []string{"a", "hidden", "b"}}
	if got := panelLines(borderless); strings.Join(got, "|") != "a     |──────|b     " {
		t.Fatalf("borderless divider rows = %q", got)
	}
}

func TestPanelBorderColorFollowsState(t *testing.T) {
	base := Panel{Title: "T", Width: 10, Height: 3}
	idle := base.Render()
	hovered, focused := base, base
	hovered.Hovered = true
	focused.Focused = true
	if hovered.Render() == idle || focused.Render() == idle || focused.Render() == hovered.Render() {
		t.Fatal("idle, hovered and focused panels should have different borders")
	}
	focused.Hovered = true
	if focused.Render() != func() string { f := base; f.Focused = true; return f.Render() }() {
		t.Fatal("focus should win over hover")
	}
}

func TestPanelFallsBackToBorderless(t *testing.T) {
	p := Panel{Title: "Folders", Width: 7, Height: 4, PadX: 2, Lines: []string{"INBOX", "Archive", "Sent"}}
	if p.Bordered() {
		t.Fatal("a 7-wide panel should not draw a border")
	}
	got := panelLines(p)
	want := []string{"Folders", "INBOX  ", "Archive", "Sent   "}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("borderless panel:\n%q\nwant:\n%q", got, want)
	}
	if x, y, w, h := p.Inner(); x != 0 || y != 1 || w != 7 || h != 3 {
		t.Fatalf("Inner() = (%d,%d,%d,%d), want (0,1,7,3)", x, y, w, h)
	}
	if p.ScrollbarColumn() != -1 {
		t.Fatal("a borderless panel has no scrollbar column")
	}

	short := Panel{Title: "Folders", Width: 20, Height: 2, Lines: []string{"INBOX"}}
	if got := panelLines(short); got[0] != "Folders             " || got[1] != "INBOX               " {
		t.Fatalf("two-row panel = %q", got)
	}
	single := Panel{Title: "Folders", Width: 20, Height: 1, Lines: []string{"INBOX"}}
	if got := panelLines(single); len(got) != 1 || got[0] != "INBOX               " {
		t.Fatalf("a one-row panel should keep the content, not the title: %q", got)
	}
	if _, y, _, h := single.Inner(); y != 0 || h != 1 {
		t.Fatalf("one-row panel Inner() y=%d h=%d, want 0 and 1", y, h)
	}
}
