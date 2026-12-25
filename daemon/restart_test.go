package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/testhome"
)

// runDaemon runs d on a socket of its own, away from the developer's running
// daemon, and returns a connection to it.
func runDaemon(t *testing.T, d *Daemon) (conn *daemonrpc.Conn, ran <-chan error) {
	t.Helper()
	dir, err := os.MkdirTemp("", "m") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	testhome.Use(t, dir)
	for _, key := range []string{"XDG_RUNTIME_DIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	result := make(chan error, 1)
	go func() { result <- d.Run() }()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if c, err := net.Dial("unix", daemonrpc.SocketPath()); err == nil {
			t.Cleanup(func() { _ = c.Close() })
			return daemonrpc.NewConn(c), result
		}
	}
	t.Fatal("the daemon does not listen")
	return nil, nil
}

func stopping(d *Daemon) bool {
	select {
	case <-d.shutdown:
		return true
	default:
		return false
	}
}

// slowMover is a provider whose move goes on until it is released.
type slowMover struct {
	backend.Provider
	started, release chan struct{}
}

func (p *slowMover) MoveEmails(context.Context, []uint32, string, string) error {
	close(p.started)
	<-p.release
	return nil
}

func (p *slowMover) Close() error { return nil }

// A stop closed the connections first. The client then took the move for
// failed, or ran it again, while the daemon was still at it.
func TestStopLetsARunningActionFinish(t *testing.T) {
	d := New(&config.Config{})
	p := &slowMover{started: make(chan struct{}), release: make(chan struct{})}
	d.providers["a"] = p
	conn, ran := runDaemon(t, d)

	params, _ := json.Marshal(daemonrpc.MoveEmailsParams{AccountID: "a", UIDs: []uint32{1}})
	if err := conn.Send(&daemonrpc.Request{ID: 1, Method: daemonrpc.MethodMoveEmails, Params: params}); err != nil {
		t.Fatal(err)
	}
	<-p.started
	d.Shutdown()
	select {
	case <-ran:
		t.Fatal("the daemon stopped during a move")
	case <-time.After(100 * time.Millisecond):
	}
	close(p.release)
	if msg, err := conn.ReceiveMessage(); err != nil || msg.Response == nil || msg.Response.Error != nil {
		t.Fatalf("answer to the move = %+v, %v; want success", msg, err)
	}
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
}

func TestRestartIsRefusedWhileBusy(t *testing.T) {
	orig := workTimeout
	t.Cleanup(func() { workTimeout = orig })

	// Each starts work that goes on until release is closed.
	work := map[string]func(t *testing.T, d *Daemon, started, release chan struct{}){
		"request": func(_ *testing.T, d *Daemon, started, release chan struct{}) {
			run := d.tracked(func(context.Context, *daemonrpc.Conn, json.RawMessage) (any, error) {
				close(started)
				<-release
				return true, nil
			})
			go func() { _, _ = run(context.Background(), nil, nil) }()
		},
		"send": func(t *testing.T, d *Daemon, started, release chan struct{}) {
			stubDelivery(t, func(daemonrpc.SendEmailParams) error {
				close(started)
				<-release
				return nil
			})
			queueEmail(t, d, 0, "")
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go d.processOutbox(ctx)
		},
	}
	for name, start := range work {
		t.Run(name, func(t *testing.T) {
			isolateOutbox(t)
			d := newOutboxDaemon(t)
			d.exeInfo = nil // an update has replaced the binary
			started, release := make(chan struct{}), make(chan struct{})
			start(t, d, started, release)
			<-started

			workTimeout = 50 * time.Millisecond
			_, err := d.handleRestart(context.Background(), nil, nil)
			var answer *daemonrpc.Error
			if !errors.As(err, &answer) || answer.Code != daemonrpc.ErrCodeBusy {
				t.Fatalf("Restart = %v, want it refused as busy", err)
			}
			if stopping(d) {
				t.Fatal("the daemon stops although it refused to restart")
			}

			workTimeout = 10 * time.Second
			close(release)
			_, err = d.handleRestart(context.Background(), nil, nil)
			if runtime.GOOS == "windows" {
				return
			}
			if err != nil || !stopping(d) || !d.restart {
				t.Fatalf("Restart when idle = %v (stopping: %v), want it to restart", err, stopping(d))
			}
		})
	}
}

// With nothing newer on disk the client has to start its own daemon. The
// queued emails must be there for it.
func TestRestartNeedsAnotherBinary(t *testing.T) {
	isolateOutbox(t)
	d := newOutboxDaemon(t)
	id := queueEmail(t, d, 3600, "")
	removeOutboxEntry(id) // it could not be saved

	_, err := d.handleRestart(context.Background(), nil, nil)
	var answer *daemonrpc.Error
	if err == nil || errors.As(err, &answer) {
		t.Fatalf("Restart = %v, want an error other than busy", err)
	}
	if stopping(d) {
		t.Error("the daemon stops although it cannot restart")
	}
	next := newOutboxDaemon(t)
	next.loadOutbox()
	if outboxEntry(next, id) == nil {
		t.Error("the queued email is lost for the next daemon")
	}
}
