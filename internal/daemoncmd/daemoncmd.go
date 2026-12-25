package daemoncmd

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/floatpane/matcha/config"
	matchaDaemon "github.com/floatpane/matcha/daemon"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/daemonrpc"
)

// Run implements the CLI entrypoint for `matcha daemon <start|stop|status|run>`.
func Run(args []string) {
	if len(args) == 0 {
		log.Println("Usage: matcha daemon <start|stop|status|run>")
		log.Println()
		log.Println("Commands:")
		log.Println("  start   Start the daemon in the background")
		log.Println("  stop    Stop the running daemon")
		log.Println("  status  Show daemon status")
		log.Println("  run     Run the daemon in the foreground")
		os.Exit(1)
	}

	switch args[0] {
	case "start":
		runStart()
	case "stop":
		runStop()
	case "status":
		runStatus()
	case "run":
		runRun()
	default:
		log.Fatalf("unknown daemon command: %q", args[0]) //nolint:gosec // quoted, and from the command line
	}
}

func runStart() {
	pidPath := daemonrpc.PIDPath()
	if pid, running := matchaDaemon.IsRunning(pidPath); running {
		log.Printf("Daemon already running (PID %d)\n", pid)
		return
	}

	client, err := daemonclient.StartDaemon()
	if err != nil {
		log.Fatalf("the daemon did not start: %v", err)
	}
	client.Close() //nolint:errcheck,gosec

	pid, _ := matchaDaemon.IsRunning(pidPath)
	log.Printf("Daemon started (PID %d)\n", pid)
}

func runStop() {
	pid, err := daemonclient.StopDaemon()
	if err != nil {
		log.Fatalf("failed to stop daemon: %v", err)
	}
	if pid == 0 {
		log.Println("Daemon is not running")
		return
	}
	log.Printf("Daemon stopped (PID %d)\n", pid)
}

func runStatus() {
	client, err := daemonclient.Dial()
	if err != nil {
		pidPath := daemonrpc.PIDPath()
		if pid, running := matchaDaemon.IsRunning(pidPath); running {
			log.Printf("Daemon running (PID %d) but not responding\n", pid)
		} else {
			log.Println("Daemon is not running")
		}
		printLogPath()
		return
	}
	status, err := client.Status()
	client.Close() //nolint:errcheck,gosec
	if err != nil {
		log.Fatalf("failed to get status: %v", err)
	}

	log.Printf("Daemon running (PID %d)\n", status.PID)
	log.Printf("Version: %s\n", cmp.Or(status.Build, "unknown"))
	if status.Build != daemonrpc.Build {
		log.Printf("The daemon must be restarted to run this version, %s: matcha daemon stop, then matcha daemon start\n", daemonrpc.Build)
	}
	log.Printf("Uptime: %s\n", FormatUptime(status.Uptime))
	log.Printf("Accounts: %d\n", len(status.Accounts))
	for _, acct := range status.Accounts {
		log.Printf("  - %s\n", acct)
	}
	printLogPath()
}

func printLogPath() {
	log.Printf("Log: %s, or the journal if systemd runs the daemon\n", daemonclient.LogPath())
}

func runRun() {
	// This and locked data are no failures, or systemd would start the daemon
	// again and again.
	if pid, running := matchaDaemon.IsRunning(daemonrpc.PIDPath()); running {
		log.Printf("daemon: already running (PID %d)\n", pid)
		return
	}
	cfg, err := config.LoadConfig()
	if errors.Is(err, config.ErrLocked) {
		log.Println("daemon: not running, as it cannot read the encrypted local data; matcha works without it")
		return
	}
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	d := matchaDaemon.New(cfg)
	if err := d.Run(); err != nil {
		log.Fatalf("daemon error: %v", err)
	}
	if err := d.Restart(); err != nil {
		log.Fatalf("daemon: could not restart: %v", err)
	}
}

// FormatUptime returns a human-readable representation of daemon uptime.
func FormatUptime(seconds int64) string {
	d := seconds
	if d < 60 {
		return fmt.Sprintf("%ds", d)
	}
	if d < 3600 {
		return fmt.Sprintf("%dm %ds", d/60, d%60)
	}
	return fmt.Sprintf("%dh %dm", d/3600, (d%3600)/60)
}
