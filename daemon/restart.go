package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	udsrpc "github.com/floatpane/go-uds-jsonrpc"
	"github.com/floatpane/matcha/daemonrpc"
)

// workTimeout bounds how long a stop or restart waits for running work. It
// is a variable so tests can shorten it.
var workTimeout = 10 * time.Second

// answerTime is how long the server may take to write an answer after the
// handler has returned.
const answerTime = 100 * time.Millisecond

// startArgs are this process's arguments, before main removes the global
// flags from them.
var startArgs = os.Args

// startedFrom returns the file this process was started from. Call it early:
// an update puts another file in its place.
func startedFrom() (path string, info os.FileInfo) {
	path, _ = exec.LookPath(os.Args[0])
	info, _ = os.Stat(path)
	return path, info
}

// tracked makes a stop of the daemon wait for fn and its answer. A client
// that loses the connection before the answer runs the action again.
func (d *Daemon) tracked(fn udsrpc.HandlerFunc) udsrpc.HandlerFunc {
	return func(ctx context.Context, conn *daemonrpc.Conn, params json.RawMessage) (any, error) {
		d.work.RLock()
		defer time.AfterFunc(answerTime, d.work.RUnlock)
		return fn(ctx, conn, params)
	}
}

// finishWork waits until no request and no send is running and keeps new ones
// from starting. It reports false when that takes too long.
func (d *Daemon) finishWork() bool {
	for deadline := time.Now().Add(workTimeout); !d.work.TryLock(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

// handleRestart makes the daemon go on as the binary that is on disk now, for
// a client that found it to be of another build. It refuses while it is busy.
func (d *Daemon) handleRestart(_ context.Context, _ *daemonrpc.Conn, _ json.RawMessage) (any, error) {
	if !d.finishWork() {
		return nil, &daemonrpc.Error{Code: daemonrpc.ErrCodeBusy, Message: "the daemon is busy"}
	}
	d.work.Unlock()

	// The next process reads the queued emails from disk, where one is
	// missing if it could not be saved when it was queued.
	d.outboxMu.Lock()
	defer d.outboxMu.Unlock()
	for _, entry := range d.outbox {
		if err := saveOutboxEntry(entry); err != nil {
			return nil, &daemonrpc.Error{Code: daemonrpc.ErrCodeBusy, Message: "could not save a queued email: " + err.Error()}
		}
	}

	if runtime.GOOS == "windows" {
		return nil, fmt.Errorf("a process cannot be replaced on Windows")
	}
	now, err := os.Stat(d.exe)
	if err != nil {
		return nil, err
	}
	if os.SameFile(d.exeInfo, now) && d.exeInfo.ModTime().Equal(now.ModTime()) {
		return nil, fmt.Errorf("%s has not changed", d.exe)
	}
	d.shutdownOnce.Do(func() {
		d.restart = true
		close(d.shutdown)
	})
	return true, nil
}

// Restart replaces this process with the binary on disk if a client asked for
// that. Call it once Run has returned. The PID stays the same, so a service
// manager does not notice.
func (d *Daemon) Restart() error {
	if !d.restart {
		return nil
	}
	log.Printf("daemon: restarting as %s", d.exe)
	return syscall.Exec(d.exe, startArgs, os.Environ())
}
