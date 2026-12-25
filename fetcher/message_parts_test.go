package fetcher

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"go.mozilla.org/pkcs7"

	"github.com/floatpane/matcha/config"
)

// serveMessages answers a FETCH like a server that holds the raw messages,
// which have the UIDs 1, 2 and so on.
func serveMessages(raws ...string) func(cmd string) []string {
	return func(cmd string) []string {
		uid, _ := strconv.Atoi(strings.Fields(cmd)[2])
		raw := raws[uid-1]
		reply := fmt.Sprintf("* %d FETCH (UID %d", uid, uid)
		if strings.Contains(cmd, "BODYSTRUCTURE") {
			reply += " BODYSTRUCTURE " + structureReply(imapserver.ExtractBodyStructure(strings.NewReader(raw)))
		}
		for _, section := range fetchSectionRe.FindAllStringSubmatch(cmd, -1) {
			if !strings.HasPrefix(section[1], "HEADER") {
				content := imapserver.ExtractBodySection(strings.NewReader(raw), &imap.FetchItemBodySection{Part: parsePartID(section[1])})
				reply += fmt.Sprintf(" BODY[%s] {%d}\r\n%s", section[1], len(content), content)
			}
		}
		return []string{reply + ")"}
	}
}

// structureReply writes the structure of a message like a server.
func structureReply(bs imap.BodyStructure) string {
	list := func(params map[string]string) string {
		if len(params) == 0 {
			return "NIL"
		}
		var items []string
		for _, key := range slices.Sorted(maps.Keys(params)) {
			items = append(items, strconv.Quote(key), strconv.Quote(params[key]))
		}
		return "(" + strings.Join(items, " ") + ")"
	}
	if mp, ok := bs.(*imap.BodyStructureMultiPart); ok {
		var children string
		for _, child := range mp.Children {
			children += structureReply(child)
		}
		return fmt.Sprintf("(%s %q %s%s)", children, mp.Subtype, list(mp.Extended.Params), strings.Repeat(" NIL", 3))
	}
	sp := bs.(*imap.BodyStructureSinglePart)
	reply := fmt.Sprintf("(%q %q %s %q NIL %q %d", sp.Type, sp.Subtype, list(sp.Params), sp.ID, sp.Encoding, sp.Size)
	if msg := sp.MessageRFC822; msg != nil {
		reply += fmt.Sprintf(" (NIL %q%s) %s", msg.Envelope.Subject, strings.Repeat(" NIL", 8), structureReply(msg.BodyStructure))
	}
	if sp.MessageRFC822 != nil || sp.Text != nil {
		reply += " 1"
	}
	disposition := "NIL"
	if d := sp.Disposition(); d != nil {
		disposition = fmt.Sprintf("(%q %s)", d.Value, list(d.Params))
	}
	return reply + " NIL " + disposition + " NIL NIL)"
}

// multipartOf returns a multipart with the given parts, which is a message or
// a part of one.
func multipartOf(subtype string, parts ...string) string {
	boundary := "b" + strconv.Itoa(len(parts)) + subtype
	return "Content-Type: multipart/" + subtype + "; boundary=" + boundary + "\n\n--" + boundary + "\n" +
		strings.Join(parts, "\n--"+boundary+"\n") + "\n--" + boundary + "--\n"
}

// TestOpenMessage opens messages over IMAP and from a Maildir, which have to
// show the same text and the same files.
func TestOpenMessage(t *testing.T) {
	const (
		plain = "Content-Type: text/plain; charset=utf-8\n\n"
		html  = "Content-Type: text/html; charset=utf-8\n\n"
		pdf   = "Content-Type: application/pdf; name=a.pdf\n\nPDF"
	)
	tests := []struct {
		name, raw, text string
		files           []string // name=content
	}{
		{
			"HTML file", multipartOf("mixed", plain+"Hi", "Content-Type: text/html; name=report.html\nContent-Disposition: attachment\n\n<h1>81%</h1>"),
			"Hi", []string{"report.html=<h1>81%</h1>"},
		},
		{
			"files not marked as such", multipartOf("mixed", plain+"Hi", "Content-Type: text/html; name=report.html\n\n<h1>81%</h1>", "Content-Type: text/plain\nContent-Disposition: inline; filename=log.txt\n\nlog"),
			"Hi", []string{"report.html=<h1>81%</h1>", "log.txt=log"},
		},
		{
			"text around a file", multipartOf("mixed", plain+"one", pdf, plain+"two"),
			"one\n\ntwo", []string{"a.pdf=PDF"},
		},
		{
			"HTML around a file", multipartOf("alternative", plain+"one two", multipartOf("mixed", html+"<html><body><p>one</p></body></html>", pdf, html+"<html><body><p>two</p></body></html>")),
			"<html><head></head><body><p>one</p><br/>\n<p>two</p></body></html>", []string{"a.pdf=PDF"},
		},
		{
			"files without a name", multipartOf("mixed", plain+"Hi",
				"Content-Type: application/pdf\nContent-Disposition: attachment\n\nPDF",
				"Content-Type: message/rfc822\nContent-Disposition: inline\n\nSubject: =?utf-8?Q?Re:_caf=C3=A9_a/b?=\n\noriginal",
				"Content-Type: message/rfc822\n\nFrom: b@example.com\n\noriginal",
				"Content-Type: image/jpeg\nContent-ID: <pic>\n\nJPEG",
				"Content-Type: text/plain\nContent-Disposition: attachment\n\nlog",
				"Content-Type: message/delivery-status\n\nAction: failed"),
			"Hi", []string{
				"attachment.pdf=PDF",
				"Re- café a-b.eml=Subject: =?utf-8?Q?Re:_caf=C3=A9_a/b?=\r\n\r\noriginal",
				"message.eml=From: b@example.com\r\n\r\noriginal",
				"image.jpeg=JPEG",
				"attachment.txt=log",
				"attachment.txt=Action: failed",
			},
		},
		{
			"calendar file without a name", multipartOf("alternative", plain+"Come", html+"<p>Come</p>", "Content-Type: text/calendar\n\nBEGIN:VCALENDAR"),
			"<p>Come</p>", []string{"invite.ics=BEGIN:VCALENDAR"},
		},
		{
			// Exchange gives its texts a Content-ID.
			"versions of the text", multipartOf("alternative", "Content-Type: text/plain; name=body.txt\n\nHi", "Content-Type: text/x-amp-html\n\n<html amp4email>", "Content-Type: text/html; name=body.html\nContent-ID: <x>\n\n<p>Hi</p>"),
			"<p>Hi</p>", nil,
		},
		{"only a file", pdf, "", []string{"a.pdf=PDF"}},
		{
			"only a text file", "Content-Type: text/plain\nContent-Disposition: inline; filename=log.txt\n\nlog",
			"log", []string{"log.txt=log"},
		},
		{
			"broken encodings", multipartOf("mixed",
				"Content-Type: text/plain\nContent-Transfer-Encoding: quoted-printable\n\npage one\x0c=3D page two",
				"Content-Type: application/pdf; name=a.pdf\nContent-Transfer-Encoding: base64\n\nUERG Uw=\n-- \nfooter of the list"),
			"page one\x0c= page two", []string{"a.pdf=PDFS"},
		},
	}

	raws := make([]string, len(tests))
	for i, tt := range tests {
		raws[i] = strings.ReplaceAll(tt.raw, "\n", "\r\n")
	}
	imapAccount := startMoveIMAPServer(t, &moveServer{fetch: serveMessages(raws...)})
	for i, tt := range tests {
		root := makeMaildirRoot(t)
		if err := os.WriteFile(filepath.Join(root, "new", "1.host"), []byte(raws[i]), 0o600); err != nil {
			t.Fatal(err)
		}
		maildir := maildirAccount(root)
		listed, err := FetchMailboxEmails(maildir, "INBOX", 0, 0)
		if err != nil || len(listed) != 1 {
			t.Fatalf("listed %+v, %v", listed, err)
		}
		for account, uid := range map[*config.Account]uint32{imapAccount: uint32(i + 1), maildir: listed[0].UID} {
			t.Run(tt.name+" "+account.Protocol, func(t *testing.T) {
				text, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", uid)
				if err != nil || text != tt.text {
					t.Errorf("text = %q, %v; want %q", text, err, tt.text)
				}
				var files []string
				for _, att := range atts {
					content, err := FetchAttachmentFromMailbox(account, "INBOX", uid, att.PartID, att.Encoding)
					if err != nil {
						t.Errorf("%s: %v", att.Filename, err)
					}
					files = append(files, att.Filename+"="+string(content))
				}
				if !slices.Equal(files, tt.files) {
					t.Errorf("files = %q, want %q", files, tt.files)
				}
			})
		}
	}
}

// TestOpenEncryptedMessage opens a message with a file that PGP encrypted, and
// one that only has an encrypted file attached.
func TestOpenEncryptedMessage(t *testing.T) {
	keys, entity := newPGPTestAccount(t)
	encrypted := bareArmoredMessage(t, entity, strings.ReplaceAll(multipartOf("mixed",
		"Content-Type: text/plain\n\nContract attached.",
		"Content-Type: application/pdf; name=contract.pdf\nContent-Disposition: attachment\nContent-Transfer-Encoding: base64\n\nUERG",
		"Content-Type: text/plain\n\nRegards"), "\n", "\r\n"))
	message := multipartOf("encrypted", "Content-Type: application/pgp-encrypted\n\nVersion: 1", "Content-Type: application/octet-stream\n\n"+string(encrypted))
	file := multipartOf("mixed", "Content-Type: text/plain\n\nHi", "Content-Type: application/octet-stream; name=a.pdf.asc\n\n"+string(bareArmoredMessage(t, entity, "PDF")))
	account := startMoveIMAPServer(t, &moveServer{fetch: serveMessages(strings.ReplaceAll(message, "\n", "\r\n"), strings.ReplaceAll(file, "\n", "\r\n"))})

	for _, tt := range []struct {
		uid              uint32
		key, text, files string
	}{
		{1, keys.PGPPrivateKey, "Contract attached.\n\nRegards", "contract.pdf=PDF pgp-status.internal="},
		{1, "", "**PGP Decryption Failed:** pgp: private key path not configured\n", "encrypted.asc="},
		{2, keys.PGPPrivateKey, "Hi", "a.pdf.asc="},
		{2, "", "Hi", "a.pdf.asc="},
	} {
		account.PGPPrivateKey = tt.key
		text, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", tt.uid)
		if err != nil || text != tt.text {
			t.Errorf("text = %q, %v; want %q", text, err, tt.text)
		}
		files := make([]string, 0, len(atts))
		for _, att := range atts {
			files = append(files, att.Filename+"="+string(att.Data))
			// The server cannot send a part of what is encrypted.
			if att.Data != nil && att.PartID != "" {
				t.Errorf("%s has the part ID %q", att.Filename, att.PartID)
			}
		}
		if got := strings.Join(files, " "); got != tt.files {
			t.Errorf("files = %q, want %q", got, tt.files)
		}
	}
}

// TestOpenSignedAndEncryptedMessage opens a message that S/MIME signed and
// then encrypted, as Outlook does it.
func TestOpenSignedAndEncryptedMessage(t *testing.T) {
	pair := newTestTLSCertificate(t)
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	signed, err := pkcs7.NewSignedData([]byte("Content-Type: text/plain\r\nContent-Disposition: inline\r\n\r\nsecret"))
	if err != nil {
		t.Fatal(err)
	}
	if err := signed.AddSigner(cert, pair.PrivateKey, pkcs7.SignerInfoConfig{}); err != nil {
		t.Fatal(err)
	}
	der, err := signed.Finish()
	if err != nil {
		t.Fatal(err)
	}
	const header = "Content-Type: application/pkcs7-mime; name=smime.p7m\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	encrypted, err := pkcs7.Encrypt([]byte(header+base64.StdEncoding.EncodeToString(der)), []*x509.Certificate{cert})
	if err != nil {
		t.Fatal(err)
	}
	account := startMoveIMAPServer(t, &moveServer{fetch: serveMessages(header + base64.StdEncoding.EncodeToString(encrypted))})
	account.SMIMECert = filepath.Join(t.TempDir(), "cert.pem")
	account.SMIMEKey = filepath.Join(t.TempDir(), "key.pem")
	for path, block := range map[string]*pem.Block{
		account.SMIMECert: {Type: "CERTIFICATE", Bytes: cert.Raw},
		account.SMIMEKey:  {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(pair.PrivateKey.(*rsa.PrivateKey))},
	} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	text, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", 1)
	if err != nil || text != "secret" {
		t.Errorf("text = %q, %v; want secret", text, err)
	}
	if len(atts) != 1 || !atts[0].IsSMIMEEncrypted || !atts[0].IsSMIMESignature {
		t.Errorf("attachments = %+v, want only the status: encrypted and signed", atts)
	}
}

// TestOpenMessageWithUnreadableStructure opens a message whose structure
// go-imap cannot read, which takes the message as a whole.
func TestOpenMessageWithUnreadableStructure(t *testing.T) {
	raw := strings.ReplaceAll(multipartOf("report", "Content-Type: text/plain\n\nNot delivered", "Content-Type: message/rfc822\n\nSubject: Hi\n\nHello"), "\n", "\r\n")
	account := startMoveIMAPServer(t, &moveServer{fetch: func(cmd string) []string {
		if strings.Contains(cmd, "BODYSTRUCTURE") {
			return []string{"* 1 FETCH (UID 1 BODYSTRUCTURE broken)"}
		}
		return serveMessages(raw)(cmd)
	}})
	text, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", 1)
	if err != nil || text != "Not delivered" {
		t.Errorf("text = %q, %v; want Not delivered", text, err)
	}
	if len(atts) != 1 || atts[0].Filename != "Hi.eml" || !bytes.Contains(atts[0].Data, []byte("Hello")) || atts[0].PartID != "" {
		t.Errorf("attachments = %+v, want the message that was not delivered", atts)
	}
}

// TestAttachmentWithoutPartID: without a part ID the server sends the whole
// message, which would be saved under the name of the attachment.
func TestAttachmentWithoutPartID(t *testing.T) {
	account := startMoveIMAPServer(t, &moveServer{fetch: serveMessages("Subject: hi\r\n\r\nHello")})
	if data, err := FetchAttachmentFromMailbox(account, "INBOX", 1, "", ""); err == nil {
		t.Errorf("got %q without an error", data)
	}
}

// TestUnreadableDateIsTheDateOfArrival lists a message whose Date header
// go-imap cannot read.
func TestUnreadableDateIsTheDateOfArrival(t *testing.T) {
	account := startMoveIMAPServer(t, &moveServer{fetch: func(cmd string) []string {
		reply := `* 1 FETCH (UID 1 FLAGS () ENVELOPE ("Do, 24 Dez 2026 10:00" "Hi"` + strings.Repeat(" NIL", 8) + `)`
		if strings.Contains(cmd, "INTERNALDATE") {
			reply += ` INTERNALDATE "24-Dec-2026 10:00:05 +0100"`
		}
		return []string{reply + ")"}
	}})
	emails, err := FetchMailboxEmails(account, "INBOX", 0, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("listed %+v, %v", emails, err)
	}
	if want := time.Date(2026, 12, 24, 9, 0, 5, 0, time.UTC); !emails[0].Date.Equal(want) {
		t.Errorf("date = %v, want %v", emails[0].Date, want)
	}
}

// TestOpenMessageFetches checks which parts are fetched to open a message, and
// that it takes one FETCH unless a server or a large image gets in the way.
func TestOpenMessageFetches(t *testing.T) {
	image := func(name, disposition, content string) string {
		return "Content-Type: image/png; name=" + name + ".png\nContent-ID: <" + name + "@x>\nContent-Disposition: " + disposition + "\n\n" + content
	}
	large := strings.Repeat("A", maxImagesAhead/2+1)
	message := multipartOf("mixed",
		multipartOf("related",
			"Content-Type: text/html\n\n<p>Hi</p><img src='cid:a&#64;x'><img src='cid:b@x'>",
			"Content-Type: image/png; name=a.png\nContent-ID: <a@x>\n\nA",
			image("b", "inline", "B")),
		"Content-Type: text/calendar\n\nBEGIN:VCALENDAR",
		image("gmail", "attachment", "C"), // Gmail gives all files a Content-ID.
		"Content-Type: application/pdf; name=a.pdf\n\nPDF",
		"Content-Type: application/pgp-keys; name=key.asc\n\nKEY")
	const files = "inline a.png=A, inline b.png=B, invite.ics=BEG, gmail.png=, a.pdf=, key.asc="

	for _, tt := range []struct {
		name, raw      string
		sent           func(cmd string) string // the part of a FETCH that the server answers
		fetches, files string
	}{
		{"text, images and invite", message, nil, "[1.1][1.2][1.3][2]", files},
		{
			"server refuses many parts", message, func(cmd string) string {
				if strings.Count(cmd, "[") > 1 {
					return ""
				}
				return cmd
			},
			"[1.1][1.2][1.3][2] [1.1] [1.2][1.3] [1.2] [1.3] [2]", files,
		},
		{
			"server leaves parts out", message, func(cmd string) string {
				first, _, _ := strings.Cut(cmd, "]")
				return first + "]"
			},
			"[1.1][1.2][1.3][2] [1.2][1.3] [1.3] [2]", files,
		},
		{
			"signature", multipartOf("signed", "Content-Type: text/plain\n\nHi", "Content-Type: application/pgp-signature; name=signature.asc\n\nSIG"),
			nil, "[1][2][]", "signature.asc=SIG",
		},
		{
			"large images", multipartOf("related", "Content-Type: text/html\n\nHi <img src='cid:b@x'>", image("a", "inline", large), image("b", "inline", large), image("c", "inline", large)),
			nil, "[1][2] [3]", "inline a.png=AAA, inline b.png=AAA, inline c.png=",
		},
		{
			"photo in a plain text", multipartOf("mixed", "Content-Type: text/plain\n\nHi", image("a", "inline", "A")),
			nil, "[1]", "inline a.png=",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			serve := serveMessages(strings.ReplaceAll(tt.raw, "\n", "\r\n"))
			srv := &moveServer{fetch: func(cmd string) []string {
				if tt.sent != nil {
					if cmd = tt.sent(cmd); cmd == "" {
						return nil
					}
				}
				return serve(cmd)
			}}
			text, _, atts, err := FetchEmailBodyFromMailbox(startMoveIMAPServer(t, srv), "INBOX", 1)
			if err != nil || !strings.Contains(text, "Hi") {
				t.Errorf("text = %q, %v", text, err)
			}
			var listed []string
			for _, att := range atts {
				file := fmt.Sprintf("%s=%.3s", att.Filename, att.Data)
				if att.Inline {
					file = "inline " + file
				}
				listed = append(listed, file)
			}
			if got := strings.Join(listed, ", "); got != tt.files {
				t.Errorf("files = %s\nwant %s", got, tt.files)
			}

			var fetches []string
			for _, cmd := range srv.commands(t) {
				if strings.Contains(cmd, "FETCH") && !strings.Contains(cmd, "BODYSTRUCTURE") {
					var parts string
					for _, section := range fetchSectionRe.FindAllStringSubmatch(cmd, -1) {
						parts += "[" + section[1] + "]"
					}
					fetches = append(fetches, parts)
				}
			}
			if got := strings.Join(fetches, " "); got != tt.fetches {
				t.Errorf("fetched %s\nwant    %s", got, tt.fetches)
			}
		})
	}
}

// TestOpenMessageWithManyImages: a server may refuse a command of more than
// 1000 bytes.
func TestOpenMessageWithManyImages(t *testing.T) {
	parts := make([]string, 61)
	parts[0] = "Content-Type: text/html\n\n"
	for i := 1; i < len(parts); i++ {
		parts[0] += fmt.Sprintf("<img src='cid:%d@x'>", i)
		parts[i] = fmt.Sprintf("Content-Type: image/png\nContent-ID: <%d@x>\n\nPNG", i)
	}
	srv := &moveServer{fetch: serveMessages(strings.ReplaceAll(multipartOf("related", parts...), "\n", "\r\n"))}
	_, _, atts, err := FetchEmailBodyFromMailbox(startMoveIMAPServer(t, srv), "INBOX", 1)
	if err != nil || len(atts) != 60 || slices.ContainsFunc(atts, func(att Attachment) bool { return string(att.Data) != "PNG" }) {
		t.Errorf("got %+v, %v; want 60 images", atts, err)
	}
	cmds := srv.commands(t)
	if n := srv.count("UID FETCH"); n != 3 || slices.ContainsFunc(cmds, func(cmd string) bool { return len(cmd) > 1000 }) {
		t.Errorf("%d FETCHes, want 3 of at most 1000 bytes: %q", n, cmds)
	}
}
