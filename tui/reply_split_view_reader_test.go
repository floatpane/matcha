package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/view"
)

// litAt reports whether the cell at (x, y) of frame is painted with the
// hover background.
func litAt(frame string, x, y int) bool {
	cells := cellsOnBackground(strings.Split(frame, "\n")[y], ui.HoverBg)
	return x < len(cells) && cells[x]
}

// TestReplySplitViewEmailPaneHover: the pointer over the email pane of a
// reply split reaches the email view in screen cells, in either
// orientation: an attachment's row lights up and the scrollbar on the
// pane's border lights its thumb, under the hand, restyling only; moving
// onto the composer's pane takes the email view's hover away.
func TestReplySplitViewEmailPaneHover(t *testing.T) {
	RebuildStyles()
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		t.Run(orientation, func(t *testing.T) {
			rs, c := newReplySplit(orientation, 120, 40, 1)
			ev := rs.emailView
			plain := rs.View().Content
			ax, ay := cellOf(t, plain, "image.png")
			if rs.paneAt(ax, ay) != replyPaneEmail {
				t.Fatalf("the attachment at (%d, %d) is not in the email pane", ax, ay)
			}
			if !rs.Hover(ax, ay) {
				t.Fatal("hovering an attachment of the email pane reports no change")
			}
			if got := rs.PointerShape(); got != pointerShapeHand {
				t.Fatalf("pointer shape over the attachment %q, want the hand", got)
			}
			lit := rs.View().Content
			if !litAt(lit, ax, ay) || litAt(plain, ax, ay) {
				t.Fatal("the hovered attachment's row is not lit")
			}
			if ansi.Strip(lit) != ansi.Strip(plain) || ev.focusOnAttachments || !rs.focusComposer {
				t.Fatal("the hover over the attachment did more than restyle it")
			}

			r := rs.emailContentRect()
			bx, by := r.x+ev.scrollbarColumn(), r.y+ev.bodyTop()
			if bar := scrollbarColumn(plain, bx, by, ev.viewport.Height()); !strings.HasPrefix(bar, scrollThumbGlyph) {
				t.Fatalf("no thumb on the email pane's border at column %d: %q", bx, bar)
			}
			if !rs.Hover(bx, by) || !ev.scroll.Hovered() {
				t.Fatal("hovering the email pane's scrollbar did not light its thumb")
			}
			if got := rs.PointerShape(); got != pointerShapeHand {
				t.Fatalf("pointer shape over the scrollbar %q, want the hand", got)
			}
			if litAt(rs.View().Content, ax, ay) {
				t.Fatal("the attachment stayed lit after the pointer moved to the scrollbar")
			}

			rs.Hover(ax, ay)
			composer := rs.composerRect()
			if !rs.Hover(composer.x+2, composer.y+2) {
				t.Fatal("moving from the attachment onto the composer reports no change")
			}
			if ev.pointer.inside || ev.hover != (emailTarget{}) || ev.scroll.Hovered() {
				t.Fatalf("the email view kept the pointer after it left the pane: hover %+v", ev.hover)
			}
			if !c.pointer.inside || litAt(rs.View().Content, ax, ay) {
				t.Fatal("the pointer over the composer did not move the hover there")
			}
		})
	}
}

// TestReplySplitViewDragsTheEmailScrollbar: a click on the scrollbar the
// email pane draws on its border scrolls the email and focuses its pane,
// dragging the thumb follows the pointer over the composer's pane, and the
// release ends the drag there without reaching the composer.
func TestReplySplitViewDragsTheEmailScrollbar(t *testing.T) {
	RebuildStyles()
	rs, c := newReplySplit(config.SplitPaneHorizontal, 120, 40, 120)
	c.setFocusTo(focusBody)
	rs.View()
	ev := rs.emailView
	r := rs.emailContentRect()
	x, top, rows := r.x+ev.scrollbarColumn(), r.y+ev.bodyTop(), ev.viewport.Height()

	rs.Update(leftClick(x, top+rows-1))
	if !ev.viewport.AtBottom() || !ev.scroll.Dragging() || rs.focusComposer {
		t.Fatalf("a click at the bottom of the track: offset %d, dragging %v, composer focused %v",
			ev.viewport.YOffset(), ev.scroll.Dragging(), rs.focusComposer)
	}
	if bar := scrollbarColumn(rs.View().Content, x, top, rows); !strings.HasSuffix(bar, scrollThumbGlyph) {
		t.Fatalf("scrollbar = %q, want the thumb at the bottom", bar)
	}
	composerScroll := c.bodyScroll
	rs.Update(tea.MouseMotionMsg{X: 5, Y: top, Button: tea.MouseLeft})
	if ev.viewport.YOffset() != 0 {
		t.Fatalf("dragging the thumb to the top over the composer left the email at offset %d", ev.viewport.YOffset())
	}
	rs.Update(tea.MouseReleaseMsg{X: 5, Y: top, Button: tea.MouseLeft})
	if ev.scroll.Dragging() || rs.pressedIn != replyPaneNone {
		t.Fatal("the release over the composer did not end the email's drag")
	}
	if c.bodyScroll != composerScroll || c.bodyBar.Dragging() {
		t.Fatal("the email's drag reached the composer")
	}
}

// TestReplySplitViewEmailAttachments: a click on an attachment of the
// email pane selects it, as in the reader; the arrow keys then move
// through the attachments, the attachment key returns to the body, and
// the back key returns the focus to the reply.
func TestReplySplitViewEmailAttachments(t *testing.T) {
	RebuildStyles()
	rs, _ := newReplySplit(config.SplitPaneHorizontal, 120, 40, 1)
	ev := rs.emailView
	ax, ay := cellOf(t, rs.View().Content, "image.png")
	rs.Update(leftClick(ax, ay))
	if rs.focusComposer || !ev.focusOnAttachments || ev.cursorAttachment() != 1 {
		t.Fatalf("the click on the second attachment: composer focused %v, attachments focused %v, cursor %d",
			rs.focusComposer, ev.focusOnAttachments, ev.cursorAttachment())
	}
	if frame := ansi.Strip(rs.View().Content); !strings.Contains(frame, "enter: download") {
		t.Fatalf("the email pane's footer does not offer the download:\n%s", frame)
	}
	rs.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if ev.cursorAttachment() != 0 || rs.focusComposer {
		t.Fatalf("up moved the cursor to %d (composer focused %v)", ev.cursorAttachment(), rs.focusComposer)
	}
	rs.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if ev.focusOnAttachments || rs.focusComposer {
		t.Fatal("the attachment key did not return to the email's body")
	}
	rs.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !rs.focusComposer {
		t.Fatal("esc did not return the focus to the reply")
	}
}

// TestReplySplitViewUsesTheDateFormat: the original email in a reply split
// writes its date in the layout the user picked, like the reader does.
func TestReplySplitViewUsesTheDateFormat(t *testing.T) {
	RebuildStyles()
	const iso = "2006-01-02 15:04"
	email := readerTestEmail()
	composer := NewComposer("me@example.com", "you@example.com", "Re: hi", "", true)
	rs := NewReplySplitView(email, composer, config.SplitPaneHorizontal, true, 160, 40)
	rs.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	rs.SetDateFormat(iso)
	want := email.Date.Local().Format(iso)
	for _, line := range strippedRows(rs.View().Content) {
		if strings.Contains(line, want) {
			return
		}
	}
	t.Errorf("the reply split's email does not write its date as %q:\n%s", want, ansi.Strip(rs.View().Content))
}

// TestReplySplitViewEmailPaneMouseMatchesTheScreen: at every size, in
// either orientation, the pointer and clicks reach the email cell drawn
// under them: the thumb drawn on the pane's border lights under the
// pointer, a click on the track's cell beside the last body row drawn
// scrolls the email to its end (the thumb is then drawn down to that row),
// and a click on the attachment drawn as "image.png" selects it.
func TestReplySplitViewEmailPaneMouseMatchesTheScreen(t *testing.T) {
	RebuildStyles()
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		for _, sz := range replySplitSizes {
			w, h := sz[0], sz[1]
			t.Run(fmt.Sprintf("%s %dx%d", orientation, w, h), func(t *testing.T) {
				rs, _ := newReplySplit(orientation, w, h, 1)
				ev := rs.emailView
				frame := rs.View().Content
				rows := strippedRows(frame)
				pane := rs.emailPaneRect()
				barX := pane.x + pane.w - 1
				first, last := -1, -1
				for y := pane.y; y < pane.y+pane.h; y++ {
					if strings.Contains(ansi.Cut(rows[y], pane.x, barX), "Line of body text") {
						if first < 0 {
							first = y
						}
						last = y
					}
				}
				if first < 0 || replyGlyphAt(rows, barX, first) != scrollThumbGlyph {
					t.Fatalf("no thumb on the email pane's border beside the first body row %d:\n%s", first, ansi.Strip(frame))
				}
				if !rs.Hover(barX, first) || !ev.scroll.Hovered() || rs.PointerShape() != pointerShapeHand {
					t.Fatalf("hovering the drawn thumb at (%d, %d) did not light it", barX, first)
				}

				rs.Update(leftClick(barX, last))
				rs.Update(tea.MouseReleaseMsg{X: barX, Y: last, Button: tea.MouseLeft})
				if !ev.viewport.AtBottom() || rs.focusComposer {
					t.Fatalf("a click on the track beside row %d: offset %d, composer focused %v", last, ev.viewport.YOffset(), rs.focusComposer)
				}
				rows = strippedRows(rs.View().Content)
				if replyGlyphAt(rows, barX, last) != scrollThumbGlyph || replyGlyphAt(rows, barX, last+1) == scrollThumbGlyph {
					t.Fatalf("at the end the thumb does not stop at row %d: %q", last, scrollbarColumn(rs.View().Content, barX, pane.y, pane.h))
				}

				ax, ay := cellOf(t, frame, "image.png")
				rs.Update(leftClick(ax, ay))
				if !ev.focusOnAttachments || ev.cursorAttachment() != 1 {
					t.Fatalf("a click on image.png at (%d, %d): attachments focused %v, cursor %d", ax, ay, ev.focusOnAttachments, ev.cursorAttachment())
				}
			})
		}
	}
}

// TestReplySplitViewPlacesImagesInTheEmailPane: the original email's images
// are placed at the screen cells its body is drawn at, in either
// orientation: from the first body row under the pane's titled border, and
// clipped at the last body row above its bottom.
func TestReplySplitViewPlacesImagesInTheEmailPane(t *testing.T) {
	RebuildStyles()
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		t.Run(orientation, func(t *testing.T) {
			rs, _ := newReplySplit(orientation, 140, 40, 1)
			ev := rs.emailView
			frame := rs.View().Content
			x, first := cellOf(t, frame, "Line of body text")
			last := first + ev.viewport.Height() - 1
			if rows := strippedRows(frame); !strings.Contains(rows[last], "Line of body text") || strings.Contains(rows[last+1], "Line of body text") {
				t.Fatalf("row %d is not the body's last drawn row: %q", last, rows[last])
			}
			ev.showImages = true
			ev.imagePlacements = []view.ImagePlacement{
				{Line: 0, Rows: 2, Cols: 10, ID: 9, Protocol: view.ImageProtocolKitty, PixelW: 80, PixelH: 32},
				{Line: ev.viewport.Height() - 1, Rows: 3, Cols: 10, ID: 10, Protocol: view.ImageProtocolKitty, PixelW: 80, PixelH: 48},
			}
			images := rs.VisibleImages()
			if len(images) != 2 {
				t.Fatalf("got %d images, want both", len(images))
			}
			if top := images[0]; top.Row != first || top.Col != x || top.Rows != 2 {
				t.Fatalf("the image on the body's first line is placed at %+v, want row %d, column %d", top, first, x)
			}
			if bottom := images[1]; bottom.Row != last || bottom.Col != x || bottom.Rows != 1 {
				t.Fatalf("the image on the body's last row is placed at %+v, want one row at row %d, column %d", bottom, last, x)
			}
		})
	}
}
