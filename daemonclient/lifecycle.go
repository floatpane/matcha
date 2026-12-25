package daemonclient

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/floatpane/matcha/daemon"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/logging"
)

// logFileName is the log of a daemon started by StartDaemon. A service
// manager that runs `matcha daemon run` itself keeps the output instead.
const logFileName = "daemon.log"

// startTimeout bounds how long StartDaemon waits for an answer. Loading the
// accounts can take long: a slow pass_cmd, or a keyring that waits for the
// user to unlock it.
const startTimeout = time.Minute

// stopTimeout bounds how long StopDaemon waits. The daemon gives its IDLE
// connections alone 5 s to end.
const stopTimeout = 30 * time.Second

// restartTimeout bounds how long replaceDaemon waits for a daemon that
// restarts itself.
const restartTimeout = 20 * time.Second

// LogPath returns the log file of a daemon started by StartDaemon.
func LogPath() string {
	return logging.FilePath(logFileName)
}

// StartDaemon starts the daemon in the background and returns a connection to
// it once it answers. If it does not come up, the error says what it logged
// last.
func StartDaemon() (*Client, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(exe, "daemon", "run") //nolint:noctx
	out := logging.OpenFile(logFileName)
	if out != nil {
		defer out.Close() //nolint:errcheck
		log.New(out, "", log.LstdFlags).Println("daemon: starting")
		cmd.Stdout = out
		cmd.Stderr = out
	}
	cmd.SysProcAttr = DaemonProcAttr()
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	failed := func(why string) error {
		if out == nil {
			return errors.New(why)
		}
		return fmt.Errorf("%s; its log, %s, ends with:\n%s", why, LogPath(), lastLogLine())
	}
	timeout := time.After(startTimeout)
	for {
		select {
		case <-exited:
			// It gives way to a daemon that someone else started meanwhile.
			if client, err := dialDaemonFunc(); err == nil {
				return client, nil
			}
			return nil, failed(cmd.ProcessState.String())
		case <-timeout:
			// Left alone, it could still come up next to an app that has
			// gone on without it.
			_ = cmd.Process.Kill()
			return nil, failed(fmt.Sprintf("no answer within %v", startTimeout))
		case <-time.After(100 * time.Millisecond):
			if client, err := dialDaemonFunc(); err == nil {
				return client, nil
			}
		}
	}
}

func lastLogLine() string {
	data, _ := os.ReadFile(LogPath())
	text := strings.TrimSpace(string(data))
	return text[strings.LastIndex(text, "\n")+1:]
}

// StopDaemon stops the running daemon and waits until it is gone, so that
// another one can start. It returns the daemon's PID, 0 if none was running.
func StopDaemon() (pid int, err error) {
	pid, running := daemon.IsRunning(daemonrpc.PIDPath())
	if !running {
		return 0, nil
	}
	if err := requestStop(pid); err != nil {
		return pid, err
	}
	for deadline := time.Now().Add(stopTimeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if now, running := daemon.IsRunning(daemonrpc.PIDPath()); !running || now != pid {
			return pid, nil
		}
	}
	return pid, fmt.Errorf("it is still shutting down after %v (PID %d)", stopTimeout, pid)
}

// requestStop asks over the socket, which works on every system. A daemon
// from an older version does not know the request and one that hangs does not
// answer it: they get a signal, which Windows cannot send.
func requestStop(pid int) error {
	if client, err := Dial(); err == nil {
		defer client.Close() //nolint:errcheck
		if client.Shutdown() == nil {
			return nil
		}
		// The PID file of an old daemon may be out of date.
		if status, err := client.Status(); err == nil {
			pid = status.PID
		}
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Signal(os.Interrupt)
}

// replaced is set once this process has tried to replace the daemon. It tries
// once: two versions of the app would replace each other's daemon forever.
var replaced atomic.Bool

// replaceDaemon makes room for a daemon of this build: the one behind client
// is of another and would run every action with the bugs of that build. It
// returns a connection to the daemon to use, which is the same one if it
// cannot be replaced, or nil if none is running now.
func replaceDaemon(client *Client, undoDelay time.Duration) *Client {
	if replaced.Swap(true) {
		return client
	}
	log.Printf("service: replacing the daemon of version %s with %s", cmp.Or(client.build, "unknown"), daemonrpc.Build)

	if client.build == "" {
		// An older daemon keeps a queued email in memory only: leave it the
		// time to send what an app queued just before it quit.
		time.Sleep(undoDelay + 5*time.Second)
	} else {
		err := client.Restart()
		if err == nil {
			client.Close() //nolint:errcheck,gosec
			return awaitRestart()
		}
		var answer *daemonrpc.Error
		if errors.As(err, &answer) && answer.Code == daemonrpc.ErrCodeBusy {
			log.Printf("service: using the daemon as it is: %v", err)
			return client
		}
		log.Printf("service: the daemon cannot restart itself: %v", err)
	}

	client.Close() //nolint:errcheck,gosec
	if _, err := StopDaemon(); err != nil {
		log.Printf("service: using the daemon as it is, stopping it failed: %v", err)
		client, _ = dialDaemonFunc()
		return client
	}
	return nil
}

// awaitRestart connects to a daemon that restarts itself. Until then its old
// process may still answer, so another build is accepted only in the end.
func awaitRestart() *Client {
	for deadline := time.Now().Add(restartTimeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		client, err := dialDaemonFunc()
		if err != nil {
			continue
		}
		if client.build == daemonrpc.Build {
			return client
		}
		client.Close() //nolint:errcheck,gosec
	}
	client, err := dialDaemonFunc()
	if err != nil {
		return nil
	}
	log.Printf("service: using the daemon as it is, after a restart it is of version %s", client.build)
	return client
}
