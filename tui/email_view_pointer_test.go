package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/view"
)

// twoAttachments are the attachments of the emails the pointer tests open.
func twoAttachments() []fetcher.Attachment {
	return []fetcher.Attachment{
		{Filename: "first.pdf", PartID: "2", Data: make([]byte, 2048)},
		{Filename: "second.pdf", PartID: "3", Data: make([]byte, 4096)},
	}
}

// TestFolderInboxPreviewAttachmentClickKeepsImages clicks an attachment of
// the split preview in screen cells: the click reaches the preview through
// its offsets and focuses that attachment, and the body's images, placed
// through the same offsets at the body's first cell, stay where they were.
func TestFolderInboxPreviewAttachmentClickKeepsImages(t *testing.T) {
	RebuildStyles()
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 160, 30)
	fi.OpenSplitPreview(emails[0].UID, emails[0].AccountID, nil)
	fi.Update(PreviewBodyFetchedMsg{
		UID: emails[0].UID, AccountID: emails[0].AccountID,
		Body: strings.Repeat("Preview body line.\n", 60), BodyMIMEType: "text/plain",
		Attachments: twoAttachments(),
	})
	ev := fi.previewPane
	if ev == nil {
		t.Fatal("the preview did not open")
	}
	ev.showImages = true
	ev.imagePlacements = []view.ImagePlacement{{Line: 0, Rows: 2, Cols: 4, ID: 3, Protocol: view.ImageProtocolKitty, PixelW: 32, PixelH: 32}}

	r := fi.previewContentRect()
	before := fi.VisibleImages()
	if len(before) != 1 || before[0].Col != r.x+ev.bodyLeft() || before[0].Row != r.y+ev.bodyTop() {
		t.Fatalf("images = %+v, want one at column %d, row %d", before, r.x+ev.bodyLeft(), r.y+ev.bodyTop())
	}

	x, y := cellOf(t, fi.View().Content, "second.pdf")
	fi.Update(leftClick(x, y))
	if !ev.focusOnAttachments || ev.cursorAttachment() != 1 {
		t.Fatalf("the click on the second attachment: focused %v, cursor %d", ev.focusOnAttachments, ev.cursorAttachment())
	}
	if after := fi.VisibleImages(); !reflect.DeepEqual(after, before) {
		t.Fatalf("focusing an attachment moved the images from %+v to %+v", before, after)
	}
	if gx, gy := cellOf(t, fi.View().Content, "second.pdf"); gx != x || gy != y {
		t.Fatalf("focusing the attachment moved its row from (%d, %d) to (%d, %d)", x, y, gx, gy)
	}
}

// TestFolderInboxPreviewImagesFollowTheTitle takes the subject out of the
// split preview's title (a plugin hides the header, or a refresh drops the
// previewed email from the loaded mail), which moves the body down by the
// subject's row: the images are placed by the new frame before it is first
// drawn (the app places them before it draws), on the body's first row.
func TestFolderInboxPreviewImagesFollowTheTitle(t *testing.T) {
	RebuildStyles()
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	for _, tc := range []struct {
		name   string
		change func(fi *FolderInbox)
	}{
		{"a plugin hides the header", func(*FolderInbox) {
			uiProvider = &stubUIProvider{visibility: map[string]bool{"header": false}}
		}},
		{"a refresh drops the email", func(fi *FolderInbox) {
			fi.Update(FolderEmailsFetchedMsg{FolderName: fi.GetCurrentFolder(), Emails: emails[1:]})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := uiProvider
			t.Cleanup(func() { uiProvider = old })
			fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 160, 30)
			fi.OpenSplitPreview(emails[0].UID, emails[0].AccountID, nil)
			fi.Update(PreviewBodyFetchedMsg{
				UID: emails[0].UID, AccountID: emails[0].AccountID,
				Body: "First body line.\n" + strings.Repeat("More of the body.\n", 40), BodyMIMEType: "text/plain",
			})
			ev := fi.previewPane
			if ev == nil {
				t.Fatal("the preview did not open")
			}
			ev.showImages = true
			ev.imagePlacements = []view.ImagePlacement{{Line: 0, Rows: 2, Cols: 4, ID: 3, Protocol: view.ImageProtocolKitty, PixelW: 32, PixelH: 32}}
			if !strings.Contains(ansi.Strip(fi.View().Content), emails[0].Subject) {
				t.Fatal("setup: the preview's title should show the subject")
			}

			tc.change(fi)
			images := fi.VisibleImages()
			body := rowOf(fi.View().Content, "First body line.")
			if len(images) != 1 || images[0].Row != body {
				t.Fatalf("images = %+v, want one on the body's first row %d", images, body)
			}
		})
	}
}

// TestEmailViewHoverOverSelectedAttachmentChangesNothing: the row of the
// selected attachment draws no hover (its selection shows), so the pointer
// moving onto it reports no change and draws the same frame, while the
// hand still says a click acts there. Another attachment's row lights up.
func TestEmailViewHoverOverSelectedAttachmentChangesNothing(t *testing.T) {
	RebuildStyles()
	email := readerTestEmail()
	email.Attachments = twoAttachments()
	ev := NewEmailView(email, 0, 100, 30, MailboxInbox, true)
	ev.SetColumnOffset(3)
	ev.SetRowOffset(1)
	fx, fy := cellOf(t, ev.View().Content, "first.pdf")
	sx, sy := cellOf(t, ev.View().Content, "second.pdf")
	ev.Update(leftClick(3+fx, 1+fy))
	if !ev.focusOnAttachments || ev.cursorAttachment() != 0 {
		t.Fatal("the click did not select the first attachment")
	}
	ev.Hover(-1, -1)
	selected := ev.View().Content

	if ev.Hover(3+fx, 1+fy) {
		t.Error("the pointer moving onto the selected attachment reports a change")
	}
	if got := ev.PointerShape(); got != pointerShapeHand {
		t.Errorf("pointer shape over the selected attachment %q, want the hand", got)
	}
	if ev.View().Content != selected {
		t.Error("the pointer over the selected attachment changed the frame")
	}

	if !ev.Hover(3+sx, 1+sy) {
		t.Error("the pointer moving onto another attachment reports no change")
	}
	lit := ev.View().Content
	if lit == selected || ansi.Strip(lit) != ansi.Strip(selected) {
		t.Error("the hover over another attachment did not only restyle its row")
	}
	if !ev.Hover(3+fx, 1+fy) || ev.View().Content != selected {
		t.Error("the pointer back on the selected attachment did not clear the other row's hover")
	}
}

// TestEmailViewAttachmentRowsStayAcrossFocus: the footer keeps the rows of
// whichever focus needs more, and the chrome is laid out again whenever
// anything the hints of either focus are made of changes, so returning
// from the attachments to the body never moves the attachment rows under
// the pointer, at any width, even when the body's hints grew meanwhile.
func TestEmailViewAttachmentRowsStayAcrossFocus(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	RebuildStyles()
	for width := 30; width <= 200; width++ {
		for _, remoteFound := range []bool{false, true} {
			ev := NewEmailView(layoutEmailWithExtras(), 0, width, 40, MailboxInbox, false)
			body := rowOf(ev.View().Content, "image.png")
			ev.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			if !ev.focusOnAttachments {
				t.Fatalf("width %d: tab did not focus the attachments", width)
			}
			focused := rowOf(ev.View().Content, "image.png")
			if !remoteFound && focused != body {
				t.Errorf("width %d: focusing the attachments moved image.png from row %d to %d", width, body, focused)
			}
			if remoteFound {
				// The body turns out to hold remote images while the
				// list has the focus: the body's hints gain one.
				ev.remoteImageCount = 3
				focused = rowOf(ev.View().Content, "image.png")
			}
			ev.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			if ev.focusOnAttachments {
				t.Fatalf("width %d: tab did not return to the body", width)
			}
			if back := rowOf(ev.View().Content, "image.png"); back != focused {
				t.Errorf("width %d (remote images %v): returning to the body moved image.png from row %d to %d", width, remoteFound, focused, back)
			}
		}
	}
}
