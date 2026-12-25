package fetcher

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
)

// TestFailedLoginClosesConnection: a rejected LOGIN must not leave the
// connection open, or every retry with a wrong password leaks one until the
// server hits its per-account connection cap.
func TestFailedLoginClosesConnection(t *testing.T) {
	account, closed := startRejectingIMAPServer(t)

	_, err := FetchFolders(account)
	if err == nil || !strings.Contains(err.Error(), "authentication error") {
		t.Fatalf("FetchFolders error = %v, want an authentication error", err)
	}

	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("server never saw the client connection close after the failed LOGIN")
	}
}

// startRejectingIMAPServer starts a server that answers LOGIN with NO and
// returns an account for it and a channel closed once the client hangs up.
func startRejectingIMAPServer(t *testing.T) (*config.Account, <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("starting test IMAP server: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	cert := newTestTLSCertificate(t)
	closed := make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		defer close(closed)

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
				write("%s NO [AUTHENTICATIONFAILED] invalid credentials", tag)
			default:
				write("%s OK completed", tag)
			}
		}
	}()

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return &config.Account{
		ID:              "test-account",
		Email:           "user@me.com",
		Password:        "wrong",
		ServiceProvider: "custom",
		IMAPServer:      host,
		IMAPPort:        port,
		Insecure:        true,
		SC:              &config.SessionCache{},
	}, closed
}
