package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// numberedLines returns n lines "line 0" … "line n-1".
func numberedLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i)
	}
	return strings.Join(lines, "\n")
}

// composerWithAttachments returns a composer sized w x h with two real
// attachments, a.txt and b.txt.
func composerWithAttachments(t *testing.T, w, h int) *Composer {
	t.Helper()
	dir := t.TempDir()
	names := []string{"a.txt", "b.txt"}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	c := newSizedComposer(w, h)
	c.addAttachments(paths)
	return c
}

// Hover only restyles: wherever the pointer goes, the rows, their widths
// and the click targets stay the same (only an attachment chip's reserved ✕
// cell fills in), focus does not move, and Hover reports a change only when
// the pointer moves onto another element.
func TestComposerHoverOnlyRestyles(t *testing.T) {
	c := composerWithAttachments(t, 100, 30)
	c.SetShowCcBcc(false)
	plain := func() []string {
		return strings.Split(strings.ReplaceAll(ansi.Strip(c.View().Content), "✕", " "), "\n")
	}
	rows := plain()
	hits := slices.Clone(c.rowHits)
	focus := c.focusIndex
	changes := 0
	for y := range 30 {
		for x := range 100 {
			if !c.Hover(x, y) {
				continue
			}
			changes++
			if got := plain(); !slices.Equal(got, rows) {
				t.Fatalf("hover at (%d,%d) changed the text:\n%s", x, y, strings.Join(got, "\n"))
			}
			if !reflect.DeepEqual(c.rowHits, hits) {
				t.Fatalf("hover at (%d,%d) changed the click targets", x, y)
			}
		}
	}
	if changes == 0 {
		t.Fatal("hovering never changed the frame")
	}
	if c.focusIndex != focus {
		t.Fatalf("hover moved focus from %d to %d", focus, c.focusIndex)
	}
	c.Hover(-1, -1)
	if got := c.hoverStyleTarget(); got != noHover {
		t.Fatalf("leaving left %+v hovered", got)
	}
	if c.Hover(-1, -1) {
		t.Fatal("leaving twice reported a change")
	}
}

// Hover reports true only when the pointer moves onto another element, and
// the element under it is drawn differently.
func TestComposerHoverSendButton(t *testing.T) {
	c := newSizedComposer(100, 30)
	rows := composerRows(t, c)
	y := rowWith(t, rows, sendLabel())
	x := columnOf(rows[y], sendLabel())
	idle := c.View().Content
	if !c.Hover(x, y) {
		t.Fatal("moving onto Send must change the frame")
	}
	if c.View().Content == idle {
		t.Fatal("hovered Send looks the same as idle")
	}
	if c.Hover(x+1, y) {
		t.Fatal("moving within Send must not change the frame")
	}
	if got := c.PointerShape(); got != "pointer" {
		t.Fatalf("pointer shape over Send = %q, want pointer", got)
	}
	if !c.Hover(-1, -1) {
		t.Fatal("leaving Send must change the frame")
	}
	if got := c.PointerShape(); got != "" {
		t.Fatalf("pointer shape after leaving = %q, want default", got)
	}
}

// cellBackground returns the background color of cell x of a styled row,
// nil when the cell has none.
func cellBackground(row string, x int) color.Color {
	canvas := lipgloss.NewCanvas(ansi.StringWidth(row), 1)
	canvas.Compose(lipgloss.NewLayer(row))
	if cell := canvas.CellAt(x, 0); cell != nil {
		return cell.Style.Bg
	}
	return nil
}

// Hovering an envelope row shades its whole label cell, the full gutter
// span however short the label is, and nothing else of the row.
func TestComposerLabelHoverShadesTheGutter(t *testing.T) {
	c := newSizedComposer(100, 30) // To has focus
	rows := composerRows(t, c)
	label := i18nT("email_view.cc")
	y := rowWith(t, rows, label+"  ")
	labelEnd := columnOf(rows[y], label+"  ") + ansi.StringWidth(label)
	gutterX := labelEnd - composerGutterWidth()
	if ansi.StringWidth(label) >= composerGutterWidth() {
		t.Fatalf("%q fills the gutter: the test needs a shorter label", label)
	}
	if !c.Hover(labelEnd-1, y) {
		t.Fatal("hovering the Cc row must change the frame")
	}
	row := strings.Split(c.View().Content, "\n")[y]
	for x := gutterX - 1; x < labelEnd+composerLabelGap; x++ {
		bg := cellBackground(row, x)
		shaded := bg != nil && rgb(bg) == rgb(ui.HoverBg)
		if want := x >= gutterX && x < labelEnd; shaded != want {
			t.Errorf("cell %d of the hovered Cc row: shaded %v, want %v (the gutter is %d-%d)", x, shaded, want, gutterX, labelEnd-1)
		}
	}
}

// Hover reports a change exactly when the frame changes. An element drawn
// selected or focused already wears its strongest look, so the pointer
// coming onto it changes nothing and Hover says so, while its unselected
// neighbours light up.
func TestComposerHoverOverSelectedChangesNothing(t *testing.T) {
	pgp := []config.Account{{ID: "a1", Email: "x@example.com", PGPPublicKey: "/k"}}
	withSuggestions := func(t *testing.T) *Composer {
		c := newSizedComposer(100, 30)
		c.toInput.SetValue("bo")
		c.suggestions = []config.Contact{{Name: "Bob", Email: "bob@example.com"}, {Name: "Bobby", Email: "bobby@example.com"}}
		c.showSuggestions = true
		return c
	}
	withSpelling := func(t *testing.T) *Composer {
		c := newSizedComposer(100, 30)
		c.setFocusTo(focusBody)
		c.SetBody("helo")
		c.spellShow, c.spellSuggestions = true, []string{"hello", "help"}
		c.spellWord, c.spellWordOnLine, c.spellWordLineStart, c.spellWordLineEnd = "helo", 0, 0, 4
		return c
	}
	focused := func(f int, c *Composer) *Composer {
		c.setFocusTo(f)
		return c
	}
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T) *Composer
		needle string // drawn on the element to hover
		change bool
	}{
		{"selected attachment", func(t *testing.T) *Composer { return focused(focusAttachment, composerWithAttachments(t, 100, 30)) }, "a.txt", false},
		{"other attachment", func(t *testing.T) *Composer { return focused(focusAttachment, composerWithAttachments(t, 100, 30)) }, "b.txt", true},
		{"focused + Attach", func(t *testing.T) *Composer { return focused(focusAttachment, newSizedComposer(100, 30)) }, "+ " + i18nT("composer.attach"), false},
		{"+ Attach", func(t *testing.T) *Composer { return newSizedComposer(100, 30) }, "+ " + i18nT("composer.attach"), true},
		{"focused toggle", func(t *testing.T) *Composer {
			c := NewComposerWithAccounts(pgp, "a1", "", "", "", false)
			c.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
			return focused(focusSignPGP, c)
		}, cryptoLabel("composer.sign_with", "PGP"), false},
		{"focused Send", func(t *testing.T) *Composer { return focused(focusSend, newSizedComposer(100, 30)) }, sendLabel(), false},
		{"focused field", func(t *testing.T) *Composer { return newSizedComposer(100, 30) }, i18nT("email_view.to") + "  ", false},
		{"other field", func(t *testing.T) *Composer { return newSizedComposer(100, 30) }, i18nT("email_view.subject") + "  ", true},
		// Too narrow for the label gutter: a field row has no hover look.
		{"field without its label", func(t *testing.T) *Composer {
			c := newSizedComposer(22, 12)
			c.subjectInput.SetValue("Hello")
			return c
		}, "Hello", false},
		{"collapsed signature", func(t *testing.T) *Composer { return newSizedComposer(100, 30) }, signatureLink(), true},
		// Too narrow for the signature's link: nothing to light up.
		{"signature without its link", func(t *testing.T) *Composer { return newSizedComposer(22, 12) }, "Your email", false},
		{"selected suggestion", withSuggestions, "bob@example.com", false},
		{"other suggestion", withSuggestions, "bobby@example.com", true},
		{"selected spelling", withSpelling, "hello", false},
		{"other spelling", withSpelling, "help", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.setup(t)
			rows := composerRows(t, c)
			before := c.View().Content
			y := rowWith(t, rows, tc.needle)
			changed := c.Hover(columnOf(rows[y], tc.needle)+1, y)
			if changed != tc.change {
				t.Errorf("Hover over %q reported a change: %v, want %v", tc.needle, changed, tc.change)
			}
			if redrawn := c.View().Content != before; redrawn != tc.change {
				t.Errorf("hovering %q changed the frame: %v, want %v", tc.needle, redrawn, tc.change)
			}
		})
	}
}

// The pointer turns into a text cursor over fields that take typing and a
// hand over links; a row a click can't focus keeps the default pointer.
func TestComposerPointerShape(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.SetShowCcBcc(false)
	rows := composerRows(t, c)
	cases := []struct {
		needle string
		dx     int
		want   string
	}{
		{"Subject", 12, "text"},
		{"Cc · Bcc", 1, "pointer"},
		{"From", 0, ""}, // a single account: nothing to switch
	}
	for _, tc := range cases {
		y := rowWith(t, rows, tc.needle)
		c.Hover(columnOf(rows[y], tc.needle)+tc.dx, y)
		if got := c.PointerShape(); got != tc.want {
			t.Errorf("pointer shape over %q = %q, want %q", tc.needle, got, tc.want)
		}
	}
	c.Hover(c.bodyX+2, c.bodyRow+1)
	if got := c.PointerShape(); got != "text" {
		t.Errorf("pointer shape over the body = %q, want text", got)
	}
}

// The body's scrollbar sits on the card's right border next to the body
// rows: the thumb shows the window's place in the text, a click on the
// track and a drag of the thumb scroll the body without moving the caret,
// and a pointer move without a button ends a drag whose release got lost.
func TestComposerBodyScrollbar(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.setFocusTo(focusBody)
	c.SetBody(numberedLines(60))
	rows := composerRows(t, c)
	const barX = 99 // the card's right border: it fills the width at 100 columns
	last := c.bodyRow + c.bodyH - 1
	for y := c.bodyRow; y <= last; y++ {
		if cell := string([]rune(rows[y])[barX]); cell != scrollTrackGlyph && cell != scrollThumbGlyph {
			t.Fatalf("row %d ends in %q, want the scrollbar", y, cell)
		}
	}
	if cell := string([]rune(rows[last])[barX]); cell != scrollThumbGlyph {
		t.Fatalf("with the caret at the end the thumb must touch the bottom, got %q", cell)
	}
	if hit, ok := c.hitAt(barX, c.bodyRow); !ok || hit.kind != hitScrollTrack {
		t.Fatalf("the scrollbar is not clickable: %+v %v", hit, ok)
	}

	line, col := c.bodyInput.Line(), c.bodyInput.Column()
	c.Update(tea.MouseClickMsg{X: barX, Y: c.bodyRow, Button: tea.MouseLeft})
	if c.bodyScroll != 0 {
		t.Fatalf("a click at the top of the track scrolled to %d, want 0", c.bodyScroll)
	}
	if !strings.Contains(composerRows(t, c)[c.bodyRow], "line 0") {
		t.Fatal("the first body row does not show the first line after scrolling to the top")
	}
	c.Update(tea.MouseMotionMsg{X: barX, Y: last, Button: tea.MouseLeft})
	if c.bodyScroll != c.maxBodyScroll() {
		t.Fatalf("dragging the thumb to the bottom scrolled to %d, want %d", c.bodyScroll, c.maxBodyScroll())
	}
	c.Update(tea.MouseReleaseMsg{X: barX, Y: last, Button: tea.MouseLeft})
	if c.bodyBar.Dragging() {
		t.Fatal("the release did not end the drag")
	}
	if c.bodyInput.Line() != line || c.bodyInput.Column() != col {
		t.Fatal("scrolling with the scrollbar moved the caret")
	}

	// Pointer motion without a button ends a drag whose release got lost.
	// Over the bar the thumb stays lit, so the frame stays as it was; off
	// it the thumb dims.
	c.Update(tea.MouseClickMsg{X: barX, Y: last, Button: tea.MouseLeft})
	if c.Hover(barX, last) || c.bodyBar.Dragging() {
		t.Fatal("a move over the bar must end the drag and change nothing drawn")
	}
	c.Update(tea.MouseClickMsg{X: barX, Y: last, Button: tea.MouseLeft})
	if !c.Hover(c.bodyX, last) || c.bodyBar.Dragging() {
		t.Fatal("a move off the bar must end the drag and dim the thumb")
	}
}

// The body window follows the caret when it moves, but not on messages that
// leave it in place (such as cursor blinks), so a wheel scroll stays until
// the user types.
func TestComposerBodyWindowFollowsCaret(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.setFocusTo(focusBody)
	c.SetBody(numberedLines(60))
	_ = c.View()
	bottom := c.bodyScroll
	if bottom == 0 || bottom != c.maxBodyScroll() {
		t.Fatalf("a new text should show its end (the caret), got offset %d of %d", bottom, c.maxBodyScroll())
	}
	for range 4 {
		c.Update(tea.MouseWheelMsg{X: c.bodyX, Y: c.bodyRow, Button: tea.MouseWheelUp})
	}
	_ = c.View()
	scrolled := c.bodyScroll
	if scrolled != bottom-4*composerWheelRows {
		t.Fatalf("four wheel notches scrolled to %d, want %d", scrolled, bottom-4*composerWheelRows)
	}
	c.Update(tea.FocusMsg{}) // reaches the body editor without moving the caret
	_ = c.View()
	if c.bodyScroll != scrolled {
		t.Fatalf("a message that keeps the caret moved the window from %d to %d", scrolled, c.bodyScroll)
	}
	c.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	_ = c.View()
	if c.bodyScroll != bottom {
		t.Fatalf("typing should bring the caret back into view: offset %d, want %d", c.bodyScroll, bottom)
	}
}

// A click in the body focuses it and puts the caret where the click landed,
// in a scrolled window too.
func TestComposerBodyClickPlacesCaret(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.SetBody("first line\nsecond line\nthird line")
	_ = c.View()
	c.Update(tea.MouseClickMsg{X: c.bodyX + 3, Y: c.bodyRow + 1, Button: tea.MouseLeft})
	if c.focusIndex != focusBody {
		t.Fatalf("a click in the body focused %d", c.focusIndex)
	}
	if c.bodyInput.Line() != 1 || c.bodyInput.Column() != 3 {
		t.Fatalf("caret at %d:%d, want 1:3", c.bodyInput.Line(), c.bodyInput.Column())
	}

	c.SetBody(numberedLines(60))
	_ = c.View()
	c.Update(tea.MouseWheelMsg{X: c.bodyX, Y: c.bodyRow, Button: tea.MouseWheelUp})
	_ = c.View()
	c.Update(tea.MouseClickMsg{X: c.bodyX + 50, Y: c.bodyRow + 2, Button: tea.MouseLeft})
	want := c.bodyScroll + 2
	if c.bodyInput.Line() != want || c.bodyInput.Column() != len("line "+strconv.Itoa(want)) {
		t.Fatalf("caret at %d:%d, want the end of line %d", c.bodyInput.Line(), c.bodyInput.Column(), want)
	}
}

// Attachments are chips: a click on one selects it, its ✕ (shown under the
// pointer) removes it, and "+ Attach" opens the file picker.
func TestComposerAttachmentChips(t *testing.T) {
	c := composerWithAttachments(t, 100, 30)
	rows := composerRows(t, c)
	y := rowWith(t, rows, "b.txt")
	x := columnOf(rows[y], "b.txt")

	c.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if c.focusIndex != focusAttachment || c.attachmentCursor != 1 {
		t.Fatalf("clicking b.txt: focus %d cursor %d, want %d and 1", c.focusIndex, c.attachmentCursor, focusAttachment)
	}

	c.Hover(columnOf(rows[y], "a.txt"), y)
	rows = composerRows(t, c)
	_, rest, found := strings.Cut(rows[y], "a.txt")
	beforeMark, _, marked := strings.Cut(rest, "✕")
	if !found || !marked {
		t.Fatalf("hovering a.txt shows no ✕: %q", rows[y])
	}
	removeX := columnOf(rows[y], "a.txt") + ansi.StringWidth("a.txt"+beforeMark)
	c.Update(tea.MouseClickMsg{X: removeX, Y: y, Button: tea.MouseLeft})
	if len(c.attachmentPaths) != 1 || filepath.Base(c.attachmentPaths[0]) != "b.txt" {
		t.Fatalf("clicking a.txt's ✕ left %v", c.attachmentPaths)
	}
	if c.attachmentCursor != 0 {
		t.Fatalf("the cursor should stay on b.txt, now at index %d", c.attachmentCursor)
	}

	c.setFocusTo(focusTo)
	rows = composerRows(t, c)
	label := "+ " + i18nT("composer.attach")
	y = rowWith(t, rows, label)
	_, cmd := c.Update(tea.MouseClickMsg{X: columnOf(rows[y], label), Y: y, Button: tea.MouseLeft})
	if c.focusIndex != focusAttachment {
		t.Fatalf("+ Attach focused %d, want the attachments", c.focusIndex)
	}
	if !cmdYields[GoToFilePickerMsg](cmd) {
		t.Fatal("+ Attach did not open the file picker")
	}
}

// While an attachment chip's ✕ is hidden (the chip is neither selected nor
// under the pointer, here after typing hid the pointer), a click on its
// cell is a click on the chip: it selects the attachment and removes
// nothing. Once the ✕ shows, a click on it removes the attachment.
func TestComposerHiddenRemoveMarkSelectsTheChip(t *testing.T) {
	c := composerWithAttachments(t, 100, 30)
	rows := composerRows(t, c)
	y := rowWith(t, rows, "a.txt")
	c.Hover(columnOf(rows[y], "a.txt"), y)
	rows = composerRows(t, c)
	_, rest, _ := strings.Cut(rows[y], "a.txt")
	beforeMark, _, marked := strings.Cut(rest, "✕")
	if !marked {
		t.Fatalf("hovering a.txt shows no ✕: %q", rows[y])
	}
	removeX := columnOf(rows[y], "a.txt") + ansi.StringWidth("a.txt"+beforeMark)
	c.Hover(removeX, y)
	composerRows(t, c)
	c.Hover(-1, -1) // a key press hides the pointer
	if rows = composerRows(t, c); strings.Contains(rows[y], "✕") {
		t.Fatalf("with no chip selected or hovered a ✕ is drawn: %q", rows[y])
	}

	c.Update(tea.MouseClickMsg{X: removeX, Y: y, Button: tea.MouseLeft})
	if len(c.attachmentPaths) != 2 {
		t.Fatalf("a click where no ✕ was drawn removed an attachment: %v", c.attachmentPaths)
	}
	if c.focusIndex != focusAttachment || c.attachmentCursor != 0 {
		t.Fatalf("the click should select a.txt: focus %d cursor %d", c.focusIndex, c.attachmentCursor)
	}
	if rows = composerRows(t, c); !strings.Contains(rows[y], "✕") {
		t.Fatalf("the selected chip shows no ✕: %q", rows[y])
	}
	c.Update(tea.MouseClickMsg{X: removeX, Y: y, Button: tea.MouseLeft})
	if len(c.attachmentPaths) != 1 || filepath.Base(c.attachmentPaths[0]) != "b.txt" {
		t.Fatalf("a click on the ✕ drawn left %v", c.attachmentPaths)
	}
}

// attachSizedFiles attaches files of the given names to c, size bytes each.
func attachSizedFiles(t *testing.T, c *Composer, size int, names ...string) {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, 0, len(names))
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	c.addAttachments(paths)
}

// Attachment chips cut a long file name in its middle, keeping the end of
// the name and its extension, which tell files apart, and never cut the
// size, which a cut turns into another size. When the names would keep too
// little, each chip gets a row of its own instead of sharing one.
func TestComposerChipsKeepNamesApartAndSizesWhole(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int
		split bool
	}{
		{"reply split at 100x30", 100, 30, true},
		{"reply split at 90x30", 90, 30, true},
		{"composer at 45x30", 45, 30, false},
		{"composer at 70x30", 70, 30, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c *Composer
			var screen func() string
			if tc.split {
				rs, composer := newReplySplit(config.SplitPaneHorizontal, tc.w, tc.h, 1)
				c, screen = composer, func() string { return rs.View().Content }
			} else {
				c = newSizedComposer(tc.w, tc.h)
				screen = func() string { return c.View().Content }
			}
			attachSizedFiles(t, c, 123494, "IMG_2041.jpg", "IMG_2042.jpg")
			drawn := ansi.Strip(screen())
			for _, end := range []string{"41.jpg · 120.6 KB", "42.jpg · 120.6 KB"} {
				if !strings.Contains(drawn, end) {
					t.Errorf("no chip ends in %q:\n%s", end, drawn)
				}
			}
		})
	}
}

// Chips that do not fit on one row wrap onto more rows. The crypto toggles
// stay together at the right end of the last row, or of a row of their own
// when the last row has no room left for them, and a click on a chip of a
// wrapped row lands on that chip.
func TestComposerChipsWrap(t *testing.T) {
	dir := t.TempDir()
	names := []string{"quarterly-report-final.pdf", "meeting-notes-march.txt", "budget-forecast-2027.xlsx"}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	pgpOnly := config.Account{ID: "a1", Email: "x@example.com", PGPPublicKey: "/k"}
	both := pgpOnly
	both.SMIMECert, both.SMIMEKey = "/c", "/k"
	for _, tc := range []struct {
		name   string
		acc    config.Account
		ownRow bool
	}{{"PGP", pgpOnly, false}, {"S/MIME and PGP", both, true}} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewComposerWithAccounts([]config.Account{tc.acc}, "a1", "", "", "", false)
			c.Update(tea.WindowSizeMsg{Width: 70, Height: 30})
			c.addAttachments(paths)
			rows := composerRows(t, c)
			first, third := rowWith(t, rows, composerIconAttachment), rowWith(t, rows, "budget")
			attach := rowWith(t, rows, "+ "+i18nT("composer.attach"))
			if third <= first || attach != third {
				t.Fatalf("the chips should wrap: first chip row %d, third chip row %d, + Attach row %d:\n%s", first, third, attach, strings.Join(rows, "\n"))
			}
			lock := rowWith(t, rows, composerIconSecurity)
			if got := lock != attach; got != tc.ownRow || lock < attach {
				t.Fatalf("the crypto chips are on row %d, + Attach on row %d; want a row of their own: %v:\n%s", lock, attach, tc.ownRow, strings.Join(rows, "\n"))
			}
			// The last toggle ends at the right margin, before the border.
			if !strings.HasSuffix(rows[lock], "○  │") {
				t.Fatalf("the crypto chips are not right-aligned: %q", rows[lock])
			}

			label := cryptoLabel("composer.sign_with", "PGP")
			c.Update(tea.MouseClickMsg{X: columnOf(rows[lock], label), Y: lock, Button: tea.MouseLeft})
			if !c.signPGP || c.focusIndex != focusSignPGP {
				t.Fatalf("a click on %q: signPGP %v, focus %d", label, c.signPGP, c.focusIndex)
			}
			c.Update(tea.MouseClickMsg{X: columnOf(rows[third], "budget"), Y: third, Button: tea.MouseLeft})
			if c.focusIndex != focusAttachment || c.attachmentCursor != 2 {
				t.Fatalf("a click on the third chip: focus %d, cursor %d", c.focusIndex, c.attachmentCursor)
			}
		})
	}
}

// cmdYields reports whether cmd, or one of the commands it batches, yields
// a message of type T.
func cmdYields[T any](cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	msg := cmd()
	if _, ok := msg.(T); ok {
		return true
	}
	batch, ok := msg.(tea.BatchMsg)
	return ok && slices.ContainsFunc(batch, cmdYields[T])
}

// Crypto toggles are chips in one row; a click focuses the toggle and
// flips it, like Space on it.
func TestComposerCryptoChipClickToggles(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "x@example.com", PGPPublicKey: "/k"}}
	c := NewComposerWithAccounts(accounts, "a1", "", "", "", false)
	c.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	rows := composerRows(t, c)
	label := cryptoLabel("composer.sign_with", "PGP")
	y := rowWith(t, rows, label)
	before := c.signPGP
	c.Update(tea.MouseClickMsg{X: columnOf(rows[y], label), Y: y, Button: tea.MouseLeft})
	if c.signPGP == before || c.focusIndex != focusSignPGP {
		t.Fatalf("clicking the chip: signPGP %v -> %v, focus %d", before, c.signPGP, c.focusIndex)
	}
}

// A plugin's text for a crypto toggle (matcha.ui.set_text on the toggle's
// key) names its chip, as it named the toggle before toggles were chips;
// the other toggles keep their own words.
func TestComposerCryptoChipHonoursTextOverrides(t *testing.T) {
	old := uiProvider
	t.Cleanup(func() { uiProvider = old })
	uiProvider = &stubUIProvider{textOverrides: map[string]string{"composer.sign_pgp": "Sign it"}}
	accounts := []config.Account{{ID: "a1", Email: "x@example.com", PGPPublicKey: "/k"}}
	c := NewComposerWithAccounts(accounts, "a1", "", "", "", false)
	c.encryptPGP = true // an enabled encryption toggle shows without a recipient key
	c.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	rows := composerRows(t, c)
	y := rowWith(t, rows, "Sign it")
	if strings.Contains(rows[y], cryptoLabel("composer.sign_with", "PGP")) {
		t.Fatalf("the overridden toggle still shows its default label: %q", rows[y])
	}
	if !strings.Contains(rows[y], cryptoLabel("composer.encrypt_with", "PGP")) {
		t.Fatalf("the toggle without an override lost its label: %q", rows[y])
	}
}

// The contact dropdown hangs under the To field's input column.
func TestComposerSuggestionsUnderToInput(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.SetShowCcBcc(false)
	c.toInput.SetValue("bo")
	c.suggestions = []config.Contact{{Name: "Bob", Email: "bob@example.com"}, {Name: "Bobby", Email: "bobby@example.com"}}
	c.showSuggestions = true
	rows := composerRows(t, c)
	toY := rowWith(t, rows, "bo")
	inputX := columnOf(rows[toY], "bo")
	if got := columnOf(rows[toY+1], "╭"); got != inputX {
		t.Fatalf("the dropdown starts at column %d, want the To input column %d", got, inputX)
	}
	// The first suggestion is selected; the second one lights up.
	y := rowWith(t, rows, "bobby@example.com")
	if !c.Hover(inputX+3, y) {
		t.Fatal("hovering a suggestion must change the frame")
	}
	if got := c.PointerShape(); got != "pointer" {
		t.Fatalf("pointer shape over a suggestion = %q", got)
	}
}

// Spelling and emoji suggestions open at the caret; a click on one accepts
// it.
func TestComposerBodyPopupClickAccepts(t *testing.T) {
	c := newSizedComposer(100, 30)
	c.setFocusTo(focusBody)
	c.SetBody("helo")
	c.spellShow, c.spellSuggestions = true, []string{"hello", "help"}
	c.spellWord, c.spellWordOnLine, c.spellWordLineStart, c.spellWordLineEnd = "helo", 0, 0, 4
	rows := composerRows(t, c)
	y := rowWith(t, rows, "help")
	c.Update(tea.MouseClickMsg{X: columnOf(rows[y], "help"), Y: y, Button: tea.MouseLeft})
	if got := c.GetBody(); got != "help" {
		t.Fatalf("clicking a spelling suggestion left the body %q, want %q", got, "help")
	}

	c.SetBody("")
	typeComposer(c, ":smi")
	if !c.emojiShow || len(c.emojiSuggestions) < 2 {
		t.Fatalf("typing :smi should suggest emoji, got %v", c.emojiSuggestions)
	}
	second := c.emojiSuggestions[1]
	code, emoji, _ := strings.Cut(second, " ")
	rows = composerRows(t, c)
	y = rowWith(t, rows, code)
	c.Update(tea.MouseClickMsg{X: columnOf(rows[y], code), Y: y, Button: tea.MouseLeft})
	if got := c.GetBody(); got != strings.TrimSpace(emoji) {
		t.Fatalf("clicking %q left the body %q", second, got)
	}
}

// Whether a recipient has an S/MIME certificate is looked up on disk once
// per account and recipient list, not on every frame.
func TestComposerSMIMELookupIsCached(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	certs := filepath.Join(home, ".config", "matcha", "certs")
	if err := os.MkdirAll(certs, 0o700); err != nil {
		t.Fatal(err)
	}
	cert := filepath.Join(certs, "bob@example.com.pem")
	if err := os.WriteFile(cert, []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	accounts := []config.Account{{ID: "a1", Email: "x@example.com", SMIMECert: "/c", SMIMEKey: "/k"}}
	c := NewComposerWithAccounts(accounts, "a1", "bob@example.com", "", "", false)
	if !slices.Contains(c.visibleCryptoToggles(), focusEncryptSMIME) {
		t.Fatal("bob has a certificate: S/MIME encryption should be offered")
	}
	if err := os.Remove(cert); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.visibleCryptoToggles(), focusEncryptSMIME) {
		t.Fatal("the same recipients must reuse the last lookup")
	}
	c.toInput.SetValue("bob@example.com, carol@example.com")
	if slices.Contains(c.visibleCryptoToggles(), focusEncryptSMIME) {
		t.Fatal("new recipients must be looked up again")
	}
}
