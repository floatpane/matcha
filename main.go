package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	matchaCli "github.com/floatpane/matcha/cli"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/i18n"
	_ "github.com/floatpane/matcha/i18n/languages" // register locale metadata (plural rules, names)
	"github.com/floatpane/matcha/internal/cliutil"
	"github.com/floatpane/matcha/internal/daemoncmd"
	"github.com/floatpane/matcha/internal/logging"
	"github.com/floatpane/matcha/internal/loglevel"
	"github.com/floatpane/matcha/internal/oauthcmd"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/internal/updater"
	"github.com/floatpane/matcha/plugin"
	"github.com/floatpane/matcha/theme"
	"github.com/floatpane/matcha/tui"
	"github.com/floatpane/matcha/view"
	"github.com/floatpane/termimage"

	"github.com/floatpane/matcha/app"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	termimage.MaybeRunWorker()

	updater.SetVersion(version)
	daemonrpc.Build = build()

	args, level, showLogPanel := cliutil.ParseGlobalFlags(os.Args)
	os.Args = args
	loglevel.Set(level)

	// Handle matcha: URL scheme (e.g. matcha:install:my-plugin)
	if installSlug := parseMatchaInstallURL(os.Args); installSlug != "" {
		if err := matchaCli.RunInstall([]string{installSlug}); err != nil {
			fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	}

	runSubcommand(os.Args)

	// From here on the TUI owns the terminal: anything written to stderr
	// would be drawn over the interface, so route the standard logger to a
	// log file (and the in-app panel when --logs is given).
	logCh, logPanel := setupLogging(showLogPanel)

	if err := config.MigrateCacheFiles(); err != nil {
		log.Printf("warning: cache migration failed: %v", err)
	}
	go config.RemoveOldCacheFiles() // they can be large

	initLanguage()

	mailtoURL := parseMailto(os.Args)
	cfg := loadConfigAndSetup()

	plugins := setupPlugins(cfg)

	// Wire the plugin manager into the TUI layer so that text overrides,
	// visibility toggles, custom components, and banner overrides are
	// consulted during rendering. Must happen before HookStartup so that
	// plugins calling matcha.ui.set_banner() in their startup hook take
	// effect before the first frame.
	tui.SetUIProvider(plugins)

	initialModel := app.NewModel(cfg, mailtoURL, plugins, showLogPanel, logCh, logPanel)
	if config.IsSecureModeEnabled() {
		initialModel.SetPasswordPrompt()
	}

	setupBodyTransformer(initialModel, plugins)
	plugins.CallHook(plugin.HookStartup)

	syncNativeTheme(cfg)
	startMacOSSync(cfg)
	ensureProtocolHandler()

	// Inside tmux, image support depends on asking tmux; do it now, off the
	// UI goroutine, rather than on the first email with images.
	go view.PrimeImageDetection()

	// Closing the terminal window sends SIGHUP, which would kill matcha on the
	// spot. Bubble Tea handles SIGINT and SIGTERM itself.
	hangup, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP)
	defer stop()
	_, err := tea.NewProgram(initialModel, tea.WithContext(hangup)).Run()
	initialModel.Finish()
	if err != nil && hangup.Err() == nil {
		plugins.Close()
		if errors.Is(err, tea.ErrProgramPanic) {
			// Bubble Tea may still be printing the panic report from the
			// goroutine that panicked; let it finish.
			time.Sleep(200 * time.Millisecond)
			fmt.Fprintf(os.Stderr, "\nmatcha crashed. The details are in %s; please include them in a bug report.\n", logging.FilePath(logFileName))
		} else {
			fmt.Fprintf(os.Stderr, "Alas, there's been an error: %v\n", err)
		}
		cliutil.Exit(1)
	}

	plugins.CallHook(plugin.HookShutdown)
	plugins.Close()
	fetcher.CloseConnections()
	fetcher.CloseDebugFiles()
}

func runSubcommand(args []string) {
	if len(args) <= 1 {
		return
	}

	switch args[1] {
	case "-h", "--help", "help":
		printHelp()
		cliutil.Exit(0)
	case "-v", "--version", "version":
		printVersion()
		cliutil.Exit(0)
	case "update":
		refuseArguments(args)
		if err := updater.RunUpdateCLI(); err != nil {
			fmt.Fprintf(os.Stderr, "update failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "daemon":
		daemoncmd.Run(args[2:])
		cliutil.Exit(0)
	case "oauth", "gmail":
		oauthcmd.Run(args[2:])
		cliutil.Exit(0)
	case "send":
		send.RunSendCLI(args[2:], cliutil.Exit)
		cliutil.Exit(0)
	case "apply":
		if err := matchaCli.RunApply(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "apply failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "send-patch":
		if err := matchaCli.RunSendPatch(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "send-patch failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "install":
		if err := matchaCli.RunInstall(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "config":
		if err := matchaCli.RunConfig(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "config failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "contacts":
		handleContactsSubcommand(args)
	case "dict":
		if err := matchaCli.RunDict(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "dict: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "setup-mailto":
		refuseArguments(args)
		if err := matchaCli.SetupMailto(); err != nil {
			fmt.Fprintf(os.Stderr, "setup-mailto failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "setup-protocol":
		refuseArguments(args)
		if err := matchaCli.SetupProtocolHandler(); err != nil {
			fmt.Fprintf(os.Stderr, "setup-protocol failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "helper":
		if err := matchaCli.RunHelper(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "helper: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	case "marketplace":
		refuseArguments(args)
		_, _ = setupLogging(false)
		if cfg, err := config.LoadConfigWithoutPasswords(); err == nil {
			config.MouseEnabled = cfg.MouseEnabled
			if cfg.Theme != "" {
				theme.SetTheme(cfg.Theme)
			}
		}
		tui.RebuildStyles()
		screen := newFullscreenModel(tui.NewMarketplace(true))
		_, err := tea.NewProgram(screen).Run()
		screen.restorePointer(os.Stdout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "marketplace failed: %v\n", err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	default:
		runMailSubcommand(args)
	}
}

// refuseArguments exits if a command that takes no arguments got some, so that
// `matcha update --help` does not start an update.
func refuseArguments(args []string) {
	if len(args) > 2 {
		fmt.Fprintf(os.Stderr, "matcha %s takes no arguments\n", args[1])
		cliutil.Exit(1)
	}
}

func runMailSubcommand(args []string) {
	runManage := func(subArgs []string) error {
		return matchaCli.RunManage(append([]string{args[1]}, subArgs...))
	}
	handlers := map[string]func([]string) error{
		"folders":     matchaCli.RunFolders,
		"list":        matchaCli.RunList,
		"read":        matchaCli.RunRead,
		"search":      matchaCli.RunSearch,
		"archive":     runManage,
		"delete":      runManage,
		"mark-read":   runManage,
		"mark-unread": runManage,
		"move":        runManage,
	}
	if fn, ok := handlers[args[1]]; ok {
		if err := fn(args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "%s failed: %v\n", args[1], err)
			cliutil.Exit(1)
		}
		cliutil.Exit(0)
	}
	if !strings.HasPrefix(strings.ToLower(args[1]), "mailto:") {
		fmt.Fprintf(os.Stderr, "unknown command %q, see matcha help\n", args[1])
		cliutil.Exit(1)
	}
}

func handleContactsSubcommand(args []string) {
	if len(args) > 2 {
		switch args[2] {
		case "export":
			if err := matchaCli.RunContactsExport(args[3:]); err != nil {
				fmt.Fprintf(os.Stderr, "contacts export failed: %v\n", err)
				cliutil.Exit(1)
			}
			cliutil.Exit(0)
		case "sync":
			if err := matchaCli.RunContactsSync(args[3:]); err != nil {
				fmt.Fprintf(os.Stderr, "contacts sync failed: %v\n", err)
				cliutil.Exit(1)
			}
			cliutil.Exit(0)
		}
	}
	fmt.Fprintln(os.Stderr, "usage: matcha contacts <export|sync>")
	cliutil.Exit(1)
}

func parseMailto(args []string) *url.URL {
	if len(args) > 1 && strings.HasPrefix(strings.ToLower(args[1]), "mailto:") {
		if u, err := url.Parse(args[1]); err == nil {
			return u
		}
	}
	return nil
}

// parseMatchaInstallURL checks whether the first argument is a
// matcha:install:<slug> URL and returns the slug.
func parseMatchaInstallURL(args []string) string {
	if len(args) <= 1 {
		return ""
	}
	arg := strings.ToLower(args[1])
	if !strings.HasPrefix(arg, "matcha:install:") {
		return ""
	}
	slug := strings.TrimSpace(args[1][len("matcha:install:"):])
	if slug == "" {
		return ""
	}
	return slug
}

// initLanguage loads the translations and picks the language of the system,
// for the screens before there is a config that can be read.
func initLanguage() {
	if err := i18n.Init("en"); err != nil {
		log.Printf("Failed to initialize i18n: %v", err)
		return
	}
	if err := i18n.GetManager().SetLanguage(i18n.DetectLanguage(nil)); err != nil {
		log.Printf("Failed to set language: %v", err)
	}
}

func loadConfigAndSetup() *config.Config {
	if config.IsSecureModeEnabled() {
		tui.RebuildStyles()
		return nil
	}

	cfg, err := config.LoadConfig()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// The sign-in form would replace the file with a new one.
		fmt.Fprintf(os.Stderr, "matcha: %v\n", err)
		cliutil.Exit(1)
	}
	if err == nil {
		loglevel.Verbosef("matcha: loaded config with %d account(s)", len(cfg.GetAccountIDs()))
		if migrateErr := config.MigrateContactsCacheUsage(cfg.GetAccountIDs()); migrateErr != nil {
			log.Printf("warning: contacts migration failed: %v", migrateErr)
		}
		if cfg.Theme != "" {
			theme.SetTheme(cfg.Theme)
		}
		lang := i18n.DetectLanguage(cfg)
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			log.Printf("Failed to set language %s: %v", lang, err)
		}
	}
	tui.RebuildStyles()
	_ = config.EnsurePGPDir()

	return cfg
}

const logFileName = "matcha.log"

// setupLogging sends the standard logger to the matcha log file and, with
// --logs, to the in-app log panel. Nothing is written to stdout/stderr while
// the TUI runs, because that output would corrupt the screen.
func setupLogging(showLogPanel bool) (<-chan logging.Entry, *tui.LogPanel) {
	var writers []io.Writer
	if f := logging.OpenFile(logFileName); f != nil {
		writers = append(writers, f)
	}

	var (
		logCh    <-chan logging.Entry
		logPanel *tui.LogPanel
	)
	if showLogPanel {
		logger := logging.NewBuffer(logging.DefaultMaxEntries)
		logCh = logger.Subscribe()
		logPanel = tui.NewLogPanel(logger)
		writers = append(writers, logger)
	}

	switch len(writers) {
	case 0:
		log.SetOutput(io.Discard)
	case 1:
		log.SetOutput(writers[0])
	default:
		log.SetOutput(io.MultiWriter(writers...))
	}
	return logCh, logPanel
}

func setupPlugins(cfg *config.Config) *plugin.Manager {
	plugins := plugin.NewManager()
	plugins.LoadPlugins()
	if cfg != nil {
		plugins.LoadSettingValues(cfg.PluginSettings)
	}
	return plugins
}

func setupBodyTransformer(initialModel *app.Model, plugins *plugin.Manager) {
	tui.BodyTransformer = func(body string, email fetcher.Email) string {
		folder := "INBOX"
		if initialModel.FolderInbox() != nil {
			folder = initialModel.FolderInbox().GetCurrentFolder()
		}
		t := plugins.EmailToTable(email.UID, email.From, email.To, email.Subject, email.Date, email.IsRead, email.AccountID, folder)
		return plugins.CallBodyRenderHook(t, body, email.Body)
	}
}

func startMacOSSync(cfg *config.Config) {
	if runtime.GOOS != "darwin" {
		return
	}

	disableNotifications := false
	if cfg != nil {
		disableNotifications = cfg.DisableNotifications
	}
	if disableNotifications {
		return
	}

	var accountIDs []string
	if cfg != nil {
		accountIDs = cfg.GetAccountIDs()
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("panic in macOS sync goroutine: %v", r)
			}
		}()
		// Reuse the loaded config: SyncMacOSContacts reloads it, re-running
		// pass_cmd and keyring lookups while the TUI owns the terminal.
		_ = config.SyncMacOSContactsForAccounts(accountIDs)
	}()
}

// syncNativeTheme applies the macOS appearance before the program starts:
// the renderer reads theme.ActiveTheme without synchronization, so it must
// not be written from a background goroutine while the TUI runs.
func syncNativeTheme(cfg *config.Config) {
	if runtime.GOOS != "darwin" || (cfg != nil && cfg.DisableNotifications) {
		return
	}
	if t, err := theme.MacOSNativeTheme(); err == nil {
		theme.SetNative(t)
		tui.RebuildStyles()
	}
}

// ensureProtocolHandler registers the matcha: URL scheme handler once.
// A sentinel file (~/.config/matcha/.protocol_registered) prevents
// re-running on every launch. Failures are logged but never fatal.
func ensureProtocolHandler() {
	dir, err := config.GetConfigDir()
	if err != nil {
		return
	}
	sentinel := filepath.Join(dir, ".protocol_registered")
	if _, err := os.Stat(sentinel); err == nil {
		return // already registered
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("panic in protocol handler setup: %v", r)
			}
		}()
		// The CLI helper prints progress; the TUI owns the screen now.
		if err := matchaCli.SetupProtocolHandlerTo(io.Discard); err != nil {
			// Remember the attempt anyway: retrying rebuilds the app bundle on
			// every launch. `matcha setup-protocol` can be run by hand.
			log.Printf("warning: could not register matcha: protocol: %v", err)
		}
		_ = os.WriteFile(sentinel, []byte("1"), 0644)
	}()
}

func printHelp() {
	fmt.Print(`matcha - a terminal email client

Usage:
  matcha [flags]            Launch the TUI (default)
  matcha <command> [args]

Commands:
  send             Send an email from the command line
  folders          List the folders of an account
  list             List the messages in a folder
  read             Print one message
  search           Search a folder
  archive          Archive messages
  delete           Delete messages
  mark-read        Mark messages as read
  mark-unread      Mark messages as unread
  move             Move messages to another folder
  apply            Apply a patch from a git-format-patch email
  send-patch       Send a git-format-patch email
  contacts         Manage contacts (export, sync)
  config           View or edit configuration
  dict             Manage the spellcheck dictionary
  install          Install a plugin
  marketplace      Browse the plugin marketplace
  daemon           Run the background sync daemon
  oauth, gmail     Manage OAuth / Gmail authentication
  setup-mailto     Register matcha as the mailto: handler
  setup-protocol   Register the matcha: URL scheme handler
  update           Update matcha to the latest release
  version          Print version information
  help             Show this help

Flags:
  --debug          Enable debug logging
  --verbose, -V    Enable verbose logging
  --logs           Show the in-app log panel
  -h, --help       Show this help
  -v, --version    Print version information

Run 'matcha <command> --help' for more information on a command.
`)
}

func printVersion() {
	fmt.Printf("matcha version %s", version)
	if commit != "" {
		fmt.Printf(" (%s)", commit)
	}
	if date != "" {
		fmt.Printf(" built on %s", date)
	}
	fmt.Println()
}

// build names this binary by its version and commit. Binaries built without
// the release flags carry the commit in the module version Go gives them.
func build() string {
	id := commit
	if info, ok := debug.ReadBuildInfo(); ok && id == "" && info.Main.Version != "(devel)" {
		id = info.Main.Version
	}
	if id == "" {
		return version
	}
	return fmt.Sprintf("%s (%s)", version, id)
}

// fullscreenModel runs a standalone TUI screen in the alternate screen with
// the configured mouse mode, like the main application does. It also follows
// the main application's pointer rules (hover, pointer shapes and reusing
// the last frame for pointer moves that change nothing) and terminal color
// detection, so the screen looks and behaves the same in both.
type fullscreenModel struct {
	tea.Model
	// pointerKnown is false until the pointer is seen and again after a key
	// press, which hides it the way terminals do while typing. pointerX and
	// pointerY are where it was last seen.
	pointerKnown       bool
	pointerX, pointerY int
	// shapes keeps the terminal's pointer shape (OSC 22) in step with the
	// screen's PointerShape.
	shapes tui.PointerShapes
	// frame is the last rendered screen. reuseView tells View to return it
	// as is, because the update since it was rendered changed nothing on
	// screen: a pointer move over nothing new, or a pointer shape write
	// handed back by Bubble Tea. All-motion mouse reporting sends a move for
	// every cell the pointer crosses, far too many to render each.
	frame     tea.View
	hasFrame  bool
	reuseView bool
}

// newFullscreenModel wraps screen for running on its own. The wrapper is a
// pointer so the pointer shape state it keeps outlives the program, for
// restorePointer.
func newFullscreenModel(screen tea.Model) *fullscreenModel {
	return &fullscreenModel{Model: screen}
}

// Init also asks for the terminal's background color, which the selection,
// hover and border colors are derived from.
func (m *fullscreenModel) Init() tea.Cmd {
	return tea.Batch(m.Model.Init(), tea.RequestBackgroundColor)
}

// Update handles the pointer and terminal color messages the way the main
// application does and passes everything else to the screen.
func (m *fullscreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.reuseView = false
	if cmd, ok := m.shapes.Written(msg); ok {
		// The terminal received a pointer shape: nothing else changed.
		m.reuseView = true
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.MouseMotionMsg:
		// A pointer move without a button is hover: as in the main
		// application, screens get it through Hover, never in Update.
		if msg.Button == tea.MouseNone {
			m.seePointer(msg.X, msg.Y)
			if !m.hover(msg.X, msg.Y) {
				m.reuseView = true
			}
			return m, m.pointerShapeCmd()
		}
	case tui.HintPressMsg:
		return m, m.pressHint(msg.Key)
	case tea.KeyPressMsg:
		m.pointerKnown = false
		m.hover(-1, -1)
	case tea.BackgroundColorMsg:
		tui.SetTerminalBackground(msg.Color, msg.IsDark())
		tui.RebuildStyles()
		return m, nil
	case tea.ColorProfileMsg:
		tui.SetColorProfile(msg.Profile)
		tui.RebuildStyles()
		return m, nil
	}
	if mouse, ok := msg.(tea.MouseMsg); ok {
		m.seePointer(mouse.Mouse().X, mouse.Mouse().Y)
	}
	var cmd tea.Cmd
	m.Model, cmd = m.Model.Update(msg)
	return m, tea.Batch(cmd, m.pointerShapeCmd())
}

// seePointer records where a mouse event saw the pointer.
func (m *fullscreenModel) seePointer(x, y int) {
	m.pointerKnown, m.pointerX, m.pointerY = true, x, y
}

// pressHint handles a key pressed by clicking a key hint as the main
// application does: the screen gets the key as typed, but the pointer is
// still over the hint, so instead of hiding it the screen is hovered where
// it rests, lighting up what now lies under it.
func (m *fullscreenModel) pressHint(key tea.KeyPressMsg) tea.Cmd {
	var cmd tea.Cmd
	m.Model, cmd = m.Model.Update(key)
	if m.pointerKnown {
		m.hover(m.pointerX, m.pointerY)
	}
	return tea.Batch(cmd, m.pointerShapeCmd())
}

// hover tells the screen where the pointer is, (-1, -1) when it is hidden,
// and reports whether that changed what the screen draws. A screen that
// shows no hover never changes.
func (m *fullscreenModel) hover(x, y int) bool {
	if h, ok := m.Model.(tui.Hoverer); ok {
		return h.Hover(x, y)
	}
	return false
}

// pointerShapeCmd switches the terminal's pointer to the shape the screen
// asks for, the default one while the pointer is hidden, writing it only
// when it changed.
func (m *fullscreenModel) pointerShapeCmd() tea.Cmd {
	shape := ""
	if s, ok := m.Model.(tui.PointerShaper); ok && m.pointerKnown {
		shape = s.PointerShape()
	}
	return m.shapes.Show(shape)
}

// View renders the screen in the alternate screen with the configured mouse
// mode. Right after an update that changed nothing on screen it returns the
// previous frame instead.
func (m *fullscreenModel) View() tea.View {
	if m.reuseView && m.hasFrame {
		m.reuseView = false
		return m.frame
	}
	m.reuseView = false
	v := m.Model.View()
	v.AltScreen = true
	if config.MouseEnabled != nil && *config.MouseEnabled {
		// All motion reports pointer moves without a button, for hover.
		v.MouseMode = tea.MouseModeAllMotion
	}
	m.frame, m.hasFrame = v, true
	return v
}

// restorePointer writes the default pointer shape to w when the screen left
// the terminal on another one. Screens quit with tea.Quit, which ends the
// program before any further output, so this runs once the program has
// returned; without it the shell would keep the screen's last shape.
func (m *fullscreenModel) restorePointer(w io.Writer) {
	reset := m.shapes.Reset()
	if reset == nil {
		return
	}
	if raw, ok := reset().(tea.RawMsg); ok {
		// A failed write leaves the shape as it is; there is nothing else
		// to restore it with.
		_, _ = fmt.Fprint(w, raw.Msg)
	}
}
