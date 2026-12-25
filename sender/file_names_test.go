package sender

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
)

type filePart struct {
	header textproto.MIMEHeader
	data   string
}

// fileParts returns the inline and attached files of a message.
func fileParts(t *testing.T, header textproto.MIMEHeader, body io.Reader) []filePart {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("Content-Type %q: %v", header.Get("Content-Type"), err)
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		if header.Get("Content-Disposition") == "" {
			return nil
		}
		data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, body))
		if err != nil {
			t.Fatal(err)
		}
		return []filePart{{header, string(data)}}
	}
	var files []filePart
	for mr := multipart.NewReader(body, params["boundary"]); ; {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, fileParts(t, part.Header, part)...)
	}
}

// buildWithFile sends an email with one file, inline or attached, and returns
// the file as the recipient gets it.
func buildWithFile(t *testing.T, images, attachments map[string][]byte) filePart {
	t.Helper()
	raw, err := BuildEmail(&config.Account{Email: "me@example.com"}, []string{"you@example.com"}, nil, nil, "s", "b", "", images, attachments, "", nil, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(raw), "\r\n") {
		if len(line) > 998 || strings.ContainsFunc(line, func(r rune) bool { return r > 126 }) {
			t.Errorf("a line is not ASCII or too long (%d): %.80q...", len(line), line)
		}
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	files := fileParts(t, textproto.MIMEHeader(msg.Header), msg.Body)
	if len(files) != 1 || files[0].data != "data" {
		t.Fatalf("the files arrived as %q", files)
	}
	return files[0]
}

// contentTypeName is the name of a file for programs that do not know RFC 2231.
func contentTypeName(t *testing.T, file filePart) string {
	t.Helper()
	_, params, err := mime.ParseMediaType(file.header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("Content-Type %q: %v", file.header.Get("Content-Type"), err)
	}
	name, err := new(mime.WordDecoder).DecodeHeader(params["name"])
	if err != nil {
		t.Fatal(err)
	}
	return name
}

// Names come from the disk or from a forwarded email and can hold anything.
func TestBuildEmailKeepsFileNames(t *testing.T) {
	for _, name := range []string{
		"report.pdf",
		"Résumé Müller.pdf",
		`my "final" report; v2.pdf`,
		`C:\temp\x.pdf`,
		strings.Repeat("あ", 83) + ".pdf", // 253 bytes; Linux allows 255
		"a\r\nX-Injected: yes\r\n\r\nbody.txt",
	} {
		file := buildWithFile(t, nil, map[string][]byte{name: []byte("data")})
		disposition := file.header.Get("Content-Disposition")
		if _, params, err := mime.ParseMediaType(disposition); err != nil || params["filename"] != name {
			t.Errorf("%q arrived as %q (%v)", name, disposition, err)
		}
		if got := contentTypeName(t, file); got != name {
			t.Errorf("%q arrived as %q in the Content-Type", name, got)
		}
		if len(file.header) != 3 {
			t.Errorf("%q added a header: %q", name, file.header)
		}
	}
}

// Windows and macOS allow names whose RFC 2231 form does not fit in a line.
func TestBuildEmailKeepsVeryLongFileNames(t *testing.T) {
	name := strings.Repeat("あ", 251) + ".pdf"
	if got := contentTypeName(t, buildWithFile(t, nil, map[string][]byte{name: []byte("data")})); got != name {
		t.Errorf("the name arrived as %q", got)
	}
}

// An inline image of a forwarded email keeps the Content-ID it came with.
func TestBuildEmailContentIDCannotAddHeaders(t *testing.T) {
	image := buildWithFile(t, map[string][]byte{"x\r\nX-Injected: yes\r\n\r\ny@example.com": []byte("data")}, nil)
	if len(image.header) != 4 {
		t.Errorf("the Content-ID added a header: %q", image.header)
	}
}

// RFC 2045 does not allow base64 for a message/rfc822 part, so an attached
// email goes out as an ordinary file.
func TestBuildEmailAttachesEmailsAsFiles(t *testing.T) {
	file := buildWithFile(t, nil, map[string][]byte{"mail.eml": []byte("data")})
	if got, want := file.header.Get("Content-Type"), "application/octet-stream; name=mail.eml"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
}
