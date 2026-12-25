package tui

import (
	"errors"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/passwordstrength"
	"github.com/floatpane/matcha/plugin"
	"github.com/floatpane/matcha/theme"
)

// settingsDoubleClick is the longest gap between two clicks on the same row
// that still counts as a double click.
const settingsDoubleClick = 500 * time.Millisecond

type SettingsPane int

const (
	PaneMenu SettingsPane = iota
	PaneContent
)

type SettingsCategory int

const (
	CategoryGeneral SettingsCategory = iota
	CategoryAccounts
	CategoryTheme
	CategoryMailingLists
	CategoryEncryption
	CategoryPlugins
	CategoryContacts
)

// settingsCategoryCount is the number of entries in the settings menu.
const settingsCategoryCount = int(CategoryContacts) + 1

type Settings struct {
	cfg    *config.Config
	width  int
	height int

	activePane     SettingsPane
	activeCategory SettingsCategory

	// Menu state
	menuCursor int

	// Sub-components states
	generalCursor  int
	accountsCursor int
	themeCursor    int
	listsCursor    int
	// Pending delete prompts. Each category owns its own flag so a prompt can
	// never leak into (and index) another category's list.
	accountsConfirmingDelete bool
	listsConfirmingDelete    bool

	// Contacts state
	contactsCursor     int
	contactsConfirming bool
	contactsList       []config.Contact

	// S/MIME Config fields
	isCryptoConfig     bool
	editingAccountIdx  int
	cryptoFocusIndex   int
	smimeCertInput     textinput.Model
	smimeKeyInput      textinput.Model
	pgpPublicKeyInput  textinput.Model
	pgpPrivateKeyInput textinput.Model
	pgpKeySource       string // "file" or "yubikey"
	smimeSign, pgpSign bool   // the form's Sign By Default switches
	pgpPINInput        textinput.Model

	// Encryption fields
	encPasswordInput    textinput.Model
	encConfirmInput     textinput.Model
	encFocusIndex       int
	encError            string
	encEnabling         bool // EnableSecureMode is running
	encDisabling        bool // DisableSecureMode is running
	confirmingDisable   bool
	passwordMeter       passwordstrength.Meter
	encPasswordStrength passwordstrength.Strength

	// Plugin settings state
	plugins             *plugin.Manager
	pluginListCursor    int
	pluginSelected      string // name of plugin whose settings are open ("" = list view)
	pluginSettingCursor int
	pluginEditing       bool
	pluginEditingKey    string
	pluginEditingType   plugin.SettingType
	pluginInput         textinput.Model

	// scroll holds the scroll state of each page, by page key. Update
	// keeps it in step with what is shown; View only reads it.
	scroll map[string]settingsScroll
	// bar keeps the drag state of the content panel's scrollbar.
	bar Scrollbar
	// pointer is where the mouse pointer rests, for hover, and hover what
	// lies under it, kept while the model stays as it is (see hoverState).
	pointer pointerPos
	hover   *settingsHover

	// Values read from disk, cached so drawing (which hover repeats on
	// every pointer move) does no disk I/O: the themes, whether the
	// global signature is set and which accounts have their own, by
	// account ID, and whether encryption is on. refreshCaches reloads them
	// when a page is entered; the encryption results update secureMode.
	themes            []theme.Theme
	hasSignature      bool
	accountSignatures map[string]bool
	secureMode        bool

	// Double-click detection for content rows.
	lastClickTime time.Time
	lastClickKey  string
	lastClickIdx  int
}

type SettingsState struct {
	ActivePane     SettingsPane
	ActiveCategory SettingsCategory
	MenuCursor     int
	GeneralCursor  int
	AccountsCursor int
	ThemeCursor    int
	ListsCursor    int
	PluginCursor   int
	ContactsCursor int
}

func NewSettings(cfg *config.Config) *Settings {
	if cfg == nil {
		cfg = &config.Config{}
	}

	tiStyles := ThemedTextInputStyles()

	newInput := func(placeholder, prompt string, isPassword bool) textinput.Model {
		t := textinput.New()
		t.Placeholder = placeholder
		t.Prompt = prompt
		t.SetStyles(tiStyles)
		if isPassword {
			t.CharLimit = passwordCharLimit
			t.EchoMode = textinput.EchoPassword
			t.EchoCharacter = '*'
		}
		return t
	}

	m := &Settings{
		cfg:                cfg,
		activePane:         PaneMenu,
		activeCategory:     CategoryGeneral,
		contactsList:       config.GetNamedContacts(),
		smimeCertInput:     newInput("/path/to/cert.pem", "> ", false),
		smimeKeyInput:      newInput("/path/to/private_key.pem", "> ", false),
		pgpPublicKeyInput:  newInput("/path/to/public_key.asc", "> ", false),
		pgpPrivateKeyInput: newInput("/path/to/private_key.asc", "> ", false),
		pgpPINInput:        newInput("YubiKey PIN (6-8 digits)", "> ", true),
		pgpKeySource:       pgpKeySourceFile,
		encPasswordInput:   newInput("Password", "> ", true),
		encConfirmInput:    newInput("Confirm Password", "> ", true),
		passwordMeter:      passwordstrength.NewLibMeter(),
		pluginInput:        newInput("", "> ", false),
		scroll:             make(map[string]settingsScroll),
	}
	m.refreshCaches()
	return m
}

// refreshCaches reloads the values the pages show from disk (see the
// Settings fields). Pages call it when they are entered, never while
// drawing.
func (m *Settings) refreshCaches() {
	m.themes = theme.AllThemes()
	m.hasSignature = config.HasSignature()
	m.accountSignatures = make(map[string]bool, len(m.cfg.Accounts))
	for i := range m.cfg.Accounts {
		m.accountSignatures[m.cfg.Accounts[i].ID] = config.HasAccountSignature(&m.cfg.Accounts[i])
	}
	m.secureMode = config.IsSecureModeEnabled()
}

// SetPlugins attaches the plugin manager so the settings view can list and
// edit plugin-declared settings.
func (m *Settings) SetPlugins(p *plugin.Manager) {
	m.plugins = p
	m.forgetHover()
}

func (m *Settings) GetState() SettingsState {
	return SettingsState{
		ActivePane:     m.activePane,
		ActiveCategory: m.activeCategory,
		MenuCursor:     m.menuCursor,
		GeneralCursor:  m.generalCursor,
		AccountsCursor: m.accountsCursor,
		ThemeCursor:    m.themeCursor,
		ListsCursor:    m.listsCursor,
		PluginCursor:   m.pluginListCursor,
		ContactsCursor: m.contactsCursor,
	}
}

// RestoreState puts back the pane, category and cursors saved by GetState.
// It is called on a Settings fresh from NewSettings, which has just read the
// disk caches and contacts, so it does not read them a second time.
func (m *Settings) RestoreState(state SettingsState) {
	m.activePane = state.ActivePane
	m.activeCategory = state.ActiveCategory
	m.menuCursor = state.MenuCursor
	// The highlighted menu entry always names the category on screen; a
	// state that only sets ActiveCategory must not leave "General" selected.
	if cat := int(state.ActiveCategory); cat >= 0 && cat < settingsCategoryCount {
		m.menuCursor = cat
	}
	m.generalCursor = state.GeneralCursor
	m.accountsCursor = state.AccountsCursor
	m.themeCursor = state.ThemeCursor
	m.listsCursor = state.ListsCursor
	m.pluginListCursor = state.PluginCursor
	m.contactsCursor = state.ContactsCursor
	m.clearPrompts()
	m.forgetHover()
}

func (m *Settings) Init() tea.Cmd {
	return textinput.Blink
}

// TakesText implements TextTaker: a form with text fields is open.
func (m *Settings) TakesText() bool {
	if m.activePane != PaneContent {
		return false
	}
	switch m.activeCategory {
	case CategoryAccounts:
		return m.isCryptoConfig
	case CategoryEncryption:
		return !m.secureMode
	case CategoryPlugins:
		return m.pluginEditing
	default:
		return false
	}
}

// categoriesStartY returns the screen row where the first settings category
// appears: the first inner row of the menu panel.
func (m *Settings) categoriesStartY() int {
	_, y, _, _ := m.frame().menu.Inner()
	return y
}

// Update handles msg and then stores the scroll window the page is shown
// with (see storeScroll). The kept hover is dropped: the message may have
// changed what is drawn where.
func (m *Settings) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.storeScroll()
	model, cmd := m.update(msg)
	m.storeScroll()
	m.forgetHover()
	return model, cmd
}

// update handles the mouse, the screen size, the keys and the results of
// the encryption commands, and passes other messages (cursor blinks) to
// the text inputs of the page shown.
func (m *Settings) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.MouseMsg:
		return m, m.handleMouse(msg)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// A new size lays the pages out anew, each revealing its focus.
		m.scroll = make(map[string]settingsScroll)
		m.resizeInputs()
		return m, nil

	case tea.KeyPressMsg:
		return m.updateKeyPress(msg)

	case SecureModeEnabledMsg:
		m.encEnabling = false
		m.secureMode = config.IsSecureModeEnabled()
		if msg.Err != nil {
			m.encError = msg.Err.Error()
			return m, nil
		}
		m.encError = ""
		m.encPasswordInput.SetValue("")
		m.encConfirmInput.SetValue("")
		m.encPasswordStrength = ""
		m.encPasswordInput.Blur()
		m.encConfirmInput.Blur()
		if m.activeCategory == CategoryEncryption {
			m.leaveContent()
		}
		return m, nil

	case SecureModeDisabledMsg:
		m.encDisabling = false
		m.secureMode = config.IsSecureModeEnabled()
		if msg.Err != nil {
			m.encError = msg.Err.Error()
			return m, nil
		}
		m.encError = ""
		m.confirmingDisable = false
		if m.activeCategory == CategoryEncryption {
			m.leaveContent()
		}
		return m, nil
	}

	// Update text inputs if active
	if m.activePane == PaneContent {
		switch {
		case m.activeCategory == CategoryEncryption:
			m.encPasswordInput, cmd = m.encPasswordInput.Update(msg)
			cmds = append(cmds, cmd)
			m.encConfirmInput, cmd = m.encConfirmInput.Update(msg)
			cmds = append(cmds, cmd)
		case m.activeCategory == CategoryAccounts && m.isCryptoConfig:
			m.smimeCertInput, cmd = m.smimeCertInput.Update(msg)
			cmds = append(cmds, cmd)
			m.smimeKeyInput, cmd = m.smimeKeyInput.Update(msg)
			cmds = append(cmds, cmd)
			m.pgpPublicKeyInput, cmd = m.pgpPublicKeyInput.Update(msg)
			cmds = append(cmds, cmd)
			m.pgpPrivateKeyInput, cmd = m.pgpPrivateKeyInput.Update(msg)
			cmds = append(cmds, cmd)
			m.pgpPINInput, cmd = m.pgpPINInput.Update(msg)
			cmds = append(cmds, cmd)
		case m.activeCategory == CategoryPlugins && m.pluginEditing:
			m.pluginInput, cmd = m.pluginInput.Update(msg)
			cmds = append(cmds, cmd)
		}
	}

	return m, tea.Batch(cmds...)
}

// resizeInputs sizes every text input to the content panel, indented under
// its label. A textinput renders its prompt plus one extra cell for the
// cursor next to the value, so both are subtracted to keep a full field
// from wrapping.
func (m *Settings) resizeInputs() {
	w, h := lsScreenSize(m.width, m.height)
	_, _, inner, _ := Panel{Width: w - settingsMenuWidth(w), Height: h - 1}.Inner()
	width := inner - settingsRowLead
	if width <= 0 {
		return
	}
	for _, in := range []*textinput.Model{
		&m.smimeCertInput, &m.smimeKeyInput, &m.pgpPublicKeyInput,
		&m.pgpPrivateKeyInput, &m.pgpPINInput, &m.pluginInput,
		&m.encPasswordInput, &m.encConfirmInput,
	} {
		in.SetWidth(max(1, width-lipgloss.Width(in.Prompt)-1))
	}
}

func (m *Settings) updateKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.activePane == PaneContent {
		switch msg.String() {
		case "esc":
			// Pages with their own esc handling (prompts, sub-forms) keep it.
			if !m.contentHandlesEsc() {
				m.leaveContent()
				return m, nil
			}
		case keyLeft:
			if m.canFocusSettingsMenuWithLeft() {
				m.leaveContent()
				return m, nil
			}
		}
	}

	if m.activePane == PaneMenu {
		return m.updateMenu(msg)
	}
	switch m.activeCategory {
	case CategoryGeneral:
		return m.updateGeneral(msg)
	case CategoryAccounts:
		return m.updateAccounts(msg)
	case CategoryTheme:
		return m.updateTheme(msg)
	case CategoryMailingLists:
		return m.updateMailingLists(msg)
	case CategoryEncryption:
		return m.updateEncryption(msg)
	case CategoryPlugins:
		return m.updatePlugins(msg)
	case CategoryContacts:
		return m.updateContacts(msg)
	}

	return m, nil
}

// contentHandlesEsc reports whether the active page consumes esc itself
// (cancelling a prompt, closing a sub-form or input) instead of returning to
// the menu.
func (m *Settings) contentHandlesEsc() bool {
	switch m.activeCategory {
	case CategoryAccounts:
		return m.isCryptoConfig || m.accountsConfirmingDelete
	case CategoryMailingLists:
		return m.listsConfirmingDelete
	case CategoryContacts:
		return m.contactsConfirming
	case CategoryEncryption:
		// The password form clears its inputs on esc; the enabled page only
		// keeps esc while its disable prompt is open.
		return !m.secureMode || m.confirmingDisable
	case CategoryPlugins:
		return m.pluginEditing || m.pluginSelected != ""
	case CategoryGeneral, CategoryTheme:
		return false
	default:
		return false
	}
}

// menuBackKey is the key that takes the open page back to the menu as the
// page stands, or "" when none does: a sub-form or a prompt takes esc for
// itself, and left then moves within it. Esc goes back wherever left does,
// and also from the encryption form, which handles esc by going back.
func (m *Settings) menuBackKey() string {
	if !m.contentHandlesEsc() || (m.activeCategory == CategoryEncryption && !m.secureMode) {
		return "esc"
	}
	return ""
}

func (m *Settings) canFocusSettingsMenuWithLeft() bool {
	switch m.activeCategory {
	case CategoryAccounts:
		return !m.isCryptoConfig && !m.accountsConfirmingDelete
	case CategoryMailingLists:
		return !m.listsConfirmingDelete
	case CategoryEncryption:
		return m.secureMode && !m.confirmingDisable
	case CategoryPlugins:
		return !m.pluginEditing && m.pluginSelected == ""
	case CategoryContacts:
		return !m.contactsConfirming
	case CategoryGeneral, CategoryTheme:
		return true
	default:
		return true
	}
}

// clearPrompts cancels every pending confirmation prompt.
func (m *Settings) clearPrompts() {
	m.accountsConfirmingDelete = false
	m.listsConfirmingDelete = false
	m.contactsConfirming = false
	m.confirmingDisable = false
}

// leaveContent returns focus to the menu, dropping any pending prompt so it
// cannot resurface (or act) on another category.
func (m *Settings) leaveContent() {
	m.clearPrompts()
	m.activePane = PaneMenu
	m.forgetHover()
}

// openCategory focuses the content pane of cat, resetting the transient state
// a fresh visit starts from. Keyboard (enter/right) and mouse clicks share it.
func (m *Settings) openCategory(cat SettingsCategory) tea.Cmd {
	m.menuCursor = int(cat)
	m.activeCategory = cat
	m.activePane = PaneContent
	m.clearPrompts()
	m.refreshCaches()
	m.forgetHover()
	m.isCryptoConfig = false
	m.pluginSelected = ""
	m.pluginEditing = false
	m.pluginInput.Blur()

	switch cat {
	case CategoryGeneral, CategoryAccounts, CategoryMailingLists, CategoryPlugins:
		// no extra reset needed
	case CategoryContacts:
		m.contactsList = config.GetNamedContacts()
		m.contactsCursor = min(m.contactsCursor, len(m.contactsList))
	case CategoryTheme:
		// Find current theme index
		for i, t := range m.themes {
			if t.Name == theme.ActiveTheme.Name {
				m.themeCursor = i
				break
			}
		}
	case CategoryEncryption:
		m.encError = ""
		m.encPasswordInput.SetValue("")
		m.encConfirmInput.SetValue("")
		m.encPasswordStrength = ""
		m.encFocusIndex = 0
		// encEnabling/encDisabling are left alone: an operation that is
		// still running must keep blocking a second submit.
		m.encPasswordInput.Blur()
		m.encConfirmInput.Blur()
		if !m.secureMode {
			m.encPasswordInput.Focus()
		}
	}

	return textinput.Blink
}

// rowSelected reports whether list row i is drawn selected: the cursor's
// row, once the page has the focus.
func (m *Settings) rowSelected(cursor, i int) bool {
	return m.activePane == PaneContent && cursor == i
}

// pageSelection is the body row a list page draws selected (-1: none).
func (m *Settings) pageSelection(cursor int) int {
	if m.activePane != PaneContent {
		return -1
	}
	return cursor
}

// fieldFocused reports whether form field i has the keyboard focus, given
// the form's focused field.
func (m *Settings) fieldFocused(focus, i int) bool {
	return m.activePane == PaneContent && focus == i
}

func (m *Settings) updateMenu(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		m.menuCursor = (m.menuCursor - 1 + settingsCategoryCount) % settingsCategoryCount
	case keyDown, "j":
		m.menuCursor = (m.menuCursor + 1) % settingsCategoryCount
	case keyRight, "l", keyEnter:
		return m, m.openCategory(SettingsCategory(m.menuCursor))
	case "esc":
		return m, func() tea.Msg { return GoToChoiceMenuMsg{} }
	}
	m.activeCategory = SettingsCategory(m.menuCursor)
	return m, nil
}

// listCursor returns the cursor of the active list page and its entry count,
// or nil for pages that are forms rather than lists.
func (m *Settings) listCursor() (*int, int) {
	switch m.activeCategory {
	case CategoryGeneral:
		return &m.generalCursor, len(m.buildGeneralOptions())
	case CategoryAccounts:
		if m.isCryptoConfig {
			return nil, 0
		}
		return &m.accountsCursor, len(m.cfg.Accounts) + 1
	case CategoryTheme:
		return &m.themeCursor, len(m.themes)
	case CategoryMailingLists:
		return &m.listsCursor, len(m.cfg.MailingLists) + 1
	case CategoryContacts:
		return &m.contactsCursor, len(m.contactsList) + 1
	case CategoryPlugins:
		if m.plugins == nil || m.pluginEditing {
			return nil, 0
		}
		if m.pluginSelected == "" {
			return &m.pluginListCursor, len(m.plugins.Schemas())
		}
		return &m.pluginSettingCursor, len(m.plugins.Schema(m.pluginSelected))
	case CategoryEncryption:
		return nil, 0
	}
	return nil, 0
}

// currentPage builds the content page of the active category for a panel
// width cells wide inside.
func (m *Settings) currentPage(width int) settingsPage {
	var page settingsPage
	switch m.activeCategory {
	case CategoryGeneral:
		page = m.generalPage(width)
	case CategoryAccounts:
		page = m.accountsPage(width)
	case CategoryTheme:
		page = m.themePage(width)
	case CategoryMailingLists:
		page = m.mailingListsPage()
	case CategoryEncryption:
		page = m.encryptionPage()
	case CategoryPlugins:
		page = m.pluginsPage()
	case CategoryContacts:
		page = m.contactsPage()
	default:
		page = settingsPage{focusTop: -1, focusBot: -1, selected: -1}
	}
	if page.title == "" {
		page.title = settingsCategoryLabel(m.activeCategory)
	}
	return page
}

// pendingConfirm describes the confirmation prompt of the active page, if any.
func (m *Settings) pendingConfirm() (title, detail string, ok bool) {
	if m.activePane != PaneContent {
		return "", "", false
	}
	switch m.activeCategory {
	case CategoryAccounts:
		if m.accountsConfirmingDelete && m.accountsCursor < len(m.cfg.Accounts) {
			return t("settings_accounts.delete_confirm"), m.cfg.Accounts[m.accountsCursor].Email, true
		}
	case CategoryMailingLists:
		if m.listsConfirmingDelete && m.listsCursor < len(m.cfg.MailingLists) {
			return t("settings_mailing_lists.delete_confirm"), m.cfg.MailingLists[m.listsCursor].Name, true
		}
	case CategoryContacts:
		if m.contactsConfirming && m.contactsCursor < len(m.contactsList) {
			return t("settings_contacts.delete_confirm"), m.contactsList[m.contactsCursor].Name, true
		}
	case CategoryEncryption:
		if m.confirmingDisable {
			return t("settings_encryption.disable_confirm"), t("settings_encryption.disable_warning"), true
		}
	case CategoryGeneral, CategoryTheme, CategoryPlugins:
	}
	return "", "", false
}

// dialogOpen reports whether a confirmation prompt is on screen; it is modal,
// so mouse input behind it is ignored.
func (m *Settings) dialogOpen() bool {
	_, _, ok := m.pendingConfirm()
	return ok
}

// View draws the screen at its size: the category and content panels and
// the key-hint footer, with what lies under the pointer highlighted. It
// only reads the model.
func (m *Settings) View() tea.View {
	f := m.frame()
	return tea.NewView(m.render(f, m.hoverTarget(f)))
}

// saveConfig persists the settings and, when that fails, returns a command
// that surfaces the error instead of silently dropping it.
func (m *Settings) saveConfig() tea.Cmd {
	if err := config.SaveConfig(m.cfg); err != nil {
		text := SaveErrorText("settings", err)
		return func() tea.Msg { return NotifyMsg{Message: text} }
	}
	return nil
}

// SaveErrorText words err, which config.SaveConfig returned when saving what
// (such as "settings"), for the user.
func SaveErrorText(what string, err error) string {
	if errors.Is(err, config.ErrKeyring) {
		return "Saved, but " + err.Error()
	}
	return "Could not save " + what + ": " + err.Error()
}

// settingsErrorCmd reports err to the user through the app's notification.
func settingsErrorCmd(what string, err error) tea.Cmd {
	text := what + ": " + err.Error()
	return func() tea.Msg { return NotifyMsg{Message: text} }
}

func (m *Settings) UpdateConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	m.cfg = cfg
	m.accountsCursor = min(m.accountsCursor, len(cfg.Accounts))
	m.listsCursor = min(m.listsCursor, len(cfg.MailingLists))
	if m.accountsCursor >= len(cfg.Accounts) {
		m.accountsConfirmingDelete = false
	}
	if m.listsCursor >= len(cfg.MailingLists) {
		m.listsConfirmingDelete = false
	}
	if m.editingAccountIdx >= len(cfg.Accounts) {
		m.isCryptoConfig = false
	}
	m.refreshCaches()
	m.forgetHover()
}
