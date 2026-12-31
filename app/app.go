package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/floatpane/matcha/backend"
	_ "github.com/floatpane/matcha/backend/imap"    // register the IMAP backend
	_ "github.com/floatpane/matcha/backend/jmap"    // register the JMAP backend
	_ "github.com/floatpane/matcha/backend/maildir" // register the Maildir backend
	_ "github.com/floatpane/matcha/backend/pop3"    // register the POP3 backend
	matchaCli "github.com/floatpane/matcha/cli"
	"github.com/floatpane/matcha/clib/macos"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/i18n"
	"github.com/floatpane/matcha/internal/editor"
	"github.com/floatpane/matcha/internal/emailactions"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/internal/exportcmd"
	"github.com/floatpane/matcha/internal/fetchcmd"
	"github.com/floatpane/matcha/internal/idledaemon"
	"github.com/floatpane/matcha/internal/logging"
	"github.com/floatpane/matcha/internal/loglevel"
	"github.com/floatpane/matcha/internal/notifications"
	"github.com/floatpane/matcha/internal/palette"
	"github.com/floatpane/matcha/internal/pluginbridge"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/plugin"
	"github.com/floatpane/matcha/theme"
	"github.com/floatpane/matcha/tui"
	"github.com/floatpane/matcha/view"
)

// goosDarwin is the runtime.GOOS value for macOS.
const goosDarwin = "darwin"

// goosLinux is the runtime.GOOS value for Linux.
const goosLinux = "linux"

// keyCtrlC is the key string for ctrl+c, which always quits.
const keyCtrlC = "ctrl+c"

type logEntryMsg struct {
	entry logging.Entry
}

// clearErrorNotifMsg hides the error/info toast that was shown as gen; a
// newer toast is not cleared by an older toast's timer.
type clearErrorNotifMsg struct{ gen int }
type clearPluginNotifMsg struct{ gen int }

// badgeSyncMsg triggers a debounced unread-badge update.
type badgeSyncMsg struct{ gen int }

// serviceReadyMsg reports that a mail service started in the background has
// connected.
type serviceReadyMsg struct{ svc daemonclient.Service }

// serviceEventMsg carries one daemon event, tagged with the service it came
// from so that events from a service that was shut down are ignored.
type serviceEventMsg struct {
	svc    daemonclient.Service
	event  *daemonrpc.Event
	synced *tui.FolderEmailsFetchedMsg // see syncedFolder
	closed bool
}

// sendFinishedMsg wraps the result of a send command (EmailQueuedMsg or
// EmailResultMsg) so the email can be crossed off the in-flight list.
type sendFinishedMsg struct {
	id     uint64
	result tea.Msg
}

// sendInFlight is an email being sent.
type sendInFlight struct {
	screen tea.Model // where it was sent from
	send   tea.Cmd   // sends it once, however often it is called
}

// undoFailedMsg reports that the mail service could not cancel the email
// being undone, which usually means it was already sent.
type undoFailedMsg struct{}

// autosaveDelay is how long a change to an email may go unsaved: what a crash
// or an empty battery costs at most. It is a variable so tests can shorten it.
var autosaveDelay = 5 * time.Second

// autosaveMsg says that a change to the email in composer is due to be saved.
type autosaveMsg struct{ composer *tui.Composer }

// autosavedMsg reports that the email in composer was saved as draft.
type autosavedMsg struct {
	composer *tui.Composer
	draft    config.Draft
	err      error
}

// quitWaitExpiredMsg ends the wait for in-flight sends after a quit.
type quitWaitExpiredMsg struct{ gen int }

// quitSendWait bounds how long quitting waits for emails still being handed
// to the mail service (or, without the daemon, sent over SMTP).
const quitSendWait = 15 * time.Second

// errNotSynced stands in for the error of an account that was not asked for its
// emails.
var errNotSynced = errors.New("not synced")

// fetchStaleAfter is how long a folder fetch may run before it is taken for
// hung (a connection can stall without ever failing) and stops holding back
// new ones.
const fetchStaleAfter = 2 * time.Minute

// Model is the main Bubble Tea application model that orchestrates the TUI.
type Model struct {
	current       tea.Model
	previousModel tea.Model
	config        *config.Config
	plugins       *plugin.Manager
	store         *emailstore.Store
	folderInbox   *tui.FolderInbox
	width         int
	height        int

	idleWatcher idleWatching
	idleUpdates chan fetcher.IdleUpdate

	providers   map[string]backend.Provider
	providersMu sync.RWMutex
	service     daemonclient.Service

	pendingPrompt *plugin.PendingPrompt
	mailtoURL     *url.URL

	showLogPanel bool
	logCh        <-chan logging.Entry
	oauthCh      chan tea.Msg
	logPanel     *tui.LogPanel

	palette *palette.Palette

	pendingJobID  string
	sentFrom      tea.Model // the screen the email in its undo window was sent from
	sendNotice    string
	pendingExport *emailstore.PendingExport

	// autosaving is set from a change to an email until it is saved.
	// lastDraftSave is what draftSave returned last.
	autosaving    bool
	lastDraftSave func() error

	actionManager *emailactions.Manager
	pluginBridge  *pluginbridge.Manager

	// The toasts (see toasts.go): the root's own error/info toast and a
	// plugin's, each shown until its timer (by generation) or a dismissal
	// hides it.
	errorToast     tui.Toast
	showErrorNotif bool
	errorNotifGen  int

	pluginToast     tui.Toast
	showPluginNotif bool
	pluginNotifGen  int

	// toastHover is the toast hint the last frame drew under the pointer.
	toastHover toastHint
	// buttonHeld is set from a press the toasts do not take until the
	// button is up: the view may be dragging, which hover would end, so a
	// toast coming or going under the pointer leaves it alone meanwhile.
	buttonHeld bool

	// Pointer hover (see pointer.go): the pointer's last cell, (-1, -1)
	// when it is off the views' area. pointerKnown is false until the
	// pointer moves and again after a key press.
	pointerX, pointerY int
	pointerKnown       bool
	// pointerShapes is the pointer shape (OSC 22) last sent to the terminal.
	pointerShapes tui.PointerShapes
	// frame is the last rendered screen. reuseView tells View to return it
	// as is, because the update since it was rendered changed nothing on
	// screen: a pointer move over nothing new, or a pointer shape write
	// handed back by Bubble Tea.
	frame     tea.View
	hasFrame  bool
	reuseView bool

	// graphics keeps out-of-band (Kitty/Sixel/iTerm2) images in sync with the view.
	graphics *tui.GraphicsPainter
	// sizeCmd is what updateCurrentWindowSize left for reconcile to send.
	sizeCmd tea.Cmd
	// quitting is set once quitCmd has removed the images for good;
	// finalQuit is the command it returned, reused to force the quit.
	quitting  bool
	finalQuit tea.Cmd

	badgeGen   int
	badgeDirty bool

	// subs tracks the daemon's new-mail subscriptions for the open folder.
	subs *folderSubscriptions
	// eventsListening is set while a command waits on the service's events.
	eventsListening bool
	// idleListening is set once a command waits on direct IDLE updates.
	idleListening bool
	// fetchStarted is when the fetch of each folder in flight began, and
	// fetchWanted marks the folders another fetch was asked for meanwhile.
	fetchStarted map[string]time.Time
	fetchWanted  map[string]bool
	// fetchedAt is when each folder was last fetched, and fetchQuietly marks
	// the running fetches that the user did not ask for.
	fetchedAt    map[string]time.Time
	fetchQuietly map[string]bool
	// lastInput is when the user last pressed a key or moved the mouse.
	// autoFetchGen tells the checks for due mail from those of an inbox
	// that was left.
	lastInput    time.Time
	autoFetchGen int
	// inboxOpen is set from entering the inbox until the service is shut
	// down (esc to the menu); only then do folders get watched.
	inboxOpen bool
	// prefetch is about emails that are downloaded before they are opened.
	prefetch prefetchState
	// daemonMayBeStale is set while a running daemon may hold older settings
	// than the disk: at start (it outlives the app) and after settings were
	// saved with no service to tell. The next daemon connection reloads them.
	daemonMayBeStale bool

	// sendsInFlight holds, by send id, the emails whose send command has not
	// reported back yet.
	sendsInFlight map[uint64]sendInFlight
	nextSendID    uint64
	// quitAfterSend is set when the user quit while emails were in flight;
	// the program quits as soon as they have been handed off. quitWaitGen
	// tells the wait's timer from those of earlier, abandoned waits.
	quitAfterSend bool
	quitWaitGen   int
	// quitNow is set when the user did not want to wait for that, nor for
	// removals.
	quitNow bool

	// opening is the email the loading screen waits for, empty on any other
	// screen.
	opening emailRef
}

// emailRef names an email: a UID is only unique within an account's folder.
type emailRef struct {
	uid               uint32
	accountID, folder string
}

// idleWatching keeps direct IMAP IDLE connections (no daemon); a seam for
// tests over *fetcher.IdleWatcher.
type idleWatching interface {
	WatchFolders(accounts []config.Account, folders map[string]string)
	Stop(accountID string)
	StopAll()
}

// NewModel creates the initial TUI model.
func NewModel(cfg *config.Config, mailtoURL *url.URL, plugins *plugin.Manager, showLogPanel bool, logCh <-chan logging.Entry, logPanel *tui.LogPanel) *Model {
	idleUpdates := make(chan fetcher.IdleUpdate, 16)
	store := emailstore.NewStore()
	m := &Model{
		config:           cfg,
		plugins:          plugins,
		store:            store,
		idleUpdates:      idleUpdates,
		idleWatcher:      fetcher.NewIdleWatcher(idleUpdates),
		providers:        make(map[string]backend.Provider),
		mailtoURL:        mailtoURL,
		showLogPanel:     showLogPanel,
		logCh:            logCh,
		logPanel:         logPanel,
		palette:          palette.New(),
		graphics:         tui.NewGraphicsPainter(),
		subs:             newFolderSubscriptions(),
		daemonMayBeStale: true,
		actionManager:    emailactions.NewManager(emailactions.Dependencies{Config: cfg}, store, nil),
		pluginBridge:     pluginbridge.NewManager(plugins, store, cfg, nil),
	}

	m.updateCurrentFromConfig(cfg, mailtoURL)
	m.updateSubordinates()
	return m
}

func (m *Model) updateCurrentFromConfig(cfg *config.Config, mailtoURL *url.URL) {
	if cfg == nil || !cfg.HasAccounts() {
		hideTips := false
		if cfg != nil {
			hideTips = cfg.HideTips
			config.MouseEnabled = cfg.MouseEnabled
		}
		m.current = tui.NewLogin(hideTips)
		return
	}

	m.config = cfg
	config.MouseEnabled = cfg.MouseEnabled

	switch {
	case mailtoURL != nil:
		to, subject, body := parseMailto(mailtoURL)
		composer := tui.NewComposerWithAccounts(cfg.Accounts, cfg.Accounts[0].ID, to, subject, body, cfg.HideTips)
		composer.SetSpellcheckOptions(cfg.DisableSpellcheck, cfg.DisableSpellSuggestions)
		m.current = composer
	case !cfg.HasSeenSetupGuide:
		m.current = newSetupGuide()
	default:
		m.current = m.newHomeMenu()
	}
}

func parseMailto(u *url.URL) (to, subject, body string) {
	to = u.Opaque
	if to == "" {
		to = u.Path
	}
	if to == "" {
		to = u.Query().Get("to")
	}
	return to, u.Query().Get("subject"), u.Query().Get("body")
}

func newSetupGuide() *tui.SetupGuide {
	isMac := runtime.GOOS == goosDarwin
	isLinux := runtime.GOOS == goosLinux

	// The helpers print progress meant for the CLI; while the TUI owns the
	// screen that output is discarded instead of drawn over the interface.
	var installHelper func() error
	if isMac {
		installHelper = func() error { return matchaCli.RunHelperTo(io.Discard, []string{"install"}) }
	}
	var setupMailto func() error
	if isMac || isLinux {
		setupMailto = func() error { return matchaCli.SetupMailtoTo(io.Discard) }
	}

	return tui.NewSetupGuide(isMac, isLinux, installHelper, setupMailto)
}

func (m *Model) newSettings() *tui.Settings {
	if m.config == nil {
		m.config = &config.Config{} // shared, for the first sign-in to keep what is changed there
	}
	s := tui.NewSettings(m.config)
	if m.plugins != nil {
		s.SetPlugins(m.plugins)
	}
	return s
}

// quitKeyAllowed reports whether a typeable configured quit key may quit on
// the given screen. Screens with text inputs (or that handle quit themselves)
// are excluded so typing the key doesn't quit. Inbox and FolderInbox allow it
// only while no search, filter or folder-jump filter is active.
func quitKeyAllowed(current tea.Model) bool {
	switch v := current.(type) {
	case tui.Choice, tui.Status, tui.Marketplace, *tui.EmailView, *tui.SetupGuide:
		return true
	case *tui.Drafts:
		return !v.IsFilterActive()
	case *tui.Inbox:
		return !v.IsSearchActive() && !v.IsFilterActive()
	case *tui.FolderInbox:
		if v.IsJumpFilterActive() {
			return false
		}
		if inbox := v.GetInbox(); inbox != nil {
			return !inbox.IsSearchActive() && !inbox.IsFilterActive()
		}
		return true
	default:
		return false
	}
}

// cancelKeyAllowed reports whether a typeable configured cancel key may act on
// the given screen. Login and the file picker take typed text.
func cancelKeyAllowed(current tea.Model) bool {
	switch current.(type) {
	case *tui.Login, *tui.FilePicker:
		return false
	}
	return true
}

// isQuitKey reports whether key quits the app: ctrl+c always, or the
// configured quit key. A typeable configured key (e.g. "q") only quits when
// screenOK, the pre-Update result of quitKeyAllowed, is true.
func isQuitKey(key string, screenOK bool) bool {
	if key == keyCtrlC {
		return true
	}
	q := config.Keybinds.Global.Quit
	if q == "" || key != q {
		return false
	}
	return !tui.IsTypeableKey(key) || screenOK
}

// isCancelKey reports whether key is the configured cancel/back key. A
// typeable key only counts when screenOK (see cancelKeyAllowed) is true.
func isCancelKey(key string, screenOK bool) bool {
	c := config.Keybinds.Global.Cancel
	if c == "" || key != c {
		return false
	}
	return !tui.IsTypeableKey(key) || screenOK
}

// isPaletteQuitKey is isQuitKey for the command palette, whose search filter
// takes typed text. A configured quit key quits there only if it can't be
// typed: a modified key ("ctrl+q") or a function key ("f10"). Plain
// characters and names like "space" or "enter" go to the filter/list instead.
func isPaletteQuitKey(key string) bool {
	if key == keyCtrlC {
		return true
	}
	q := config.Keybinds.Global.Quit
	if q == "" || key != q {
		return false
	}
	return strings.Contains(q, "+") || (len(q) > 1 && q[0] == 'f' && strings.Trim(q[1:], "0123456789") == "")
}

func getCurrentComposer(current tea.Model) *tui.Composer {
	if c, ok := current.(*tui.Composer); ok {
		return c
	}
	if rs, ok := current.(*tui.ReplySplitView); ok {
		return rs.Composer()
	}
	return nil
}

func (m *Model) applySpellcheckOptions(c *tui.Composer) {
	if c == nil || m.config == nil {
		return
	}
	c.SetSpellcheckOptions(m.config.DisableSpellcheck, m.config.DisableSpellSuggestions)
}

// resolveProvider runs inside the search command, so creating a provider
// here (JMAP authenticates over the network) never blocks the UI goroutine.
func (m *Model) resolveProvider(acct *config.Account) backend.Provider {
	if acct == nil {
		return nil
	}
	m.providersMu.RLock()
	p := m.providers[acct.ID]
	m.providersMu.RUnlock()
	if p != nil {
		return p
	}
	cp := *acct
	created, err := backend.New(&cp)
	if err != nil {
		log.Printf("backend: failed to create provider for %s: %v", acct.Email, err)
		return nil
	}
	m.providersMu.Lock()
	defer m.providersMu.Unlock()
	if existing := m.providers[acct.ID]; existing != nil {
		_ = created.Close()
		return existing
	}
	m.providers[acct.ID] = created
	return created
}

func (m *Model) Init() tea.Cmd {
	// Ask for the terminal's background color: the selection, hover and
	// border colors are derived from it (see the tea.BackgroundColorMsg
	// case in reconcile).
	cmd := tea.Batch(m.current.Init(), tea.RequestBackgroundColor)
	if m.showLogPanel && m.logCh != nil {
		cmd = tea.Batch(cmd, waitForLogEntry(m.logCh))
	}
	return guardCmd(cmd)
}

func waitForLogEntry(ch <-chan logging.Entry) tea.Cmd {
	return func() tea.Msg {
		entry := <-ch
		return logEntryMsg{entry: entry}
	}
}

// syncUnreadBadge marks the dock badge as stale. The update itself is
// debounced and runs off the UI goroutine (see Update).
func (m *Model) syncUnreadBadge() {
	m.badgeDirty = true
}

// unreadBadgeCmd computes the unread count and updates the badge in the
// background.
func (m *Model) unreadBadgeCmd() tea.Cmd {
	count := notifications.CountUnread(m.store.EmailsByAcct, m.store.FolderEmails)
	loglevel.Debugf("unread badge count: %d", count)
	if runtime.GOOS != goosDarwin {
		return nil
	}
	return func() tea.Msg {
		if err := macos.SetBadge(count); err != nil {
			loglevel.Debugf("set badge: %v", err)
		}
		return nil
	}
}

func (m *Model) currentWindowSize() tea.WindowSizeMsg {
	return tea.WindowSizeMsg{
		Width:  m.width,
		Height: m.contentHeight(),
	}
}

func (m *Model) contentHeight() int {
	height := m.height - m.logPanelHeight()
	if height < 1 {
		return 1
	}
	return height
}

func (m *Model) renderWithLogPanel(content string) string {
	panelHeight := m.logPanelHeight()
	if panelHeight == 0 || m.logPanel == nil {
		return content
	}
	contentHeight := m.contentHeight()
	mainContent := lipgloss.NewStyle().
		MaxHeight(contentHeight).
		Height(contentHeight).
		Render(content)
	m.logPanel.SetSize(m.width, panelHeight)
	return lipgloss.JoinVertical(lipgloss.Left, mainContent, m.logPanel.View())
}

func (m *Model) logPanelHeight() int {
	if !m.showLogPanel || m.height < 12 || m.width < 20 {
		return 0
	}
	if m.height < 20 {
		return 4
	}
	return 7
}

// visibleImages returns the out-of-band images the current screen should
// show. Images are hidden behind modal overlays and under toasts.
func (m *Model) visibleImages() []tui.ScreenImage {
	if m.palette.IsOpen() {
		return nil
	}
	provider, ok := m.current.(tui.ImageProvider)
	if !ok {
		return nil
	}
	images := provider.VisibleImages()
	maxRow := m.contentHeight()
	kept := images[:0:0]
	for _, img := range images {
		if img.Row >= 0 && img.Row+img.Rows <= maxRow {
			kept = append(kept, img)
		}
	}
	for _, r := range m.notificationRects() {
		kept = tui.FilterImagesOutside(kept, r[0], r[1], r[2], r[3])
	}
	return kept
}

// isTypingText reports whether the current view is editing text, in which
// case global single-letter shortcuts (undo, dismiss) must not fire.
func (m *Model) isTypingText() bool {
	view, ok := m.current.(tui.TextTaker)
	return !ok || view.TakesText()
}

// syncUnreadBadgeCmd debounces unread-badge updates; the badge helper is slow
// and must never run on the UI goroutine.
func (m *Model) syncUnreadBadgeCmd() tea.Cmd {
	if runtime.GOOS != goosDarwin && loglevel.Get() < loglevel.LevelDebug {
		return nil
	}
	m.badgeGen++
	gen := m.badgeGen
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return badgeSyncMsg{gen: gen} })
}

func (m *Model) folderName() string {
	if m.folderInbox != nil {
		return m.folderInbox.GetCurrentFolder()
	}
	return emailstore.FolderInbox
}

func (m *Model) updateSubordinates() {
	m.actionManager.UpdateDependencies(emailactions.Dependencies{Service: m.service, Config: m.config})
	m.actionManager.UpdateStore(m.store)
	m.actionManager.SetFolderInbox(m.folderInbox)
	m.pluginBridge.SetConfig(m.config)
	m.pluginBridge.SetFolderInbox(m.folderInbox)
}

// notifyNewMail announces new mail on the desktop.
func (m *Model) notifyNewMail(ev daemonrpc.NewMailEvent) tea.Cmd {
	if m.config == nil {
		return nil
	}
	cfg := *m.config // the UI may edit it while the command runs
	cfg.Accounts = slices.Clone(cfg.Accounts)
	return func() tea.Msg {
		notifications.SendNewMail(&cfg, ev)
		return nil
	}
}

// startService starts the mail service in the background (a seam for tests).
var startService = daemonclient.StartService

// cachedEmailBody looks an email body up in the on-disk cache (a seam for
// tests). It reads a file, so it must not run in Update.
var cachedEmailBody = config.GetCachedEmailBody

// fetchFolderEmails fetches a folder for every account (a seam for tests).
var fetchFolderEmails = fetchcmd.FetchFolderEmailsCmd

// ensureService starts the mail service in the background when there is
// none and returns a command that reports when it is ready. Connecting can
// take seconds (the daemon may have to be started first), so it never runs
// on the UI goroutine; operations issued meanwhile wait inside their
// commands.
func (m *Model) ensureService() tea.Cmd {
	if m.config == nil {
		return nil
	}
	if m.service == nil {
		m.service = startService(m.config)
		m.updateSubordinates()
	}
	svc := m.service
	if starting, ok := svc.(*daemonclient.StartingService); ok && !starting.IsReady() {
		return func() tea.Msg {
			<-starting.Ready()
			return serviceReadyMsg{svc: svc}
		}
	}
	return func() tea.Msg { return serviceReadyMsg{svc: svc} }
}

// serviceReady reports whether the mail service exists and has connected.
func (m *Model) serviceReady() bool {
	if m.service == nil {
		return false
	}
	if starting, ok := m.service.(*daemonclient.StartingService); ok {
		return starting.IsReady()
	}
	return true
}

// syncedFolder returns the list that the daemon cached when it synced the folder
// ev is about. It returns nil if the server has to be asked instead: the cache
// does not hold as many emails as the daemon found (it could not write them, for
// one), or ev names no account, as it stands for events that were lost.
func syncedFolder(ev *daemonrpc.Event) *tui.FolderEmailsFetchedMsg {
	var synced daemonrpc.SyncCompleteEvent
	if ev.Type != daemonrpc.EventSyncComplete || json.Unmarshal(ev.Data, &synced) != nil || synced.AccountID == "" {
		return nil
	}
	emails := slices.DeleteFunc(emailstore.LoadFolderEmailsFromCache(synced.Folder), func(e fetcher.Email) bool {
		return e.AccountID != synced.AccountID
	})
	if len(emails) != synced.EmailCount {
		return nil
	}
	return &tui.FolderEmailsFetchedMsg{FolderName: synced.Folder, AccountID: synced.AccountID, Emails: emails}
}

// listenForServiceEvents waits for the next daemon event of svc.
func listenForServiceEvents(svc daemonclient.Service) tea.Cmd {
	ch := svc.Events()
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return serviceEventMsg{svc: svc, closed: true}
		}
		return serviceEventMsg{svc: svc, event: ev, synced: syncedFolder(ev)}
	}
}

// wantedSubscriptions maps every account that has folder to it. INBOX is
// assumed to exist everywhere, since the folder list may not be cached yet.
func (m *Model) wantedSubscriptions(folder string) map[string]string {
	want := make(map[string]string, len(m.config.Accounts))
	for _, acct := range m.config.Accounts {
		if folder == emailstore.FolderInbox {
			want[acct.ID] = folder
			continue
		}
		if folders, _ := config.GetCachedFolders(acct.ID); slices.Contains(folders, folder) {
			want[acct.ID] = folder
		}
	}
	return want
}

// watchFolder points new-mail notifications at folder: daemon subscriptions
// (applied in a command), or direct IDLE connections without a daemon. It
// does nothing until the service has connected; serviceReadyMsg calls it
// again then.
func (m *Model) watchFolder(folder string) tea.Cmd {
	if m.config == nil || !m.serviceReady() {
		return nil
	}
	want := m.wantedSubscriptions(folder)
	if m.service.IsDaemon() {
		m.subs.set(want)
		return tea.Batch(m.subs.syncCmd(m.service), m.listenForEvents())
	}
	m.idleWatcher.WatchFolders(m.config.Accounts, want)
	return nil
}

// listenForEvents starts the (single) listener for the daemon's events.
func (m *Model) listenForEvents() tea.Cmd {
	if m.eventsListening || !m.serviceReady() || !m.service.IsDaemon() {
		return nil
	}
	listen := listenForServiceEvents(m.service)
	if listen != nil {
		m.eventsListening = true
	}
	return listen
}

// handleDaemonEvent reacts to one event pushed by the daemon.
func (m *Model) handleDaemonEvent(event *daemonrpc.Event) []tea.Cmd {
	var cmds []tea.Cmd
	switch event.Type {
	case daemonrpc.EventNewMail:
		var ev daemonrpc.NewMailEvent
		if err := json.Unmarshal(event.Data, &ev); err == nil {
			// The sync that follows reports the mail and fetches the folder.
			cmds = append(cmds, m.notifyNewMail(ev))
		}
	case daemonrpc.EventSendFailed:
		var ev daemonrpc.SendFailedEvent
		if err := json.Unmarshal(event.Data, &ev); err == nil {
			cmds = append(cmds, m.showErrorCmd(fmt.Sprintf("Email %q was not sent and was kept in Drafts: %s", ev.Subject, ev.Error)))
			if _, ok := m.current.(tui.Choice); ok {
				// Built before the draft was saved, it may not list Drafts.
				cmds = append(cmds, m.setChoiceMenu())
			}
		}
	case daemonrpc.EventSyncComplete:
		var ev daemonrpc.SyncCompleteEvent
		if err := json.Unmarshal(event.Data, &ev); err == nil {
			if m.folderInbox != nil && m.folderInbox.GetCurrentFolder() == ev.Folder {
				cmds = append(cmds, m.fetchFolder(ev.Folder))
			}
		}
	}
	return cmds
}

// cachedBodyCmd answers from the body cache, or else runs fetch. The lookup
// reads a file, so it runs in the command, not in Update.
func (m *Model) cachedBodyCmd(folder string, uid uint32, accountID string, fromCache func(*config.CachedEmailBody, []fetcher.Attachment) tea.Msg, fetch tea.Cmd) tea.Cmd {
	threshold := m.config.GetBodyCacheThreshold()
	return func() tea.Msg {
		if cached := cachedEmailBody(folder, uid, accountID, threshold); cached != nil {
			return fromCache(cached, m.cachedAttachmentsToFetcher(cached.Attachments))
		}
		return fetch()
	}
}

func (m *Model) cachedAttachmentsToFetcher(cached []config.CachedAttachment) []fetcher.Attachment {
	attachments := make([]fetcher.Attachment, 0, len(cached))
	for _, ca := range cached {
		att := fetcher.Attachment{
			Filename:         ca.Filename,
			PartID:           ca.PartID,
			Encoding:         ca.Encoding,
			MIMEType:         ca.MIMEType,
			ContentID:        ca.ContentID,
			Inline:           ca.Inline,
			IsSMIMESignature: ca.IsSMIMESignature,
			SMIMEVerified:    ca.SMIMEVerified,
			IsSMIMEEncrypted: ca.IsSMIMEEncrypted,
			IsPGPSignature:   ca.IsPGPSignature,
			PGPVerified:      ca.PGPVerified,
			IsPGPEncrypted:   ca.IsPGPEncrypted,
			IsCalendarInvite: ca.IsCalendarInvite,
		}
		if ca.IsCalendarInvite && len(ca.CalendarData) > 0 {
			att.Data = ca.CalendarData
		}
		if ca.Inline && len(ca.Data) > 0 {
			att.Data = ca.Data
		}
		attachments = append(attachments, att)
	}
	return attachments
}

func cachedAttachmentToConfig(a fetcher.Attachment) config.CachedAttachment {
	ca := config.CachedAttachment{
		Filename:         a.Filename,
		PartID:           a.PartID,
		Encoding:         a.Encoding,
		MIMEType:         a.MIMEType,
		ContentID:        a.ContentID,
		Inline:           a.Inline,
		IsSMIMESignature: a.IsSMIMESignature,
		SMIMEVerified:    a.SMIMEVerified,
		IsSMIMEEncrypted: a.IsSMIMEEncrypted,
		IsPGPSignature:   a.IsPGPSignature,
		PGPVerified:      a.PGPVerified,
		IsPGPEncrypted:   a.IsPGPEncrypted,
		IsCalendarInvite: a.IsCalendarInvite,
	}
	if a.IsCalendarInvite && len(a.Data) > 0 {
		ca.CalendarData = a.Data
	}
	if a.Inline && len(a.Data) > 0 {
		ca.Data = a.Data
	}
	return ca
}

func (m *Model) cacheEmailBody(folderName string, uid uint32, accountID, body, bodyMIMEType string, attachments []fetcher.Attachment) {
	cachedAttachments := make([]config.CachedAttachment, 0, len(attachments))
	for _, a := range attachments {
		if a.PartID == "" && len(a.Data) > 0 {
			// The files of an encrypted email cannot be downloaded later, and do
			// not belong on the disk.
			return
		}
		cachedAttachments = append(cachedAttachments, cachedAttachmentToConfig(a))
	}
	threshold := m.config.GetBodyCacheThreshold()
	backgroundWrites.Go(func() {
		if err := config.SaveEmailBody(folderName, config.CachedEmailBody{
			UID:          uid,
			AccountID:    accountID,
			Body:         body,
			BodyMIMEType: bodyMIMEType,
			Attachments:  cachedAttachments,
		}, threshold); err != nil {
			loglevel.Debugf("error caching email body for UID %d: %v", uid, err)
		}
	})
}

func (m *Model) pluginFlagCmds() []tea.Cmd {
	return m.pluginBridge.FlagCmds()
}

func (m *Model) pluginNotifyCmd() tea.Cmd {
	return m.pluginBridge.NotifyCmd()
}

func (m *Model) syncPluginStatus() {
	m.pluginBridge.SyncStatus(m.current)
}

func (m *Model) handlePluginKeyBinding(msg tea.KeyPressMsg) tea.Cmd {
	return m.pluginBridge.HandleKeyBinding(msg, m.current, &m.pendingPrompt)
}

func (m *Model) syncPluginKeyBindings() {
	m.pluginBridge.SyncKeyBindings(m.current)
}

func (m *Model) applyPluginFields(composer *tui.Composer) {
	m.pluginBridge.ApplyFields(composer)
}

func (m *Model) startComposerHooks(composer *tui.Composer) {
	m.plugins.CallComposerHook(plugin.HookComposerUpdated, composer.GetBody(), composer.GetSubject(), composer.GetTo(), composer.GetCc(), composer.GetBcc())
	m.syncPluginStatus()
	m.applyPluginFields(composer)
}

// backgroundWrites tracks the cache files written in the background (email
// bodies, folder lists, contacts and drafts), so that tests can wait for them
// before they remove their home directory.
var backgroundWrites sync.WaitGroup

// writing reports whether an email is being written, on screen or behind a
// file picker. What was started before and ends then must not take the screen.
func (m *Model) writing() bool {
	return getCurrentComposer(m.current) != nil || getCurrentComposer(m.previousModel) != nil
}

// saveDraft keeps the email being written in view, if any, as a draft. One that
// was emptied leaves none behind.
func (m *Model) saveDraft(view tea.Model) error {
	composer := getCurrentComposer(view)
	if composer == nil {
		return nil
	}
	err := m.draftSave(composer)()
	if err != nil {
		log.Printf("Error saving draft: %v", err)
	}
	return err
}

// draftSave returns the call that saves the email in composer, as it is now, as
// a draft. It can be made from any goroutine, but saves only once and after the
// one returned before: an autosave that is late must not replace newer text, nor
// bring back the draft of an email that was sent.
func (m *Model) draftSave(composer *tui.Composer) func() error {
	draft, empty, before := composer.ToDraft(), !composer.HasContent(), m.lastDraftSave
	m.lastDraftSave = sync.OnceValue(func() error {
		if before != nil {
			_ = before()
		}
		switch {
		case !empty:
			return config.SaveDraft(draft)
		case config.GetDraft(draft.ID) != nil:
			return config.DeleteDraft(draft.ID)
		}
		return nil
	})
	return m.lastDraftSave
}

// saveDrafts keeps the email being written, on screen or behind a file picker,
// as a draft.
func (m *Model) saveDrafts() {
	_ = m.saveDraft(m.previousModel)
	_ = m.saveDraft(m.current)
}

// scheduleAutosave has a changed email on screen saved as a draft in a while.
func (m *Model) scheduleAutosave() tea.Cmd {
	composer := getCurrentComposer(m.current)
	if m.autosaving || composer == nil || !composer.Unsaved() {
		return nil
	}
	m.autosaving = true
	return tea.Tick(autosaveDelay, func(time.Time) tea.Msg { return autosaveMsg{composer} })
}

// autosave saves the email in composer as a draft in the background, unless it
// has been left or sent meanwhile.
func (m *Model) autosave(composer *tui.Composer) tea.Cmd {
	written := composer == getCurrentComposer(m.current) || composer == getCurrentComposer(m.previousModel)
	if !written || !composer.Unsaved() {
		m.autosaving = false
		return nil
	}
	draft, save := composer.ToDraft(), m.draftSave(composer)
	return func() tea.Msg { return autosavedMsg{composer, draft, save()} }
}

// sendWithDraft wraps sendCmd, which sends the email of a draft: save saves the
// draft first and it stays until the email is sent, so that a failed send never
// loses it. For the same reason an email that cannot be saved is not sent.
func sendWithDraft(draftID string, save func() error, sendCmd tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		if err := save(); err != nil {
			return tui.EmailResultMsg{Err: fmt.Errorf("could not save draft: %w", err)}
		}
		result := sendCmd()
		switch msg := result.(type) {
		case tui.EmailResultMsg:
			msg.InDrafts = true
			return msg
		case tui.EmailQueuedMsg:
			// Without a job the email is already sent. The daemon deletes the
			// drafts of the emails it queues.
			if msg.JobID == "" {
				if err := config.DeleteDraft(draftID); err != nil {
					log.Printf("Error deleting draft after send: %v", err)
				}
			}
		}
		return result
	}
}

func (m *Model) saveContactsAfterSend(msg tui.SendEmailMsg) {
	if msg.To == "" {
		return
	}
	for _, r := range send.SplitEmails(msg.To) {
		name, email := send.ParseEmailAddress(r)
		if err := config.AddContactForAccount(name, email, msg.AccountID); err != nil {
			log.Printf("Error saving contact: %v", err)
		}
	}
}

func (m *Model) sendEmailNotice(msg tui.SendEmailMsg) string {
	if msg.SignPGP {
		if account := m.config.GetAccountByID(msg.AccountID); account != nil && account.PGPKeySource == "yubikey" {
			return "Touch your YubiKey to sign..."
		}
	}
	return "Sending email..."
}

// replyAddresses returns who a reply to email goes to and the From it is sent
// with. A reply to the user's own email goes to the others it was sent to,
// unless its Reply-To names someone else, as contact forms do.
func (m *Model) replyAddresses(email fetcher.Email) (to []string, from string) {
	to = email.ReplyTo
	if len(to) == 0 {
		to = []string{email.From}
	}
	if m.config == nil || !m.config.HasAccounts() {
		return to, ""
	}
	acc := *cmp.Or(m.config.GetAccountByID(email.AccountID), m.config.GetFirstAccount())

	sendAs := fetcher.CatchAllAddress(email.To, &acc)
	name, author := send.ParseEmailAddress(email.From)
	alias := fetcher.CatchAllAddress([]string{author}, &acc)
	// An address on a catch-all domain can still be someone else's, who must
	// get the reply: it counts as the user's only under the account's name.
	if fetcher.IsOwnAddress(author, &acc) || alias != "" && strings.Trim(name, `"`) == acc.Name {
		others := func(addrs []string) []string {
			return slices.DeleteFunc(slices.Clone(addrs), func(addr string) bool {
				return addr == "" || strings.EqualFold(addr, author) || fetcher.IsOwnAddress(addr, &acc)
			})
		}
		if sentTo := others(email.To); len(sentTo) > 0 && len(others(email.ReplyTo)) == 0 {
			to, sendAs = sentTo, alias
		}
	}
	acc.SendAsEmail = cmp.Or(sendAs, acc.SendAsEmail)
	return to, acc.FormatFromHeader()
}

func (m *Model) shutdownService() {
	m.idleWatcher.StopAll()
	m.inboxOpen = false
	if m.service != nil {
		// Close does not block (a service still starting is closed once it
		// is ready). Drop it so a later shutdown doesn't close it twice and
		// re-entering the inbox builds a fresh one.
		m.service.Close() //nolint:errcheck,gosec
		m.service = nil
	}
	// The subscriptions and event stream belonged to the closed connection;
	// in-flight commands still hold the old tracker, so replace it instead
	// of waiting on them.
	m.subs = newFolderSubscriptions()
	m.eventsListening = false
}

func (m *Model) runOAuth2Flow(account config.Account) tea.Cmd {
	ch := make(chan tea.Msg, 16)
	m.oauthCh = ch
	go func() {
		err := config.RunOAuth2Flow(account.Email, account.ServiceProvider, "", "", func(line string) {
			ch <- tui.OAuth2ProgressMsg{Line: line}
		})
		ch <- tui.OAuth2CompleteMsg{Email: account.Email, Err: err}
	}()
	return waitForOAuthMsg(ch)
}

func waitForOAuthMsg(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// reloadService makes the mail service (daemon or direct) reload the config
// from disk, off the UI goroutine, and drops providers and connections that
// have the old account settings.
func (m *Model) reloadService() {
	m.providersMu.Lock()
	m.providers = make(map[string]backend.Provider)
	m.providersMu.Unlock()
	fetcher.CloseConnections()
	if svc := m.service; svc != nil {
		go func() {
			if err := svc.ReloadConfig(); err != nil {
				log.Printf("config reload: %v", err)
			}
		}()
	} else {
		m.daemonMayBeStale = true
	}
	// Without the daemon, IDLE runs here on a copy of the old settings.
	if m.inboxOpen && m.folderInbox != nil && m.serviceReady() && !m.service.IsDaemon() {
		m.watchFolder(m.folderInbox.GetCurrentFolder()) // direct mode returns no command
	}
}

func (m *Model) afterConfigSaved() {
	m.reloadService()
	if m.folderInbox != nil {
		m.folderInbox.SetDateFormat(m.config.GetDateFormat())
		m.folderInbox.SetDetailedDates(m.config.EnableDetailedDates)
		m.folderInbox.SetDefaultThreaded(m.config.EnableThreaded)
		m.folderInbox.SetDisableImages(m.config.DisableImages)
		m.folderInbox.SetAutoLoadRemoteImages(m.config.AutoLoadRemoteImages)
		m.folderInbox.SetSplitOrientation(m.config.GetSplitPaneOrientation())
	}
	m.updateSubordinates()
}

func (m *Model) afterLanguageChanged() {
	switch current := m.current.(type) {
	case *tui.Composer, *tui.Inbox, *tui.FolderInbox:
		m.current = m.newHomeMenu()
	case *tui.Settings:
		// Rebuild with the new language but stay on the same page.
		state := current.GetState()
		s := m.newSettings()
		s.RestoreState(state)
		m.current = s
	default:
		m.current = m.newSettings()
	}
	m.current, _ = m.current.Update(m.currentWindowSize())
}

func (m *Model) deleteAccount(accountID string) error {
	if m.config == nil {
		return nil
	}
	var saveErr error
	if m.config.RemoveAccount(accountID) {
		if err := config.CleanupAccountCache(accountID); err != nil {
			log.Printf("could not clean account cache: %v", err)
		}
		if err := config.SaveConfig(m.config); err != nil {
			log.Printf("could not save config: %v", err)
			saveErr = err
		}
	}
	m.idleWatcher.Stop(accountID)
	// Providers are bound to account settings; rebuild them so actions on
	// the remaining accounts never reach the wrong server.
	m.reloadService()
	m.store.RemoveAccount(accountID)
	s := m.newSettings()
	s.RestoreState(tui.SettingsState{ActivePane: tui.PaneContent, ActiveCategory: tui.CategoryAccounts})
	m.current = s
	m.current, _ = m.current.Update(m.currentWindowSize())
	m.updateSubordinates()
	return saveErr
}

func (m *Model) loadFolderInboxCache(folderName string) {
	if cached := m.store.FolderEmails[folderName]; len(cached) > 0 {
		m.folderInbox.SetEmails(cached, m.config.Accounts)
	} else if diskCached := m.loadCachedFolder(folderName); len(diskCached) > 0 {
		m.store.FolderEmails[folderName] = diskCached
		m.store.SetFolder(folderName, diskCached)
		m.folderInbox.SetEmails(diskCached, m.config.Accounts)
		// The daemon may have synced the list since the numbers were saved.
		for accountID, unread := range emailstore.CountUnread(diskCached) {
			m.store.SetUnread(accountID, folderName, unread)
		}
	}
}

// loadCachedFolder reads a folder's list from disk without the mail that
// actions removed: a sync may have cached it again since. The mail of accounts
// that have lost the folder is left out too, as no sync takes it off the list.
func (m *Model) loadCachedFolder(folderName string) []fetcher.Email {
	accounts := m.wantedSubscriptions(folderName)
	emails := slices.DeleteFunc(emailstore.LoadFolderEmailsFromCache(folderName), func(e fetcher.Email) bool {
		return accounts[e.AccountID] == ""
	})
	return m.actionManager.FilterPage(folderName, emails)
}

func (m *Model) setFolderInboxDefaults() {
	m.folderInbox.SetDateFormat(m.config.GetDateFormat())
	m.folderInbox.SetDetailedDates(m.config.EnableDetailedDates)
	m.folderInbox.SetDefaultThreaded(m.config.EnableThreaded)
	m.folderInbox.SetDisableImages(m.config.DisableImages)
	m.folderInbox.SetAutoLoadRemoteImages(m.config.AutoLoadRemoteImages)
	m.folderInbox.SetSplitOrientation(m.config.GetSplitPaneOrientation())
}

func (m *Model) setFolderInboxEmails(folderName string, emails []fetcher.Email) {
	m.store.SetFolder(folderName, emails)
	m.folderInbox.SetEmails(emails, m.config.Accounts)
	m.folderInbox.GetInbox().SetFolderName(folderName)
	m.folderInbox.SetLoadingEmails(false)
	m.syncPluginStatus()
	m.syncPluginKeyBindings()
}

// fetchErrorText says, and logs, what failed for which accounts and why.
func (m *Model) fetchErrorText(what string, errs map[string]error) string {
	reasons := make([]string, 0, len(errs))
	for accountID, err := range errs {
		name := accountID
		if acc := m.config.GetAccountByID(accountID); acc != nil {
			name = cmp.Or(acc.Email, acc.Name, acc.ID)
		}
		reasons = append(reasons, fmt.Sprintf("%s: %v", name, err))
	}
	slices.Sort(reasons)
	text := fmt.Sprintf("%s for %d account(s): %s", what, len(reasons), strings.Join(reasons, "; "))
	log.Print(text)
	return text
}

// countUnread makes the numbers of unread emails in a folder those of its list,
// once a fetch that began at started has brought all of it. Accounts in failed
// keep theirs. Mail that a move is taking there is not listed yet.
func (m *Model) countUnread(folderName string, started time.Time, failed map[string]error) {
	counts := emailstore.CountUnread(m.store.FolderEmails[folderName])
	for _, account := range m.config.Accounts {
		if _, ok := failed[account.ID]; ok {
			continue
		}
		_, arriving := m.actionManager.HeldUnread(account.ID, folderName, started)
		m.store.SetUnread(account.ID, folderName, counts[account.ID]+arriving)
	}
}

// takeServerUnread takes over the numbers of unread emails that the mail server
// gave for an account's folders. It did not know yet what the user is removing.
func (m *Model) takeServerUnread(accountID string, folders []fetcher.Folder, asked time.Time) {
	account := m.config.GetAccountByID(accountID)
	if account == nil || account.Protocol == "maildir" || account.Protocol == "pop3" {
		return // removed meanwhile, or its folders come without numbers
	}
	counts := make(map[string]int, len(folders))
	for _, f := range folders {
		leaving, arriving := m.actionManager.HeldUnread(accountID, f.Name, asked)
		counts[f.Name] = max(0, int(f.Unread)-leaving+arriving)
	}
	m.store.SetAccountUnread(accountID, counts, asked)
}

// fetchFolder fetches a folder unless one is already running for it, in which
// case it only notes that another is wanted: folderFetched starts it once the
// running one returns. So at most one fetch (one connection per account)
// runs per folder and one waits behind it, however many events ask for it.
func (m *Model) fetchFolder(folderName string) tea.Cmd {
	if m.fetchStarted == nil {
		m.fetchStarted = make(map[string]time.Time)
		m.fetchWanted = make(map[string]bool)
		m.fetchedAt = make(map[string]time.Time)
		m.fetchQuietly = make(map[string]bool)
	}
	if started, running := m.fetchStarted[folderName]; running && time.Since(started) < fetchStaleAfter {
		m.fetchWanted[folderName] = true
		return nil
	}
	delete(m.fetchWanted, folderName)
	delete(m.fetchQuietly, folderName)
	m.fetchStarted[folderName] = time.Now()
	m.fetchedAt[folderName] = wallClock()
	return fetchFolderEmails(m.config, folderName)
}

// folderFetched marks the fetch of a folder as returned and starts the one
// asked for meanwhile, if any.
func (m *Model) folderFetched(folderName string) tea.Cmd {
	delete(m.fetchStarted, folderName)
	if !m.fetchWanted[folderName] {
		return nil
	}
	return m.fetchFolder(folderName)
}

func (m *Model) refreshFolderEmails(folderName string) tea.Cmd {
	m.folderInbox.SetRefreshing(true)
	return m.fetchFolder(folderName)
}

func (m *Model) fetchCurrentFolderEmails(folderName string) tea.Cmd {
	// An empty list may only mean that the folder could not be fetched.
	if cached := m.store.FolderEmails[folderName]; len(cached) > 0 {
		m.setFolderInboxEmails(folderName, cached)
		var fetch tea.Cmd
		if wallClock().Sub(m.fetchedAt[folderName]) >= folderFreshFor {
			fetch = m.fetchFolder(folderName)
		}
		return tea.Batch(fetch, m.folderInbox.ContinueUnreadFetch(), m.pluginNotifyCmd())
	}
	if diskCached := m.loadCachedFolder(folderName); len(diskCached) > 0 {
		m.store.FolderEmails[folderName] = diskCached
		m.setFolderInboxEmails(folderName, diskCached)
		return tea.Batch(m.fetchFolder(folderName), m.pluginNotifyCmd())
	}
	m.folderInbox.SetLoadingEmails(true)
	return tea.Batch(m.fetchFolder(folderName), m.pluginNotifyCmd())
}

func (m *Model) markEmailReadAndQueue(accountID string, uid uint32, folder string, skip bool) tea.Cmd {
	if skip {
		return nil
	}
	m.store.MarkEmailAsReadInStores(uid, accountID, folder)
	listCmd := m.markInboxRowRead(uid, accountID)
	account := m.config.GetAccountByID(accountID)
	if account != nil {
		return tea.Batch(listCmd, fetchcmd.MarkEmailAsReadCmd(account, uid, accountID, folder))
	}
	return listCmd
}

// markInboxRowRead marks an opened email read in the mail screen's list as
// well, which builds its rows from its own copy of the emails, so the row
// stops looking unread without waiting for the folder to be fetched again.
// The command it returns refills the unread-only view if the row left it.
func (m *Model) markInboxRowRead(uid uint32, accountID string) tea.Cmd {
	if m.folderInbox == nil {
		return nil
	}
	return m.folderInbox.MarkEmailAsRead(uid, accountID)
}

func (m *Model) maybeYubiKeyNotification(accountID string, attachments []fetcher.Attachment) tea.Cmd {
	if acct := m.config.GetAccountByID(accountID); acct != nil && acct.PGPKeySource == "yubikey" {
		for _, att := range attachments {
			if att.Filename == "pgp-status.internal" && att.IsPGPEncrypted {
				return m.showErrorCmd("Email decrypted with YubiKey")
			}
		}
	}
	return nil
}

func (m *Model) updateConfigFromCredentials(msg tui.Credentials) {
	fetchEmails := []string{""}
	if msg.FetchEmail != "" {
		fetchEmails = fetchEmails[:0]
		for fe := range strings.SplitSeq(msg.FetchEmail, ",") {
			if trimmed := strings.TrimSpace(fe); trimmed != "" {
				fetchEmails = append(fetchEmails, trimmed)
			}
		}
		if len(fetchEmails) == 0 {
			fetchEmails = []string{""}
		}
	}

	if m.config == nil {
		m.config = &config.Config{}
	}

	if login, ok := m.current.(*tui.Login); ok && login.IsEditMode() {
		if account := m.config.GetAccountByID(login.GetAccountID()); account != nil {
			applyCredentials(account, msg, fetchEmails[0])
		}
	} else {
		for _, fe := range fetchEmails {
			account := config.Account{ID: uuid.New().String(), SC: &config.SessionCache{}}
			applyCredentials(&account, msg, fe)
			m.config.AddAccount(account)
		}
	}
}

// applyCredentials sets what the sign-in form asked for and nothing else, so
// that editing an account keeps the settings the form does not show.
func applyCredentials(account *config.Account, msg tui.Credentials, fetchEmail string) {
	account.Name = msg.Name
	account.Email = msg.Host
	account.SMTPUsername = msg.SMTPUsername
	account.ServiceProvider = msg.Provider
	account.FetchEmail = cmp.Or(fetchEmail, msg.Host)
	account.SendAsEmail = msg.SendAsEmail
	account.CatchAll = msg.CatchAll
	account.AuthMethod = msg.AuthMethod
	account.Protocol = msg.Protocol
	account.JMAPEndpoint = msg.JMAPEndpoint
	account.MaildirPath = msg.MaildirPath
	if msg.Protocol == "pop3" {
		account.POP3Server = msg.POP3Server
		account.POP3Port = msg.POP3Port
	}
	if msg.Provider == "custom" {
		account.IMAPServer = msg.IMAPServer
		account.IMAPPort = msg.IMAPPort
	}
	if msg.Provider == "custom" || msg.Protocol == "pop3" || msg.Protocol == "maildir" {
		account.SMTPServer = msg.SMTPServer
		account.SMTPPort = msg.SMTPPort
		account.Insecure = msg.Insecure
	}
	// The form never shows the passwords: blank keeps them. A typed one takes
	// the place of pass_cmd, whose password is used for SMTP as well.
	if msg.Password != "" {
		account.Password = msg.Password
		account.PassCmd = ""
	}
	if msg.SMTPPassword != "" && account.PassCmd == "" {
		account.SMTPPassword = msg.SMTPPassword
	}
}

func (m *Model) SetPasswordPrompt() {
	m.current = tui.NewPasswordPrompt()
}

func (m *Model) SetPlugins(plugins *plugin.Manager) {
	m.plugins = plugins
	m.pluginBridge.SetPlugins(plugins)
}

func (m *Model) SetLogPanel(logger *logging.Buffer) {
	m.showLogPanel = true
	m.logCh = logger.Subscribe()
	m.logPanel = tui.NewLogPanel(logger)
}

func (m *Model) Config() *config.Config {
	return m.config
}

func (m *Model) FolderInbox() *tui.FolderInbox {
	return m.folderInbox
}

func (m *Model) sendEmailDependencies() *send.Dependencies {
	return &send.Dependencies{Service: m.service, Config: m.config}
}

func (m *Model) batchActionCmd() tea.Cmd {
	if m.actionManager.IsPending() {
		return m.actionManager.FlushPendingAction()
	}
	return nil
}

// updateCurrentWindowSize sizes the current view. An email then may have to
// draw its images, with a command that reconcile sends.
func (m *Model) updateCurrentWindowSize() {
	var cmd tea.Cmd
	m.current, cmd = m.current.Update(m.currentWindowSize())
	m.sizeCmd = tea.Batch(m.sizeCmd, cmd)
}

// setChoiceMenu shows a new home screen at the current size. It is hovered
// where the pointer rests right away: reconcile does that only for a view of
// another type or identity (see viewChanged), and a home screen replacing the
// one on screen (the palette's "Main menu", a send result arriving there) is
// neither, so it would otherwise lose the hover and the hand pointer.
func (m *Model) setChoiceMenu() tea.Cmd {
	m.current = m.newHomeMenu()
	m.updateCurrentWindowSize()
	m.rehover()
	return m.current.Init()
}

// goHome shows the home screen once something in the background is done,
// unless an email is being written by then.
func (m *Model) goHome() tea.Cmd {
	if m.writing() {
		return nil
	}
	return m.setChoiceMenu()
}

// newHomeMenu builds the home screen with the signed-in accounts under its
// logo. Every way to the home screen goes through it, so that line is never
// missing.
func (m *Model) newHomeMenu() tui.Choice {
	home := tui.NewChoice()
	if m.config != nil {
		home.SetAccounts(m.config.Accounts)
	}
	return home
}

// restoreView goes back from a file picker to the screen it covers. macOS has
// pickers of its own, which cover none.
func (m *Model) restoreView() {
	switch m.current.(type) {
	case *tui.FilePicker, *tui.SaveFilePicker:
		m.current, m.previousModel = m.previousModel, nil
	}
}

// Update handles all incoming Bubble Tea messages and orchestrates the TUI.
// After every message it reconciles out-of-band images with the new screen
// and schedules background chores that the handlers flagged. Pointer moves
// without a button take a fast path instead (see hover). A key pressed by
// clicking a key hint (tui.HintPressMsg) is handled as that key, except
// that it leaves the pointer and the hover alone (see notePointer and
// reconcile).
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer logPanic("update")
	m.reuseView = false
	m.noteInput(msg)
	if cmd, ok := m.pointerShapes.Written(msg); ok {
		// The terminal received a pointer shape: nothing else changed.
		m.reuseView = true
		return m, guardCmd(cmd)
	}
	if motion, ok := msg.(tea.MouseMotionMsg); ok && motion.Button == tea.MouseNone {
		return m, guardCmd(m.hover(motion.X, motion.Y))
	}
	m.notePointer(msg)
	model, cmd := m.reconcile(msg)
	return model, guardCmd(cmd)
}

// reconcile runs update and then reconciles out-of-band images with the new
// screen and schedules the background chores the handlers flagged. A key
// pressed by clicking a key hint goes through update as the key itself, so
// the root's own keys (the command palette, quitting), plugin key bindings
// and the current view handle it exactly as typed; the pointer stayed
// where it was, so afterwards what lies under it in the changed screen
// lights up.
func (m *Model) reconcile(msg tea.Msg) (tea.Model, tea.Cmd) {
	hint, clicked := msg.(tui.HintPressMsg)
	if clicked {
		msg = hint.Key
	}
	var pre tea.Cmd
	switch msg := msg.(type) {
	case tui.GraphicsPaintMsg:
		return m, m.graphics.Paint(msg)
	case tui.GraphicsRetryMsg:
		m.graphics.Retry()
		if m.quitting {
			return m, nil
		}
		return m, m.graphics.Sync(m.visibleImages())
	case tea.FocusMsg:
		// Reported inside tmux, when a terminal attaches (it holds none of
		// the images, and may support different ones) or, with tmux's
		// focus-events on, when matcha's window is shown again.
		view.RefreshImageDetection()
		m.graphics.ResendPlaceholders()
		if m.quitting {
			return m, nil
		}
		return m, tea.Batch(
			m.graphics.Sync(m.visibleImages()),
			func() tea.Msg { return tui.ImageProtocolChangedMsg{} },
		)
	case tea.BlurMsg:
		return m, nil // focus is only reported for the images
	case tea.BackgroundColorMsg:
		// The terminal answered Init's query: derive the selection, hover
		// and border colors from its real background.
		tui.SetTerminalBackground(msg.Color, msg.IsDark())
		tui.RebuildStyles()
		return m, nil
	case tea.ColorProfileMsg:
		// Sent at startup: on terminals with a limited palette the derived
		// colors are picked from that palette.
		tui.SetColorProfile(msg.Profile)
		tui.RebuildStyles()
		return m, nil
	case badgeSyncMsg:
		if msg.gen != m.badgeGen {
			return m, nil
		}
		return m, m.unreadBadgeCmd()
	case tea.WindowSizeMsg:
		// The renderer repaints everything after a resize.
		pre = m.graphics.Reset(false)
	case tui.EditorFinishedMsg, tui.PatchApplyResultMsg:
		// An external program had the terminal; uploaded images may be gone.
		pre = m.graphics.Reset(true)
	}

	previous, paletteOpen, onToast := m.current, m.palette.IsOpen(), m.pointerOnToast()
	model, cmd := m.update(msg)
	if _, loading := m.current.(tui.Status); !loading {
		m.opening = emailRef{}
	}

	cmds := []tea.Cmd{pre, cmd, m.sizeCmd}
	m.sizeCmd = nil
	switch {
	case viewChanged(previous, m.current):
		if m.width > 0 {
			// Views only receive resize events while they are active; one
			// that comes back (e.g. the folder list after viewing an email)
			// may still be laid out for an older terminal size.
			var sizeCmd tea.Cmd
			m.current, sizeCmd = m.current.Update(m.currentWindowSize())
			cmds = append(cmds, sizeCmd)
		}
		leave(previous)
		m.rehover()
	case clicked || m.palette.IsOpen() != paletteOpen:
		m.rehover()
	case m.pointerOnToast() != onToast && !m.buttonHeld:
		// A toast came or went under the pointer. Not while a button is
		// held: hover would end the view's drag, and the next move with
		// the button up hovers the view anyway.
		m.rehover()
	}
	if m.badgeDirty {
		m.badgeDirty = false
		cmds = append(cmds, m.syncUnreadBadgeCmd())
	}
	cmds = append(cmds, m.prefetchNext())
	if !m.quitting {
		// After quitCmd removed the images, placing them again would leave
		// them drawn on the user's shell.
		cmds = append(cmds, m.graphics.Sync(m.visibleImages()), m.pointerShapeCmd(), m.scheduleAutosave())
	}
	return model, tea.Batch(cmds...)
}

// quitCmd quits the program. Kitty images on screen are removed and a
// changed mouse pointer is restored first, and the quit waits one frame so
// that output reaches the terminal (the program does not flush pending
// output when it shuts down). Called again, it returns the same command: the
// painter has forgotten the images by then, and the first command may be
// queued behind a pending action.
func (m *Model) quitCmd() tea.Cmd {
	if m.finalQuit != nil {
		return m.finalQuit
	}
	m.quitting = true
	m.finalQuit = tea.Quit
	var cleanup []tea.Cmd
	if clearImages := m.graphics.Shutdown(); clearImages != nil {
		cleanup = append(cleanup, clearImages)
	}
	if resetPointer := m.pointerShapes.Reset(); resetPointer != nil {
		cleanup = append(cleanup, resetPointer)
	}
	if len(cleanup) > 0 {
		wait := tea.Tick(50*time.Millisecond, func(time.Time) tea.Msg { return tea.QuitMsg{} })
		m.finalQuit = tea.Sequence(append(cleanup, wait)...)
	}
	return m.finalQuit
}

// trackSend records an email as in flight until sendCmd reports back.
func (m *Model) trackSend(screen tea.Model, sendCmd tea.Cmd) tea.Cmd {
	m.nextSendID++
	id := m.nextSendID
	if m.sendsInFlight == nil {
		m.sendsInFlight = make(map[uint64]sendInFlight)
	}
	once := sync.OnceValue(sendCmd)
	m.sendsInFlight[id] = sendInFlight{screen: screen, send: once}
	return func() tea.Msg { return sendFinishedMsg{id: id, result: once()} }
}

// sendFailed says why an email did not go out and brings the screen it was
// sent from back, so nothing typed is lost. If another email is being written
// by now, that one stays: the failed one is in Drafts.
func (m *Model) sendFailed(screen tea.Model, failed tui.EmailResultMsg) tea.Cmd {
	log.Printf("Failed to send email: %v", failed.Err)
	m.sendNotice = ""
	notice := fmt.Sprintf("Failed to send: %v", failed.Err)
	if failed.InDrafts {
		notice = fmt.Sprintf("Failed to send, the email was kept in Drafts: %v", failed.Err)
	}
	if screen != nil && (!m.writing() || !failed.InDrafts) {
		m.saveDrafts()
		m.current = screen
		m.updateCurrentWindowSize()
	}
	return m.showErrorCmd(notice)
}

// requestQuit quits, unless emails are still being handed to the mail
// service: closing it then would lose them, so the quit waits for them (up
// to quitSendWait). Asking again quits at once and keeps them as drafts.
func (m *Model) requestQuit() tea.Cmd {
	if m.quitting || m.quitAfterSend {
		// Asked again while quitting (a server may not answer): exit now,
		// keeping what is being written or sent (draft ids are stable, so this
		// updates the same drafts).
		m.quitNow = true
		m.saveUnsentDrafts()
		m.saveDrafts()
		return m.quitCmd()
	}
	if len(m.sendsInFlight) > 0 {
		m.quitAfterSend = true
		m.quitWaitGen++
		gen := m.quitWaitGen
		m.palette.Close()
		m.sendNotice = "Finishing sending before quitting… (ctrl+c again to quit now)"
		// A removal in its undo window starts right away: asking again would
		// quit without it.
		return tea.Batch(m.batchActionCmd(), tea.Tick(quitSendWait, func(time.Time) tea.Msg { return quitWaitExpiredMsg{gen: gen} }))
	}
	return m.quit()
}

// saveUnsentDrafts keeps emails that are still in flight as drafts.
func (m *Model) saveUnsentDrafts() {
	for id, email := range m.sendsInFlight {
		_ = m.saveDraft(email.screen)
		delete(m.sendsInFlight, id)
	}
}

// quit saves the message being written and quits once the removals that are not
// done have ended. The mail service stays open for them: closing it would make
// those still to start wait for those under way.
func (m *Model) quit() tea.Cmd {
	m.saveDrafts()
	removals := tea.Batch(m.actionManager.Flush()...)
	if removals != nil {
		m.actionManager.ActionNotice = "Finishing removals before quitting… (ctrl+c again to quit now)"
	}
	return tea.Sequence(removals, m.quitCmd())
}

// finishWait bounds how long Finish waits for the mail server. It is a
// variable so tests can shorten it.
var finishWait = 5 * time.Second

// Finish completes what the user started. Call it once the program has ended,
// whatever ended it: a quit, a signal, the terminal closing or a crash. It
// saves the email being written and, unless the user asked to quit now, waits
// for the removals that are not done and for the emails being sent. It writes
// nothing to the terminal, which may be gone.
func (m *Model) Finish() {
	m.saveDrafts()
	if m.quitNow {
		return
	}
	calls := m.actionManager.Flush()
	for _, email := range m.sendsInFlight {
		calls = append(calls, email.send)
	}

	var running sync.WaitGroup
	for _, call := range calls {
		running.Go(func() {
			defer func() { _ = recover() }() // the crash that ended the program
			if done, ok := call().(tui.BatchEmailActionDoneMsg); ok && done.Err != nil {
				log.Printf("Batch %s failed: %v", done.Action, done.Err)
			}
		})
	}
	finished := make(chan struct{})
	go func() {
		running.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(finishWait):
		log.Print("quit before the mail server had answered")
	}
}

// viewChanged reports whether the active view is a different model. Views
// are compared by identity; value-type views (like the status screen) are
// treated as unchanged, as comparing them could panic and they do not lay
// themselves out.
func viewChanged(a, b tea.Model) bool {
	if a == nil || b == nil {
		return (a == nil) != (b == nil)
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return true
	}
	if ta.Kind() != reflect.Pointer {
		return false
	}
	return reflect.ValueOf(a).Pointer() != reflect.ValueOf(b).Pointer()
}

// selfRouted reports messages whose handler in update decides whether and
// where to deliver them. Passing them to the current view first as well
// would apply them twice (an appended page listed twice, a preview rendered
// twice) and bypass the handler's checks (a body from another folder shown).
func selfRouted(msg tea.Msg) bool {
	switch msg.(type) {
	case tui.PreviewBodyFetchedMsg, tui.FolderEmailsFetchedMsg, tui.FolderEmailsAppendedMsg, tui.SearchResultsMsg:
		return true
	}
	return false
}

// updateParkedViews hands msg, the result of an image load, to the
// views kept off screen to come back: the one behind a file picker
// (previousModel), those of emails that may still fail to send or be undone,
// and the folder screen, whose split preview may be loading, behind another
// screen. Otherwise only the current view gets it, and a view that missed the
// result of its load would say its remote images are loading forever and
// refuse to load them again. A view takes only the result of the load it
// started last, so the others ignore it.
func (m *Model) updateParkedViews(msg tea.Msg) tea.Cmd {
	parked := []tea.Model{m.previousModel, m.sentFrom}
	for _, email := range m.sendsInFlight {
		parked = append(parked, email.screen)
	}
	if m.folderInbox != nil && viewChanged(m.folderInbox, m.previousModel) {
		parked = append(parked, m.folderInbox)
	}
	var cmds []tea.Cmd
	for _, view := range parked {
		if view != nil && viewChanged(view, m.current) {
			_, cmd := view.Update(msg)
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// update is the message handler behind Update.
func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) { //nolint:gocyclo
	var cmd tea.Cmd
	var cmds []tea.Cmd

	if _, ok := msg.(logEntryMsg); ok {
		return m, waitForLogEntry(m.logCh)
	}

	// Toasts are drawn over everything, the palette included: a click on
	// one is theirs.
	if click, ok := msg.(tea.MouseClickMsg); ok {
		if toastCmd, onToast := m.clickToast(click); onToast {
			return m, toastCmd
		}
	}

	if msg, ok := msg.(tea.WindowSizeMsg); ok {
		m.width = msg.Width
		m.height = msg.Height
		m.palette.UpdateSize(m.width, m.contentHeight())
		m.current, cmd = m.current.Update(m.currentWindowSize())
		return m, cmd
	}

	if m.palette.IsOpen() {
		if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
			k := keyMsg.String()
			switch {
			case isPaletteQuitKey(k): // includes ctrl+c
				return m, m.requestQuit()
			case k == config.Keybinds.Global.Cancel:
				m.palette.Close()
				return m, nil
			case k == "enter":
				actionCmd := m.palette.HandleKey(keyMsg)
				m.palette.Close()
				return m, actionCmd
			default:
				return m, m.palette.HandleKey(keyMsg)
			}
		}
		// The palette is modal: mouse events and pasted text never reach the
		// view below.
		switch msg := msg.(type) {
		case tea.MouseMsg:
			return m, m.palette.HandleMouse(msg)
		case tea.PasteMsg:
			return m, m.palette.Update(msg)
		}
	} else if keyMsg, ok := msg.(tea.KeyPressMsg); ok &&
		config.Keybinds.Global.CommandPalette != "" &&
		keyMsg.String() == config.Keybinds.Global.CommandPalette &&
		palette.Allowed(m.current) {
		cmd := m.palette.Open(palette.BuildCommands(m.current, m.folderInbox, m.config), m.width, m.contentHeight())
		return m, cmd
	}

	// Judge the screen before it handles the key: Update may close an
	// overlay or switch screens.
	quitScreenOK, cancelScreenOK, cancelCloses := true, true, false
	if _, ok := msg.(tea.KeyPressMsg); ok {
		quitScreenOK = quitKeyAllowed(m.current)
		cancelScreenOK = cancelKeyAllowed(m.current)
		if screen, ok := m.current.(interface{ CancelCloses() bool }); ok {
			cancelCloses = screen.CancelCloses()
		}
	}

	if keyMsg, ok := msg.(tea.KeyPressMsg); ok && keyMsg.String() == "ctrl+c" {
		// Quit here rather than in the view: views answer ctrl+c with
		// tea.Quit, which would exit before drafts, pending actions and
		// in-flight sends are taken care of.
		return m, m.requestQuit()
	}

	if !selfRouted(msg) {
		m.current, cmd = m.current.Update(msg)
		cmds = append(cmds, cmd)
	}
	if tui.IsImagesResult(msg) {
		cmds = append(cmds, m.updateParkedViews(msg))
	}

	if keyMsg, isKey := msg.(tea.KeyPressMsg); isKey && m.plugins != nil {
		composer := getCurrentComposer(m.current)
		if composer != nil {
			m.startComposerHooks(composer)
		}
		// No plugin key runs while text is typed, but for the composer's own
		// ones that type nothing.
		if !m.isTypingText() || (composer != nil && !tui.IsTypeableKey(keyMsg.String())) {
			if bindingCmd := m.handlePluginKeyBinding(keyMsg); bindingCmd != nil {
				cmds = append(cmds, bindingCmd)
			}
		}
	}

	switch msg.(type) {
	case tui.GoToInboxMsg, tui.GoToSendMsg, tui.GoToDraftsMsg, tui.GoToMarketplaceMsg, tui.GoToSettingsMsg, tui.GoToChoiceMenuMsg:
		// The command palette goes there from the composer as well.
		if err := m.saveDraft(m.current); err != nil {
			return m, m.showErrorCmd(fmt.Sprintf("Could not save draft: %v", err))
		}
	}

	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		typing := m.isTypingText()
		if !typing && m.showErrorNotif && msg.String() == config.Keybinds.Global.DismissNotification {
			m.showErrorNotif = false
			return m, tea.Batch(cmds...)
		}
		if !typing && m.showPluginNotif && msg.String() == config.Keybinds.Global.DismissNotification {
			m.showPluginNotif = false
			return m, tea.Batch(cmds...)
		}
		if !typing && msg.String() == config.Keybinds.Composer.UndoSend {
			if m.actionManager.IsPending() {
				m.actionManager.RestorePendingAction()
				return m, tea.Batch(cmds...)
			}
			if m.pendingJobID != "" {
				return m, m.undoSendCmd()
			}
			if m.actionManager.RestoreWaiting() {
				return m, tea.Batch(cmds...)
			}
		}
		if isQuitKey(msg.String(), quitScreenOK) {
			return m, m.requestQuit()
		}
		if isCancelKey(msg.String(), cancelScreenOK) {
			switch m.current.(type) {
			case tui.Status:
				if m.opening != (emailRef{}) && m.folderInbox != nil {
					m.current = m.folderInbox
				}
			case *tui.FolderInbox, *tui.Inbox, *tui.Login:
				if cancelCloses {
					return m, tea.Batch(cmds...)
				}
				m.shutdownService()
				return m, m.setChoiceMenu()
			}
		}

	case tui.BackToInboxMsg:
		if m.folderInbox != nil {
			m.current = m.folderInbox
		} else {
			return m, m.setChoiceMenu()
		}
		return m, nil

	case tui.BackToMailboxMsg:
		if m.folderInbox != nil {
			m.current = m.folderInbox
			return m, nil
		}
		return m, m.setChoiceMenu()

	case tui.DiscardDraftMsg:
		if err := m.saveDraft(msg.ComposerState); err != nil {
			// Stay in the composer so the text is not lost.
			return m, m.showErrorCmd(fmt.Sprintf("Could not save draft: %v", err))
		}
		return m, m.setChoiceMenu()

	case autosaveMsg:
		return m, m.autosave(msg.composer)

	case autosavedMsg:
		m.autosaving = false
		if msg.err != nil {
			log.Printf("Error saving draft: %v", msg.err)
			return m, nil
		}
		msg.composer.MarkSaved(msg.draft)
		return m, nil

	case tui.OAuth2ProgressMsg:
		if login, ok := m.current.(*tui.Login); ok {
			login.AddOAuthStatus(msg.Line)
		}
		return m, waitForOAuthMsg(m.oauthCh)

	case tui.OAuth2CompleteMsg:
		m.oauthCh = nil
		if msg.Err != nil {
			log.Printf("OAuth2 authorization failed: %v", msg.Err)
			return m, tea.Batch(m.goHome(), m.showErrorCmd(fmt.Sprintf("Authorization failed: %v", msg.Err)))
		}
		return m, m.goHome()

	case tui.Credentials:
		m.updateConfigFromCredentials(msg)
		if err := config.SaveConfig(m.config); err != nil {
			log.Printf("could not save config: %v", err)
			cmd = m.showErrorCmd(tui.SaveErrorText("account", err))
			if !errors.Is(err, config.ErrKeyring) {
				return m, cmd
			}
		}
		m.reloadService()
		lastAccount := m.config.Accounts[len(m.config.Accounts)-1]
		isEdit := false
		if login, ok := m.current.(*tui.Login); ok {
			login.MarkSaved() // an OAuth2 account's form stays open
			isEdit = login.IsEditMode()
			if acc := m.config.GetAccountByID(login.GetAccountID()); acc != nil {
				lastAccount = *acc
			}
		}
		if lastAccount.IsOAuth2() {
			return m, tea.Batch(m.runOAuth2Flow(lastAccount), cmd)
		}
		if isEdit {
			m.current = m.newSettings()
		} else {
			m.current = m.newHomeMenu()
		}
		if msg.SMTPPassword != "" && lastAccount.PassCmd != "" {
			cmd = m.showErrorCmd("The SMTP password was not saved: this account uses pass_cmd")
		}
		m.updateCurrentWindowSize()
		return m, tea.Batch(m.current.Init(), cmd)

	case tui.GoToInboxMsg:
		if m.config == nil || !m.config.HasAccounts() {
			hideTips := false
			if m.config != nil {
				hideTips = m.config.HideTips
			}
			m.current = tui.NewLogin(hideTips)
			return m, m.current.Init()
		}
		seen := make(map[string]bool)
		var cachedFolders []string
		accountFolders := make(map[string][]string)
		for _, acc := range m.config.Accounts {
			folders, unread := config.GetCachedFolders(acc.ID)
			if folders != nil {
				accountFolders[acc.ID] = folders
			}
			if m.store.Unread[acc.ID] == nil {
				m.store.Unread[acc.ID] = unread
			}
			for _, f := range folders {
				if !seen[f] {
					seen[f] = true
					cachedFolders = append(cachedFolders, f)
				}
			}
		}
		if !seen[emailstore.FolderInbox] {
			cachedFolders = append([]string{emailstore.FolderInbox}, cachedFolders...)
		}
		m.folderInbox = tui.NewFolderInbox(cachedFolders, m.config.Accounts)
		for accID, folders := range accountFolders {
			m.folderInbox.SetAccountFolders(accID, folders)
		}
		m.folderInbox.SetUnreadCounts(m.store.Unread)
		m.setFolderInboxDefaults()
		// The service may already run (e.g. after a send from the menu), so
		// ensureService below would not hand the new inbox to the managers.
		m.updateSubordinates()
		m.loadFolderInboxCache(emailstore.FolderInbox)
		m.folderInbox.SetLoadingEmails(len(m.store.FolderEmails[emailstore.FolderInbox]) == 0)
		m.current = m.folderInbox
		m.updateCurrentWindowSize()
		m.inboxOpen = true
		batchCmds := []tea.Cmd{
			m.current.Init(),
			fetchcmd.FetchFoldersCmd(m.config),
			m.fetchFolder(emailstore.FolderInbox),
			// Connecting to the mail service can take seconds; mail loads
			// meanwhile and new-mail notifications start once it is ready.
			m.ensureService(),
		}
		m.autoFetchGen++
		batchCmds = append(batchCmds, m.scheduleAutoFetch())
		if !m.idleListening {
			m.idleListening = true
			batchCmds = append(batchCmds, idledaemon.ListenForIdleUpdates(m.idleUpdates))
		}
		return m, tea.Batch(batchCmds...)

	case autoFetchMsg:
		if msg.gen != m.autoFetchGen || !m.inboxOpen || m.quitting || m.config == nil || m.folderInbox == nil {
			return m, nil // the inbox was left; entering it starts new checks
		}
		return m, tea.Batch(m.autoFetch(), m.scheduleAutoFetch())

	case serviceReadyMsg:
		if msg.svc != m.service {
			return m, nil // shut down while it was starting
		}
		if msg.svc.IsDaemon() && m.daemonMayBeStale {
			// The daemon may predate settings saved while there was no
			// service to tell; make it re-read them from disk.
			m.daemonMayBeStale = false
			go func() {
				if err := msg.svc.ReloadConfig(); err != nil {
					log.Printf("config reload: %v", err)
				}
			}()
		}
		if m.inboxOpen && m.folderInbox != nil {
			return m, m.watchFolder(m.folderInbox.GetCurrentFolder())
		}
		// No folder to watch (e.g. sending from the menu), but a failed
		// send is still reported through the daemon's events.
		return m, m.listenForEvents()

	case serviceEventMsg:
		if msg.svc != m.service {
			return m, nil // from a service that was shut down
		}
		if msg.closed {
			m.eventsListening = false
			return m, nil
		}
		// The result of a fetch that is running would replace this list, and may
		// be older: another fetch has to follow it.
		_, fetching := m.fetchStarted[m.folderName()]
		if list := msg.synced; list != nil && !fetching && list.FolderName == m.folderName() && m.config.GetAccountByID(list.AccountID) != nil {
			_, cmd := m.update(*list)
			return m, tea.Batch(cmd, listenForServiceEvents(m.service))
		}
		eventCmds := m.handleDaemonEvent(msg.event)
		return m, tea.Batch(append(eventCmds, listenForServiceEvents(m.service))...)

	case tui.FoldersFetchedMsg:
		if m.folderInbox == nil {
			return m, nil
		}
		var folderNames []string
		for _, f := range msg.MergedFolders {
			folderNames = append(folderNames, f.Name)
		}
		// An account whose folders could not be fetched keeps those known so
		// far, at least its INBOX.
		for accID := range msg.Errors {
			known := m.folderInbox.GetAccountFolders(accID)
			if len(known) == 0 {
				known = []string{emailstore.FolderInbox}
			}
			for _, name := range known {
				if !slices.Contains(folderNames, name) {
					folderNames = append(folderNames, name)
				}
			}
		}
		m.folderInbox.SetFolders(folderNames)
		toSave := make(map[string][]string, len(msg.FoldersByAccount))
		for accID, folders := range msg.FoldersByAccount {
			var names []string
			for _, f := range folders {
				names = append(names, f.Name)
			}
			toSave[accID] = names
			m.folderInbox.SetAccountFolders(accID, names)
			m.takeServerUnread(accID, folders, msg.Asked)
		}
		// The folder cache is one shared file: save sequentially, never in
		// concurrent goroutines that overwrite each other.
		backgroundWrites.Go(func() {
			for accID, names := range toSave {
				if err := config.SaveAccountFolders(accID, names, nil); err != nil {
					log.Printf("could not save folder cache for %s: %v", accID, err)
				}
			}
		})
		if len(msg.Errors) > 0 {
			return m, m.showErrorCmd(m.fetchErrorText("Folder fetch failed", msg.Errors))
		}
		return m, nil

	case tui.SwitchFolderMsg:
		if m.config == nil || m.folderInbox == nil || m.folderInbox.GetCurrentFolder() != msg.FolderName {
			return m, nil // the user has moved on: its mail must not be listed under another folder
		}
		watchCmd := m.watchFolder(msg.FolderName)
		if m.plugins != nil {
			m.plugins.CallFolderHook(plugin.HookFolderChanged, msg.FolderName)
			m.syncPluginStatus()
			m.syncPluginKeyBindings()
		}
		return m, tea.Batch(watchCmd, m.fetchCurrentFolderEmails(msg.FolderName))

	case tui.PluginNotifyMsg:
		// A toast over the current view (see toasts.go), not a screen of
		// its own; its timer hides it.
		dur := time.Duration(msg.Duration * float64(time.Second))
		if dur <= 0 {
			dur = 2 * time.Second
		}
		m.pluginToast = pluginToast(msg)
		m.showPluginNotif = true
		m.pluginNotifGen++
		gen := m.pluginNotifGen
		return m, tea.Tick(dur, func(time.Time) tea.Msg { return clearPluginNotifMsg{gen: gen} })

	case tui.PluginPromptSubmitMsg:
		if m.pendingPrompt != nil {
			if composer := getCurrentComposer(m.current); composer != nil {
				composer.HidePluginPrompt()
				m.plugins.ResolvePrompt(m.pendingPrompt, msg.Value)
				m.applyPluginFields(composer)
				m.syncPluginStatus()
			}
			m.pendingPrompt = nil
		}
		return m, nil

	case tui.PluginPromptCancelMsg:
		if composer := getCurrentComposer(m.current); composer != nil {
			composer.HidePluginPrompt()
		}
		m.pendingPrompt = nil
		return m, nil

	case tui.FolderEmailsFetchedMsg:
		started := m.fetchStarted[msg.FolderName]
		quiet := m.fetchQuietly[msg.FolderName]
		if msg.AccountID != "" && m.fetchedAt != nil {
			m.fetchedAt[msg.FolderName] = wallClock() // no need to fetch it from here
		}
		followUp := m.folderFetched(msg.FolderName)
		if m.folderInbox == nil {
			return m, followUp
		}
		unlisted := msg.Errors // the accounts that Emails say nothing about
		if msg.AccountID != "" {
			// The daemon left out what was removed while it made the list.
			started, unlisted = time.Now(), make(map[string]error)
			for _, id := range m.config.GetAccountIDs() {
				if id != msg.AccountID {
					unlisted[id] = errNotSynced
				}
			}
		}
		retryCmd := m.actionManager.Retry(msg.FolderName, msg.Emails, unlisted)
		previous := m.store.FolderEmails[msg.FolderName]
		if len(previous) == 0 {
			previous = m.loadCachedFolder(msg.FolderName)
		}
		// Accounts whose fetch failed keep their known mail instead of vanishing.
		// Mail an action removed stays out while the server may still list it.
		fetched := m.actionManager.FilterFetched(msg.FolderName, msg.Emails, started, unlisted)
		m.store.ApplyMarks(msg.FolderName, fetched, started)
		if msg.AccountID != "" && m.store.Holds(msg.FolderName, msg.AccountID, fetched) {
			m.countUnread(msg.FolderName, started, unlisted)
			return m, retryCmd // as after most syncs
		}
		emails := emailstore.MergeFolderFetch(previous, fetched, unlisted)
		if m.plugins != nil {
			// Only mail that actually arrived, not the whole folder on every refresh.
			isIMAP := func(accountID string) bool {
				account := m.config.GetAccountByID(accountID)
				return account != nil && account.IsIMAP()
			}
			for _, email := range emailstore.NewEmails(previous, fetched, isIMAP) {
				t := m.plugins.EmailToTable(email.UID, email.From, email.To, email.Subject, email.Date, email.IsRead, email.AccountID, msg.FolderName)
				m.plugins.CallHook(plugin.HookEmailReceived, t)
			}
		}
		m.store.FolderEmails[msg.FolderName] = emails
		emailstore.PruneFolderBodies(msg.FolderName, emails, unlisted, m.config.GetAccountIDs())
		m.countUnread(msg.FolderName, started, unlisted)
		var errCmd tea.Cmd
		switch {
		case len(msg.Errors) == 0:
		case quiet:
			log.Printf("automatic fetch of %s: %v", msg.FolderName, msg.Errors)
		default:
			errCmd = m.showFetchErrorCmd(m.fetchErrorText("Showing cached mail: could not refresh "+msg.FolderName, msg.Errors))
		}
		if m.folderInbox.GetCurrentFolder() != msg.FolderName {
			return m, tea.Batch(errCmd, followUp, retryCmd)
		}
		// A plugin may mark every new email: the list is then built once, with
		// the marks, and not again for each of them.
		flagCmds := m.pluginFlagCmds()
		m.setFolderInboxEmails(msg.FolderName, emails)
		m.prefetch.folder = msg.FolderName
		if msg.AccountID == "" {
			m.prefetch.failed = msg.Errors
		} else {
			delete(m.prefetch.failed, msg.AccountID)
		}
		// A fetch queued behind this one ends the refresh when it returns.
		if followUp == nil {
			m.folderInbox.SetRefreshing(false)
		}
		return m, tea.Batch(append(flagCmds, m.pluginNotifyCmd(), errCmd, m.folderInbox.ContinueUnreadFetch(), followUp, retryCmd)...)

	case prefetchedMsg:
		m.prefetched(msg)
		return m, nil

	case tui.FetchFolderMoreEmailsMsg:
		if msg.AccountID == "" || m.config == nil || m.folderInbox == nil || m.folderInbox.GetCurrentFolder() != msg.FolderName {
			return m, nil
		}
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			return m, nil
		}
		limit := uint32(emailstore.PaginationLimit)
		if msg.Limit > 0 {
			limit = msg.Limit
		}
		_, _ = m.folderInbox.Update(tui.FetchingMoreEmailsMsg{FolderName: msg.FolderName})
		return m, fetchcmd.FetchFolderEmailsPaginatedCmd(account, msg.FolderName, limit, msg.Offset)

	case tui.FolderEmailsAppendedMsg:
		if m.folderInbox == nil || m.folderInbox.GetCurrentFolder() != msg.FolderName {
			return m, nil
		}
		// Until the server has removed an email too, the page after the list
		// begins with emails that are listed already, and would count twice.
		msg.Emails = filterUnique(m.store.EmailsByAcct[msg.AccountID], m.actionManager.FilterPage(msg.FolderName, msg.Emails))
		_, fetchCmd := m.folderInbox.Update(msg)
		m.store.AppendToFolder(msg.FolderName, msg.Emails)
		m.syncUnreadBadge()
		return m, fetchCmd

	case tui.MoveEmailToFolderMsg:
		if m.config == nil {
			return m, nil
		}
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			return m, nil
		}
		folderName := cmp.Or(msg.SourceFolder, m.folderName())
		flushCmd := m.batchActionCmd()
		pa, notice := m.actionManager.HandleMoveEmailMsg(msg, folderName)
		return m, tea.Batch(flushCmd, m.actionManager.StartActionGracePeriod(pa, notice))

	case tui.UpdatePreviewMsg:
		if m.folderInbox == nil {
			return m, nil
		}
		folderName := cmp.Or(msg.Folder, m.folderName())
		return m, m.cachedBodyCmd(folderName, msg.UID, msg.AccountID,
			func(cached *config.CachedEmailBody, attachments []fetcher.Attachment) tea.Msg {
				return tui.PreviewBodyFetchedMsg{
					UID:          msg.UID,
					Body:         cached.Body,
					BodyMIMEType: cached.BodyMIMEType,
					Attachments:  attachments,
					AccountID:    msg.AccountID,
					Folder:       folderName,
					Cached:       true,
				}
			},
			fetchcmd.FetchPreviewBodyCmd(m.config, msg.UID, msg.AccountID, folderName))

	case tui.PreviewBodyFetchedMsg:
		previewFolder := cmp.Or(msg.Folder, m.folderName())
		if msg.Err != nil {
			log.Printf("preview body fetch error for UID %d: %v", msg.UID, msg.Err)
			if m.folderInbox != nil && previewFolder == m.folderName() {
				m.folderInbox.Update(msg)
			}
			return m, m.showErrorCmd(msg.Err.Error())
		}
		if m.folderInbox == nil {
			return m, nil
		}
		if previewFolder != m.folderName() {
			// The user switched folders while this loaded: UIDs are per
			// folder, so it must not be shown (or cached) as the new folder's.
			if strings.TrimSpace(msg.Body) != "" && !msg.Cached {
				m.cacheEmailBody(previewFolder, msg.UID, msg.AccountID, msg.Body, msg.BodyMIMEType, msg.Attachments)
			}
			return m, nil
		}
		if !msg.Cached {
			m.cacheEmailBody(previewFolder, msg.UID, msg.AccountID, msg.Body, msg.BodyMIMEType, msg.Attachments)
		}
		m.current, cmd = m.current.Update(msg)
		return m, cmd

	case tui.CachedEmailsLoadedMsg:
		if m.folderInbox == nil {
			return m, nil
		}
		return m, m.fetchFolder(m.folderInbox.GetCurrentFolder())

	case tui.IdleNewMailMsg:
		notifyCmd := m.notifyNewMail(daemonrpc.NewMailEvent{AccountID: msg.AccountID, Folder: msg.FolderName})
		if m.folderInbox != nil && m.folderInbox.GetCurrentFolder() == msg.FolderName {
			return m, tea.Batch(
				notifyCmd,
				m.fetchFolder(msg.FolderName),
				idledaemon.ListenForIdleUpdates(m.idleUpdates),
			)
		}
		return m, tea.Batch(notifyCmd, idledaemon.ListenForIdleUpdates(m.idleUpdates))

	case tui.DaemonEventMsg:
		// Daemon events arrive as serviceEventMsg; handle a stray one
		// without starting another listener.
		if msg.Event == nil {
			return m, nil
		}
		return m, tea.Batch(m.handleDaemonEvent(msg.Event)...)

	case tui.RequestRefreshMsg:
		if msg.FolderName != "" && m.config != nil {
			return m, m.refreshFolderEmails(msg.FolderName)
		}
		return m, tea.Batch(
			func() tea.Msg { return tui.RefreshingEmailsMsg{Mailbox: msg.Mailbox} },
			fetchcmd.RefreshEmails(m.config, msg.Mailbox, msg.Counts),
		)

	case tui.EmailsRefreshedMsg:
		m.store.MergeRefreshed(msg.EmailsByAccount)
		m.syncUnreadBadge()
		if m.folderInbox != nil {
			m.folderInbox.SetEmails(m.store.Emails, m.config.Accounts)
			m.folderInbox.GetInbox().Update(msg)
		}
		return m, nil

	case tui.AllEmailsFetchedMsg:
		m.store.EmailsByAcct = msg.EmailsByAccount
		m.store.Emails = emailstore.FlattenAndSort(msg.EmailsByAccount)
		m.syncUnreadBadge()
		if m.folderInbox != nil {
			m.folderInbox.SetEmails(m.store.Emails, m.config.Accounts)
			m.folderInbox.SetLoadingEmails(false)
		}
		return m, nil

	case tui.EmailsFetchedMsg:
		if m.store.EmailsByAcct == nil {
			m.store.EmailsByAcct = make(map[string][]fetcher.Email)
		}
		m.store.EmailsByAcct[msg.AccountID] = msg.Emails
		m.store.Emails = emailstore.FlattenAndSort(m.store.EmailsByAcct)
		m.syncUnreadBadge()
		if m.folderInbox != nil {
			m.folderInbox.SetEmails(m.store.Emails, m.config.Accounts)
		}
		return m, nil

	case tui.FetchMoreEmailsMsg:
		if msg.AccountID == "" {
			return m, nil
		}
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			return m, nil
		}
		limit := uint32(emailstore.PaginationLimit)
		if msg.Limit > 0 {
			limit = msg.Limit
		}
		folderName := m.folderName()
		m.current, _ = m.current.Update(tui.FetchingMoreEmailsMsg{FolderName: folderName})
		return m, fetchcmd.FetchFolderEmailsPaginatedCmd(account, folderName, limit, msg.Offset)

	case tui.SearchRequestedMsg:
		folderName := msg.FolderName
		if folderName == "" {
			folderName = emailstore.FolderInbox
		}
		return m, fetchcmd.SearchEmailsCmd(m.config, m.resolveProvider, msg.Query, folderName, msg.AccountID)

	case tui.SearchResultsMsg:
		msg.Emails = m.actionManager.FilterPage(m.folderName(), msg.Emails)
		m.current, cmd = m.current.Update(msg)
		return m, cmd

	case tui.EmailsAppendedMsg:
		if m.store.EmailsByAcct == nil {
			m.store.EmailsByAcct = make(map[string][]fetcher.Email)
		}
		unique := filterUnique(m.store.EmailsByAcct[msg.AccountID], msg.Emails)
		m.store.EmailsByAcct[msg.AccountID] = append(m.store.EmailsByAcct[msg.AccountID], unique...)
		m.store.Emails = append(m.store.Emails, unique...)
		m.syncUnreadBadge()
		return m, nil

	case tui.GoToSendMsg:
		hideTips := false
		if m.config != nil {
			hideTips = m.config.HideTips
		}
		var composer *tui.Composer
		if m.config != nil && len(m.config.Accounts) > 0 {
			firstAccount := m.config.GetFirstAccount()
			composer = tui.NewComposerWithAccounts(m.config.Accounts, firstAccount.ID, msg.To, msg.Subject, msg.Body, hideTips)
		} else {
			composer = tui.NewComposer("", msg.To, msg.Subject, msg.Body, hideTips)
		}
		if m.config != nil {
			composer.SetShowCcBcc(m.config.ShowCcBccByDefault)
		}
		m.applySpellcheckOptions(composer)
		m.current = composer
		m.updateCurrentWindowSize()
		m.syncPluginKeyBindings()
		return m, m.current.Init()

	case tui.GoToDraftsMsg:
		drafts := config.GetAllDrafts()
		m.current = tui.NewDrafts(drafts)
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.OpenDraftMsg:
		var accounts []config.Account
		hideTips := false
		if m.config != nil {
			accounts = m.config.Accounts
			hideTips = m.config.HideTips
		}
		composer := tui.NewComposerFromDraft(msg.Draft, accounts, hideTips)
		if m.config != nil {
			composer.SetShowCcBcc(m.config.ShowCcBccByDefault)
		}
		m.applySpellcheckOptions(composer)
		m.current = composer
		m.updateCurrentWindowSize()
		m.syncPluginKeyBindings()
		return m, m.current.Init()

	case tui.DeleteSavedDraftMsg:
		backgroundWrites.Go(func() {
			if err := config.DeleteDraft(msg.DraftID); err != nil {
				log.Printf("Error deleting draft: %v", err)
			}
		})
		m.current, cmd = m.current.Update(tui.DraftDeletedMsg{DraftID: msg.DraftID})
		return m, cmd

	case tui.GoToMarketplaceMsg:
		m.current = tui.NewMarketplace(false)
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.ConfigSavedMsg:
		m.afterConfigSaved()
		return m, nil

	case tui.ToggleSplitOrientationMsg:
		if m.config.EnableSplitPane && m.folderInbox != nil && m.folderInbox.HasSplitPreview() {
			if m.config.GetSplitPaneOrientation() == config.SplitPaneVertical {
				m.config.SplitPaneOrientation = config.SplitPaneHorizontal
			} else {
				m.config.SplitPaneOrientation = config.SplitPaneVertical
			}
			m.folderInbox.SetSplitOrientation(m.config.GetSplitPaneOrientation())
			m.current, cmd = m.current.Update(m.currentWindowSize())
			return m, cmd
		}
		return m, nil

	case tui.OpenFullscreenFromSplitMsg:
		if m.folderInbox != nil && m.folderInbox.HasSplitPreview() {
			previewPane := m.folderInbox.GetPreviewPane()
			if previewPane == nil {
				return m, nil
			}
			email := previewPane.GetEmail()
			m.folderInbox.CloseSplitPreview()
			mailbox := tui.MailboxInbox
			if inbox := m.folderInbox.GetInbox(); inbox != nil {
				mailbox = inbox.GetMailbox()
			}
			emailIndex := m.store.GetEmailIndex(email.UID, email.AccountID)
			sz := m.currentWindowSize()
			emailView := tui.NewEmailView(email, emailIndex, sz.Width, sz.Height, mailbox, m.config.DisableImages)
			emailView.SetFolder(previewPane.GetFolder())
			emailView.SetDateFormat(m.config.GetDateFormat())
			emailView.SetAutoLoadRemoteImages(m.config.AutoLoadRemoteImages)
			m.current = emailView
			m.syncPluginStatus()
			m.syncPluginKeyBindings()
			m.updateCurrentWindowSize()
			return m, tea.Batch(append(m.pluginFlagCmds(), m.current.Init())...)
		}
		return m, nil

	case tui.OpenSplitFromFullscreenMsg:
		if ev, ok := m.current.(*tui.EmailView); ok && m.config.EnableSplitPane && m.folderInbox != nil {
			email := ev.GetEmail()
			m.folderInbox.OpenSplitPreview(email.UID, email.AccountID, &email)
			m.current = m.folderInbox
			m.updateCurrentWindowSize()
			folderName := cmp.Or(ev.GetFolder(), m.folderName())
			markReadCmd := m.markEmailReadAndQueue(email.AccountID, email.UID, folderName, email.IsRead)
			return m, tea.Batch(append(m.pluginFlagCmds(), markReadCmd, func() tea.Msg {
				return tui.UpdatePreviewMsg{UID: email.UID, AccountID: email.AccountID, Folder: folderName}
			})...)
		}
		return m, nil

	case tui.LanguageChangedMsg:
		m.afterLanguageChanged()
		return m, m.current.Init()

	case tui.GoToSettingsMsg:
		m.current = m.newSettings()
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.GoToAddAccountMsg:
		hideTips := false
		if m.config != nil {
			hideTips = m.config.HideTips
		}
		m.current = tui.NewLogin(hideTips)
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.GoToAddMailingListMsg:
		m.current = tui.NewMailingListEditor()
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.GoToEditAccountMsg:
		hideTips := false
		if m.config != nil {
			hideTips = m.config.HideTips
		}
		login := tui.NewLogin(hideTips)
		login.SetEditMode(msg.AccountID, msg.Protocol, msg.Provider, msg.Name, msg.Email, msg.FetchEmail, msg.SendAsEmail, msg.IMAPServer, msg.IMAPPort, msg.SMTPServer, msg.SMTPPort, msg.Insecure, msg.JMAPEndpoint, msg.POP3Server, msg.POP3Port, msg.CatchAll, msg.MaildirPath)
		if msg.AuthMethod != "" {
			login.SetAuthMethod(msg.AuthMethod)
		}
		login.SetSMTPUsername(msg.SMTPUsername)
		login.SetStoredPasswords(msg.HasPassword, msg.HasSMTPPassword)
		m.current = login
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.GoToEditMailingListMsg:
		editor := tui.NewMailingListEditor()
		editor.SetEditMode(msg.Index, msg.Name, msg.Addresses)
		m.current = editor
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.GoToAddContactMsg:
		m.current = tui.NewContactEditor()
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.GoToEditContactMsg:
		editor := tui.NewContactEditor()
		editor.SetEditMode(msg.OriginalEmail, msg.Name, msg.Email)
		m.current = editor
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.SaveContactMsg:
		var contactErr error
		if msg.IsEdit {
			contactErr = config.UpdateContact(msg.OriginalEmail, msg.Name, msg.Email)
		} else {
			contactErr = config.AddContact(msg.Name, msg.Email)
		}
		s := m.newSettings()
		s.RestoreState(tui.SettingsState{
			ActivePane:     tui.PaneContent,
			ActiveCategory: tui.CategoryContacts,
		})
		m.current = s
		m.updateCurrentWindowSize()
		if contactErr != nil {
			return m, tea.Batch(m.current.Init(), m.showErrorCmd(fmt.Sprintf("Could not save contact: %v", contactErr)))
		}
		return m, m.current.Init()

	case tui.SaveMailingListMsg:
		if m.config != nil {
			addrs := send.SplitEmails(msg.Addresses)
			if msg.EditIndex >= 0 && msg.EditIndex < len(m.config.MailingLists) {
				m.config.MailingLists[msg.EditIndex] = config.MailingList{
					Name:      msg.Name,
					Addresses: addrs,
				}
			} else {
				m.config.MailingLists = append(m.config.MailingLists, config.MailingList{
					Name:      msg.Name,
					Addresses: addrs,
				})
			}
			if err := config.SaveConfig(m.config); err != nil {
				log.Printf("could not save config: %v", err)
				cmd = m.showErrorCmd(tui.SaveErrorText("mailing list", err))
				if !errors.Is(err, config.ErrKeyring) {
					return m, cmd
				}
			}
		}
		s := m.newSettings()
		s.RestoreState(tui.SettingsState{
			ActivePane:     tui.PaneContent,
			ActiveCategory: tui.CategoryMailingLists,
		})
		m.current = s
		m.updateCurrentWindowSize()
		return m, tea.Batch(m.current.Init(), cmd)

	case tui.GoToSignatureEditorMsg:
		m.current = tui.NewSignatureEditor(msg.AccountID)
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.PasswordVerifiedMsg:
		if msg.Err != nil {
			return m, nil
		}
		config.SetSessionKey(msg.Key)
		cfg, err := config.LoadConfig()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			// The sign-in form would replace the config with a new one. Stay
			// locked, so that trying again asks for the right password.
			config.ClearSessionKey()
			m.current, cmd = m.current.Update(tui.PasswordVerifiedMsg{Err: err})
			return m, cmd
		}
		if err == nil {
			if migrateErr := config.MigrateContactsCacheUsage(cfg.GetAccountIDs()); migrateErr != nil {
				log.Printf("warning: contacts migration failed: %v", migrateErr)
			}
			if cfg.Theme != "" {
				theme.SetTheme(cfg.Theme)
				tui.RebuildStyles()
			}
			lang := i18n.DetectLanguage(cfg)
			loglevel.Verbosef("Detected language: %s", lang)
			if err := i18n.GetManager().SetLanguage(lang); err != nil {
				log.Printf("Failed to set language %s: %v", lang, err)
			} else {
				loglevel.Verbosef("Language set to: %s", i18n.GetManager().GetLanguage())
				loglevel.Verbosef("Test translation: %s", i18n.GetManager().T("composer.title"))
			}
		}
		_ = config.EnsurePGPDir()
		if err != nil {
			m.config = nil
			m.current = tui.NewLogin(false)
		} else {
			m.config = cfg
			// What startup takes from an unencrypted config, before
			// anything is drawn, is only readable now: the mouse setting
			// (see updateCurrentFromConfig) and the plugins' settings (see
			// setupPlugins in main.go).
			config.MouseEnabled = cfg.MouseEnabled
			if m.plugins != nil {
				m.plugins.LoadSettingValues(cfg.PluginSettings)
			}
			if m.mailtoURL != nil && len(cfg.Accounts) > 0 {
				to, subject, body := parseMailto(m.mailtoURL)
				composer := tui.NewComposerWithAccounts(cfg.Accounts, cfg.Accounts[0].ID, to, subject, body, cfg.HideTips)
				m.applySpellcheckOptions(composer)
				m.current = composer
			} else {
				m.current = m.newHomeMenu()
			}
			m.updateSubordinates()
		}
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.SecureModeEnabledMsg:
		if msg.Err != nil {
			log.Printf("Failed to enable encryption: %v", msg.Err)
			return m, m.showErrorCmd(fmt.Sprintf("Failed to enable encryption: %v", msg.Err))
		}
		// The daemon cannot read encrypted data: the reload makes it notice
		// and exit, and the next service runs in the app (direct mode).
		m.reloadService()
		m.shutdownService()
		return m, nil

	case tui.SecureModeDisabledMsg:
		if msg.Err != nil {
			log.Printf("Failed to disable encryption: %v", msg.Err)
			return m, m.showErrorCmd(fmt.Sprintf("Failed to disable encryption: %v", msg.Err))
		}
		return m, nil

	case tui.GoToChoiceMenuMsg:
		return m, m.setChoiceMenu()

	case tui.MouseSupportChosenMsg:
		if !msg.Enabled {
			// No mouse event comes after this one (the next View turns
			// reporting off) to take down the hover and the hand pointer
			// the click on the switch left: the pointer is hidden now, and
			// reconcile writes the default shape.
			m.hidePointer()
		}
		if m.config != nil {
			enabled := msg.Enabled
			m.config.MouseEnabled = &enabled
			config.MouseEnabled = &enabled
			if err := config.SaveConfig(m.config); err != nil {
				log.Printf("could not save mouse-enabled flag: %v", err)
				return m, m.showErrorCmd(tui.SaveErrorText("settings", err))
			}
		}
		return m, nil

	case tui.SetupGuideDoneMsg:
		if m.config != nil && !m.config.HasSeenSetupGuide {
			m.config.HasSeenSetupGuide = true
			if err := config.SaveConfig(m.config); err != nil {
				log.Printf("could not save setup-guide flag: %v", err)
				return m, tea.Batch(m.setChoiceMenu(), m.showErrorCmd(tui.SaveErrorText("settings", err)))
			}
		}
		return m, m.setChoiceMenu()

	case tui.DeleteAccountMsg:
		if err := m.deleteAccount(msg.AccountID); err != nil {
			return m, tea.Batch(m.current.Init(), m.showErrorCmd(tui.SaveErrorText("settings", err)))
		}
		return m, m.current.Init()

	case tui.ViewEmailMsg:
		folderName := cmp.Or(msg.Folder, m.folderName())
		if folderName != m.folderName() {
			return m, nil
		}
		email := msg.Email
		if email == nil {
			email = m.store.GetEmailByUIDAndAccount(msg.UID, msg.AccountID)
		} else {
			m.store.AddEmailToStoresIfMissing(*email, msg.Mailbox)
		}
		if email == nil {
			return m, nil
		}
		suppressRead := false
		if m.plugins != nil {
			t := m.plugins.EmailToTable(email.UID, email.From, email.To, email.Subject, email.Date, email.IsRead, email.AccountID, folderName)
			m.plugins.CallHook(plugin.HookEmailViewed, t)
			suppressRead = m.plugins.TakeAutoReadSuppressed()
		}
		if m.config.EnableSplitPane && m.folderInbox != nil {
			m.folderInbox.OpenSplitPreview(msg.UID, msg.AccountID, email)
			m.current = m.folderInbox
			cmd = m.markEmailReadAndQueue(msg.AccountID, msg.UID, folderName, suppressRead || email.IsRead)
			return m, tea.Batch(append(m.pluginFlagCmds(), cmd, func() tea.Msg {
				return tui.UpdatePreviewMsg{UID: msg.UID, AccountID: msg.AccountID, Folder: folderName}
			})...)
		}
		m.current = tui.NewStatus("Fetching email content...")
		m.opening = emailRef{msg.UID, msg.AccountID, folderName}
		m.updateCurrentWindowSize()
		bodyCmd := m.cachedBodyCmd(folderName, msg.UID, msg.AccountID,
			func(cached *config.CachedEmailBody, attachments []fetcher.Attachment) tea.Msg {
				return tui.EmailBodyFetchedMsg{
					UID:          msg.UID,
					Body:         cached.Body,
					BodyMIMEType: cached.BodyMIMEType,
					Attachments:  attachments,
					AccountID:    msg.AccountID,
					Mailbox:      msg.Mailbox,
					Folder:       folderName,
					Cached:       true,
				}
			},
			fetchcmd.FetchFolderEmailBodyCmd(m.config, msg.UID, msg.AccountID, folderName, msg.Mailbox))
		return m, tea.Batch(append(m.pluginFlagCmds(), m.current.Init(), bodyCmd, m.pluginNotifyCmd())...)

	case tui.FolderEmailsPageFailedMsg:
		if m.folderInbox != nil && m.folderInbox.GetCurrentFolder() != msg.FolderName {
			return m, nil
		}
		if m.folderInbox != nil && m.current != m.folderInbox {
			_, _ = m.folderInbox.Update(msg)
		}
		log.Printf("paginated fetch error for %s: %v", msg.FolderName, msg.Err)
		return m, m.showFetchErrorCmd(msg.Err.Error())

	case tui.EmailBodyFetchedMsg:
		bodyFolder := cmp.Or(msg.Folder, m.folderName())
		// The user may have left the loading screen, and opened another email.
		awaited := m.opening == emailRef{msg.UID, msg.AccountID, bodyFolder}
		if msg.Err != nil {
			log.Printf("could not fetch email body: %v", msg.Err)
			if !awaited {
				return m, nil
			}
			if m.folderInbox != nil {
				m.current = m.folderInbox
			}
			return m, m.showErrorCmd(msg.Err.Error())
		}
		if !msg.Cached {
			m.cacheEmailBody(bodyFolder, msg.UID, msg.AccountID, msg.Body, msg.BodyMIMEType, msg.Attachments)
		}
		if !awaited {
			return m, nil
		}
		m.store.UpdateEmailBodyByUID(msg.UID, msg.AccountID, msg.Body, msg.BodyMIMEType, msg.Attachments)
		email := m.store.GetEmailByUIDAndAccount(msg.UID, msg.AccountID)
		if email == nil {
			if m.folderInbox != nil {
				m.current = m.folderInbox
			}
			return m, nil
		}
		var markReadCmd tea.Cmd
		pluginSuppressed := m.plugins != nil && m.plugins.TakeAutoReadSuppressed()
		if !email.IsRead && !pluginSuppressed {
			m.store.MarkEmailAsReadInStores(msg.UID, msg.AccountID, bodyFolder)
			rowCmd := m.markInboxRowRead(msg.UID, msg.AccountID)
			account := m.config.GetAccountByID(msg.AccountID)
			if account != nil {
				markReadCmd = fetchcmd.MarkEmailAsReadCmd(account, msg.UID, msg.AccountID, bodyFolder)
			}
			markReadCmd = tea.Batch(rowCmd, markReadCmd)
		}
		emailIndex := m.store.GetEmailIndex(msg.UID, msg.AccountID)
		sz := m.currentWindowSize()
		emailView := tui.NewEmailView(*email, emailIndex, sz.Width, sz.Height, msg.Mailbox, m.config.DisableImages)
		emailView.SetFolder(bodyFolder)
		emailView.SetDateFormat(m.config.GetDateFormat())
		emailView.SetAutoLoadRemoteImages(m.config.AutoLoadRemoteImages)
		m.current = emailView
		m.syncPluginStatus()
		m.syncPluginKeyBindings()
		cmds := []tea.Cmd{m.current.Init()}
		if markReadCmd != nil {
			cmds = append(cmds, markReadCmd)
		}
		cmds = append(cmds, m.pluginFlagCmds()...)
		if yubiCmd := m.maybeYubiKeyNotification(msg.AccountID, msg.Attachments); yubiCmd != nil {
			cmds = append(cmds, yubiCmd)
		}
		return m, tea.Batch(cmds...)

	case tui.ReplyToEmailMsg:
		recipients, from := m.replyAddresses(msg.Email)
		to := strings.Join(recipients, ", ")
		subject := msg.Email.Subject
		normalizedSubject := strings.ToLower(strings.TrimSpace(subject))
		if !strings.HasPrefix(normalizedSubject, "re:") {
			subject = "Re: " + subject
		}
		quotedText := send.QuoteOriginal(msg.Email)
		var composer *tui.Composer
		hideTips := false
		if m.config != nil {
			hideTips = m.config.HideTips
		}
		if m.config != nil && len(m.config.Accounts) > 0 {
			accountID := msg.Email.AccountID
			if accountID == "" {
				accountID = m.config.GetFirstAccount().ID
			}
			composer = tui.NewComposerWithAccounts(m.config.Accounts, accountID, to, subject, "", hideTips)
			composer.SetFromOverride(from)
		} else {
			composer = tui.NewComposer("", to, subject, "", hideTips)
		}
		composer.SetMode(tui.ComposeReply)
		if m.config != nil {
			composer.SetShowCcBcc(m.config.ShowCcBccByDefault)
		}
		composer.SetQuotedText(quotedText)
		inReplyTo := msg.Email.MessageID
		references := append(msg.Email.References, msg.Email.MessageID) //nolint:gocritic
		composer.SetReplyContext(inReplyTo, references)
		composer.SetEncryption(msg.EncryptSMIME, msg.EncryptPGP)
		m.applySpellcheckOptions(composer)
		if m.config != nil && m.config.ShowOriginalOnReply {
			sz := m.currentWindowSize()
			replySplit := tui.NewReplySplitView(
				msg.Email,
				composer,
				m.config.GetSplitPaneOrientation(),
				m.config.DisableImages,
				sz.Width,
				sz.Height,
			)
			replySplit.SetDateFormat(m.config.GetDateFormat())
			replySplit.SetAutoLoadRemoteImages(m.config.AutoLoadRemoteImages)
			m.current = replySplit
		} else {
			m.current = composer
		}
		m.updateCurrentWindowSize()
		m.syncPluginKeyBindings()
		return m, m.current.Init()

	case tui.ReplyAllEmailMsg:
		recipients, from := m.replyAddresses(msg.Email)
		to := strings.Join(recipients, ", ")
		subject := msg.Email.Subject
		normalizedSubject := strings.ToLower(strings.TrimSpace(subject))
		if !strings.HasPrefix(normalizedSubject, "re:") {
			subject = "Re: " + subject
		}
		quotedText := send.QuoteOriginal(msg.Email)

		isSelf := func(addr string) bool {
			return m.config != nil && slices.ContainsFunc(m.config.Accounts, func(acc config.Account) bool {
				return fetcher.IsOwnAddress(addr, &acc)
			})
		}

		// Collect Cc recipients from original To list, excluding self and those in To
		seen := map[string]bool{"": true}
		for _, addr := range slices.Concat(recipients, []string{from}) {
			_, addr = send.ParseEmailAddress(addr)
			seen[strings.ToLower(addr)] = true
		}
		var ccRecipients []string
		for _, addr := range msg.Email.To {
			_, addr = send.ParseEmailAddress(addr)
			addrLower := strings.ToLower(addr)
			if isSelf(addr) || seen[addrLower] {
				continue
			}
			seen[addrLower] = true
			ccRecipients = append(ccRecipients, addr)
		}
		cc := strings.Join(ccRecipients, ", ")

		var composer *tui.Composer
		hideTips := false
		if m.config != nil {
			hideTips = m.config.HideTips
		}
		if m.config != nil && len(m.config.Accounts) > 0 {
			accountID := msg.Email.AccountID
			if accountID == "" {
				accountID = m.config.GetFirstAccount().ID
			}
			composer = tui.NewComposerWithAccounts(m.config.Accounts, accountID, to, subject, "", hideTips)
			composer.SetFromOverride(from)
		} else {
			composer = tui.NewComposer("", to, subject, "", hideTips)
		}
		composer.SetMode(tui.ComposeReply)
		if m.config != nil {
			composer.SetShowCcBcc(m.config.ShowCcBccByDefault)
		}
		if cc != "" {
			composer.SetCc(cc)
		}
		composer.SetQuotedText(quotedText)

		// Set reply headers
		inReplyTo := msg.Email.MessageID
		references := append(msg.Email.References, msg.Email.MessageID) //nolint:gocritic
		composer.SetReplyContext(inReplyTo, references)
		composer.SetEncryption(msg.EncryptSMIME, msg.EncryptPGP)

		m.applySpellcheckOptions(composer)
		if m.config != nil && m.config.ShowOriginalOnReply {
			sz := m.currentWindowSize()
			replySplit := tui.NewReplySplitView(
				msg.Email,
				composer,
				m.config.GetSplitPaneOrientation(),
				m.config.DisableImages,
				sz.Width,
				sz.Height,
			)
			replySplit.SetDateFormat(m.config.GetDateFormat())
			replySplit.SetAutoLoadRemoteImages(m.config.AutoLoadRemoteImages)
			m.current = replySplit
		} else {
			m.current = composer
		}
		m.updateCurrentWindowSize()
		m.syncPluginKeyBindings()
		return m, m.current.Init()

	case tui.ForwardEmailMsg:
		// Load the original attachments first; ForwardReadyMsg opens the composer.
		accountID := msg.AccountID
		if accountID == "" && m.config != nil {
			accountID = m.config.GetFirstAccount().ID
		}
		msg.AccountID = accountID
		cmd := send.LoadForwardAttachmentsCmd(m.config, msg, cmp.Or(msg.Folder, m.folderName()))
		return m, tea.Batch(cmd, m.showInfoCmd("Loading attachments to forward..."))

	case tui.ForwardReadyMsg:
		var composer *tui.Composer
		hideTips := false
		if m.config != nil {
			hideTips = m.config.HideTips
		}
		if m.config != nil && len(m.config.Accounts) > 0 {
			accountID := msg.AccountID
			if accountID == "" {
				accountID = m.config.GetFirstAccount().ID
			}
			composer = tui.NewComposerWithAccounts(m.config.Accounts, accountID, "", msg.Subject, "", hideTips)
		} else {
			composer = tui.NewComposer("", "", msg.Subject, "", hideTips)
		}
		composer.SetMode(tui.ComposeForward)
		if m.config != nil {
			composer.SetShowCcBcc(m.config.ShowCcBccByDefault)
		}
		composer.SetForwarded(&msg.Forwarded)
		composer.SetEncryption(msg.EncryptSMIME, msg.EncryptPGP)
		if m.writing() {
			if err := m.saveDraft(composer); err != nil {
				return m, m.showErrorCmd(fmt.Sprintf("Could not save draft: %v", err))
			}
			return m, m.showInfoCmd("The email to forward is ready in Drafts")
		}
		m.applySpellcheckOptions(composer)
		m.current = composer
		m.updateCurrentWindowSize()
		m.syncPluginKeyBindings()
		if len(msg.Failed) > 0 {
			return m, tea.Batch(m.current.Init(), m.showErrorCmd(fmt.Sprintf("Could not load %d attachment(s): %s", len(msg.Failed), strings.Join(msg.Failed, ", "))))
		}
		return m, m.current.Init()

	case tui.OpenEditorMsg:
		composer := getCurrentComposer(m.current)
		if composer == nil {
			return m, nil
		}
		return m, m.handOverTerminal(editor.OpenExternalEditor(composer.GetBody()))

	case tui.EditorFinishedMsg:
		if msg.Err != nil {
			log.Printf("Editor error: %v", msg.Err)
			return m, m.showErrorCmd(fmt.Sprintf("External editor failed: %v", msg.Err))
		}
		if composer := getCurrentComposer(m.current); composer != nil {
			composer.SetBody(msg.Body)
		}
		return m, nil

	case tui.GoToFilePickerMsg:
		if runtime.GOOS == "darwin" {
			return m, func() tea.Msg {
				wd, _ := os.Getwd()
				paths, err := macos.OpenFilePicker(wd)
				if err != nil || len(paths) == 0 {
					return tui.CancelFilePickerMsg{}
				}
				return tui.FileSelectedMsg{Paths: paths}
			}
		}
		m.previousModel = m.current
		wd, _ := os.Getwd()
		m.current = tui.NewFilePicker(wd)
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.FileSelectedMsg:
		m.pendingExport = nil
		m.restoreView()
		// Forward the selected paths to the restored composer so its
		// FileSelectedMsg handler can append them to attachmentPaths.
		// Without this, attachments selected in the picker are dropped.
		if m.current != nil {
			newModel, cmd := m.current.Update(msg)
			m.current = newModel
			return m, cmd
		}
		return m, nil

	case tui.CancelFilePickerMsg:
		m.pendingExport = nil
		m.restoreView()
		return m, nil

	case tui.OpenPaletteMsg:
		return m, m.palette.Open(msg.Commands, m.width, m.contentHeight())

	case tui.GoToSaveFilePickerMsg:
		if runtime.GOOS == "darwin" {
			return m, func() tea.Msg {
				home, _ := os.UserHomeDir()
				savePath, err := macos.SaveFilePicker(home, msg.SuggestedName)
				if err != nil || savePath == "" {
					return tui.CancelFilePickerMsg{}
				}
				return tui.ExportEmailMsg{
					Email:    msg.Email,
					Account:  msg.Account,
					Folder:   msg.Folder,
					Mailbox:  msg.Mailbox,
					Format:   msg.Format,
					SavePath: savePath,
				}
			}
		}
		m.previousModel = m.current
		home, _ := os.UserHomeDir()
		m.current = tui.NewSaveFilePicker(home, msg.SuggestedName)
		m.updateCurrentWindowSize()
		m.pendingExport = &emailstore.PendingExport{
			Email:   msg.Email,
			Account: msg.Account,
			Folder:  msg.Folder,
			Mailbox: msg.Mailbox,
			Format:  msg.Format,
		}
		return m, m.current.Init()

	case tui.SaveFileSelectedMsg:
		pe := m.pendingExport
		m.pendingExport = nil
		m.restoreView()
		if pe == nil {
			return m, nil
		}
		return m, exportcmd.ExportEmailCmd(m.config, pe.Email, pe.Account, pe.Folder, pe.Format, msg.Path)

	case tui.ExportEmailMsg:
		return m, exportcmd.ExportEmailCmd(m.config, msg.Email, msg.Account, msg.Folder, msg.Format, msg.SavePath)

	case tui.EmailExportedMsg:
		if msg.Err != nil {
			return m, m.showErrorCmd(fmt.Sprintf("Export failed: %v", msg.Err))
		}
		return m, m.showInfoCmd(fmt.Sprintf("Exported to %s", msg.Path))

	case tui.OpenEmailInBrowserMsg:
		return m, exportcmd.OpenEmailInBrowserCmd(m.config, msg.Email, msg.Account, msg.Folder)

	case tui.OpenLinkMsg:
		return m, exportcmd.OpenURLCmd(msg.URL)

	case tui.EmailOpenedInBrowserMsg:
		if msg.Err != nil {
			return m, m.showErrorCmd(fmt.Sprintf("Failed to open in browser: %v", msg.Err))
		}
		return m, m.showInfoCmd("Opened in browser")

	case tui.SendEmailMsg:
		if m.plugins != nil {
			m.plugins.CallSendHook(plugin.HookEmailSendBefore, msg.To, msg.Cc, msg.Subject, msg.AccountID)
		}
		screen := m.current
		composer := getCurrentComposer(screen)
		if composer != nil {
			msg.DraftID = composer.GetDraftID()
		}
		// The send command waits for the service; starting it never blocks.
		serviceCmd := m.ensureService()
		sendCmd := send.SendEmailCmd(m.sendEmailDependencies(), msg)
		if composer != nil {
			sendCmd = sendWithDraft(msg.DraftID, m.draftSave(composer), sendCmd)
		}
		m.sendNotice = m.sendEmailNotice(msg)
		m.current = m.newHomeMenu()
		m.updateCurrentWindowSize()
		backgroundWrites.Go(func() { m.saveContactsAfterSend(msg) })
		return m, tea.Batch(m.current.Init(), serviceCmd, m.trackSend(screen, sendCmd))

	case sendFinishedMsg:
		screen := m.sendsInFlight[msg.id].screen
		delete(m.sendsInFlight, msg.id)
		if failed, ok := msg.result.(tui.EmailResultMsg); ok {
			m.quitAfterSend = false // stay to show why it failed
			return m, m.sendFailed(screen, failed)
		}
		m.sentFrom = screen
		model, resultCmd := m.update(msg.result)
		if m.quitAfterSend && len(m.sendsInFlight) == 0 && !m.quitting {
			return model, tea.Batch(resultCmd, m.quit())
		}
		return model, resultCmd

	case quitWaitExpiredMsg:
		if !m.quitAfterSend || m.quitting || msg.gen != m.quitWaitGen {
			return m, nil // the wait ended, or this timer belongs to an earlier one
		}
		m.saveUnsentDrafts()
		return m, m.quit()

	case tui.EmailQueuedMsg:
		m.pendingJobID = msg.JobID
		m.sendNotice = fmt.Sprintf("Message sent (%s to undo)", config.Keybinds.Composer.UndoSend)
		return m, tea.Tick(
			time.Duration(msg.DelaySeconds)*time.Second, func(t time.Time) tea.Msg {
				return tui.EmailDelayExpiredMsg{JobID: msg.JobID}
			})

	case tui.EmailDelayExpiredMsg:
		if m.pendingJobID == msg.JobID {
			m.pendingJobID = ""
			m.sendNotice = ""
			m.sentFrom = nil
			if m.plugins != nil {
				m.plugins.CallHook(plugin.HookEmailSendAfter)
			}
			// Stay wherever the user went while the undo window was open.
			return m, nil
		}
		return m, nil

	case undoFailedMsg:
		m.sendNotice = ""
		m.sentFrom = nil
		return m, m.showErrorCmd("Could not undo: the email may have already been sent")

	case tui.UndoSendMsg:
		m.sendNotice = ""
		screen := m.sentFrom
		m.sentFrom = nil
		if m.writing() {
			return m, m.showInfoCmd("The email was not sent and was kept in Drafts")
		}
		if screen != nil {
			m.current = screen
			m.updateCurrentWindowSize()
			return m, m.current.Init()
		}
		return m, m.setChoiceMenu()

	case tui.ActionGracePeriodExpiredMsg:
		return m, m.actionManager.OnGracePeriodExpired(msg)

	case clearErrorNotifMsg:
		if msg.gen == m.errorNotifGen {
			m.showErrorNotif = false
		}
		return m, nil

	case clearPluginNotifMsg:
		if msg.gen == m.pluginNotifGen {
			m.showPluginNotif = false
		}
		return m, nil

	case tui.InfoNotifyMsg:
		dur := time.Duration(msg.Duration * float64(time.Second))
		if dur <= 0 {
			dur = 2 * time.Second
		}
		return m, m.showToastCmd(tui.ToastInfo, msg.Message, dur)

	case tui.NotifyMsg:
		return m, m.showErrorCmd(msg.Message)

	case tui.SendRSVPMsg:
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			return m, m.showErrorCmd("account not found")
		}
		return m, tea.Batch(m.showInfoCmd("Sending RSVP…"), send.SendRSVP(account, msg))

	case tui.RSVPResultMsg:
		if msg.Err != nil {
			log.Printf("Failed to send RSVP: %v", msg.Err)
			return m, m.showErrorCmd(fmt.Sprintf("Failed to send RSVP: %v", msg.Err))
		}
		status := fmt.Sprintf("RSVP sent: %s", msg.Response)
		if strings.HasSuffix(strings.ToLower(msg.Organizer), "@gmail.com") || strings.HasSuffix(strings.ToLower(msg.Organizer), "@googlemail.com") {
			status += " (Google Calendar may not auto-update — use Gmail buttons for Google events)"
		}
		return m, m.showInfoCmd(status)

	case tui.EmailResultMsg: // of a patch; the composer's emails report in a sendFinishedMsg
		form, ok := m.previousModel.(*tui.PatchSend)
		if ok {
			m.previousModel = nil
		}
		if msg.Err != nil {
			log.Printf("Failed to send email: %v", msg.Err)
			failure := m.showErrorCmd(fmt.Sprintf("Failed to send: %v", msg.Err))
			if ok && !m.writing() {
				// Bring the form back so nothing typed is lost.
				m.current = form
				m.updateCurrentWindowSize()
				return m, failure
			}
			return m, tea.Batch(m.goHome(), failure)
		}
		if msg.Warning != "" {
			log.Printf("Email send warning: %s", msg.Warning)
			return m, tea.Batch(m.goHome(), m.showInfoCmd(msg.Warning))
		}
		if m.plugins != nil {
			m.plugins.CallHook(plugin.HookEmailSendAfter)
		}
		return m, m.goHome()

	case tui.ApplyPatchMsg:
		// Apply patch to current directory by default; user can change via config.
		repoDir := "."
		if cwd, err := os.Getwd(); err == nil {
			repoDir = cwd
		}
		return m, send.ApplyPatchCmd(repoDir, msg)

	case tui.PatchStagedMsg:
		// Patch has been applied to disk and staged. Run git commit via
		// tea.ExecProcess so the terminal is released for GPG pinentry.
		repoDir := "."
		if cwd, err := os.Getwd(); err == nil {
			repoDir = cwd
		}
		return m, m.handOverTerminal(send.CommitPatchCmd(repoDir, msg))

	case tui.PatchApplyResultMsg:
		if msg.Err != nil {
			errMsg := fmt.Sprintf("Patch apply failed: %v", msg.Err)
			return m, tea.Batch(m.showErrorCmd(errMsg))
		}
		verb := "applied"
		if msg.DryRun {
			verb = "validated"
		}
		status := fmt.Sprintf("Patch %s: %s", verb, msg.Subject)
		if len(msg.Files) > 0 {
			status += fmt.Sprintf(" (%d files)", len(msg.Files))
		}
		if len(msg.Warnings) > 0 {
			status += "\n" + strings.Join(msg.Warnings, "\n")
		}
		return m, tea.Batch(m.showInfoCmd(status))

	case tui.GoToSendPatchMsg:
		if m.config == nil || len(m.config.Accounts) == 0 {
			return m, m.showErrorCmd("no accounts configured")
		}
		m.previousModel = m.current
		m.current = tui.NewPatchSend(m.config.Accounts)
		m.updateCurrentWindowSize()
		return m, m.current.Init()

	case tui.SendPatchMsg:
		m.previousModel = m.current
		m.current = tui.NewStatus("Generating and sending patch...")
		m.updateCurrentWindowSize()
		return m, tea.Batch(m.current.Init(), send.SendPatchCmd(m.sendEmailDependencies(), msg))

	case tui.PatchGeneratedMsg:
		if msg.Err != nil {
			return m.update(tui.EmailResultMsg{Err: fmt.Errorf("patch generation failed: %w", msg.Err)})
		}
		// Patch generated — now send the raw patch email via SMTP.
		// We need the original SendPatchMsg (with To/Cc) to inject the
		// recipients into the raw RFC 5322 message. The patch-send form
		// stores it in the PatchGeneratedMsg.
		return m, send.SendRawPatchCmd(m.sendEmailDependencies(), msg.SendPatchMsg, msg.RawPatch)

	case tui.DeleteEmailMsg:
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			if m.folderInbox != nil {
				m.current = m.folderInbox
			}
			return m, nil
		}
		folderName := cmp.Or(msg.Folder, m.folderName())
		if m.folderInbox != nil {
			m.current = m.folderInbox
		}
		flushCmd := m.batchActionCmd()
		pa, notice := m.actionManager.HandleDeleteEmailMsg(msg, folderName)
		return m, tea.Batch(flushCmd, m.actionManager.StartActionGracePeriod(pa, notice))

	case tui.ArchiveEmailMsg:
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			if m.folderInbox != nil {
				m.current = m.folderInbox
			}
			return m, nil
		}
		folderName := cmp.Or(msg.Folder, m.folderName())
		if m.folderInbox != nil {
			m.current = m.folderInbox
		}
		flushCmd := m.batchActionCmd()
		pa, notice := m.actionManager.HandleArchiveEmailMsg(msg, folderName)
		return m, tea.Batch(flushCmd, m.actionManager.StartActionGracePeriod(pa, notice))

	case tui.EmailMarkedReadMsg:
		m.syncUnreadBadge()
		if msg.Err != nil {
			log.Printf("Error marking email as read: %v", msg.Err)
			return m, m.showErrorCmd(fmt.Sprintf("Could not mark the email as read: %v", msg.Err))
		}
		return m, nil

	case tui.EmailMarkedUnreadMsg:
		m.syncUnreadBadge()
		if msg.Err != nil {
			log.Printf("Error marking email as unread: %v", msg.Err)
			return m, m.showErrorCmd(fmt.Sprintf("Could not mark the email as unread: %v", msg.Err))
		}
		return m, nil

	case tui.EmailActionDoneMsg:
		if msg.Err != nil {
			log.Printf("Action failed: %v", msg.Err)
			return m, m.showErrorCmd(msg.Err.Error())
		}
		return m, nil

	case tui.BatchDeleteEmailsMsg:
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			if m.folderInbox != nil {
				m.current = m.folderInbox
			}
			return m, nil
		}
		folderName := cmp.Or(msg.Folder, m.folderName())
		flushCmd := m.batchActionCmd()
		pa, notice := m.actionManager.HandleBatchDeleteEmailsMsg(msg, folderName)
		return m, tea.Batch(flushCmd, m.actionManager.StartActionGracePeriod(pa, notice))

	case tui.BatchArchiveEmailsMsg:
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			if m.folderInbox != nil {
				m.current = m.folderInbox
			}
			return m, nil
		}
		folderName := cmp.Or(msg.Folder, m.folderName())
		flushCmd := m.batchActionCmd()
		pa, notice := m.actionManager.HandleBatchArchiveEmailsMsg(msg, folderName)
		return m, tea.Batch(flushCmd, m.actionManager.StartActionGracePeriod(pa, notice))

	case tui.BatchMoveEmailsMsg:
		if m.config == nil {
			return m, nil
		}
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			return m, nil
		}
		folderName := cmp.Or(msg.SourceFolder, m.folderName())
		flushCmd := m.batchActionCmd()
		pa, notice := m.actionManager.HandleBatchMoveEmailsMsg(msg, folderName)
		return m, tea.Batch(flushCmd, m.actionManager.StartActionGracePeriod(pa, notice))

	case tui.BatchEmailActionDoneMsg:
		if msg.Err != nil {
			log.Printf("Batch %s failed: %v", msg.Action, msg.Err)
		}
		folder, notice := m.actionManager.ActionDone(msg)
		var noticeCmd, fetchCmd tea.Cmd
		if notice != "" {
			noticeCmd = m.showErrorCmd(notice)
		}
		if folder != "" {
			fetchCmd = m.fetchFolder(folder)
		}
		return m, tea.Batch(noticeCmd, fetchCmd)

	case tui.DownloadAttachmentMsg:
		account := m.config.GetAccountByID(msg.AccountID)
		if account == nil {
			return m, m.showErrorCmd("Account not found for this email")
		}
		var email *fetcher.Email
		if msg.UID != 0 {
			email = m.store.GetEmailByUIDAndAccount(msg.UID, msg.AccountID)
		} else {
			email = m.store.GetEmailByIndex(msg.Index) // legacy: the index can be stale
		}
		if email == nil {
			return m, m.showErrorCmd("Email not found; refresh and try again")
		}
		newMsg := msg
		newMsg.UID = email.UID
		if newMsg.Folder == "" {
			newMsg.Folder = m.folderName()
		}
		if newMsg.Encoding == "" {
			for _, att := range email.Attachments {
				if att.PartID == msg.PartID {
					newMsg.Encoding = att.Encoding
					break
				}
			}
		}
		return m, tea.Batch(
			m.showInfoCmd(fmt.Sprintf("Downloading %s…", msg.Filename)),
			exportcmd.DownloadAttachmentCmd(account, email.UID, newMsg),
		)

	case tui.AttachmentDownloadedMsg:
		if msg.Err != nil {
			return m, m.showErrorCmd(fmt.Sprintf("Error downloading: %v", msg.Err))
		}
		return m, m.showInfoCmd(fmt.Sprintf("Saved to %s", msg.Path))

	case tui.RestoreViewMsg:
		m.restoreView()
		return m, nil
	}

	if cmd := m.pluginNotifyCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

// View renders the current TUI view with overlays. Right after an update
// that changed nothing on screen (a pointer move over nothing new, or a
// pointer shape write handed back) it returns the previous frame instead.
func (m *Model) View() tea.View {
	defer logPanic("view")
	if m.reuseView && m.hasFrame {
		m.reuseView = false
		return m.frame
	}
	m.reuseView = false
	m.frame, m.hasFrame = m.render(), true
	return m.frame
}

// render composes the current view with the log panel and overlays.
func (m *Model) render() tea.View {
	v := m.current.View()
	if m.showLogPanel {
		v.Content = m.renderWithLogPanel(v.Content)
	}
	if m.palette.IsOpen() && m.palette.CommandPalette != nil {
		v.Content = m.palette.Render(v.Content, m.width, m.contentHeight())
	}
	v.Content = m.renderToasts(v.Content)
	v.AltScreen = true
	// Inside tmux, focus-in tells that a terminal attached (see reconcile).
	v.ReportFocus = os.Getenv("TMUX") != ""
	// Mouse reporting is a global setting; applying it here keeps every
	// screen consistent (individual views used to forget it). All motion
	// reports pointer moves without a button too, which drive hover.
	if config.MouseEnabled != nil && *config.MouseEnabled {
		v.MouseMode = tea.MouseModeAllMotion
	} else {
		v.MouseMode = tea.MouseModeNone
	}
	return v
}

func filterUnique(existing, incoming []fetcher.Email) []fetcher.Email {
	seen := make(map[uint32]struct{})
	for _, e := range existing {
		seen[e.UID] = struct{}{}
	}
	var unique []fetcher.Email
	for _, e := range incoming {
		if _, ok := seen[e.UID]; !ok {
			unique = append(unique, e)
		}
	}
	return unique
}
