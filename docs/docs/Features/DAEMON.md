# Background Daemon

Matcha includes an optional background daemon that keeps email connections alive, syncs mail, and sends desktop notifications — even when the TUI is closed.

## Features

- **Always-On IMAP IDLE**: Maintains persistent connections to detect new mail instantly, in your inbox and in the folder that is open in the TUI.
- **Periodic Sync**: Fetches new emails shortly after starting and then every 5 minutes for all accounts.
- **Desktop Notifications**: Sends notifications when new mail arrives, whether the TUI is closed or open on another screen. When the TUI already shows the folder, it sends them itself.
- **Instant TUI Startup**: When the TUI connects to a running daemon, email data is immediately available.
- **Starts by Itself**: The TUI starts the daemon when it is not running, and works without it (direct mode) only when it cannot.
- **Failed Emails**: An email that could not be sent stays in your [drafts](/Features/DRAFTS). When the TUI is not running, a desktop notification tells you.

## Commands

```bash
matcha daemon start    # Start the daemon in the background
matcha daemon stop     # Stop the running daemon
matcha daemon status   # Show daemon status (PID, version, uptime, accounts, log file)
matcha daemon run      # Run the daemon in the foreground (for systemd/launchd)
```

`start` waits until the daemon answers and `stop` until it is gone. When something goes wrong they say why and exit with a nonzero status.

## How It Works

The daemon runs as a separate background process. It communicates with the TUI over a Unix domain socket using a JSON-based protocol. Both keep the mail lists in `~/.cache/matcha`: what the daemon has synced, the TUI shows from there and does not ask the mail server again.

```
┌─────────────┐     Unix Socket      ┌──────────────────┐
│  TUI Client  │◄──── JSON-RPC ─────►│     Daemon        │
│  (matcha)    │     bidirectional    │  (matcha daemon)  │
└─────────────┘                      └──────────────────┘
```

When you open the TUI:
1. It tries to connect to the daemon socket.
2. If the daemon is running, the TUI subscribes to folder updates and receives real-time push events.
3. If the daemon is not running, the TUI starts it in the background.

The TUI works in direct mode, where it talks to the mail servers itself, when the daemon cannot start, when **Settings → General → Background Daemon** is off, and while your local data is [encrypted](/Features/Encryption).

If the daemon stops while the TUI is open, the TUI goes on in direct mode and starts the daemon again after a few seconds, also after `matcha daemon stop`. To do without the daemon, turn it off in the settings.

## Status

```bash
$ matcha daemon status
Daemon running (PID 12345)
Version: 1.9.0 (4f2c1d7)
Uptime: 2h 15m
Accounts: 2
  - alice@gmail.com
  - bob@outlook.com
Log: /home/alice/.cache/matcha/daemon.log, or the journal if systemd runs the daemon
```

The daemon keeps running when you update Matcha. The next time you open the TUI, it has the daemon switch to the new version, unless the daemon is busy for another TUI. `matcha daemon status` tells you when it still runs another version than the command itself and must be restarted.

## Log

The daemon writes what it does, and what went wrong, to a log:

- Started by the TUI or `matcha daemon start`: `~/.cache/matcha/daemon.log`. When a start finds it larger than 5 MB, the old log is kept as `daemon.log.1`.
- Started by systemd: the journal. Read it with `journalctl --user -u matcha-daemon`, and add `-f` to follow it.
- Started by launchd: the file named under `StandardErrorPath` (see [below](#launchd-macos)).

## Running as a System Service

### systemd (Linux)

Create `~/.config/systemd/user/matcha-daemon.service`:

```ini
[Unit]
Description=Matcha Email Daemon

[Service]
ExecStart=/usr/bin/matcha daemon run
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

```bash
systemctl --user enable matcha-daemon
systemctl --user start matcha-daemon
```

After updating Matcha, run `systemctl --user restart matcha-daemon`.

### launchd (macOS)

Create `~/Library/LaunchAgents/com.matcha.daemon.plist`, with your own home directory in `StandardErrorPath`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>com.matcha.daemon</string>
    <key>ProgramArguments</key>
    <array>
        <string>/usr/local/bin/matcha</string>
        <string>daemon</string>
        <string>run</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <dict>
        <key>SuccessfulExit</key>
        <false/>
    </dict>
    <key>StandardErrorPath</key>
    <string>/Users/alice/.cache/matcha/daemon.log</string>
</dict>
</plist>
```

```bash
launchctl load ~/Library/LaunchAgents/com.matcha.daemon.plist
```

## File Paths

| File | Platform | Purpose |
|------|----------|---------|
| `$XDG_RUNTIME_DIR/matcha/daemon.sock` | Linux | Unix domain socket |
| `$XDG_RUNTIME_DIR/matcha/daemon.pid` | Linux | PID file |
| `~/Library/Caches/matcha/daemon.sock` | macOS | Unix domain socket |
| `~/Library/Caches/matcha/daemon.pid` | macOS | PID file |
| `~/.cache/matcha/daemon.log` | all | Log (see [Log](#log)) |

## I Get No Notifications

1. Run `matcha daemon status`. If the daemon is not running, `matcha daemon start` says why it cannot start. If it runs another version than the command, restart it.
2. Check that the account is listed there. If it is not, restart the daemon.
3. Read the [log](#log). Failed logins and lost connections are written there with the reason.
4. Check that **Settings → General → Disable Notifications** is off.
5. Check that your desktop shows notifications at all: `notify-send test` on Linux, `osascript -e 'display notification "test"'` on macOS. On Linux, Matcha needs the `notify-send` command, which most distributions ship in `libnotify`. On Windows, Matcha shows no notifications.
6. While your local data is [encrypted](/Features/Encryption), the daemon does not run, so there are no notifications while Matcha is closed.

The daemon watches the inbox of each account. Accounts that do not use IMAP are checked every 5 minutes.

## Architecture

```mermaid
flowchart LR
    subgraph TUI["TUI Process (matcha)"]
        T["Bubble Tea UI"]
        DC["daemonclient.Service"]
    end

    subgraph DAE["Daemon Process (matcha daemon)"]
        RPC["RPC Handler"]
        IDLE["IMAP IDLE Watchers"]
        SYNC["Periodic Sync"]
        NOTIFY["Desktop Notifications"]
    end

    subgraph MAIL["Email Providers"]
        IMAP["IMAP Server"]
        JMAP["JMAP Server"]
        POP3["POP3 Server"]
    end

    T <-->|"JSON-RPC over Unix Socket"| DC
    DC <-->|"auto-connect / auto-start"| RPC
    RPC --> IDLE
    RPC --> SYNC
    IDLE -->|"new mail events"| NOTIFY
    IDLE --> IMAP
    SYNC --> IMAP
    SYNC --> JMAP
    SYNC --> POP3
    NOTIFY -->|"unless a TUI shows the folder"| OS[OS Notification Service]
```

The daemon is split across three packages:

- **`daemonrpc/`** — Shared protocol definitions (request/response types, event types, transport layer). Used by both daemon and client.
- **`daemon/`** — The daemon process itself: lifecycle management, RPC handlers, IDLE watchers, periodic sync, PID file management, signal handling.
- **`daemonclient/`** — Client library with a `Service` interface that abstracts daemon mode vs direct mode. The TUI uses this interface transparently.
