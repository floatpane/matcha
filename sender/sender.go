package sender

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/emersion/go-pgpmail"
	"github.com/floatpane/matcha/clib"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/httpclient"
	"github.com/floatpane/matcha/internal/loglevel"
	"github.com/floatpane/matcha/pgp"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"go.mozilla.org/pkcs7"
)

// xoauth2Auth implements the SMTP XOAUTH2 authentication mechanism for OAuth2.
// See https://developers.google.com/gmail/imap/xoauth2-protocol
type xoauth2Auth struct {
	username, token string
}

func (a *xoauth2Auth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	resp := fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", a.username, a.token)
	return "XOAUTH2", []byte(resp), nil
}

func (a *xoauth2Auth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		// Server sent an error challenge; respond with empty to finish.
		return []byte{}, nil
	}
	return nil, nil
}

// loginAuth implements the SMTP LOGIN authentication mechanism.
// Some SMTP servers (e.g. Mailo) only support LOGIN and not PLAIN.
type loginAuth struct {
	username, password string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.TrimSpace(string(fromServer))
	switch strings.ToLower(prompt) {
	case "username:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected LOGIN prompt: %s", prompt)
	}
}

// randReader is the source of randomness for boundary generation. It is a
// variable so tests can swap it with a deterministic or failing reader. By
// default it is crypto/rand.Reader.
var (
	randReader = rand.Reader
	osHostname = os.Hostname
)

// smimeOuterBoundary returns a fresh, high-entropy MIME boundary for an S/MIME
// multipart/signed wrapper. If crypto/rand cannot supply randomness it returns
// an error rather than degrading to a predictable, time-based fallback.
func smimeOuterBoundary() (string, error) {
	var rb [12]byte
	if _, err := io.ReadFull(randReader, rb[:]); err != nil {
		return "", fmt.Errorf("smime: failed to read random bytes for outer boundary: %w", err)
	}
	return "signed-" + fmt.Sprintf("%x", rb[:]), nil
}

// smtpHelloHostname returns the hostname used in the SMTP HELO/EHLO greeting.
// It falls back to localhost when the OS hostname cannot be read.
func smtpHelloHostname() string {
	hostname, err := osHostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		return "localhost"
	}
	return hostname
}

// extractBareEmail extracts just the email address from a formatted address
// like "Name <email@example.com>" or returns the input if it's already bare.
// This is needed for SMTP MAIL FROM command which requires only the email address.
func extractBareEmail(addr string) string {
	if addr == "" {
		return ""
	}
	parsed, err := mail.ParseAddress(addr)
	if err != nil {
		// If parsing fails, return as-is (it might already be bare)
		return addr
	}
	return parsed.Address
}

// generateMessageID creates a unique Message-ID header whose domain is the
// domain of the from address ("localhost" when it has none).
func generateMessageID(from string) string {
	domain := "localhost"
	if bare := extractBareEmail(from); strings.Contains(bare, "@") {
		if d := bare[strings.LastIndex(bare, "@")+1:]; d != "" {
			domain = d
		}
	}
	buf := make([]byte, 16)
	_, err := rand.Read(buf)
	if err != nil {
		return fmt.Sprintf("<%d@%s>", time.Now().UnixNano(), domain)
	}
	return fmt.Sprintf("<%x@%s>", buf, domain)
}

var headerNewlineReplacer = strings.NewReplacer("\r", " ", "\n", " ")

// formatAddressList renders addresses for a To/Cc/From header, RFC 2047
// encoding non-ASCII display names. Entries that do not parse are kept as given.
func formatAddressList(addrs []string) string {
	var out []string
	for _, entry := range addrs {
		entry = strings.TrimSpace(headerNewlineReplacer.Replace(entry))
		if entry == "" {
			continue
		}
		parsed, err := mail.ParseAddressList(entry)
		if err != nil || len(parsed) == 0 {
			out = append(out, entry) // e.g. a group such as "undisclosed-recipients:;"
			continue
		}
		if len(parsed) == 1 && parsed[0].Name == "" {
			out = append(out, entry) // nothing to encode; keeps a quoted local part
			continue
		}
		for _, a := range parsed {
			if a.Name == "" {
				out = append(out, a.Address)
			} else {
				out = append(out, a.String())
			}
		}
	}
	return strings.Join(out, ", ")
}

// normalizeMessageIDs returns the IDs wrapped in angle brackets, without
// empties or duplicates, in first-seen order.
func normalizeMessageIDs(ids ...string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, entry := range ids {
		for id := range strings.FieldsSeq(entry) {
			if !strings.HasPrefix(id, "<") {
				id = "<" + id
			}
			if !strings.HasSuffix(id, ">") {
				id += ">"
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

// foldedHeader renders "name: <id1> <id2> ..." folding before any ID that would push
// the line past 78 characters (RFC 5322 2.2.3).
func foldedHeader(name string, ids []string) string {
	var b strings.Builder
	b.WriteString(name + ":")
	lineLen := len(name) + 1
	for i, id := range ids {
		if i > 0 && lineLen+1+len(id) > 78 {
			b.WriteString("\r\n")
			lineLen = 0
		}
		b.WriteString(" " + id)
		lineLen += 1 + len(id)
	}
	return b.String()
}

// writeMessageHeaders writes the top-level From/To/Cc/Subject/Date/Message-ID/
// MIME-Version and threading headers shared by every message the sender builds.
// Values are sanitised and RFC 2047 encoded where needed.
func writeMessageHeaders(msg *bytes.Buffer, account *config.Account, to, cc []string, subject, inReplyTo string, references []string) {
	fmt.Fprintf(msg, "From: %s\r\n", formatAddressList([]string{account.FormatFromHeader()}))
	fmt.Fprintf(msg, "To: %s\r\n", formatAddressList(to))
	if cc := formatAddressList(cc); cc != "" {
		fmt.Fprintf(msg, "Cc: %s\r\n", cc)
	}
	encodedSubject := mime.QEncoding.Encode("utf-8", headerNewlineReplacer.Replace(subject))
	fmt.Fprintf(msg, "Subject: %s\r\n", strings.ReplaceAll(encodedSubject, "?= =?", "?=\r\n =?"))
	fmt.Fprintf(msg, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(msg, "Message-ID: %s\r\n", generateMessageID(account.GetSendAsEmail()))
	msg.WriteString("MIME-Version: 1.0\r\n")

	if parent := normalizeMessageIDs(inReplyTo); len(parent) > 0 {
		fmt.Fprintf(msg, "In-Reply-To: %s\r\n", parent[0])
		refs := slices.DeleteFunc(normalizeMessageIDs(references...), func(id string) bool { return id == parent[0] })
		fmt.Fprintf(msg, "%s\r\n", foldedHeader("References", append(refs, parent[0])))
	}
}

// containsMarkup returns true if the string contains Markdown or HTML elements.
func containsMarkup(body string) bool {
	// Parse the Markdown into an AST. We will consider most AST node kinds as
	// markup, but treat bare/autolinks (raw URLs) as plaintext for this
	// detection: if a link node's visible text equals its destination (or is
	// the destination wrapped in <>), we allow it.
	source := []byte(body)
	md := goldmark.New()
	reader := text.NewReader(source)
	doc := md.Parser().Parse(reader)

	var hasMarkup bool
	ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) { //nolint:errcheck,gosec
		if !entering {
			return ast.WalkContinue, nil
		}

		switch node.Kind() {
		case ast.KindDocument, ast.KindParagraph, ast.KindText:
			// not considered formatting
			return ast.WalkContinue, nil
		case ast.KindLink:
			// Check if this is an autolink/raw URL: the link's text equals the
			// destination. If so, don't treat it as markup for our purposes.
			linkNode, ok := node.(*ast.Link)
			if !ok {
				hasMarkup = true
				return ast.WalkStop, nil
			}

			// Collect the visible text of the link
			var b strings.Builder
			for c := node.FirstChild(); c != nil; c = c.NextSibling() {
				if txt, ok := c.(*ast.Text); ok {
					b.Write(txt.Segment.Value(source))
				} else {
					// non-text content inside link -> treat as markup
					hasMarkup = true
					return ast.WalkStop, nil
				}
			}
			linkText := b.String()
			dest := string(linkNode.Destination)

			// Normalize common autolink representations and allow them.
			if linkText == dest || linkText == "<"+dest+">" {
				return ast.WalkContinue, nil
			}

			// Otherwise treat as markup
			hasMarkup = true
			return ast.WalkStop, nil
		default:
			hasMarkup = true
			return ast.WalkStop, nil
		}
	})
	return hasMarkup
}

// detectPlaintextOnly returns true when the body contains only plain text
// (no images, no attachments, no markdown/HTML formatting that requires
// multipart) and htmlBody adds nothing: it is empty or just the rendering of
// body. Any other HTML, such as a forwarded original, must be sent.
func detectPlaintextOnly(body, htmlBody string, images, attachments map[string][]byte) bool {
	if len(images) > 0 || len(attachments) > 0 {
		return false
	}
	if htmlBody != "" && htmlBody != string(clib.MarkdownToHTML([]byte(body))) {
		return false
	}
	return !containsMarkup(body)
}

func writeQuotedPrintable(w io.Writer, body string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := fmt.Fprint(qp, body); err != nil {
		return fmt.Errorf("quoted-printable encoding failed: %w", err)
	}
	if err := qp.Close(); err != nil {
		return fmt.Errorf("quoted-printable encoding failed: %w", err)
	}
	return nil
}

// SendEmail constructs a multipart message with plain text, HTML, embedded images, and attachments.
// BuildEmail builds a complete MIME email message (including any PGP/S/MIME
// signing and encryption) without connecting to SMTP. The returned bytes can
// be passed to DeliverRaw for deferred or grace-period delivery.
func BuildEmail(account *config.Account, to, cc, bcc []string, subject, plainBody, htmlBody string, images map[string][]byte, attachments map[string][]byte, inReplyTo string, references []string, signSMIME, encryptSMIME, signPGP, encryptPGP bool) ([]byte, error) {
	return buildEmailMsg(account, to, cc, bcc, subject, plainBody, htmlBody, images, attachments, inReplyTo, references, signSMIME, encryptSMIME, signPGP, encryptPGP)
}

// DeliverRaw sends a pre-built raw MIME message via SMTP without rebuilding it.
// allRecipients must be the full envelope recipient list (to + cc + bcc).
func DeliverRaw(account *config.Account, allRecipients []string, rawMsg []byte) error {
	smtpServer := account.GetSMTPServer()
	if smtpServer == "" {
		return fmt.Errorf("unsupported or missing service_provider: %s", account.ServiceProvider)
	}
	return deliverSMTP(account, smtpServer, account.GetSMTPPort(), allRecipients, rawMsg)
}

func SendEmail(account *config.Account, to, cc, bcc []string, subject, plainBody, htmlBody string, images map[string][]byte, attachments map[string][]byte, inReplyTo string, references []string, signSMIME bool, encryptSMIME bool, signPGP bool, encryptPGP bool) ([]byte, error) {
	smtpServer := account.GetSMTPServer()
	smtpPort := account.GetSMTPPort()

	if smtpServer == "" {
		return nil, fmt.Errorf("unsupported or missing service_provider: %s", account.ServiceProvider)
	}

	rawMsg, err := buildEmailMsg(account, to, cc, bcc, subject, plainBody, htmlBody, images, attachments, inReplyTo, references, signSMIME, encryptSMIME, signPGP, encryptPGP)
	if err != nil {
		return nil, err
	}

	allRecipients := append(append([]string{}, to...), append(cc, bcc...)...)
	if err := deliverSMTP(account, smtpServer, smtpPort, allRecipients, rawMsg); err != nil {
		return nil, err
	}
	return rawMsg, nil
}

func buildEmailMsg(account *config.Account, to, cc, bcc []string, subject, plainBody, htmlBody string, images map[string][]byte, attachments map[string][]byte, inReplyTo string, references []string, signSMIME, encryptSMIME, signPGP, encryptPGP bool) ([]byte, error) { //nolint:gocyclo
	// prepare final message buffer and S/MIME payload placeholder
	var msg bytes.Buffer
	writeMessageHeaders(&msg, account, to, cc, subject, inReplyTo, references)

	var payloadToEncrypt []byte
	var innerBodyBytes []byte

	// Detect plaintext-only mode
	plaintextOnly := detectPlaintextOnly(plainBody, htmlBody, images, attachments)

	// If plaintext-only mode is requested, build a single text/plain part (or a multipart/signed wrapper when signing)
	if plaintextOnly {
		if len(images) > 0 || len(attachments) > 0 {
			return nil, errors.New("plaintext-only messages cannot contain attachments or inline images")
		}

		// Build quoted-printable encoded body
		var encBody bytes.Buffer
		if err := writeQuotedPrintable(&encBody, plainBody); err != nil {
			return nil, err
		}
		encodedBody := encBody.Bytes()

		// Build the canonical MIME part (headers + body) used for signing/encryption
		var partBuf bytes.Buffer
		fmt.Fprintf(&partBuf, "Content-Type: text/plain; charset=UTF-8; format=flowed\r\n")
		fmt.Fprintf(&partBuf, "Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		partBuf.Write(encodedBody)
		canonicalPart := partBuf.Bytes()

		if signSMIME {
			if account.SMIMECert == "" || account.SMIMEKey == "" {
				return nil, errors.New("S/MIME certificate or key path is missing")
			}

			certData, err := os.ReadFile(account.SMIMECert)
			if err != nil {
				return nil, err
			}
			keyData, err := os.ReadFile(account.SMIMEKey)
			if err != nil {
				return nil, err
			}

			certBlock, _ := pem.Decode(certData)
			if certBlock == nil {
				return nil, errors.New("failed to parse certificate PEM")
			}
			cert, err := x509.ParseCertificate(certBlock.Bytes)
			if err != nil {
				return nil, err
			}

			keyBlock, _ := pem.Decode(keyData)
			if keyBlock == nil {
				return nil, errors.New("failed to parse private key PEM")
			}
			privKey, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
			if err != nil {
				privKey, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
				if err != nil {
					return nil, err
				}
			}

			// canonicalize the part (normalize newlines)
			canonicalBody := bytes.ReplaceAll(canonicalPart, []byte("\r\n"), []byte("\n"))
			canonicalBody = bytes.ReplaceAll(canonicalBody, []byte("\n"), []byte("\r\n"))

			signedData, err := pkcs7.NewSignedData(canonicalBody)
			if err != nil {
				return nil, err
			}
			if err := signedData.AddSigner(cert, privKey, pkcs7.SignerInfoConfig{}); err != nil {
				return nil, err
			}
			detachedSig, err := signedData.Finish()
			if err != nil {
				return nil, err
			}

			outerBoundary, err := smimeOuterBoundary()
			if err != nil {
				return nil, err
			}
			var signedMsg bytes.Buffer
			fmt.Fprintf(&signedMsg, "Content-Type: multipart/signed; protocol=\"application/pkcs7-signature\"; micalg=\"sha-256\"; boundary=\"%s\"\r\n\r\n", outerBoundary)
			fmt.Fprintf(&signedMsg, "This is a cryptographically signed message in MIME format.\r\n\r\n")
			fmt.Fprintf(&signedMsg, "--%s\r\n", outerBoundary)
			signedMsg.Write(canonicalBody)
			fmt.Fprintf(&signedMsg, "\r\n--%s\r\n", outerBoundary)
			fmt.Fprintf(&signedMsg, "Content-Type: application/pkcs7-signature; name=\"smime.p7s\"\r\n")
			fmt.Fprintf(&signedMsg, "Content-Transfer-Encoding: base64\r\n")
			fmt.Fprintf(&signedMsg, "Content-Disposition: attachment; filename=\"smime.p7s\"\r\n\r\n")
			signedMsg.WriteString(clib.WrapBase64(base64.StdEncoding.EncodeToString(detachedSig)))
			fmt.Fprintf(&signedMsg, "\r\n--%s--\r\n", outerBoundary)

			if encryptSMIME {
				payloadToEncrypt = bytes.ReplaceAll(signedMsg.Bytes(), []byte("\r\n"), []byte("\n"))
				payloadToEncrypt = bytes.ReplaceAll(payloadToEncrypt, []byte("\n"), []byte("\r\n"))
			} else {
				msg.Write(signedMsg.Bytes())
			}
		} else {
			// Not signing: either encrypt the canonical part or send as plain single-part
			canonicalBody := bytes.ReplaceAll(canonicalPart, []byte("\r\n"), []byte("\n"))
			canonicalBody = bytes.ReplaceAll(canonicalBody, []byte("\n"), []byte("\r\n"))
			if encryptSMIME {
				payloadToEncrypt = canonicalBody
			} else {
				// Write Content-Type and body as top-level single part
				fmt.Fprintf(&msg, "Content-Type: text/plain; charset=UTF-8; format=flowed\r\n")
				fmt.Fprintf(&msg, "Content-Transfer-Encoding: quoted-printable\r\n\r\n")
				msg.Write(encodedBody)
			}
		}
	} else {
		// --- Non-plaintext path: build multipart/mixed with related/alternative, images and attachments ---
		var innerMsg bytes.Buffer
		innerWriter := multipart.NewWriter(&innerMsg)
		innerHeaders := fmt.Sprintf("Content-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", innerWriter.Boundary())

		// --- Body Part (multipart/related) ---
		relatedHeader := textproto.MIMEHeader{}
		relatedBoundary := "related-" + innerWriter.Boundary()
		relatedHeader.Set("Content-Type", "multipart/related; boundary=\""+relatedBoundary+"\"")
		relatedPartWriter, err := innerWriter.CreatePart(relatedHeader)
		if err != nil {
			return nil, err
		}
		relatedWriter := multipart.NewWriter(relatedPartWriter)
		relatedWriter.SetBoundary(relatedBoundary) //nolint:errcheck,gosec

		// --- Alternative Part (text and html) ---
		altHeader := textproto.MIMEHeader{}
		altBoundary := "alt-" + innerWriter.Boundary()
		altHeader.Set("Content-Type", "multipart/alternative; boundary=\""+altBoundary+"\"")
		altPartWriter, err := relatedWriter.CreatePart(altHeader)
		if err != nil {
			return nil, err
		}
		altWriter := multipart.NewWriter(altPartWriter)
		altWriter.SetBoundary(altBoundary) //nolint:errcheck,gosec

		// Plain text part
		textHeader := textproto.MIMEHeader{
			"Content-Type":              {"text/plain; charset=UTF-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		}
		textPart, err := altWriter.CreatePart(textHeader)
		if err != nil {
			return nil, err
		}
		if err := writeQuotedPrintable(textPart, plainBody); err != nil {
			return nil, err
		}

		// HTML part
		htmlHeader := textproto.MIMEHeader{
			"Content-Type":              {"text/html; charset=UTF-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		}
		htmlPart, err := altWriter.CreatePart(htmlHeader)
		if err != nil {
			return nil, err
		}
		if err := writeQuotedPrintable(htmlPart, htmlBody); err != nil {
			return nil, err
		}

		altWriter.Close() //nolint:errcheck,gosec

		// --- Inline Images ---
		for cid, data := range images {
			ext := filepath.Ext(strings.Split(cid, "@")[0])
			mimeType := mime.TypeByExtension(ext)
			if mimeType == "" {
				// Forwarded images keep their original Content-ID, which may
				// carry no extension; detect the type from the bytes instead.
				mimeType = http.DetectContentType(data)
			}

			imgHeader := textproto.MIMEHeader{}
			imgHeader.Set("Content-Type", mimeType)
			imgHeader.Set("Content-Transfer-Encoding", "base64")
			imgHeader.Set("Content-ID", "<"+cid+">")
			imgHeader.Set("Content-Disposition", "inline; filename=\""+cid+"\"")

			imgPart, err := relatedWriter.CreatePart(imgHeader)
			if err != nil {
				return nil, err
			}
			// Encode raw image bytes to base64, then wrap at 76 chars per MIME rules
			encodedImg := base64.StdEncoding.EncodeToString(data)
			imgPart.Write([]byte(clib.WrapBase64(encodedImg))) //nolint:errcheck,gosec
		}

		relatedWriter.Close() //nolint:errcheck,gosec

		// --- Attachments ---
		for filename, data := range attachments {
			mimeType := mime.TypeByExtension(filepath.Ext(filename))
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}

			partHeader := textproto.MIMEHeader{}
			partHeader.Set("Content-Type", mimeType)
			partHeader.Set("Content-Transfer-Encoding", "base64")
			partHeader.Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))

			attachmentPart, err := innerWriter.CreatePart(partHeader)
			if err != nil {
				return nil, err
			}
			encodedData := base64.StdEncoding.EncodeToString(data)
			// MIME requires base64 to be line-wrapped at 76 characters
			attachmentPart.Write([]byte(clib.WrapBase64(encodedData))) //nolint:errcheck,gosec
		}

		innerWriter.Close() //nolint:errcheck,gosec

		innerBodyBytes = append([]byte(innerHeaders), innerMsg.Bytes()...)

		// If not signing, and not encrypting, write the multipart body now;
		// when only encrypting, the entity itself is what gets encrypted.
		if !signSMIME && !encryptSMIME {
			fmt.Fprintf(&msg, "Content-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", innerWriter.Boundary())
			msg.Write(innerMsg.Bytes())
		} else if !signSMIME {
			payloadToEncrypt = bytes.ReplaceAll(innerBodyBytes, []byte("\r\n"), []byte("\n"))
			payloadToEncrypt = bytes.ReplaceAll(payloadToEncrypt, []byte("\n"), []byte("\r\n"))
		}
	}

	// Handle S/MIME Detached Signing for non-plaintext messages
	if signSMIME && len(innerBodyBytes) > 0 {
		if account.SMIMECert == "" || account.SMIMEKey == "" {
			return nil, errors.New("S/MIME certificate or key path is missing")
		}

		certData, err := os.ReadFile(account.SMIMECert)
		if err != nil {
			return nil, err
		}
		keyData, err := os.ReadFile(account.SMIMEKey)
		if err != nil {
			return nil, err
		}

		certBlock, _ := pem.Decode(certData)
		if certBlock == nil {
			return nil, errors.New("failed to parse certificate PEM")
		}
		cert, err := x509.ParseCertificate(certBlock.Bytes)
		if err != nil {
			return nil, err
		}

		keyBlock, _ := pem.Decode(keyData)
		if keyBlock == nil {
			return nil, errors.New("failed to parse private key PEM")
		}
		privKey, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
		if err != nil {
			privKey, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
			if err != nil {
				return nil, err
			}
		}

		canonicalBody := bytes.ReplaceAll(innerBodyBytes, []byte("\r\n"), []byte("\n"))
		canonicalBody = bytes.ReplaceAll(canonicalBody, []byte("\n"), []byte("\r\n"))

		signedData, err := pkcs7.NewSignedData(canonicalBody)
		if err != nil {
			return nil, err
		}
		if err := signedData.AddSigner(cert, privKey, pkcs7.SignerInfoConfig{}); err != nil {
			return nil, err
		}
		detachedSig, err := signedData.Finish()
		if err != nil {
			return nil, err
		}

		outerBoundary, err := smimeOuterBoundary()
		if err != nil {
			return nil, err
		}
		var signedMsg bytes.Buffer
		fmt.Fprintf(&signedMsg, "Content-Type: multipart/signed; protocol=\"application/pkcs7-signature\"; micalg=\"sha-256\"; boundary=\"%s\"\r\n\r\n", outerBoundary)
		fmt.Fprintf(&signedMsg, "This is a cryptographically signed message in MIME format.\r\n\r\n")
		fmt.Fprintf(&signedMsg, "--%s\r\n", outerBoundary)
		signedMsg.Write(canonicalBody)
		fmt.Fprintf(&signedMsg, "\r\n--%s\r\n", outerBoundary)
		fmt.Fprintf(&signedMsg, "Content-Type: application/pkcs7-signature; name=\"smime.p7s\"\r\n")
		fmt.Fprintf(&signedMsg, "Content-Transfer-Encoding: base64\r\n")
		fmt.Fprintf(&signedMsg, "Content-Disposition: attachment; filename=\"smime.p7s\"\r\n\r\n")
		signedMsg.WriteString(clib.WrapBase64(base64.StdEncoding.EncodeToString(detachedSig)))
		fmt.Fprintf(&signedMsg, "\r\n--%s--\r\n", outerBoundary)

		if encryptSMIME {
			payloadToEncrypt = bytes.ReplaceAll(signedMsg.Bytes(), []byte("\r\n"), []byte("\n"))
			payloadToEncrypt = bytes.ReplaceAll(payloadToEncrypt, []byte("\n"), []byte("\r\n"))
		} else {
			msg.Write(signedMsg.Bytes())
		}
	}

	// Handle S/MIME Encryption
	if encryptSMIME {
		// Include the sender's own email so it can be decrypted in the Sent folder
		allRecipients := append([]string{account.Email}, to...)
		allRecipients = append(allRecipients, cc...)
		allRecipients = append(allRecipients, bcc...)

		cfgDir, _ := config.GetConfigDir()
		certsDir := filepath.Join(cfgDir, "certs")
		var certs []*x509.Certificate
		var missingCerts []string

		for _, em := range allRecipients {
			em = strings.TrimSpace(em)
			if strings.Contains(em, "<") {
				parts := strings.Split(em, "<")
				if len(parts) == 2 {
					em = strings.TrimSuffix(parts[1], ">")
				}
			}

			var certPath string
			// If this is our own account, use the path from settings rather than requiring it in the certs folder
			if strings.EqualFold(em, account.Email) && account.SMIMECert != "" {
				certPath = account.SMIMECert
			} else {
				certPath = filepath.Join(certsDir, em+".pem")
			}

			certData, err := os.ReadFile(certPath)
			if err != nil {
				missingCerts = append(missingCerts, em)
				continue
			}
			block, _ := pem.Decode(certData)
			if block == nil {
				missingCerts = append(missingCerts, em)
				continue
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				missingCerts = append(missingCerts, em)
				continue
			}
			certs = append(certs, cert)
		}

		if len(missingCerts) > 0 {
			return nil, fmt.Errorf("cannot encrypt: missing or invalid S/MIME certificates for: %s", strings.Join(missingCerts, ", "))
		}

		encryptedDer, err := pkcs7.Encrypt(payloadToEncrypt, certs)
		if err != nil {
			return nil, err
		}

		msg.WriteString("Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name=\"smime.p7m\"\r\n")
		msg.WriteString("Content-Transfer-Encoding: base64\r\n")
		msg.WriteString("Content-Disposition: attachment; filename=\"smime.p7m\"\r\n\r\n")
		msg.WriteString(clib.WrapBase64(base64.StdEncoding.EncodeToString(encryptedDer)))
	}

	// Handle PGP Signing (if enabled and not already signed with S/MIME)
	var pgpPayload []byte
	if signPGP && !signSMIME {
		// Sign what has been built so far. payloadToEncrypt is the S/MIME
		// plaintext, already encrypted into msg: signing it would send it in clear.
		signed, err := signEmailPGP(msg.Bytes(), account)
		if err != nil {
			return nil, fmt.Errorf("PGP signing failed: %w", err)
		}

		if encryptPGP {
			// Will encrypt the signed message
			pgpPayload = signed
		} else {
			// Not encrypting, so write signed message now
			msg.Reset()
			msg.Write(signed)
		}
	}

	// Handle PGP Encryption (if enabled and not already encrypted with S/MIME)
	if encryptPGP && !encryptSMIME {
		allRecipients := append([]string{}, to...)
		allRecipients = append(allRecipients, cc...)
		allRecipients = append(allRecipients, bcc...)

		toEncrypt := msg.Bytes()
		if len(pgpPayload) > 0 {
			toEncrypt = pgpPayload // the signed message
		}

		encrypted, err := encryptEmailPGP(toEncrypt, allRecipients, account)
		if err != nil {
			return nil, fmt.Errorf("PGP encryption failed: %w", err)
		}

		msg.Reset()
		msg.Write(encrypted)
	}

	return msg.Bytes(), nil
}

// deliverSMTP sends rawMsg to allRecipients via SMTP using account credentials.
func deliverSMTP(account *config.Account, smtpServer string, smtpPort int, allRecipients []string, rawMsg []byte) error {
	addr := net.JoinHostPort(smtpServer, fmt.Sprintf("%d", smtpPort))

	smtpUser := account.GetSMTPUsername()
	smtpPass := account.GetSMTPPassword()
	if smtpPass == "" {
		smtpPass = account.ResolvePassword()
	}
	plainAuth := smtp.PlainAuth("", smtpUser, smtpPass, smtpServer)
	loginAuthFallback := &loginAuth{username: smtpUser, password: smtpPass}

	tlsConfig := &tls.Config{
		ServerName:         smtpServer,
		InsecureSkipVerify: account.Insecure, //nolint:gosec
		MinVersion:         tls.VersionTLS12,
		ClientSessionCache: account.GetClientSessionCache(),
		VerifyConnection: func(cs tls.ConnectionState) error {
			loglevel.Debugf("SMTP TLS connection resumed: %t", cs.DidResume)
			return nil
		},
	}

	var c *smtp.Client
	var err error

	if smtpPort == 465 {
		dialer := tls.Dialer{
			NetDialer: &net.Dialer{Timeout: httpclient.SMTPDialTimeout},
			Config:    tlsConfig,
		}
		conn, dialErr := dialer.DialContext(context.Background(), "tcp", addr)
		if dialErr != nil {
			return dialErr
		}
		c, err = smtp.NewClient(conn, smtpServer)
		if err != nil {
			conn.Close() //nolint:errcheck,gosec
			return err
		}
	} else {
		nd := &net.Dialer{Timeout: httpclient.SMTPDialTimeout}
		conn, dialErr := nd.DialContext(context.Background(), "tcp", addr)
		if dialErr != nil {
			return dialErr
		}
		c, err = smtp.NewClient(conn, smtpServer)
		if err != nil {
			conn.Close() //nolint:errcheck,gosec
			return err
		}
	}
	defer c.Close() //nolint:errcheck

	if err = c.Hello(smtpHelloHostname()); err != nil {
		return err
	}

	if smtpPort != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err = c.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
	}

	if ok, mechs := c.Extension("AUTH"); ok {
		mechList := strings.ToUpper(mechs)
		switch {
		case account.IsOAuth2():
			token, tokenErr := config.GetOAuth2Token(account.Email)
			if tokenErr != nil {
				return fmt.Errorf("oauth2: %w", tokenErr)
			}
			err = c.Auth(&xoauth2Auth{username: account.Email, token: token})
		case strings.Contains(mechList, "PLAIN"):
			err = c.Auth(plainAuth)
		case strings.Contains(mechList, "LOGIN"):
			err = c.Auth(loginAuthFallback)
		default:
			err = c.Auth(plainAuth)
		}
		if err != nil {
			return err
		}
	}

	// Send Envelope
	if err = c.Mail(extractBareEmail(account.GetSendAsEmail())); err != nil {
		return err
	}
	for _, r := range allRecipients {
		if err = c.Rcpt(r); err != nil {
			return err
		}
	}

	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(rawMsg); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// SendCalendarReply sends an iMIP (RFC 6047) calendar reply.
// Google Calendar requires:
// - multipart/alternative with text/plain + text/calendar; method=REPLY
// - text/calendar part must NOT be Content-Disposition: attachment
func SendCalendarReply(account *config.Account, to []string, subject, plainBody string, icsData []byte, inReplyTo string, references []string) ([]byte, error) { //nolint:gocyclo
	smtpServer := account.GetSMTPServer()
	smtpPort := account.GetSMTPPort()

	if smtpServer == "" {
		return nil, fmt.Errorf("unsupported or missing service_provider: %s", account.ServiceProvider)
	}

	smtpUser := account.GetSMTPUsername()
	smtpPass := account.GetSMTPPassword()
	if smtpPass == "" {
		smtpPass = account.ResolvePassword()
	}
	plainAuth := smtp.PlainAuth("", smtpUser, smtpPass, smtpServer)
	loginAuthFallback := &loginAuth{username: smtpUser, password: smtpPass}

	var msg bytes.Buffer
	writeMessageHeaders(&msg, account, to, nil, subject, inReplyTo, references)

	// Build multipart/mixed containing:
	//   multipart/alternative (text/plain + text/calendar inline)
	//   + attached .ics file
	// Gmail needs both the inline text/calendar AND the .ics attachment
	var outerMsg bytes.Buffer
	outerWriter := multipart.NewWriter(&outerMsg)

	fmt.Fprintf(&msg, "Content-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", outerWriter.Boundary())

	// multipart/alternative part (text/plain + text/calendar)
	altHeader := textproto.MIMEHeader{}
	var altMsg bytes.Buffer
	altWriter := multipart.NewWriter(&altMsg)
	altHeader.Set("Content-Type", fmt.Sprintf("multipart/alternative; boundary=\"%s\"", altWriter.Boundary()))

	altPart, err := outerWriter.CreatePart(altHeader)
	if err != nil {
		return nil, err
	}

	// text/plain part
	plainHeader := textproto.MIMEHeader{}
	plainHeader.Set("Content-Type", "text/plain; charset=UTF-8")
	plainHeader.Set("Content-Transfer-Encoding", "quoted-printable")
	plainPart, err := altWriter.CreatePart(plainHeader)
	if err != nil {
		return nil, err
	}
	qp := quotedprintable.NewWriter(plainPart)
	if _, err := fmt.Fprint(qp, plainBody); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}

	// text/calendar inline part (Outlook/Mac Mail use this)
	calHeader := textproto.MIMEHeader{}
	calHeader.Set("Content-Type", "text/calendar; charset=UTF-8; method=REPLY")
	calHeader.Set("Content-Transfer-Encoding", "base64")
	calPart, err := altWriter.CreatePart(calHeader)
	if err != nil {
		return nil, err
	}
	if _, err := calPart.Write([]byte(clib.WrapBase64(base64.StdEncoding.EncodeToString(icsData)))); err != nil {
		return nil, err
	}

	if err := altWriter.Close(); err != nil {
		return nil, err
	}
	if _, err := altPart.Write(altMsg.Bytes()); err != nil {
		return nil, err
	}

	// .ics file attachment (Gmail uses this)
	attachHeader := textproto.MIMEHeader{}
	attachHeader.Set("Content-Type", "application/ics; name=\"invite.ics\"")
	attachHeader.Set("Content-Disposition", "attachment; filename=\"invite.ics\"")
	attachHeader.Set("Content-Transfer-Encoding", "base64")
	attachPart, err := outerWriter.CreatePart(attachHeader)
	if err != nil {
		return nil, err
	}
	if _, err := attachPart.Write([]byte(clib.WrapBase64(base64.StdEncoding.EncodeToString(icsData)))); err != nil {
		return nil, err
	}

	if err := outerWriter.Close(); err != nil {
		return nil, err
	}
	if _, err := msg.Write(outerMsg.Bytes()); err != nil {
		return nil, err
	}

	// Send via SMTP
	addr := net.JoinHostPort(smtpServer, fmt.Sprintf("%d", smtpPort))

	tlsConfig := &tls.Config{
		ServerName:         smtpServer,
		InsecureSkipVerify: account.Insecure, //nolint:gosec
		MinVersion:         tls.VersionTLS12,
		ClientSessionCache: account.GetClientSessionCache(),
		VerifyConnection: func(cs tls.ConnectionState) error {
			loglevel.Debugf("SMTP TLS connection resumed: %t", cs.DidResume)
			return nil
		},
	}

	var c *smtp.Client

	if smtpPort == 465 {
		dialer := tls.Dialer{
			NetDialer: &net.Dialer{Timeout: httpclient.SMTPDialTimeout},
			Config:    tlsConfig,
		}
		conn, err := dialer.DialContext(context.Background(), "tcp", addr)
		if err != nil {
			return nil, err
		}
		c, err = smtp.NewClient(conn, smtpServer)
		if err != nil {
			conn.Close() //nolint:errcheck,gosec
			return nil, err
		}
	} else {
		nd := &net.Dialer{Timeout: httpclient.SMTPDialTimeout}
		conn, dialErr := nd.DialContext(context.Background(), "tcp", addr)
		if dialErr != nil {
			return nil, dialErr
		}
		c, err = smtp.NewClient(conn, smtpServer)
		if err != nil {
			conn.Close() //nolint:errcheck,gosec
			return nil, err
		}
	}
	defer c.Close() //nolint:errcheck

	if err = c.Hello(smtpHelloHostname()); err != nil {
		return nil, err
	}

	if smtpPort != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err = c.StartTLS(tlsConfig); err != nil {
				return nil, err
			}
		}
	}

	if ok, mechs := c.Extension("AUTH"); ok {
		mechList := strings.ToUpper(mechs)
		switch {
		case account.IsOAuth2():
			token, tokenErr := config.GetOAuth2Token(account.Email)
			if tokenErr != nil {
				return nil, fmt.Errorf("oauth2: %w", tokenErr)
			}
			err = c.Auth(&xoauth2Auth{username: account.Email, token: token})
		case strings.Contains(mechList, "PLAIN"):
			err = c.Auth(plainAuth)
		case strings.Contains(mechList, "LOGIN"):
			err = c.Auth(loginAuthFallback)
		default:
			err = c.Auth(plainAuth)
		}
		if err != nil {
			return nil, err
		}
	}

	if err = c.Mail(extractBareEmail(account.GetSendAsEmail())); err != nil {
		return nil, err
	}
	for _, r := range to {
		if err = c.Rcpt(r); err != nil {
			return nil, err
		}
	}

	w, err := c.Data()
	if err != nil {
		return nil, err
	}
	_, err = w.Write(msg.Bytes())
	if err != nil {
		return nil, err
	}
	err = w.Close()
	if err != nil {
		return nil, err
	}

	rawMsg := make([]byte, len(msg.Bytes()))
	copy(rawMsg, msg.Bytes())

	if err := c.Quit(); err != nil {
		return nil, err
	}

	return rawMsg, nil
}

// signEmailPGP signs the message payload with PGP and returns a multipart/signed message.
// Supports both file-based keys and YubiKey hardware tokens.
func signEmailPGP(payload []byte, account *config.Account) ([]byte, error) {
	// Check if using YubiKey
	if account.PGPKeySource == "yubikey" {
		return signEmailPGPWithYubiKey(payload, account)
	}

	// Default to file-based signing
	if account.PGPPrivateKey == "" {
		return nil, errors.New("PGP private key path is missing")
	}

	// Load private key
	keyFile, err := os.ReadFile(account.PGPPrivateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to read PGP private key: %w", err)
	}

	// Try to parse as armored keyring first
	entityList, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(keyFile))
	if err != nil {
		// Try binary format
		entityList, err = openpgp.ReadKeyRing(bytes.NewReader(keyFile))
		if err != nil {
			return nil, fmt.Errorf("failed to parse PGP key: %w", err)
		}
	}

	if len(entityList) == 0 {
		return nil, errors.New("no PGP keys found in keyring")
	}

	// Decrypt the private key if it's encrypted
	entity := entityList[0]
	if entity.PrivateKey != nil && entity.PrivateKey.Encrypted {
		passphrase := []byte(account.PGPPIN) // reuse PIN field for passphrase
		if err := entity.DecryptPrivateKeys(passphrase); err != nil {
			return nil, fmt.Errorf("failed to decrypt PGP private key: %w", err)
		}
	}

	// Split payload into transport headers (From, To, Subject, etc.) and body.
	// pgpmail.Sign needs the transport headers in its header param so they
	// appear at the top level of the output, not inside the signed part.
	// Content headers (Content-Type, etc.) stay with the body as the signed part.
	header, bodyPayload := pgp.SplitTransportHeaders(payload)

	// Create multipart/signed message using go-pgpmail
	var signed bytes.Buffer

	mw, err := pgpmail.Sign(&signed, header, entity, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create PGP signer: %w", err)
	}

	// Write the body (content headers + body) to be signed
	if _, err := mw.Write(bodyPayload); err != nil {
		return nil, fmt.Errorf("failed to write message for signing: %w", err)
	}

	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("failed to finalize PGP signature: %w", err)
	}

	return signed.Bytes(), nil
}

// signEmailPGPWithYubiKey signs the message payload using a YubiKey hardware token.
func signEmailPGPWithYubiKey(payload []byte, account *config.Account) ([]byte, error) {
	// Get PIN from account (loaded from keyring)
	pin := account.PGPPIN
	if pin == "" {
		return nil, fmt.Errorf("YubiKey PIN not configured - please set it in account settings")
	}

	if account.PGPPublicKey == "" {
		return nil, fmt.Errorf("PGP public key path is required for YubiKey signing")
	}

	// Use the pgp package to sign with YubiKey
	signed, err := pgp.BuildPGPSignedMessage(payload, pin, account.PGPPublicKey)
	if err != nil {
		return nil, fmt.Errorf("YubiKey signing failed: %w", err)
	}
	return signed, nil
}

// encryptEmailPGP encrypts the message payload with PGP and returns a multipart/encrypted message.
func encryptEmailPGP(payload []byte, recipients []string, account *config.Account) ([]byte, error) {
	var entityList openpgp.EntityList

	cfgDir, err := config.GetConfigDir()
	if err != nil {
		return nil, err
	}
	pgpDir := filepath.Join(cfgDir, "pgp")

	// Add recipient keys
	for _, recipient := range recipients {
		// Extract email address from "Name <email>" format
		email := strings.TrimSpace(recipient)
		if strings.Contains(email, "<") {
			parts := strings.Split(email, "<")
			if len(parts) == 2 {
				email = strings.TrimSuffix(parts[1], ">")
			}
		}

		// Try .asc, .gpg, .pem extensions
		var keyData []byte
		var readErr error
		for _, ext := range []string{".asc", ".gpg", ".pem"} {
			keyData, readErr = os.ReadFile(filepath.Join(pgpDir, email+ext))
			if readErr == nil {
				break
			}
		}
		if readErr != nil {
			entity, wkdErr := pgp.LookupWKD(email)
			if wkdErr != nil {
				return nil, fmt.Errorf("missing PGP key for %s (tried .asc, .gpg, .pem in %s and WKD): %w", email, pgpDir, wkdErr)
			}
			if cacheErr := pgp.CacheWKDKey(pgpDir, email, entity); cacheErr != nil {
				_ = cacheErr
			}
			entityList = append(entityList, entity)
			continue
		}

		// Try armored format first
		entities, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(keyData))
		if err != nil {
			// Try binary format
			entities, err = openpgp.ReadKeyRing(bytes.NewReader(keyData))
			if err != nil {
				return nil, fmt.Errorf("failed to parse PGP key for %s: %w", email, err)
			}
		}

		if len(entities) > 0 {
			entityList = append(entityList, entities[0])
		}
	}

	// Add sender's own key (to read in Sent folder)
	if account.PGPPublicKey != "" {
		senderKey, err := os.ReadFile(account.PGPPublicKey)
		if err == nil {
			entities, _ := openpgp.ReadArmoredKeyRing(bytes.NewReader(senderKey))
			if entities == nil {
				entities, _ = openpgp.ReadKeyRing(bytes.NewReader(senderKey))
			}
			if len(entities) > 0 {
				entityList = append(entityList, entities[0])
			}
		}
	}

	if len(entityList) == 0 {
		return nil, errors.New("cannot encrypt: no valid PGP public keys found for recipients")
	}

	// Split transport headers (From, To, Subject, …) from the MIME body.
	// pgpmail.Encrypt needs transport headers in its header param so they
	// appear unencrypted in the outer message; only content headers + body
	// are encrypted.
	header, bodyPayload := pgp.SplitTransportHeaders(payload)

	var encrypted bytes.Buffer
	mw, err := pgpmail.Encrypt(&encrypted, header, entityList, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create PGP encryptor: %w", err)
	}

	if _, err := mw.Write(bodyPayload); err != nil {
		return nil, fmt.Errorf("failed to write message for encryption: %w", err)
	}

	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("failed to finalize PGP encryption: %w", err)
	}

	return encrypted.Bytes(), nil
}
