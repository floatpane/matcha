package send

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/htmltext"
	"github.com/floatpane/matcha/tui"
)

// fetchAttachment loads one MIME part from the server. It is a variable so
// tests can stub it.
var fetchAttachment = fetcher.FetchAttachmentFromMailbox

// isSignaturePart reports whether an attachment is a crypto signature or an
// internal marker that must not be forwarded as a file.
func isSignaturePart(att fetcher.Attachment) bool {
	return att.IsSMIMESignature || att.IsPGPSignature || att.Filename == "smime-status.internal"
}

// LoadForwardAttachmentsCmd loads every attachment of the email that is not
// in memory yet and returns a ForwardReadyMsg. Attachments that fail to load
// keep Err set; the composer blocks sending until the user removes them.
func LoadForwardAttachmentsCmd(cfg *config.Config, msg tui.ForwardEmailMsg, folder string) tea.Cmd {
	return func() tea.Msg {
		ready := tui.ForwardReadyMsg{
			Subject:      forwardSubject(msg.Email.Subject),
			EncryptSMIME: msg.EncryptSMIME,
			EncryptPGP:   msg.EncryptPGP,
		}
		ready.Forwarded = *NewForwardedMessage(msg.Email, nil)

		var account *config.Account
		if cfg != nil {
			account = cfg.GetAccountByID(msg.AccountID)
			if account == nil {
				account = cfg.GetFirstAccount()
			}
		}
		if folder == "" {
			folder = emailstoreFolder(msg.Mailbox)
		}

		for _, att := range msg.Email.Attachments {
			if isSignaturePart(att) {
				continue
			}
			fa := config.ForwardedAttachment{
				Filename:  forwardAttachmentName(att),
				MIMEType:  att.MIMEType,
				ContentID: trimContentID(att.ContentID),
				Inline:    att.Inline && att.ContentID != "",
			}
			switch {
			case len(att.Data) > 0:
				fa.Data = att.Data
			case account == nil:
				fa.Err = "no account configured"
			default:
				data, err := fetchAttachment(account, folder, msg.Email.UID, att.PartID, att.Encoding)
				if err != nil {
					fa.Err = err.Error()
				} else {
					fa.Data = data
				}
			}
			if fa.Err != "" {
				ready.Failed = append(ready.Failed, fa.Filename)
			} else if att.IsCalendarInvite && slices.ContainsFunc(ready.Forwarded.Attachments, func(other config.ForwardedAttachment) bool {
				return bytes.Equal(other.Data, fa.Data)
			}) {
				continue // Most invitations hold the .ics twice: for calendars and as a file.
			}
			ready.Forwarded.Attachments = append(ready.Forwarded.Attachments, fa)
		}
		return ready
	}
}

func emailstoreFolder(mb tui.MailboxKind) string {
	switch mb {
	case tui.MailboxSent:
		return "Sent"
	case tui.MailboxTrash:
		return "Trash"
	case tui.MailboxArchive:
		return "Archive"
	default:
		return "INBOX"
	}
}

// forwardSubject prefixes the subject with "Fwd:" unless it already has one.
func forwardSubject(subject string) string {
	if strings.HasPrefix(strings.ToLower(subject), "fwd:") {
		return subject
	}
	return "Fwd: " + subject
}

// forwardAttachmentName picks a display and file name for a forwarded part.
func forwardAttachmentName(att fetcher.Attachment) string {
	name := att.Filename
	if name == "" && att.Inline && att.ContentID != "" {
		name = trimContentID(att.ContentID)
	}
	if name == "" && att.IsCalendarInvite {
		name = "invite.ics"
	}
	if name == "" {
		name = "attachment"
	}
	if filepath.Ext(name) == "" && att.MIMEType != "" {
		if exts, _ := mime.ExtensionsByType(att.MIMEType); len(exts) > 0 {
			name += exts[0]
		}
	}
	return name
}

func trimContentID(cid string) string {
	return strings.Trim(cid, "<> ")
}

// NewForwardedMessage wraps the original email for a forward. The HTML body
// is kept as-is; a plain-text body is escaped and wrapped in <pre>. The
// plain-text version is derived from the HTML when no text body exists.
func NewForwardedMessage(email fetcher.Email, atts []config.ForwardedAttachment) *config.ForwardedMessage {
	date := ""
	if !email.Date.IsZero() {
		date = email.Date.Local().Format("Mon, Jan 2, 2006 at 3:04 PM")
	}
	lines := [][2]string{
		{"From", email.From},
		{"Date", date},
		{"Subject", email.Subject},
		{"To", strings.Join(email.To, ", ")},
	}
	var textHdr, htmlHdr strings.Builder
	textHdr.WriteString("\n\n---------- Forwarded message ----------\n")
	htmlHdr.WriteString("<div class=\"matcha-forward-header\" style=\"padding-left:1ex;border-left:2px solid #ccc;margin:1em 0\">---------- Forwarded message ----------<br>")
	for _, l := range lines {
		if l[1] == "" {
			continue
		}
		fmt.Fprintf(&textHdr, "%s: %s\n", l[0], l[1])
		fmt.Fprintf(&htmlHdr, "%s: %s<br>", l[0], html.EscapeString(l[1]))
	}
	htmlHdr.WriteString("</div>")

	f := &config.ForwardedMessage{HeaderHTML: htmlHdr.String(), HeaderText: textHdr.String()}
	body := strings.TrimSpace(email.Body)
	switch {
	case body == "":
	case email.BodyMIMEType == "text/html":
		f.HTML = extractHTMLBody(body)
		f.Text = htmltext.HTMLToText(body)
	default:
		f.HTML = "<pre style=\"white-space:pre-wrap\">" + html.EscapeString(body) + "</pre>"
		f.Text = body
	}
	f.Attachments = atts
	return f
}

// extractHTMLBody strips the <html>/<head>/<body> wrapper of a full document
// so the original is not nested inside the outgoing message. <style> elements
// outside the body are kept in front of the content. Fragments are returned
// as-is.
func extractHTMLBody(s string) string {
	lower := strings.ToLower(s)
	bodyStart := strings.Index(lower, "<body")
	if bodyStart < 0 {
		return s
	}
	bodyOpenEnd := strings.Index(lower[bodyStart:], ">")
	if bodyOpenEnd < 0 {
		return s
	}
	bodyOpenEnd += bodyStart + 1
	body := s[bodyOpenEnd:]
	if i := strings.Index(strings.ToLower(body), "</body"); i >= 0 {
		body = body[:i]
	}

	var b strings.Builder
	for _, tag := range [][]string{{"<style", "</style>"}} {
		b.WriteString(collectRawElements(s[:bodyStart], tag[0], tag[1]))
	}
	b.WriteString(body)
	return strings.TrimSpace(b.String())
}

// collectRawElements returns every "<tag ...>...</tag>" block in s.
func collectRawElements(s, openTag, closeTag string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	for pos := 0; ; {
		start := strings.Index(lower[pos:], openTag)
		if start < 0 {
			return b.String()
		}
		start += pos
		end := strings.Index(lower[start:], closeTag)
		if end < 0 {
			return b.String()
		}
		b.WriteString(s[start : start+end+len(closeTag)])
		pos = start + end + len(closeTag)
	}
}

// ComposeForwardedBodies builds the final plain and HTML bodies for a
// forward. Only the user's own text goes through Markdown; the original
// message is appended unchanged. Inline attachments are returned as inline
// images keyed by Content-ID and the rest as named attachments. Duplicate
// file names get a " (n)" suffix so no file is lost.
func ComposeForwardedBodies(userText string, userHTML string, f *config.ForwardedMessage) (plainBody, htmlBody string, images InlineImages, attachments map[string][]byte) {
	images = make(InlineImages)
	attachments = make(map[string][]byte)
	if f == nil {
		return userText, userHTML, images, attachments
	}
	plainBody = userText + f.HeaderText + f.Text
	htmlBody = userHTML + f.HeaderHTML + f.HTML
	for _, att := range f.Attachments {
		if att.Err != "" || len(att.Data) == 0 {
			continue
		}
		if att.Inline && att.ContentID != "" {
			images[att.ContentID] = att.Data
			continue
		}
		attachments[uniqueAttachmentName(attachments, att.Filename)] = att.Data
	}
	return plainBody, htmlBody, images, attachments
}

// HasFailedForwardedAttachments reports whether any forwarded attachment
// could not be loaded.
func HasFailedForwardedAttachments(f *config.ForwardedMessage) bool {
	if f == nil {
		return false
	}
	for _, att := range f.Attachments {
		if att.Err != "" || len(att.Data) == 0 {
			return true
		}
	}
	return false
}

// readAttachments adds the files to attachments, each under a name that is not
// taken yet. It fails rather than leave out a file the user attached.
func readAttachments(attachments map[string][]byte, paths []string) error {
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("could not read attachment %s: %w", filepath.Base(path), err)
		}
		attachments[uniqueAttachmentName(attachments, filepath.Base(path))] = data
	}
	return nil
}

func uniqueAttachmentName(taken map[string][]byte, name string) string {
	if _, exists := taken[name]; !exists {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, exists := taken[candidate]; !exists {
			return candidate
		}
	}
}

// mergeMaps copies src into dst without overwriting existing keys.
func mergeMaps(dst, src InlineImages) InlineImages {
	if dst == nil {
		dst = make(InlineImages, len(src))
	}
	for k, v := range src {
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
	return dst
}

// ErrForwardedAttachmentMissing is returned when a forward still carries an
// attachment that could not be loaded.
var ErrForwardedAttachmentMissing = errors.New("an attachment of the forwarded email could not be loaded; remove it or forward the email again")
