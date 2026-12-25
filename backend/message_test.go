package backend

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
)

func TestFileNames(t *testing.T) {
	for params, want := range map[string]string{
		`filename="a;b\"c.pdf"`:                                                       `a;b"c.pdf`,
		`filename=my file.pdf`:                                                        "my file.pdf",
		`filename="=?gb2312?B?xOO6ww==?=.pdf"`:                                        "你好.pdf",
		`filename*=utf-8''r%C3%A9sum%C3%A9.pdf`:                                       "résumé.pdf",
		`filename*=iso-8859-1'fr'r%E9sum%E9.pdf`:                                      "résumé.pdf",
		`filename*0="a long "; filename*1="one.pdf"`:                                  "a long one.pdf",
		`filename*0*=windows-1251''%CF%F0%E8; filename*1*=%E2%E5%F2; filename*2=.pdf`: "Привет.pdf",
		`filename="resume.pdf"; filename*=utf-8''r%C3%A9sum%C3%A9.pdf`:                "résumé.pdf",
		`filename=; size=1`:                                                           "name.pdf",
		`size=1`:                                                                      "name.pdf",
	} {
		_, _, atts := ReadMessage([]byte("Content-Type: application/pdf; name=name.pdf\r\nContent-Disposition: attachment; " + params + "\r\n\r\nPDF"))
		if len(atts) != 1 || atts[0].Filename != want {
			t.Errorf("%s: attachments = %+v, want %s", params, atts, want)
		}
	}
}

func TestReadBrokenMessage(t *testing.T) {
	var nested strings.Builder
	for i := range maxNesting + 1 {
		fmt.Fprintf(&nested, "Content-Type: multipart/mixed; boundary=b%d\n\n--b%d\n", i, i)
	}
	for name, tt := range map[string]struct{ raw, want string }{
		"cut off":             {"Content-Type: multipart/mixed; boundary=b\n\n--b\n\none\n--b\n\ntw", "one\n\ntw"},
		"unquoted boundary":   {"Content-Type: multipart/mixed; boundary=--=_b; x\n\n----=_b\n\none\n----=_b--\n", "one"},
		"unknown encoding":    {"Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Transfer-Encoding: x\n\none\n--b\n\ntwo\n--b--\n", "one\n\ntwo"},
		"unknown charset":     {"Content-Type: text/html; charset=x-nobody-knows\n\n<p>caf\xe9</p>", "<p>café</p>"},
		"no type":             {"Subject: hi\n\ncaf\xe9", "café"},
		"broken type":         {"Content-Type: text/plain (text); charset=iso-8859-1; broken\n\ncaf\xe9", "café"},
		"only a text":         {"Hello,\n\nthis is no message.", "Hello,\n\nthis is no message."},
		"too many multiparts": {nested.String() + "\none", ""},
	} {
		if text, _, _ := ReadMessage([]byte(tt.raw)); text != tt.want {
			t.Errorf("%s: text = %q, want %q", name, text, tt.want)
		}
	}
}

// TestImagesInTheText: images are often not marked as inline, and mail from
// Gmail gives all attachments a Content-ID.
func TestImagesInTheText(t *testing.T) {
	_, _, atts := ReadMessage([]byte("Content-Type: multipart/related; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/html\r\n\r\n<img src=\"cid:logo@x\">\r\n" +
		"--b\r\nContent-Type: image/png\r\nContent-ID: <logo@x>\r\n\r\nPNG\r\n" +
		"--b\r\nContent-Type: image/png\r\nContent-ID: <f_1>\r\nContent-Disposition: attachment; filename=photo.png\r\n\r\nPNG\r\n--b--\r\n"))
	if len(atts) != 2 || !atts[0].Inline || atts[0].ContentID != "logo@x" || atts[1].Inline {
		t.Errorf("attachments = %+v, want logo@x inline and the photo not", atts)
	}
}

func TestDecodePart(t *testing.T) {
	long := strings.Repeat("a", 5000)
	for _, tt := range []struct{ encoding, content, want string }{
		{"BASE64", "SGVsbG8g\r\nd29ybGQ=\r\n", "Hello world"},
		{"base64", "SGVs bG8g\r\n\td29ybGQ=", "Hello world"},
		{"base64", "SGVsbG8gd29ybGQ", "Hello world"},
		{"base64", "SGVsbG8g\r\n!d29ybGQ=\r\n-- \r\nfooter", "Hello world"},
		{"base64", "Not encoded, really.", "Not encoded, really."},
		{"base64", "", ""},
		{"quoted-printable", "caf=C3=a9 =\r\nnoir =\t\r\nou  \r\nlait=", "café noir ou\r\nlait"},
		{"quoted-printable", "one\x0ctwo=3D\x00", "one\x0ctwo=\x00"},
		{"quoted-printable", long + "=3D\nnext", long + "=\nnext"},
		{"quoted-printable", "1=2 =ZZ =3", "1=2 =ZZ =3"},
		{"8bit", "a=3D", "a=3D"},
	} {
		if got := string(DecodePart([]byte(tt.content), tt.encoding)); got != tt.want {
			t.Errorf("DecodePart(%.40q, %q) = %.40q, want %.40q", tt.content, tt.encoding, got, tt.want)
		}
	}
}

func TestMessageDate(t *testing.T) {
	noon := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for date, want := range map[string]time.Time{
		"Thu, 24 Dec 2026 13:00:00 +0100 (CET)":                              noon,
		"Thu, 24 Dec 2026 12:00:00":                                          noon,
		"Thu 24 Dec 2026 13:00:00 +01:00":                                    noon,
		"Thu, 24 December 2026 13:00:00 +0100":                               noon,
		"Thu Dec 24 2026 13:00:00 GMT+0100 (Central European Standard Time)": noon,
		"Thu Dec 24 12:00:00 2026":                                           noon,
		"Thu Dec 24 12:00:00 UTC 2026":                                       noon,
		"2026-12-24T12:00:00Z":                                               noon,
		"2026-12-24T13:00:00.123+01:00":                                      noon.Add(123 * time.Millisecond),
		"2026-12-24 12:00:00":                                                noon,
		"2026-12-24 13:00:00 +0100":                                          noon,
		"":                                                                   noon.Add(time.Second),
		"yesterday":                                                          noon.Add(time.Second),
	} {
		var header message.Header
		header.Set("Date", date)
		header.Set("Received", "from a.example by b.example; id 1; Thu, 24 Dec 2026 12:00:01 +0000")
		if got := MessageDate(&header); !got.Equal(want) {
			t.Errorf("MessageDate(%q) = %v, want %v", date, got, want)
		}
	}
	if got := MessageDate(&message.Header{}); !got.IsZero() {
		t.Errorf("MessageDate() without any date = %v", got)
	}
}
