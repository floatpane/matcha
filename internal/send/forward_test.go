package send

import (
	"bytes"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/sender"
	"github.com/floatpane/matcha/tui"
)

// A forwarded HTML body must not be run through Markdown: indented lines
// would turn into code blocks and blank lines would split tags.
func TestComposeForwardedBodiesKeepsHTMLOriginal(t *testing.T) {
	original := "<html>\n<head><style>p{color:red}</style></head>\n<body>\n    <p>indented</p>\n\n        <img src=\"cid:pic\">\n</body>\n</html>"
	wantHTML := "<style>p{color:red}</style>\n    <p>indented</p>\n\n        <img src=\"cid:pic\">"
	f := NewForwardedMessage(fetcher.Email{
		From:         "Ann <ann@example.com>",
		To:           []string{"bob@example.com"},
		Subject:      "Hi <there>",
		Body:         original,
		BodyMIMEType: "text/html",
	}, []config.ForwardedAttachment{
		{Filename: "report.pdf", Data: []byte("one")},
		{Filename: "report.pdf", Data: []byte("two")},
		{Filename: "logo", ContentID: "pic", Inline: true, Data: []byte("png")},
	})

	plain, htmlBody, images, atts := ComposeForwardedBodies("note\n", "<p>note</p>", f)
	if !strings.HasSuffix(htmlBody, wantHTML) {
		t.Fatalf("original HTML changed:\n%s", htmlBody)
	}
	if strings.Contains(htmlBody, "<html") || strings.Contains(htmlBody, "<body") {
		t.Fatalf("full document nested in the forward:\n%s", htmlBody)
	}
	if strings.Count(htmlBody, "Forwarded message") != 1 || strings.Count(plain, "Forwarded message") != 1 {
		t.Fatalf("forward header must appear once\nhtml:\n%s\nplain:\n%s", htmlBody, plain)
	}
	if !strings.Contains(htmlBody, "Hi &lt;there&gt;") || !strings.Contains(plain, "Subject: Hi <there>") {
		t.Fatalf("header escaping wrong\nhtml:\n%s\nplain:\n%s", htmlBody, plain)
	}
	if !strings.Contains(plain, "indented") || strings.Contains(plain, "<p>") {
		t.Fatalf("plain-text part should be readable text, got:\n%s", plain)
	}
	if got := atts["report.pdf"]; string(got) != "one" {
		t.Fatalf("first report.pdf = %q, want %q", got, "one")
	}
	if got := atts["report (2).pdf"]; string(got) != "two" {
		t.Fatalf("second report.pdf = %q, want %q under a unique name", got, "two")
	}
	if got := images["pic"]; string(got) != "png" {
		t.Fatalf("inline image not keyed by Content-ID: %#v", images)
	}
}

func TestNewForwardedMessagePlainTextOriginal(t *testing.T) {
	f := NewForwardedMessage(fetcher.Email{Body: "  hi <b>  ", BodyMIMEType: "text/plain"}, nil)
	if f.Text != "hi <b>" || f.HTML != "<pre style=\"white-space:pre-wrap\">hi &lt;b&gt;</pre>" {
		t.Fatalf("got text %q html %q", f.Text, f.HTML)
	}
}

// Signature parts are not files and must not be forwarded as attachments.
func TestLoadForwardAttachmentsSkipsSignaturesAndRecordsFailures(t *testing.T) {
	orig := fetchAttachment
	t.Cleanup(func() { fetchAttachment = orig })
	fetchAttachment = func(_ *config.Account, folder string, uid uint32, partID, _ string) ([]byte, error) {
		if folder != "Work" || uid != 7 {
			t.Fatalf("fetched from %q uid %d, want Work uid 7", folder, uid)
		}
		if partID == "3" {
			return nil, errBoom{}
		}
		return []byte("data:" + partID), nil
	}
	email := fetcher.Email{UID: 7, Subject: "Fwd: already", Attachments: []fetcher.Attachment{
		{Filename: "a.pdf", PartID: "1"},
		{Filename: "sig.p7s", PartID: "2", IsSMIMESignature: true},
		{Filename: "smime-status.internal", PartID: "2.1"},
		{Filename: "b.pdf", PartID: "3"},
		{Filename: "", PartID: "4", Data: []byte("inline"), Inline: true, ContentID: "<x@y>", MIMEType: "image/png"},
	}}
	got := LoadForwardAttachmentsCmd(&config.Config{Accounts: []config.Account{{ID: "a"}}}, tui.ForwardEmailMsg{Email: email, AccountID: "a"}, "Work")()
	ready, ok := got.(tui.ForwardReadyMsg)
	if !ok {
		t.Fatalf("got %T", got)
	}
	if ready.Subject != "Fwd: already" {
		t.Fatalf("subject = %q", ready.Subject)
	}
	atts := ready.Forwarded.Attachments
	if len(atts) != 3 {
		t.Fatalf("got %d attachments: %#v", len(atts), atts)
	}
	if string(atts[0].Data) != "data:1" || atts[0].Err != "" {
		t.Fatalf("first attachment = %#v", atts[0])
	}
	if atts[1].Err == "" || string(atts[1].Data) != "" {
		t.Fatalf("failed attachment = %#v", atts[1])
	}
	if atts[2].Filename != "x@y.png" || atts[2].ContentID != "x@y" || !atts[2].Inline || string(atts[2].Data) != "inline" {
		t.Fatalf("inline attachment = %#v", atts[2])
	}
	if len(ready.Failed) != 1 || ready.Failed[0] != "b.pdf" {
		t.Fatalf("failed = %#v", ready.Failed)
	}
}

const inviteICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:1@example.com\r\n" +
	"DTSTART:20270101T100000Z\r\nDTEND:20270101T110000Z\r\nSUMMARY:Board\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

// The reader shows an invitation as a card instead of in the attachment list,
// but a forward has to carry its files.
func TestForwardCarriesCalendarFiles(t *testing.T) {
	reader := tui.NewEmailView(fetcher.Email{Subject: "Board", Body: "Please come", Attachments: []fetcher.Attachment{
		{MIMEType: "text/calendar", IsCalendarInvite: true, Data: []byte(inviteICS)},
		{Filename: "invite.ics", MIMEType: "application/ics", IsCalendarInvite: true, Data: []byte(inviteICS)},
		{Filename: "dinner.ics", MIMEType: "text/calendar", IsCalendarInvite: true, Data: []byte("not a calendar")},
		{Filename: "agenda.pdf", MIMEType: "application/pdf", Data: []byte("pdf")},
	}}, 0, 80, 24, tui.MailboxInbox, true)
	_, cmd := reader.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	forward, ok := cmd().(tui.ForwardEmailMsg)
	if !ok {
		t.Fatal("f did not forward the email")
	}

	ready := LoadForwardAttachmentsCmd(nil, forward, "INBOX")().(tui.ForwardReadyMsg)
	got := map[string]string{}
	for _, att := range ready.Forwarded.Attachments {
		got[att.Filename] = string(att.Data)
	}
	want := map[string]string{"agenda.pdf": "pdf", "invite.ics": inviteICS, "dinner.ics": "not a calendar"}
	if !maps.Equal(got, want) || len(ready.Forwarded.Attachments) != len(want) {
		t.Errorf("forwarded %d files %q, want %q", len(ready.Forwarded.Attachments), got, want)
	}
}

type errBoom struct{}

func (errBoom) Error() string { return "boom" }

// A forward whose attachment failed to load must not be sent silently.
func TestSendEmailBlocksOnFailedForwardedAttachment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	svc := &recordingService{}
	deps := &Dependencies{Service: svc, Config: &config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}}}}
	msg := SendEmailCmd(deps, tui.SendEmailMsg{
		To:        "b@example.com",
		AccountID: "a",
		Forwarded: &config.ForwardedMessage{Attachments: []config.ForwardedAttachment{{Filename: "x.pdf", Err: "boom"}}},
	})()
	res, ok := msg.(tui.EmailResultMsg)
	if !ok || res.Err == nil {
		t.Fatalf("got %#v, want error", msg)
	}
	if svc.queued {
		t.Fatal("email was queued without its attachment")
	}
}

type capturingService struct {
	recordingService
	plain, html string
	images      map[string][]byte
	attachments map[string][]byte
}

func (c *capturingService) QueueEmail(_ string, _, _, _ []string, _ string, body, htmlBody string, images, attachments map[string][]byte, _ string, _ []string, _, _, _, _ bool, _ int, _ []byte, _ string) (string, error) {
	c.plain, c.html, c.images, c.attachments = body, htmlBody, images, attachments
	return "job", nil
}

// buildQueued sends msg through SendEmailCmd and builds the MIME message the
// daemon would deliver for what was queued.
func buildQueued(t *testing.T, msg tui.SendEmailMsg) *mail.Message {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	svc := &capturingService{}
	account := config.Account{ID: "a", Email: "a@example.com"}
	deps := &Dependencies{Service: svc, Config: &config.Config{Accounts: []config.Account{account}}}
	msg.AccountID = "a"
	msg.To = "b@example.com"
	if res, ok := SendEmailCmd(deps, msg)().(tui.EmailQueuedMsg); !ok {
		t.Fatalf("SendEmailCmd = %#v, want EmailQueuedMsg", res)
	}
	raw, err := sender.BuildEmail(&account, []string{"b@example.com"}, nil, nil, msg.Subject, svc.plain, svc.html, svc.images, svc.attachments, "", nil, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// walkParts returns the decoded body of every leaf part keyed by media type.
func walkParts(t *testing.T, header textproto.MIMEHeader, body io.Reader) map[string]string {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		out := map[string]string{}
		mr := multipart.NewReader(body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				return out
			}
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range walkParts(t, p.Header, p) {
				out[k] = v
			}
		}
	}
	if header.Get("Content-Transfer-Encoding") == "quoted-printable" {
		body = quotedprintable.NewReader(body)
	}
	b, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{mediaType: string(b)}
}

// A forward whose note and header are plain text still carries the
// original's HTML; it must not be dropped by the plain-text shortcut.
func TestForwardOfHTMLEmailKeepsHTMLPart(t *testing.T) {
	f := NewForwardedMessage(fetcher.Email{
		From:         "ann@example.com",
		To:           []string{"bob@example.com"},
		Subject:      "Offer",
		Body:         "<p>See <a href=\"https://example.com/deal\">the deal</a></p>",
		BodyMIMEType: "text/html",
	}, nil)
	m := buildQueued(t, tui.SendEmailMsg{Subject: "Fwd: Offer", Body: "fyi", Forwarded: f})

	parts := walkParts(t, textproto.MIMEHeader(m.Header), m.Body)
	if !strings.Contains(parts["text/html"], `<a href="https://example.com/deal">the deal</a>`) {
		t.Fatalf("original HTML missing, parts: %#v", parts)
	}
	if !strings.Contains(parts["text/plain"], "fyi") {
		t.Fatalf("note missing from plain part: %#v", parts)
	}
}

// An ordinary plain email stays a single text/plain part.
func TestPlainEmailStaysPlainTextOnly(t *testing.T) {
	m := buildQueued(t, tui.SendEmailMsg{Subject: "hi", Body: "just some text\n\nsecond paragraph"})

	if ct := m.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", ct)
	}
}
