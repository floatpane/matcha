// Package testsmtp keeps the mail that tests send on this machine.
package testsmtp

import (
	"net"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/floatpane/matcha/config"
)

// Mail is a message with the envelope it was sent in.
type Mail struct {
	From string
	To   []string
	Data string
}

// Server is an SMTP server that delivers nothing.
type Server struct {
	addr *net.TCPAddr

	mu    sync.Mutex
	mails []Mail
	limit int // -1 for none
}

// Start runs a server until t ends.
func Start(t testing.TB) *Server {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &Server{addr: ln.Addr().(*net.TCPAddr), limit: -1}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(textproto.NewConn(conn))
		}
	}()
	return s
}

// Account returns an account that sends through the server. It has no server
// to read mail from.
func (s *Server) Account() config.Account {
	return config.Account{
		ID:              "test",
		Name:            "Test Sender",
		Email:           "sender@example.com",
		Password:        "secret",
		ServiceProvider: config.ProviderCustom,
		SMTPServer:      s.addr.IP.String(),
		SMTPPort:        s.addr.Port,
		SC:              &config.SessionCache{},
	}
}

// Mails returns the messages sent so far.
func (s *Server) Mails() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.mails)
}

// RefuseAfter makes the server refuse messages once it has got n.
func (s *Server) RefuseAfter(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limit = n
}

// accept keeps mail unless the server has reached its limit.
func (s *Server) accept(mail Mail) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.mails) == s.limit {
		return false
	}
	s.mails = append(s.mails, mail)
	return true
}

func (s *Server) serve(conn *textproto.Conn) {
	defer conn.Close() //nolint:errcheck
	reply := func(line string) { _ = conn.PrintfLine("%s", line) }
	reply("220 test ESMTP")
	var mail Mail
	for {
		line, err := conn.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, ":")
		switch strings.ToUpper(verb) {
		case "MAIL FROM":
			mail = Mail{From: strings.Trim(arg, "<>")}
			reply("250 ok")
		case "RCPT TO":
			mail.To = append(mail.To, strings.TrimSuffix(strings.TrimPrefix(arg, "<"), ">"))
			reply("250 ok")
		case "DATA":
			reply("354 go ahead")
			data, err := conn.ReadDotBytes()
			if err != nil {
				return
			}
			mail.Data = string(data)
			if s.accept(mail) {
				reply("250 queued")
			} else {
				reply("554 refused")
			}
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}
