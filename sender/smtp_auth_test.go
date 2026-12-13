package sender

import (
	"bufio"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/floatpane/matcha/config"
)

func TestAuthStartRequiresEncryptionOrLocalhost(t *testing.T) {
	auths := map[string]smtp.Auth{
		"LOGIN":   &loginAuth{username: "me", password: "secret"},
		"XOAUTH2": &xoauth2Auth{username: "me", token: "tok"},
	}

	cases := []struct {
		name    string
		server  smtp.ServerInfo
		wantErr bool
	}{
		{"plaintext remote", smtp.ServerInfo{Name: "mail.example.com"}, true},
		{"plaintext 127.0.0.2", smtp.ServerInfo{Name: "127.0.0.2"}, true},
		{"tls remote", smtp.ServerInfo{Name: "mail.example.com", TLS: true}, false},
		{"plaintext localhost", smtp.ServerInfo{Name: "localhost"}, false},
		{"plaintext 127.0.0.1", smtp.ServerInfo{Name: "127.0.0.1"}, false},
		{"plaintext ::1", smtp.ServerInfo{Name: "::1"}, false},
	}
	for mech, auth := range auths {
		for _, tc := range cases {
			t.Run(mech+"/"+tc.name, func(t *testing.T) {
				server := tc.server
				proto, resp, err := auth.Start(&server)
				if tc.wantErr {
					if err == nil {
						t.Fatalf("Start succeeded over an unencrypted connection (proto=%q resp=%q)", proto, resp)
					}
					if proto != "" || resp != nil {
						t.Fatalf("Start returned data alongside the error: proto=%q resp=%q", proto, resp)
					}
					return
				}
				if err != nil {
					t.Fatalf("Start: %v", err)
				}
				if proto != mech {
					t.Fatalf("mechanism = %q, want %q", proto, mech)
				}
			})
		}
	}
}

type authSpyServer struct {
	host string
	port int

	mu       sync.Mutex
	authSeen bool
	creds    []string
}

// startAuthSpySMTP starts a plain-TCP SMTP server on addr that advertises only
// AUTH LOGIN (no STARTTLS) and records whether the client attempted to
// authenticate.
func startAuthSpySMTP(t *testing.T, addr string) *authSpyServer {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", addr, err)
	}
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	s := &authSpyServer{host: host, port: port}

	var wg sync.WaitGroup
	t.Cleanup(func() {
		ln.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		s.serve(conn)
	}()
	return s
}

func (s *authSpyServer) serve(conn net.Conn) {
	r := bufio.NewReader(conn)
	reply := func(line string) { conn.Write([]byte(line + "\r\n")) }
	readLine := func() (string, bool) {
		l, err := r.ReadString('\n')
		return strings.TrimSpace(l), err == nil
	}
	reply("220 fake ESMTP")
	for {
		line, ok := readLine()
		if !ok {
			return
		}
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			reply("250-fake")
			reply("250 AUTH LOGIN")
		case strings.HasPrefix(cmd, "AUTH LOGIN"):
			s.mu.Lock()
			s.authSeen = true
			s.mu.Unlock()
			reply("334 VXNlcm5hbWU6")
			u, ok := readLine()
			if !ok {
				return
			}
			reply("334 UGFzc3dvcmQ6")
			p, ok := readLine()
			if !ok {
				return
			}
			s.mu.Lock()
			s.creds = append(s.creds, u, p)
			s.mu.Unlock()
			reply("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"), strings.HasPrefix(cmd, "RCPT TO:"):
			reply("250 ok")
		case cmd == "DATA":
			reply("354 go ahead")
			for {
				l, ok := readLine()
				if !ok {
					return
				}
				if l == "." {
					break
				}
			}
			reply("250 queued")
		case cmd == "QUIT":
			reply("221 bye")
			return
		default:
			reply("500 unknown")
		}
	}
}

func (s *authSpyServer) account() *config.Account {
	return &config.Account{
		ServiceProvider: config.ProviderCustom,
		Email:           "me@example.com",
		Password:        "secret",
		SMTPServer:      s.host,
		SMTPPort:        s.port,
		SC:              &config.SessionCache{},
	}
}

func TestDeliverSMTPRefusesLoginAuthWithoutTLS(t *testing.T) {
	// 127.0.0.2 is loopback but is not one of the names isLocalhost trusts,
	// so it stands in for a remote host whose STARTTLS was stripped.
	srv := startAuthSpySMTP(t, "127.0.0.2:0")

	err := DeliverRaw(srv.account(), []string{"you@example.com"}, []byte("Subject: hi\r\n\r\nbody\r\n"))
	if err == nil || !strings.Contains(err.Error(), "unencrypted connection") {
		t.Fatalf("expected an unencrypted connection error, got %v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.authSeen || len(srv.creds) != 0 {
		t.Fatalf("client attempted AUTH over plaintext: creds=%q", srv.creds)
	}
}

func TestDeliverSMTPAllowsLoginAuthOnLocalhost(t *testing.T) {
	srv := startAuthSpySMTP(t, "127.0.0.1:0")

	if err := DeliverRaw(srv.account(), []string{"you@example.com"}, []byte("Subject: hi\r\n\r\nbody\r\n")); err != nil {
		t.Fatalf("DeliverRaw to a local bridge: %v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !srv.authSeen || len(srv.creds) != 2 {
		t.Fatalf("expected LOGIN credentials, got authSeen=%v creds=%q", srv.authSeen, srv.creds)
	}
}
