package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
)

type generalOption struct {
	labelKey string
	value    string
	tip      string
	// toggle marks a boolean option, drawn as a switch that is on.
	toggle, on bool
}

// boolOption is a boolean general option, drawn as a switch.
func boolOption(labelKey string, on bool, tip string) generalOption {
	return generalOption{labelKey: labelKey, value: onOff(on), tip: tip, toggle: true, on: on}
}

func (m *Settings) buildGeneralOptions() []generalOption {
	opts := []generalOption{
		boolOption("settings_general.disable_images", m.cfg.DisableImages, "Start emails with images hidden. Remote images need per-message permission unless the option below is on."),
		boolOption("settings_general.auto_load_remote_images", m.cfg.AutoLoadRemoteImages, "Load remote images without asking. Senders can see when you read their email."),
		boolOption("settings_general.hide_tips", m.cfg.HideTips, "Hide helpful hints displayed at the bottom of the screen."),
		boolOption("settings_general.disable_notifications", m.cfg.DisableNotifications, "Turn off desktop notifications for new mail and emails that could not be sent."),
		boolOption("settings_general.disable_daemon", !m.cfg.DisableDaemon, "Run a background daemon for push notifications and sync. Takes effect on restart."),
		boolOption("settings_general.enable_split_pane", m.cfg.EnableSplitPane, "View inbox and email side-by-side."),
		{labelKey: "settings_general.split_pane_orientation", value: getSplitPaneOrientationLabel(m.cfg.GetSplitPaneOrientation()), tip: "Lay the split pane out side-by-side or stacked."},
		boolOption("settings_general.enable_threaded", m.cfg.EnableThreaded, "Group emails into conversations by reply chain. Per-folder overrides are kept."),
		boolOption("settings_general.enable_detailed_dates", m.cfg.EnableDetailedDates, "Show detailed inbox dates."),
		boolOption("settings_general.spellcheck", !m.cfg.DisableSpellcheck, "Underline misspelled words while composing."),
		boolOption("settings_general.spell_suggestions", !m.cfg.DisableSpellSuggestions, "Show suggestion popup for misspelled words."),
		{labelKey: "settings_general.date_format", value: getDateFormatLabel(m.cfg.DateFormat), tip: "Change how dates and times are displayed."},
		{labelKey: "settings_general.language", value: getLanguageLabel(i18n.GetManager().GetLanguage()), tip: "Change the interface language. Changes apply instantly."},
		{labelKey: "settings_general.signature", value: signatureStatus(m.hasSignature), tip: "Configure the global signature appended to your outgoing emails."},
		boolOption("settings_general.mouse_support", config.MouseEnabled != nil && *config.MouseEnabled, "Enable mouse clicks and scroll wheel in the TUI. Takes effect immediately."),
		boolOption("settings_general.show_original_on_reply", m.cfg.ShowOriginalOnReply, "Show the original email alongside the composer when replying."),
		boolOption("settings_general.show_cc_bcc_by_default", m.cfg.ShowCcBccByDefault, "Show CC/BCC fields by default when composing new emails."),
		boolOption("settings_general.suggest_contacts_from_all_accounts", m.cfg.SuggestContactsFromAllAccounts, "Suggest contacts from all accounts when composing. Off keeps each account separate."),
		boolOption("settings_general.silent_notifications", m.cfg.SilentNotifications, "Show new-mail notifications without a sound."),
		{labelKey: "settings_general.auto_fetch", value: autoFetchLabel(m.cfg.GetAutoFetchInterval()), tip: "Fetch the open folder, the inbox and the unread counts on its own while you are not using Matcha."},
	}

	return opts
}

func (m *Settings) updateGeneral(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	opts := m.buildGeneralOptions()

	switch msg.String() {
	case "up", "k":
		m.generalCursor = (m.generalCursor - 1 + len(opts)) % len(opts)
	case keyDown, "j":
		m.generalCursor = (m.generalCursor + 1) % len(opts)
	case keyEnter, "space", keyRight, "l":
		if m.generalCursor < len(opts) {
			return m.handleGeneralOption(m.generalCursor, msg.String())
		}
	}
	return m, nil
}

func (m *Settings) handleGeneralOption(idx int, key string) (*Settings, tea.Cmd) {
	switch idx {
	case 0: // Image Display
		m.cfg.DisableImages = !m.cfg.DisableImages
	case 1: // Load Remote Images
		m.cfg.AutoLoadRemoteImages = !m.cfg.AutoLoadRemoteImages
	case 2: // Contextual Tips
		m.cfg.HideTips = !m.cfg.HideTips
	case 3: // Desktop Notifications
		m.cfg.DisableNotifications = !m.cfg.DisableNotifications
	case 4: // Background Daemon
		m.cfg.DisableDaemon = !m.cfg.DisableDaemon
	case 5: // Split Pane View
		m.cfg.EnableSplitPane = !m.cfg.EnableSplitPane
	case 6: // Split Pane Orientation
		if m.cfg.GetSplitPaneOrientation() == config.SplitPaneVertical {
			m.cfg.SplitPaneOrientation = config.SplitPaneHorizontal
		} else {
			m.cfg.SplitPaneOrientation = config.SplitPaneVertical
		}
	case 7: // Threaded Conversation View
		m.cfg.EnableThreaded = !m.cfg.EnableThreaded
	case 8: // Detailed Dates
		m.cfg.EnableDetailedDates = !m.cfg.EnableDetailedDates
	case 9: // Spellcheck
		m.cfg.DisableSpellcheck = !m.cfg.DisableSpellcheck
	case 10: // Spell Suggestions
		m.cfg.DisableSpellSuggestions = !m.cfg.DisableSpellSuggestions
	case 11: // Date Format
		switch m.cfg.DateFormat {
		case config.DateFormatEU:
			m.cfg.DateFormat = config.DateFormatUS
		case config.DateFormatUS:
			m.cfg.DateFormat = config.DateFormatISO
		default: // or ISO
			m.cfg.DateFormat = config.DateFormatEU
		}
	case 12: // Language
		// Cycle through the languages that have translations, in a stable
		// order (the list comes from a map).
		langs := i18n.GetManager().AvailableLanguages()
		if len(langs) == 0 {
			return m, nil
		}
		sort.Strings(langs)
		m.cfg.Language = langs[(slices.Index(langs, i18n.GetManager().GetLanguage())+1)%len(langs)]
		saveErr := m.saveConfig()
		// Apply language change immediately
		i18n.GetManager().SetLanguage(m.cfg.Language) //nolint:errcheck,gosec
		// Trigger full UI rebuild
		return m, tea.Batch(
			saveErr,
			func() tea.Msg { return ConfigSavedMsg{} },
			func() tea.Msg { return LanguageChangedMsg{} },
		)
	case 13: // Edit Signature
		if key == keyEnter || key == keyRight || key == "l" {
			return m, func() tea.Msg { return GoToSignatureEditorMsg{} }
		}
		return m, nil
	case 14: // Mouse Support
		enabled := config.MouseEnabled == nil || !*config.MouseEnabled
		config.MouseEnabled = &enabled
		return m, func() tea.Msg { return MouseSupportChosenMsg{Enabled: enabled} }
	case 15: // Show Original on Reply
		m.cfg.ShowOriginalOnReply = !m.cfg.ShowOriginalOnReply
	case 16: // Show CC/BCC by Default
		m.cfg.ShowCcBccByDefault = !m.cfg.ShowCcBccByDefault
	case 17: // Suggest Contacts From All Accounts
		m.cfg.SuggestContactsFromAllAccounts = !m.cfg.SuggestContactsFromAllAccounts
	case 18: // Silent Notifications
		m.cfg.SilentNotifications = !m.cfg.SilentNotifications
	case 19: // Automatic Fetch
		m.cfg.AutoFetchMinutes = nextAutoFetchMinutes(m.cfg.GetAutoFetchInterval())
	default:
		return m, nil
	}
	// The change is live in memory either way; a failed save is reported.
	return m, tea.Batch(m.saveConfig(), func() tea.Msg { return ConfigSavedMsg{} })
}

// generalPage lists the general options for a panel width cells wide
// inside; the selected option's tip, and the signature's preview, are
// shown below them when there is room, and the page's key help at the
// bottom, like every page's. The values line up in a column when the panel
// is wide enough for it, else each follows its label, which is shortened
// when the row would not fit. A boolean option's switch is a control: a
// click on it flips it.
func (m *Settings) generalPage(width int) settingsPage {
	options := m.buildGeneralOptions()
	labels := make([]string, len(options))
	labelW, valueW := 0, 0
	for i, opt := range options {
		labels[i] = t(opt.labelKey)
		labelW = max(labelW, ansi.StringWidth(labels[i]))
		valueW = max(valueW, ansi.StringWidth(generalValue(opt)))
	}
	columns := settingsRowLead+labelW+2+valueW <= width

	body := make([]string, len(options))
	controls := make(map[int][]settingsControl)
	for i, opt := range options {
		label, value := labels[i], generalValue(opt)
		gap := ": "
		switch room := width - settingsRowLead - ansi.StringWidth(gap+value); {
		case columns:
			gap = strings.Repeat(" ", labelW-ansi.StringWidth(label)+2)
		case room >= settingsMinLabelWidth:
			// Shorten the label rather than lose the value off the edge.
			label = fitLabel(label, room)
		}
		body[i] = settingsRow(label, gap+value, m.rowSelected(m.generalCursor, i))
		if opt.toggle {
			controls[i] = switchControl(settingsRowLead+ansi.StringWidth(label+gap), value)
		}
	}

	page := settingsPage{
		key:      "general",
		focusTop: m.generalCursor,
		focusBot: m.generalCursor,
		// A click on the enter/space hint presses enter, which changes
		// whatever option is selected; space does too, but for the
		// signature, which only enter opens.
		help:     t("settings_general.help"),
		rows:     true,
		selected: m.pageSelection(m.generalCursor),
		controls: controls,
	}
	page.setBody(body)
	if m.generalCursor < len(options) {
		page.extra = settingsTip(options[m.generalCursor].tip, m.cfg.HideTips)
		if options[m.generalCursor].labelKey == "settings_general.signature" {
			page.preview = m.signaturePreview.rows(settingsTextWidth(width))
		}
	}
	return page
}

// generalValue draws an option's value: a switch for a boolean, else its
// text in muted.
func generalValue(opt generalOption) string {
	if opt.toggle {
		return lsSwitch(opt.on)
	}
	return lsStyles.muted.Render(opt.value)
}

func onOff(b bool) string {
	if b {
		return t("settings_general.on")
	}
	return t("settings_general.off")
}

func autoFetchLabel(interval time.Duration) string {
	if interval == 0 {
		return onOff(false)
	}
	return fmt.Sprintf("%d min", int(interval.Minutes()))
}

// nextAutoFetchMinutes is the choice after the current interval: the next
// longer one, then off (a negative value), then the shortest.
func nextAutoFetchMinutes(current time.Duration) int {
	for _, minutes := range []int{1, 5, 15, 30} {
		if current < time.Duration(minutes)*time.Minute {
			return minutes
		}
	}
	return -1
}

func getSplitPaneOrientationLabel(orientation string) string {
	if orientation == config.SplitPaneVertical {
		return t("settings_general.split_pane_orientation_vertical")
	}
	return t("settings_general.split_pane_orientation_horizontal")
}

func getDateFormatLabel(f string) string {
	if f == "" {
		f = config.DateFormatEU
	}
	switch f {
	case config.DateFormatUS:
		return "US (MM/DD/YYYY hh:MM AM)"
	case config.DateFormatISO:
		return "ISO (YYYY-MM-DD HH:MM)"
	default:
		return "EU (DD/MM/YYYY HH:MM)"
	}
}

// signatureStatus names whether the global signature is set.
func signatureStatus(configured bool) string {
	if configured {
		return t("settings_general.signature_configured")
	}
	return t("settings_general.signature_not_configured")
}

func getLanguageLabel(langCode string) string {
	if locale, ok := i18n.GetLanguage(langCode); ok {
		return fmt.Sprintf("%s (%s)", locale.NativeName, locale.Code)
	}
	return langCode
}
