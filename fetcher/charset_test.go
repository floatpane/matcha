package fetcher

import (
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"go.mozilla.org/pkcs7"
)

// TestMailInAnotherCharset lists and opens a Chinese message with a Korean
// sender and an attachment, all in charsets other than UTF-8.
func TestMailInAnotherCharset(t *testing.T) {
	const (
		envelope  = `ENVELOPE ("Thu, 24 Dec 2026 10:00:00 +0000" "=?gb2312?B?xOO6ww==?=" (("=?ks_c_5601-1987?B?vsiz5w==?=" NIL "a" "example.com")) NIL NIL NIL NIL NIL NIL "<1@example.com>")`                                                                   //nolint:dupword
		structure = `BODYSTRUCTURE (("TEXT" "PLAIN" ("CHARSET" "koi8-r") NIL NIL "QUOTED-PRINTABLE" 18 1)("TEXT" "HTML" ("CHARSET" "windows-1251") NIL NIL "BASE64" 20 1)("APPLICATION" "PDF" ("NAME" "=?gb2312?B?xOO6ww==?=.pdf") NIL NIL "BASE64" 8) "MIXED")` //nolint:dupword
	)
	account := startMoveIMAPServer(t, &moveServer{fetch: func(cmd string) []string {
		switch {
		case strings.Contains(cmd, "ENVELOPE"):
			return []string{fmt.Sprintf("* 3 FETCH (UID 7 FLAGS () %s)", envelope)}
		case strings.Contains(cmd, "BODYSTRUCTURE"):
			return []string{fmt.Sprintf("* 3 FETCH (UID 7 %s)", structure)}
		case strings.Contains(cmd, "BODY.PEEK[2]"):
			return []string{"* 3 FETCH (UID 7 BODY[2] {20}\r\nPHA+z/Do4uXyPC9wPg==)"}
		}
		return nil
	}})

	emails, err := FetchMailboxEmails(account, "INBOX", 0, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchMailboxEmails = %+v, %v; want one message", emails, err)
	}
	if emails[0].Subject != "你好" || emails[0].From != "안녕 <a@example.com>" {
		t.Errorf("listed as %q from %q", emails[0].Subject, emails[0].From)
	}

	body, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", 7)
	if err != nil {
		t.Fatal(err)
	}
	if body != "<p>Привет</p>" {
		t.Errorf("body = %q, want the decoded HTML part", body)
	}
	if len(atts) != 1 || atts[0].Filename != "你好.pdf" {
		t.Errorf("attachments = %+v, want 你好.pdf", atts)
	}
}

// TestSignedMailInAnotherCharset opens an S/MIME message that carries its text
// inside the signature, as Outlook sends it.
func TestSignedMailInAnotherCharset(t *testing.T) {
	signed, err := pkcs7.NewSignedData([]byte("Content-Type: text/plain; charset=koi8-r\r\n\r\n\xf0\xd2\xc9\xd7\xc5\xd4"))
	if err != nil {
		t.Fatal(err)
	}
	cert := newTestTLSCertificate(t)
	signer, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := signed.AddSigner(signer, cert.PrivateKey, pkcs7.SignerInfoConfig{}); err != nil {
		t.Fatal(err)
	}
	der, err := signed.Finish()
	if err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(der)
	account := startMoveIMAPServer(t, &moveServer{fetch: func(cmd string) []string {
		if strings.Contains(cmd, "BODYSTRUCTURE") {
			return []string{fmt.Sprintf(`* 3 FETCH (UID 7 BODYSTRUCTURE ("APPLICATION" "PKCS7-MIME" ("NAME" "smime.p7m") NIL NIL "BASE64" %d))`, len(data))} //nolint:dupword
		}
		return []string{fmt.Sprintf("* 3 FETCH (UID 7 BODY[1] {%d}\r\n%s)", len(data), data)}
	}})

	body, _, _, err := FetchEmailBodyFromMailbox(account, "INBOX", 7)
	if err != nil || body != "Привет" {
		t.Errorf("body = %q, %v; want Привет", body, err)
	}
}

func TestRawMessageInAnotherCharset(t *testing.T) {
	part := "Content-Type: text/plain; charset=koi8-r\r\nContent-Transfer-Encoding: base64\r\n\r\n8NLJ18XU\r\n"
	if body, _, _ := readRawMessage([]byte("From: a@example.com\r\n" + part)); body != "Привет" {
		t.Errorf("readRawMessage() = %q, want Привет", body)
	}

	digest := "Content-Type: multipart/digest; boundary=b\r\n\r\n--b\r\n\r\n" +
		"From: =?gb2312?B?xOO6ww==?= <a@example.com>\r\nSubject: =?koi8-r?B?8NLJ18XU?=\r\n" + part + "--b--\r\n"
	body, _, ok := parseDigest([]byte(digest))
	if !ok {
		t.Fatal("parseDigest found no message")
	}
	for _, want := range []string{"From:    你好 <a@example.com>", "Subject: Привет", "\nПривет\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("digest lacks %q:\n%s", want, body)
		}
	}
}
