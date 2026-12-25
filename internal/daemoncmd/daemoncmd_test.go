package daemoncmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	udsrpc "github.com/floatpane/go-uds-jsonrpc"
	"github.com/floatpane/matcha/config"
	matchaDaemon "github.com/floatpane/matcha/daemon"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/zalando/go-keyring"
)

// What `matcha daemon run` does when the test binary runs it.
const (
	envDelay = "MATCHA_TEST_DELAY" // how long it takes to load the settings
	envOld   = "MATCHA_TEST_OLD"   // it is a daemon without the Shutdown request
)

// TestMain makes the test binary act as matcha when it is started with a
// daemon command, which is how the tests and StartDaemon run one.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "daemon" {
		keyring.MockInit()
		build, _ := os.ReadFile(buildFile())
		daemonrpc.Build = string(build)
		if os.Args[2] == "run" {
			delay, _ := time.ParseDuration(os.Getenv(envDelay))
			time.Sleep(delay)
			if os.Getenv(envOld) != "" {
				runOldDaemon()
				os.Exit(0)
			}
		}
		Run(os.Args[2:])
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "app" {
		build, _ := os.ReadFile(buildFile())
		daemonrpc.Build = string(build)
		if !daemonclient.NewCLIClient(&config.Config{UndoDelaySeconds: 1}, true).IsDaemon() {
			os.Exit(1)
		}
		os.Exit(0)
	}
	testhome.Main(m)
}

// buildFile holds the version that matcha is of when it starts.
func buildFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "build")
}

func install(t *testing.T, build string) {
	t.Helper()
	if err := os.WriteFile(buildFile(), []byte(build), 0o600); err != nil {
		t.Fatal(err)
	}
}

// runOldDaemon is a daemon from before the Shutdown request and the version.
func runOldDaemon() {
	ctx, stop := context.WithCancel(context.Background())
	defer udsrpc.HandleSignals(stop, nil)()
	_ = daemonrpc.EnsureRuntimeDir()
	release, err := matchaDaemon.LockPID(daemonrpc.PIDPath())
	if err != nil {
		panic(err)
	}
	defer release()
	l, err := net.Listen("unix", daemonrpc.SocketPath())
	if err != nil {
		panic(err)
	}
	server := udsrpc.NewServer()
	server.Handle(daemonrpc.MethodPing, func(context.Context, *udsrpc.Conn, json.RawMessage) (any, error) {
		return daemonrpc.PingResult{Pong: true}, nil
	})
	server.Handle(daemonrpc.MethodGetStatus, func(context.Context, *udsrpc.Conn, json.RawMessage) (any, error) {
		return daemonrpc.StatusResult{Running: true, PID: os.Getpid()}, nil
	})
	_ = server.Serve(ctx, l)
}

// newHome gives the test its own home and runtime directory, away from the
// developer's running daemon, and stops the daemon it leaves behind. The path
// is short because it holds a socket.
func newHome(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("", "m")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	testhome.Use(t, dir)
	for _, key := range []string{"XDG_RUNTIME_DIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	install(t, "1.0")
	t.Setenv("GORACE", "atexit_sleep_ms=0") // or each command takes 1 s with -race
	t.Cleanup(func() { matcha(t, "stop") })
}

// writeConfig writes a file in the config directory.
func writeConfig(t *testing.T, name, content string) {
	t.Helper()
	dir, err := config.GetConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// matcha runs `matcha daemon args` and returns its output and whether it
// succeeded.
func matcha(t *testing.T, args ...string) (output string, ok bool) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(exe, append([]string{"daemon"}, args...)...).CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return string(out), err == nil
}

func mustRun(t *testing.T, want string, args ...string) string {
	t.Helper()
	out, ok := matcha(t, args...)
	if !ok || !strings.Contains(out, want) {
		t.Fatalf("daemon %v succeeded: %v, want it to and to say %q; it said:\n%s", args, ok, want, out)
	}
	return out
}

// A daemon that dies at once used to be reported as started, and its reason
// went to /dev/null.
func TestStartSaysWhyTheDaemonDied(t *testing.T) {
	for name, tc := range map[string]struct{ config, reason string }{
		"no config":     {"", "failed to load config"},
		"broken config": {`{"accounts": [`, "could not parse config file"},
	} {
		t.Run(name, func(t *testing.T) {
			newHome(t)
			if tc.config != "" {
				writeConfig(t, "config.json", tc.config)
			}
			out, ok := matcha(t, "start")
			if ok {
				t.Error("daemon start succeeded without a daemon")
			}
			for _, want := range []string{"did not start", tc.reason, daemonclient.LogPath()} {
				if !strings.Contains(out, want) {
					t.Errorf("daemon start does not say %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestStartWritesAPrivateLog(t *testing.T) {
	newHome(t)
	writeConfig(t, "config.json", `{"accounts":[]}`)
	mustRun(t, "Daemon started", "start")

	data, err := os.ReadFile(daemonclient.LogPath())
	if err != nil || !strings.Contains(string(data), "daemon: listening") {
		t.Fatalf("daemon log = %q, %v; want the daemon's output", data, err)
	}
	info, err := os.Stat(daemonclient.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("daemon log mode = %v, want 0600", info.Mode().Perm())
	}
	if out := mustRun(t, "Daemon running", "status"); !strings.Contains(out, daemonclient.LogPath()) {
		t.Errorf("daemon status does not name the log:\n%s", out)
	}
}

// TestStopThenStart: a daemon whose mail server does not answer takes 5 s to
// stop. A start right after the stop found it "already running", and once it
// was gone no daemon ran.
func TestStopThenStart(t *testing.T) {
	newHome(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	connected := make(chan net.Conn, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			connected <- c // never answered
		}
	}()
	writeConfig(t, "config.json", fmt.Sprintf(`{"accounts":[{"id":"a","email":"a@example.com","service_provider":"custom","imap_server":"127.0.0.1","imap_port":%d}]}`,
		l.Addr().(*net.TCPAddr).Port))

	mustRun(t, "Daemon started", "start")
	first, _ := matchaDaemon.IsRunning(daemonrpc.PIDPath())
	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not connect to the mail server")
	}
	mustRun(t, "Daemon stopped", "stop")
	writeConfig(t, "config.json", `{"accounts":[]}`)
	mustRun(t, "Daemon started", "start")
	if pid, running := matchaDaemon.IsRunning(daemonrpc.PIDPath()); !running || pid == first {
		t.Fatalf("PID %d running: %v; want a new daemon after PID %d", pid, running, first)
	}
}

func TestStopOlderDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot send the signal older daemons need")
	}
	newHome(t)
	t.Setenv(envOld, "1")
	mustRun(t, "Daemon started", "start")
	mustRun(t, "Version: unknown", "status")
	mustRun(t, "Daemon stopped", "stop")
	mustRun(t, "Daemon is not running", "status")
}

func TestStatusReportsAnotherVersion(t *testing.T) {
	newHome(t)
	writeConfig(t, "config.json", `{"accounts":[]}`)
	mustRun(t, "Daemon started", "start")
	if out := mustRun(t, "Version: 1.0", "status"); strings.Contains(out, "restarted") {
		t.Errorf("the same version is reported as another one:\n%s", out)
	}
	install(t, "1.1")
	mustRun(t, "must be restarted to run this version, 1.1", "status")
}

// Any other exit code makes systemd start the daemon again every few seconds.
func TestRunWithEncryptedDataSucceeds(t *testing.T) {
	newHome(t)
	writeConfig(t, "config.json", `{"accounts":[]}`)
	writeConfig(t, "secure.meta", "{}") // this is what tells that encryption is on

	mustRun(t, "encrypted", "run")
	if out, ok := matcha(t, "start"); ok || !strings.Contains(out, "encrypted") {
		t.Errorf("daemon start succeeded: %v, want a failure that names the encryption:\n%s", ok, out)
	}
}

// TestServiceWaitsForASlowDaemon: the app gave up on the daemon it started
// after 2 s and worked without it; then both held connections and notified.
func TestServiceWaitsForASlowDaemon(t *testing.T) {
	newHome(t)
	writeConfig(t, "config.json", `{"accounts":[]}`)
	t.Setenv(envDelay, "3s")
	svc := daemonclient.NewCLIClient(&config.Config{}, true)
	defer svc.Close()
	if !svc.IsDaemon() {
		t.Fatal("the service works without the daemon it started")
	}
}

// TestAppReplacesAnOutdatedDaemon: after an update the app went on with the
// daemon of the old version, which ran every action with its bugs.
func TestAppReplacesAnOutdatedDaemon(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inPlace := runtime.GOOS != "windows"
	for name, tc := range map[string]struct {
		older     bool // the daemon does not know Restart
		updated   bool // its binary was replaced
		samePID   bool
		skipOnWin bool
	}{
		"updated binary":       {updated: true, samePID: inPlace},
		"binary of its own":    {},
		"daemon without a way": {older: true, updated: true, skipOnWin: true},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.skipOnWin && runtime.GOOS == "windows" {
				t.Skip("Windows cannot send the signal older daemons need")
			}
			newHome(t)
			writeConfig(t, "config.json", `{"accounts":[]}`)
			if tc.older {
				t.Setenv(envOld, "1")
			}
			mustRun(t, "Daemon started", "start")
			before, _ := matchaDaemon.IsRunning(daemonrpc.PIDPath())
			t.Setenv(envOld, "")

			install(t, "1.1")
			if tc.updated && inPlace {
				if err := os.Chtimes(exe, time.Time{}, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if out, err := exec.Command(exe, "app").CombinedOutput(); err != nil {
				t.Fatalf("the app has no daemon: %v\n%s", err, out)
			}
			mustRun(t, "Version: 1.1", "status")
			after, _ := matchaDaemon.IsRunning(daemonrpc.PIDPath())
			if (after == before) != tc.samePID {
				t.Errorf("PID %d became %d, want the same: %v", before, after, tc.samePID)
			}
		})
	}
}
