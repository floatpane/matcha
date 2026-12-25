package daemonclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemon"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/testhome"
)

const recordingProtocol = "test-recording"

// deletes counts the deletes that ran in this process.
var deletes atomic.Int32

type recordingProvider struct{ backend.Provider }

func (recordingProvider) Close() error { return nil }

func (recordingProvider) DeleteEmails(context.Context, string, []uint32) error {
	deletes.Add(1)
	return nil
}

func init() {
	backend.RegisterBackend(recordingProtocol, func(*config.Account) (backend.Provider, error) {
		return recordingProvider{}, nil
	})
}

// redial hands out clients to those who connect to the daemon, one after the
// other. After that no daemon is running.
func redial(t *testing.T, clients ...*Client) {
	t.Helper()
	next := make(chan *Client, len(clients))
	for _, c := range clients {
		next <- c
	}
	orig := dialDaemonFunc
	t.Cleanup(func() { dialDaemonFunc = orig })
	dialDaemonFunc = func() (*Client, error) {
		select {
		case c := <-next:
			return c, nil
		default:
			return nil, errors.New("connect to daemon: no such file")
		}
	}
}

// newTestService returns a service on client that is gone when t ends.
func newTestService(t *testing.T, cfg *config.Config, client *Client) *daemonService {
	t.Helper()
	svc := newDaemonService(cfg, client)
	t.Cleanup(func() {
		svc.Close()
		for range svc.Events() { // until pumpEvents has ended
		}
	})
	return svc
}

// serve answers the requests on server with handle until the connection ends.
func serve(server *daemonrpc.Conn, handle func(*daemonrpc.Request)) {
	go func() {
		for {
			msg, err := server.ReceiveMessage()
			if err != nil {
				return
			}
			handle(msg.Request)
		}
	}()
}

// Every action failed until the user left the inbox.
func TestActionsRunHereWithoutTheDaemon(t *testing.T) {
	client, server := newTestClient(t)
	redial(t)
	svc := newTestService(t, &config.Config{Accounts: []config.Account{{ID: "a", Protocol: recordingProtocol}}}, client)
	deletes.Store(0)
	server.Close()
	for range 2 {
		if err := svc.DeleteEmails("a", "INBOX", []uint32{1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.CancelEmail("job"); !errors.Is(err, errNoDaemon) {
		t.Errorf("CancelEmail = %v; without the daemon the email cannot be held back", err)
	}

	// The undo time of a delete may end after the user left the inbox.
	svc.Close()
	if err := svc.DeleteEmails("a", "INBOX", []uint32{2}); err != nil {
		t.Fatal(err)
	}
	if got := deletes.Load(); got != 3 {
		t.Errorf("%d deletes ran, want 3", got)
	}
}

func TestServiceStartsTheDaemonAgain(t *testing.T) {
	origPause := reconnectPause
	t.Cleanup(func() { reconnectPause = origPause })
	reconnectPause = 10 * time.Millisecond

	for name, disabled := range map[string]bool{"after a crash": false, "not once it is disabled": true} {
		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "m") // t.TempDir is too long for a socket
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			testhome.Use(t, dir)
			for _, key := range []string{"XDG_RUNTIME_DIR", "TMP", "TEMP"} {
				t.Setenv(key, dir)
			}
			t.Cleanup(func() { _, _ = StopDaemon() })

			var dials atomic.Int32
			origDial := dialDaemonFunc
			t.Cleanup(func() { dialDaemonFunc = origDial })
			dialDaemonFunc = func() (*Client, error) {
				dials.Add(1)
				return dialDaemon()
			}

			client, server := newTestClient(t)
			svc := newTestService(t, &config.Config{}, client)
			svc.autoStart.Store(true)
			if disabled { // in the settings, after the service has started
				if err := config.SaveConfig(&config.Config{DisableDaemon: true}); err != nil {
					t.Fatal(err)
				}
			}
			server.Close()

			back := func() bool {
				c := svc.currentClient()
				return c != nil && c != client
			}
			if disabled {
				// By then the attempts that may start the daemon are over.
				back = func() bool { return dials.Load() >= 8 }
			}
			for deadline := time.Now().Add(20 * time.Second); !back() && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			c := svc.currentClient()
			if disabled {
				if _, running := daemon.IsRunning(daemonrpc.PIDPath()); running || c != nil {
					t.Fatal("the daemon was started although the user has disabled it")
				}
				return
			}
			if c == nil || c == client {
				t.Fatal("the daemon was not started again")
			}
			if _, err := c.Status(); err != nil {
				t.Fatalf("status of the new daemon: %v", err)
			}
		})
	}
}

// A mail server's error that mentions EOF closed the healthy connection to
// the daemon, and the action ran twice.
func TestMailServerErrorIsNoLostDaemon(t *testing.T) {
	client, server := newTestClient(t)
	redial(t)
	var moves atomic.Int32
	serve(server, func(r *daemonrpc.Request) {
		moves.Add(1)
		_ = server.SendError(r.ID, daemonrpc.ErrCodeInternal, "authentication error: unexpected EOF")
	})
	svc := newTestService(t, nil, client)
	err := svc.MoveEmails("a", []uint32{1}, "INBOX", "Archive")
	if err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
		t.Errorf("MoveEmails = %v, want the mail server's error", err)
	}
	if moves.Load() != 1 || client.isClosed() {
		t.Errorf("the move ran %d times, connection closed: %v; want one move on a connection that stays", moves.Load(), client.isClosed())
	}
}

// TestQueueEmailAfterALostConnection: the daemon goes away after it took the
// email over and before it said so. It must not get the email a second time,
// unless it knows that it is the same one.
func TestQueueEmailAfterALostConnection(t *testing.T) {
	for name, tc := range map[string]struct {
		build string
		asks  int
		err   error
	}{
		"older daemon": {"", 1, errMaybeQueued},
		"this build":   {"dev", 2, nil},
	} {
		t.Run(name, func(t *testing.T) {
			client1, server1 := newTestClient(t)
			client2, server2 := newTestClient(t)
			client1.build, client2.build = tc.build, tc.build
			redial(t, client2)
			jobs := make(chan string, 4)
			take := func(r *daemonrpc.Request) {
				var p daemonrpc.QueueEmailParams
				_ = json.Unmarshal(r.Params, &p)
				jobs <- p.JobID
			}
			serve(server1, func(r *daemonrpc.Request) { take(r); server1.Close() })
			serve(server2, func(r *daemonrpc.Request) {
				take(r)
				_ = server2.SendResponse(r.ID, daemonrpc.QueueEmailResult{JobID: "job"})
			})
			svc := newTestService(t, nil, client1)

			_, err := svc.QueueEmail("a", nil, nil, nil, "s", "b", "", nil, nil, "", nil, false, false, false, false, 5, nil, "")
			if !errors.Is(err, tc.err) {
				t.Errorf("QueueEmail = %v, want %v", err, tc.err)
			}
			if len(jobs) != tc.asks {
				t.Fatalf("the email was handed over %d times, want %d", len(jobs), tc.asks)
			}
			first := <-jobs
			if tc.asks == 2 && (first == "" || first != <-jobs) {
				t.Error("the second request does not have the job ID of the first")
			}
		})
	}
}

// Leaving the inbox during a delete reported it as failed, and the email was
// back in the list, although the server went on to delete it.
func TestCloseLetsCallsFinish(t *testing.T) {
	client, server := newTestClient(t)
	redial(t)
	requests := make(chan *daemonrpc.Request, 1)
	serve(server, func(r *daemonrpc.Request) { requests <- r })
	svc := newTestService(t, nil, client)
	result := make(chan error, 1)
	go func() { result <- svc.DeleteEmails("a", "INBOX", []uint32{1}) }()
	r := <-requests

	if err := svc.Close(); err != nil { // returns while the delete goes on
		t.Fatal(err)
	}
	_ = server.SendError(r.ID, daemonrpc.ErrCodeInternal, "mailbox is read-only")
	if err := <-result; err == nil || err.Error() != "mailbox is read-only" {
		t.Errorf("DeleteEmails = %v, want the daemon's answer", err)
	}
	select {
	case <-client.done:
	case <-time.After(5 * time.Second):
		t.Error("the connection stays open after the last call")
	}
}

// oldBuildClient returns a connection to a daemon of another build that
// answers a Restart with code.
func oldBuildClient(t *testing.T, code int) (client *Client, restarts *atomic.Int32) {
	t.Helper()
	client, server := newTestClient(t)
	client.build = "old"
	restarts = new(atomic.Int32)
	serve(server, func(r *daemonrpc.Request) {
		if r.Method == daemonrpc.MethodRestart {
			restarts.Add(1)
		}
		_ = server.SendError(r.ID, code, "busy")
	})
	t.Cleanup(func() { client.Close() })
	return client, restarts
}

// A busy daemon goes on, and the app does not try again to replace it.
func TestBusyDaemonIsNotReplaced(t *testing.T) {
	t.Cleanup(func() { replaced.Store(false) })
	client, restarts := oldBuildClient(t, daemonrpc.ErrCodeBusy)
	for range 2 {
		if got := replaceDaemon(client, 0); got != client || client.isClosed() {
			t.Fatal("a busy daemon must be used as it is")
		}
	}
	if restarts.Load() != 1 {
		t.Errorf("the daemon was asked to restart %d times, want once", restarts.Load())
	}
}

// A command that may not start the daemon does not replace one either, and
// does not have the other build do its work.
func TestCommandsLeaveAnotherBuildAlone(t *testing.T) {
	client, restarts := oldBuildClient(t, daemonrpc.ErrCodeInternal)
	redial(t, client)
	svc := NewCLIClient(&config.Config{}, false)
	defer svc.Close()
	if svc.IsDaemon() {
		t.Error("the command uses a daemon of another build")
	}
	if restarts.Load() != 0 {
		t.Error("the command restarted the daemon")
	}
}
