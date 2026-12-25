package pop3

import (
	"bufio"
	"cmp"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-message"
	"github.com/floatpane/matcha/config"
	pop3client "github.com/knadh/go-pop3"
)

// mailbox is a POP3 server that keeps its messages between sessions. Each
// message is only a subject.
type mailbox struct {
	noUIDL bool
	// onTop runs before a message is sent. A reply it returns is sent instead.
	onTop func(subject string) string

	mu       sync.Mutex
	messages []string
}

// hangUp is the reply of onTop that closes the connection.
const hangUp = "hang up"

// open starts the server and returns a provider for it.
func (m *mailbox) open(t *testing.T) *Provider {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go m.serve(conn)
		}
	}()
	p := newTestProvider(ln.Addr().(*net.TCPAddr).Port)
	p.account.ID = t.Name()
	return p
}

// left returns the subjects of the messages on the server.
func (m *mailbox) left() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.messages)
}

func (m *mailbox) serve(conn net.Conn) {
	defer conn.Close()
	send := func(reply string) { _, _ = conn.Write([]byte(reply + "\r\n")) }
	messages := m.left()

	send("+OK")
	for sc := bufio.NewScanner(conn); sc.Scan(); {
		args := append(strings.Fields(sc.Text()), "")
		n, _ := strconv.Atoi(args[1])
		switch {
		case args[0] == "UIDL" && m.noUIDL:
			send("-ERR unknown command")
		case args[0] == "UIDL" || args[0] == "LIST":
			send("+OK")
			for i, subject := range messages {
				if args[0] == "LIST" {
					subject = "100"
				}
				send(strconv.Itoa(i+1) + " " + subject)
			}
			send(".")
		case args[0] == "TOP" || args[0] == "RETR":
			var reply string
			if m.onTop != nil {
				reply = m.onTop(messages[n-1])
			}
			if reply == hangUp {
				return
			}
			send(cmp.Or(reply, "+OK\r\nSubject: "+messages[n-1]+"\r\n\r\ntext\r\n."))
		case args[0] == "DELE":
			messages[n-1] = ""
			send("+OK")
		case args[0] == "QUIT":
			m.mu.Lock()
			m.messages = slices.DeleteFunc(messages, func(subject string) bool { return subject == "" })
			m.mu.Unlock()
			send("+OK")
			return
		default:
			send("+OK")
		}
	}
}

// refresh lists the emails and caches them, as a sync does. It returns their
// UIDs and which of them are read, by subject.
func refresh(t *testing.T, p *Provider) (uids map[string]uint32, read []string) {
	t.Helper()
	emails, err := p.FetchEmails(t.Context(), "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("FetchEmails: %v", err)
	}
	uids = make(map[string]uint32)
	cached := make([]config.CachedEmail, 0, 2*len(emails))
	for _, e := range emails {
		uids[e.Subject] = e.UID
		if e.IsRead {
			read = append(read, e.Subject)
		}
		cached = append(cached,
			config.CachedEmail{UID: e.UID, AccountID: e.AccountID, IsRead: e.IsRead},
			config.CachedEmail{UID: e.UID, AccountID: "other account"})
	}
	if err := config.SaveFolderEmailCache("INBOX", cached); err != nil {
		t.Fatalf("SaveFolderEmailCache: %v", err)
	}
	return uids, read
}

func TestReadStateSurvivesRefresh(t *testing.T) {
	for name, noUIDL := range map[string]bool{"UIDL": false, "no UIDL": true} {
		t.Run(name, func(t *testing.T) {
			srv := &mailbox{noUIDL: noUIDL, messages: []string{"first", "second", "third"}}
			p := srv.open(t)
			uids, _ := refresh(t, p)

			if err := p.MarkAsRead(t.Context(), "INBOX", []uint32{uids["second"]}); err != nil {
				t.Fatalf("MarkAsRead: %v", err)
			}
			cached, _ := config.LoadFolderEmailCache("INBOX")
			for _, e := range cached {
				if e.IsRead && e.AccountID != p.account.ID {
					t.Error("the email of another account was marked read")
				}
			}

			// The message numbers change, and with a second refresh the list
			// the state was marked in is gone.
			if err := p.DeleteEmail(t.Context(), "INBOX", uids["first"]); err != nil {
				t.Fatalf("DeleteEmail: %v", err)
			}
			for range 2 {
				if _, read := refresh(t, p); !slices.Equal(read, []string{"second"}) {
					t.Fatalf("read emails after a refresh = %v, want only the second", read)
				}
			}

			if err := p.MarkAsUnread(t.Context(), "INBOX", []uint32{uids["second"]}); err != nil {
				t.Fatalf("MarkAsUnread: %v", err)
			}
			if _, read := refresh(t, p); len(read) != 0 {
				t.Fatalf("read emails after marking them unread = %v, want none", read)
			}
		})
	}
}

func TestMailReadDuringARefreshStaysRead(t *testing.T) {
	var p *Provider
	var uid uint32
	srv := &mailbox{messages: []string{"first"}, onTop: func(string) string {
		if uid != 0 {
			if err := p.MarkAsRead(t.Context(), "INBOX", []uint32{uid}); err != nil {
				t.Errorf("MarkAsRead: %v", err)
			}
		}
		return ""
	}}
	p = srv.open(t)
	uids, _ := refresh(t, p)
	uid = uids["first"]
	if _, read := refresh(t, p); !slices.Equal(read, []string{"first"}) {
		t.Errorf("read emails = %v, want the one read while the list was fetched", read)
	}
}

func TestWithoutUIDLActionsHitTheListedMessage(t *testing.T) {
	srv := &mailbox{noUIDL: true, messages: []string{"damaged", "first", "second", "third"}, onTop: func(subject string) string {
		if subject == "damaged" {
			return "-ERR damaged"
		}
		return ""
	}}
	p := srv.open(t)
	uids, _ := refresh(t, p)

	// Both from the same list, though the numbers change in between.
	for _, subject := range []string{"first", "second"} {
		if err := p.DeleteEmail(t.Context(), "INBOX", uids[subject]); err != nil {
			t.Fatalf("deleting the %s: %v", subject, err)
		}
	}
	if raw, err := p.FetchRawMessage(t.Context(), "INBOX", uids["third"]); err != nil || !strings.Contains(string(raw), "Subject: third") {
		t.Errorf("opening the third = %q, %v", raw, err)
	}

	if err := p.DeleteEmail(t.Context(), "INBOX", uids["first"]); err == nil {
		t.Error("deleting an email that is gone did not fail")
	}
	if left := srv.left(); !slices.Equal(left, []string{"damaged", "third"}) {
		t.Errorf("left on the server = %v, want the damaged and the third", left)
	}
}

func TestEntityToEmail_UIDWithoutUIDL(t *testing.T) {
	uid := func(number int, changed string) uint32 {
		var header message.Header
		for _, field := range []string{"Message-ID", "Received", "Date", "From", "Subject", "Status"} {
			value := "a"
			if field == changed {
				value = "b"
			}
			header.Set(field, value)
		}
		return entityToEmail(&header, pop3client.MessageID{ID: number}, "acct").UID
	}

	want := uid(1, "")
	if uid(2, "Status") != want {
		t.Error("the UID of a message changed with its number or status")
	}
	for _, field := range []string{"Message-ID", "Received", "Date", "From", "Subject"} {
		if uid(1, field) == want {
			t.Errorf("messages that differ in %s have the same UID", field)
		}
	}
}

func TestFetchEmails_LostConnectionIsAnError(t *testing.T) {
	for reply, want := range map[string]int{hangUp: 0, "-ERR damaged": 2} {
		srv := &mailbox{messages: []string{"first", "second", "third"}, onTop: func(subject string) string {
			if subject == "second" {
				return reply
			}
			return ""
		}}
		emails, err := srv.open(t).FetchEmails(t.Context(), "INBOX", 0, 0)
		if len(emails) != want || (err != nil) != (reply == hangUp) {
			t.Errorf("%q to the second of 3: %d emails, error %v; want %d emails", reply, len(emails), err, want)
		}
	}
}
