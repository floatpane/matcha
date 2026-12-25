package pop3

import (
	"bufio"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-message"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	pop3client "github.com/knadh/go-pop3"
)

func TestEntityToEmail_ReplyTo(t *testing.T) {
	tests := []struct {
		name          string
		replyToHeader string
		wantReplyTo   []string
	}{
		{
			name:          "single bare address",
			replyToHeader: "alice@example.com",
			wantReplyTo:   []string{"alice@example.com"},
		},
		{
			name:          "single address with display name",
			replyToHeader: "Alice Smith <alice@example.com>",
			wantReplyTo:   []string{"alice@example.com"},
		},
		{
			name:          "display name with comma",
			replyToHeader: `"Doe, John" <john@example.com>`,
			wantReplyTo:   []string{"john@example.com"},
		},
		{
			name:          "multiple addresses",
			replyToHeader: "alice@example.com, bob@example.com",
			wantReplyTo:   []string{"alice@example.com", "bob@example.com"},
		},
		{
			name:          "multiple addresses with display names containing commas",
			replyToHeader: `"Doe, John" <john@example.com>, "Smith, Jane" <jane@example.com>`,
			wantReplyTo:   []string{"john@example.com", "jane@example.com"},
		},
		{
			name:          "empty reply-to",
			replyToHeader: "",
			wantReplyTo:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var header message.Header
			header.Set("From", "sender@example.com")
			header.Set("Subject", "Test")
			if tt.replyToHeader != "" {
				header.Set("Reply-To", tt.replyToHeader)
			}

			msgInfo := pop3client.MessageID{ID: 1, UID: "test-uid"}
			email := entityToEmail(&header, msgInfo, "test-account")

			if len(email.ReplyTo) != len(tt.wantReplyTo) {
				t.Fatalf("ReplyTo length = %d, want %d; got %v", len(email.ReplyTo), len(tt.wantReplyTo), email.ReplyTo)
			}
			for i, want := range tt.wantReplyTo {
				if email.ReplyTo[i] != want {
					t.Errorf("ReplyTo[%d] = %q, want %q", i, email.ReplyTo[i], want)
				}
			}
		})
	}
}

func TestEntityToEmail_To(t *testing.T) {
	tests := []struct {
		name     string
		toHeader string
		wantTo   []string
	}{
		{
			name:     "display name with comma",
			toHeader: `"Doe, John" <john@example.com>`,
			wantTo:   []string{"john@example.com"},
		},
		{
			name:     "multiple addresses with display names",
			toHeader: `"Doe, John" <john@example.com>, Alice <alice@example.com>`,
			wantTo:   []string{"john@example.com", "alice@example.com"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var header message.Header
			header.Set("From", "sender@example.com")
			header.Set("To", tt.toHeader)

			msgInfo := pop3client.MessageID{ID: 1, UID: "test-uid"}
			email := entityToEmail(&header, msgInfo, "test-account")

			if len(email.To) != len(tt.wantTo) {
				t.Fatalf("To length = %d, want %d; got %v", len(email.To), len(tt.wantTo), email.To)
			}
			for i, want := range tt.wantTo {
				if email.To[i] != want {
					t.Errorf("To[%d] = %q, want %q", i, email.To[i], want)
				}
			}
		})
	}
}

func TestEntityToEmail_ToIncludesCc(t *testing.T) {
	var header message.Header
	header.Set("To", "me@example.com")
	header.Set("Cc", "Bob <bob@example.com>, carol@example.com")

	email := entityToEmail(&header, pop3client.MessageID{ID: 1, UID: "test-uid"}, "test-account")
	if want := []string{"me@example.com", "bob@example.com", "carol@example.com"}; !slices.Equal(email.To, want) {
		t.Errorf("To = %q, want %q", email.To, want)
	}
}

func TestSearchNotSupported(t *testing.T) {
	p := &Provider{}
	_, err := p.Search(context.Background(), "INBOX", backend.SearchQuery{Raw: "subject:test"})
	if !errors.Is(err, backend.ErrNotSupported) {
		t.Fatalf("Search error = %v, want ErrNotSupported", err)
	}
}

// koi8Header is the header of a single-part message in koi8-r.
const koi8Header = "From: =?koi8-r?B?8NLJ18XU?= <alice@example.com>\r\n" +
	"To: =?koi8-r?B?8NLJ18XU?= <me@example.com>\r\n" +
	"Subject: =?koi8-r?B?8NLJ18XU?=\r\n" +
	"Date: 2026-12-24 12:00:00\r\n" +
	"Content-Type: text/plain; charset=koi8-r\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\n"

// partsMessage has text on both sides of a file.
const partsMessage = "Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
	"--b\r\nContent-Type: text/plain\r\n\r\none\r\n" +
	"--b\r\nContent-Type: application/pdf; name=a.pdf\r\n\r\nPDF\r\n" +
	"--b\r\nContent-Type: text/plain\r\n\r\ntwo\r\n--b--\r\n"

// fakePOP3 serves a single plain-TCP POP3 session holding the given UIDL
// entries and records every command received until the connection closes.
type fakePOP3 struct {
	port int
	done chan struct{}

	mu       sync.Mutex
	commands []string
}

func (f *fakePOP3) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commands...)
}

func newFakePOP3(t *testing.T, uidls []string, deleResp string) *fakePOP3 {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &fakePOP3{
		port: ln.Addr().(*net.TCPAddr).Port,
		done: make(chan struct{}),
	}

	go func() {
		defer close(f.done)
		defer ln.Close()

		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		send := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		send("+OK ready")

		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			line := sc.Text()
			f.mu.Lock()
			f.commands = append(f.commands, line)
			f.mu.Unlock()
			switch strings.ToUpper(strings.Fields(line)[0]) {
			case "UIDL":
				send("+OK")
				for i, u := range uidls {
					send(strconv.Itoa(i+1) + " " + u)
				}
				send(".")
			case "TOP":
				send("+OK\r\n" + koi8Header + ".")
			case "RETR":
				send("+OK\r\n" + partsMessage + ".")
			case "DELE":
				send(deleResp)
			case "QUIT":
				send("+OK bye")
				return
			default:
				send("+OK")
			}
		}
	}()

	t.Cleanup(func() { ln.Close() })
	return f
}

// wait blocks until the server side of the session has ended and returns the
// commands it saw after authentication.
func (f *fakePOP3) wait(t *testing.T) []string {
	t.Helper()

	select {
	case <-f.done:
	case <-time.After(3 * time.Second):
		t.Fatalf("session was never closed (leaked); commands so far: %v", f.snapshot())
	}

	cmds := f.snapshot()
	for i, c := range cmds {
		if strings.EqualFold(c, "NOOP") {
			return cmds[i+1:]
		}
	}
	t.Fatalf("no NOOP seen in %v", cmds)
	return nil
}

func newTestProvider(port int) *Provider {
	return &Provider{
		account: &config.Account{Email: "user@example.com", Password: "pw"},
		opt:     pop3client.Opt{Host: "127.0.0.1", Port: port},
	}
}

func TestDeleteEmails_UnknownUIDQuitsWithoutDeleting(t *testing.T) {
	srv := newFakePOP3(t, []string{"a", "b"}, "+OK")
	p := newTestProvider(srv.port)

	err := p.DeleteEmails(context.Background(), "INBOX", []uint32{hashUID("a"), hashUID("missing")})
	if err == nil {
		t.Fatal("DeleteEmails error = nil, want not-found error")
	}

	got := srv.wait(t)
	want := []string{"UIDL", "QUIT"}
	if !slices.Equal(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

func TestDeleteEmails_DeleFailureResetsAndQuits(t *testing.T) {
	srv := newFakePOP3(t, []string{"a", "b"}, "-ERR nope")
	p := newTestProvider(srv.port)

	err := p.DeleteEmails(context.Background(), "INBOX", []uint32{hashUID("a"), hashUID("b")})
	if err == nil {
		t.Fatal("DeleteEmails error = nil, want dele error")
	}

	got := srv.wait(t)
	want := []string{"UIDL", "DELE 1", "RSET", "QUIT"}
	if !slices.Equal(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

func TestDeleteEmails_Success(t *testing.T) {
	srv := newFakePOP3(t, []string{"a", "b"}, "+OK")
	p := newTestProvider(srv.port)

	if err := p.DeleteEmails(context.Background(), "INBOX", []uint32{hashUID("b"), hashUID("a")}); err != nil {
		t.Fatalf("DeleteEmails: %v", err)
	}

	got := srv.wait(t)
	want := []string{"UIDL", "DELE 2", "DELE 1", "QUIT"}
	if !slices.Equal(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

// TestFetchEmailsListsMailInAnyCharset: go-pop3 returns no message when
// go-message does not know the charset of its text.
func TestFetchEmailsListsMailInAnyCharset(t *testing.T) {
	srv := newFakePOP3(t, []string{"a"}, "+OK")
	p := newTestProvider(srv.port)

	emails, err := p.FetchEmails(context.Background(), "INBOX", 0, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchEmails = %+v, %v; want one message", emails, err)
	}
	got := emails[0]
	if got.Subject != "Привет" || got.From != "Привет <alice@example.com>" || !slices.Equal(got.To, []string{"me@example.com"}) {
		t.Errorf("listed %q from %q to %q", got.Subject, got.From, got.To)
	}
	if want := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC); !got.Date.Equal(want) {
		t.Errorf("date = %v, want %v", got.Date, want)
	}
}

func TestOpenMessage(t *testing.T) {
	ctx, uid := context.Background(), hashUID("a")
	text, _, atts, err := newTestProvider(newFakePOP3(t, []string{"a"}, "+OK").port).FetchEmailBody(ctx, "INBOX", uid)
	if err != nil || text != "one\n\ntwo" {
		t.Errorf("text = %q, %v; want both parts", text, err)
	}
	if len(atts) != 1 || atts[0].Filename != "a.pdf" {
		t.Fatalf("attachments = %+v, want a.pdf", atts)
	}
	data, err := newTestProvider(newFakePOP3(t, []string{"a"}, "+OK").port).FetchAttachment(ctx, "INBOX", uid, atts[0].PartID, "")
	if err != nil || string(data) != "PDF" {
		t.Errorf("FetchAttachment = %q, %v; want PDF", data, err)
	}
}
