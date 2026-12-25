package fetcher

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

// moveServer is a fake IMAP server that records the commands it receives.
type moveServer struct {
	caps      string
	list      []string
	copyFails bool
	hang      bool
	hangLogin bool
	hangReads bool
	listFails bool
	dropAt    string // closes the connection when it receives this command

	// reply answers a command with untagged lines and a status, such as "NO
	// [TRYCREATE] no such folder". Without a status the server goes on.
	reply func(cmd string) (untagged []string, status string)

	// selectDelay holds every SELECT for this long; maxBusy is the most
	// connections that were inside a SELECT at the same moment.
	selectDelay time.Duration

	// hold, if set, tells whether the answer to a command waits for the next
	// one, so that only a client that sends both at once gets it.
	hold func(cmd string) bool

	// fetch returns the untagged replies to a FETCH, or nil to refuse it.
	fetch func(cmd string) []string
	// maxLogins, if set, is how many logged-in connections the server allows.
	maxLogins int
	// answer, if set, can replace the answer to a command, given the number of
	// the connection, which counts from 1. TAG stands for the command's tag.
	answer func(conn int, cmd string) string

	listener net.Listener

	mu      sync.Mutex
	cmds    []string
	connOf  []int // the connection of each command
	conns   sync.WaitGroup
	open    map[int]net.Conn
	logins  int
	busy    int
	maxBusy int
}

// Results of moveServer.answer other than an answer.
const (
	usual   = ""
	silence = "silence"
	hangUp  = "hang up"
)

func startMoveIMAPServer(t *testing.T, srv *moveServer) *config.Account {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("starting test IMAP server: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	t.Cleanup(func() {
		specialMailboxes.Lock()
		clear(specialMailboxes.names)
		specialMailboxes.Unlock()
	})

	cert := newTestTLSCertificate(t)
	srv.listener = listener
	srv.open = map[int]net.Conn{}
	srv.conns.Go(func() {
		for n := 1; ; n++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			srv.mu.Lock()
			srv.open[n] = conn
			srv.mu.Unlock()
			srv.conns.Go(func() {
				srv.serve(conn, n, cert)
				srv.mu.Lock()
				delete(srv.open, n)
				srv.mu.Unlock()
			})
		}
	})

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return &config.Account{
		ID:              "test-account",
		Email:           "user@example.com",
		Password:        "password",
		ServiceProvider: "custom",
		IMAPServer:      host,
		IMAPPort:        port,
		Insecure:        true,
		CatchAll:        true,
		SC:              &config.SessionCache{},
	}
}

// commands closes the kept connections and returns the commands received once
// every connection has closed, so commands the client pipelined before closing
// are included. The server takes no new connections after that.
func (s *moveServer) commands(t *testing.T) []string {
	t.Helper()
	CloseConnections()
	// A client that gave up may have left a connection that is not accepted
	// yet. They are accepted in order: once this one is greeted, all are.
	if conn, err := net.Dial("tcp", s.listener.Addr().String()); err == nil {
		_, _ = conn.Read(make([]byte, 1))
		conn.Close()
	}
	s.listener.Close()
	done := make(chan struct{})
	go func() {
		s.conns.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the client to disconnect")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cmds)
}

// count returns how many received commands start with verb.
func (s *moveServer) count(verb string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, cmd := range s.cmds {
		if strings.HasPrefix(strings.ToUpper(cmd), verb) {
			n++
		}
	}
	return n
}

// mutations returns the commands that copy, move, flag or expunge messages.
func (s *moveServer) mutations(t *testing.T) []string {
	var out []string
	for _, cmd := range s.commands(t) {
		f := strings.Fields(strings.ToUpper(cmd))
		if f[0] == "UID" {
			f = f[1:]
		}
		if len(f) > 0 && slices.Contains([]string{"COPY", "MOVE", "STORE", "EXPUNGE"}, f[0]) {
			out = append(out, cmd)
		}
	}
	return out
}

func (s *moveServer) serve(conn net.Conn, n int, cert tls.Certificate) {
	defer conn.Close()

	loggedIn := false
	defer func() {
		if loggedIn {
			s.mu.Lock()
			s.logins--
			s.mu.Unlock()
		}
	}()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	held := false
	write := func(format string, args ...any) {
		fmt.Fprintf(writer, format+"\r\n", args...)
		if !held {
			writer.Flush()
		}
	}

	// The greeting and the replies to STARTTLS and LOGIN announce the capabilities.
	// go-imap asks for them by itself otherwise, and an answer that comes while the
	// client hangs up is a data race inside go-imap.
	caps := strings.TrimSpace("IMAP4rev1 AUTH=PLAIN STARTTLS " + s.caps)
	write("* OK [CAPABILITY %s] matcha test server", caps)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		tag, cmd, _ := strings.Cut(line, " ")
		fields := strings.Fields(strings.ToUpper(cmd))
		if len(fields) == 0 {
			return
		}
		s.mu.Lock()
		s.cmds = append(s.cmds, cmd)
		s.connOf = append(s.connOf, n)
		s.mu.Unlock()
		held = s.hold != nil && s.hold(cmd)

		if s.reply != nil {
			untagged, status := s.reply(cmd)
			for _, line := range untagged {
				write("* %s", line)
			}
			if status != "" {
				write("%s %s", tag, status)
				continue
			}
		}

		verb := fields[0]
		if verb == "UID" && len(fields) > 1 {
			verb = fields[1]
		}
		if (s.hang && (verb == "STORE" || verb == "MOVE")) || (s.hangLogin && verb == "LOGIN") ||
			(s.hangReads && (verb == "LIST" || verb == "SELECT")) {
			continue
		}
		if verb == s.dropAt {
			return
		}
		if verb == "APPEND" {
			var size int
			fmt.Sscanf(cmd[strings.LastIndex(cmd, "{"):], "{%d}", &size)
			write("+ go ahead")
			if _, err := io.CopyN(io.Discard, reader, int64(size)+2); err != nil {
				return
			}
		}
		if s.answer != nil {
			switch answer := s.answer(n, cmd); answer {
			case usual:
			case silence:
				continue
			case hangUp:
				return
			default:
				write("%s", strings.ReplaceAll(answer, "TAG", tag))
				continue
			}
		}
		switch verb {
		case "LOGIN":
			s.mu.Lock()
			loggedIn = s.maxLogins == 0 || s.logins < s.maxLogins
			if loggedIn {
				s.logins++
			}
			s.mu.Unlock()
			if !loggedIn {
				write("%s NO [LIMIT] too many connections", tag)
				continue
			}
			write("%s OK [CAPABILITY %s] LOGIN completed", tag, caps)
		case "CAPABILITY":
			write("* CAPABILITY %s", caps)
			write("%s OK CAPABILITY completed", tag)
		case "STARTTLS":
			write("%s OK [CAPABILITY %s] BEGIN TLS negotiation", tag, caps)
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			reader = bufio.NewReader(tlsConn)
			writer = bufio.NewWriter(tlsConn)
		case "SELECT":
			if s.selectDelay > 0 {
				s.mu.Lock()
				s.busy++
				s.maxBusy = max(s.maxBusy, s.busy)
				s.mu.Unlock()
				time.Sleep(s.selectDelay)
				s.mu.Lock()
				s.busy--
				s.mu.Unlock()
			}
			write("* 3 EXISTS")
			write("%s OK [READ-WRITE] SELECT completed", tag)
		case "LIST":
			if s.listFails {
				write("%s NO LIST failed", tag)
				continue
			}
			for _, entry := range s.list {
				write("* LIST %s", entry)
			}
			write("%s OK LIST completed", tag)
		case "COPY":
			if s.copyFails {
				write("%s NO [OVERQUOTA] mailbox is full", tag)
				continue
			}
			write("%s OK COPY completed", tag)
		case "FETCH":
			if s.fetch != nil {
				replies := s.fetch(cmd)
				if replies == nil {
					write("%s NO FETCH failed", tag)
					continue
				}
				for _, reply := range replies {
					write("%s", reply)
				}
			}
			write("%s OK FETCH completed", tag)
		case "LOGOUT":
			write("* BYE logging out")
			write("%s OK LOGOUT completed", tag)
			return
		default:
			write("%s OK completed", tag)
		}
	}
}

func assertSequence(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("commands = %q, want prefixes %q", got, want)
	}
	for i := range want {
		if !strings.HasPrefix(strings.ToUpper(got[i]), want[i]) {
			t.Fatalf("command %d = %q, want prefix %q (all: %q)", i, got[i], want[i], got)
		}
	}
}

var moveCallSites = map[string]func(*config.Account) error{
	"MoveEmailsToFolder": func(a *config.Account) error {
		return MoveEmailsToFolder(context.Background(), a, []uint32{5}, "INBOX", "Projects")
	},
	"MoveEmailToFolder": func(a *config.Account) error {
		return MoveEmailToFolder(context.Background(), a, 5, "INBOX", "Projects")
	},
	"DeleteEmailFromMailbox": func(a *config.Account) error {
		return DeleteEmailFromMailbox(context.Background(), a, "INBOX", 5)
	},
	"DeleteEmailsFromMailbox": func(a *config.Account) error {
		return DeleteEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5, 6})
	},
	"ArchiveEmailFromMailbox": func(a *config.Account) error {
		return ArchiveEmailFromMailbox(context.Background(), a, "INBOX", 5)
	},
	"ArchiveEmailsFromMailbox": func(a *config.Account) error {
		return ArchiveEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5, 6})
	},
}

// TestMoveWithoutMoveCapabilityKeepsMessagesWhenCopyFails: go-imap's COPY +
// STORE + EXPUNGE fallback is pipelined, so a failed COPY used to still
// delete the messages.
func TestMoveWithoutMoveCapabilityKeepsMessagesWhenCopyFails(t *testing.T) {
	for name, call := range moveCallSites {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: "UIDPLUS", copyFails: true}
			account := startMoveIMAPServer(t, srv)

			if err := call(account); err == nil {
				t.Fatal("expected an error when COPY fails")
			}
			assertSequence(t, srv.mutations(t), "UID COPY")
		})
	}
}

func TestMoveWithoutMoveCapabilityCopiesThenExpungesByUID(t *testing.T) {
	for name, call := range moveCallSites {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: "UIDPLUS"}
			account := startMoveIMAPServer(t, srv)

			if err := call(account); err != nil {
				t.Fatalf("move: %v", err)
			}
			assertSequence(t, srv.mutations(t), "UID COPY", "UID STORE", "UID EXPUNGE")
		})
	}
}

func TestMoveWithoutMoveOrUIDPlusFallsBackToPlainExpunge(t *testing.T) {
	srv := &moveServer{}
	account := startMoveIMAPServer(t, srv)

	if err := MoveEmailsToFolder(context.Background(), account, []uint32{5}, "INBOX", "Projects"); err != nil {
		t.Fatalf("MoveEmailsToFolder: %v", err)
	}
	assertSequence(t, srv.mutations(t), "UID COPY", "UID STORE", "EXPUNGE")
}

func TestMoveUsesMoveCommandWhenAdvertised(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS"}
	account := startMoveIMAPServer(t, srv)

	if err := MoveEmailsToFolder(context.Background(), account, []uint32{5}, "INBOX", "Projects"); err != nil {
		t.Fatalf("MoveEmailsToFolder: %v", err)
	}
	assertSequence(t, srv.mutations(t), "UID MOVE")
}

// TestDeleteInTrashExpungesOnlyTheDeletedUIDs: a plain EXPUNGE also removes
// every other message already flagged \Deleted in the folder.
func TestDeleteInTrashExpungesOnlyTheDeletedUIDs(t *testing.T) {
	srv := &moveServer{
		caps: "MOVE UIDPLUS",
		list: []string{`(\HasNoChildren \Trash) "/" "Bin"`},
	}
	account := startMoveIMAPServer(t, srv)

	if err := DeleteEmailsFromMailbox(context.Background(), account, "Bin", []uint32{5, 6}); err != nil {
		t.Fatalf("DeleteEmailsFromMailbox: %v", err)
	}
	assertSequence(t, srv.mutations(t), "UID STORE", "UID EXPUNGE")
}

func TestDeleteInTrashWithoutUIDPlusUsesPlainExpunge(t *testing.T) {
	srv := &moveServer{
		caps: "MOVE",
		list: []string{`(\HasNoChildren \Trash) "/" "Bin"`},
	}
	account := startMoveIMAPServer(t, srv)

	if err := DeleteEmailFromMailbox(context.Background(), account, "Bin", 5); err != nil {
		t.Fatalf("DeleteEmailFromMailbox: %v", err)
	}
	assertSequence(t, srv.mutations(t), "UID STORE", "EXPUNGE")
}

func TestArchiveMovesToArchiveSpecialUseMailbox(t *testing.T) {
	archives := map[string]func(*config.Account) error{
		"single": func(a *config.Account) error { return ArchiveEmailFromMailbox(context.Background(), a, "INBOX", 5) },
		"batch": func(a *config.Account) error {
			return ArchiveEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5, 6})
		},
	}
	for name, archive := range archives {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{
				caps: "MOVE UIDPLUS",
				list: []string{
					`(\HasNoChildren) "/" "INBOX"`,
					`(\HasNoChildren \Archive) "/" "Archives"`,
				},
			}
			account := startMoveIMAPServer(t, srv)

			if err := archive(account); err != nil {
				t.Fatalf("archive: %v", err)
			}
			got := srv.mutations(t)
			assertSequence(t, got, "UID MOVE")
			if !strings.HasSuffix(got[0], ` "Archives"`) {
				t.Errorf("command = %q, want destination Archives", got[0])
			}
		})
	}
}

func TestArchiveFallsBackToDefaultMailboxWithoutArchiveAttribute(t *testing.T) {
	srv := &moveServer{
		caps: "MOVE UIDPLUS",
		list: []string{`(\HasNoChildren) "/" "INBOX"`},
	}
	account := startMoveIMAPServer(t, srv)

	if err := ArchiveEmailFromMailbox(context.Background(), account, "INBOX", 5); err != nil {
		t.Fatalf("ArchiveEmailFromMailbox: %v", err)
	}
	cmds := srv.commands(t)
	if !slices.ContainsFunc(cmds, func(c string) bool { return strings.HasPrefix(strings.ToUpper(c), "LIST") }) {
		t.Errorf("never looked up the \\Archive mailbox: %q", cmds)
	}
	got := srv.mutations(t)
	assertSequence(t, got, "UID MOVE")
	if !strings.HasSuffix(got[0], ` "Archive"`) {
		t.Errorf("command = %q, want destination Archive", got[0])
	}
}

// TestLostConnectionIsNotARefusal: a move that never reached the server is
// tried again later, one that the server refused is not.
func TestLostConnectionIsNotARefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		srv         *moveServer
		unreachable bool
	}{
		"closed at login":    {&moveServer{dropAt: "LOGIN"}, true},
		"closed at the move": {&moveServer{caps: "MOVE UIDPLUS", dropAt: "MOVE"}, true},
		"no answer":          {&moveServer{caps: "MOVE UIDPLUS", hang: true}, true},
		"nobody listens":     {nil, true},
		"refused":            {&moveServer{caps: "UIDPLUS", copyFails: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var account *config.Account
			if tc.srv != nil {
				account = startMoveIMAPServer(t, tc.srv)
			} else {
				account = startMoveIMAPServer(t, &moveServer{})
				free, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				account.IMAPPort = free.Addr().(*net.TCPAddr).Port
				free.Close()
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := MoveEmailsToFolder(ctx, account, []uint32{5}, "INBOX", "Projects")
			if err == nil || backend.IsUnreachable(err) != tc.unreachable {
				t.Fatalf("error %v: unreachable = %v, want %v", err, backend.IsUnreachable(err), tc.unreachable)
			}
		})
	}
}
