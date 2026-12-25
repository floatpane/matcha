package fetcher

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/floatpane/matcha/config"
)

// serveMailbox starts an IMAP server for the mailbox of user@example.com and
// returns an account for it. onFetch may be nil.
func serveMailbox(t *testing.T, user *imapmemserver.User, onFetch func(*imap.FetchOptions)) *config.Account {
	t.Helper()
	mem := imapmemserver.New()
	mem.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return watchedSession{mem.NewSession(), onFetch}, nil, nil
		},
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{newTestTLSCertificate(t)}},
		Logger:    log.New(io.Discard, "", 0),
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	account := &config.Account{
		ID: "a", Email: "user@example.com", Password: "password", ServiceProvider: "custom",
		IMAPServer: host, Insecure: true, SC: &config.SessionCache{},
	}
	account.IMAPPort, _ = strconv.Atoi(port)
	return account
}

type watchedSession struct {
	imapserver.Session
	onFetch func(*imap.FetchOptions)
}

func (s watchedSession) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	if s.onFetch != nil {
		s.onFetch(options)
	}
	return s.Session.Fetch(w, numSet, options)
}

func TestPrefetchEmailBody(t *testing.T) {
	multipart := func(contentType string, parts ...string) string {
		return "Content-Type: multipart/" + contentType + "; boundary=\"" + contentType[:3] + "\"\r\n\r\n--" + contentType[:3] + "\r\n" +
			strings.Join(parts, "\r\n--"+contentType[:3]+"\r\n") + "\r\n--" + contentType[:3] + "--\r\n"
	}
	file := func(contentType, disposition string, size int) string {
		return "Content-Type: " + contentType + "\r\nContent-Disposition: " + disposition + "\r\n\r\n" + strings.Repeat("x", size)
	}
	const (
		text  = "Content-Type: text/plain\r\n\r\nHi"
		html  = "Content-Type: text/html\r\n\r\n<img src=\"https://example.com/seen.png\">Hi"
		large = maxPrefetchSize + 1
	)
	tests := []struct {
		name, raw string
		want      string // the body, or "" for an email that waits until it is opened
	}{
		{"text", text, "Hi"},
		{"HTML and a large file", multipart("mixed", html, file("application/pdf; name=a.pdf", "attachment", large)), "<img src=\"https://example.com/seen.png\">Hi"},
		{"large text", "Content-Type: text/plain\r\n\r\n" + strings.Repeat("x", large), ""},
		{"large picture in the text", multipart("related", html, file("image/png", "inline", large)), ""},
		{"PGP signature", multipart("signed", text, file("application/pgp-signature; name=signature.asc", "attachment", 9)), ""},
		{"PGP signature inside of another part", multipart("mixed", multipart("signed", text, file("application/pgp-signature", "inline", 9)), text), ""},
		{"PGP encryption", multipart("encrypted", file("application/pgp-encrypted", "inline", 9), file("application/octet-stream", "inline; filename=encrypted.asc", 9)), ""},
		{"PGP encryption a mail server took apart", multipart("mixed", text, file("application/octet-stream", "inline", 9)), ""},
		{"PGP message in a file", multipart("mixed", text, file("text/plain", "attachment; filename=Message.ASC", 9)), ""},
		{"signature of an unknown type", multipart("signed", text, file("application/x-signature; name=a.sig", "attachment", 9)), ""},
		{"S/MIME signature", multipart("signed", text, file("application/pkcs7-signature; name=smime.p7s", "attachment", 9)), ""},
		{"S/MIME message", file("application/pkcs7-mime; name=smime.p7m", "attachment", 9), ""},
		{"S/MIME message of an unknown type", file("application/octet-stream; name=smime.p7m", "attachment", 9), ""},
	}

	user := imapmemserver.NewUser("user@example.com", "password")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		if _, err := user.Append("INBOX", strings.NewReader("From: a@example.com\r\nTo: user@example.com\r\n"+tt.raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var sections []*imap.FetchItemBodySection
	account := serveMailbox(t, user, func(options *imap.FetchOptions) {
		mu.Lock()
		defer mu.Unlock()
		sections = append(sections, options.BodySection...)
	})

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mu.Lock()
			sections = nil
			mu.Unlock()
			body, _, _, err := PrefetchEmailBody(account, "INBOX", uint32(i+1))
			if left := errors.Is(err, ErrNotPrefetched); left != (tt.want == "") || !left && err != nil || body != tt.want {
				t.Errorf("body = %.60q, %v; want %q", body, err, tt.want)
			}
			mu.Lock()
			defer mu.Unlock()
			if slices.ContainsFunc(sections, func(s *imap.FetchItemBodySection) bool { return !s.Peek }) {
				t.Error("a part was fetched without PEEK, which marks the email read")
			}
			if tt.want == "" && slices.ContainsFunc(sections, func(s *imap.FetchItemBodySection) bool { return s.Specifier != imap.PartSpecifierHeader }) {
				t.Error("the email was downloaded before it was left out")
			}
		})
	}

	emails, err := FetchFolderEmails(account, "INBOX", 0, 0)
	if err != nil || len(emails) != len(tests) {
		t.Fatalf("%d emails, %v", len(emails), err)
	}
	for _, email := range emails {
		if email.IsRead {
			t.Errorf("%q is marked read", tests[email.UID-1].name)
		}
	}
}

func TestPrefetchLeavesOutOtherProtocols(t *testing.T) {
	for _, protocol := range []string{"pop3", "jmap", "maildir"} {
		if _, _, _, err := PrefetchEmailBody(&config.Account{Protocol: protocol}, "INBOX", 1); !errors.Is(err, ErrNotPrefetched) {
			t.Errorf("%s: err = %v, want ErrNotPrefetched", protocol, err)
		}
	}
}
