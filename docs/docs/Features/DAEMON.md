# Background Daemon

The daemon is a part of Matcha that keeps running in the background. It stays connected to your mail servers, fetches new mail and tells you about it, even when Matcha itself is closed.

You don't have to do anything for this. Matcha starts the daemon when it needs it. If you'd rather not have it, turn off Settings → General → Background Daemon, and Matcha talks to the mail servers on its own.

## What it does

On IMAP accounts, the daemon notices new mail in your inbox right away, and also in the folder you have open. Apart from that, it checks all accounts shortly after it starts and then every 5 minutes.

When mail arrives, you get a desktop notification. If you're looking at that folder in Matcha at the time, Matcha sends the notification itself. The daemon also tells you if an email couldn't be sent while Matcha was closed. That email is still in your [drafts](/Features/DRAFTS).

Because the daemon has already fetched your mail, it's there as soon as you open Matcha.

## Commands

```bash
matcha daemon start     # start it in the background
matcha daemon stop      # stop it
matcha daemon status    # show whether it's running, and since when
matcha daemon run       # run it in the foreground, for systemd or launchd
```

`start` waits until the daemon is up, and `stop` until it's gone. If something goes wrong, they tell you why and exit with a status other than `0`.

If you stop the daemon while Matcha is open, Matcha starts it again after a few seconds. Turn it off in Settings if you want it to stay off.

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

The daemon keeps running when you update Matcha, so for a while it can be older than the rest. The next time you open Matcha, it switches the daemon to the new version, unless another Matcha window is keeping it busy. `status` tells you if the versions differ and the daemon has to be restarted.

## Log

If the daemon was started by Matcha or with `matcha daemon start`, its log is in `~/.cache/matcha/daemon.log`. Once that's larger than 5 MB, the next start renames it to `daemon.log.1` and begins a new one.

If systemd runs the daemon, the log is in the journal. Add `-f` to follow it:

```bash
journalctl --user -u matcha-daemon
```

With launchd, it's in the file you set as `StandardErrorPath` (see [below](#launchd-macos)).

## Running as a System Service

Matcha only starts the daemon when you open it. If you want notifications from the moment you log in, let your system start it.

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

If Matcha isn't in `/usr/bin`, change the path. `which matcha` tells you where it is. Then turn the service on:

```bash
systemctl --user enable matcha-daemon
systemctl --user start matcha-daemon
```

After you update Matcha, restart it with `systemctl --user restart matcha-daemon`.

### launchd (macOS)

Create `~/Library/LaunchAgents/com.matcha.daemon.plist`. Use your own home directory in `StandardErrorPath`, and check the path to Matcha with `which matcha`:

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

Then load it:

```bash
launchctl load ~/Library/LaunchAgents/com.matcha.daemon.plist
```

## I Get No Notifications

Start with `matcha daemon status`. If the daemon isn't running, `matcha daemon start` tells you why it can't. If it's an older version than the command, or your account isn't in the list, restart it.

If that looks fine, read the [log](#log). Failed logins and lost connections are in there, along with the reason.

Then make sure that Settings → General → Disable Notifications is off, and that your desktop shows notifications at all. On Linux you can test that with `notify-send test`. Matcha needs this command, and most distributions have it in a package called `libnotify`. On macOS, use `osascript -e 'display notification "test"'`. On Windows, Matcha doesn't have notifications.

The daemon only watches your inbox, not your other folders. Accounts that don't use IMAP are checked every 5 minutes, so their notifications can be a little late. And while your data is [encrypted](/Features/Encryption), the daemon doesn't run, so there are no notifications when Matcha is closed.

## File Paths

On Linux, the daemon puts its socket and PID file in `$XDG_RUNTIME_DIR/matcha/`, as `daemon.sock` and `daemon.pid`. On macOS they're in `~/Library/Caches/matcha/`. The log is in `~/.cache/matcha/daemon.log` on both.

## Architecture

This part is for people who work on Matcha.

The interface and the daemon are two processes. They talk to each other in JSON-RPC over a Unix domain socket and share the mail lists in `~/.cache/matcha`, so what the daemon has fetched doesn't have to be fetched again. When the interface starts, it connects to the socket, or starts the daemon if nobody answers. It then subscribes to the folder that's open and hears about changes as they happen.

If the daemon can't start, is turned off, or can't read the data because it's encrypted, the interface works without it. We call that direct mode. If the daemon goes away while Matcha is open, Matcha switches to direct mode until it's back.

The code is in three packages. `daemonrpc/` defines the messages and how they're sent. `daemon/` is the daemon itself. `daemonclient/` is what the interface uses to reach it, and its `Service` interface hides whether there's a daemon or not.
