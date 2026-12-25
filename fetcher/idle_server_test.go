package fetcher

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/floatpane/matcha/config"
)

// fakeIdleServer is a minimal IMAP server for IDLE tests: SELECT reports the
// current exists/uidNext, IDLE waits for DONE, and the test can push untagged
// lines to, or drop, the most recent connection.
type fakeIdleServer struct {
	mu      sync.Mutex
	exists  int
	uidNext int
	current *fakeIdleConn
	conns   atomic.Int32
	idling  chan struct{}
	// failLogins are the replies to the next LOGINs, "" dropping the
	// connection instead. Logins succeed once they are used up.
	failLogins []string
	noIdle     bool // the server has no IDLE
	failIdles  int  // how many IDLEs are refused
	endIdles   bool // the server ends every IDLE at once
	hangs      int  // how many SELECTs get no answer
	selected   []string
}

type fakeIdleConn struct {
	push chan string
	drop chan struct{}
}

func startFakeIdleServer(t *testing.T, exists, uidNext int) (*fakeIdleServer, *config.Account) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("starting test IMAP server: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	s := &fakeIdleServer{exists: exists, uidNext: uidNext, idling: make(chan struct{}, 16)}
	cert := newTestTLSCertificate(t)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.conns.Add(1)
			go s.serve(conn, cert)
		}
	}()

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return s, &config.Account{
		ID:              "test-account",
		Email:           "user@me.com",
		Password:        "password",
		ServiceProvider: "custom",
		IMAPServer:      host,
		IMAPPort:        port,
		Insecure:        true,
		CatchAll:        true,
		SC:              &config.SessionCache{},
	}
}

// arrive adds a message to the mailbox as seen by later SELECTs.
func (s *fakeIdleServer) arrive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exists++
	s.uidNext++
}

// selectedFolders returns the folders selected so far, over all connections.
func (s *fakeIdleServer) selectedFolders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.selected)
}

func (s *fakeIdleServer) push(lines ...string) {
	s.mu.Lock()
	c := s.current
	s.mu.Unlock()
	for _, line := range lines {
		c.push <- line
	}
}

func (s *fakeIdleServer) dropConn() {
	s.mu.Lock()
	c := s.current
	s.mu.Unlock()
	close(c.drop)
}

func (s *fakeIdleServer) serve(conn net.Conn, cert tls.Certificate) {
	defer conn.Close()

	fc := &fakeIdleConn{push: make(chan string, 16), drop: make(chan struct{})}
	s.mu.Lock()
	s.current = fc
	s.mu.Unlock()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	write := func(format string, args ...any) {
		fmt.Fprintf(writer, format+"\r\n", args...)
		writer.Flush()
	}

	capabilities := "IMAP4rev1 AUTH=PLAIN"
	if !s.noIdle {
		capabilities += " IDLE"
	}
	// See moveServer.serve for why the replies announce them.
	write("* OK [CAPABILITY %s STARTTLS] matcha test server", capabilities)
	for upgraded := false; !upgraded; {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return
		}
		switch strings.ToUpper(fields[1]) {
		case "CAPABILITY":
			write("* CAPABILITY %s STARTTLS", capabilities)
			write("%s OK CAPABILITY completed", fields[0])
		case "STARTTLS":
			write("%s OK [CAPABILITY %s] BEGIN TLS negotiation", fields[0], capabilities)
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			reader = bufio.NewReader(tlsConn)
			writer = bufio.NewWriter(tlsConn)
			upgraded = true
		default:
			return
		}
	}

	lines := make(chan string)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(lines)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			select {
			case lines <- strings.TrimRight(line, "\r\n"):
			case <-done:
				return
			}
		}
	}()

	idleTag := ""
	for {
		var line string
		select {
		case <-fc.drop:
			return
		case p := <-fc.push:
			write("%s", p)
			continue
		case l, ok := <-lines:
			if !ok {
				return
			}
			line = l
		}

		if idleTag != "" {
			if strings.EqualFold(line, "DONE") {
				if !s.endIdles {
					write("%s OK IDLE terminated", idleTag)
				}
				idleTag = ""
			}
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			return
		}
		tag := fields[0]
		switch strings.ToUpper(fields[1]) {
		case "CAPABILITY":
			write("* CAPABILITY %s", capabilities)
			write("%s OK CAPABILITY completed", tag)
		case "LOGIN":
			s.mu.Lock()
			reply := "OK [CAPABILITY " + capabilities + "] LOGIN completed"
			if len(s.failLogins) > 0 {
				reply, s.failLogins = s.failLogins[0], s.failLogins[1:]
			}
			s.mu.Unlock()
			if reply == "" {
				return
			}
			write("%s %s", tag, reply)
		case "SELECT":
			s.mu.Lock()
			s.selected = append(s.selected, strings.Trim(fields[2], `"`))
			exists, uidNext := s.exists, s.uidNext
			hang := s.hangs > 0
			s.hangs--
			s.mu.Unlock()
			if hang {
				continue
			}
			write("* %d EXISTS", exists)
			write("* OK [UIDVALIDITY 1] valid")
			write("* OK [UIDNEXT %d] next", uidNext)
			write("%s OK [READ-WRITE] SELECT completed", tag)
		case "IDLE":
			s.mu.Lock()
			refuse := s.failIdles > 0
			s.failIdles--
			s.mu.Unlock()
			if refuse || s.noIdle {
				write("%s NO not now", tag)
				continue
			}
			write("+ idling")
			if s.endIdles {
				write("%s OK IDLE terminated", tag)
			}
			idleTag = tag
			s.idling <- struct{}{}
		case "LOGOUT":
			write("* BYE logging out")
			write("%s OK LOGOUT completed", tag)
			return
		default:
			write("%s OK completed", tag)
		}
	}
}
