package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
	"github.com/floatpane/matcha/internal/testhome"
)

func newTestChoice(t *testing.T, width, height int) Choice {
	t.Helper()
	testhome.Use(t, t.TempDir())
	c := NewChoice()
	c.UpdateAvailable = true
	c.LatestVersion = "v9.9.9"
	c.CurrentVersion = "v1.0.0"
	return sizeChoice(c, width, height)
}

// sizeChoice tells c the screen size.
func sizeChoice(c Choice, width, height int) Choice {
	model, _ := c.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return model.(Choice)
}

// strippedRows returns the rows of a rendered view without escape sequences.
func strippedRows(content string) []string {
	return strings.Split(ansi.Strip(content), "\n")
}

// assertFillsScreen fails unless content is exactly width x height cells: a
// shorter view leaves stale rows behind, a wider one wraps and shifts every
// mouse row below it.
func assertFillsScreen(t *testing.T, name, content string, width, height int) {
	t.Helper()
	rows := strings.Split(content, "\n")
	if len(rows) != height {
		t.Errorf("%s: %d rows, want %d", name, len(rows), height)
	}
	for i, row := range rows {
		if w := ansi.StringWidth(row); w != width {
			t.Errorf("%s: row %d is %d cells wide, want %d: %q", name, i, w, width, ansi.Strip(row))
		}
	}
}

// blankMargins returns the blank cells before and after the text of a plain row.
func blankMargins(row string) (left, right int) {
	return len(row) - len(strings.TrimLeft(row, " ")), len(row) - len(strings.TrimRight(row, " "))
}

// lastCellOf returns the row and column (in cells) where needle is drawn, the
// last such row when there are several; -1, -1 when it is not drawn.
func lastCellOf(content, needle string) (row, col int) {
	row, col = -1, -1
	for i, line := range strippedRows(content) {
		if before, _, ok := strings.Cut(line, needle); ok {
			row, col = i, ansi.StringWidth(before)
		}
	}
	return row, col
}

// typedKey builds the key press for key.
func typedKey(t *testing.T, key string) tea.KeyPressMsg {
	t.Helper()
	msg, ok := keyPressFromString(key)
	if !ok {
		t.Fatalf("%q names no key", key)
	}
	return msg
}

func leftClick(x, y int) tea.MouseClickMsg {
	return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
}

// TestChoiceFitsScreen draws the home screen at exactly the screen's size,
// wrapping the update notice and fitting the hints instead of letting them
// overflow the terminal.
func TestChoiceFitsScreen(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {60, 20}, {120, 40}, {40, 12}, {30, 8}, {1, 1}} {
		c := newTestChoice(t, size[0], size[1])
		name := fmt.Sprintf("%dx%d", size[0], size[1])
		assertFillsScreen(t, name, c.View().Content, size[0], size[1])
		if size[0] >= 30 && rowOf(c.View().Content, "Settings") < 0 {
			t.Errorf("%s: the Settings entry is not drawn", name)
		}
	}
	// Unknown or degenerate sizes must not panic.
	for _, size := range [][2]int{{0, 0}, {1, 1}} {
		c := newTestChoice(t, size[0], size[1])
		c.Hover(0, 0)
		c.PointerShape()
		c.Update(leftClick(0, 0))
		c.View()
	}
}

// TestChoiceClickOnlyOnEntries maps clicks to entries only inside the menu
// card, on their rows.
func TestChoiceClickOnlyOnEntries(t *testing.T) {
	c := newTestChoice(t, 80, 24)
	content := c.View().Content
	row, col := lastCellOf(content, "Settings")
	if row < 0 {
		t.Fatal("Settings entry not rendered")
	}

	if _, cmd := c.Update(leftClick(80-1, row)); cmd != nil {
		t.Fatal("a click right of the card must not activate an entry")
	}
	if _, cmd := c.Update(leftClick(0, row)); cmd != nil {
		t.Fatal("a click left of the card must not activate an entry")
	}
	firstRow := row - (len(c.entries) - 1)
	for _, y := range []int{firstRow - 1, firstRow - 2} { // the card's top border, then above the card
		if _, cmd := c.Update(leftClick(col, y)); cmd != nil {
			t.Fatalf("a click on row %d, above the entries, must not activate one", y)
		}
	}
	_, right := blankMargins(strippedRows(content)[row])
	for _, x := range []int{col, 80 - right - 2} { // on the label, and at the row's right end
		_, cmd := c.Update(leftClick(x, row))
		if cmd == nil {
			t.Fatalf("a click at column %d on the entry should activate it", x)
		}
		if _, ok := cmd().(GoToSettingsMsg); !ok {
			t.Fatal("clicking Settings should open settings")
		}
	}
}

// TestChoiceIsCentred centres the card on the screen and the whole block in
// the rows above the footer, which sits centred on the last row: with and
// without the update notice, with and without the Drafts entry.
func TestChoiceIsCentred(t *testing.T) {
	// home builds the home screen in a fresh HOME, with a saved draft (so
	// the menu has its Drafts entry) when drafts, and without any notice
	// unless update.
	home := func(drafts, update bool, w, h int) Choice {
		t.Helper()
		testhome.Use(t, t.TempDir())
		if drafts {
			if err := config.SaveDraft(config.Draft{ID: "d1", Subject: "hello"}); err != nil {
				t.Fatal(err)
			}
		}
		c := NewChoice()
		c.keybindWarnings = nil
		if update {
			c.UpdateAvailable, c.LatestVersion, c.CurrentVersion = true, "v9.9.9", "v1.0.0"
		}
		c.SetAccounts([]config.Account{{Name: "Ada Lovelace", Email: "ada@matcha.email"}})
		return sizeChoice(c, w, h)
	}
	menus := []struct {
		name    string
		drafts  bool
		entries int
	}{{"4 entries", false, 4}, {"5 entries with drafts", true, 5}}
	notices := []struct {
		name   string
		update bool
	}{{"no notices", false}, {"update notice", true}}

	for _, menu := range menus {
		for _, notice := range notices {
			for _, size := range [][2]int{{80, 24}, {120, 36}, {120, 40}, {101, 31}} {
				w, h := size[0], size[1]
				name := fmt.Sprintf("%s, %s, %dx%d", menu.name, notice.name, w, h)
				c := home(menu.drafts, notice.update, w, h)
				content := c.View().Content
				rows := strippedRows(content)
				if len(c.entries) != menu.entries {
					t.Fatalf("%s: %d entries, want %d", name, len(c.entries), menu.entries)
				}
				if drawn := rowOf(content, "Update available") >= 0; drawn != notice.update {
					t.Fatalf("%s: update notice drawn = %v, want %v", name, drawn, notice.update)
				}

				top, left := lastCellOf(content, "╭")
				if top < 0 {
					t.Fatalf("%s: the card has no top border", name)
				}
				corner := strings.Index(rows[top], "╮")
				right := w - ansi.StringWidth(rows[top][:corner]) - 1
				if d := left - right; d < -1 || d > 1 {
					t.Errorf("%s: card margins %d (left) and %d (right) differ by more than one", name, left, right)
				}

				first, last := -1, -1
				for i, row := range rows[:h-1] {
					if strings.TrimSpace(row) != "" {
						if first < 0 {
							first = i
						}
						last = i
					}
				}
				above, below := first, h-1-(last+1)
				if d := above - below; d < -1 || d > 1 {
					t.Errorf("%s: %d blank rows above the block and %d below it", name, above, below)
				}
				if !strings.Contains(rows[first], "███") {
					t.Errorf("%s: the block should start with the logo: %q", name, rows[first])
				}

				footer := rows[h-1]
				if !strings.Contains(footer, "enter: select") {
					t.Fatalf("%s: the key hints are not on the last row: %q", name, footer)
				}
				if l, r := blankMargins(footer); l-r < -1 || l-r > 1 {
					t.Errorf("%s: footer margins %d and %d", name, l, r)
				}
			}
		}
	}
}

// TestChoiceSubtitleSitsUnderLogo draws who is signed in right under the
// logo, which it belongs with, and keeps one blank row between it and the
// notice below, also when a short screen leaves the logo out.
func TestChoiceSubtitleSitsUnderLogo(t *testing.T) {
	const subtitle = "Ada Lovelace · ada@matcha.email"
	lastLogoLine := homeScreenLogo.lines[len(homeScreenLogo.lines)-1]
	draw := func(w, h int) (content string, row int) {
		t.Helper()
		c := newTestChoice(t, w, h)
		c.keybindWarnings = nil
		c.SetAccounts([]config.Account{{Name: "Ada Lovelace", Email: "ada@matcha.email"}})
		content = c.View().Content
		row = rowOf(content, subtitle)
		if row < 0 {
			t.Fatalf("%dx%d: the subtitle is not drawn", w, h)
		}
		rows := strippedRows(content)
		if strings.TrimSpace(rows[row+1]) != "" || !strings.Contains(rows[row+2], "Update available") {
			t.Errorf("%dx%d: want one blank row between the subtitle and the notice:\n%s", w, h, strings.Join(rows[row:row+3], "\n"))
		}
		return content, row
	}

	content, row := draw(120, 36)
	logo := rowOf(content, lastLogoLine)
	if logo < 0 {
		t.Fatal("120x36: the logo is not drawn")
	}
	if row != logo+1 {
		t.Errorf("120x36: the subtitle is on row %d, want %d, right under the logo's last row", row, logo+1)
	}

	if content, _ := draw(80, 16); rowOf(content, lastLogoLine) >= 0 {
		t.Error("80x16: the logo should be left out")
	}
}

// TestChoiceNoticeHangingIndent draws a notice as a callout: its glyph, then
// its text, which wraps under itself rather than under the glyph, every line
// within the card's width.
func TestChoiceNoticeHangingIndent(t *testing.T) {
	c := newTestChoice(t, 80, 24)
	c.keybindWarnings = nil
	c.LatestVersion = "v10.20.30-beta.4+build.20261204" // a long update notice
	c.CurrentVersion = "v9.8.7-dev+local.checkout"
	l := c.layout()
	if len(l.notices) < 3 {
		t.Fatalf("the update notice takes %d lines, want at least 3: %q", len(l.notices), l.notices)
	}
	if !strings.HasPrefix(l.notices[0], "↑ Update available") {
		t.Errorf("the first line %q does not start with the update glyph and a space", l.notices[0])
	}
	rows := strippedRows(c.View().Content)
	for i, line := range l.notices {
		if w := ansi.StringWidth(line); w > l.cardW {
			t.Errorf("line %d %q is %d cells wide, more than the card's %d", i, line, w, l.cardW)
		}
		if i > 0 && (!strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ")) {
			t.Errorf("continuation line %d %q is not indented under the text", i, line)
		}
		want := strings.Repeat(" ", l.noticeX) + strings.TrimRight(line, " ")
		if got := strings.TrimRight(rows[l.noticeY+i], " "); got != want {
			t.Errorf("line %d is drawn as\n%q, want\n%q", i, got, want)
		}
	}
}

// TestChoiceDropsDecorationFirst leaves out the logo, then the subtitle,
// then gaps and notice lines on short screens, but keeps every entry and
// the footer.
func TestChoiceDropsDecorationFirst(t *testing.T) {
	cases := []struct {
		height             int
		logo, subtitle     bool
		notice, noticeFull bool
	}{
		{height: 30, logo: true, subtitle: true, notice: true, noticeFull: true},
		{height: 16, logo: false, subtitle: true, notice: true, noticeFull: true},
		{height: 9, logo: false, subtitle: false, notice: true, noticeFull: false},
		{height: 6, logo: false, subtitle: false, notice: false},
	}
	for _, tc := range cases {
		c := newTestChoice(t, 80, tc.height)
		c.SetAccounts([]config.Account{{Name: "Ada", Email: "ada@matcha.email"}})
		content := c.View().Content
		name := fmt.Sprintf("80x%d", tc.height)
		assertFillsScreen(t, name, content, 80, tc.height)
		has := func(s string) bool { return rowOf(content, s) >= 0 }
		if has("███") != tc.logo {
			t.Errorf("%s: logo drawn = %v, want %v", name, !tc.logo, tc.logo)
		}
		if has("Ada · ada@matcha.email") != tc.subtitle {
			t.Errorf("%s: subtitle drawn = %v, want %v", name, !tc.subtitle, tc.subtitle)
		}
		if has("Update available") != tc.notice {
			t.Errorf("%s: notice drawn = %v, want %v", name, !tc.notice, tc.notice)
		}
		if tc.notice && has("upgrade") != tc.noticeFull { // the notice's last word
			t.Errorf("%s: whole notice drawn = %v, want %v", name, !tc.noticeFull, tc.noticeFull)
		}
		for _, label := range []string{"View Inbox", "Compose Email", "Plugin Marketplace", "Settings"} {
			if !has(label) {
				t.Errorf("%s: entry %q is not drawn", name, label)
			}
		}
		if !strings.Contains(strippedRows(content)[tc.height-1], "enter: select") {
			t.Errorf("%s: the footer is not on the last row", name)
		}
	}
}

// TestChoiceSubtitleShowsAccounts shows who is signed in under the logo.
func TestChoiceSubtitleShowsAccounts(t *testing.T) {
	testhome.Use(t, t.TempDir())
	cases := []struct {
		accounts []config.Account
		want     string
	}{
		{nil, ""},
		{[]config.Account{{Name: "Ada Lovelace", Email: "ada@matcha.email"}}, "Ada Lovelace · ada@matcha.email"},
		{[]config.Account{{Email: "login@matcha.email", FetchEmail: "ada@matcha.email"}}, "ada@matcha.email"},
		{[]config.Account{{Email: "a@x.org"}, {Email: "b@y.org"}, {Email: "c@z.org"}}, "3 accounts"},
	}
	for _, tc := range cases {
		c := NewChoice()
		c.SetAccounts(tc.accounts)
		c = sizeChoice(c, 80, 24)
		content := c.View().Content
		if tc.want == "" {
			if c.subtitle != "" || c.layout().subtitleY >= 0 {
				t.Errorf("no accounts: subtitle %q drawn", c.subtitle)
			}
			continue
		}
		row := rowOf(content, tc.want)
		if row < 0 || row >= c.layout().cardY {
			t.Errorf("%d account(s): %q not drawn above the card (row %d)", len(tc.accounts), tc.want, row)
		}
	}
}

// TestChoiceHoverHighlightsRows highlights the entry under the pointer
// without moving the cursor, and reports a change only when the drawing
// changes.
func TestChoiceHoverHighlightsRows(t *testing.T) {
	c := newTestChoice(t, 80, 24)
	l := c.layout()
	x, row2 := l.hitX+2, l.rowY+2

	if !c.Hover(x, row2) {
		t.Fatal("pointing at an entry must redraw it")
	}
	if got := c.hovered(c.layout()).entry; got != 2 {
		t.Fatalf("hovered entry = %d, want 2", got)
	}
	if got := c.PointerShape(); got != "pointer" {
		t.Errorf("pointer shape over an entry = %q, want pointer", got)
	}
	hoverBg := ansi.Style{}.BackgroundColor(ui.HoverBg).String()
	if rows := strings.Split(c.View().Content, "\n"); !strings.Contains(rows[row2], hoverBg) {
		t.Errorf("the hovered row is not painted with HoverBg: %q", rows[row2])
	}
	if c.Hover(x+5, row2) {
		t.Error("moving along the same row changes nothing")
	}
	if !c.Hover(0, 0) {
		t.Error("leaving the entry must redraw it")
	}
	if c.Hover(1, 0) {
		t.Error("moving over blank space changes nothing")
	}
	if got := c.PointerShape(); got != "" {
		t.Errorf("pointer shape over blank space = %q, want the default", got)
	}
	if c.Hover(x, l.rowY) {
		t.Error("pointing at the selected entry draws nothing new")
	}
	if got := c.PointerShape(); got != "pointer" {
		t.Errorf("pointer shape over the selected entry = %q, want pointer", got)
	}
	c.Hover(x, row2)
	if !c.Hover(-1, -1) {
		t.Error("the pointer leaving must clear the hover")
	}
	if got := c.hovered(c.layout()).entry; got != -1 {
		t.Errorf("hovered entry after leaving = %d, want none", got)
	}
	if c.cursor != 0 || rowOf(c.View().Content, selectionGlyph+" ") != l.rowY {
		t.Error("hover moved the cursor")
	}
}

// TestChoiceHoverHighlightsClickableHints lights up footer hints a click
// presses, and only those.
func TestChoiceHoverHighlightsClickableHints(t *testing.T) {
	c := newTestChoice(t, 120, 40)
	l := c.layout()
	for i, hint := range l.hints {
		x := l.footerX + l.hits[i].X0
		changed := c.Hover(x, l.footerY)
		clickable := hint.Press != ""
		if changed != clickable {
			t.Errorf("hint %q: Hover = %v, want %v", hint.Key, changed, clickable)
		}
		wantShape := ""
		if clickable {
			wantShape = "pointer"
		}
		if got := c.PointerShape(); got != wantShape {
			t.Errorf("hint %q: pointer shape %q, want %q", hint.Key, got, wantShape)
		}
		c.Hover(-1, -1)
	}
}

// TestChoiceFooterHintClickPressesKey dispatches a clicked hint's key as a
// HintPressMsg, so the root handles it (palette, quit) as if typed. The
// navigation and jump hints name no single key: a click on them does
// nothing (the navigation hint used to press up, jumping from the first
// entry to the last).
func TestChoiceFooterHintClickPressesKey(t *testing.T) {
	c := newTestChoice(t, 120, 40)
	content := c.View().Content
	footer := len(strippedRows(content)) - 1
	for _, key := range []string{config.Keybinds.Global.CommandPalette, kbKey(config.Keybinds.Global.Quit, keyCtrlC), keyEnter} {
		row, col := lastCellOf(content, key+":")
		if row != footer {
			t.Fatalf("hint %q not drawn on the footer row (row %d)", key, row)
		}
		_, cmd := c.Update(leftClick(col, row))
		if got := hintKey(t, cmd); got.String() != key {
			t.Errorf("clicking hint %q presses %q", key, got.String())
		}
	}
	for _, label := range []string{"1-4:", navArrowsLabel() + ":"} {
		row, col := lastCellOf(content, label)
		if row != footer {
			t.Fatalf("the %q hint is not drawn", label)
		}
		if _, cmd := c.Update(leftClick(col, row)); cmd != nil {
			t.Errorf("the %q hint names no single key: a click must do nothing", label)
		}
	}
}

// TestChoiceFooterKeepsQuitInSight drops the jump hint first when the footer
// does not fit (every row shows its digit anyway), so that how to quit and
// open the palette stays in sight, and clickable: in every language on an
// 80-column screen, and in English down to 63 columns.
func TestChoiceFooterKeepsQuitInSight(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	kb := config.Keybinds.Global
	quitKey := kbKey(kb.Quit, keyCtrlC)
	quit, palette := quitKey+": ", kb.CommandPalette+": "
	footer := func(width int) (Choice, string) {
		t.Helper()
		c := newTestChoice(t, width, 24)
		return c, c.View().Content
	}
	check := func(lang string, width int) {
		t.Helper()
		c, content := footer(width)
		got := strippedRows(content)[23]
		if !strings.Contains(got, quit) || !strings.Contains(got, palette) {
			t.Errorf("%s, %d columns: footer %q lacks the quit or palette hint", lang, width, got)
			return
		}
		if strings.Contains(got, hintEllipsis) {
			t.Errorf("%s, %d columns: footer %q dropped more than the jump hint", lang, width, got)
		}
		row, col := lastCellOf(content, quit)
		_, cmd := c.Update(leftClick(col, row))
		if cmd == nil {
			t.Errorf("%s, %d columns: clicking the quit hint does nothing", lang, width)
		} else if msg, ok := cmd().(HintPressMsg); !ok || msg.Key.String() != quitKey {
			t.Errorf("%s, %d columns: clicking the quit hint yields %#v", lang, width, cmd())
		}
	}
	for _, lang := range i18n.GetManager().AvailableLanguages() {
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		check(lang, 80)
	}
	if err := i18n.GetManager().SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{74, 63} {
		check("en", width)
		if _, content := footer(width); strings.Contains(strippedRows(content)[23], "1-4: ") {
			t.Errorf("%d columns: the footer keeps the jump hint it has no room for", width)
		}
	}
	if _, content := footer(75); !strings.Contains(strippedRows(content)[23], "1-4: jump") {
		t.Error("the jump hint should be drawn while every hint fits")
	}
}

// TestChoiceDigitKeysOpenEntries opens the entry a digit numbers, with and
// without the Drafts entry (the menu order is fixed: demo tapes rely on it).
func TestChoiceDigitKeysOpenEntries(t *testing.T) {
	testhome.Use(t, t.TempDir())
	check := func(name string, want []tea.Msg) {
		t.Helper()
		c := sizeChoice(NewChoice(), 80, 24)
		for i, msg := range want {
			model, cmd := c.Update(typedKey(t, strconv.Itoa(i+1)))
			if cmd == nil {
				t.Errorf("%s: key %d opens nothing, want %T", name, i+1, msg)
				continue
			}
			if got := cmd(); got != msg {
				t.Errorf("%s: key %d opens %T, want %T", name, i+1, got, msg)
				continue
			}
			if got := model.(Choice).cursor; got != i {
				t.Errorf("%s: key %d left the cursor on %d", name, i+1, got)
			}
		}
		if _, cmd := c.Update(typedKey(t, strconv.Itoa(len(want)+1))); cmd != nil {
			t.Errorf("%s: a digit past the last entry must do nothing", name)
		}
	}
	check("without drafts", []tea.Msg{GoToInboxMsg{}, GoToSendMsg{}, GoToMarketplaceMsg{}, GoToSettingsMsg{}})

	if err := config.SaveDraft(config.Draft{ID: "d1", Subject: "hello"}); err != nil {
		t.Fatal(err)
	}
	check("with drafts", []tea.Msg{GoToInboxMsg{}, GoToSendMsg{}, GoToDraftsMsg{}, GoToMarketplaceMsg{}, GoToSettingsMsg{}})
}

// TestChoiceLeavesGlobalKeysToTheRoot does not swallow the keys the root
// handles: the palette, quit and ctrl+c.
func TestChoiceLeavesGlobalKeysToTheRoot(t *testing.T) {
	c := newTestChoice(t, 80, 24)
	for _, key := range []string{"ctrl+k", "q", "ctrl+c"} {
		model, cmd := c.Update(typedKey(t, key))
		if cmd != nil || model.(Choice).cursor != c.cursor {
			t.Errorf("%s: the home screen acted on a key the root owns", key)
		}
	}
}

// TestChoiceWheelWraps moves the cursor one entry per wheel step, wrapping
// around both ends.
func TestChoiceWheelWraps(t *testing.T) {
	c := newTestChoice(t, 80, 24)
	model, _ := c.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if got, want := model.(Choice).cursor, len(c.entries)-1; got != want {
		t.Fatalf("wheel up from the first entry: cursor %d, want %d", got, want)
	}
	model, _ = model.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if got := model.(Choice).cursor; got != 0 {
		t.Fatalf("wheel down from the last entry: cursor %d, want 0", got)
	}
}

// TestChoiceZeroValueDoesNotPanic keeps a zero Choice (no pointer state, no
// entries) usable.
func TestChoiceZeroValueDoesNotPanic(t *testing.T) {
	var c Choice
	if c.Hover(3, 3) {
		t.Error("a zero Choice has no hover to change")
	}
	if got := c.PointerShape(); got != "" {
		t.Errorf("pointer shape %q, want the default", got)
	}
	c.View()
	c.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	c.Update(leftClick(1, 1))
	c.Update(typedKey(t, "down"))
	c.Update(typedKey(t, keyEnter))
	sizeChoice(c, 80, 24).View()
}

// TestChoiceLogoGradient paints the default logo column by column from
// AccentDark to Accent, while a plugin banner keeps its own single color
// and is cut to the screen.
func TestChoiceLogoGradient(t *testing.T) {
	c := newTestChoice(t, 80, 24)
	logo := homeScreenLogo
	colors := logoGradient(logo.width)
	rows := strings.Split(c.View().Content, "\n")
	row := rowOf(c.View().Content, "███╗")
	if row < 0 || row+len(logo.lines) > len(rows) {
		t.Fatal("the logo is not drawn")
	}
	drawn := strings.Join(rows[row:row+len(logo.lines)], "\n") // the first line is a cell shorter than the rest
	for _, col := range []int{0, len(colors) - 1} {
		sgr := ansi.Style{}.ForegroundColor(colors[col]).String()
		if !strings.Contains(drawn, sgr) {
			t.Errorf("logo column %d is not drawn in its gradient color", col)
		}
	}

	old := uiProvider
	t.Cleanup(func() { uiProvider = old })
	uiProvider = &stubUIProvider{banner: strings.Repeat("B", 100) + "\nBANNER"}
	content := c.View().Content
	assertFillsScreen(t, "wide banner", content, 80, 24)
	row = rowOf(content, "BBBB")
	if row < 0 {
		t.Fatal("the banner is not drawn")
	}
	want := ansi.Truncate(strings.Split(renderLogo(choiceLogo), "\n")[0], 80, "")
	if got := strings.Split(content, "\n")[row]; !strings.Contains(got, want) {
		t.Errorf("the banner is not drawn as renderLogo styles it:\n got %q\nwant %q", got, want)
	}
}

// TestLogoMeasuredUnstyledIsWhatRenderDraws checks that a logo block measured
// as plain text, as the layout hover runs on every pointer move does, is
// exactly what render draws: as many lines, none wider than measured, and a
// banner drawn as renderLogo styles it, also after the banner changed.
func TestLogoMeasuredUnstyledIsWhatRenderDraws(t *testing.T) {
	banners := []string{
		"MATCHA",
		"\n\n  wide line  \n\tTAB\nx\n\n",
		"crlf\r\nline two\r\n",
		"日本語のバナー\nascii",
		"\x1b[1mbold\x1b[0m banner",
	}
	logos := make([]homeLogo, 0, 2+len(banners))
	logos = append(logos, homeScreenLogo, loadingScreenLogo)
	for _, text := range banners {
		logos = append(logos, bannerLogo(text))
	}
	for i, logo := range logos {
		for _, width := range []int{logo.width + 1, logo.width, logo.width - 3, 1} {
			fitted := logo.fit(width)
			drawn := fitted.render()
			if len(drawn) != len(fitted.lines) {
				t.Errorf("logo %d, %d columns: %d lines measured, %d drawn", i, width, len(fitted.lines), len(drawn))
			}
			if w := linesWidth(drawn); w > fitted.width || fitted.width > max(0, width) {
				t.Errorf("logo %d, %d columns: measured %d cells wide, drawn %d", i, width, fitted.width, w)
			}
		}
	}

	old := uiProvider
	t.Cleanup(func() { uiProvider = old })
	for _, text := range append(banners, banners[0]) {
		uiProvider = &stubUIProvider{banner: text}
		want := trimBlankLines(strings.Split(renderLogo(choiceLogo), "\n"))
		if got := logoFor(homeScreenLogo).render(); !reflect.DeepEqual(got, want) {
			t.Errorf("banner %q is drawn as\n%q\nrenderLogo styles it\n%q", text, got, want)
		}
	}
}

// TestAccountCountIsTranslatedInEveryLocale checks the subtitle's account
// count has plural forms in every locale.
func TestAccountCountIsTranslatedInEveryLocale(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	type locale struct {
		Language string `json:"language"`
		Messages struct {
			Choice struct {
				AccountCount map[string]string `json:"account_count"`
			} `json:"choice"`
		} `json:"messages"`
	}
	var english map[string]string
	locales := make([]locale, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l locale
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if l.Language == "en" {
			english = l.Messages.Choice.AccountCount
		}
		locales = append(locales, l)
	}
	for _, l := range locales {
		other := l.Messages.Choice.AccountCount["other"]
		switch {
		case !strings.Contains(other, "{count}"):
			t.Errorf("%s: choice.account_count.other = %q, want a {count} placeholder", l.Language, other)
		case l.Language != "en" && other == english["other"]:
			t.Errorf("%s: choice.account_count is not translated", l.Language)
		}
	}
	if got := tn("choice.account_count", 2, nil); got != "2 accounts" {
		t.Errorf("choice.account_count for 2 = %q", got)
	}
}

// TestStatusCentredWhenSized centres the loading screen's logo and spinner
// line once the size is known, and keeps the old look until then.
func TestStatusCentredWhenSized(t *testing.T) {
	const message = "Fetching email content..."
	if unsized := NewStatus(message).View().Content; !strings.HasPrefix(unsized, renderLogo(asciiLogo)+"\n   ") {
		t.Errorf("unsized status changed its look: %q", unsized)
	}
	for _, size := range [][2]int{{80, 24}, {120, 36}, {30, 6}} {
		w, h := size[0], size[1]
		name := fmt.Sprintf("%dx%d", w, h)
		model, _ := NewStatus(message).Update(tea.WindowSizeMsg{Width: w, Height: h})
		content := model.(Status).View().Content
		assertFillsScreen(t, name, content, w, h)
		rows := strippedRows(content)
		spin := rowOf(content, message)
		if spin < 0 {
			t.Fatalf("%s: the message is not drawn", name)
		}
		if l, r := blankMargins(rows[spin]); l-r < -1 || l-r > 1 {
			t.Errorf("%s: spinner line margins %d and %d", name, l, r)
		}
		first := spin
		for i, row := range rows {
			if strings.TrimSpace(row) != "" {
				first = i
				break
			}
		}
		if above, below := first, h-1-spin; above-below < -1 || above-below > 1 {
			t.Errorf("%s: %d blank rows above and %d below", name, above, below)
		}
		if logo := rowOf(content, `\__,_/`); h >= 10 && (logo < 0 || logo >= spin) {
			t.Errorf("%s: the logo is not drawn above the spinner", name)
		}
	}
}
