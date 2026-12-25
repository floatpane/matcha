package fetcher

import (
	"bytes"
	"crypto/tls"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

func TestBuildSearchCriteria(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	c := buildSearchCriteria(backend.SearchQuery{
		From: "alice@example.com", To: "bob@example.com", Subject: "invoice",
		Body: "paid", Since: since, Before: before, LargerThan: 4096,
	})

	if len(c.Header) != 3 || c.Header[0].Key != "From" || c.Header[1].Key != "To" || c.Header[2].Key != "Subject" {
		t.Fatalf("headers = %+v", c.Header)
	}
	if len(c.Body) != 1 || c.Body[0] != "paid" || !c.Since.Equal(since) || !c.Before.Equal(before) || c.Larger != 4096 {
		t.Fatalf("criteria = %+v", c)
	}
	if searchLimit(backend.SearchQuery{}) != 100 || searchLimit(backend.SearchQuery{Limit: 25}) != 25 {
		t.Fatal("unexpected search limit")
	}
}

// wireLog is what a test server and its clients said.
type wireLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *wireLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *wireLog) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer l.buf.Reset()
	return l.buf.String()
}

type literal struct{ *bytes.Reader }

func (l literal) Size() int64 { return int64(l.Len()) }

// startSearchIMAPServer starts an IMAP server that has the messages in INBOX.
func startSearchIMAPServer(t *testing.T, messages ...string) (*config.Account, *wireLog) {
	t.Helper()
	user := imapmemserver.NewUser("user@example.com", "password")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	for _, m := range messages {
		raw := []byte(strings.ReplaceAll(m, "\n", "\r\n"))
		if _, err := user.Append("INBOX", literal{bytes.NewReader(raw)}, &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mem := imapmemserver.New()
	mem.AddUser(user)
	wire := &wireLog{}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:        imap.CapSet{imap.CapIMAP4rev1: {}},
		TLSConfig:   &tls.Config{Certificates: []tls.Certificate{newTestTLSCertificate(t)}},
		DebugWriter: wire,
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	go srv.Serve(listener)

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return &config.Account{
		ID: "test-account", Email: "user@example.com", Password: "password", ServiceProvider: "custom",
		IMAPServer: host, IMAPPort: port, Insecure: true, SC: &config.SessionCache{},
	}, wire
}

// TestSearchFindsPlainWordsAnywhere: a plain word was only looked for in the
// body, so the mail with that subject or from that sender was not found.
func TestSearchFindsPlainWordsAnywhere(t *testing.T) {
	account, wire := startSearchIMAPServer(t,
		"From: Billing <billing@acme.example>\nTo: user@example.com\nSubject: Invoice 4711\n\nPlease find the document attached.\n",
		"From: ann@example.com\nTo: Li Wei <li@example.com>\nCc: bob@example.com\nSubject: =?utf-8?q?=C3=9Cberweisung?=\n\nI don't know.\n",
		"Received: from mail.acme.example\nFrom: ann@example.com\nTo: user@example.com\nSubject: lunch\n\nat noon?\n",
	)
	for query, want := range map[string][]uint32{
		"invoice":              {1},
		"acme":                 {1}, // not the third, which only went through their server
		"document":             {1},
		"li wei":               {2},
		"bob":                  {2},
		"don't":                {2},
		"überweisung":          {2},
		"ann":                  {3, 2},
		"billing document":     {1},
		"billing lunch":        nil,
		`"find the document"`:  {1},
		"subject:lunch ann":    {3},
		"body:invoice":         nil,
		"body:document acme":   {1},
		"from:ann überweisung": {2},
	} {
		wire.take()
		emails, err := SearchMailbox(account, "INBOX", backend.ParseSearchQuery(query))
		if err != nil {
			t.Errorf("search %q: %v", query, err)
		}
		var got []uint32
		for _, e := range emails {
			got = append(got, e.UID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("search %q found %v, want %v", query, got, want)
		}
		// The server need only know ASCII unless told otherwise (RFC 3501).
		if sent, want := strings.Contains(wire.take(), "SEARCH CHARSET UTF-8 "), strings.Contains(query, "ü"); sent != want {
			t.Errorf("search %q names the charset: %v, want %v", query, sent, want)
		}
	}
}
