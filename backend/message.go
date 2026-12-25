package backend

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/textproto"
	"github.com/floatpane/matcha/internal/charset"
	"golang.org/x/net/html"
)

const (
	mimeTextPlain = "text/plain"
	mimeTextHTML  = "text/html"
	mimeCalendar  = "text/calendar"
	mimeMessage   = "message/rfc822"
)

// Part is a part of a message that is not a multipart itself.
type Part struct {
	ID          string // as IMAP numbers the parts, such as "1.2"
	MIMEType    string // in lower case, such as "text/plain"
	Charset     string
	Encoding    string // the Content-Transfer-Encoding
	Size        uint32 // of the encoded content; only set by an IMAP server
	Filename    string // empty if the sender gave none, see Name
	ContentID   string
	Disposition string // "inline", "attachment" or empty
	// Text is set if the part belongs to the text that is shown.
	Text bool
	// Attachment is set if the part belongs in the list of attachments.
	Attachment bool

	subject string // of an attached message
	content []byte // as sent; only set by ParseMessage
}

// Parts lists the parts of a message in order. Its text is all HTML parts, or
// all plain ones if there is no HTML, but never an attached file: a part that
// is marked as an attachment, or that has a name and comes after the text.
func Parts(structure imap.BodyStructure) []Part {
	var parts []Part
	// add reports whether there is any text up to the end of bs.
	var add func(bs imap.BodyStructure, id string, inAlternative, afterText bool) bool
	add = func(bs imap.BodyStructure, id string, inAlternative, afterText bool) bool {
		switch bs := bs.(type) {
		case *imap.BodyStructureSinglePart:
			part := newPart(bs, cmp.Or(id, "1"), inAlternative, afterText)
			parts = append(parts, part)
			return afterText || part.Text
		case *imap.BodyStructureMultiPart:
			alternative := strings.EqualFold(bs.Subtype, "alternative")
			hasText := afterText
			for i, child := range bs.Children {
				// The versions of an alternative do not come after each other.
				childAfterText := hasText && !alternative || afterText
				childID := strings.TrimPrefix(id+"."+strconv.Itoa(i+1), ".")
				hasText = add(child, childID, alternative, childAfterText) || hasText
			}
			return hasText
		}
		return afterText
	}
	add(structure, "", false, false)

	isHTML := slices.ContainsFunc(parts, func(p Part) bool { return p.Text && p.MIMEType == mimeTextHTML })
	for i := range parts {
		parts[i].Text = parts[i].Text && (parts[i].MIMEType == mimeTextHTML) == isHTML
	}
	return parts
}

func newPart(bs *imap.BodyStructureSinglePart, id string, inAlternative, afterText bool) Part {
	disposition := &imap.BodyStructureDisposition{}
	if d := bs.Disposition(); d != nil {
		disposition = d
	}
	part := Part{
		ID:          id,
		MIMEType:    bs.MediaType(),
		Charset:     bs.Params["charset"],
		Encoding:    bs.Encoding,
		Size:        bs.Size,
		Filename:    cmp.Or(param(disposition.Params, "filename"), param(bs.Params, "name"), param(bs.Params, "filename")),
		ContentID:   strings.Trim(bs.ID, "<> "),
		Disposition: strings.ToLower(disposition.Value),
	}
	marked := part.Disposition == "attachment"
	if bs.MessageRFC822 != nil && bs.MessageRFC822.Envelope != nil {
		part.subject = charset.DecodeHeader(bs.MessageRFC822.Envelope.Subject)
	}
	switch part.MIMEType {
	case mimeTextPlain, mimeTextHTML:
		part.Text = !marked && (part.Filename == "" || !afterText)
		part.Attachment = !part.Text || part.Disposition == "inline" && part.Filename != ""
	case "application/pgp-encrypted":
		// It only says that the next part is encrypted.
	default:
		// What other versions of the text there are, such as AMP, is no file.
		otherText := inAlternative && strings.HasPrefix(part.MIMEType, "text/") && part.MIMEType != mimeCalendar
		part.Attachment = marked || part.Filename != "" || !otherText
	}
	return part
}

// param returns a parameter of a part, such as the name of its file. One that
// is long or not in ASCII may be cut into numbered pieces and percent-encoded
// (RFC 2231), and IMAP servers pass that on as it is.
func param(params map[string]string, key string) string {
	var value strings.Builder
	var charsetName string
	for i := 0; ; i++ {
		name := key + "*" + strconv.Itoa(i)
		piece, found := params[name]
		encoded, isEncoded := params[name+"*"]
		if i == 0 && !isEncoded {
			encoded, isEncoded = params[key+"*"]
		}
		if isEncoded {
			// The first piece starts with the charset and the language.
			if fields := strings.SplitN(encoded, "'", 3); i == 0 && len(fields) == 3 {
				charsetName, encoded = fields[0], fields[2]
			}
			piece = encoded
			if decoded, err := url.PathUnescape(encoded); err == nil {
				piece = decoded
			}
		}
		if !found && !isEncoded {
			break
		}
		value.WriteString(piece)
	}
	if value.Len() == 0 {
		return charset.DecodeHeader(params[key])
	}
	return charset.DecodeHeader(charset.Decode([]byte(value.String()), charsetName))
}

// Name returns the name of the part's file, or one that fits its type if the
// sender gave none.
func (p Part) Name() string {
	kind, subtype, _ := strings.Cut(p.MIMEType, "/")
	switch {
	case p.Filename != "":
		return p.Filename
	case p.MIMEType == mimeMessage:
		return cmp.Or(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
				return '-'
			}
			return r
		}, p.subject), "message") + ".eml"
	case p.MIMEType == mimeCalendar:
		return "invite.ics"
	}

	name := "attachment"
	if kind == "image" {
		name = kind
	}
	// The first extension is often an unusual one, such as .jfif for a JPEG.
	extensions, _ := mime.ExtensionsByType(p.MIMEType)
	switch {
	case slices.Contains(extensions, "."+subtype):
		return name + "." + subtype
	case len(extensions) > 0 && p.MIMEType != mimeTextPlain:
		return name + extensions[0]
	case kind == "text" || kind == "message":
		return name + ".txt"
	}
	return name
}

// Text puts the text of a message together and returns it with its MIME type,
// which is empty if there is no text. fetch returns the content of a part as
// it was sent.
func Text(parts []Part, fetch func(Part) ([]byte, error)) (text, mimeType string, err error) {
	var texts []string
	for _, part := range parts {
		if !part.Text {
			continue
		}
		content, err := fetch(part)
		if err != nil {
			return "", "", err
		}
		texts = append(texts, charset.Decode(DecodePart(content, part.Encoding), part.Charset))
		mimeType = part.MIMEType
	}
	if mimeType != mimeTextHTML || len(texts) == 1 {
		return strings.Join(texts, "\n\n"), mimeType, nil
	}

	// Each part is a document of its own. Like a browser, the parser makes one
	// of them.
	text = strings.Join(texts, "<br>\n")
	var merged strings.Builder
	if doc, err := html.Parse(strings.NewReader(text)); err == nil && html.Render(&merged, doc) == nil {
		text = merged.String()
	}
	return text, mimeType, nil
}

// ReadMessage returns the text of a raw message, its MIME type and its
// attachments. The IDs of the attachments are for ReadPart.
func ReadMessage(raw []byte) (text, mimeType string, atts []Attachment) {
	parts := ParseMessage(raw)
	text, mimeType, _ = Text(parts, func(p Part) ([]byte, error) { return p.content, nil })
	shown := ShownParts(parts, text)
	for _, p := range parts {
		if !p.Attachment {
			continue
		}
		atts = append(atts, Attachment{
			Filename:  p.Name(),
			PartID:    p.ID,
			Data:      p.Content(),
			MIMEType:  p.MIMEType,
			ContentID: p.ContentID,
			// Images in the text are often not marked as inline.
			Inline: p.Disposition == "inline" || shown[p.ID],
		})
	}
	return text, mimeType, atts
}

// ShownParts tells by their IDs which parts a text shows, as HTML does with an
// image whose Content-ID it names.
func ShownParts(parts []Part, text string) map[string]bool {
	text = html.UnescapeString(text)
	shown := make(map[string]bool)
	for _, p := range parts {
		shown[p.ID] = p.ContentID != "" && strings.Contains(text, p.ContentID)
	}
	return shown
}

// ReadPart returns the content of one part of a raw message.
func ReadPart(raw []byte, id string) ([]byte, error) {
	for _, p := range ParseMessage(raw) {
		if p.ID == id {
			return p.Content(), nil
		}
	}
	return nil, fmt.Errorf("attachment part %q not found", id)
}

// ParseMessage lists the parts of a raw message, see Parts, together with
// their content. Their IDs just count them.
func ParseMessage(raw []byte) []Part {
	body := bufio.NewReader(bytes.NewReader(raw))
	header, err := textproto.ReadHeader(body)
	if err != nil {
		// This is only a text, as some programs encrypt it, not a message.
		header = textproto.Header{}
		body.Reset(bytes.NewReader(raw))
	}
	var contents [][]byte
	parts := Parts(parseEntity(header, body, 0, &contents))
	for i := range parts {
		parts[i].ID = strconv.Itoa(i + 1)
		parts[i].content = contents[i]
	}
	return parts
}

// maxNesting limits the multiparts within multiparts of a raw message, since
// each level takes memory and slows down reading what is inside.
const maxNesting = 50

// parseEntity returns the structure of a message or of a part, as an IMAP
// server does, and appends the contents of all parts that are not multiparts.
func parseEntity(header textproto.Header, body io.Reader, depth int, contents *[][]byte) imap.BodyStructure {
	mimeType, params := parseParams(header.Get("Content-Type"))
	if !strings.Contains(mimeType, "/") {
		mimeType = mimeTextPlain // RFC 2045, section 5.2
	}
	kind, subtype, _ := strings.Cut(mimeType, "/")
	if kind == "multipart" && depth < maxNesting {
		multipart := &imap.BodyStructureMultiPart{Subtype: subtype}
		reader := textproto.NewMultipartReader(body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err != nil {
				return multipart
			}
			multipart.Children = append(multipart.Children, parseEntity(part.Header, part, depth+1, contents))
		}
	}

	content, _ := io.ReadAll(body) // The end may be missing.
	*contents = append(*contents, content)
	part := &imap.BodyStructureSinglePart{
		Type:     kind,
		Subtype:  subtype,
		Params:   params,
		ID:       header.Get("Content-Id"),
		Encoding: header.Get("Content-Transfer-Encoding"),
		Extended: &imap.BodyStructureSinglePartExt{Disposition: &imap.BodyStructureDisposition{}},
	}
	part.Extended.Disposition.Value, part.Extended.Disposition.Params = parseParams(header.Get("Content-Disposition"))
	if mimeType == mimeMessage {
		attached, _ := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(DecodePart(content, part.Encoding))))
		part.MessageRFC822 = &imap.BodyStructureMessageRFC822{Envelope: &imap.Envelope{Subject: attached.Get("Subject")}}
	}
	return part
}

// paramRE matches the fields of a header such as Content-Type. Semicolons
// within quotes do not separate them.
var paramRE = regexp.MustCompile(`(?:"(?:\\.|[^"\\])*"?|[^;"])+`)

// parseParams splits a header such as Content-Type into its value, in lower
// case, and its parameters. Unlike mime.ParseMediaType it puts up with broken
// parameters, and leaves those of RFC 2231 to param, which knows any charset.
func parseParams(header string) (string, map[string]string) {
	params := make(map[string]string)
	fields := paramRE.FindAllString(header, -1)
	if len(fields) == 0 {
		return "", params
	}
	for _, field := range fields[1:] {
		key, value, _ := strings.Cut(field, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if _, ok := params[key]; !ok {
			value = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), `"`), `"`)
			params[key] = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(value)
		}
	}
	value, _, _ := strings.Cut(strings.TrimSpace(fields[0]), " ")
	return strings.ToLower(value), params
}

// Content returns the decoded content of a part of a raw message.
func (p Part) Content() []byte {
	return DecodePart(p.content, p.Encoding)
}

// DecodePart undoes the Content-Transfer-Encoding of a part. Not all mail
// software gets that right, and mailing lists add their footer to whatever
// they pass on, so it puts up with broken content.
func DecodePart(content []byte, encoding string) []byte {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return decodeBase64(content)
	case "quoted-printable":
		return decodeQuotedPrintable(content)
	}
	return content
}

func decodeBase64(content []byte) []byte {
	isDigit := func(c rune) bool {
		return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '/'
	}
	firstLine, _, _ := bytes.Cut(bytes.TrimSpace(content), []byte("\n"))
	if bytes.ContainsFunc(firstLine, func(c rune) bool { return !isDigit(c) && !strings.ContainsRune("= \t\r", c) }) {
		return content // not encoded, whatever its header says
	}
	// Nothing after the padding belongs to the content.
	content, _, _ = bytes.Cut(content, []byte("="))
	digits := make([]byte, 0, len(content))
	for _, c := range content {
		if isDigit(rune(c)) {
			digits = append(digits, c)
		}
	}
	decoded := make([]byte, base64.RawStdEncoding.DecodedLen(len(digits)))
	n, _ := base64.RawStdEncoding.Decode(decoded, digits)
	return decoded[:n]
}

// decodeQuotedPrintable does what mime/quotedprintable does, but that gives up
// at a control character, and at a line of more than 4096 bytes.
func decodeQuotedPrintable(content []byte) []byte {
	decoded := make([]byte, 0, len(content))
	for line := range bytes.Lines(content) {
		text := bytes.TrimRight(line, " \t\r\n")
		if before, broken := bytes.CutSuffix(text, []byte("=")); broken {
			line, text = before, before
		}
		for i := 0; i < len(text); i++ {
			if text[i] == '=' && i+2 < len(text) {
				if c, err := strconv.ParseUint(string(text[i+1:i+3]), 16, 8); err == nil {
					decoded = append(decoded, byte(c))
					i += 2
					continue
				}
			}
			decoded = append(decoded, text[i])
		}
		decoded = append(decoded, bytes.TrimLeft(line[len(text):], " \t")...)
	}
	return decoded
}

var zoneRE = regexp.MustCompile(`(?:GMT|UTC)?([+-]\d\d):?(\d\d)\b`)

// malformedDates are dates that mail software writes although RFC 5322 does
// not allow them, without commas and with the zone as in "+0100".
var malformedDates = []string{
	"Mon 2 Jan 2006 15:04:05",
	"Mon 2 Jan 2006 15:04:05 Z0700",
	"Mon 2 January 2006 15:04:05 Z0700",
	"Mon Jan 2 2006 15:04:05 Z0700", // JavaScript
	"Mon Jan 2 15:04:05 2006",       // C
	"Mon Jan 2 15:04:05 MST 2006",   // the date command
	"2006-01-02T15:04:05Z0700",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04:05Z0700",
	"2006-01-02 15:04:05 Z0700",
}

// MessageDate returns when a message was sent or, if its date is missing or
// cannot be read, when the last server received it.
func MessageDate(header *message.Header) time.Time {
	date, err := parseDate(header.Get("Date"))
	if err != nil {
		_, received, _ := strings.CutLast(header.Get("Received"), ";")
		date, _ = parseDate(received)
	}
	return date
}

func parseDate(value string) (time.Time, error) {
	date, err := mail.ParseDate(value)
	if err == nil {
		return date, nil
	}
	value, _, _ = strings.Cut(value, "(") // a comment, such as the name of the zone
	value = zoneRE.ReplaceAllString(strings.ReplaceAll(value, ",", " "), "$1$2")
	value = strings.Join(strings.Fields(value), " ")
	for _, layout := range malformedDates {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, err
}
