package fetcher

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
)

// TestFetchFoldersReportsTotals: the folder listing carries each folder's
// total next to its unread count, whether the server sends them inline
// (LIST-STATUS) or per folder (STATUS), without extra commands. A folder the
// server gives no counts for is marked as having no known total.
func TestFetchFoldersReportsTotals(t *testing.T) {
	for _, listStatus := range []bool{true, false} {
		t.Run(fmt.Sprintf("listStatus=%v", listStatus), func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("starting test IMAP server: %v", err)
			}
			defer listener.Close()

			cert := newTestTLSCertificate(t)
			statusCmds := make(chan string, 8)
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					go serveFolderCountsConn(conn, cert, listStatus, statusCmds)
				}
			}()

			host, portText, _ := net.SplitHostPort(listener.Addr().String())
			port, _ := strconv.Atoi(portText)
			account := &config.Account{
				ID:              "test-account",
				Email:           "user@example.com",
				Password:        "password",
				ServiceProvider: "custom",
				IMAPServer:      host,
				IMAPPort:        port,
				Insecure:        true,
				SC:              &config.SessionCache{},
			}

			folders, err := FetchFolders(account)
			if err != nil {
				t.Fatalf("FetchFolders: %v", err)
			}
			got := map[string]Folder{}
			for _, f := range folders {
				got[f.Name] = f
			}
			if f := got["INBOX"]; f.Unread != 3 || f.Total != 120 || !f.TotalKnown {
				t.Errorf("INBOX = %+v, want 3 unread of a known 120", f)
			}
			if f := got["Archive"]; f.Unread != 0 || f.Total != 45 || !f.TotalKnown {
				t.Errorf("Archive = %+v, want 0 unread of a known 45", f)
			}
			if f, ok := got["Broken"]; !ok || f.Total != 0 || f.TotalKnown {
				t.Errorf("Broken = %+v (listed %v), want no known total", f, ok)
			}
			close(statusCmds)
			n := 0
			for range statusCmds {
				n++
			}
			if want := map[bool]int{true: 0, false: 3}[listStatus]; n != want {
				t.Errorf("sent %d STATUS commands, want %d", n, want)
			}
		})
	}
}

// serveFolderCountsConn answers a folder listing of INBOX (3 unread of 120),
// Archive (45 read) and Broken, whose counts it never gives: LIST-STATUS
// leaves it out and STATUS fails. It reports only the STATUS items asked
// for, so a client that does not ask for MESSAGES gets no total.
func serveFolderCountsConn(conn net.Conn, cert tls.Certificate, listStatus bool, statusCmds chan<- string) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	write := func(format string, args ...any) {
		fmt.Fprintf(writer, format+"\r\n", args...)
		writer.Flush()
	}
	counts := map[string][2]int{"INBOX": {120, 3}, "Archive": {45, 0}}
	status := func(mailbox, request string) {
		var items []string
		if strings.Contains(request, "MESSAGES") {
			items = append(items, fmt.Sprintf("MESSAGES %d", counts[mailbox][0]))
		}
		if strings.Contains(request, "UNSEEN") {
			items = append(items, fmt.Sprintf("UNSEEN %d", counts[mailbox][1]))
		}
		write("* STATUS %s (%s)", mailbox, strings.Join(items, " "))
	}

	caps := "IMAP4rev1 AUTH=PLAIN STARTTLS"
	if listStatus {
		caps += " LIST-STATUS"
	}
	write("* OK matcha test server")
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
			write("* CAPABILITY %s", caps)
			write("%s OK CAPABILITY completed", tag)
		case "STARTTLS":
			write("%s OK BEGIN TLS negotiation", tag)
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			reader = bufio.NewReader(tlsConn)
			writer = bufio.NewWriter(tlsConn)
		case "LIST":
			for _, mailbox := range []string{"INBOX", "Archive", "Broken"} {
				write(`* LIST () "/" %s`, mailbox)
				if _, ok := counts[mailbox]; ok && listStatus && strings.Contains(line, "RETURN") {
					status(mailbox, line)
				}
			}
			write("%s OK LIST completed", tag)
		case "STATUS":
			statusCmds <- line
			mailbox := strings.Trim(fields[2], `"`)
			if _, ok := counts[mailbox]; !ok {
				write("%s NO STATUS failed", tag)
				continue
			}
			status(mailbox, line)
			write("%s OK STATUS completed", tag)
		case "LOGOUT":
			write("* BYE logging out")
			write("%s OK LOGOUT completed", tag)
			return
		default:
			write("%s OK completed", tag)
		}
	}
}
