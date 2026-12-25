package fetcher

import (
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
)

// TestStalledServerDoesNotBlockReads: a server that stops answering used to
// block a read for good, and with it the sync of every other account.
func TestStalledServerDoesNotBlockReads(t *testing.T) {
	t.Parallel()
	reads := map[string]func(*config.Account) error{
		"SyncFolderEmails": func(a *config.Account) error {
			_, err := SyncFolderEmails(a, "INBOX")
			return err
		},
		"FetchFolders": func(a *config.Account) error {
			_, err := FetchFolders(a)
			return err
		},
		"FetchFolderEmailBody": func(a *config.Account) error {
			_, _, _, err := FetchFolderEmailBody(a, "INBOX", 5)
			return err
		},
		"FetchFolderAttachment": func(a *config.Account) error {
			_, err := FetchFolderAttachment(a, "INBOX", 5, "2", "base64")
			return err
		},
	}
	for name, read := range reads {
		for stage, srv := range map[string]*moveServer{
			"at login":  {hangLogin: true},
			"at a read": {hangReads: true},
		} {
			t.Run(name+" "+stage, func(t *testing.T) {
				t.Parallel()
				account := startMoveIMAPServer(t, srv)
				errc := make(chan error, 1)
				go func() { errc <- read(account) }()
				select {
				case err := <-errc:
					if err == nil {
						t.Fatal("no error from a server that never answered")
					}
				case <-time.After(5 * replyTimeout):
					t.Fatal("still waiting for a server that stopped answering")
				}
				srv.commands(t) // fails if the connection stays open
			})
		}
	}
}

// TestIdleOutlastsTheReplyTimeout: a connection that waits for new mail is
// meant to stay silent for longer than a server may take to answer.
func TestIdleOutlastsTheReplyTimeout(t *testing.T) {
	s, account := startFakeIdleServer(t, 3, 4)
	_, updates := startIdleTestWatcher(t, s, account)
	time.Sleep(replyTimeout + 200*time.Millisecond)
	s.push("* 4 EXISTS")
	expectIdleUpdate(t, updates)
	if n := s.conns.Load(); n != 1 {
		t.Fatalf("connected %d times, want one connection that stays", n)
	}
}
