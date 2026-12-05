package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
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
			if !rs.emailPanel(nil).Hovered || rs.PointerShape() != "" {
				t.Fatalf("over the email: panel hovered=%v, shape %q", rs.emailPanel(nil).Hovered, rs.PointerShape())
			}
			if rs.Hover(email.x+3, email.y+5) {
				t.Fatal("moving within the email pane reported a change")
			}
			if !rs.Hover(-1, -1) || rs.emailPanel(nil).Hovered {
				t.Fatal("the pointer leaving did not restore the email pane's border")
			}

			rs.Update(tea.KeyPressMsg{Code: ']', Mod: tea.ModCtrl}) // focus the email
			if rs.Hover(email.x+2, email.y+5) {
				t.Fatal("hovering the focused email pane changed its border")
			}
			if p := rs.emailPanel(nil); !p.Focused || p.Hovered {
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
// the focused email pane: "back to reply" returns to the composer. The
// read-only email's attachments take neither the pointer nor clicks.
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

	ax, ay := cellOf(t, frame, "image.png")
	rs.Hover(ax, ay)
	if rs.emailView.hover.kind != emailTargetNone || rs.PointerShape() != "" {
		t.Fatalf("hovering an attachment: email hover %+v, pointer %q; want neither", rs.emailView.hover, rs.PointerShape())
	}
	if _, cmd := rs.Update(tea.MouseClickMsg{X: ax, Y: ay, Button: tea.MouseLeft}); cmd != nil || rs.emailView.focusOnAttachments {
		t.Fatalf("a click on an attachment acted (command %v, attachments focused %v)", cmd != nil, rs.emailView.focusOnAttachments)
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
