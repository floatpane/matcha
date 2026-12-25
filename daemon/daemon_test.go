package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	_ "github.com/floatpane/matcha/backend/imap" // register imap backend for provider tests
	_ "github.com/floatpane/matcha/backend/maildir"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/httpclient"
	"github.com/floatpane/matcha/internal/testhome"
)

func TestPIDFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.pid")

	release, err := LockPID(path)
	if err != nil {
		t.Fatal(err)
	}

	pid, err := ReadPID(path)
	if err != nil {
		t.Fatal(err)
	}
	if pid != os.Getpid() {
		t.Errorf("pid = %d, want %d", pid, os.Getpid())
	}

	gotPID, running := IsRunning(path)
	if !running {
		t.Error("expected running=true while the lock is held")
	}
	if gotPID != os.Getpid() {
		t.Errorf("pid = %d, want %d", gotPID, os.Getpid())
	}
	if _, err := LockPID(path); err == nil {
		t.Error("a second daemon could take the PID file")
	}

	release()
	if _, running = IsRunning(path); running {
		t.Error("expected running=false after release")
	}
}

func TestPIDFile_InvalidContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.pid")

	os.WriteFile(path, []byte("notanumber"), 0644)
	_, err := ReadPID(path)
	if err == nil {
		t.Error("expected error for invalid PID content")
	}
}

func TestPIDFile_DeadProcess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dead.pid")

	os.WriteFile(path, []byte("99999999"), 0644)
	_, running := IsRunning(path)
	if running {
		t.Error("expected running=false for dead PID")
	}
}

// serveDaemon starts d's RPC server on a temporary unix socket and returns a
// connected client. The server and connection are torn down via t.Cleanup.
func serveDaemon(t *testing.T, d *Daemon) *daemonrpc.Conn {
	t.Helper()
	// Not t.TempDir: with the test's name in it, the path can exceed the
	// length limit of socket paths.
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = d.server.Serve(ctx, clientListener{l}) }()
	t.Cleanup(func() {
		cancel()
		_ = l.Close()
	})

	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn := daemonrpc.NewConn(c)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// roundTrip sends a request and returns the decoded response message.
func roundTrip(t *testing.T, conn *daemonrpc.Conn, req *daemonrpc.Request) daemonrpc.Message {
	t.Helper()
	if err := conn.Send(req); err != nil {
		t.Fatal(err)
	}
	msg, err := conn.ReceiveMessage()
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestDaemon_PingHandler(t *testing.T) {
	d := New(&config.Config{})
	res, err := d.handlePing(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("handlePing: %v", err)
	}
	if !res.(daemonrpc.PingResult).Pong {
		t.Error("expected pong=true")
	}
}

func TestDaemon_StatusHandler(t *testing.T) {
	d := New(&config.Config{})
	d.startTime = time.Now().Add(-2 * time.Minute)

	res, err := d.handleGetStatus(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("handleGetStatus: %v", err)
	}
	result := res.(daemonrpc.StatusResult)

	if !result.Running {
		t.Error("expected running=true")
	}
	if result.Uptime < 120 {
		t.Errorf("uptime = %d, want >= 120", result.Uptime)
	}
}

func TestDaemon_ShutdownRequest(t *testing.T) {
	d := New(&config.Config{})
	conn := serveDaemon(t, d)

	msg := roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: daemonrpc.MethodShutdown})
	if msg.Response == nil || msg.Response.Error != nil {
		t.Fatalf("Shutdown = %+v, want success", msg)
	}
	select {
	case <-d.shutdown:
	default:
		t.Fatal("the daemon keeps running")
	}
}

// A request and a signal may come at once: closing the channel twice would
// crash the daemon.
func TestDaemon_ConcurrentShutdown(t *testing.T) {
	for range 10000 {
		d := &Daemon{shutdown: make(chan struct{})}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				<-start
				d.Shutdown()
			})
		}
		close(start)
		wg.Wait()
	}
}

func TestDaemon_UnknownMethod(t *testing.T) {
	d := New(&config.Config{})
	conn := serveDaemon(t, d)

	msg := roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: "DoesNotExist"})
	if msg.Response == nil || msg.Response.Error == nil {
		t.Fatal("expected error for unknown method")
	}
	if msg.Response.Error.Code != daemonrpc.ErrCodeNotFound {
		t.Errorf("code = %d, want %d", msg.Response.Error.Code, daemonrpc.ErrCodeNotFound)
	}
}

func TestDaemon_Subscribe(t *testing.T) {
	d := New(&config.Config{})
	conn := serveDaemon(t, d)

	params, _ := json.Marshal(daemonrpc.SubscribeParams{
		AccountID: "acc1",
		Folder:    "INBOX",
	})

	msg := roundTrip(t, conn, &daemonrpc.Request{
		ID:     1,
		Method: daemonrpc.MethodSubscribe,
		Params: params,
	})
	if msg.Response.Error != nil {
		t.Errorf("unexpected error: %v", msg.Response.Error)
	}

	// The response is sent after the handler records the subscription, so it
	// is visible by the time we read the reply.
	d.subMu.RLock()
	defer d.subMu.RUnlock()
	found := false
	for _, subs := range d.subscriptions {
		if _, ok := subs["acc1:INBOX"]; ok {
			found = true
		}
	}
	if !found {
		t.Error("expected subscription for acc1:INBOX")
	}
}

func TestDaemon_BroadcastEvent(t *testing.T) {
	d := New(&config.Config{})
	conn := serveDaemon(t, d)

	// Ping round-trip ensures the client is registered with the server before
	// we broadcast.
	roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: daemonrpc.MethodPing})

	d.broadcastEvent(daemonrpc.EventNewMail, daemonrpc.NewMailEvent{
		AccountID: "acc1",
		Folder:    "INBOX",
	})

	msg, err := conn.ReceiveMessage()
	if err != nil {
		t.Fatal(err)
	}
	if msg.Event == nil {
		t.Fatal("expected Event")
	}
	if msg.Event.Type != daemonrpc.EventNewMail {
		t.Errorf("type = %q, want NewMail", msg.Event.Type)
	}
}

// TestDaemon_GetProviderCreatesOnDemand covers the "no provider for account"
// regression (#1674): an account present in the config but missing from the
// provider map must get a provider built on demand instead of failing every
// delete/archive for the rest of the daemon's lifetime.
func TestDaemon_GetProviderCreatesOnDemand(t *testing.T) {
	d := New(&config.Config{
		Accounts: []config.Account{{
			ID:              "acc1",
			Email:           "user@example.com",
			ServiceProvider: "gmail",
			Protocol:        "imap",
		}},
	})

	// Simulates a provider that failed to build when Run() called initProviders.
	if len(d.providers) != 0 {
		t.Fatalf("expected empty provider map, got %d", len(d.providers))
	}

	p, err := d.getProvider("acc1")
	if err != nil {
		t.Fatalf("getProvider: %v", err)
	}
	if p == nil {
		t.Fatal("expected a provider")
	}

	// Second call must reuse the cached provider.
	p2, err := d.getProvider("acc1")
	if err != nil {
		t.Fatalf("getProvider (cached): %v", err)
	}
	if p2 != p {
		t.Error("expected the cached provider to be reused")
	}
}

// The daemon never has the password, so once encryption is on it cannot read
// the config or caches: it used to fail with JSON parse errors and keep going.
func TestDaemon_StopsWhenDataIsEncrypted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := config.EnableSecureMode("correct horse battery", nil); err != nil {
		t.Fatal(err)
	}
	// The vault is process-wide: leave no encryption behind for later tests.
	t.Cleanup(func() { _ = config.DisableSecureMode(nil) })
	config.ClearSessionKey()

	d := New(&config.Config{})
	if err := d.ReloadConfig(); !errors.Is(err, config.ErrLocked) {
		t.Fatalf("ReloadConfig: err = %v, want ErrLocked", err)
	}
	select {
	case <-d.shutdown:
	default:
		t.Fatal("daemon kept running after a reload found the data encrypted")
	}

	d = New(&config.Config{})
	d.syncAllAccounts(context.Background())
	select {
	case <-d.shutdown:
	default:
		t.Fatal("daemon kept syncing with data it cannot decrypt")
	}
}

// The daemon outlives the app, so an account added after it started must be
// found when a queued email from it is sent, not rejected with "no account".
func TestDaemon_GetAccountReloadsConfigWhenUnknown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	a := config.Account{ID: "a", Email: "a@example.com", ServiceProvider: "gmail", Protocol: "imap"}
	b := config.Account{ID: "b", Email: "b@example.com", ServiceProvider: "gmail", Protocol: "imap"}
	d := New(&config.Config{Accounts: []config.Account{a}})
	d.idleWatcher = &fakeIdle{}

	if err := config.SaveConfig(&config.Config{Accounts: []config.Account{a, b}}); err != nil {
		t.Fatal(err)
	}

	got := d.getAccount("b")
	if got == nil || got.Email != b.Email {
		t.Fatalf("getAccount(b) = %+v, want the account added on disk", got)
	}
	if d.getAccount("missing") != nil {
		t.Error("getAccount(missing) should be nil")
	}
}

// fakeIdle records the accounts it was last told to watch.
type fakeIdle struct {
	watched []string
	folder  string
	folders chan map[string]string // gets the folders of every WatchFolders
}

func (f *fakeIdle) WatchAll(accounts []config.Account, folder string) {
	f.watched = nil
	for _, a := range accounts {
		f.watched = append(f.watched, a.ID)
	}
	f.folder = folder
}

func (f *fakeIdle) WatchFolders(_ []config.Account, folders map[string]string) {
	if f.folders != nil {
		f.folders <- folders
	}
}

func (f *fakeIdle) StopAllAndWaitTimeout(time.Duration) error { return nil }

// TestDaemon_WatchesOpenFolders: new mail in a folder that an app shows used to
// appear only with the next periodic sync, unless the folder was INBOX.
func TestDaemon_WatchesOpenFolders(t *testing.T) {
	previous := openFolderDelay
	openFolderDelay = 20 * time.Millisecond
	t.Cleanup(func() { openFolderDelay = previous })
	d := New(&config.Config{Accounts: []config.Account{{ID: "a"}, {ID: "b"}}})
	idle := &fakeIdle{folders: make(chan map[string]string, 8)}
	d.openWatcher = idle
	conn := serveDaemon(t, d)
	call := func(method, account, folder string) {
		t.Helper()
		params, _ := json.Marshal(daemonrpc.SubscribeParams{AccountID: account, Folder: folder})
		roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: method, Params: params})
	}
	expect := func(want map[string]string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for { // a slow test machine may also report a state in between
			select {
			case got := <-idle.folders:
				if maps.Equal(got, want) {
					return
				}
			case <-deadline:
				t.Fatalf("never watched %v", want)
			}
		}
	}

	call(daemonrpc.MethodSubscribe, "a", "INBOX")
	expect(map[string]string{})
	call(daemonrpc.MethodUnsubscribe, "a", "INBOX")
	call(daemonrpc.MethodSubscribe, "a", "Work")
	call(daemonrpc.MethodSubscribe, "b", "Work: old")
	expect(map[string]string{"a": "Work", "b": "Work: old"})
	call(daemonrpc.MethodUnsubscribe, "b", "Work: old")
	expect(map[string]string{"a": "Work"})
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	expect(map[string]string{})
}

// TestDaemon_ReloadConfigWatchesInboxes: only the accounts known at start used
// to be watched for new mail, so one added later never sent a notification.
func TestDaemon_ReloadConfigWatchesInboxes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a := config.Account{ID: "a", Email: "a@example.com", ServiceProvider: "gmail"}
	b := config.Account{ID: "b", Email: "b@example.com", ServiceProvider: "gmail"}

	d := New(&config.Config{Accounts: []config.Account{a}})
	idle := &fakeIdle{}
	d.idleWatcher = idle
	for _, accounts := range [][]config.Account{{a, b}, {b}} {
		if err := config.SaveConfig(&config.Config{Accounts: accounts}); err != nil {
			t.Fatal(err)
		}
		if err := d.ReloadConfig(); err != nil {
			t.Fatal(err)
		}
		want := make([]string, 0, len(accounts))
		for _, acct := range accounts {
			want = append(want, acct.ID)
		}
		if !slices.Equal(idle.watched, want) || idle.folder != "INBOX" {
			t.Fatalf("watching %v in %q, want %v in INBOX", idle.watched, idle.folder, want)
		}
	}
}

// TestDaemon_NewMailForAGoneAccountDoesNotReload: new mail of an account that
// was just deleted must not reload the settings every time.
func TestDaemon_NewMailForAGoneAccountDoesNotReload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := config.SaveConfig(&config.Config{}); err != nil {
		t.Fatal(err)
	}
	d := New(&config.Config{})
	before := d.config
	d.fetchAndCache("gone", "INBOX")
	if d.config != before {
		t.Fatal("new mail for an unknown account reloaded the settings")
	}
}

// markProvider records every action it is asked for.
type markProvider struct {
	backend.Provider
	calls  []string
	uids   [][]uint32
	budget []time.Duration
}

func (p *markProvider) record(ctx context.Context, call string, uids []uint32) error {
	deadline, _ := ctx.Deadline()
	p.calls = append(p.calls, call)
	p.uids = append(p.uids, uids)
	p.budget = append(p.budget, time.Until(deadline))
	return nil
}

func (p *markProvider) MarkAsRead(ctx context.Context, _ string, uids []uint32) error {
	return p.record(ctx, "read", uids)
}

func (p *markProvider) MarkAsUnread(ctx context.Context, _ string, uids []uint32) error {
	return p.record(ctx, "unread", uids)
}

func (p *markProvider) DeleteEmails(ctx context.Context, _ string, uids []uint32) error {
	return p.record(ctx, "delete", uids)
}

func (p *markProvider) ArchiveEmails(ctx context.Context, _ string, uids []uint32) error {
	return p.record(ctx, "archive", uids)
}

func (p *markProvider) MoveEmails(ctx context.Context, uids []uint32, _, _ string) error {
	return p.record(ctx, "move", uids)
}

// TestActionsHaveTimeToWaitForTheirTurn: actions of an account run one after
// the other, so with 30 seconds in total the last of many quick deletes
// failed before it was sent, and its email came back.
func TestActionsHaveTimeToWaitForTheirTurn(t *testing.T) {
	d := New(&config.Config{Accounts: []config.Account{{ID: "a"}}})
	p := &markProvider{}
	d.providers["a"] = p
	params := json.RawMessage(`{"account_id":"a","folder":"INBOX","source_folder":"INBOX","dest_folder":"Work","uids":[1]}`)
	for _, handle := range []func(context.Context, *daemonrpc.Conn, json.RawMessage) (any, error){d.handleDeleteEmails, d.handleArchiveEmails, d.handleMoveEmails, d.handleMarkRead} {
		if _, err := handle(context.Background(), nil, params); err != nil {
			t.Fatal(err)
		}
	}
	for i, budget := range p.budget {
		if budget < 4*time.Minute || budget > 5*time.Minute {
			t.Errorf("%s has %s, want over 4 minutes, but under the 5 the app waits for the reply", p.calls[i], budget.Round(time.Second))
		}
	}
}

// TestMarkReadMakesOneProviderCall: a list of emails is one call (one
// connection, one time limit), not one call per email.
func TestMarkReadMakesOneProviderCall(t *testing.T) {
	for _, read := range []bool{true, false} {
		want := "unread"
		if read {
			want = "read"
		}
		t.Run(want, func(t *testing.T) {
			d := New(&config.Config{Accounts: []config.Account{{ID: "a"}}})
			p := &markProvider{}
			d.providers["a"] = p
			params, _ := json.Marshal(daemonrpc.MarkReadParams{AccountID: "a", Folder: "INBOX", UIDs: []uint32{1, 2, 3}, Read: read})
			if _, err := d.handleMarkRead(context.Background(), nil, params); err != nil {
				t.Fatal(err)
			}
			if len(p.calls) != 1 || p.calls[0] != want {
				t.Fatalf("provider calls = %v, want one %q call", p.calls, want)
			}
			if !slices.Equal(p.uids[0], []uint32{1, 2, 3}) {
				t.Errorf("uids = %v, want [1 2 3]", p.uids[0])
			}
			if p.budget[0] < httpclient.MailActionTimeout-time.Second {
				t.Errorf("call started with %s of its time limit left", p.budget[0])
			}
		})
	}
}

// removalProvider fails every removal with err.
type removalProvider struct {
	backend.Provider
	err error
}

func (p removalProvider) DeleteEmails(context.Context, string, []uint32) error  { return p.err }
func (p removalProvider) ArchiveEmails(context.Context, string, []uint32) error { return p.err }
func (p removalProvider) MoveEmails(context.Context, []uint32, string, string) error {
	return p.err
}

// TestDaemon_RemovalsTellAnUnreachableServerFromARefusal: the client only gets
// the code and the text of an error, and tries again only without a refusal.
func TestDaemon_RemovalsTellAnUnreachableServerFromARefusal(t *testing.T) {
	d := New(&config.Config{})
	d.providers["offline"] = removalProvider{err: fmt.Errorf("authentication error: %w", io.ErrUnexpectedEOF)}
	d.providers["refused"] = removalProvider{err: errors.New("imap: NO read-only")}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = d.server.Serve(ctx, l) }()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn := daemonrpc.NewConn(c)
	defer conn.Close()

	for account, want := range map[string]int{"offline": daemonrpc.ErrCodeUnreachable, "refused": daemonrpc.ErrCodeInternal} {
		for _, method := range []string{daemonrpc.MethodDeleteEmails, daemonrpc.MethodArchiveEmails, daemonrpc.MethodMoveEmails} {
			msg := roundTrip(t, conn, &daemonrpc.Request{ID: 1, Method: method, Params: json.RawMessage(`{"account_id":"` + account + `"}`)})
			if e := msg.Response.Error; e == nil || e.Code != want {
				t.Errorf("%s %s: error %+v, want code %d", account, method, e, want)
			}
		}
	}
}

// TestDaemon_RemovedEmailsLeaveTheCache: the app may be gone by the time the
// daemon removes an email, and opens with the cached list next time.
func TestDaemon_RemovedEmailsLeaveTheCache(t *testing.T) {
	testhome.Use(t, t.TempDir())
	d := New(&config.Config{})
	d.providers["a"] = removalProvider{}
	d.providers["refused"] = removalProvider{err: errors.New("imap: NO read-only")}
	for _, account := range []string{"a", "refused"} {
		uids := []uint32{1}
		for method, call := range map[string]func() (any, error){
			"delete": func() (any, error) {
				params, _ := json.Marshal(daemonrpc.DeleteEmailsParams{AccountID: account, Folder: "INBOX", UIDs: uids})
				return d.handleDeleteEmails(context.Background(), nil, params)
			},
			"archive": func() (any, error) {
				params, _ := json.Marshal(daemonrpc.ArchiveEmailsParams{AccountID: account, Folder: "INBOX", UIDs: uids})
				return d.handleArchiveEmails(context.Background(), nil, params)
			},
			"move": func() (any, error) {
				params, _ := json.Marshal(daemonrpc.MoveEmailsParams{AccountID: account, SourceFolder: "INBOX", DestFolder: "Work", UIDs: uids})
				return d.handleMoveEmails(context.Background(), nil, params)
			},
		} {
			if err := config.SaveFolderEmailCache("INBOX", []config.CachedEmail{{UID: 1, AccountID: account}, {UID: 2, AccountID: account}}); err != nil {
				t.Fatal(err)
			}
			want := 1
			if _, err := call(); err != nil {
				want = 2 // still there
			}
			cached, err := config.LoadFolderEmailCache("INBOX")
			if err != nil || len(cached) != want {
				t.Errorf("%s %s: the cache holds %+v (%v), want %d emails", account, method, cached, err, want)
			}
		}
	}
}

// TestDaemon_RefreshCachesTheList: apps take the list from there when they hear
// that the folder was synced.
func TestDaemon_RefreshCachesTheList(t *testing.T) {
	home := t.TempDir()
	testhome.Use(t, home)
	mail := filepath.Join(home, "Mail")
	for _, dir := range []string{"cur", "new", "tmp"} {
		if err := os.MkdirAll(filepath.Join(mail, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(mail, "new", "1.host"), []byte("Subject: hello\r\n\r\nhi\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := New(&config.Config{Accounts: []config.Account{{ID: "a", Protocol: "maildir", MaildirPath: mail}}})
	params, _ := json.Marshal(daemonrpc.RefreshFolderParams{AccountID: "a", Folder: "INBOX"})
	if _, err := d.handleRefreshFolder(t.Context(), nil, params); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if cached, _ := config.LoadFolderEmailCache("INBOX"); len(cached) == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the list of the folder was not cached")
		}
	}
}
