package fetcher

import (
	"crypto/tls"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
)

// startMemIMAPServer serves the mailboxes of user, which it creates.
func startMemIMAPServer(t *testing.T) (*imapmemserver.User, *config.Account) {
	t.Helper()
	user := imapmemserver.NewUser("user@example.com", "password")
	store := imapmemserver.New()
	store.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return store.NewSession(), nil, nil
		},
		TLSConfig:    &tls.Config{Certificates: []tls.Certificate{newTestTLSCertificate(t)}},
		InsecureAuth: true,
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return user, &config.Account{
		ID:              "test-account",
		Email:           "user@example.com",
		Password:        "password",
		ServiceProvider: "custom",
		IMAPServer:      host,
		IMAPPort:        port,
		Insecure:        true,
		SC:              &config.SessionCache{},
	}
}

func deliver(t *testing.T, user *imapmemserver.User, folder string, flags ...imap.Flag) {
	t.Helper()
	message := strings.NewReader("From: boss@example.com\r\nTo: user@example.com\r\nSubject: hi\r\n\r\ntext\r\n")
	if _, err := user.Append(folder, message, &imap.AppendOptions{Flags: flags}); err != nil {
		t.Fatal(err)
	}
}

// TestFetchFoldersCountsOnlyListedMail: the server also counts unread mail that
// the account's list leaves out.
func TestFetchFoldersCountsOnlyListedMail(t *testing.T) {
	testhome.Use(t, t.TempDir())
	user, account := startMemIMAPServer(t)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	requireUnread := func(when string, want uint32) {
		t.Helper()
		folders, err := FetchFolders(account)
		if err != nil {
			t.Fatal(err)
		}
		if len(folders) != 1 || folders[0].Unread != want {
			t.Fatalf("%s the folders are %+v, want INBOX with %d unread", when, folders, want)
		}
	}
	for range 2 {
		deliver(t, user, "INBOX")
		deliver(t, user, "INBOX", imap.FlagSeen)
	}
	requireUnread("before the first sync", 2)

	if _, err := SyncFolderEmails(account, "INBOX"); err != nil {
		t.Fatal(err)
	}
	state, _ := config.LoadFolderSyncState("INBOX", account.ID)
	leaveOut := func(uids ...uint32) {
		t.Helper()
		state.Skipped = uids
		if err := config.SaveFolderSyncState("INBOX", account.ID, state); err != nil {
			t.Fatal(err)
		}
	}
	leaveOut(1, 2)
	requireUnread("without the emails left out", 1)
	deliver(t, user, "INBOX")
	requireUnread("with a new email", 2)

	state.UIDValidity++ // the UIDs name other emails now
	leaveOut(1, 2)
	requireUnread("once the state is out of date", 3)
}
