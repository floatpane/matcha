package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// photoEmail returns an email with a small logo and a photo embedded in its
// text, and a file attached.
func photoEmail(t *testing.T) fetcher.Email {
	t.Helper()
	picture := func(name string, w, h int) fetcher.Attachment {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		img.Set(1, 1, color.White)
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		return fetcher.Attachment{Filename: name + ".png", MIMEType: "image/png", ContentID: name, Inline: true, Data: data.Bytes()}
	}
	return fetcher.Email{
		UID: 1, AccountID: "a1", From: "Ann <ann@example.com>", Subject: "Trip",
		Body: `<p>Hello</p><img src="cid:logo" alt="logo"><p>The beach:</p><img src="cid:photo" alt="beach">` +
			strings.Repeat("<p>More text</p>", 40),
		BodyMIMEType: "text/html",
		Attachments:  []fetcher.Attachment{picture("logo", 80, 32), picture("photo", 1400, 1000), {Filename: "report.pdf", PartID: "4"}},
	}
}

// TestInlineImagesComeAfterTheText opens an email with a photo: its text shows
// without waiting for the decoder, and nothing moves once the photo is there,
// neither the text nor what the user scrolled to and focused meanwhile.
func TestInlineImagesComeAfterTheText(t *testing.T) {
	for _, term := range []string{"xterm-kitty", "foot"} {
		t.Run(term, func(t *testing.T) {
			useTerminalWithoutImages(t)
			t.Setenv("TERM", term)
			ev := NewEmailView(photoEmail(t), 0, 100, 30, MailboxInbox, false)
			draw := ev.Init()
			if draw == nil || len(ev.imagePlacements) != 0 {
				t.Fatalf("the email opened with %d images drawn", len(ev.imagePlacements))
			}
			if screen := ansi.Strip(ev.View().Content); !strings.Contains(screen, "The beach:") || !strings.Contains(screen, "[Image: beach, cid:photo]") {
				t.Fatalf("the text or the note on the photo is missing:\n%s", screen)
			}
			ev.viewport.SetYOffset(12)
			ev.focusOnAttachments, ev.attachmentCursor = true, 2
			before := ev.View().Content
			if _, cmd := ev.Update(draw()); cmd != nil {
				t.Error("the images are drawn once more")
			}
			if len(ev.imagePlacements) != 2 {
				t.Fatalf("%d images drawn, want 2", len(ev.imagePlacements))
			}
			if after := ev.View().Content; after != before {
				t.Errorf("the images changed the screen from\n%s\nto\n%s", ansi.Strip(before), ansi.Strip(after))
			}
			if ev.viewport.YOffset() != 12 || !ev.focusOnAttachments || ev.attachmentCursor != 2 {
				t.Errorf("scrolled to %d, attachment %d focused: %v", ev.viewport.YOffset(), ev.attachmentCursor, ev.focusOnAttachments)
			}
		})
	}
}

// TestResizeDrawsInlineImagesOnce resizes an open email step by step: the
// images are drawn again once, not for every step, and then for the size the
// email ended up with. The logo, which does not change, stays on screen.
func TestResizeDrawsInlineImagesOnce(t *testing.T) {
	for _, term := range []string{"xterm-kitty", "foot"} {
		t.Run(term, func(t *testing.T) {
			useTerminalWithoutImages(t)
			t.Setenv("TERM", term)
			ev := NewEmailView(photoEmail(t), 0, 60, 30, MailboxInbox, false)
			ev.Update(ev.Init()())
			logo := ev.imagePlacements[0].ID
			var draws []tea.Cmd
			for width := 59; width >= 30; width-- {
				_, cmd := ev.Update(tea.WindowSizeMsg{Width: width, Height: 30})
				if cmd != nil {
					draws = append(draws, cmd)
				}
				images := ev.VisibleImages()
				if len(images) == 0 || images[0].ID != logo {
					t.Fatalf("%d cells wide, the logo is gone", width)
				}
				if last := images[len(images)-1]; last.Cols > ev.viewport.Width() {
					t.Fatalf("%d cells wide, the photo is %d wide", width, last.Cols)
				}
			}
			if len(draws) != 1 {
				t.Fatalf("30 steps drew the images %d times at once", len(draws))
			}
			fresh := NewEmailView(photoEmail(t), 0, 30, 30, MailboxInbox, false)
			fresh.Update(fresh.Init()())
			_, last := ev.Update(draws[0]())
			if last == nil || reflect.DeepEqual(ev.imagePlacements, fresh.imagePlacements) {
				t.Fatal("the images of the first step were taken for those of the last")
			}
			if _, cmd := ev.Update(last()); cmd != nil || !reflect.DeepEqual(ev.imagePlacements, fresh.imagePlacements) {
				t.Fatalf("the images do not fit the last step; drawn again: %v", cmd != nil)
			}
		})
	}
}

// TestInlineImagesStayWithTheirEmail: a result reaches the view that asked for
// it through the screens that hold one, and no other view takes it.
func TestInlineImagesStayWithTheirEmail(t *testing.T) {
	useTerminalWithoutImages(t)
	t.Setenv("TERM", "xterm-kitty")
	email := photoEmail(t)
	left := NewEmailView(email, 0, 100, 30, MailboxInbox, false)
	result := left.Init()()

	open := NewEmailView(email, 0, 100, 30, MailboxInbox, false)
	draw := open.Init()
	if open.Update(result); len(open.imagePlacements) != 0 {
		t.Error("the images drawn for an email that was left show in the next one")
	}
	if open.Update(draw()); len(open.imagePlacements) != 2 {
		t.Error("the open email missed its own images")
	}

	fi := newLayoutFolderInbox(t, []string{"INBOX"}, []config.Account{{ID: "a1", Email: "me@example.com"}}, []fetcher.Email{email}, 160, 40)
	fi.OpenSplitPreview(1, "a1", nil)
	_, draw = fi.Update(PreviewBodyFetchedMsg{UID: 1, AccountID: "a1", Body: email.Body, BodyMIMEType: email.BodyMIMEType, Attachments: email.Attachments})
	if fi.Update(draw()); len(fi.VisibleImages()) != 2 {
		t.Errorf("the split preview shows %d images, want 2", len(fi.VisibleImages()))
	}

	rs := NewReplySplitView(email, NewComposer("me@example.com", "ann@example.com", "Re: Trip", "", true), config.SplitPaneHorizontal, false, 160, 40)
	draw = rs.emailView.Init() // the composer's part may fetch a dictionary: not run
	if rs.Update(draw()); len(rs.VisibleImages()) != 2 {
		t.Errorf("the email beside the reply shows %d images, want 2", len(rs.VisibleImages()))
	}
}

// TestHiddenInlineImagesAreNotDrawn: with images off nothing is decoded until
// the user shows them, and showing them again is instant.
func TestHiddenInlineImagesAreNotDrawn(t *testing.T) {
	useTerminalWithoutImages(t)
	t.Setenv("TERM", "xterm-kitty")
	ev := NewEmailView(photoEmail(t), 0, 100, 30, MailboxInbox, true)
	if ev.Init() != nil {
		t.Fatal("hidden images are drawn")
	}
	toggle := pressKey(t, config.Keybinds.Email.ToggleImages)
	_, draw := ev.Update(toggle)
	if draw == nil {
		t.Fatal("showing the images does not draw them")
	}
	ev.Update(toggle)
	if ev.Update(draw()); len(ev.imagePlacements) != 0 {
		t.Fatal("images hidden while they were drawn show")
	}
	if _, cmd := ev.Update(toggle); cmd != nil || len(ev.imagePlacements) != 2 {
		t.Fatalf("%d images show again, drawn again: %v", len(ev.imagePlacements), cmd != nil)
	}
}

// TestInlineImagesBesideRemoteOnes: an email that loads its remote images by
// itself shows the embedded ones as soon as they are drawn, and still with the
// remote ones, whichever come first.
func TestInlineImagesBesideRemoteOnes(t *testing.T) {
	useTerminalWithoutImages(t)
	t.Setenv("TERM", "xterm-kitty")
	email := photoEmail(t)
	email.Body += remoteImageTestEmail().Body
	for _, remoteFirst := range []bool{false, true} {
		ev := NewEmailView(email, 0, 100, 30, MailboxInbox, false)
		ev.SetAutoLoadRemoteImages(true)
		results := runAll(t, ev.Init())
		if len(results) != 2 {
			t.Fatalf("%d loads, want one for the embedded images and one for the remote ones", len(results))
		}
		if _, remote := results[0].(remoteImagesLoadedMsg); remote != remoteFirst {
			results[0], results[1] = results[1], results[0]
		}
		for _, result := range results {
			if ev.Update(result); len(ev.imagePlacements) != 2 {
				t.Errorf("remote first %v: %d embedded images after a %T, want 2", remoteFirst, len(ev.imagePlacements), result)
			}
		}
		if !ev.showRemoteImages || !ev.OffersRemoteImages() {
			t.Errorf("remote first %v: the remote image that failed is not offered again", remoteFirst)
		}
	}
}
