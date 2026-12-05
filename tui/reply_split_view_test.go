package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// newReplySplit returns a reply split view of w x h cells in orientation
// and its composer, which gets a body of n lines.
func newReplySplit(orientation string, w, h, n int) (*ReplySplitView, *Composer) {
	composer := NewComposer("me@example.com", "you@example.com", "Re: hi", "", true)
	composer.SetBody(numberedLines(n))
	rs := NewReplySplitView(layoutEmailWithExtras(), composer, orientation, true, w, h)
	rs.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return rs, composer
}

// The split view shows hover (the root looks for Hoverer and PointerShaper)
// by passing the pointer to the composer while it is over the composer's
// pane, in either orientation. It takes the composer's hover away when the
// pointer moves onto the email, and brightens the email pane's border while
// the pointer is over it, unless that pane has focus.
func TestReplySplitViewForwardsHover(t *testing.T) {
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		t.Run(orientation, func(t *testing.T) {
			rs, c := newReplySplit(orientation, 120, 40, 1)
			var view tea.Model = rs
			if _, ok := view.(Hoverer); !ok {
				t.Fatal("the split view is not a Hoverer")
			}
			if _, ok := view.(PointerShaper); !ok {
				t.Fatal("the split view is not a PointerShaper")
			}
			// Hover and the mouse messages reach the composer unchanged:
			// its cells are the screen's only while its pane is at the
			// origin.
			pane := rs.composerRect()
			if pane.x != 0 || pane.y != 0 {
				t.Fatalf("the composer pane starts at (%d,%d), want the origin", pane.x, pane.y)
			}
			rows := strings.Split(ansi.Strip(rs.View().Content), "\n")
			y := pane.h - 1 // the composer's footer row
			x := columnOf(rows[y], i18nT("composer.send"))
			if x < 0 || x >= pane.w {
				t.Fatalf("Send is not drawn in the composer pane: %q", rows[y])
			}

			if !rs.Hover(x, y) {
				t.Fatal("hovering the composer's Send button did not change the frame")
			}
			if got, want := c.hoverStyleTarget(), (hoverTarget{kind: hitButton, focus: focusSend, index: -1}); got != want {
				t.Fatalf("composer hover = %+v, want %+v", got, want)
			}
			if rs.PointerShape() != "pointer" {
				t.Fatalf("pointer shape over Send = %q", rs.PointerShape())
			}

			email := rs.emailContentRect()
			if !rs.Hover(email.x+2, email.y+5) {
				t.Fatal("moving onto the email pane did not change the frame")
			}
			if c.pointer.inside || c.hoverStyleTarget() != noHover {
				t.Fatal("the composer kept its hover after the pointer left its pane")
			}
			if !rs.emailPanel().Hovered || rs.PointerShape() != "" {
				t.Fatalf("over the email: panel hovered=%v, shape %q", rs.emailPanel().Hovered, rs.PointerShape())
			}
			if rs.Hover(email.x+3, email.y+5) {
				t.Fatal("moving within the email pane reported a change")
			}
			if !rs.Hover(-1, -1) || rs.emailPanel().Hovered {
				t.Fatal("the pointer leaving did not restore the email pane's border")
			}

			rs.Update(tea.KeyPressMsg{Code: ']', Mod: tea.ModCtrl}) // focus the email
			if rs.Hover(email.x+2, email.y+5) {
				t.Fatal("hovering the focused email pane changed its border")
			}
			if p := rs.emailPanel(); !p.Focused || p.Hovered {
				t.Fatalf("focused email panel: focused=%v hovered=%v", p.Focused, p.Hovered)
			}
		})
	}
}

// A drag goes to the pane its button went down in, wherever the pointer
// moves, and the release ends it there: dragging the composer's scrollbar
// over the email pane keeps scrolling the body.
func TestReplySplitViewRoutesDragsToThePressedPane(t *testing.T) {
	rs, c := newReplySplit(config.SplitPaneHorizontal, 120, 40, 120)
	c.setFocusTo(focusBody)
	rs.View()
	barX := rs.composerRect().w - 1 // the card's right border
	if hit, ok := c.hitAt(barX, c.bodyRow); !ok || hit.kind != hitScrollTrack {
		t.Fatalf("no scrollbar at column %d: %+v", barX, hit)
	}
	last := c.bodyRow + c.bodyH - 1
	email := rs.emailContentRect()

	rs.Update(tea.MouseClickMsg{X: barX, Y: c.bodyRow, Button: tea.MouseLeft})
	if c.bodyScroll != 0 || !c.bodyBar.Dragging() {
		t.Fatalf("pressing the top of the track: scroll %d, dragging %v", c.bodyScroll, c.bodyBar.Dragging())
	}
	rs.Update(tea.MouseMotionMsg{X: email.x + 5, Y: last, Button: tea.MouseLeft})
	if c.bodyScroll != c.maxBodyScroll() {
		t.Fatalf("dragging over the email pane scrolled to %d, want %d", c.bodyScroll, c.maxBodyScroll())
	}
	rs.Update(tea.MouseReleaseMsg{X: email.x + 5, Y: last, Button: tea.MouseLeft})
	if c.bodyBar.Dragging() || rs.pressedIn != replyPaneNone {
		t.Fatal("the release over the email pane did not end the composer's drag")
	}
	if !rs.focusComposer {
		t.Fatal("dragging the composer's scrollbar moved focus to the email")
	}
}

// A drag that starts in the email pane stays with it: moving over the
// composer's scrollbar and releasing there never reach the composer. A
// release with no press seen goes to the pane under the pointer.
func TestReplySplitViewKeepsEmailDragsFromTheComposer(t *testing.T) {
	rs, c := newReplySplit(config.SplitPaneHorizontal, 120, 40, 120)
	c.setFocusTo(focusBody)
	rs.View()
	barX := rs.composerRect().w - 1 // the card's right border
	last := c.bodyRow + c.bodyH - 1
	email := rs.emailContentRect()
	// A press on the composer's thumb whose release got lost leaves the
	// composer dragging: a drag it received would scroll its body, and a
	// release would end its drag.
	c.Update(tea.MouseClickMsg{X: barX, Y: last, Button: tea.MouseLeft})
	scroll := c.bodyScroll
	if !c.bodyBar.Dragging() || scroll == 0 {
		t.Fatalf("pressing the thumb: dragging %v, scroll %d", c.bodyBar.Dragging(), scroll)
	}

	rs.Update(tea.MouseClickMsg{X: email.x + 5, Y: email.y + 5, Button: tea.MouseLeft})
	if rs.pressedIn != replyPaneEmail || rs.focusComposer {
		t.Fatalf("a press in the email pane: pressed in %v, composer focused %v", rs.pressedIn, rs.focusComposer)
	}
	rs.Update(tea.MouseMotionMsg{X: barX, Y: c.bodyRow, Button: tea.MouseLeft})
	if c.bodyScroll != scroll {
		t.Fatalf("a drag from the email pane scrolled the composer from %d to %d", scroll, c.bodyScroll)
	}
	rs.Update(tea.MouseReleaseMsg{X: barX, Y: c.bodyRow, Button: tea.MouseLeft})
	if rs.pressedIn != replyPaneNone || !c.bodyBar.Dragging() {
		t.Fatalf("the email pane's release: pressed in %v, composer dragging %v", rs.pressedIn, c.bodyBar.Dragging())
	}

	rs.Update(tea.MouseReleaseMsg{X: barX, Y: c.bodyRow, Button: tea.MouseLeft})
	if c.bodyBar.Dragging() {
		t.Fatal("a release over the composer with no press seen did not reach it")
	}
}

// The email pane's footer hints act like every footer's: the pointer over
// one lights it up with the hand pointer, and a click focuses the email
// pane and presses the hint's key, which the root hands back as typed, to
// the focused email pane: "back to reply" returns to the composer.
func TestReplySplitViewEmailHintsPressTheirKey(t *testing.T) {
	rs, _ := newReplySplit(config.SplitPaneHorizontal, 120, 40, 1)
	frame := rs.View().Content
	label := joinKeys(cancelKey(), replySplitSwitchKey) + ": back to reply"
	x, y := cellOf(t, frame, label)
	x++
	rs.Hover(x, y)
	if rs.emailView.hover.kind != emailTargetHint || rs.PointerShape() != pointerShapeHand {
		t.Fatalf("hovering %q: email hover %+v, pointer %q; want the hint lit with the hand", label, rs.emailView.hover, rs.PointerShape())
	}
	if rs.View().Content == frame {
		t.Fatalf("hovering %q did not light it up", label)
	}
	_, cmd := rs.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if rs.focusComposer {
		t.Fatal("a click on the email's hint did not focus the email pane")
	}
	press := hintKey(t, cmd)
	if press.String() != cancelKey() {
		t.Fatalf("a click on %q pressed %q, want %q", label, press.String(), cancelKey())
	}
	rs.Update(press)
	if !rs.focusComposer {
		t.Fatal("the hint's key did not return to the reply")
	}
}

// The email is framed by a panel whose border shows focus, and the email
// view is drawn, and its images placed, inside it.
func TestReplySplitViewEmailPanel(t *testing.T) {
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		composer := NewComposer("me@example.com", "you@example.com", "Re: hi", "", true)
		rs := NewReplySplitView(layoutEmailWithExtras(), composer, orientation, true, 120, 40)
		rs.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		pane, content := rs.emailPaneRect(), rs.emailContentRect()
		rows := strings.Split(ansi.Strip(rs.View().Content), "\n")
		if corner := string([]rune(rows[pane.y])[pane.x]); corner != "╭" {
			t.Fatalf("%s: email pane starts with %q, want a panel corner", orientation, corner)
		}
		if content.x != pane.x+2 || content.y != pane.y+1 || content.w != pane.w-4 || content.h != pane.h-2 {
			t.Fatalf("%s: content %+v is not inside the panel %+v", orientation, content, pane)
		}
		if rs.emailView.columnOffset != content.x || rs.emailView.rowOffset != content.y {
			t.Fatalf("%s: email view offset (%d,%d), want (%d,%d)", orientation,
				rs.emailView.columnOffset, rs.emailView.rowOffset, content.x, content.y)
		}
	}
}

// replySplitSizes are the screens the split's layout is checked at. At
// each the reply's card takes the composer's whole pane, though beside the
// email that pane is wider at 230x30 than a lone composer's card may be,
// and narrower at 80x24 than a lone composer keeps its card at.
var replySplitSizes = [][2]int{{230, 30}, {140, 40}, {120, 30}, {80, 24}}

// replyGlyphAt returns the glyph drawn at (x, y) of plain rows.
func replyGlyphAt(rows []string, x, y int) string {
	return ansi.Cut(rows[y], x, x+1)
}

// replyBoxAt reports whether plain rows draw a rounded box's corners at the
// corners of the w x h cells from (x, y).
func replyBoxAt(rows []string, x, y, w, h int) bool {
	return replyGlyphAt(rows, x, y) == "╭" && replyGlyphAt(rows, x+w-1, y) == "╮" &&
		replyGlyphAt(rows, x, y+h-1) == "╰" && replyGlyphAt(rows, x+w-1, y+h-1) == "╯"
}

// TestReplySplitViewEmailPaneEndsWithTheReplyCard: the reply's card fills
// the composer's pane above its footer row, and the email pane lines up
// with it, so the two read as one aligned pair. Beside the composer the
// two panels share their top and bottom rows and meet with no gap, the
// composer's footer row running under the composer alone, blank beside
// it. Under the composer the email pane starts below that footer row,
// its sides under the card's. Either way the frame is exactly the screen,
// and a click on the card's Subject label lands on that field.
func TestReplySplitViewEmailPaneEndsWithTheReplyCard(t *testing.T) {
	RebuildStyles()
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		for _, sz := range replySplitSizes {
			w, h := sz[0], sz[1]
			t.Run(fmt.Sprintf("%s %dx%d", orientation, w, h), func(t *testing.T) {
				rs, composer := newReplySplit(orientation, w, h, 1)
				frame := rs.View().Content
				assertFillsScreen(t, "reply split", frame, w, h)
				rows := strippedRows(frame)
				c, pane := rs.composerRect(), rs.emailPaneRect()
				footer := c.y + c.h - 1
				if !composer.formLayout().card || !replyBoxAt(rows, c.x, c.y, c.w, c.h-1) {
					t.Fatalf("the reply card does not fill the composer's pane %+v above its footer row:\n%s", c, ansi.Strip(frame))
				}
				label := i18nT("email_view.subject")
				sy := rowWith(t, rows, label)
				rs.Update(leftClick(columnOf(rows[sy], label), sy))
				if composer.focusIndex != focusSubject {
					t.Fatalf("a click on the card's %q label focused %d", label, composer.focusIndex)
				}
				if !replyBoxAt(rows, pane.x, pane.y, pane.w, pane.h) {
					t.Fatalf("the email pane %+v is not drawn closed:\n%s", pane, ansi.Strip(frame))
				}
				if x := columnOf(rows[footer], i18nT("composer.send")); x < c.x || x >= c.x+c.w {
					t.Fatalf("the composer's footer row %d does not hold Send: %q", footer, rows[footer])
				}
				if orientation == config.SplitPaneVertical {
					if pane.y != footer+1 || pane.y+pane.h != h || pane.x != c.x || pane.w != c.w {
						t.Fatalf("the email pane %+v is not under the composer's footer row %d, in line with the card %+v", pane, footer, c)
					}
					return
				}
				if pane.y != c.y || pane.h != c.h-1 || pane.x != c.x+c.w || pane.x+pane.w != w || footer != h-1 {
					t.Fatalf("the email pane %+v does not sit right beside the card, on its rows: composer %+v", pane, c)
				}
				if beside := ansi.Cut(rows[footer], pane.x, w); strings.TrimSpace(beside) != "" {
					t.Fatalf("the cells beside the composer's footer row are not blank: %q", beside)
				}
			})
		}
	}
}

// TestReplySplitViewBlankCellsAreNoPanes: the blank cells beside the
// composer's footer row, under the email pane, belong to neither pane:
// the pointer there leaves both, the wheel there scrolls neither the email
// nor the reply (one row up, on the email pane's border, it scrolls the
// email), and a click there neither moves the focus nor answers the
// composer's open dialog.
func TestReplySplitViewBlankCellsAreNoPanes(t *testing.T) {
	RebuildStyles()
	rs, c := newReplySplit(config.SplitPaneHorizontal, 140, 40, 120)
	c.setFocusTo(focusBody)
	rs.View()
	c.scrollBodyTo(c.maxBodyScroll() / 2)
	ev := rs.emailView
	rows := strippedRows(rs.View().Content)
	pane := rs.emailPaneRect()
	x, y := pane.x+pane.w/2, pane.y+pane.h // under the email pane, beside the composer's footer row
	if got := rs.paneAt(x, y); got != replyPaneNone {
		t.Fatalf("(%d, %d) beside the composer's footer row is pane %d, want neither", x, y, got)
	}

	sendX := columnOf(rows[y], i18nT("composer.send"))
	if !rs.Hover(sendX, y) || !c.pointer.inside {
		t.Fatalf("the pointer did not reach Send at (%d, %d)", sendX, y)
	}
	if !rs.Hover(x, y) || c.pointer.inside || ev.pointer.inside || rs.emailPanel().Hovered || rs.PointerShape() != "" {
		t.Fatal("the pointer moving from Send to beside the composer's footer row did not leave both panes")
	}

	body := c.bodyScroll
	if body == 0 || body == c.maxBodyScroll() {
		t.Fatalf("the reply's body is not scrolled part way: %d of %d", body, c.maxBodyScroll())
	}
	rs.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if ev.viewport.YOffset() != 0 || c.bodyScroll != body {
		t.Fatalf("the wheel beside the composer's footer row scrolled the email to %d, the reply from %d to %d", ev.viewport.YOffset(), body, c.bodyScroll)
	}
	rs.Update(tea.MouseWheelMsg{X: x, Y: y - 1, Button: tea.MouseWheelDown})
	if ev.viewport.YOffset() == 0 || c.bodyScroll != body {
		t.Fatalf("the wheel on the email pane's border scrolled the email to %d, the reply from %d to %d", ev.viewport.YOffset(), body, c.bodyScroll)
	}

	ax, ay := cellOf(t, rs.View().Content, "image.png")
	rs.Update(leftClick(ax, ay))
	rs.Update(leftClick(x, y))
	if rs.focusComposer || !ev.focusOnAttachments {
		t.Fatal("a click beside the composer's footer row took the focus from the email's attachments")
	}
	rs.Update(tea.KeyPressMsg{Code: tea.KeyEscape}) // back to the reply
	c.confirmingExit = true
	rs.View()
	rs.Update(leftClick(x, y))
	if !c.confirmingExit || !rs.focusComposer {
		t.Fatal("a click beside the composer's footer row answered the composer's dialog")
	}
}

// TestReplyFormRowsMatchTheComposer: the email pane beside the composer is
// exactly as tall as the composer's form at every height, its footer row
// left out, so the pane ends where the reply card does.
func TestReplyFormRowsMatchTheComposer(t *testing.T) {
	composer := NewComposer("me@example.com", "you@example.com", "Re: hi", "", true)
	for h := 1; h <= 50; h++ {
		composer.Update(tea.WindowSizeMsg{Width: 70, Height: h})
		if got, want := replyFormRows(h), composer.formLayout().h; got != want {
			t.Errorf("height %d: the email pane takes %d rows, the composer's form %d", h, got, want)
		}
	}
}

// TestReplySplitViewTitlesTheEmailPane: like the folder screen's preview,
// the email pane carries the email's subject in its top border, muted and
// cut with an ellipsis to fit the border, which stays closed; the email's
// header then starts at the sender line. An email without a subject is
// titled with the pane's name instead.
func TestReplySplitViewTitlesTheEmailPane(t *testing.T) {
	RebuildStyles()
	short, long, none := layoutEmailWithExtras(), layoutEmailWithExtras(), layoutEmailWithExtras()
	short.Subject = "Launch checklist for v1.0 🚀"
	none.Subject = " \t "
	cases := []struct {
		name  string
		email fetcher.Email
		title string
		muted bool
	}{
		{"subject", short, short.Subject, true},
		{"long subject", long, long.Subject, true},
		{"no subject", none, i18nT("email_view.original_message"), false},
	}
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		for _, tc := range cases {
			t.Run(orientation+" "+tc.name, func(t *testing.T) {
				composer := NewComposer("me@example.com", "you@example.com", "Re: hi", "", true)
				rs := NewReplySplitView(tc.email, composer, orientation, true, 120, 30)
				rs.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
				rows := strippedRows(rs.View().Content)
				pane := rs.emailPaneRect()
				border := ansi.Cut(rows[pane.y], pane.x, pane.x+pane.w)
				label, ok := strings.CutPrefix(border, "╭─ ")
				if !ok || !strings.HasSuffix(border, "─╮") || ansi.StringWidth(border) != pane.w {
					t.Fatalf("top border %q is not a closed, titled border %d cells wide", border, pane.w)
				}
				label = strings.TrimRight(label, "─╮")
				label = strings.TrimSuffix(label, " ")
				if cut, ellipsis := strings.CutSuffix(label, "…"); label != tc.title && (!ellipsis || !strings.HasPrefix(tc.title, cut)) {
					t.Fatalf("the email pane is titled %q, want %q (or its start and an ellipsis)", label, tc.title)
				}
				if rs.emailPanel().MutedTitle != tc.muted {
					t.Fatalf("muted title = %v, want %v", rs.emailPanel().MutedTitle, tc.muted)
				}
				if first := ansi.Cut(rows[pane.y+1], pane.x, pane.x+pane.w); !strings.Contains(first, "A Very Long Sender Name") {
					t.Fatalf("the email's header starts with %q, want the sender line", first)
				}
			})
		}
	}
}

// TestReplySplitTitleIsTranslatedInEveryLocale checks the name the email
// pane is titled with when the email has no subject.
func TestReplySplitTitleIsTranslatedInEveryLocale(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	type locale struct {
		Language string `json:"language"`
		Messages struct {
			EmailView map[string]string `json:"email_view"`
		} `json:"messages"`
	}
	const english = "Original message"
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l locale
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		switch text := strings.TrimSpace(l.Messages.EmailView["original_message"]); {
		case text == "":
			t.Errorf("%s: email_view.original_message is missing", l.Language)
		case l.Language == "en" && text != english:
			t.Errorf("en: email_view.original_message is %q, want %q", text, english)
		case l.Language != "en" && text == english:
			t.Errorf("%s: email_view.original_message is not translated", l.Language)
		}
	}
}
