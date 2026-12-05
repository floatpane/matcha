package tui

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/view"
)

// renderHelp is the reader's footer as the view draws it, without styles:
// the frame's bottom rows, one per row of hints, for the tests that read
// its wording.
func (m *EmailView) renderHelp() string {
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return strings.Join(lines[max(0, len(lines)-len(m.chrome().footer)):], "\n")
}

func TestRemoteImagePermissionIsPerMessageView(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	email := fetcher.Email{Body: "hello", BodyMIMEType: "text/plain"}
	first := NewEmailView(email, 0, 80, 24, MailboxInbox, true)
	if first.showImages || first.showRemoteImages {
		t.Fatal("image display and remote loading should start disabled")
	}
	_, cmd := first.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	if !first.showImages || !first.remoteImagesLoading || first.showRemoteImages || cmd == nil {
		t.Fatal("explicit remote-image action should queue loading in this view")
	}
	first.Update(cmd())
	if !first.showRemoteImages || first.remoteImagesLoading {
		t.Fatal("remote images should be enabled when loading finishes")
	}
	first.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !first.showRemoteImages {
		t.Fatal("resizing should retain this message's permission")
	}
	second := NewEmailView(email, 1, 80, 24, MailboxInbox, false)
	if second.showRemoteImages {
		t.Fatal("remote-image permission leaked to another message view")
	}
}

func TestRemoteImageLoadingRunsOnlyInCommandAndIsReused(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8/5+hHgAHggJ/PchI7wAAAABJRU5ErkJggg=="
	png, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	t.Cleanup(server.Close)
	email := fetcher.Email{Body: `<img src="` + server.URL + `/test.png" alt="remote">`, BodyMIMEType: "text/html"}
	first := NewEmailView(email, 0, 80, 24, MailboxInbox, false)
	_, cmd := first.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	if cmd == nil || requests.Load() != 0 {
		t.Fatalf("key press made %d requests or returned no command", requests.Load())
	}
	first.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if requests.Load() != 0 {
		t.Fatalf("resize while loading made %d requests", requests.Load())
	}
	result := cmd()
	if requests.Load() != 0 {
		t.Fatalf("background command fetched a local image: %d requests", requests.Load())
	}
	first.Update(result)
	first.Update(tea.WindowSizeMsg{Width: 81, Height: 24})
	if requests.Load() != 0 {
		t.Fatalf("resize after loading fetched a local image: %d requests", requests.Load())
	}
	first.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	first.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if requests.Load() != 0 {
		t.Fatalf("image toggle fetched a local image: %d requests", requests.Load())
	}
	second := NewEmailView(email, 1, 80, 24, MailboxInbox, false)
	second.Update(result)
	if second.showRemoteImages {
		t.Fatal("stale remote image result affected a different view")
	}
}

func TestRemoteImageResultReachesNestedViews(t *testing.T) {
	email := fetcher.Email{Body: "original", BodyMIMEType: "text/plain"}
	preview := NewEmailView(email, 0, 80, 24, MailboxInbox, false)
	preview.remoteImagesLoading = true
	preview.remoteLoadID = 42
	folder := &FolderInbox{previewPane: preview, movingEmail: true}
	folder.Update(remoteImagesLoadedMsg{requestID: 42, body: &view.RenderedBody{Text: "loaded"}})
	if !preview.showRemoteImages || preview.remoteImagesLoading {
		t.Fatal("folder preview did not receive the remote image result")
	}

	replyEmail := NewEmailView(email, 0, 80, 24, MailboxInbox, false)
	replyEmail.remoteImagesLoading = true
	replyEmail.remoteLoadID = 43
	reply := &ReplySplitView{emailView: replyEmail, focusComposer: true}
	reply.Update(remoteImagesLoadedMsg{requestID: 43, body: &view.RenderedBody{Text: "loaded"}})
	if !replyEmail.showRemoteImages || replyEmail.remoteImagesLoading {
		t.Fatal("reply email pane did not receive the remote image result")
	}
}

func TestEmailViewUpdate(t *testing.T) {
	emailWithAttachments := fetcher.Email{
		From:    "test@example.com",
		Subject: "Test Email with Attachments",
		Body:    "This is the body.",
		Date:    time.Now(),
		Attachments: []fetcher.Attachment{
			{Filename: "attachment1.txt", Data: []byte("attachment1")},
			{Filename: "attachment2.txt", Data: []byte("attachment2")},
		},
	}

	emailWithoutAttachments := fetcher.Email{
		From:    "test@example.com",
		Subject: "Test Email without Attachments",
		Body:    "This is the body.",
		Date:    time.Now(),
	}

	t.Run("Focus on attachments", func(t *testing.T) {
		emailView := NewEmailView(emailWithAttachments, 0, 80, 24, MailboxInbox, false)
		if emailView.focusOnAttachments {
			t.Error("focusOnAttachments should be initially false")
		}

		// Tab to focus on attachments
		model, _ := emailView.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		emailView = model.(*EmailView)

		if !emailView.focusOnAttachments {
			t.Error("focusOnAttachments should be true after tabbing")
		}

		// Tab back to body
		model, _ = emailView.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		emailView = model.(*EmailView)
		if emailView.focusOnAttachments {
			t.Error("focusOnAttachments should be false after tabbing again")
		}
	})

	t.Run("No focus on attachments when there are none", func(t *testing.T) {
		emailView := NewEmailView(emailWithoutAttachments, 0, 80, 24, MailboxInbox, false)
		if emailView.focusOnAttachments {
			t.Error("focusOnAttachments should be initially false")
		}
		// Tab
		model, _ := emailView.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		emailView = model.(*EmailView)
		if emailView.focusOnAttachments {
			t.Error("focusOnAttachments should remain false when there are no attachments")
		}
	})

	t.Run("Navigate attachments", func(t *testing.T) {
		emailView := NewEmailView(emailWithAttachments, 0, 80, 24, MailboxInbox, false)
		// Focus on attachments
		model, _ := emailView.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		emailView = model.(*EmailView)

		if emailView.attachmentCursor != 0 {
			t.Errorf("Initial attachmentCursor should be 0, got %d", emailView.attachmentCursor)
		}

		// Move down
		model, _ = emailView.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		emailView = model.(*EmailView)
		if emailView.attachmentCursor != 1 {
			t.Errorf("After one down arrow, attachmentCursor should be 1, got %d", emailView.attachmentCursor)
		}

		// Move down again (should wrap to the first attachment)
		model, _ = emailView.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		emailView = model.(*EmailView)
		if emailView.attachmentCursor != 0 {
			t.Errorf("attachmentCursor should wrap to the start of the list, got %d", emailView.attachmentCursor)
		}

		// Move up (should wrap to the last attachment)
		model, _ = emailView.Update(tea.KeyPressMsg{Code: tea.KeyUp})
		emailView = model.(*EmailView)
		if emailView.attachmentCursor != 1 {
			t.Errorf("After one up arrow from the first item, attachmentCursor should be 1, got %d", emailView.attachmentCursor)
		}
	})

	t.Run("Attachment navigation does not scroll body", func(t *testing.T) {
		emailView := NewEmailView(emailWithAttachments, 0, 80, 24, MailboxInbox, false)
		emailView.viewport.SetHeight(2)
		emailView.viewport.SetContent("line 1\nline 2\nline 3\nline 4\nline 5\n")
		emailView.viewport.SetYOffset(1)

		model, _ := emailView.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		emailView = model.(*EmailView)
		if !emailView.focusOnAttachments {
			t.Fatal("focusOnAttachments should be true after tabbing")
		}

		before := emailView.viewport.YOffset()
		model, _ = emailView.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		emailView = model.(*EmailView)
		if got := emailView.viewport.YOffset(); got != before {
			t.Fatalf("attachment navigation should not scroll the email body, got offset %d want %d", got, before)
		}
	})

	t.Run("Download attachment", func(t *testing.T) {
		emailView := NewEmailView(emailWithAttachments, 0, 80, 24, MailboxInbox, false)
		// Focus on attachments
		model, _ := emailView.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		emailView = model.(*EmailView)

		// Move to the second attachment
		model, _ = emailView.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		emailView = model.(*EmailView)

		// Press enter
		_, cmd := emailView.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("Expected a command, but got nil")
		}

		msg := cmd()
		downloadMsg, ok := msg.(DownloadAttachmentMsg)
		if !ok {
			t.Fatalf("Expected a DownloadAttachmentMsg, but got %T", msg)
		}
		if downloadMsg.Filename != "attachment2.txt" {
			t.Errorf("Expected to download 'attachment2.txt', but got '%s'", downloadMsg.Filename)
		}
		if downloadMsg.Mailbox != MailboxInbox {
			t.Errorf("Expected mailbox to be MailboxInbox, got %s", downloadMsg.Mailbox)
		}
	})

	t.Run("Reply to email", func(t *testing.T) {
		emailView := NewEmailView(emailWithAttachments, 0, 80, 24, MailboxInbox, false)

		_, cmd := emailView.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
		if cmd == nil {
			t.Fatal("Expected a command, but got nil")
		}

		msg := cmd()
		replyMsg, ok := msg.(ReplyToEmailMsg)
		if !ok {
			t.Fatalf("Expected a ReplyToEmailMsg, but got %T", msg)
		}
		if replyMsg.Email.Subject != emailWithAttachments.Subject {
			t.Errorf("Expected reply to have subject '%s', but got '%s'", emailWithAttachments.Subject, replyMsg.Email.Subject)
		}
	})
}

func TestRemoteImageFailuresAreReportedAndRetryable(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	// A private address is refused without touching the network.
	email := fetcher.Email{Body: `<p>hi</p><img src="http://127.0.0.1:1/x.png" alt="pic">`, BodyMIMEType: "text/html"}
	ev := NewEmailView(email, 0, 80, 24, MailboxInbox, false)
	_, cmd := ev.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	if cmd == nil {
		t.Fatal("I did not start loading remote images")
	}
	_, notice := ev.Update(cmd())
	if notice == nil {
		t.Fatal("a failed remote image load was not reported")
	}
	if msg, ok := notice().(NotifyMsg); !ok || msg.Message != "The remote image could not be loaded" {
		t.Fatalf("failure notice = %#v", notice())
	}
	if help := ev.renderHelp(); !strings.Contains(ansi.Strip(help), "I: retry remote") {
		t.Fatalf("help does not offer a retry: %q", help)
	}

	_, retry := ev.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	if retry == nil || !ev.remoteImagesLoading {
		t.Fatal("I did not retry the failed remote images")
	}
	retried := retry().(remoteImagesLoadedMsg)
	if !retried.userRequested {
		t.Fatal("a retry is a load the user asked for")
	}
	ev.Update(retried)

	// Re-rendering for a new size skips the known failure and says nothing.
	_, resize := ev.Update(tea.WindowSizeMsg{Width: 90, Height: 24})
	if resize == nil {
		t.Fatal("resizing did not re-render the remote images")
	}
	if skip := ev.remoteImagesToSkip(false); !skip["http://127.0.0.1:1/x.png"] || len(skip) != 1 {
		t.Fatalf("a re-render for a new size would download %v again", skip)
	}
	if skip := ev.remoteImagesToSkip(true); skip != nil {
		t.Fatalf("a retry the user asked for skips %v", skip)
	}
	reloaded := resize().(remoteImagesLoadedMsg)
	if reloaded.userRequested || len(reloaded.body.FailedRemoteImages) != 1 {
		t.Fatalf("resize reload: userRequested=%v failed=%v", reloaded.userRequested, reloaded.body.FailedRemoteImages)
	}
	if _, cmd := ev.Update(reloaded); cmd != nil {
		t.Fatalf("a resize reload reported something: %#v", cmd())
	}

	// A resize during a load re-renders once the load is done.
	_, cmd = ev.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	ev.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
	_, after := ev.Update(cmd())
	if after == nil || !ev.remoteImagesLoading {
		t.Fatal("images loaded for the old size were not re-rendered after a resize")
	}
}

func TestLoadingRemoteImagesOfEmailWithoutAnySaysSo(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	ev := NewEmailView(fetcher.Email{Body: "plain", BodyMIMEType: "text/plain"}, 0, 80, 24, MailboxInbox, false)
	_, cmd := ev.Update(LoadRemoteImagesMsg{})
	if cmd == nil {
		t.Fatal("LoadRemoteImagesMsg did not start a load")
	}
	_, notice := ev.Update(cmd())
	if notice == nil {
		t.Fatal("no notice for an email without remote images")
	}
	if msg, ok := notice().(InfoNotifyMsg); !ok || !strings.Contains(msg.Message, "no remote images") {
		t.Fatalf("notice = %#v", notice())
	}
	if _, cmd := ev.Update(LoadRemoteImagesMsg{}); cmd != nil {
		t.Fatal("loading again after a complete load should do nothing")
	}
}

func TestLoadRemoteImagesMsgReachesSplitPreview(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	preview := NewEmailView(fetcher.Email{Body: "x", BodyMIMEType: "text/plain"}, 0, 80, 24, MailboxInbox, false)
	folder := &FolderInbox{previewPane: preview}
	if _, cmd := folder.Update(LoadRemoteImagesMsg{}); cmd == nil || !preview.remoteImagesLoading {
		t.Fatal("the split preview did not start loading remote images")
	}
}

func TestFirstLayoutMakesRoomForTheRemoteImagesHint(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	email := fetcher.Email{Body: `<p>hi</p><img src="https://example.com/a.png">`, BodyMIMEType: "text/html"}
	for width := 40; width <= 140; width++ {
		ev := NewEmailViewPreview(email, width, 30, 0, 0, false)
		if body, chrome := ev.viewport.Height(), ev.chromeHeight(); body+chrome != 30 {
			t.Fatalf("width %d: body %d + chrome %d rows, want 30 (the help bar is cut off)", width, body, chrome)
		}
		if !strings.Contains(strings.Join(strings.Fields(ansi.Strip(ev.renderHelp())), " "), "load remote images") {
			t.Fatalf("width %d: the help has no remote images hint", width)
		}
		if !strings.Contains(ansi.Strip(ev.View().Content), "load remote images") {
			t.Fatalf("width %d: the drawn footer has no remote images hint", width)
		}
	}
}

// readerTestEmail is an email with everything the reader's header shows: a
// sender with a name, recipients, a date, signatures and an attachment.
func readerTestEmail() fetcher.Email {
	return fetcher.Email{
		UID: 7, AccountID: "a1",
		From:         "Ann Example <ann@example.com>",
		To:           []string{"Me <me@example.com>", "bob@example.com"},
		Subject:      "Launch checklist",
		Date:         time.Now().Add(-2*time.Hour - time.Minute),
		Body:         strings.Repeat("A line of the body.\n", 60),
		BodyMIMEType: "text/plain",
		Attachments: []fetcher.Attachment{
			{Filename: "smime-status.internal", IsSMIMESignature: true, SMIMEVerified: true},
			{Filename: "pgp-status.internal", IsPGPSignature: true},
			{Filename: "report.pdf", PartID: "2", Data: make([]byte, 2048)},
		},
	}
}

// TestEmailViewHeaderShowsSubjectSenderAndDate draws the header of the
// design: the subject, "Sender <address>  →  recipients", the date with how
// long ago it was and the badges as colored words without brackets (good
// news in the readable accent, failed checks in red), then a rule above the
// body.
func TestEmailViewHeaderShowsSubjectSenderAndDate(t *testing.T) {
	RebuildStyles()
	email := readerTestEmail()
	ev := NewEmailView(email, 0, 100, 30, MailboxInbox, true)
	frame := ev.View().Content
	rows := strippedRows(frame)
	if got := strings.TrimSpace(rows[0]); got != "Launch checklist" {
		t.Errorf("subject row = %q", got)
	}
	if got := strings.TrimSpace(rows[1]); got != "Ann Example <ann@example.com>  →  Me, bob@example.com" {
		t.Errorf("address row = %q", got)
	}
	date := formatAbsoluteDate(email.Date, emailDateLayout, time.Now()) + " · 2 hours ago"
	for _, want := range []string{date, "S/MIME verified", "PGP unverified", "📎 1"} {
		if !strings.Contains(rows[2], want) {
			t.Errorf("date row %q is missing %q", rows[2], want)
		}
	}
	for _, row := range rows[:3] {
		if strings.ContainsAny(row, "[]") {
			t.Errorf("a header badge is in brackets: %q", row)
		}
	}
	dateRow := strings.Split(frame, "\n")[2]
	verified := lipgloss.NewStyle().Foreground(ui.AccentStrong).Render(emailVerifiedGlyph + " S/MIME verified")
	unverified := lipgloss.NewStyle().Foreground(ui.Danger).Render(emailUnverifiedGlyph + " PGP unverified")
	if !strings.Contains(dateRow, verified) || !strings.Contains(dateRow, unverified) {
		t.Errorf("the badges are not in the accent and danger colors: %q", dateRow)
	}
	if rule := strings.TrimSpace(rows[3]); rule != strings.Repeat(emailRuleGlyph, 98) {
		t.Errorf("rule row = %q, want a rule across the header", rule)
	}
	if ev.bodyTop() != 4 || !strings.HasPrefix(rows[4], " A line of the body. ") {
		t.Errorf("the body starts on row %d (%q), want row 4 under the rule, after the padding column", ev.bodyTop(), rows[4])
	}
}

// TestEmailViewHeaderWithoutSubjectOrDate says that an email has no subject
// and leaves out the date row of an email without a date.
func TestEmailViewHeaderWithoutSubjectOrDate(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(fetcher.Email{From: "x@example.com", Body: "hi", BodyMIMEType: "text/plain"}, 0, 60, 12, MailboxInbox, true)
	rows := strippedRows(ev.View().Content)
	if got := strings.TrimSpace(rows[0]); got != "(no subject)" {
		t.Errorf("subject row = %q", got)
	}
	if got := strings.TrimSpace(rows[1]); got != "x@example.com" {
		t.Errorf("address row = %q", got)
	}
	if rule := strings.TrimSpace(rows[2]); !strings.HasPrefix(rule, emailRuleGlyph) {
		t.Errorf("row 2 = %q, want the rule right under the sender", rule)
	}
}

// TestEmailViewCompactHeader collapses the header to "Subject — Sender" on
// a short screen, led by the glyphs of the signature checks (a failed one
// must not go unseen), and the body and the chrome still fill it exactly.
func TestEmailViewCompactHeader(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(readerTestEmail(), 0, 100, 9, MailboxInbox, true)
	frame := ev.View().Content
	want := emailVerifiedGlyph + " " + emailUnverifiedGlyph + " Launch checklist — Ann Example"
	if got := strings.TrimSpace(strippedRows(frame)[0]); got != want {
		t.Errorf("compact header = %q, want %q", got, want)
	}
	if got := ev.viewport.Height() + ev.chromeHeight(); got != 9 {
		t.Errorf("body + chrome = %d rows, want 9", got)
	}
	assertFillsScreen(t, "compact email view", frame, 100, 9)
}

// TestEmailBodyIsNotBold draws email text in the regular weight, and passes
// the body's lines through untouched: in tmux, Kitty images are text whose
// colors carry the image's id.
func TestEmailBodyIsNotBold(t *testing.T) {
	RebuildStyles()
	if BodyStyle.GetBold() {
		t.Fatal("BodyStyle is bold")
	}
	ev := NewEmailView(fetcher.Email{Body: "plain words", BodyMIMEType: "text/plain"}, 0, 60, 12, MailboxInbox, true)
	if body := ev.viewport.View(); strings.Contains(body, "\x1b[1m") || strings.Contains(body, "\x1b[1;") {
		t.Fatalf("the body is drawn bold: %q", body)
	}
	placeholder := "\x1b[38;2;0;0;9m\U0010EEEE\U0010EEEE\x1b[39m"
	ev.viewport.SetContent(placeholder)
	if frame := ev.View().Content; !strings.Contains(frame, placeholder) {
		t.Fatalf("the body's line was restyled: %q", frame)
	}
}

// TestEmailViewImagesStartAtBodyLeft places images at the body's left edge:
// one column in from the view's, none on a very narrow view, where the body
// gives up its padding.
func TestEmailViewImagesStartAtBodyLeft(t *testing.T) {
	RebuildStyles()
	for _, tc := range []struct{ width, left, bodyWidth int }{{80, 1, 78}, {20, 0, 19}} {
		ev := NewEmailView(fetcher.Email{Body: strings.Repeat("line\n", 40), BodyMIMEType: "text/plain"}, 0, tc.width, 20, MailboxInbox, false)
		ev.SetColumnOffset(7)
		ev.imagePlacements = []view.ImagePlacement{{Line: 0, Rows: 2, Cols: 4, ID: 3, Protocol: view.ImageProtocolKitty, PixelW: 32, PixelH: 32}}
		if ev.bodyLeft() != tc.left || ev.viewport.Width() != tc.bodyWidth {
			t.Errorf("width %d: body at column %d, %d wide; want %d, %d wide", tc.width, ev.bodyLeft(), ev.viewport.Width(), tc.left, tc.bodyWidth)
		}
		images := ev.VisibleImages()
		if len(images) != 1 || images[0].Col != 7+tc.left {
			t.Errorf("width %d: images = %+v, want one at column %d", tc.width, images, 7+tc.left)
		}
	}
}

// TestEmailViewScrollbarClickAndDrag scrolls the body from its scrollbar,
// in screen coordinates: a click on the track jumps there, dragging the
// thumb follows the pointer even off the bar, the release (or a hover,
// which proves the button is up) ends the drag, and the wheel still
// scrolls.
func TestEmailViewScrollbarClickAndDrag(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(readerTestEmail(), 0, 80, 24, MailboxInbox, true)
	ev.SetColumnOffset(5)
	ev.SetRowOffset(2)
	frame := ev.View().Content
	rows := ev.viewport.Height()
	if ev.scrollbarColumn() != 79 {
		t.Fatalf("scrollbar in column %d, want the last one", ev.scrollbarColumn())
	}
	if bar := scrollbarColumn(frame, 79, ev.bodyTop(), rows); !strings.HasPrefix(bar, scrollThumbGlyph) {
		t.Fatalf("scrollbar = %q, want the thumb at the top", bar)
	}
	x, top := 5+79, 2+ev.bodyTop()

	ev.Update(leftClick(x, top+rows-1))
	if !ev.viewport.AtBottom() || !ev.scroll.Dragging() {
		t.Fatalf("a click at the bottom of the track: offset %d, dragging %v", ev.viewport.YOffset(), ev.scroll.Dragging())
	}
	if bar := scrollbarColumn(ev.View().Content, 79, ev.bodyTop(), rows); !strings.HasSuffix(bar, scrollThumbGlyph) {
		t.Fatalf("scrollbar = %q, want the thumb at the bottom", bar)
	}
	ev.Update(tea.MouseMotionMsg{X: x - 30, Y: top, Button: tea.MouseLeft})
	if ev.viewport.YOffset() != 0 {
		t.Fatalf("dragging the thumb to the top left the body at offset %d", ev.viewport.YOffset())
	}
	ev.Update(tea.MouseReleaseMsg{X: x, Y: top, Button: tea.MouseLeft})
	ev.Update(tea.MouseMotionMsg{X: x, Y: top + rows - 1, Button: tea.MouseLeft})
	if ev.scroll.Dragging() || ev.viewport.YOffset() != 0 {
		t.Fatal("the drag went on after the release")
	}

	ev.Update(leftClick(x, top+rows-1))
	ev.Hover(x, top)
	if ev.scroll.Dragging() {
		t.Fatal("a hover did not end the drag")
	}

	ev.viewport.SetYOffset(0)
	ev.Update(tea.MouseWheelMsg{X: 10, Y: top + 1, Button: tea.MouseWheelDown})
	if ev.viewport.YOffset() == 0 {
		t.Fatal("the wheel no longer scrolls the body")
	}
}

// TestEmailViewHoverOnlyRestyles highlights the attachment row, the footer
// hint and the scrollbar under the pointer (in screen coordinates) and asks
// for the hand pointer there, without changing a character of the frame,
// the focus or the layout.
func TestEmailViewHoverOnlyRestyles(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(layoutEmailWithExtras(), 0, 100, 30, MailboxInbox, true)
	ev.SetColumnOffset(3)
	ev.SetRowOffset(1)
	plain := ev.View().Content
	bodyRows := ev.viewport.Height()
	ax, ay := cellOf(t, plain, "image.png")
	hx, hy := cellOf(t, plain, "reply all")
	for _, tc := range []struct {
		name string
		x, y int
	}{
		{"attachment", 3 + ax, 1 + ay},
		{"hint", 3 + hx, 1 + hy},
		{"scrollbar", 3 + ev.scrollbarColumn(), 1 + ev.bodyTop()},
	} {
		if !ev.Hover(tc.x, tc.y) {
			t.Errorf("%s: the hover reports no change", tc.name)
		}
		if ev.Hover(tc.x, tc.y) {
			t.Errorf("%s: hovering the same cell again reports a change", tc.name)
		}
		if got := ev.PointerShape(); got != pointerShapeHand {
			t.Errorf("%s: pointer shape %q, want the hand", tc.name, got)
		}
		lit := ev.View().Content
		if lit == plain {
			t.Errorf("%s: the hover restyled nothing", tc.name)
		}
		if ansi.Strip(lit) != ansi.Strip(plain) {
			t.Errorf("%s: the hover changed the text:\n%s", tc.name, ansi.Strip(lit))
		}
		if ev.focusOnAttachments || ev.viewport.Height() != bodyRows || ev.viewport.YOffset() != 0 {
			t.Errorf("%s: the hover changed the view's state", tc.name)
		}
	}
	ev.Hover(3+10, 1+ev.bodyTop()+1)
	if ev.PointerShape() != "" || ev.View().Content != plain {
		t.Error("the highlight stayed after the pointer moved to the body text")
	}
	if ev.Hover(-1, -1) {
		t.Error("leaving the body text reports a change")
	}
}

// TestEmailViewHintClickPressesItsKey presses a footer hint's key on a
// click: clicking "archive" archives the email.
func TestEmailViewHintClickPressesItsKey(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(layoutEmailWithExtras(), 0, 100, 30, MailboxInbox, true)
	x, y := cellOf(t, ev.View().Content, "archive")
	_, cmd := ev.Update(leftClick(x, y))
	press := hintKey(t, cmd)
	if press.String() != "a" {
		t.Fatalf("the hint pressed %q, want a", press.String())
	}
	if _, cmd = ev.Update(press); cmd == nil {
		t.Fatal("the pressed key did nothing")
	}
	if _, ok := cmd().(ArchiveEmailMsg); !ok {
		t.Fatalf("the pressed key sent %T, want ArchiveEmailMsg", cmd())
	}
}

// TestEmailViewAttachmentDoubleClickDownloads downloads an attachment on a
// double click, like Enter; the first click's change of focus does not
// move the rows under the pointer.
func TestEmailViewAttachmentDoubleClickDownloads(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(layoutEmailWithExtras(), 0, 100, 30, MailboxInbox, true)
	frame := ev.View().Content
	row := rowOf(frame, "image.png")
	if _, cmd := ev.Update(leftClick(5, row)); cmd != nil {
		t.Fatal("a single click downloaded the attachment")
	}
	if got := rowOf(ev.View().Content, "image.png"); got != row {
		t.Fatalf("focusing the attachments moved image.png from row %d to %d", row, got)
	}
	_, cmd := ev.Update(leftClick(5, row))
	if cmd == nil {
		t.Fatal("a double click did not download the attachment")
	}
	if msg, ok := cmd().(DownloadAttachmentMsg); !ok || msg.Filename != "image.png" || msg.PartID != "3" {
		t.Fatalf("the double click sent %#v, want the download of image.png", cmd())
	}

	ev.Update(leftClick(5, rowOf(frame, "quarterly-report")))
	if _, cmd := ev.Update(leftClick(5, row)); cmd != nil {
		t.Fatal("clicks on two attachments made a double click")
	}
}

// TestEmailViewIgnoresClicksOutsideItself leaves the focus alone on a click
// outside the view, such as on the log panel under it.
func TestEmailViewIgnoresClicksOutsideItself(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(layoutEmailWithExtras(), 0, 100, 30, MailboxInbox, true)
	ev.SetRowOffset(2)
	ev.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	for _, y := range []int{0, 2 + 30, 2 + 33} {
		if _, cmd := ev.Update(leftClick(5, y)); cmd != nil || !ev.focusOnAttachments {
			t.Fatalf("a click on screen row %d, outside the view, acted on it", y)
		}
	}
	ev.Update(leftClick(5, 2+ev.bodyTop()+1))
	if ev.focusOnAttachments {
		t.Fatal("a click on the body did not return the focus to it")
	}
}

// TestEmailViewChromeFollowsState lays the chrome out again whenever what
// it shows changes: the size, the focus and the remote images' state. The
// body and the chrome always fill the height.
func TestEmailViewChromeFollowsState(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	RebuildStyles()
	email := layoutEmailWithExtras()
	email.Body = `<p>hi</p><img src="https://example.com/a.png">`
	email.BodyMIMEType = "text/html"
	ev := NewEmailView(email, 0, 100, 30, MailboxInbox, false)
	check := func(step string, w, h int, want, unwanted string) {
		t.Helper()
		frame := ev.View().Content
		assertFillsScreen(t, step, frame, w, h)
		if got := ev.viewport.Height() + ev.chromeHeight(); got != h {
			t.Errorf("%s: body + chrome = %d rows, want %d", step, got, h)
		}
		text := strings.Join(strings.Fields(ansi.Strip(frame)), " ")
		if !strings.Contains(text, want) || (unwanted != "" && strings.Contains(text, unwanted)) {
			t.Errorf("%s: want %q and not %q in:\n%s", step, want, unwanted, ansi.Strip(frame))
		}
	}
	check("first layout", 100, 30, "load remote images", "back to email body")

	ev.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	check("resized", 60, 20, "reply", "")
	if rule := strings.TrimSpace(strippedRows(ev.View().Content)[ev.bodyTop()-1]); rule != strings.Repeat(emailRuleGlyph, 58) {
		t.Errorf("the header rule is %d cells wide after the resize, want 58", ansi.StringWidth(rule))
	}

	ev.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	check("attachments focused", 60, 20, "back to email body", "load remote images")
	ev.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	check("body focused", 60, 20, "load remote images", "back to email body")

	if _, cmd := ev.Update(tea.KeyPressMsg{Code: 'I', Text: "I"}); cmd == nil {
		t.Fatal("I did not start loading the remote images")
	}
	check("remote images loading", 60, 20, "loading remote images…", "load remote images")
	ev.Update(remoteImagesLoadedMsg{requestID: ev.remoteLoadID, body: &view.RenderedBody{Text: "loaded"}})
	check("remote images shown", 60, 20, "reply", "remote images")
}

// TestEmailViewPreviewLeavesEscToTheInbox leaves the back key's hint out of
// the split preview, where the inbox's esc closes the preview.
func TestEmailViewPreviewLeavesEscToTheInbox(t *testing.T) {
	RebuildStyles()
	email := layoutEmailWithExtras()
	if help := ansi.Strip(NewEmailView(email, 0, 200, 30, MailboxInbox, true).renderHelp()); !strings.Contains(help, "esc: back to inbox") {
		t.Fatalf("the full-screen reader lost its back hint: %q", help)
	}
	if help := ansi.Strip(NewEmailViewPreview(email, 200, 30, 0, 0, true).renderHelp()); strings.Contains(help, "back to inbox") {
		t.Fatalf("the preview offers esc: %q", help)
	}
}

// TestFolderInboxPreviewHoverAndScrollbar drives the email view of the
// split preview through the inbox: the hover lights up the preview's
// footer hint and asks for the hand pointer, and the preview's scrollbar
// scrolls on a click and follows a drag until the release.
func TestFolderInboxPreviewHoverAndScrollbar(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 160, 30)
	openLayoutPreview(fi, emails[0], strings.Repeat("Preview body line.\n", 60))
	ev := fi.previewPane
	if ev == nil {
		t.Fatal("the preview did not open")
	}
	plain := fi.View().Content
	hx, hy := cellOf(t, plain, "reply all")
	if !fi.Hover(hx, hy) {
		t.Fatal("hovering the preview's hint reports no change")
	}
	if got := fi.PointerShape(); got != pointerShapeHand {
		t.Fatalf("pointer shape over the preview's hint = %q, want the hand", got)
	}
	lit := fi.View().Content
	if lit == plain || ansi.Strip(lit) != ansi.Strip(plain) {
		t.Fatal("the hover over the preview's hint did not only restyle it")
	}

	r := fi.previewContentRect()
	x, top, rows := r.x+ev.scrollbarColumn(), r.y+ev.bodyTop(), ev.viewport.Height()
	fi.Hover(x, top)
	if got := fi.PointerShape(); got != pointerShapeHand {
		t.Fatalf("pointer shape over the preview's scrollbar = %q, want the hand", got)
	}
	fi.Update(leftClick(x, top+rows-1))
	if !ev.viewport.AtBottom() {
		t.Fatalf("a click at the bottom of the preview's scrollbar left it at offset %d", ev.viewport.YOffset())
	}
	fi.Update(tea.MouseMotionMsg{X: x, Y: top, Button: tea.MouseLeft})
	if ev.viewport.YOffset() != 0 {
		t.Fatalf("dragging the preview's thumb to the top left it at offset %d", ev.viewport.YOffset())
	}
	fi.Update(tea.MouseReleaseMsg{X: x, Y: top, Button: tea.MouseLeft})
	if ev.scroll.Dragging() {
		t.Fatal("the release did not reach the preview")
	}
}

// TestEmailViewCalendarInviteCard draws a meeting invite as a rounded card
// titled in its border, under the header, and drops the card on a screen
// too short for it so the body keeps its rows.
func TestEmailViewCalendarInviteCard(t *testing.T) {
	RebuildStyles()
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:1@example.com\r\n" +
		"DTSTART:20261210T150000Z\r\nDTEND:20261210T160000Z\r\nSUMMARY:Design review\r\nLOCATION:Room 4\r\n" +
		"ORGANIZER;CN=Ann:mailto:ann@example.com\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	email := readerTestEmail()
	email.Attachments = append(email.Attachments, fetcher.Attachment{Filename: "invite.ics", IsCalendarInvite: true, Data: []byte(ics)})
	ev := NewEmailView(email, 0, 100, 40, MailboxInbox, true)
	frame := ev.View().Content
	top := rowOf(frame, "Meeting Invite")
	if top != 4 || !strings.HasPrefix(strings.TrimSpace(strippedRows(frame)[top]), "╭─ "+emailInviteGlyph+" Meeting Invite ─") {
		t.Fatalf("no rounded invite card under the header:\n%s", ansi.Strip(frame))
	}
	if strings.ContainsAny(ansi.Strip(frame), "═║╔╗╚╝") {
		t.Error("the invite card still has a double border")
	}
	for _, want := range []string{"Title:    Design review", "Where:    Room 4", "1:Accept"} {
		if row := rowOf(frame, want); row <= top || row >= ev.bodyTop() {
			t.Errorf("the card does not show %q", want)
		}
	}
	ev.SetSize(100, 12)
	frame = ev.View().Content
	if rowOf(frame, "Meeting Invite") >= 0 {
		t.Error("the invite card was kept on a screen too short for it")
	}
	assertFillsScreen(t, "short email view with an invite", frame, 100, 12)
}

// TestEmailViewForgetsThePointerWhenItMoves forgets where the pointer was
// when the view moves or changes size under it (a resize, or a plugin
// moving the split preview), which no motion of the mouse reports: what is
// drawn at the old cell now is not under the pointer. Being placed where
// it already was keeps the highlight.
func TestEmailViewForgetsThePointerWhenItMoves(t *testing.T) {
	RebuildStyles()
	ev := NewEmailView(layoutEmailWithExtras(), 0, 100, 30, MailboxInbox, true)
	ev.SetColumnOffset(3)
	ev.SetRowOffset(1)
	hoverHint := func(step string) {
		t.Helper()
		x, y := cellOf(t, ev.View().Content, "reply all")
		if !ev.Hover(ev.columnOffset+x, ev.rowOffset+y) || ev.PointerShape() != pointerShapeHand {
			t.Fatalf("%s: hovering the reply all hint lit nothing", step)
		}
	}
	hoverHint("first hover")
	ev.SetColumnOffset(3)
	ev.SetRowOffset(1)
	ev.SetSize(100, 30)
	if ev.PointerShape() != pointerShapeHand {
		t.Fatal("placing the view where it was dropped the highlight")
	}
	for _, step := range []struct {
		name string
		move func()
	}{
		{"moved right", func() { ev.SetColumnOffset(9) }},
		{"moved down", func() { ev.SetRowOffset(4) }},
		{"resized", func() { ev.SetSize(100, 31) }},
	} {
		step.move()
		frame := ev.View().Content
		if ev.pointer.inside || ev.PointerShape() != "" || ev.Hover(-1, -1) || ev.View().Content != frame {
			t.Errorf("%s: the hint stayed lit where the pointer no longer is", step.name)
		}
		hoverHint(step.name)
	}
}

// TestFolderInboxPreviewForgetsThePointerWhenTheLayoutMoves drops the split
// preview's highlight when the preview moves or changes size under a
// resting pointer: on a resize of the terminal, and when a plugin hides the
// sidebar. The inbox forgets its own pointer then, and so does the preview.
func TestFolderInboxPreviewForgetsThePointerWhenTheLayoutMoves(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 160, 30)
	openLayoutPreview(fi, emails[0], strings.Repeat("Preview body line.\n", 60))
	ev := fi.previewPane
	hoverHint := func(step string) {
		t.Helper()
		x, y := cellOf(t, fi.View().Content, "reply all")
		if !fi.Hover(x, y) || !ev.pointer.inside {
			t.Fatalf("%s: hovering the preview's hint lit nothing", step)
		}
	}
	forgotten := func(step string) {
		t.Helper()
		frame := fi.View().Content
		if ev.pointer.inside || ev.Hover(-1, -1) || fi.View().Content != frame {
			t.Errorf("%s: the preview kept a highlight the pointer is not over", step)
		}
	}
	prev := uiProvider
	t.Cleanup(func() { uiProvider = prev })
	for _, step := range []struct {
		name string
		move func()
	}{
		{"taller terminal", func() { fi.Update(tea.WindowSizeMsg{Width: 160, Height: 33}) }},
		{"narrower terminal", func() { fi.Update(tea.WindowSizeMsg{Width: 150, Height: 33}) }},
		{"sidebar hidden", func() { uiProvider = &stubUIProvider{visibility: map[string]bool{"sidebar": false}} }},
	} {
		hoverHint(step.name)
		step.move()
		forgotten(step.name)
	}
}

// TestEmailViewHoverAllocatesNothing hit-tests the pointer against the
// chrome laid out before: the root passes on every move of the mouse, and
// laying the footer's hints out again on each (dozens of allocations, and
// inside tmux a run of tmux to ask whether it shows images) would make a
// moving mouse slow. The race detector allocates on its own, so the check
// is skipped under it.
func TestEmailViewHoverAllocatesNothing(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates on its own")
	}
	t.Setenv("TERM", "xterm-kitty")
	RebuildStyles()
	ev := NewEmailView(layoutEmailWithExtras(), 0, 100, 30, MailboxInbox, false)
	ev.SetColumnOffset(3)
	ev.SetRowOffset(1)
	frame := ev.View().Content
	hx, hy := cellOf(t, frame, "reply all")
	ax, ay := cellOf(t, frame, "image.png")
	cells := [][2]int{
		{3 + hx, 1 + hy},
		{3 + ax, 1 + ay},
		{3 + 10, 1 + ev.bodyTop() + 1},
		{3 + ev.scrollbarColumn(), 1 + ev.bodyTop()},
	}
	moves := 0
	allocs := testing.AllocsPerRun(100, func() {
		c := cells[moves%len(cells)]
		moves++
		ev.Hover(c[0], c[1])
		ev.PointerShape()
	})
	if allocs != 0 {
		t.Fatalf("a move of the pointer allocates %.0f times: the chrome is laid out again", allocs)
	}
}

// TestEmailViewHeaderKeepsTheBadgesInSight keeps the signature badges on
// the date line at every width, since a failed check must not go unseen:
// short of room, how long ago the email came goes first, then the badges
// move ahead of the date (which is cut instead), then they shrink to their
// glyphs.
func TestEmailViewHeaderKeepsTheBadgesInSight(t *testing.T) {
	RebuildStyles()
	email := readerTestEmail()
	date := formatAbsoluteDate(email.Date, emailDateLayout, time.Now())
	dateRow := func(width int) string {
		t.Helper()
		frame := NewEmailView(email, 0, width, 30, MailboxInbox, true).View().Content
		row := rowOf(frame, emailVerifiedGlyph)
		if row < 0 {
			t.Fatalf("width %d: no row shows the verified badge:\n%s", width, ansi.Strip(frame))
		}
		return strings.TrimSpace(strippedRows(frame)[row])
	}
	for width := 16; width <= 120; width++ {
		row := dateRow(width)
		if !strings.Contains(row, emailUnverifiedGlyph) {
			t.Errorf("width %d: the failed PGP check is cut from the date row %q", width, row)
		}
		if strings.Contains(row, "ago") && !strings.Contains(row, "PGP unverified") {
			t.Errorf("width %d: the date row %q keeps how long ago over the badges", width, row)
		}
	}
	for _, tc := range []struct {
		width  int
		prefix string
		ago    bool
	}{
		{120, date + " · 2 hours ago", true},
		{75, date + emailBadgeGap + emailVerifiedGlyph + " S/MIME verified", false},
		{55, emailVerifiedGlyph + " S/MIME verified", false},
		{30, emailVerifiedGlyph + " " + emailUnverifiedGlyph + " " + emailAttachmentGlyph + " 1", false},
	} {
		if row := dateRow(tc.width); !strings.HasPrefix(row, tc.prefix) || strings.Contains(row, "ago") != tc.ago {
			t.Errorf("width %d: date row %q, want it to start with %q (how long ago shown: %v)", tc.width, row, tc.prefix, tc.ago)
		}
	}
}

// TestEmailViewGoodBadgesAreReadableOnLightTerminals draws the verified
// badge in the accent made readable as text: on a white terminal the raw
// accent is too pale to read.
func TestEmailViewGoodBadgesAreReadableOnLightTerminals(t *testing.T) {
	useTerminalBackground(t, lipgloss.Color("#ffffff"), false)
	RebuildStyles()
	label := emailVerifiedGlyph + " S/MIME verified"
	readable := lipgloss.NewStyle().Foreground(ui.AccentStrong).Render(label)
	if pale := lipgloss.NewStyle().Foreground(ui.Success).Render(label); pale == readable {
		t.Fatal("the accent reads on white as it is, so this test proves nothing")
	}
	ev := NewEmailView(readerTestEmail(), 0, 100, 30, MailboxInbox, true)
	if row := strings.Split(ev.View().Content, "\n")[2]; !strings.Contains(row, readable) {
		t.Errorf("the verified badge is not in the readable accent: %q", row)
	}
}

// TestFolderInboxPreviewShowsTheSubjectOnce leaves the subject out of the
// split preview's header while the preview panel's title shows it, so the
// header starts with the sender; a plugin hiding the title brings it back
// into the header.
func TestFolderInboxPreviewShowsTheSubjectOnce(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 160, 30)
	openLayoutPreview(fi, emails[0], "Preview body line.")
	pane := fi.previewPaneRect()
	inPane := func() []string {
		lines := strippedRows(fi.View().Content)
		for y, line := range lines {
			lines[y] = ansi.Cut(line, pane.x, pane.x+pane.w)
		}
		return lines
	}
	subjectRows := func() []int {
		var rows []int
		for y, line := range inPane() {
			if strings.Contains(line, emails[0].Subject) {
				rows = append(rows, y)
			}
		}
		return rows
	}
	if rows := subjectRows(); len(rows) != 1 || rows[0] != pane.y {
		t.Errorf("the subject is on rows %v of the preview, want only in its title on row %d", rows, pane.y)
	}
	if first := inPane()[pane.y+1]; !strings.Contains(first, "Sender 1") {
		t.Errorf("the preview's header starts with %q, want the sender", first)
	}

	prev := uiProvider
	t.Cleanup(func() { uiProvider = prev })
	uiProvider = &stubUIProvider{visibility: map[string]bool{"header": false}}
	if rows := subjectRows(); len(rows) != 1 || rows[0] == pane.y {
		t.Errorf("without the title the subject is on rows %v, want it once, in the header", rows)
	}
}

// TestFolderInboxPreviewScrollbarIsOnThePanelBorder draws the split
// preview's scrollbar on the preview panel's right border, as every panel
// does, rather than in a column of its own inside it, and starts the
// body's text right inside the panel's padding.
func TestFolderInboxPreviewScrollbarIsOnThePanelBorder(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 160, 30)
	openLayoutPreview(fi, emails[0], strings.Repeat("Preview body line.\n", 60))
	ev := fi.previewPane
	frame := fi.View().Content
	pane, r := fi.previewPaneRect(), fi.previewContentRect()
	border := pane.x + pane.w - 1
	if got := r.x + ev.scrollbarColumn(); got != border {
		t.Errorf("the preview's scrollbar is in column %d, want the panel's border, %d", got, border)
	}
	top, rows := r.y+ev.bodyTop(), ev.viewport.Height()
	if bar := scrollbarColumn(frame, border, top, rows); !strings.HasPrefix(bar, scrollThumbGlyph) {
		t.Errorf("the border next to the body is %q, want the scrollbar with its thumb at the top", bar)
	}
	lines := strippedRows(frame)
	for y := top; y < top+rows; y++ {
		if inside := ansi.Cut(lines[y], border-2, border); strings.ContainsAny(inside, "│┃") {
			t.Errorf("row %d: a second line runs down inside the border: %q", y, inside)
		}
	}
	if x, y := cellOf(t, frame, "Preview body line."); x != r.x || y != top {
		t.Errorf("the body starts at (%d, %d), want (%d, %d), right inside the panel's padding", x, y, r.x, top)
	}
}

// TestEmailViewFooterTakesAtMostTwoRows cuts the footer's hints after two
// rows, so a narrow preview keeps its rows for the email; the hint to load
// the email's remote images leads, so the cut never drops it. In the split
// preview of an 80x24 terminal the body keeps most of the pane.
func TestEmailViewFooterTakesAtMostTwoRows(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	RebuildStyles()
	email := layoutEmailWithExtras()
	email.Body = `<p>hi</p><img src="https://example.com/a.png">`
	email.BodyMIMEType = "text/html"
	for width := 24; width <= 120; width += 8 {
		ev := NewEmailViewPreview(email, width, 21, 0, 0, false)
		rows := strippedRows(ev.View().Content)
		n := len(ev.chrome().footer)
		if n > emailFooterRows {
			t.Errorf("width %d: the footer takes %d rows", width, n)
		}
		if footer := strings.Join(rows[len(rows)-n:], " "); !strings.Contains(footer, "load remote") {
			t.Errorf("width %d: the footer %q has no hint to load the remote images", width, footer)
		}
	}

	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(5, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 80, 24)
	fi.OpenSplitPreview(emails[0].UID, "a1", nil)
	fi.Update(PreviewBodyFetchedMsg{
		UID: emails[0].UID, AccountID: "a1", Body: strings.Repeat("Preview body line.\n", 60),
		BodyMIMEType: "text/plain", Attachments: layoutEmailWithExtras().Attachments,
	})
	ev := fi.previewPane
	assertFits(t, "80x24 split preview", fi.View().Content, 80, 24)
	if n := len(ev.chrome().footer); n > emailFooterRows || ev.viewport.Height() < ev.height/2 {
		t.Errorf("80x24 split preview: the footer takes %d rows and leaves the body %d of %d", n, ev.viewport.Height(), ev.height)
	}
}

// TestEmailViewHeaderUsesTheDateFormat writes the header's date in the
// layout the user picked for the inbox, in the reader and in the split
// preview, where a new pick reaches the open preview.
func TestEmailViewHeaderUsesTheDateFormat(t *testing.T) {
	RebuildStyles()
	const iso, us = "2006-01-02 15:04", "01/02/2006 03:04 PM"
	email := readerTestEmail()
	ev := NewEmailView(email, 0, 100, 30, MailboxInbox, true)
	ev.SetDateFormat(iso)
	want := email.Date.Local().Format(iso) + " · 2 hours ago"
	if row := strippedRows(ev.View().Content)[2]; !strings.Contains(row, want) {
		t.Errorf("date row %q, want %q", row, want)
	}

	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(20, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 160, 30)
	fi.SetDateFormat(iso)
	openLayoutPreview(fi, emails[1], "Preview body line.")
	pane := fi.previewPaneRect()
	shows := func(layout string) bool {
		date := emails[1].Date.Local().Format(layout)
		for _, line := range strippedRows(fi.View().Content) {
			if strings.Contains(ansi.Cut(line, pane.x, pane.x+pane.w), date) {
				return true
			}
		}
		return false
	}
	if !shows(iso) {
		t.Error("the preview does not write the date in the inbox's layout")
	}
	fi.SetDateFormat(us)
	if !shows(us) {
		t.Error("the open preview kept the old date layout")
	}
}
