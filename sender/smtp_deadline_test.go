package sender

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
)

type fakeSMTPServer struct {
	addr string

	mu         sync.Mutex
	mailFrom   string
	recipients []string
	data       []byte
}

// startFakeSMTP starts a plain-TCP SMTP server that advertises neither
// STARTTLS nor AUTH. With stallAt "MAIL" it stops responding at MAIL FROM;
// with "DATA" it stops responding after the message body has been received;
// with "QUIT" it does not answer QUIT, and with "HANGUP" it closes the
// connection there.
func startFakeSMTP(t *testing.T, stallAt string) *fakeSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeSMTPServer{addr: ln.Addr().String()}

	var conns sync.WaitGroup
	var connMu sync.Mutex
	var open []net.Conn
	t.Cleanup(func() {
		ln.Close()
		connMu.Lock()
		for _, c := range open {
			c.Close()
		}
		connMu.Unlock()
		conns.Wait()
	})

	conns.Add(1)
	go func() {
		defer conns.Done()
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		connMu.Lock()
		open = append(open, conn)
		connMu.Unlock()
		s.serve(conn, stallAt)
	}()
	return s
}

func (s *fakeSMTPServer) serve(conn net.Conn, stallAt string) {
	r := bufio.NewReader(conn)
	reply := func(line string) { conn.Write([]byte(line + "\r\n")) }
	reply("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			reply("250 fake")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			if stallAt == "MAIL" {
				continue
			}
			s.mu.Lock()
			s.mailFrom = strings.TrimSpace(line[len("MAIL FROM:"):])
			s.mu.Unlock()
			reply("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			s.mu.Lock()
			s.recipients = append(s.recipients, strings.TrimSpace(line[len("RCPT TO:"):]))
			s.mu.Unlock()
			reply("250 ok")
		case cmd == "DATA":
			reply("354 go ahead")
			var body bytes.Buffer
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				body.WriteString(strings.TrimPrefix(l, "."))
			}
			s.mu.Lock()
			s.data = body.Bytes()
			s.mu.Unlock()
			if stallAt == "DATA" {
				continue
			}
			reply("250 queued")
		case cmd == "QUIT":
			switch stallAt {
			case "QUIT":
			case "HANGUP":
				conn.Close()
			default:
				reply("221 bye")
			}
			return
		default:
			reply("500 unknown")
		}
	}
}

func (s *fakeSMTPServer) account(t *testing.T) *config.Account {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return &config.Account{
		ServiceProvider: config.ProviderCustom,
		Email:           "me@example.com",
		Password:        "secret",
		SMTPServer:      host,
		SMTPPort:        port,
		SC:              &config.SessionCache{},
	}
}

func TestDeliverRawTimesOutOnStalledServer(t *testing.T) {
	for _, stallAt := range []string{"MAIL", "DATA"} {
		t.Run(stallAt, func(t *testing.T) {
			orig := smtpSessionTimeout
			t.Cleanup(func() { smtpSessionTimeout = orig })
			smtpSessionTimeout = 300 * time.Millisecond

			srv := startFakeSMTP(t, stallAt)
			done := make(chan error, 1)
			go func() {
				done <- DeliverRaw(srv.account(t), []string{"you@example.com"}, []byte("Subject: hi\r\n\r\nbody\r\n"))
			}()

			select {
			case err := <-done:
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatalf("expected a timeout error from a stalled server, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("DeliverRaw did not return: SMTP session has no deadline")
			}
		})
	}
}

// Once the server has accepted an email it is sent, whatever happens to the
// connection. Reported as failed, it would be sent a second time.
func TestDeliverRawSucceedsOnceTheServerHasTheEmail(t *testing.T) {
	for _, atQuit := range []string{"QUIT", "HANGUP"} {
		t.Run(atQuit, func(t *testing.T) {
			srv := startFakeSMTP(t, atQuit)
			raw := []byte("Subject: hi\r\n\r\nbody\r\n")
			done := make(chan error, 1)
			go func() {
				done <- DeliverRaw(srv.account(t), []string{"you@example.com"}, raw)
			}()

			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("a delivered email is reported as failed: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("DeliverRaw waits for an answer to QUIT")
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if !bytes.Equal(srv.data, raw) {
				t.Errorf("the server received %q, want %q", srv.data, raw)
			}
		})
	}
}

func TestSendCalendarReplyDeliversViaSMTP(t *testing.T) {
	srv := startFakeSMTP(t, "")
	acct := srv.account(t)

	raw, err := SendCalendarReply(acct, []string{"you@example.com"}, "Accepted: Meeting", "Accepted", []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"), "", nil)
	if err != nil {
		t.Fatalf("SendCalendarReply: %v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !bytes.Equal(srv.data, raw) {
		t.Fatalf("server received different bytes than returned:\nreceived: %q\nreturned: %q", srv.data, raw)
	}
	if !bytes.Contains(raw, []byte("method=REPLY")) {
		t.Fatalf("returned message is not a calendar reply: %q", raw)
	}
	if !strings.Contains(srv.mailFrom, "me@example.com") {
		t.Fatalf("unexpected MAIL FROM %q", srv.mailFrom)
	}
	if len(srv.recipients) != 1 || !strings.Contains(srv.recipients[0], "you@example.com") {
		t.Fatalf("unexpected recipients %v", srv.recipients)
	}
}

func TestSendCalendarReplyTimesOutOnStalledServer(t *testing.T) {
	orig := smtpSessionTimeout
	t.Cleanup(func() { smtpSessionTimeout = orig })
	smtpSessionTimeout = 300 * time.Millisecond

	srv := startFakeSMTP(t, "MAIL")
	done := make(chan error, 1)
	go func() {
		_, err := SendCalendarReply(srv.account(t), []string{"you@example.com"}, "s", "b", []byte("ICS"), "", nil)
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("expected a timeout error from a stalled server, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SendCalendarReply did not return: SMTP session has no deadline")
	}
}
