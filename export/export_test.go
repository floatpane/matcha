package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatpane/matcha/fetcher"
)

func sampleRawEmail() []byte {
	return []byte(`From: sender@example.com
To: recipient@example.com
Cc: cc@example.com
Subject: Test Email Export
Date: Mon, 02 Jan 2024 15:04:05 -0700
Message-ID: <test123@example.com>
In-Reply-To: <prev456@example.com>
References: <prev456@example.com> <thread789@example.com>
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="boundary123"

--boundary123
Content-Type: text/plain; charset=utf-8

Hello, this is a test email.
It has multiple lines.

--boundary123
Content-Type: text/html; charset=utf-8

<html><body><h1>Hello</h1><p>This is a <b>test</b> email.</p></body></html>

--boundary123--
`)
}

func sampleEmail() fetcher.Email {
	return fetcher.Email{
		UID:          42,
		From:         "sender@example.com",
		To:           []string{"recipient@example.com"},
		Subject:      "Test Email Export",
		Body:         "Hello, this is a test email.",
		BodyMIMEType: "text/plain",
		MessageID:    "<test123@example.com>",
		InReplyTo:    "<prev456@example.com>",
		References:   []string{"<prev456@example.com>", "<thread789@example.com>"},
	}
}

func TestParseMetadata(t *testing.T) {
	raw := sampleRawEmail()
	meta, err := ParseMetadata(raw)
	if err != nil {
		t.Fatalf("ParseMetadata failed: %v", err)
	}
	if meta.Subject != "Test Email Export" {
		t.Errorf("expected subject 'Test Email Export', got %q", meta.Subject)
	}
	if meta.From != "sender@example.com" {
		t.Errorf("expected from 'sender@example.com', got %q", meta.From)
	}
	if len(meta.To) != 1 || meta.To[0] != "recipient@example.com" {
		t.Errorf("expected To to contain 'recipient@example.com', got %v", meta.To)
	}
	if len(meta.Cc) != 1 || meta.Cc[0] != "cc@example.com" {
		t.Errorf("expected Cc to contain 'cc@example.com', got %v", meta.Cc)
	}
	if !meta.HasDate {
		t.Error("expected HasDate to be true")
	}
	if meta.MessageID != "<test123@example.com>" {
		t.Errorf("expected MessageID '<test123@example.com>', got %q", meta.MessageID)
	}
	if meta.InReplyTo != "<prev456@example.com>" {
		t.Errorf("expected InReplyTo '<prev456@example.com>', got %q", meta.InReplyTo)
	}
	if len(meta.RawHeaders) == 0 {
		t.Error("expected RawHeaders to be non-empty")
	}
}

func TestParseMetadataDecodesAnyCharset(t *testing.T) {
	meta, err := ParseMetadata([]byte("From: =?koi8-r?B?8NLJ18XU?= <a@example.com>\r\n" +
		"To: =?gb2312?B?xOO6ww==?= <b@example.com>\r\n" +
		"Subject: =?koi8-r?B?8NLJ18XU?=\r\n\r\nhi\r\n"))
	if err != nil {
		t.Fatalf("ParseMetadata failed: %v", err)
	}
	if meta.Subject != "Привет" || meta.From != "Привет <a@example.com>" || len(meta.To) != 1 || meta.To[0] != "你好 <b@example.com>" {
		t.Errorf("subject %q, from %q, to %q", meta.Subject, meta.From, meta.To)
	}
}

func TestExtractBodyHTML(t *testing.T) {
	raw := sampleRawEmail()
	htmlBody := ExtractBodyHTML(raw)
	if !strings.Contains(htmlBody, "<h1>Hello</h1>") {
		t.Errorf("expected HTML body to contain '<h1>Hello</h1>', got %q", htmlBody)
	}
}

func TestExtractBodyText(t *testing.T) {
	raw := sampleRawEmail()
	textBody := ExtractBodyText(raw)
	if !strings.Contains(textBody, "Hello, this is a test email") {
		t.Errorf("expected text body to contain 'Hello, this is a test email', got %q", textBody)
	}
}

func TestEmailToHTML(t *testing.T) {
	raw := sampleRawEmail()
	email := sampleEmail()
	data, err := EmailToHTML(raw, email)
	if err != nil {
		t.Fatalf("EmailToHTML failed: %v", err)
	}
	htmlStr := string(data)
	if !strings.Contains(htmlStr, "<!DOCTYPE html>") {
		t.Error("expected HTML output to contain DOCTYPE")
	}
	if !strings.Contains(htmlStr, "Test Email Export") {
		t.Error("expected HTML output to contain subject")
	}
	if !strings.Contains(htmlStr, "sender@example.com") {
		t.Error("expected HTML output to contain From address")
	}
	if !strings.Contains(htmlStr, "All Headers") {
		t.Error("expected HTML output to contain all headers section")
	}
	if !strings.Contains(htmlStr, "<h1>Hello</h1>") {
		t.Error("expected HTML output to contain original HTML body")
	}
}

func TestEmailToMarkdown(t *testing.T) {
	raw := sampleRawEmail()
	email := sampleEmail()
	data, err := EmailToMarkdown(raw, email)
	if err != nil {
		t.Fatalf("EmailToMarkdown failed: %v", err)
	}
	mdStr := string(data)
	if !strings.Contains(mdStr, "# Test Email Export") {
		t.Error("expected Markdown output to contain subject as H1")
	}
	if !strings.Contains(mdStr, "sender@example.com") {
		t.Error("expected Markdown output to contain From address")
	}
	if !strings.Contains(mdStr, "All Headers") {
		t.Error("expected Markdown output to contain all headers section")
	}
	if !strings.Contains(mdStr, "Hello, this is a test email") {
		t.Error("expected Markdown output to contain body text")
	}
}

func TestEmailToText(t *testing.T) {
	htmlOnly := []byte("From: sender@example.com\r\n" +
		"Subject: HTML only\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"\r\n" +
		"<html><head><style>p { color: red; }</style></head>" +
		"<body><h1>Hello</h1><p>This is a <b>test</b> &amp; more.</p></body></html>\r\n")

	tests := []struct {
		name  string
		raw   []byte
		email fetcher.Email
		want  string
	}{
		{
			name:  "multipart/alternative uses the text part",
			raw:   sampleRawEmail(),
			email: sampleEmail(),
			want:  "Hello, this is a test email.\nIt has multiple lines.\n",
		},
		{
			name:  "html-only is converted to text",
			raw:   htmlOnly,
			email: fetcher.Email{Subject: "HTML only"},
			want:  "Hello\n\nThis is a test & more.\n",
		},
		{
			name:  "big5 text is decoded",
			raw:   singlePart("text/plain; charset=big5", "base64", "pKSk5Q=="),
			email: fetcher.Email{Subject: "Big5"},
			want:  "中文\n",
		},
		{
			name:  "latin1 quoted-printable text is decoded",
			raw:   singlePart("text/plain; charset=iso-8859-1", "quoted-printable", "Caf=E9"),
			email: fetcher.Email{Subject: "Latin1"},
			want:  "Café\n",
		},
		{
			name:  "latin1 text without a charset is decoded",
			raw:   singlePart("text/plain", "8bit", "Caf\xe9"),
			email: fetcher.Email{Subject: "Latin1"},
			want:  "Café\n",
		},
		{
			name:  "big5 html-only is decoded",
			raw:   singlePart("text/html; charset=big5", "base64", "PHA+pKSk5TwvcD4="),
			email: fetcher.Email{Subject: "Big5"},
			want:  "中文\n",
		},
		{
			name:  "latin1 quoted-printable html-only is decoded",
			raw:   singlePart("text/html; charset=iso-8859-1", "quoted-printable", "<p>Caf=E9</p>"),
			email: fetcher.Email{Subject: "Latin1"},
			want:  "Café\n",
		},
		{
			name: "big5 text part of a multipart message is decoded",
			raw: []byte("From: sender@example.com\r\n" +
				"MIME-Version: 1.0\r\n" +
				"Content-Type: multipart/alternative; boundary=b\r\n" +
				"\r\n" +
				"--b\r\n" +
				"Content-Type: text/plain; charset=big5\r\n" +
				"Content-Transfer-Encoding: base64\r\n" +
				"\r\n" +
				"pKSk5Q==\r\n" +
				"--b\r\n" +
				"Content-Type: text/html; charset=big5\r\n" +
				"Content-Transfer-Encoding: base64\r\n" +
				"\r\n" +
				"PHA+pKSk5TwvcD4=\r\n" +
				"--b--\r\n"),
			email: fetcher.Email{Subject: "Big5"},
			want:  "中文\n",
		},
		{
			name: "a text attachment is not the body",
			raw: []byte("From: sender@example.com\r\n" +
				"MIME-Version: 1.0\r\n" +
				"Content-Type: multipart/mixed; boundary=b\r\n" +
				"\r\n" +
				"--b\r\n" +
				"Content-Type: text/html; charset=utf-8\r\n" +
				"\r\n" +
				"<p>See the log.</p>\r\n" +
				"--b\r\n" +
				"Content-Type: text/plain; charset=utf-8\r\n" +
				"Content-Disposition: attachment; filename=log.txt\r\n" +
				"\r\n" +
				"log line\r\n" +
				"--b--\r\n"),
			email: fetcher.Email{Subject: "Log"},
			want:  "See the log.\n",
		},
		{
			name:  "falls back to the parsed html body",
			raw:   nil,
			email: fetcher.Email{Body: "<p>One</p><p>Two</p>", BodyMIMEType: "text/html"},
			want:  "One\n\nTwo\n",
		},
		{
			name:  "falls back to the parsed text body",
			raw:   nil,
			email: fetcher.Email{Body: "Plain body", BodyMIMEType: "text/plain"},
			want:  "Plain body\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EmailToText(tt.raw, tt.email)
			if err != nil {
				t.Fatalf("EmailToText failed: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("EmailToText() = %q, want %q", got, tt.want)
			}
		})
	}
}

// singlePart builds a single-part message with the given content type,
// transfer encoding and body.
func singlePart(contentType, encoding, body string) []byte {
	return []byte("From: sender@example.com\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: " + contentType + "\r\n" +
		"Content-Transfer-Encoding: " + encoding + "\r\n" +
		"\r\n" +
		body + "\r\n")
}

func TestSuggestFilename(t *testing.T) {
	tests := []struct {
		subject string
		format  string
		want    string
	}{
		{"Test Email", "html", "Test Email.html"},
		{"Test Email", "markdown", "Test Email.md"},
		{"Test Email", "md", "Test Email.md"},
		{"Test Email", "eml", "Test Email.eml"},
		{"Test Email", "text", "Test Email.txt"},
		{"Test Email", "txt", "Test Email.txt"},
		{"", "html", "email.html"},
		{"Re: Hello/World", "html", "Re- Hello-World.html"},
		{"Test:Email*With?Bad\"Chars<>|", "html", "Test-Email-With-Bad-Chars---.html"},
	}
	for _, tt := range tests {
		got := SuggestFilename(tt.subject, tt.format)
		if got != tt.want {
			t.Errorf("SuggestFilename(%q, %q) = %q, want %q", tt.subject, tt.format, got, tt.want)
		}
	}
}

func TestWriteToFile(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "export", "test.html")
	data := []byte("<html>test</html>")
	if err := WriteToFile(path, data); err != nil {
		t.Fatalf("WriteToFile failed: %v", err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read written file: %v", err)
	}
	if string(written) != string(data) {
		t.Errorf("expected %q, got %q", data, written)
	}
}
