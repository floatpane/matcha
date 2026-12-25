package fetcher

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/floatpane/matcha/config"
)

func TestEnvelopeFromHeader(t *testing.T) {
	raw := "Date: Sat, 05 Feb 2022 20:09:33 +0000\r\n" +
		"Subject: =?UTF-8?Q?caf=C3=A9?=\r\n" +
		"From: \"mIRC Co. Ltd.\" <support@mirc.com>\r\n" +
		"To: user@me.com, Other <other@me.com>\r\n" +
		"In-Reply-To: <parent@mirc.com>\r\n" +
		"Message-ID: <abc@mirc.com>\r\n\r\n"

	env := envelopeFromHeader([]byte(raw))

	if want := time.Date(2022, 2, 5, 20, 9, 33, 0, time.UTC); !env.Date.Equal(want) {
		t.Errorf("Date = %v, want %v", env.Date, want)
	}
	if env.Subject != "café" {
		t.Errorf("Subject = %q, want %q", env.Subject, "café")
	}
	if want := (imap.Address{Name: "mIRC Co. Ltd.", Mailbox: "support", Host: "mirc.com"}); len(env.From) != 1 || env.From[0] != want {
		t.Errorf("From = %+v, want [%+v]", env.From, want)
	}
	if len(env.To) != 2 || env.To[0].Addr() != "user@me.com" || env.To[1].Addr() != "other@me.com" {
		t.Errorf("To = %+v", env.To)
	}
	if len(env.InReplyTo) != 1 || env.InReplyTo[0] != "parent@mirc.com" {
		t.Errorf("InReplyTo = %v", env.InReplyTo)
	}
	if env.MessageID != "abc@mirc.com" {
		t.Errorf("MessageID = %q, want abc@mirc.com", env.MessageID)
	}
}

func TestEnvelopeFromHeaderKeepsFieldsAroundBadMessageID(t *testing.T) {
	raw := "Subject: mIRC registration\r\n" +
		"From: support@mirc.com\r\n" +
		"Message-ID: <\"61FED97D.4359142F@\"@mirc.com>\r\n\r\n"

	env := envelopeFromHeader([]byte(raw))

	if env.Subject != "mIRC registration" {
		t.Errorf("Subject = %q", env.Subject)
	}
	if len(env.From) != 1 || env.From[0].Addr() != "support@mirc.com" {
		t.Errorf("From = %+v", env.From)
	}
	if want := `"61FED97D.4359142F@"@mirc.com`; env.MessageID != want {
		t.Errorf("MessageID = %q, want %q", env.MessageID, want)
	}
}

func TestLooseMessageID(t *testing.T) {
	for in, want := range map[string]string{
		`<"61FED97D.4359142F@"@mirc.com>`: `"61FED97D.4359142F@"@mirc.com`,
		`junk <a@b>`:                      "",
		`<bad> <good@x>`:                  "",
		`(comment)`:                       "",
		`<MESSAGE_ID>`:                    "",
		"<x\ry@z>":                        "",
	} {
		if got := looseMessageID(in); got != want {
			t.Errorf("looseMessageID(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestEnvelopeFromHeaderDecodesNamesInAnyCharset: go-message alone fails the
// whole address list on a name in a charset other than UTF-8 or Latin-1.
func TestEnvelopeFromHeaderDecodesNamesInAnyCharset(t *testing.T) {
	raw := "From: =?windows-1252?Q?Jos=E9?= <jose@example.com>\r\n" +
		"To: =?x-unknown?Q?abc?= <user@me.com>\r\n\r\n"

	env := envelopeFromHeader([]byte(raw))

	if len(env.From) != 1 || env.From[0].Name != "José" || env.From[0].Addr() != "jose@example.com" {
		t.Errorf("From = %+v", env.From)
	}
	if len(env.To) != 1 || env.To[0].Addr() != "user@me.com" {
		t.Errorf("To = %+v", env.To)
	}
}

// TestFetchMailboxEmailsSurvivesUnparsableEnvelope replays iCloud's reply
// from #1797: an ENVELOPE with unescaped quotes in the Message-ID makes
// go-imap drop the connection, and the folder must still load.
func TestFetchMailboxEmailsSurvivesUnparsableEnvelope(t *testing.T) {
	account, _ := startICloudIMAPServer(t)

	emails, err := FetchMailboxEmails(account, "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("FetchMailboxEmails: %v", err)
	}
	if len(emails) != 3 {
		t.Fatalf("got %d emails, want 3: %+v", len(emails), emails)
	}
	got := map[uint32]Email{}
	for _, e := range emails {
		got[e.UID] = e
	}
	if e := got[7618]; e.Subject != "mIRC registration" || !strings.Contains(e.From, "support@mirc.com") {
		t.Errorf("malformed message = %+v", e)
	}
	if e := got[7617]; e.Subject != "first" || e.MessageID != "a@me.com" {
		t.Errorf("message 7617 = %+v", e)
	}
}

// TestFetchEmailBodySurvivesUnparsableEnvelope opens the message whose
// envelope iCloud mangles. Asking for ENVELOPE dropped the connection, and
// the raw-message fallback lost the attachments.
func TestFetchEmailBodySurvivesUnparsableEnvelope(t *testing.T) {
	account, conns := startICloudIMAPServer(t)

	body, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", 7618)
	if err != nil {
		t.Fatalf("FetchEmailBodyFromMailbox: %v", err)
	}
	if !strings.Contains(body, "hello") {
		t.Errorf("body = %q, want it to contain hello", body)
	}
	if len(atts) != 1 || atts[0].Filename != "receipt.pdf" {
		t.Errorf("attachments = %+v, want receipt.pdf", atts)
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("opened %d connections, want 1", n)
	}
}

// startICloudIMAPServer starts a server that replays iCloud's replies from
// #1797 and returns an account for it and a count of accepted connections.
func startICloudIMAPServer(t *testing.T) (*config.Account, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("starting test IMAP server: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	cert := newTestTLSCertificate(t)
	conns := &atomic.Int32{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go serveICloudIMAPConn(conn, cert)
		}
	}()

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return &config.Account{
		ID:              "test-account",
		Email:           "user@me.com",
		Password:        "password",
		ServiceProvider: "custom",
		IMAPServer:      host,
		IMAPPort:        port,
		Insecure:        true,
		CatchAll:        true,
		SC:              &config.SessionCache{},
	}, conns
}

// The malformed message as multipart/mixed with a text part and a PDF.
const (
	icloudBodyStructure = `BODYSTRUCTURE (("TEXT" "PLAIN" ("CHARSET" "utf-8") NIL NIL "7BIT" 5 1 NIL NIL NIL NIL)("APPLICATION" "PDF" ("NAME" "receipt.pdf") NIL NIL "BASE64" 8 NIL ("ATTACHMENT" ("FILENAME" "receipt.pdf")) NIL NIL) "MIXED" ("BOUNDARY" "b") NIL NIL NIL)`                                 //nolint:dupword
	icloudBadEnvelope   = `ENVELOPE ("Sat, 05 Feb 2022 20:09:33 +0000" "mIRC registration" (("mIRC Co. Ltd." NIL "support" "mirc.com")) (("mIRC Co. Ltd." NIL "support" "mirc.com")) (("mIRC Co. Ltd." NIL "support" "mirc.com")) ((NIL NIL "user" "me.com")) NIL NIL NIL "<"61FED97D.4359142F@"@mirc.com>")` //nolint:dupword
	icloudRawMessage    = "From: \"mIRC Co. Ltd.\" <support@mirc.com>\r\nSubject: mIRC registration\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nhello\r\n" +
		"--b\r\nContent-Type: application/pdf; name=receipt.pdf\r\nContent-Disposition: attachment; filename=receipt.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0=\r\n--b--\r\n"
)

var fetchSectionRe = regexp.MustCompile(`BODY\.PEEK\[([^\]]*)\]`)

func serveICloudIMAPConn(conn net.Conn, cert tls.Certificate) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	write := func(format string, args ...any) {
		fmt.Fprintf(writer, format+"\r\n", args...)
		writer.Flush()
	}

	// See moveServer.serve for why the replies announce the capabilities.
	write("* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN STARTTLS] matcha test server")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return
		}
		tag := fields[0]
		switch strings.ToUpper(fields[1]) {
		case "CAPABILITY":
			write("* CAPABILITY IMAP4rev1 AUTH=PLAIN STARTTLS")
			write("%s OK CAPABILITY completed", tag)
		case "STARTTLS":
			write("%s OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] BEGIN TLS negotiation", tag)
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			reader = bufio.NewReader(tlsConn)
			writer = bufio.NewWriter(tlsConn)
		case "LOGIN":
			write("%s OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] LOGIN completed", tag)
		case "SELECT":
			write("* 3 EXISTS")
			write("%s OK [READ-WRITE] SELECT completed", tag)
		case "UID":
			// UID FETCH 7618 ...: opening the malformed message.
			switch {
			case strings.Contains(line, "ENVELOPE"):
				write("* 2 FETCH (UID 7618 %s %s)", icloudBodyStructure, icloudBadEnvelope)
			case strings.Contains(line, "BODYSTRUCTURE"):
				from := "From: \"mIRC Co. Ltd.\" <support@mirc.com>\r\n\r\n"
				write("* 2 FETCH (UID 7618 %s BODY[HEADER.FIELDS (From)] {%d}\r\n%s)", icloudBodyStructure, len(from), from)
			case strings.Contains(line, "BODY.PEEK[1]"):
				write("* 2 FETCH (UID 7618 BODY[1] {5}\r\nhello)")
			case strings.Contains(line, "BODY.PEEK[]"):
				write("* 2 FETCH (UID 7618 BODY[] {%d}\r\n%s)", len(icloudRawMessage), icloudRawMessage)
			}
			write("%s OK UID FETCH completed", tag)
		case "FETCH":
			if strings.Contains(line, "ENVELOPE") {
				write(`* 1 FETCH (UID 7617 FLAGS () ENVELOPE ("Fri, 04 Feb 2022 10:00:00 +0000" "first" ((NIL NIL "a" "me.com")) NIL NIL ((NIL NIL "user" "me.com")) NIL NIL NIL "<a@me.com>"))`) //nolint:dupword
				write("* 2 FETCH (UID 7618 FLAGS () %s)", icloudBadEnvelope)
				write("%s OK FETCH completed", tag)
				continue
			}
			headers := map[string]string{
				"1": "Date: Fri, 04 Feb 2022 10:00:00 +0000\r\nSubject: first\r\nFrom: a@me.com\r\nTo: user@me.com\r\nMessage-ID: <a@me.com>\r\n\r\n",
				"2": "Date: Sat, 05 Feb 2022 20:09:33 +0000\r\nSubject: mIRC registration\r\nFrom: \"mIRC Co. Ltd.\" <support@mirc.com>\r\nTo: user@me.com\r\nMessage-ID: <\"61FED97D.4359142F@\"@mirc.com>\r\n\r\n",
				"3": "Date: Sun, 06 Feb 2022 08:00:00 +0000\r\nSubject: third\r\nFrom: c@me.com\r\nTo: user@me.com\r\nMessage-ID: <c@me.com>\r\n\r\n",
			}
			sections := fetchSectionRe.FindAllStringSubmatch(line, -1)
			for i, uid := range []string{"7617", "7618", "7619"} {
				seq := strconv.Itoa(i + 1)
				var b strings.Builder
				fmt.Fprintf(&b, "* %s FETCH (UID %s FLAGS ()", seq, uid)
				for _, s := range sections {
					data := ""
					if strings.Contains(s[1], "Message-ID") {
						data = headers[seq]
					}
					fmt.Fprintf(&b, " BODY[%s] {%d}\r\n%s", s[1], len(data), data)
				}
				write("%s)", b.String())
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
