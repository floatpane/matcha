package fetcher

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

// hangUp closes a connection from the server's side.
func (s *moveServer) hangUp(conn int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open[conn].Close()
}

// waitClosed waits until the client has closed a connection. It must do so
// before the read deadline of the connection does.
func (s *moveServer) waitClosed(t *testing.T, conn int) {
	t.Helper()
	s.waitClosedFor(t, conn, replyTimeout/2)
}

func (s *moveServer) waitClosedFor(t *testing.T, conn int, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		s.mu.Lock()
		_, open := s.open[conn]
		s.mu.Unlock()
		if !open {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("connection %d is still open", conn)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// received returns the commands of a connection.
func (s *moveServer) received(conn int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var cmds []string
	for i, cmd := range s.cmds {
		if s.connOf[i] == conn {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

func keptConns(account *config.Account) int {
	p := poolOf(account)
	pools.Lock()
	defer pools.Unlock()
	return len(p.kept)
}

// answerFetch is a moveServer.answer for a mailbox full of mail that says
// hello.
func answerFetch(_ int, cmd string) string {
	fields := strings.Fields(cmd)
	switch strings.Join(fields[:min(2, len(fields))], " ") {
	case "UID SEARCH":
		return "* SEARCH 5\r\nTAG OK done"
	case "UID FETCH":
	default:
		return usual
	}
	section := func(name, data string) string {
		return fmt.Sprintf("* 1 FETCH (UID %s %s {%d}\r\n%s)\r\nTAG OK done", fields[2], name, len(data), data)
	}
	switch {
	case strings.Contains(cmd, "BODYSTRUCTURE"):
		return section(`BODYSTRUCTURE ("TEXT" "PLAIN" ("CHARSET" "utf-8") NIL "text" "7BIT" 5 1) BODY[HEADER.FIELDS (From)]`, "From: a@example.com\r\n\r\n")
	case strings.Contains(cmd, "BODY.PEEK[1]"):
		return section("BODY[1]", "hello")
	case strings.Contains(cmd, "BODY.PEEK[]"):
		return section("BODY[]", "From: a@example.com\r\n\r\nhello")
	default:
		return usual
	}
}

// changeOps are the operations that change mail, as functions of the folder.
var changeOps = map[string]func(a *config.Account, folder string) error{
	"MarkEmailsAsReadInMailbox": func(a *config.Account, folder string) error {
		return MarkEmailsAsReadInMailbox(context.Background(), a, folder, []uint32{5})
	},
	"DeleteEmailFromMailbox": func(a *config.Account, folder string) error {
		return DeleteEmailFromMailbox(context.Background(), a, folder, 5)
	},
	"DeleteEmailsFromMailbox": func(a *config.Account, folder string) error {
		return DeleteEmailsFromMailbox(context.Background(), a, folder, []uint32{5})
	},
	"ArchiveEmailFromMailbox": func(a *config.Account, folder string) error {
		return ArchiveEmailFromMailbox(context.Background(), a, folder, 5)
	},
	"ArchiveEmailsFromMailbox": func(a *config.Account, folder string) error {
		return ArchiveEmailsFromMailbox(context.Background(), a, folder, []uint32{5})
	},
	"MoveEmailToFolder": func(a *config.Account, folder string) error {
		return MoveEmailToFolder(context.Background(), a, 5, folder, "Projects")
	},
	"MoveEmailsToFolder": func(a *config.Account, folder string) error {
		return MoveEmailsToFolder(context.Background(), a, []uint32{5}, folder, "Projects")
	},
}

// readOps are the operations that read mail, as functions of the folder.
var readOps = map[string]func(a *config.Account, folder string) error{
	"FetchMailboxEmails": func(a *config.Account, folder string) error {
		_, err := FetchMailboxEmails(a, folder, 0, 0)
		return err
	},
	"SyncFolderEmails": func(a *config.Account, folder string) error {
		_, err := SyncFolderEmails(a, folder)
		return err
	},
	"SearchMailbox": func(a *config.Account, folder string) error {
		_, err := SearchMailbox(a, folder, backend.SearchQuery{Subject: "x"})
		return err
	},
	"FetchEmailBodyFromMailbox": openEmail,
	"FetchAttachmentFromMailbox": func(a *config.Account, folder string) error {
		_, err := FetchAttachmentFromMailbox(a, folder, 5, "1", "7bit")
		return err
	},
	"FetchRawMessageFromMailbox": func(a *config.Account, folder string) error {
		_, err := FetchRawMessageFromMailbox(a, folder, 5)
		return err
	},
}

func openEmail(a *config.Account, folder string) error {
	body, _, _, err := FetchEmailBodyFromMailbox(a, folder, 5)
	if err == nil && body != "hello" {
		return fmt.Errorf("body = %q, want hello", body)
	}
	return err
}

// otherOps are the operations that find their folder by themselves.
var otherOps = map[string]func(a *config.Account) error{
	"FetchFolders": func(a *config.Account) error {
		_, err := FetchFolders(a)
		return err
	},
	"AppendToSentMailbox": func(a *config.Account) error {
		return AppendToSentMailbox(a, []byte("Subject: hi\r\n\r\nhello\r\n"))
	},
	"FetchSentEmails": func(a *config.Account) error {
		_, err := FetchSentEmails(a, 10, 0)
		return err
	},
	"FetchSentEmailBody": func(a *config.Account) error {
		_, _, _, err := FetchSentEmailBody(a, 5)
		return err
	},
	"FetchSentAttachment": func(a *config.Account) error {
		_, err := FetchSentAttachment(a, 5, "1", "7bit")
		return err
	},
	"FetchTrashEmails": func(a *config.Account) error {
		_, err := FetchTrashEmails(a, 10, 0)
		return err
	},
	"FetchTrashEmailBody": func(a *config.Account) error {
		_, _, _, err := FetchTrashEmailBody(a, 5)
		return err
	},
	"FetchTrashAttachment": func(a *config.Account) error {
		_, err := FetchTrashAttachment(a, 5, "1", "7bit")
		return err
	},
	"FetchArchiveEmails": func(a *config.Account) error {
		_, err := FetchArchiveEmails(a, 10, 0)
		return err
	},
	"FetchArchiveEmailBody": func(a *config.Account) error {
		_, _, _, err := FetchArchiveEmailBody(a, 5)
		return err
	},
	"FetchArchiveAttachment": func(a *config.Account) error {
		_, err := FetchArchiveAttachment(a, 5, "1", "7bit")
		return err
	},
}

// TestOperationsShareOneLogin: every operation used to connect and log in for
// itself. Each still starts with a SELECT, or a NOOP if it needs no folder,
// which is also the check of the kept connection.
func TestOperationsShareOneLogin(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS CONDSTORE", answer: answerFetch}
	account := startMoveIMAPServer(t, srv)
	if _, err := FetchFolders(account); err != nil {
		t.Fatal(err)
	}

	run := func(name string, want string, call func() error) {
		t.Helper()
		srv.mu.Lock()
		before := len(srv.cmds)
		srv.mu.Unlock()
		if err := call(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		srv.mu.Lock()
		first := srv.cmds[before]
		srv.mu.Unlock()
		if first != want {
			t.Errorf("%s started with %q, want %q", name, first, want)
		}
	}
	for name, call := range changeOps {
		run(name, `SELECT "Work"`, func() error { return call(account, "Work") })
	}
	for name, call := range readOps {
		want := `SELECT "Work"`
		if name == "SyncFolderEmails" {
			want += " (CONDSTORE)"
		}
		run(name, want, func() error { return call(account, "Work") })
	}
	for name, call := range otherOps {
		run(name, "NOOP", func() error { return call(account) })
	}
	if n := srv.count("LOGIN"); n != 1 {
		t.Errorf("%d logins, want 1", n)
	}
	srv.commands(t)
}

// TestAccountsOfOneMailboxShareConnections: the server counts connections by
// login, so accounts that differ only in the address they show count as one.
func TestAccountsOfOneMailboxShareConnections(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS"}
	first := startMoveIMAPServer(t, srv)
	second := *first
	second.ID, second.FetchEmail = "other-account", "sales@example.com"
	for _, account := range []*config.Account{first, &second} {
		if err := DeleteEmailFromMailbox(context.Background(), account, "INBOX", 5); err != nil {
			t.Fatal(err)
		}
	}
	if n := srv.count("LOGIN"); n != 1 {
		t.Errorf("%d logins, want 1", n)
	}
	srv.commands(t)
}

// TestSelectOnAKeptConnectionIsFresh: the counts and UIDVALIDITY must be those
// of now, not of the operation before.
func TestSelectOnAKeptConnectionIsFresh(t *testing.T) {
	srv := &moveServer{}
	srv.answer = func(_ int, cmd string) string {
		if !strings.HasPrefix(cmd, "SELECT") {
			return usual
		}
		n := srv.count("SELECT")
		return fmt.Sprintf("* %d EXISTS\r\n* OK [UIDVALIDITY %d] ok\r\nTAG OK done", 10+n, 20+n)
	}
	account := startMoveIMAPServer(t, srv)
	if err := MarkEmailsAsReadInMailbox(context.Background(), account, "INBOX", []uint32{5}); err != nil {
		t.Fatal(err)
	}
	c, sel, err := openMailbox(account, "INBOX", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if sel.NumMessages != 12 || sel.UIDValidity != 22 {
		t.Errorf("%d messages and UIDVALIDITY %d, want 12 and 22", sel.NumMessages, sel.UIDValidity)
	}
	if n := srv.count("LOGIN"); n != 1 {
		t.Errorf("%d logins, want 1", n)
	}
}

// TestUnusableKeptConnectionIsReplaced: only the SELECT is sent again, and the
// operation succeeds on a new connection.
func TestUnusableKeptConnectionIsReplaced(t *testing.T) {
	previous := checkTimeout
	checkTimeout = 100 * time.Millisecond
	t.Cleanup(func() { checkTimeout = previous })

	for name, answer := range map[string]string{
		"closed by the server": hangUp,
		"dead":                 silence,
		"refuses the folder":   "TAG NO [UNAVAILABLE] try again",
	} {
		t.Run(name, func(t *testing.T) {
			var broken atomic.Bool
			srv := &moveServer{caps: "MOVE UIDPLUS", answer: func(conn int, _ string) string {
				if broken.Load() && conn == 1 {
					return answer
				}
				return usual
			}}
			account := startMoveIMAPServer(t, srv)
			if err := MoveEmailToFolder(context.Background(), account, 5, "INBOX", "Projects"); err != nil {
				t.Fatal(err)
			}
			broken.Store(true)
			if answer == hangUp {
				srv.hangUp(1)
			}
			start := time.Now()
			if err := MoveEmailToFolder(context.Background(), account, 6, "INBOX", "Projects"); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(start); took >= replyTimeout {
				t.Errorf("took %s, want little more than %s", took, checkTimeout)
			}
			srv.waitClosed(t, 1)
			if n := keptConns(account); n != 1 {
				t.Errorf("%d connections kept, want the new one", n)
			}
			assertSequence(t, srv.mutations(t), `UID MOVE 5 "PROJECTS"`, `UID MOVE 6 "PROJECTS"`)
			if got := srv.received(2); got[len(got)-1] != `UID MOVE 6 "Projects"` {
				t.Errorf("the new connection got %q", got)
			}
		})
	}
}

// TestNothingRunsAfterAFailedSelect: the server may still have the folder of
// the operation before selected, where the same UIDs are other emails.
func TestNothingRunsAfterAFailedSelect(t *testing.T) {
	calls := maps.Clone(changeOps)
	maps.Copy(calls, readOps)
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: "MOVE UIDPLUS", answer: func(conn int, cmd string) string {
				if cmd == `SELECT "Gone"` {
					return "TAG NO [NONEXISTENT] no such mailbox"
				}
				return answerFetch(conn, cmd)
			}}
			account := startMoveIMAPServer(t, srv)
			if err := openEmail(account, "INBOX"); err != nil {
				t.Fatal(err)
			}
			var refusal *imap.Error
			if err := call(account, "Gone"); !errors.As(err, &refusal) {
				t.Errorf("err = %v, want that of the server", err)
			}
			srv.commands(t)
			for conn := 1; conn <= 2; conn++ {
				got := slices.DeleteFunc(srv.received(conn), func(cmd string) bool { return cmd == "CAPABILITY" })
				if got[len(got)-1] != `SELECT "Gone"` {
					t.Errorf("connection %d went on after the failed SELECT: %q", conn, got)
				}
			}
		})
	}
}

// TestChangeIsSentOnlyOnce: when the connection is lost after a command that
// changes mail, the server may have carried it out.
func TestChangeIsSentOnlyOnce(t *testing.T) {
	for name, call := range changeOps {
		for _, caps := range []string{"MOVE UIDPLUS", ""} {
			t.Run(name+" "+caps, func(t *testing.T) {
				srv := &moveServer{caps: caps, answer: func(conn int, cmd string) string {
					if strings.HasPrefix(cmd, "UID FETCH") || !strings.HasPrefix(cmd, "UID ") {
						return answerFetch(conn, cmd)
					}
					return hangUp
				}}
				account := startMoveIMAPServer(t, srv)
				if err := openEmail(account, "INBOX"); err != nil {
					t.Fatal(err)
				}
				if err := call(account, "INBOX"); err == nil {
					t.Error("no error from a change that was not confirmed")
				}
				if got := srv.mutations(t); len(got) != 1 {
					t.Errorf("sent %q, want one command", got)
				}
			})
		}
	}
	t.Run("AppendToSentMailbox", func(t *testing.T) {
		srv := &moveServer{answer: func(conn int, cmd string) string {
			if strings.HasPrefix(cmd, "APPEND") {
				return hangUp
			}
			return answerFetch(conn, cmd)
		}}
		account := startMoveIMAPServer(t, srv)
		if err := openEmail(account, "INBOX"); err != nil {
			t.Fatal(err)
		}
		if err := AppendToSentMailbox(account, []byte("Subject: hi\r\n\r\nhello\r\n")); err == nil {
			t.Error("no error from a copy that was not confirmed")
		}
		srv.commands(t)
		if n := srv.count("APPEND"); n != 1 {
			t.Errorf("sent %d copies, want 1", n)
		}
	})
}

// TestConnectionIsNotKeptAfterAnError: nobody knows what still goes on there.
func TestConnectionIsNotKeptAfterAnError(t *testing.T) {
	for name, answer := range map[string]string{
		"refused":   "TAG NO not now",
		"timed out": silence,
	} {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: "MOVE UIDPLUS", answer: func(_ int, cmd string) string {
				if strings.HasPrefix(cmd, "UID ") {
					return answer
				}
				return usual
			}}
			account := startMoveIMAPServer(t, srv)
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			for i, call := range []func() error{
				func() error { return DeleteEmailFromMailbox(ctx, account, "INBOX", 5) },
				func() error { _, err := FetchRawMessageFromMailbox(account, "INBOX", 5); return err },
			} {
				if err := call(); err == nil {
					t.Error("no error from a command that failed")
				}
				if n := keptConns(account); n != 0 {
					t.Errorf("%d connections kept, want none", n)
				}
				srv.waitClosed(t, i+1)
			}
		})
	}
}

// TestChangedLoginIsNotReused: after a change of password or settings, the
// connection with the old ones is neither used nor left open.
func TestChangedLoginIsNotReused(t *testing.T) {
	t.Setenv("PATH", "") // so that no script runs for the OAuth token
	for name, change := range map[string]func(*config.Account){
		"password":         func(a *config.Account) { a.Password = "changed" },
		"password command": func(a *config.Account) { a.PassCmd = "changed" },
		"login":            func(a *config.Account) { a.Email = "changed@example.com" },
		"OAuth":            func(a *config.Account) { a.AuthMethod = "oauth2" },
		"TLS checks":       func(a *config.Account) { a.Insecure = false },
	} {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: "MOVE UIDPLUS"}
			account := startMoveIMAPServer(t, srv)
			if err := DeleteEmailFromMailbox(context.Background(), account, "INBOX", 5); err != nil {
				t.Fatal(err)
			}
			before, key := len(srv.received(1)), accountKey(account)
			change(account)
			// The last two cannot log in to this server.
			err := DeleteEmailFromMailbox(context.Background(), account, "INBOX", 6)
			if wantErr := name == "OAuth" || name == "TLS checks"; (err != nil) != wantErr {
				t.Errorf("err = %v, want an error: %v", err, wantErr)
			}
			if accountKey(account) == key {
				srv.waitClosed(t, 1)
			} else {
				srv.waitClosedFor(t, 1, 3*replyTimeout) // by itself
			}
			// go-imap asks for the capabilities by itself some time after the login.
			got := slices.DeleteFunc(srv.received(1)[before:], func(cmd string) bool { return cmd == "CAPABILITY" })
			if len(got) != 0 {
				t.Errorf("used the old connection: %q", got)
			}
			srv.commands(t)
		})
	}
}

// TestOAuthTokenIsOnlyForLogin: a kept connection outlives its token, and a
// new one asks for a fresh token.
func TestOAuthTokenIsOnlyForLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script in place of python3")
	}
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens")
	script := "#!/bin/sh\necho token >> " + tokens + "\necho token\n"
	if err := os.WriteFile(filepath.Join(dir, "python3"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	srv := &moveServer{caps: "MOVE UIDPLUS"}
	account := startMoveIMAPServer(t, srv)
	account.AuthMethod = "oauth2"
	for i, want := range []int{1, 1, 2} {
		if i == 2 {
			srv.hangUp(1)
		}
		if err := DeleteEmailFromMailbox(context.Background(), account, "INBOX", 5); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(tokens); strings.Count(string(got), "token") != want {
			t.Errorf("asked for tokens after action %d: %q, want %d", i+1, got, want)
		}
	}
	srv.commands(t)
}

// TestIdleConnectionIsClosed: after two minutes (replyTimeout) by the clock on
// the wall, as the one of timers stands still while a laptop sleeps.
func TestIdleConnectionIsClosed(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS"}
	account := startMoveIMAPServer(t, srv)
	remove := func() {
		t.Helper()
		if err := DeleteEmailFromMailbox(context.Background(), account, "INBOX", 5); err != nil {
			t.Fatal(err)
		}
	}
	remove()
	p := poolOf(account)
	pools.Lock()
	p.kept[0].since = p.kept[0].since.Add(-replyTimeout)
	pools.Unlock()
	remove()
	if n := srv.count("LOGIN"); n != 2 {
		t.Errorf("%d logins, want 2: the first connection slept too long", n)
	}
	srv.waitClosed(t, 1)
	srv.waitClosedFor(t, 2, 3*replyTimeout) // by itself
}

// TestParallelOperationsStayUnderTheLimit: 20 operations at once used to open
// up to 20 connections, more than servers allow.
func TestParallelOperationsStayUnderTheLimit(t *testing.T) {
	// An operation must also not run in the folder of another one: each has
	// its own, named like the UID of its email.
	var mu sync.Mutex
	selected := map[int]string{}
	srv := &moveServer{caps: "MOVE UIDPLUS", maxLogins: 10, selectDelay: 20 * time.Millisecond}
	srv.answer = func(conn int, cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		fields := strings.Fields(cmd)
		switch fields[0] {
		case "SELECT":
			selected[conn] = strings.Trim(fields[1], `"`)
		case "UID":
			if fields[2] != selected[conn] {
				t.Errorf("%q in folder %s", cmd, selected[conn])
			}
		}
		return answerFetch(conn, cmd)
	}
	account := startMoveIMAPServer(t, srv)

	var wg sync.WaitGroup
	for uid := range uint32(20) {
		wg.Go(func() {
			var err error
			if folder := fmt.Sprint(uid + 1); uid%3 == 0 {
				err = DeleteEmailFromMailbox(context.Background(), account, folder, uid+1)
			} else {
				_, _, _, err = FetchEmailBodyFromMailbox(account, folder, uid+1)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := keptConns(account); n > maxKept {
		t.Errorf("%d connections kept, want at most %d", n, maxKept)
	}
	srv.commands(t)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.maxBusy > maxReads+1 {
		t.Errorf("%d operations at the same time, want at most %d", srv.maxBusy, maxReads+1)
	}
}

// TestOperationsThatNeedTwoConnectionsDoNotBlock: each used to hold its first
// connection while it opened the second. With a limit on connections, as many
// of them as the limit would wait for each other for good.
func TestOperationsThatNeedTwoConnectionsDoNotBlock(t *testing.T) {
	calls := maps.Clone(otherOps)
	calls["raw message after a failed BODYSTRUCTURE"] = func(a *config.Account) error {
		_, _, _, err := FetchEmailBodyFromMailbox(a, "INBOX", 5)
		return err
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{selectDelay: 20 * time.Millisecond, answer: func(conn int, cmd string) string {
				if strings.Contains(cmd, "BODYSTRUCTURE") {
					return "TAG NO cannot parse this one"
				}
				return answerFetch(conn, cmd)
			}}
			account := startMoveIMAPServer(t, srv)
			errs := make(chan error, 2*maxReads)
			for range cap(errs) {
				go func() { errs <- call(account) }()
			}
			for range cap(errs) {
				select {
				case err := <-errs:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(5 * replyTimeout):
					t.Fatal("the operations wait for each other")
				}
			}
			srv.commands(t)
		})
	}
}

// TestCloseConnections: also those in use are closed when their operation is
// done, as their login may be outdated.
func TestCloseConnections(t *testing.T) {
	srv := &moveServer{}
	account := startMoveIMAPServer(t, srv)
	idle, _, err := openMailbox(account, "INBOX", nil)
	if err != nil {
		t.Fatal(err)
	}
	busy, _, err := openMailbox(account, "INBOX", nil)
	if err != nil {
		t.Fatal(err)
	}
	idle.keep()
	CloseConnections()
	srv.waitClosed(t, 1)
	if busy.State() == imap.ConnStateLogout {
		t.Error("closed a connection in use")
	}
	busy.keep()
	srv.waitClosed(t, 2)
}

// TestIdleWatcherKeepsItsConnection: it is not one of those kept for the next
// operation.
func TestIdleWatcherKeepsItsConnection(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	_, updates := startIdleTestWatcher(t, s, account)
	CloseConnections()
	s.push("* 4 EXISTS")
	expectIdleUpdate(t, updates)
	if n := s.conns.Load(); n != 1 {
		t.Errorf("connected %d times, want one connection that stays", n)
	}
}

type recordingConn struct {
	net.Conn
	deadline time.Time
}

func (c *recordingConn) SetReadDeadline(t time.Time) error {
	c.deadline = t
	return nil
}

func (c *recordingConn) Write(b []byte) (int, error) { return len(b), nil }

// TestCommandHasItsWholeTime: the time to answer used to count from the last
// reply, so a command after a while of silence got only the rest of it.
func TestCommandHasItsWholeTime(t *testing.T) {
	for _, maxWait := range []time.Duration{replyTimeout, idleReplyTimeout} {
		c := &recordingConn{}
		if _, err := (deadlineConn{c, maxWait}).Write([]byte("T1 NOOP\r\n")); err != nil {
			t.Fatal(err)
		}
		if left := time.Until(c.deadline); left > replyTimeout || left < replyTimeout-time.Second {
			t.Errorf("%s to answer, want %s", left, replyTimeout)
		}
	}
}
