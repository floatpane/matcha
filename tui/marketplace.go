package tui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/httpclient"
	"github.com/floatpane/matcha/internal/marketplace"
	"github.com/floatpane/matcha/plugins"
)

type marketplaceState int

const (
	marketplaceLoading marketplaceState = iota
	marketplaceReady
	marketplaceError
)

// RegistryFetchedMsg signals that the plugin registry was fetched.
type RegistryFetchedMsg struct {
	Entries []plugins.PluginEntry
	Err     error
}

// MarketplacePlugin wraps marketplace.PluginInfo for TUI display
type MarketplacePlugin struct {
	Info marketplace.PluginInfo
	File string // derived filename
}

// PluginInstalledMsg signals that a plugin was installed from the marketplace.
type PluginInstalledMsg struct {
	Name string
	Err  error
}

// PluginDeletedMsg signals that a plugin was deleted from the marketplace.
type PluginDeletedMsg struct {
	Name string
	Err  error
}

// mpStatusClearMsg clears the transient status line, unless a newer status
// replaced the one it was scheduled for.
type mpStatusClearMsg struct{ seq int }

const (
	// mpStatusTTL is how long a result message stays in the status line.
	mpStatusTTL = 4 * time.Second
	// mpErrorTTL is how long an error stays in the status line.
	mpErrorTTL = 8 * time.Second
	// mpEntryHeight is the number of rows one plugin entry takes.
	mpEntryHeight = 2
	// mpDescIndent is the cells before an entry's description, which sits
	// under its title.
	mpDescIndent = 4
	// mpMinEntries is how many entries the panel keeps room for before the
	// logo above it gives way.
	mpMinEntries = 3
	// mpFooterRows is the rows below the panel: the status line and the
	// key help.
	mpFooterRows = 2
)

// mpGap separates the parts of an entry's title row.
const mpGap = "  "

// mpVerifiedGlyph follows the name of a verified author.
const mpVerifiedGlyph = "✓"

// Marketplace lists the plugins of the plugin registry to install or
// delete. It is a value: Update returns it changed.
type Marketplace struct {
	entries           []plugins.PluginEntry
	installed         map[string]bool
	cursor            int
	offset            int // first entry on screen; window keeps the cursor in view
	width             int
	height            int
	state             marketplaceState
	status            string // transient status message
	statusSeq         int    // bumped on every status change so stale clears are ignored
	statusBusy        bool   // status describes a running install/delete
	standalone        bool   // true when launched via `matcha marketplace` (not from main menu)
	clicks            clickTracker
	confirmingInstall bool // true when prompting the user to confirm plugin installation
	installTarget     plugins.PluginEntry
	confirmingDelete  bool   // true when prompting the user to confirm plugin removal
	deleteTarget      string // name of the plugin pending deletion
	// spin animates the loading screen.
	spin spinner.Model
	// mouse is the state the pointer changes, shared by every copy of the
	// marketplace (see mpMouse). A zero Marketplace has none: it shows no
	// hover and its scrollbar only jumps.
	mouse *mpMouse
}

// mpMouse is the marketplace's mouse state. The marketplace is a value that
// Update hands back changed, but Hover hands nothing back: what the pointer
// changes, its position and the end of a scrollbar drag, lives behind a
// pointer every copy of the marketplace shares.
type mpMouse struct {
	pointer pointerPos
	// bar holds the drag state of the entries' scrollbar.
	bar Scrollbar
	// hover is what lies under the pointer, kept until Update changes the
	// marketplace (see hoverState).
	hover *mpHover
}

// mpHover is the frame the pointer was last mapped through and what lies
// under the pointer in it. It is kept while the marketplace stays as it is,
// so pointer moves lay nothing out (the logo is drawn to be measured) and
// PointerShape reuses what Hover found.
type mpHover struct {
	frame  mpFrame
	target mpTarget
}

// NewMarketplace creates the marketplace, loading the plugin registry.
func NewMarketplace(standalone bool) Marketplace {
	return Marketplace{
		installed:  installedPlugins(),
		standalone: standalone,
		spin:       spinner.New(spinner.WithSpinner(spinner.Dot)),
		mouse:      &mpMouse{},
	}
}

// Init fetches the registry and starts the loading spinner.
func (m Marketplace) Init() tea.Cmd {
	// Try the new marketplace API first; it falls back to the old registry.
	if m.spinning() {
		return tea.Batch(fetchFromNewMarketplace, m.spin.Tick)
	}
	return fetchFromNewMarketplace
}

// TakesText implements TextTaker.
func (m Marketplace) TakesText() bool { return false }

// spinning reports whether the loading spinner runs: while the registry
// loads, in a marketplace that has one.
func (m Marketplace) spinning() bool {
	return m.state == marketplaceLoading && len(m.spin.Spinner.Frames) > 0
}

// dialogOpen reports whether a confirmation prompt is on screen. Prompts are
// modal: mouse input must not move the cursor behind them.
func (m Marketplace) dialogOpen() bool {
	return m.confirmingInstall || m.confirmingDelete
}

// setStatus shows text in the status line. A ttl > 0 clears it after that
// long; ttl == 0 marks a running operation that stays until its result.
func (m *Marketplace) setStatus(text string, ttl time.Duration) tea.Cmd {
	m.statusSeq++
	m.status = text
	m.statusBusy = ttl == 0
	if ttl == 0 {
		return nil
	}
	seq := m.statusSeq
	return tea.Tick(ttl, func(time.Time) tea.Msg { return mpStatusClearMsg{seq: seq} })
}

// clearStatus removes the status line.
func (m *Marketplace) clearStatus() {
	m.statusSeq++
	m.status = ""
	m.statusBusy = false
}

// moveCursor moves the selection by delta, keeping it on screen. Moving away
// dismisses a finished operation's message.
func (m *Marketplace) moveCursor(delta int) {
	if len(m.entries) == 0 {
		return
	}
	next := max(0, min(len(m.entries)-1, m.cursor+delta))
	if next == m.cursor {
		return
	}
	m.cursor = next
	if !m.statusBusy {
		m.clearStatus()
	}
	m.offset, _ = m.window()
}

// scrollTo shows the entries from offset on, as the scrollbar asks, moving
// the cursor along when it would leave the screen.
func (m *Marketplace) scrollTo(offset, visible int) {
	m.offset = max(0, min(offset, len(m.entries)-visible))
	m.cursor = max(m.offset, min(m.cursor, m.offset+visible-1))
}

// promptInstall asks to install the entry under the cursor.
func (m Marketplace) promptInstall() (tea.Model, tea.Cmd) {
	if m.cursor < 0 || m.cursor >= len(m.entries) {
		return m, nil
	}
	entry := m.entries[m.cursor]
	if m.installed[entry.Name] {
		// m is a value: update it before it is returned.
		cmd := m.setStatus(fmt.Sprintf("%s is already installed", entry.Name), mpStatusTTL)
		return m, cmd
	}
	m.confirmingInstall = true
	m.installTarget = entry
	return m, nil
}

func fetchFromNewMarketplace() tea.Msg {
	plugins, err := marketplace.ListPlugins()
	if err != nil {
		// Fallback to old registry
		return fetchRegistry()
	}

	marketplacePlugins := make([]MarketplacePlugin, len(plugins))
	for i, p := range plugins {
		marketplacePlugins[i] = MarketplacePlugin{
			Info: p,
			File: p.Name + ".lua",
		}
	}

	return RegistryFetchedMsg{
		Entries: convertToPluginEntries(marketplacePlugins),
		Err:     nil,
	}
}

func convertToPluginEntries(mpPlugins []MarketplacePlugin) []plugins.PluginEntry {
	entries := make([]plugins.PluginEntry, len(mpPlugins))
	for i, mp := range mpPlugins {
		entries[i] = plugins.PluginEntry{
			Name:              mp.Info.Name,
			Title:             mp.Info.Title,
			Description:       mp.Info.Description,
			File:              mp.File,
			URL:               mp.Info.RepositoryURL,
			AuthorDisplayName: mp.Info.Author.DisplayName,
			AuthorVerified:    mp.Info.IsTrustedAuthor(),
		}
	}
	return entries
}

func fetchRegistry() tea.Msg {
	entries, err := plugins.FetchRegistry()
	return RegistryFetchedMsg{Entries: entries, Err: err}
}

// Update handles the registry and plugin results, the status line, the
// spinner, the screen size, the mouse and the keys. The kept hover is
// dropped first: the message may change what is drawn where.
func (m Marketplace) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.mouse != nil {
		m.mouse.hover = nil
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if m.state != marketplaceReady || m.dialogOpen() {
			return m, nil
		}
		switch msg.Button {
		case tea.MouseWheelDown:
			m.moveCursor(1)
		case tea.MouseWheelUp:
			m.moveCursor(-1)
		default:
		}
		return m, nil

	case tea.MouseClickMsg:
		return m.handleClick(msg)

	case tea.MouseMotionMsg:
		return m.dragScrollbar(msg.Y), nil

	case tea.MouseReleaseMsg:
		if m.mouse != nil {
			m.mouse.bar.Release()
		}
		return m, nil

	case spinner.TickMsg:
		if !m.spinning() {
			// Loaded: let the spinner's ticks stop.
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.offset, _ = m.window()
		return m, nil

	case mpStatusClearMsg:
		if msg.seq == m.statusSeq {
			m.clearStatus()
		}
		return m, nil

	case NotifyMsg:
		// Inside the app, the app shows notifications itself. Standalone
		// (`matcha marketplace`) there is nobody else to show them.
		if m.standalone {
			cmd := m.setStatus(msg.Message, mpErrorTTL)
			return m, cmd
		}
		return m, nil

	case RegistryFetchedMsg:
		if msg.Err != nil {
			m.state = marketplaceError
			return m, func() tea.Msg { return NotifyMsg{Message: msg.Err.Error()} }
		}
		m.entries = msg.Entries
		m.state = marketplaceReady
		return m, nil

	case PluginInstalledMsg:
		if msg.Err != nil {
			m.clearStatus() // drop "Installing…"
			return m, func() tea.Msg {
				return NotifyMsg{Message: fmt.Sprintf("Failed to install %s: %v", msg.Name, msg.Err)}
			}
		}
		if m.installed == nil {
			m.installed = make(map[string]bool)
		}
		m.installed[msg.Name] = true
		cmd := m.setStatus(fmt.Sprintf("Installed %s", msg.Name), mpStatusTTL)
		return m, cmd

	case PluginDeletedMsg:
		if msg.Err != nil {
			m.clearStatus() // drop "Deleting…"
			return m, func() tea.Msg {
				return NotifyMsg{Message: fmt.Sprintf("Failed to delete %s: %v", msg.Name, msg.Err)}
			}
		}
		delete(m.installed, msg.Name)
		cmd := m.setStatus(fmt.Sprintf("Deleted %s", msg.Name), mpStatusTTL)
		return m, cmd

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)
	}
	return m, nil
}

func (m Marketplace) handleKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	kb := config.Keybinds

	// Confirmation dialog takes over input regardless of state.
	if m.confirmingDelete {
		switch msg.String() {
		case "y", "Y":
			target := m.deleteTarget
			m.confirmingDelete = false
			m.deleteTarget = ""
			m.setStatus(fmt.Sprintf("Deleting %s...", target), 0)
			return m, deletePlugin(target)
		case "n", "N", kb.Global.Cancel:
			m.confirmingDelete = false
			m.deleteTarget = ""
			return m, nil
		}
		return m, nil
	}

	if m.confirmingInstall {
		switch msg.String() {
		case "y", "Y":
			entry := m.installTarget
			m.confirmingInstall = false
			m.installTarget = plugins.PluginEntry{}
			if entry.AuthorVerified {
				m.setStatus(fmt.Sprintf("Installing %s...", entry.Name), 0)
			} else {
				m.setStatus(fmt.Sprintf("Installing %s (unverified author)...", entry.Name), 0)
			}
			return m, installPlugin(entry)
		case "n", "N", kb.Global.Cancel:
			m.confirmingInstall = false
			m.installTarget = plugins.PluginEntry{}
			return m, nil
		}
		return m, nil
	}

	if m.state != marketplaceReady {
		if msg.String() == "q" || msg.String() == kb.Global.Cancel || msg.String() == kb.Global.Quit {
			if m.standalone {
				return m, tea.Quit
			}
			return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
		}
		return m, nil
	}

	switch msg.String() {
	case "q", kb.Global.Cancel:
		if m.standalone {
			return m, tea.Quit
		}
		return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
	case kb.Global.Quit:
		return m, tea.Quit
	case "up", kb.Global.NavUp:
		m.moveCursor(-1)
	case keyDown, kb.Global.NavDown:
		m.moveCursor(1)
	case keyEnter:
		return m.promptInstall()
	case kb.Inbox.Delete:
		if m.cursor < len(m.entries) {
			entry := m.entries[m.cursor]
			if m.installed[entry.Name] {
				m.confirmingDelete = true
				m.deleteTarget = entry.Name
				return m, nil
			}
		}
	}
	return m, nil
}

// mpFrame is the marketplace laid out at its size: the logo, the panel of
// entries, the status line and the key help. The view draws a frame and the
// mouse is mapped through the same frame, so what is drawn is what is hit.
// Building one reads the model and never changes it.
type mpFrame struct {
	width, height int
	// logo is the logo, or a plugin's banner, drawn from screen cell
	// (logoX, logoY); none when the screen has no room for it.
	logo         []string
	logoX, logoY int
	// panel is drawn from screen row panelY. Its entry rows are the listW
	// x listRows cells from screen cell (listX, listY).
	panel                         Panel
	panelY                        int
	listX, listY, listW, listRows int
	// visible is how many entries fit; start..end of the total entries
	// are on screen.
	visible, start, end, total int
	// statusY and hintsY are the rows of the status line and the key help.
	statusY, hintsY int
	hints           []keyHint
	// dialog is the open confirmation, if any.
	dialog *lsConfirmBox
}

// mpLogo returns the logo drawn above the entries (the plugin banner when
// one is set) without the blank lines around it, and its width.
func mpLogo() ([]string, int) {
	lines := strings.Split(renderLogo(choiceLogo), "\n")
	blank := func(line string) bool { return strings.TrimSpace(ansi.Strip(line)) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	width := 0
	for _, line := range lines {
		width = max(width, ansi.StringWidth(line))
	}
	return lines, width
}

// mpGeometry lays out a w x h screen: the logo centred at the top, between
// blank rows, when the screen has room for it and still mpMinEntries
// entries; the panel of entries below it; and the status line and the key
// help on the last two rows.
func mpGeometry(w, h int) mpFrame {
	f := mpFrame{width: w, height: h, statusY: h - 2, hintsY: h - 1}
	top := 0
	logo, logoW := mpLogo()
	if len(logo) > 0 && logoW <= w && h-mpFooterRows-len(logo)-2 >= 2+mpMinEntries*mpEntryHeight {
		f.logo, f.logoX, f.logoY = logo, (w-logoW)/2, 1
		top = len(logo) + 2
	}
	f.panelY = top
	f.panel = Panel{Title: t("marketplace.title"), Width: w, Height: max(0, h-mpFooterRows-top)}
	x, y, iw, ih := f.panel.Inner()
	f.listX, f.listY, f.listW, f.listRows = x, top+y, iw, ih
	f.visible = max(1, ih/mpEntryHeight)
	return f
}

// window returns the range of entries on screen. The stored offset is
// clamped so the cursor stays visible even after the terminal shrank; the
// view and the click mapping share it.
func (m Marketplace) window() (start, end int) {
	w, h := lsScreenSize(m.width, m.height)
	return m.windowOf(mpGeometry(w, h).visible)
}

// windowOf is window for a panel with room for visible entries.
func (m Marketplace) windowOf(visible int) (start, end int) {
	start = m.offset
	if m.cursor >= start+visible {
		start = m.cursor - visible + 1
	}
	if m.cursor < start {
		start = m.cursor
	}
	start = max(0, min(start, len(m.entries)-visible))
	return start, min(len(m.entries), start+visible)
}

// frame lays the screen out at its current size.
func (m Marketplace) frame() mpFrame {
	w, h := lsScreenSize(m.width, m.height)
	f := mpGeometry(w, h)
	f.hints = hintsFromHelp(keybindHelp("marketplace.help"))
	if m.state == marketplaceReady {
		f.total = len(m.entries)
		f.start, f.end = m.windowOf(f.visible)
		if len(m.entries) > 0 {
			f.panel.Footer = fmt.Sprintf("%d/%d", m.cursor+1, len(m.entries))
		}
	}
	if lines := m.dialogLines(); len(lines) > 0 {
		box := lsConfirm{Lines: lines}.layout(w, h)
		f.dialog = &box
	}
	return f
}

// dialogLines are the lines of the open confirmation: what to delete, or
// what to install, by whom and, for an unverified author, a warning.
func (m Marketplace) dialogLines() []lsLine {
	switch {
	case m.confirmingDelete:
		return []lsLine{
			{Text: t("marketplace.delete_confirm"), Style: lsStyles.dangerBold},
			{Text: m.deleteTarget, Style: lsStyles.muted},
		}
	case m.confirmingInstall:
		entry := m.installTarget
		question := lsLine{Text: tpl("marketplace.install_confirm", map[string]any{"title": entry.Title}), Style: lsStyles.accentBold}
		lines := []lsLine{question}
		if !entry.AuthorVerified {
			lines[0].Style = lsStyles.dangerBold
			lines = append(lines, lsLine{Text: t("marketplace.unverified_warning"), Style: lsStyles.danger})
		}
		if entry.AuthorDisplayName != "" {
			lines = append(lines, lsLine{Text: tpl("marketplace.install_author", map[string]any{"author": entry.AuthorDisplayName}), Style: lsStyles.muted})
		}
		return lines
	default:
		return nil
	}
}

// scrollbar returns the entries' scrollbar for frame f: the window of
// entries, the drag state of drag and the hover state.
func (f mpFrame) scrollbar(drag Scrollbar, hovered bool) Scrollbar {
	bar := drag
	bar.Total, bar.Visible, bar.Offset = f.total, f.visible, f.start
	bar.SetHovered(hovered)
	return bar
}

// scrollPanel returns the panel with bar drawn on its right border.
func (f mpFrame) scrollPanel(bar *Scrollbar) Panel {
	panel := f.panel
	panel.Scroll = bar
	return panel
}

func getPluginInfo(name string) *marketplace.PluginInfo {
	info, err := marketplace.FetchPluginInfo(name)
	if err != nil {
		return nil
	}
	return info
}

func installPlugin(entry plugins.PluginEntry) tea.Cmd {
	return func() tea.Msg {
		// Try to get plugin info from new marketplace
		pluginInfo := getPluginInfo(entry.Name)

		var data []byte
		var err error

		if pluginInfo != nil {
			// Download from marketplace URL
			data, err = downloadFromURL(pluginInfo.FileURL)
		} else {
			// Fallback to old registry
			data, err = plugins.FetchPlugin(entry)
		}

		if err != nil {
			return PluginInstalledMsg{Name: entry.Name, Err: err}
		}

		cfgDir, err := config.GetConfigDir()
		if err != nil {
			return PluginInstalledMsg{Name: entry.Name, Err: err}
		}

		dir := filepath.Join(cfgDir, "plugins")
		if err := os.MkdirAll(dir, 0750); err != nil {
			return PluginInstalledMsg{Name: entry.Name, Err: err}
		}

		dest := filepath.Join(dir, entry.File)
		if err := os.WriteFile(dest, data, 0644); err != nil {
			return PluginInstalledMsg{Name: entry.Name, Err: err}
		}

		return PluginInstalledMsg{Name: entry.Name}
	}
}

func downloadFromURL(url string) ([]byte, error) {
	client := httpclient.New(httpclient.RegistryFetchTimeout)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build download request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return data, nil
}

func deletePlugin(name string) tea.Cmd {
	return func() tea.Msg {
		cfgDir, err := config.GetConfigDir()
		if err != nil {
			return PluginDeletedMsg{Name: name, Err: err}
		}

		dest := filepath.Join(cfgDir, "plugins", name+".lua")
		if err := os.Remove(dest); err != nil {
			return PluginDeletedMsg{Name: name, Err: err}
		}

		return PluginDeletedMsg{Name: name}
	}
}

func installedPlugins() map[string]bool {
	installed := make(map[string]bool)
	cfgDir, err := config.GetConfigDir()
	if err != nil {
		return installed
	}
	dir := filepath.Join(cfgDir, "plugins")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return installed
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".lua") {
			name := strings.TrimSuffix(e.Name(), ".lua")
			installed[name] = true
		}
	}
	return installed
}

// mpTargetKind is the kind of thing under the pointer.
type mpTargetKind int

const (
	mpTargetNone mpTargetKind = iota
	// mpTargetEntry is an entry, by its index.
	mpTargetEntry
	// mpTargetScrollbar is the entries' scrollbar.
	mpTargetScrollbar
	// mpTargetHint is a key hint of the footer.
	mpTargetHint
	// mpTargetDialog is a button of the open confirmation.
	mpTargetDialog
)

// mpTarget is what lies under the pointer: its kind and which one.
type mpTarget struct {
	kind  mpTargetKind
	index int
}

// targetAt returns what frame f draws at screen cell (x, y). Only things a
// click acts on are targets.
func (m Marketplace) targetAt(f mpFrame, x, y int) mpTarget {
	if x < 0 || y < 0 || x >= f.width || y >= f.height {
		return mpTarget{}
	}
	if f.dialog != nil {
		if button := f.dialog.buttonAt(x, y); button >= 0 {
			return mpTarget{kind: mpTargetDialog, index: button}
		}
		return mpTarget{}
	}
	if y == f.hintsY {
		_, hits := renderHints(f.hints, f.width-2, -1)
		if i := hintAt(hits, x-1); i >= 0 && hits[i].Press != "" {
			return mpTarget{kind: mpTargetHint, index: i}
		}
		return mpTarget{}
	}
	if m.state != marketplaceReady {
		return mpTarget{}
	}
	bar := f.scrollbar(Scrollbar{}, false)
	if _, ok := f.scrollPanel(&bar).HitScrollbar(x, y-f.panelY); ok {
		return mpTarget{kind: mpTargetScrollbar}
	}
	if i, ok := f.entryAt(x, y); ok {
		return mpTarget{kind: mpTargetEntry, index: i}
	}
	return mpTarget{}
}

// entryAt maps a screen cell to the entry drawn there, if any. Cells below
// the last entry on screen map to nothing.
func (f mpFrame) entryAt(x, y int) (int, bool) {
	row := y - f.listY
	if x < f.listX || x >= f.listX+f.listW || row < 0 || row >= min(f.listRows, (f.end-f.start)*mpEntryHeight) {
		return 0, false
	}
	return f.start + row/mpEntryHeight, true
}

// Hover highlights what lies under the pointer (see Hoverer), reporting a
// change only when the highlight drawn changes. Pure motion also proves the
// mouse button is up, so it ends a scrollbar drag whose release was lost. A
// zero Marketplace has nowhere to keep the pointer and shows no hover.
func (m Marketplace) Hover(x, y int) bool {
	if m.mouse == nil {
		return false
	}
	ended := m.mouse.bar.Release()
	h := m.hoverState()
	before := m.drawnHover(h.target)
	if !m.mouse.pointer.set(x, y) {
		return ended
	}
	h.target = m.hoverTarget(h.frame)
	return ended || m.drawnHover(h.target) != before
}

// drawnHover is the hover drawn for target: none over the selected entry,
// whose selection colors win, so Hover reports only changes on screen.
func (m Marketplace) drawnHover(target mpTarget) mpTarget {
	if target.kind == mpTargetEntry && target.index == m.cursor {
		return mpTarget{}
	}
	return target
}

// hoverState returns the hover kept for the marketplace as it is, laying
// the screen out first when Update changed it since. The marketplace must
// have mouse state.
func (m Marketplace) hoverState() *mpHover {
	if m.mouse.hover == nil {
		f := m.frame()
		m.mouse.hover = &mpHover{frame: f, target: m.hoverTarget(f)}
	}
	return m.mouse.hover
}

// hoverTarget is what lies under the pointer in frame f.
func (m Marketplace) hoverTarget(f mpFrame) mpTarget {
	if m.mouse == nil || !m.mouse.pointer.inside {
		return mpTarget{}
	}
	return m.targetAt(f, m.mouse.pointer.x, m.mouse.pointer.y)
}

// PointerShape asks for the pointer hand over what a click acts on.
func (m Marketplace) PointerShape() string {
	if m.mouse == nil || m.hoverState().target.kind == mpTargetNone {
		return ""
	}
	return listScreenPointer
}

// dragState is the scrollbar's drag state.
func (m Marketplace) dragState() Scrollbar {
	if m.mouse == nil {
		return Scrollbar{}
	}
	return m.mouse.bar
}

// handleClick acts on a left click: it answers the confirmation, presses
// the key of a hint, scrolls with the scrollbar, or selects an entry (and
// asks to install it on a double click).
func (m Marketplace) handleClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	f := m.frame()
	target := m.targetAt(f, msg.X, msg.Y)
	switch target.kind {
	case mpTargetDialog:
		key := "n"
		if target.index == lsDialogYes {
			key = "y"
		}
		press, _ := keyPressFromString(key)
		return m.handleKeyPress(press)
	case mpTargetHint:
		return m, hintPressCmd(f.hints[target.index].Press)
	case mpTargetScrollbar:
		bar := f.scrollbar(m.dragState(), true)
		top, _ := f.scrollPanel(&bar).ScrollTrack()
		offset := bar.Press(msg.Y - f.panelY - top)
		if m.mouse != nil {
			m.mouse.bar = bar
		}
		m.scrollTo(offset, f.visible)
	case mpTargetEntry:
		m.moveCursor(target.index - m.cursor)
		if m.clicks.Double(target.index, time.Now()) {
			return m.promptInstall()
		}
	case mpTargetNone:
	}
	return m, nil
}

// dragScrollbar scrolls to where the scrollbar's thumb is dragged, at
// screen row y.
func (m Marketplace) dragScrollbar(y int) Marketplace {
	if m.mouse == nil || !m.mouse.bar.Dragging() || m.state != marketplaceReady {
		return m
	}
	f := m.frame()
	bar := f.scrollbar(m.mouse.bar, true)
	top, _ := f.scrollPanel(&bar).ScrollTrack()
	offset := bar.Drag(y - f.panelY - top)
	m.mouse.bar = bar
	m.scrollTo(offset, f.visible)
	return m
}

// View draws the screen at exactly its size: the logo, the entries in a
// panel (or what keeps them from showing), the status line and the key
// help, with what lies under the pointer highlighted and the open
// confirmation on top. It only reads the model.
func (m Marketplace) View() tea.View {
	f := m.frame()
	return tea.NewView(m.render(f, m.hoverTarget(f)))
}

// render draws frame f with target hover highlighted.
func (m Marketplace) render(f mpFrame, hover mpTarget) string {
	rows := make([]string, f.height)
	put := func(y int, line string) {
		if y >= 0 && y < len(rows) {
			rows[y] = line
		}
	}
	for i, line := range f.logo {
		put(f.logoY+i, strings.Repeat(" ", f.logoX)+line)
	}
	bar := f.scrollbar(m.dragState(), hover.kind == mpTargetScrollbar)
	panel := f.scrollPanel(&bar)
	panel.Lines = m.panelLines(f, hover)
	for i, line := range strings.Split(panel.Render(), "\n") {
		put(f.panelY+i, line)
	}
	if m.status != "" {
		put(f.statusY, " "+lsStyles.muted.Render(truncateLines(m.status, max(1, f.width-2))))
	}
	hint := -1
	if hover.kind == mpTargetHint {
		hint = hover.index
	}
	footer, _ := renderHints(f.hints, f.width-2, hint)
	put(f.hintsY, " "+footer)
	screen := strings.Join(fitLines(rows, f.width, f.height), "\n")
	if f.dialog != nil {
		button := -1
		if hover.kind == mpTargetDialog {
			button = hover.index
		}
		screen = f.dialog.place(screen, button)
	}
	return screen
}

// panelLines draws the panel's content: the entries on screen, or, centred,
// the loading spinner or the error.
func (m Marketplace) panelLines(f mpFrame, hover mpTarget) []string {
	var note string
	switch m.state {
	case marketplaceLoading:
		note = t("common.loading")
		if len(m.spin.Spinner.Frames) > 0 {
			// The frames carry their own trailing space; trimming it keeps
			// one space before the text and the line truly centred.
			note = lsStyles.accent.Render(strings.TrimSpace(m.spin.View())) + " " + note
		}
	case marketplaceError:
		note = lsStyles.danger.Render(t("common.error"))
	case marketplaceReady:
		lines := make([]string, 0, (f.end-f.start)*mpEntryHeight)
		for i := f.start; i < f.end; i++ {
			selected := i == m.cursor
			hovered := hover == mpTarget{kind: mpTargetEntry, index: i}
			title, desc := m.entryRows(m.entries[i], f.listW, selected)
			lines = append(lines, paintRow(title, f.listW, selected, hovered), paintRow(desc, f.listW, selected, hovered))
		}
		return lines
	}
	return append(make([]string, max(0, (f.listRows-1)/2)), lsCenter(note, f.listW))
}

// entryRows builds the two rows of entry e for a panel width cells wide:
// the selection marker and the title (bold when selected), whether it is
// installed and who wrote it (checked when verified), and the description
// under the title.
func (m Marketplace) entryRows(e plugins.PluginEntry, width int, selected bool) (title, desc string) {
	name := fitLabel(e.Title, max(0, width-2))
	if selected {
		name = lsStyles.bold.Render(name)
	}
	title = selectionMarker(selected) + " " + name
	if m.installed[e.Name] {
		title += mpGap + lsStyles.success.Render(t("marketplace.installed"))
	}
	if e.AuthorDisplayName != "" {
		title += mpGap + lsStyles.muted.Render(tpl("marketplace.install_author", map[string]any{"author": e.AuthorDisplayName}))
		if e.AuthorVerified {
			title += " " + lsStyles.success.Render(mpVerifiedGlyph)
		}
	}
	desc = strings.Repeat(" ", mpDescIndent) + lsStyles.muted.Render(fitLabel(e.Description, max(0, width-mpDescIndent)))
	return truncateLines(title, width), desc
}
