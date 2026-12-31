package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/internal/palette"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/floatpane/matcha/internal/testsmtp"
	"github.com/floatpane/matcha/plugin"
	"github.com/floatpane/matcha/sender"
	"github.com/floatpane/matcha/tui"
	"github.com/floatpane/matcha/view"
	"github.com/floatpane/termimage"
	"github.com/zalando/go-keyring"
)

// TestMain keeps the tests away from the developer's real matcha config and
// caches.
func TestMain(m *testing.M) {
	termimage.MaybeRunWorker() // the image decoder runs this binary
	// Image protocol detection changes inside tmux.
	_ = os.Unsetenv("TMUX")
	_ = os.Unsetenv("TMUX_PANE")
	testhome.Main(m)
}

// recordingView is a minimal view that records the messages it receives.
type recordingView struct {
	msgs []tea.Msg
}

func (r *recordingView) Init() tea.Cmd { return nil }
func (r *recordingView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	r.msgs = append(r.msgs, msg)
	return r, nil
}
func (r *recordingView) View() tea.View { return tea.NewView("recording") }

func (r *recordingView) received(match func(tea.Msg) bool) bool {
	return slices.ContainsFunc(r.msgs, match)
}

func newTestModel(t *testing.T) *Model {
	t.Helper()
	m := NewModel(nil, nil, nil, false, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

func setMouse(t *testing.T, enabled *bool) {
	t.Helper()
	previous := config.MouseEnabled
	config.MouseEnabled = enabled
	t.Cleanup(func() { config.MouseEnabled = previous })
}

func TestViewAppliesMouseModeToEveryScreen(t *testing.T) {
	m := newTestModel(t)
	if _, ok := m.current.(*tui.Login); !ok {
		t.Fatalf("expected the login screen without a config, got %T", m.current)
	}

	on := true
	setMouse(t, &on)
	if got := m.View().MouseMode; got != tea.MouseModeAllMotion {
		t.Fatalf("mouse enabled: MouseMode = %v on the login screen, want all motion (hover needs it)", got)
	}
	off := false
	setMouse(t, &off)
	if got := m.View().MouseMode; got != tea.MouseModeNone {
		t.Fatalf("mouse disabled: MouseMode = %v, want none", got)
	}
}

// TestUnlockAppliesTheSavedSettings unlocks the config with the password
// prompt, as startup does when the config is encrypted: what startup takes
// from a config it can read, the mouse setting and the plugins' settings,
// is applied once the password opens it.
func TestUnlockAppliesTheSavedSettings(t *testing.T) {
	useFreshHome(t)
	keyring.MockInit()
	setMouse(t, nil)
	on := true
	saved := &config.Config{
		Accounts:          []config.Account{{ID: "acct", Email: "me@example.com", Protocol: "maildir", MaildirPath: t.TempDir()}},
		HasSeenSetupGuide: true,
		Language:          "en",
		MouseEnabled:      &on,
		PluginSettings:    map[string]map[string]any{"demo": {"greeting": "hello"}},
	}
	if err := config.SaveConfig(saved); err != nil {
		t.Fatal(err)
	}
	plugins := plugin.NewManager()
	t.Cleanup(plugins.Close)
	m := NewModel(nil, nil, plugins, false, nil, nil)
	m.SetPasswordPrompt()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if got := m.View().MouseMode; got != tea.MouseModeNone {
		t.Fatalf("before the unlock MouseMode = %v, want none", got)
	}

	m.Update(tui.PasswordVerifiedMsg{})
	if m.config == nil {
		t.Fatal("the unlock did not load the saved config")
	}
	if got := m.View().MouseMode; got != tea.MouseModeAllMotion {
		t.Errorf("after the unlock MouseMode = %v, want all motion, as saved", got)
	}
	if got := plugins.AllSettingValues()["demo"]["greeting"]; got != "hello" {
		t.Errorf("after the unlock the plugin setting is %v, want the saved hello", got)
	}
}

// TestUnlockReportsABrokenConfig: the sign-in form came up without a word,
// and signing in replaced the file.
func TestUnlockReportsABrokenConfig(t *testing.T) {
	useFreshHome(t)
	dir, err := config.GetConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"accounts": [],}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewModel(nil, nil, nil, false, nil, nil)
	m.SetPasswordPrompt()
	m.Update(tea.WindowSizeMsg{Width: 400, Height: 30}) // room for the path of a temporary file

	m.Update(tui.PasswordVerifiedMsg{})
	if _, ok := m.current.(*tui.PasswordPrompt); !ok {
		t.Fatalf("the unlock went on to %T with a config that cannot be loaded", m.current)
	}
	if screen := ansi.Strip(m.View().Content); !strings.Contains(screen, path) {
		t.Fatalf("the screen does not say that %s is broken:\n%s", path, screen)
	}
}

// TestSignInKeepsTheSettings: signing in without an account so far started a
// new config, which replaced the theme, the mailing lists and so on.
func TestSignInKeepsTheSettings(t *testing.T) {
	encode := func(t *testing.T, cfg *config.Config) string {
		t.Helper()
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	signIn := func(t *testing.T, m *Model, want *config.Config) {
		t.Helper()
		m.Update(tui.Credentials{Provider: "gmail", Name: "Me", Host: "me@example.com", Password: "secret"})
		got, err := config.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Accounts) != 1 {
			t.Fatalf("%d accounts after the sign-in, want 1", len(got.Accounts))
		}
		got.Accounts = nil
		if got, want := encode(t, got), encode(t, want); got != want {
			t.Errorf("settings after the sign-in = %s, want %s", got, want)
		}
	}

	t.Run("of a config without accounts", func(t *testing.T) {
		useFreshHome(t)
		keyring.MockInit()
		setMouse(t, nil)
		on := true
		saved := &config.Config{
			Theme:             "Rose",
			HasSeenSetupGuide: true,
			MouseEnabled:      &on,
			MailingLists:      []config.MailingList{{Name: "Team", Addresses: []string{"team@example.com"}}},
			PluginSettings:    map[string]map[string]any{"demo": {"greeting": "hello"}},
		}
		if err := config.SaveConfig(saved); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		m := NewModel(cfg, nil, nil, false, nil, nil)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		if got := m.View().MouseMode; got != tea.MouseModeAllMotion {
			t.Errorf("MouseMode = %v, want all motion, as saved", got)
		}
		signIn(t, m, saved)
	})

	t.Run("changed just before", func(t *testing.T) {
		useFreshHome(t)
		keyring.MockInit()
		m := newTestModel(t)
		m.Update(tui.GoToSettingsMsg{})
		m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // toggles the first setting
		changed, err := config.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if encode(t, changed) == encode(t, &config.Config{}) {
			t.Fatal("no setting was changed")
		}
		signIn(t, m, changed)
	})
}

func TestPaletteSwallowsClicks(t *testing.T) {
	m := newTestModel(t)
	rec := &recordingView{}
	m.current = rec
	m.palette.Open(palette.BuildCommands(m.current, nil, nil), m.width, m.contentHeight())
	if !m.palette.IsOpen() {
		t.Fatal("palette did not open")
	}
	m.Update(tea.MouseClickMsg{X: 50, Y: 15, Button: tea.MouseLeft})
	if rec.received(func(msg tea.Msg) bool { _, ok := msg.(tea.MouseClickMsg); return ok }) {
		t.Fatal("a click on the open palette reached the view underneath")
	}
}

// TestSavingWithoutAKeyring: everything but the passwords is saved, so the
// user goes on, and hears that the passwords are not.
func TestSavingWithoutAKeyring(t *testing.T) {
	useFreshHome(t)
	keyring.MockInitWithError(errors.New("no Secret Service"))
	t.Cleanup(keyring.MockInit)
	m := newTestModel(t)
	warned := func(when string) {
		t.Helper()
		if want := "Saved, but the OS keyring did not take the passwords of me@example.com: no Secret Service"; !m.showErrorNotif || m.errorToast.Message != want {
			t.Errorf("%s the user reads %q, want %q", when, m.errorToast.Message, want)
		}
		m.showErrorNotif = false
	}

	m.Update(tui.Credentials{Provider: "gmail", Name: "Me", Host: "me@example.com", Password: "secret"})
	if _, ok := m.current.(tui.Choice); !ok {
		t.Errorf("the sign-in ended on %T, want the home screen", m.current)
	}
	warned("after the sign-in")

	m.Update(tui.SaveMailingListMsg{Name: "Team", Addresses: "team@example.com", EditIndex: -1})
	if _, ok := m.current.(*tui.Settings); !ok {
		t.Errorf("saving a mailing list ended on %T, want the settings", m.current)
	}
	warned("after saving a mailing list")

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Accounts) != 1 || len(cfg.MailingLists) != 1 {
		t.Errorf("saved %d accounts and %d mailing lists, want one each", len(cfg.Accounts), len(cfg.MailingLists))
	}
}

func TestStaleNotificationTimerKeepsNewerToast(t *testing.T) {
	m := newTestModel(t)
	m.showErrorCmd("first")
	firstGen := m.errorNotifGen
	m.showInfoCmd("second")
	m.Update(clearErrorNotifMsg{gen: firstGen})
	if !m.showErrorNotif {
		t.Fatal("the first toast's timer hid the second toast")
	}
	m.Update(clearErrorNotifMsg{gen: m.errorNotifGen})
	if m.showErrorNotif {
		t.Fatal("the toast's own timer did not hide it")
	}
}

func TestNotificationsFitNarrowScreens(t *testing.T) {
	m := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	m.showErrorCmd("Something went wrong while doing a thing")
	for _, r := range m.notificationRects() {
		if r[1] < 0 || r[1]+r[3] > 30+2 {
			t.Fatalf("toast rectangle %v does not fit a 30-column screen", r)
		}
	}
}

func TestReturningViewReceivesCurrentSize(t *testing.T) {
	m := newTestModel(t)
	back := &recordingView{}
	m.current = tui.NewFilePicker(t.TempDir())
	m.previousModel = back
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(tui.RestoreViewMsg{})
	if m.current != tea.Model(back) {
		t.Fatalf("RestoreViewMsg did not restore the previous view, current is %T", m.current)
	}
	if !back.received(func(msg tea.Msg) bool {
		size, ok := msg.(tea.WindowSizeMsg)
		return ok && size.Width == 120 && size.Height == 40
	}) {
		t.Fatal("restored view was not told the current window size")
	}
}

func TestViewChangedHandlesValueViews(t *testing.T) {
	a, b := &recordingView{}, &recordingView{}
	if !viewChanged(a, b) || viewChanged(a, a) {
		t.Fatal("pointer views must be compared by identity")
	}
	// Comparing non-comparable value views must not panic.
	if viewChanged(tui.NewStatus("one"), tui.NewStatus("two")) {
		t.Fatal("value views of the same type are treated as unchanged")
	}
	if !viewChanged(tui.NewStatus("one"), a) {
		t.Fatal("different view types must count as a change")
	}
}

// fakeService is a mail service whose calls are recorded.
type fakeService struct {
	daemonclient.Service
	daemon bool
	events chan *daemonrpc.Event

	mu           sync.Mutex
	gate         chan struct{} // when set, Subscribe/Unsubscribe wait for it
	subscribeErr error
	queueErr     error
	onQueue      func(draftID string) error // when set, called for every email queued
	subs         []string
	unsubs       []string
	closed       int
	queued       int
	draftIDs     []string
	listens      int
	reloads      int
}

func newFakeService(daemon bool) *fakeService {
	return &fakeService{daemon: daemon, events: make(chan *daemonrpc.Event, 4)}
}

func (f *fakeService) IsDaemon() bool { return f.daemon }
func (f *fakeService) Events() <-chan *daemonrpc.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listens++
	return f.events
}

func (f *fakeService) waitGate() {
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
}

func (f *fakeService) Subscribe(account, folder string) error {
	f.waitGate()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs = append(f.subs, account+"/"+folder)
	return f.subscribeErr
}
func (f *fakeService) Unsubscribe(account, folder string) error {
	f.waitGate()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unsubs = append(f.unsubs, account+"/"+folder)
	return nil
}
func (f *fakeService) QueueEmail(_ string, _, _, _ []string, _, _, _ string, _, _ map[string][]byte, _ string, _ []string, _, _, _, _ bool, _ int, _ []byte, draftID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.queueErr != nil {
		return "", f.queueErr
	}
	if f.onQueue != nil {
		if err := f.onQueue(draftID); err != nil {
			return "", err
		}
	}
	f.queued++
	f.draftIDs = append(f.draftIDs, draftID)
	if !f.daemon {
		return "", nil // already sent, so there is no job
	}
	return "job", nil
}
func (f *fakeService) CancelEmail(string) error { return nil }
func (f *fakeService) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
	return nil
}
func (f *fakeService) ReloadConfig() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloads++
	return nil
}

func (f *fakeService) reloadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reloads
}

func (f *fakeService) snapshot() (subs, unsubs []string, closed int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.subs...), append([]string(nil), f.unsubs...), f.closed
}

func (f *fakeService) draftIDsQueued() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.draftIDs...)
}

func (f *fakeService) counts() (queued, listens int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queued, f.listens
}

// useSlowServices makes the app's successive service starts return fakes
// in order, each connecting only when its release function is called.
func useSlowServices(t *testing.T, fakes ...*fakeService) (release []func()) {
	t.Helper()
	gates := make([]chan struct{}, len(fakes))
	release = make([]func(), len(fakes))
	for i := range fakes {
		gates[i] = make(chan struct{})
		var once sync.Once
		gate := gates[i]
		release[i] = func() { once.Do(func() { close(gate) }) }
	}
	var mu sync.Mutex
	next := 0
	previous := startService
	startService = func(*config.Config) *daemonclient.StartingService {
		mu.Lock()
		i := next
		next++
		mu.Unlock()
		if i >= len(fakes) {
			t.Errorf("unexpected service start #%d", i+1)
			i = len(fakes) - 1
		}
		return daemonclient.StartServiceFunc(func() daemonclient.Service {
			<-gates[i]
			return fakes[i]
		})
	}
	t.Cleanup(func() {
		for _, r := range release {
			r()
		}
		startService = previous
	})
	return release
}

func useSlowService(t *testing.T, fake *fakeService) (release func()) {
	t.Helper()
	return useSlowServices(t, fake)[0]
}

func newConfiguredModel(t *testing.T) *Model {
	t.Helper()
	cfg := &config.Config{
		Accounts:          []config.Account{{ID: "acct", Email: "me@example.com", Protocol: "maildir", MaildirPath: t.TempDir()}},
		HasSeenSetupGuide: true,
		DisableDaemon:     false,
	}
	m := NewModel(cfg, nil, nil, false, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	waitForBackgroundWrites(t)
	return m
}

// runBatch executes cmd (and nested batches) and returns the messages,
// skipping commands that do not finish quickly (such as event listeners).
func runBatch(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if cmds, ok := nestedCmds(msg); ok {
			var msgs []tea.Msg
			for _, c := range cmds {
				msgs = append(msgs, runBatch(c)...)
			}
			return msgs
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// nestedCmds returns the commands of a tea.Batch or tea.Sequence message
// (the latter's type is unexported, hence the reflection).
func nestedCmds(msg tea.Msg) ([]tea.Cmd, bool) {
	if batch, ok := msg.(tea.BatchMsg); ok {
		return batch, true
	}
	v := reflect.ValueOf(msg)
	if !v.IsValid() || v.Kind() != reflect.Slice || v.Type().Elem() != reflect.TypeFor[tea.Cmd]() {
		return nil, false
	}
	cmds := make([]tea.Cmd, v.Len())
	for i := range cmds {
		cmds[i] = v.Index(i).Interface().(tea.Cmd)
	}
	return cmds, true
}

// startCmds runs every command of cmd concurrently, as Bubble Tea does, and
// delivers their messages on the returned channel.
func startCmds(cmd tea.Cmd) <-chan tea.Msg {
	out := make(chan tea.Msg, 64)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if cmds, ok := nestedCmds(msg); ok {
				for _, inner := range cmds {
					run(inner)
				}
				return
			}
			if msg != nil {
				out <- msg
			}
		}()
	}
	run(cmd)
	return out
}

// awaitMsg returns the first message on msgs that match accepts.
func awaitMsg[T tea.Msg](t *testing.T, msgs <-chan tea.Msg, match func(T) bool) T {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-msgs:
			if v, ok := msg.(T); ok && (match == nil || match(v)) {
				return v
			}
		case <-deadline:
			var zero T
			t.Fatalf("no %T arrived", zero)
			return zero
		}
	}
}

// updateQuickly runs m.Update(msg) and fails if it blocks.
func updateQuickly(t *testing.T, m *Model, msg tea.Msg) tea.Cmd {
	t.Helper()
	returned := make(chan tea.Cmd, 1)
	go func() {
		_, cmd := m.Update(msg)
		returned <- cmd
	}()
	select {
	case cmd := <-returned:
		return cmd
	case <-time.After(time.Second):
		t.Fatalf("Update(%T) waited for the mail service", msg)
		return nil
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestOpeningInboxDoesNotWaitForTheService(t *testing.T) {
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)

	cmd := updateQuickly(t, m, tui.GoToInboxMsg{})
	if _, ok := m.current.(*tui.FolderInbox); !ok {
		t.Fatalf("current view is %T, want the folder inbox", m.current)
	}
	if m.service == nil || m.serviceReady() {
		t.Fatal("the service should exist and still be connecting")
	}

	// The inbox's own commands report when the service has connected.
	msgs := startCmds(cmd)
	release()
	ready := awaitMsg[serviceReadyMsg](t, msgs, nil)
	if ready.svc != m.service {
		t.Fatal("serviceReadyMsg is for another service")
	}
	_, cmd = m.Update(ready)
	startCmds(cmd)
	eventually(t, "INBOX is subscribed", func() bool {
		subs, _, _ := fake.snapshot()
		return len(subs) == 1 && subs[0] == "acct/INBOX"
	})
	if _, listens := fake.counts(); listens != 1 {
		t.Fatalf("%d event listeners started, want 1", listens)
	}

	// Switching folders moves the subscription without waiting on the
	// daemon's RPCs.
	gate := make(chan struct{})
	fake.mu.Lock()
	fake.gate = gate
	fake.mu.Unlock()
	m.folderInbox.SetFolders([]string{"INBOX", "Archive"})
	m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	cmd = updateQuickly(t, m, tui.SwitchFolderMsg{FolderName: "Archive", PreviousFolder: "INBOX"})
	startCmds(cmd)
	close(gate)
	eventually(t, "INBOX is unsubscribed", func() bool {
		_, unsubs, _ := fake.snapshot()
		return len(unsubs) == 1 && unsubs[0] == "acct/INBOX"
	})

	// A repeated ready message does not start a second listener.
	m.Update(serviceReadyMsg{svc: m.service})
	if _, listens := fake.counts(); listens != 1 {
		t.Fatalf("%d event listeners after a second ready message, want 1", listens)
	}
}

// The daemon outlives app sessions, so it may hold settings from before they
// were changed on the home or settings screens; connecting makes it re-read them.
func TestConnectingToDaemonReloadsItsConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		daemon bool
		want   int
	}{{"daemon", true, 1}, {"direct", false, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeService(tc.daemon)
			release := useSlowService(t, fake)
			m := newConfiguredModel(t)

			cmd := updateQuickly(t, m, tui.GoToInboxMsg{})
			msgs := startCmds(cmd)
			release()
			ready := awaitMsg[serviceReadyMsg](t, msgs, nil)
			_, cmd = m.Update(ready)
			startCmds(cmd)

			eventually(t, "the reload count settles", func() bool { return fake.reloadCount() == tc.want })
			// Sending reports the same service ready again: no second reload.
			_, cmd = m.Update(serviceReadyMsg{svc: m.service})
			startCmds(cmd)
			time.Sleep(50 * time.Millisecond)
			if got := fake.reloadCount(); got != tc.want {
				t.Fatalf("%d config reloads, want %d", got, tc.want)
			}
		})
	}
}

// TestSettingsSavedWithoutServiceMarkTheDaemonStale: with no service to tell,
// saved settings must reach the daemon on the next connection.
func TestSettingsSavedWithoutServiceMarkTheDaemonStale(t *testing.T) {
	m := newConfiguredModel(t)
	m.daemonMayBeStale = false
	m.reloadService()
	if !m.daemonMayBeStale {
		t.Fatal("settings saved with no service did not mark the daemon for a reload")
	}
}

func TestServiceShutDownWhileStartingIsDiscarded(t *testing.T) {
	first, second := newFakeService(true), newFakeService(true)
	releases := useSlowServices(t, first, second)
	m := newConfiguredModel(t)
	m.Update(tui.GoToInboxMsg{})
	old := m.service

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape}) // back to the menu while connecting
	if m.service != nil {
		t.Fatal("esc did not shut the service down")
	}
	releases[0]()
	<-old.(*daemonclient.StartingService).Ready()
	m.Update(serviceReadyMsg{svc: old})
	eventually(t, "the discarded service is closed", func() bool {
		_, _, closed := first.snapshot()
		return closed == 1
	})

	// Re-enter with a new service; the old one's messages must not disturb it.
	m.Update(tui.GoToInboxMsg{})
	releases[1]()
	<-m.service.(*daemonclient.StartingService).Ready()
	_, cmd := m.Update(serviceReadyMsg{svc: m.service})
	startCmds(cmd)
	m.Update(serviceReadyMsg{svc: old})
	m.Update(serviceEventMsg{svc: old, event: &daemonrpc.Event{Type: daemonrpc.EventNewMail}})
	m.Update(serviceEventMsg{svc: old, closed: true})
	if _, listens := second.counts(); listens != 1 || !m.eventsListening {
		t.Fatalf("new service has %d listeners (eventsListening=%v), want exactly 1", listens, m.eventsListening)
	}
	if subs, _, _ := first.snapshot(); len(subs) != 0 {
		t.Fatalf("a discarded service was subscribed: %v", subs)
	}
}

// useFreshHome gives a test its own empty home directory (drafts, caches).
func useFreshHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	waitForBackgroundWrites(t)
}

// waitForBackgroundWrites makes t wait, once it ends, for the cache files the
// app is still writing in the background. Cleanups run last first, so this
// one runs before the ones registered earlier: the writes still land in the
// test's home, and none is left to race with removing it (which fails on
// Windows) or to write into the next test's home.
func waitForBackgroundWrites(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		backgroundWrites.Wait()
		emailstore.WaitForBackgroundWrites()
	})
}

func sendFromComposer(t *testing.T, m *Model) tea.Cmd {
	t.Helper()
	m.current = tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Hi", "Body", true)
	return updateQuickly(t, m, tui.SendEmailMsg{To: "you@example.com", Subject: "Hi", Body: "Body", AccountID: "acct"})
}

func TestSendingDoesNotWaitForTheService(t *testing.T) {
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	msgs := startCmds(sendFromComposer(t, m))
	if m.service == nil {
		t.Fatal("sending should start the mail service")
	}
	release()
	done := awaitMsg[sendFinishedMsg](t, msgs, nil)
	if _, ok := done.result.(tui.EmailQueuedMsg); !ok {
		t.Fatalf("send finished with %#v, want the queued email", done.result)
	}
	if queued, _ := fake.counts(); queued != 1 {
		t.Fatalf("%d emails queued, want 1", queued)
	}
}

func TestQuitWaitsForEmailsBeingSent(t *testing.T) {
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	msgs := startCmds(sendFromComposer(t, m))

	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.quitting || m.service == nil {
		t.Fatal("ctrl+c quit while the email was still waiting for the service")
	}
	release()
	done := awaitMsg[sendFinishedMsg](t, msgs, nil)
	m.Update(done)
	if !m.quitting {
		t.Fatal("the program did not quit once the email was handed off")
	}
	if queued, _ := fake.counts(); queued != 1 {
		t.Fatalf("%d emails queued, want 1", queued)
	}
}

func TestSecondQuitKeepsUnsentEmailAsDraft(t *testing.T) {
	useFreshHome(t)
	useSlowService(t, newFakeService(true)) // never connects
	m := newConfiguredModel(t)
	sendFromComposer(t, m)
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !m.quitting {
		t.Fatal("a second ctrl+c did not quit")
	}
	cache, err := config.LoadDraftsCache()
	if err != nil || len(cache.Drafts) != 1 || cache.Drafts[0].Subject != "Hi" {
		t.Fatalf("drafts after quitting with an unsent email: %+v, %v", cache, err)
	}
	t.Cleanup(func() { _ = config.DeleteDraft(cache.Drafts[0].ID) })
}

func TestSendFailureIsReportedWithoutTheInbox(t *testing.T) {
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	msgs := startCmds(sendFromComposer(t, m))
	release()
	ready := awaitMsg[serviceReadyMsg](t, msgs, nil)
	_, cmd := m.Update(ready)
	if _, listens := fake.counts(); listens != 1 {
		t.Fatalf("%d event listeners after sending from the menu, want 1", listens)
	}
	if subs, _, _ := fake.snapshot(); len(subs) != 0 {
		t.Fatalf("sending from the menu subscribed to %v", subs)
	}
	data, _ := json.Marshal(daemonrpc.SendFailedEvent{Subject: "Hi", Error: "550 rejected"})
	fake.events <- &daemonrpc.Event{Type: daemonrpc.EventSendFailed, Data: data}
	event := awaitMsg[serviceEventMsg](t, startCmds(cmd), nil)
	m.Update(event)
	if !m.showErrorNotif {
		t.Fatal("the failed send was not reported")
	}
}

func TestSendingAfterLeavingTheInboxDoesNotWatchIt(t *testing.T) {
	first, second := newFakeService(true), newFakeService(true)
	releases := useSlowServices(t, first, second)
	releases[0]()
	m := newConfiguredModel(t)
	m.Update(tui.GoToInboxMsg{})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})

	msgs := startCmds(sendFromComposer(t, m))
	releases[1]()
	ready := awaitMsg(t, msgs, func(r serviceReadyMsg) bool { return r.svc == m.service })
	_, cmd := m.Update(ready)
	runBatch(cmd)
	if subs, _, _ := second.snapshot(); len(subs) != 0 {
		t.Fatalf("a send from the menu re-subscribed the closed inbox: %v", subs)
	}
}

func TestFailedSubscribeIsStillUnsubscribed(t *testing.T) {
	fake := newFakeService(true)
	fake.subscribeErr = fmt.Errorf("daemon connection lost")
	subs := newFolderSubscriptions()
	subs.set(map[string]string{"acct": "INBOX"})
	subs.apply(fake)
	subs.set(map[string]string{"acct": "Archive"})
	subs.apply(fake)
	if _, unsubs, _ := fake.snapshot(); len(unsubs) != 1 || unsubs[0] != "acct/INBOX" {
		t.Fatalf("unsubscriptions = %v; the daemon client replays a failed subscribe, so it must be undone", unsubs)
	}
}

// recordingIdle records what the app wants direct IDLE to watch.
type recordingIdle struct{ watched []string }

func (r *recordingIdle) WatchFolders(accounts []config.Account, folders map[string]string) {
	for _, account := range accounts {
		r.watched = append(r.watched, account.Password+"@"+folders[account.ID])
	}
}
func (r *recordingIdle) Stop(string) {}
func (r *recordingIdle) StopAll()    {}

// The watcher keeps a connection that works and starts over one that failed or
// whose account changed, so it has to hear of every occasion.
func TestDirectIdleFollowsFolderAndSettings(t *testing.T) {
	fake := newFakeService(false) // no daemon: IDLE runs in the app
	useSlowService(t, fake)()
	m := newConfiguredModel(t)
	m.config.Accounts[0].Password = "old"
	idle := &recordingIdle{}
	m.idleWatcher = idle
	expect := func(when string, want ...string) {
		t.Helper()
		if !slices.Equal(idle.watched, want) {
			t.Fatalf("%s, IDLE watches %q, want %q", when, idle.watched, want)
		}
		idle.watched = nil
	}
	m.Update(tui.GoToInboxMsg{})
	<-m.service.(*daemonclient.StartingService).Ready()
	m.Update(serviceReadyMsg{svc: m.service})
	expect("after opening the inbox", "old@INBOX")

	m.config.Accounts[0].Password = "new"
	m.reloadService()
	expect("after a config reload", "new@INBOX")

	m.Update(tui.GoToInboxMsg{})
	m.Update(serviceReadyMsg{svc: m.service})
	expect("after entering the inbox again", "new@INBOX")

	if err := config.SaveAccountFolders("acct", []string{"INBOX", "Work"}, nil); err != nil {
		t.Fatal(err)
	}
	m.folderInbox.SetFolders([]string{"INBOX", "Work"})
	m.folderInbox.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tui.SwitchFolderMsg{FolderName: "Work", PreviousFolder: "INBOX"})
	expect("after a folder switch", "new@Work")
}

func countPreviewBodies(rec *recordingView) int {
	n := 0
	for _, msg := range rec.msgs {
		if _, ok := msg.(tui.PreviewBodyFetchedMsg); ok {
			n++
		}
	}
	return n
}

func TestPreviewBodyReachesTheViewOnceAndOnlyForItsFolder(t *testing.T) {
	m := newTestModel(t)
	m.config = &config.Config{}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Archive"}, nil)
	rec := &recordingView{}
	m.current = rec

	m.Update(tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Body: "hello", Folder: "INBOX"})
	if n := countPreviewBodies(rec); n != 1 {
		t.Fatalf("the preview body reached the view %d times, want once", n)
	}
	// A body fetched for a folder the user has since left must not be shown.
	m.Update(tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Body: "other", Folder: "Archive"})
	if n := countPreviewBodies(rec); n != 1 {
		t.Fatal("a preview body from another folder reached the view")
	}
}

// TestFullReaderWritesTheDateInTheConfiguredFormat opens the full-screen
// reader from the split preview: its header writes the date in the layout
// set in the config, as the inbox does.
func TestFullReaderWritesTheDateInTheConfiguredFormat(t *testing.T) {
	m := newTestModel(t)
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	m.config = &config.Config{Accounts: accounts, DateFormat: config.DateFormatISO}
	date := time.Now().Add(-3 * time.Hour)
	fi := tui.NewFolderInbox([]string{"INBOX"}, accounts)
	fi.SetEmails([]fetcher.Email{{UID: 1, AccountID: "a", From: "Ann <ann@example.com>", Subject: "hello", Date: date}}, accounts)
	fi.OpenSplitPreview(1, "a", nil)
	fi.Update(tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Body: "body", BodyMIMEType: "text/plain"})
	m.folderInbox = fi
	m.current = fi
	m.Update(tui.OpenFullscreenFromSplitMsg{})
	reader, ok := m.current.(*tui.EmailView)
	if !ok {
		t.Fatalf("the reader did not open: the screen is a %T", m.current)
	}
	if want := date.Local().Format("2006-01-02 15:04"); !strings.Contains(ansi.Strip(reader.View().Content), want) {
		t.Errorf("the reader's header does not write the date as %q", want)
	}
}

// remoteImageTestBody is an HTML body with one remote image. The image is
// on a private address, which the loader refuses without touching the
// network.
const remoteImageTestBody = `<p>hi</p><img src="http://127.0.0.1:1/x.png">`

// remoteImageLoads runs cmd and counts the remote image loads among its
// messages (see runBatch).
func remoteImageLoads(cmd tea.Cmd) int {
	n := 0
	for _, msg := range runBatch(cmd) {
		if tui.IsImagesResult(msg) {
			n++
		}
	}
	return n
}

// TestOpenedEmailsLoadRemoteImagesWhenChosen opens an email with a remote
// image every way the app opens one, with the choice to load remote images
// without asking on and off: in the split preview, with the choice handed
// to the folder screen when the inbox opens and again when the settings
// are saved; full screen, from the preview and on its own; and beside a
// reply and a reply to all. With the choice on each starts loading its
// remote images at once, and a preview or a full-screen email no longer
// offers to load them; with it off nothing loads and they offer it.
func TestOpenedEmailsLoadRemoteImagesWhenChosen(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	email := fetcher.Email{UID: 1, AccountID: "a", From: "Ann <ann@example.com>", Subject: "pictures", IsRead: true}
	opened := email
	opened.Body, opened.BodyMIMEType = remoteImageTestBody, "text/html"
	loadsFor := func(auto bool) int {
		if auto {
			return 1
		}
		return 0
	}

	for _, auto := range []bool{false, true} {
		m := newTestModel(t)
		m.config = &config.Config{Accounts: accounts, AutoLoadRemoteImages: auto, ShowOriginalOnReply: true, DisableSpellcheck: true}
		m.service = newFakeService(true) // so that opening the inbox starts no mail service
		m.Update(tui.GoToInboxMsg{})
		fi := m.folderInbox
		if fi == nil || m.current != tea.Model(fi) {
			t.Fatalf("the inbox did not open: the screen is a %T", m.current)
		}
		fi.SetEmails([]fetcher.Email{email}, accounts)
		preview := func(choice bool) {
			t.Helper()
			fi.OpenSplitPreview(1, "a", nil)
			_, cmd := m.Update(tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Body: remoteImageTestBody, BodyMIMEType: "text/html", Folder: "INBOX"})
			pane := fi.GetPreviewPane()
			if pane == nil {
				t.Fatal("the preview did not open")
			}
			if loads, offers := remoteImageLoads(cmd), pane.OffersRemoteImages(); loads != loadsFor(choice) || offers == choice {
				t.Errorf("with the choice %v, the preview started %d loads and offers to load: %v", choice, loads, offers)
			}
		}
		preview(auto)

		// The settings change the choice for the previews that open next.
		m.config.AutoLoadRemoteImages = !auto
		m.Update(tui.ConfigSavedMsg{})
		preview(!auto)
		m.config.AutoLoadRemoteImages = auto
		m.Update(tui.ConfigSavedMsg{})
		preview(auto)

		fullScreen := func(how string, cmd tea.Cmd) {
			t.Helper()
			reader, ok := m.current.(*tui.EmailView)
			if !ok {
				t.Fatalf("%s: the reader did not open: the screen is a %T", how, m.current)
			}
			if loads, offers := remoteImageLoads(cmd), reader.OffersRemoteImages(); loads != loadsFor(auto) || offers == auto {
				t.Errorf("%s: with the choice %v, the reader started %d loads and offers to load: %v", how, auto, loads, offers)
			}
		}
		_, cmd := m.Update(tui.OpenFullscreenFromSplitMsg{})
		fullScreen("from the preview", cmd)
		m.store.SetFolder("INBOX", []fetcher.Email{email})
		m.Update(tui.ViewEmailMsg{UID: 1, AccountID: "a"})
		_, cmd = m.Update(tui.EmailBodyFetchedMsg{UID: 1, AccountID: "a", Body: remoteImageTestBody, BodyMIMEType: "text/html", Folder: "INBOX"})
		fullScreen("on its own", cmd)

		for _, reply := range []tea.Msg{tui.ReplyToEmailMsg{Email: opened}, tui.ReplyAllEmailMsg{Email: opened}} {
			_, cmd := m.Update(reply)
			if _, ok := m.current.(*tui.ReplySplitView); !ok {
				t.Fatalf("%T: the reply does not show the original: the screen is a %T", reply, m.current)
			}
			if loads := remoteImageLoads(cmd); loads != loadsFor(auto) {
				t.Errorf("%T: with the choice %v, the original started %d loads", reply, auto, loads)
			}
		}
	}
}

// TestParkedViewsGetTheirRemoteImages starts remote image loads in views
// that leave the screen while the loads run: a full-screen email parked
// behind a file picker, which comes back when the picker closes, and the
// split preview of the folder screen behind another screen. Each still
// gets the result of its load: it no longer says that its remote images
// are loading, and offers to retry the one that failed.
func TestParkedViewsGetTheirRemoteImages(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	m := newTestModel(t)
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	m.config = &config.Config{Accounts: accounts, AutoLoadRemoteImages: true}
	email := fetcher.Email{UID: 1, AccountID: "a", From: "Ann <ann@example.com>", Subject: "pictures", IsRead: true}

	opened := email
	opened.Body, opened.BodyMIMEType = remoteImageTestBody, "text/html"
	// At the screen's size: one that comes back at another size reloads
	// its remote images for that size.
	sz := m.currentWindowSize()
	reader := tui.NewEmailView(opened, 0, sz.Width, sz.Height, tui.MailboxInbox, false)
	reader.SetAutoLoadRemoteImages(true)
	load := reader.Init()
	if load == nil {
		t.Fatal("the reader did not start loading its remote images")
	}
	// Parked as the file pickers park the screen they cover.
	m.previousModel, m.current = reader, tui.NewFilePicker(t.TempDir())
	m.Update(load())
	m.Update(tui.RestoreViewMsg{})
	if m.current != tea.Model(reader) {
		t.Fatalf("the reader did not come back: the screen is a %T", m.current)
	}
	if strings.Contains(ansi.Strip(reader.View().Content), "loading remote images") || !reader.OffersRemoteImages() {
		t.Fatal("the reader missed the result of its load while it was parked")
	}

	fi := tui.NewFolderInbox([]string{"INBOX"}, accounts)
	fi.SetAutoLoadRemoteImages(true)
	fi.SetEmails([]fetcher.Email{email}, accounts)
	m.folderInbox, m.current = fi, fi
	m.updateCurrentWindowSize()
	fi.OpenSplitPreview(1, "a", nil)
	_, cmd := m.Update(tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Body: remoteImageTestBody, BodyMIMEType: "text/html", Folder: "INBOX"})
	var result tea.Msg
	for _, msg := range runBatch(cmd) {
		if tui.IsImagesResult(msg) {
			result = msg
		}
	}
	if result == nil || fi.GetPreviewPane() == nil {
		t.Fatal("the preview did not start loading its remote images")
	}
	m.current = &recordingView{} // another screen, such as a reply
	m.Update(result)
	if !fi.GetPreviewPane().OffersRemoteImages() {
		t.Fatal("the preview missed the result of its load while the folder screen was off screen")
	}
}

// imagesResult runs cmd, and the commands it nests, side by side until one
// brings the result of an image load.
func imagesResult(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	results := make(chan tea.Msg, 1)
	var run func(cmd tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		msg := cmd()
		cmds, _ := nestedCmds(msg)
		for _, c := range cmds {
			go run(c)
		}
		if tui.IsImagesResult(msg) {
			select {
			case results <- msg:
			default:
			}
		}
	}
	go run(cmd)
	select {
	case msg := <-results:
		return msg
	case <-time.After(20 * time.Second):
		t.Fatal("no images were loaded")
		return nil
	}
}

// emailWithPicture returns an opened email with an embedded picture.
func emailWithPicture(t *testing.T) fetcher.Email {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 400, 160))); err != nil {
		t.Fatal(err)
	}
	return fetcher.Email{
		UID: 1, AccountID: "a", From: "Ann <ann@example.com>", Subject: "picture", IsRead: true,
		Body: `<p>hi</p><img src="cid:picture"><p>bye</p>`, BodyMIMEType: "text/html",
		Attachments: []fetcher.Attachment{{Filename: "picture.png", ContentID: "picture", Inline: true, Data: data.Bytes()}},
	}
}

// TestEmbeddedImagesReachEveryReader opens an email with an embedded image in
// the split preview, full screen and beside a reply: the image is drawn in the
// background, and its result gets to each of them.
func TestEmbeddedImagesReachEveryReader(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	opened := emailWithPicture(t)
	listed := opened
	listed.Body, listed.BodyMIMEType, listed.Attachments = "", "", nil
	for name, open := range map[string]func(*Model) tea.Cmd{
		"split preview": func(m *Model) tea.Cmd {
			m.folderInbox.OpenSplitPreview(1, "a", nil)
			_, cmd := m.Update(tui.PreviewBodyFetchedMsg{UID: 1, AccountID: "a", Folder: "INBOX", Body: opened.Body, BodyMIMEType: opened.BodyMIMEType, Attachments: opened.Attachments})
			return cmd
		},
		"full screen": func(m *Model) tea.Cmd {
			m.Update(tui.ViewEmailMsg{UID: 1, AccountID: "a", Folder: "INBOX"})
			_, cmd := m.Update(tui.EmailBodyFetchedMsg{UID: 1, AccountID: "a", Folder: "INBOX", Body: opened.Body, BodyMIMEType: opened.BodyMIMEType, Attachments: opened.Attachments})
			return cmd
		},
		"reply": func(m *Model) tea.Cmd {
			_, cmd := m.Update(tui.ReplyToEmailMsg{Email: opened})
			return cmd
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModel(t)
			m.config = &config.Config{Accounts: accounts, ShowOriginalOnReply: true, DisableSpellcheck: true}
			m.folderInbox = tui.NewFolderInbox([]string{"INBOX"}, accounts)
			m.setFolderInboxEmails("INBOX", []fetcher.Email{listed})
			m.current = m.folderInbox
			m.updateCurrentWindowSize()
			cmd := open(m)
			if n := len(m.visibleImages()); n != 0 {
				t.Fatalf("%d images were drawn before the text showed", n)
			}
			m.Update(imagesResult(t, cmd))
			if n := len(m.visibleImages()); n != 1 {
				t.Fatalf("%d images show, want 1", n)
			}
		})
	}
}

// TestParkedReaderDrawsItsImagesForANewSize resizes the terminal while a file
// picker covers an email: once the email is back, its images are drawn for the
// new size.
func TestParkedReaderDrawsItsImagesForANewSize(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	m := newTestModel(t)
	sz := m.currentWindowSize()
	reader := tui.NewEmailView(emailWithPicture(t), 0, sz.Width, sz.Height, tui.MailboxInbox, false)
	reader.Update(imagesResult(t, reader.Init()))
	drawn := reader.VisibleImages()
	m.previousModel, m.current = reader, tui.NewFilePicker(t.TempDir())
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 30})
	_, cmd := m.Update(tui.RestoreViewMsg{})
	m.Update(imagesResult(t, cmd))
	if images := m.visibleImages(); len(drawn) != 1 || len(images) != 1 || images[0].ID == drawn[0].ID || images[0].Cols >= drawn[0].Cols {
		t.Fatalf("the image drawn as %+v came back as %+v", drawn, images)
	}
}

// TestCachedBodyKeepsEncryptionStatus caches the status of an email that was
// decrypted or signed, S/MIME and PGP, and reads it back: nothing is lost,
// so a decrypted email opened again from the cache is still known to be
// encrypted, and does not load its remote images by itself.
func TestCachedBodyKeepsEncryptionStatus(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	m := newTestModel(t)
	for _, status := range []fetcher.Attachment{
		{Filename: "smime-status.internal", IsSMIMEEncrypted: true, SMIMEVerified: true},
		{Filename: "pgp-status.internal", IsPGPEncrypted: true, PGPVerified: true},
		{Filename: "signature.asc", IsPGPSignature: true, PGPVerified: true},
	} {
		data, err := json.Marshal(cachedAttachmentToConfig(status))
		if err != nil {
			t.Fatal(err)
		}
		var cached config.CachedAttachment
		if err := json.Unmarshal(data, &cached); err != nil {
			t.Fatal(err)
		}
		back := m.cachedAttachmentsToFetcher([]config.CachedAttachment{cached})
		if len(back) != 1 || !reflect.DeepEqual(back[0], status) {
			t.Errorf("%s came back from the cache as %+v", status.Filename, back)
			continue
		}
		if status.IsSMIMEEncrypted || status.IsPGPEncrypted {
			reader := tui.NewEmailView(fetcher.Email{Body: remoteImageTestBody, BodyMIMEType: "text/html", Attachments: back}, 0, 100, 28, tui.MailboxInbox, false)
			reader.SetAutoLoadRemoteImages(true)
			if reader.Init() != nil {
				t.Errorf("%s: the email opened from the cache loaded its remote images by itself", status.Filename)
			}
		}
	}
}

// TestEncryptedFilesAreNotCached: an encrypted email with files is fetched and
// decrypted each time, since its files cannot be downloaded on their own.
func TestEncryptedFilesAreNotCached(t *testing.T) {
	useFreshHome(t)
	m := newTestModel(t)
	m.config = &config.Config{}
	status := fetcher.Attachment{Filename: "pgp-status.internal", IsPGPEncrypted: true}
	m.cacheEmailBody("INBOX", 1, "a", "text", "text/plain", []fetcher.Attachment{status})
	m.cacheEmailBody("INBOX", 2, "a", "text", "text/plain", []fetcher.Attachment{{Filename: "contract.pdf", Data: []byte("PDF")}, status})
	backgroundWrites.Wait()
	for uid, want := range map[uint32]bool{1: true, 2: false} {
		if got := cachedEmailBody("INBOX", uid, "a", m.config.GetBodyCacheThreshold()); (got != nil) != want {
			t.Errorf("email %d is cached as %+v", uid, got)
		}
	}
}

func inboxEmailCount(fi *tui.FolderInbox) int {
	n := 0
	for fi.GetInbox().GetEmailAtIndex(n) != nil {
		n++
	}
	return n
}

func TestAppendedPageIsAddedOnce(t *testing.T) {
	m := newTestModel(t)
	accounts := []config.Account{{ID: "a", Email: "me@example.com"}}
	m.config = &config.Config{Accounts: accounts}
	fi := tui.NewFolderInbox([]string{"INBOX"}, accounts)
	emails := make([]fetcher.Email, 12)
	for i := range emails {
		emails[i] = fetcher.Email{UID: uint32(i + 1), AccountID: "a", Subject: fmt.Sprintf("mail %d", i+1), Date: time.Now().Add(-time.Duration(i) * time.Hour)}
	}
	fi.SetEmails(emails[:10], accounts)
	m.folderInbox = fi
	m.current = fi
	m.Update(tui.FolderEmailsAppendedMsg{FolderName: "INBOX", AccountID: "a", Emails: emails[10:]})
	if n := inboxEmailCount(fi); n != 12 {
		t.Fatalf("after appending 2 emails to 10 the inbox lists %d", n)
	}
}

func schedulesPaint(cmd tea.Cmd) bool {
	for _, msg := range runBatch(cmd) {
		if _, ok := msg.(tui.GraphicsPaintMsg); ok {
			return true
		}
	}
	return false
}

func TestQuitDoesNotPlaceImagesAgain(t *testing.T) {
	m := newTestModel(t)
	m.current = &imageView{images: []tui.ScreenImage{{ID: 7, Placement: 1, Protocol: view.ImageProtocolKitty, Row: 1, Col: 1, Rows: 2, Cols: 2}}}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}); !schedulesPaint(cmd) {
		t.Fatal("the view's image was never scheduled for painting")
	}
	m.quitCmd() // removes every image
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"}); schedulesPaint(cmd) {
		t.Fatal("an image placement was scheduled after quitting")
	}
}

// imageView is a view that shows fixed out-of-band images.
type imageView struct {
	recordingView
	images []tui.ScreenImage
}

func (v *imageView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	v.recordingView.Update(msg)
	return v, nil
}

func (v *imageView) VisibleImages() []tui.ScreenImage { return v.images }

func hasQuit(cmd tea.Cmd) bool {
	for _, msg := range runBatch(cmd) {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

func TestCtrlCWhileQuittingExitsAtOnce(t *testing.T) {
	m := newConfiguredModel(t)
	m.quitCmd() // a quit is under way, e.g. stuck flushing a pending delete
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !hasQuit(cmd) {
		t.Fatal("ctrl+c during a quit that is taking long did not exit")
	}
}

func TestFailedSendDuringQuitWaitCancelsTheQuit(t *testing.T) {
	fake := newFakeService(true)
	fake.queueErr = fmt.Errorf("550 mailbox unavailable")
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	msgs := startCmds(sendFromComposer(t, m))
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	release()
	done := awaitMsg[sendFinishedMsg](t, msgs, nil)
	_, cmd := m.Update(done)
	if m.quitting || hasQuit(cmd) {
		t.Fatal("matcha quit over a failed send, so the user never saw the error")
	}
	if _, ok := m.current.(*tui.Composer); !ok || !m.showErrorNotif {
		t.Fatalf("after the failed send current is %T (error shown: %v); want the composer back with the error", m.current, m.showErrorNotif)
	}
}

func TestQuitAfterHandoffLeavesTheDraftToTheDaemon(t *testing.T) {
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	m := newConfiguredModel(t)
	composer := newEmail(m)
	msgs := startSend(t, m, composer)
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	release()
	finishSend(t, m, msgs)
	if !m.quitting {
		t.Fatal("the program did not quit once the email was handed off")
	}
	draftID := composer.GetDraftID()
	if !draftSaved(draftID) {
		t.Fatal("quitting left no draft of an email that may still fail to send; the daemon deletes it after a successful send")
	}
	if got := fake.draftIDsQueued(); !slices.Equal(got, []string{draftID}) {
		t.Fatalf("the daemon was told draft %q, want %q", got, draftID)
	}
}

// rawAndQuit runs cmd and returns what it writes raw and whether it quits.
func rawAndQuit(cmd tea.Cmd) (raw string, quits bool) {
	for _, msg := range runBatch(cmd) {
		switch msg := msg.(type) {
		case tea.RawMsg:
			raw += fmt.Sprint(msg.Msg)
		case tea.QuitMsg:
			quits = true
		}
	}
	return raw, quits
}

func TestForcedQuitStillRemovesImages(t *testing.T) {
	m := newTestModel(t)
	m.current = &imageView{images: []tui.ScreenImage{{ID: 7, Placement: 1, Protocol: view.ImageProtocolKitty, Row: 1, Col: 1, Rows: 2, Cols: 2, Data: "<upload>"}}}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	for _, msg := range runBatch(cmd) {
		if paint, ok := msg.(tui.GraphicsPaintMsg); ok {
			m.Update(paint) // the image is now on screen
		}
	}
	m.quitCmd() // the first quit; in the app it can wait behind a pending action
	raw, quits := rawAndQuit(m.requestQuit())
	if !quits || !strings.Contains(raw, view.KittyDeleteAllSequence) {
		t.Fatalf("forced quit wrote %q (quits=%v); it must still remove the images", raw, quits)
	}
}

func TestForcedQuitKeepsTheDraft(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	m.current = tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Forced", "Body", true)
	m.quitCmd()
	if _, quits := rawAndQuit(m.requestQuit()); !quits {
		t.Fatal("a second quit request did not quit")
	}
	cache, err := config.LoadDraftsCache()
	if err != nil || len(cache.Drafts) != 1 || cache.Drafts[0].Subject != "Forced" {
		t.Fatalf("drafts after a forced quit: %+v, %v", cache, err)
	}
}

func TestStaleQuitWaitTimerIsIgnored(t *testing.T) {
	fake := newFakeService(true)
	release := useSlowService(t, fake)
	defer release()
	m := newConfiguredModel(t)
	startCmds(sendFromComposer(t, m))
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}) // first wait
	m.quitAfterSend = false                                // ended by a failed send
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}) // second wait, the email still in flight
	m.Update(quitWaitExpiredMsg{gen: m.quitWaitGen - 1})   // the first wait's timer
	if m.quitting {
		t.Fatal("the first wait's timer ended the second wait early")
	}
	m.Update(quitWaitExpiredMsg{gen: m.quitWaitGen})
	if !m.quitting {
		t.Fatal("the wait's own timer did not quit")
	}
}

func TestFocusInsideTmuxResendsImages(t *testing.T) {
	m := newTestModel(t)
	rec := &recordingView{}
	m.current = rec
	_, cmd := m.Update(tea.FocusMsg{})
	m.Update(tea.BlurMsg{})
	if rec.received(func(msg tea.Msg) bool {
		switch msg.(type) {
		case tea.FocusMsg, tea.BlurMsg:
			return true
		}
		return false
	}) {
		t.Fatal("focus reports reached the view (text inputs would react to them)")
	}
	var redraw bool
	for _, msg := range runBatch(cmd) {
		if _, ok := msg.(tui.ImageProtocolChangedMsg); ok {
			redraw = true
		}
	}
	if !redraw {
		t.Fatal("focus-in did not ask the view to check its images")
	}
}

func TestFocusIsReportedOnlyInsideTmux(t *testing.T) {
	m := newTestModel(t)
	if m.View().ReportFocus {
		t.Fatal("focus reporting is on outside tmux")
	}
	t.Setenv("TMUX", "/tmp/tmux-501/default,1,0")
	if !m.View().ReportFocus {
		t.Fatal("focus reporting is off inside tmux")
	}
}

// Editing an account saves the SMTP username typed into the form, clearing
// it when left blank, and keeps the stored SMTP password unless a new one is
// typed, as the account password does.
func TestEditAccountSavesSMTPCredentials(t *testing.T) {
	cfg := &config.Config{Accounts: []config.Account{{
		ID: "acc", Email: "me@example.com", ServiceProvider: "custom",
		Password: "main", SMTPUsername: "old", SMTPPassword: "stored",
	}}}
	m := NewModel(cfg, nil, nil, false, nil, nil)
	m.Update(tui.GoToEditAccountMsg{AccountID: "acc", Provider: "custom", Email: "me@example.com", SMTPUsername: "old"})

	edit := tui.Credentials{Provider: "custom", Host: "me@example.com", SMTPUsername: "jdoe"}
	m.updateConfigFromCredentials(edit)
	acc := m.config.Accounts[0]
	if acc.SMTPUsername != "jdoe" || acc.SMTPPassword != "stored" || acc.Password != "main" {
		t.Fatalf("blank SMTP password: got username %q, SMTP password %q, password %q", acc.SMTPUsername, acc.SMTPPassword, acc.Password)
	}

	edit.SMTPUsername, edit.SMTPPassword = "", "new"
	m.updateConfigFromCredentials(edit)
	acc = m.config.Accounts[0]
	if acc.SMTPUsername != "" || acc.SMTPPassword != "new" {
		t.Fatalf("new SMTP password: got username %q, SMTP password %q", acc.SMTPUsername, acc.SMTPPassword)
	}
}

// The SMTP server entered for a Maildir account was dropped, so sending from it
// always failed with "no SMTP server configured".
func TestMaildirAccountSends(t *testing.T) {
	useFreshHome(t)
	keyring.MockInit()
	srv := testsmtp.Start(t)
	smtp := srv.Account()

	m := NewModel(&config.Config{HasSeenSetupGuide: true}, nil, nil, false, nil, nil)
	m.updateConfigFromCredentials(tui.Credentials{
		Protocol: "maildir", Host: "me@example.com", MaildirPath: t.TempDir(),
		SMTPServer: smtp.SMTPServer, SMTPPort: smtp.SMTPPort, SMTPUsername: "jdoe", SMTPPassword: "secret",
	})
	if err := config.SaveConfig(m.config); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	acc := &cfg.Accounts[0]
	if acc.GetSMTPUsername() != "jdoe" || acc.GetSMTPPassword() != "secret" {
		t.Errorf("SMTP login = %q, %q", acc.GetSMTPUsername(), acc.GetSMTPPassword())
	}
	if err := sender.DeliverRaw(acc, []string{"you@example.com"}, []byte("Subject: hi\r\n\r\nhello\r\n")); err != nil {
		t.Fatal(err)
	}
	if mails := srv.Mails(); len(mails) != 1 || mails[0].From != "me@example.com" {
		t.Fatalf("sent %+v, want one mail from me@example.com", mails)
	}
}

// editAccount opens the form of m's only account the way the settings screen
// does, enters name as its display name and returns the submitted form.
func editAccount(t *testing.T, m *Model, name string) tui.Credentials {
	t.Helper()
	settings := tui.NewSettings(m.config)
	settings.RestoreState(tui.SettingsState{ActivePane: tui.PaneContent, ActiveCategory: tui.CategoryAccounts})
	_, cmd := settings.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	if cmd == nil {
		t.Fatal("the settings screen did not open the account")
	}
	open := cmd().(tui.GoToEditAccountMsg)
	open.Name = name // the form starts with this name instead of having it typed
	m.Update(open)

	m.current.Update(tea.KeyPressMsg{Code: tea.KeyUp}) // to the last field, where enter submits
	_, submit := m.current.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if submit == nil {
		t.Fatal("the form was not submitted")
	}
	return submit().(tui.Credentials)
}

// Renaming an account used to delete its PGP setup, its signature and its
// pass_cmd. Every field is checked, so one added to config.Account later
// cannot get lost either.
func TestEditAccountKeepsEverythingElse(t *testing.T) {
	for _, form := range []config.Account{
		{Protocol: "imap", ServiceProvider: "gmail", AuthMethod: "oauth2"},
		{Protocol: "imap", ServiceProvider: "icloud", AuthMethod: "password"},
		{Protocol: "imap", ServiceProvider: "custom", AuthMethod: "password"},
		{Protocol: "jmap", AuthMethod: "token"},
		{Protocol: "pop3", AuthMethod: "password"},
		{Protocol: "maildir", AuthMethod: "password"},
	} {
		t.Run(form.Protocol+" "+form.ServiceProvider, func(t *testing.T) {
			var want config.Account
			fields := reflect.ValueOf(&want).Elem()
			for i := range fields.NumField() {
				name := fields.Type().Field(i).Name
				switch f := fields.Field(i); f.Kind() {
				case reflect.String:
					f.SetString(name + strings.Repeat("/long/path", 20))
				case reflect.Int:
					f.SetInt(int64(1000 + i))
				case reflect.Bool:
					f.SetBool(true)
				case reflect.Pointer:
					f.Set(reflect.New(f.Type().Elem()))
				default:
					t.Fatalf("give %s, a %s, a value here", name, f.Kind())
				}
			}
			want.Protocol, want.ServiceProvider, want.AuthMethod = form.Protocol, form.ServiceProvider, form.AuthMethod
			m := NewModel(&config.Config{HasSeenSetupGuide: true, Accounts: []config.Account{want}}, nil, nil, false, nil, nil)

			m.updateConfigFromCredentials(editAccount(t, m, "New name"))

			want.Name = "New name"
			got := reflect.ValueOf(m.config.Accounts[0])
			for i := range fields.NumField() {
				if g, w := got.Field(i).Interface(), fields.Field(i).Interface(); !reflect.DeepEqual(g, w) {
					t.Errorf("%s = %v, want %v", fields.Type().Field(i).Name, g, w)
				}
			}
		})
	}
}

// The password that pass_cmd returned was copied to the OS keyring when the
// account was edited, which it is meant to avoid.
func TestEditAccountWithPassCmd(t *testing.T) {
	useFreshHome(t)
	keyring.MockInit()
	cfg := &config.Config{HasSeenSetupGuide: true, Accounts: []config.Account{{
		ID: "acc", Email: "me@example.com", ServiceProvider: "custom", IMAPServer: "imap.example.com",
		PassCmd: "pass show me", Password: "from pass_cmd", SC: &config.SessionCache{},
	}}}
	m := NewModel(cfg, nil, nil, false, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	stored := func(key string) string {
		secret, _ := keyring.Get("matcha-email-client", key)
		return secret
	}

	edit := editAccount(t, m, "New name")
	if !strings.Contains(ansi.Strip(m.current.View().Content), "saved, leave blank to keep") {
		t.Error("the form does not say that the account has a password")
	}
	edit.SMTPPassword = "smtp"
	m.Update(edit)
	if acc := m.config.Accounts[0]; acc.PassCmd != "pass show me" || acc.Password != "from pass_cmd" || acc.SMTPPassword != "" {
		t.Errorf("after an edit without a new password: pass_cmd %q, password %q, SMTP password %q", acc.PassCmd, acc.Password, acc.SMTPPassword)
	}
	if got := stored("me@example.com"); got != "" {
		t.Errorf("the keyring got the password %q", got)
	}
	if !m.showErrorNotif {
		t.Error("nothing said that the SMTP password was not saved")
	}

	edit = editAccount(t, m, "New name")
	edit.Password, edit.SMTPPassword = "typed", "smtp"
	m.Update(edit)
	if acc := m.config.Accounts[0]; acc.PassCmd != "" {
		t.Errorf("pass_cmd is still %q after a new password was typed", acc.PassCmd)
	}
	if main, smtp := stored("me@example.com"), stored("me@example.com:smtp-password"); main != "typed" || smtp != "smtp" {
		t.Errorf("keyring has the password %q and the SMTP password %q, want the typed ones", main, smtp)
	}
}

// The daemon cannot read data encrypted by the app, so turning encryption on
// drops the service; the next one is chosen anew (direct mode).
func TestEnablingEncryptionDropsTheMailService(t *testing.T) {
	fake := newFakeService(true)
	useSlowService(t, fake)()
	m := newConfiguredModel(t)
	m.Update(tui.GoToInboxMsg{})
	<-m.service.(*daemonclient.StartingService).Ready()
	m.Update(serviceReadyMsg{svc: m.service})

	m.Update(tui.SecureModeEnabledMsg{})
	if m.service != nil {
		t.Fatal("the mail service survived enabling encryption")
	}
	eventually(t, "the service is closed", func() bool {
		_, _, closed := fake.snapshot()
		return closed == 1
	})
}
