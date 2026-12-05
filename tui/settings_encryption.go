package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/passwordstrength"
)

func (m *Settings) updateEncryption(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.secureMode {
		if m.confirmingDisable {
			switch msg.String() {
			case "y", "Y":
				m.confirmingDisable = false
				m.encDisabling = true
				m.encError = ""
				cfg := m.cfg
				return m, func() tea.Msg {
					err := config.DisableSecureMode(cfg)
					return SecureModeDisabledMsg{Err: err}
				}
			case "n", "N", "esc":
				m.confirmingDisable = false
				return m, nil
			}
			return m, nil
		}
		// esc/left are handled by the settings view (back to the menu).
		if msg.String() == keyEnter && !m.encDisabling {
			m.confirmingDisable = true
		}
		return m, nil
	}

	if m.encEnabling {
		// Encryption is running: the form is locked so the password cannot be
		// submitted twice; leaving is still allowed.
		if s := msg.String(); s == "esc" || s == keyLeft {
			m.leaveEncryptionSettings()
		}
		return m, nil
	}

	switch msg.String() {
	case "esc":
		m.leaveEncryptionSettings()
		return m, nil
	case keyLeft:
		if m.encryptionInputCursorAtStart() {
			m.leaveEncryptionSettings()
			return m, nil
		}
		return m.updateFocusedEncryptionInput(msg)
	case "tab", keyShiftTab, keyDown, "up":
		next := (m.encFocusIndex + 1) % encFieldCount
		if msg.String() == keyShiftTab || msg.String() == "up" {
			next = (m.encFocusIndex - 1 + encFieldCount) % encFieldCount
		}
		return m, m.encryptionSetFocus(next)
	case keyEnter:
		switch m.encFocusIndex {
		case encFieldPassword:
			return m, m.encryptionSetFocus(encFieldConfirm)
		case encFieldConfirm:
			return m, m.encryptionSetFocus(encFieldEnable)
		case encFieldEnable:
			password := m.encPasswordInput.Value()
			confirm := m.encConfirmInput.Value()
			if password == "" {
				m.encError = t("settings_encryption.error_empty")
				return m, nil
			}
			if password != confirm {
				m.encError = t("settings_encryption.error_mismatch")
				return m, nil
			}
			m.encEnabling = true
			m.encError = ""
			cfg := m.cfg
			return m, func() tea.Msg {
				err := config.EnableSecureMode(password, cfg)
				return SecureModeEnabledMsg{Err: err}
			}
		}
	default:
		return m.updateFocusedEncryptionInput(msg)
	}
	return m, nil
}

// Fields of the password form that enables encryption, in focus order.
const (
	encFieldPassword = iota
	encFieldConfirm
	encFieldEnable
	encFieldCount
)

// encDisableField is the one button of the page shown while encryption is
// on: disabling it.
const encDisableField = 0

// encryptionSetFocus moves the password form's focus to field i, focusing
// its input (the button has none). It does nothing while encryption is on
// or being turned on.
func (m *Settings) encryptionSetFocus(i int) tea.Cmd {
	if m.secureMode || m.encEnabling {
		return nil
	}
	m.encFocusIndex = i
	m.encPasswordInput.Blur()
	m.encConfirmInput.Blur()
	switch i {
	case encFieldPassword:
		return m.encPasswordInput.Focus()
	case encFieldConfirm:
		return m.encConfirmInput.Focus()
	default:
		return nil
	}
}

func (m *Settings) encryptionInputCursorAtStart() bool {
	switch m.encFocusIndex {
	case encFieldPassword:
		return m.encPasswordInput.Position() == 0
	case encFieldConfirm:
		return m.encConfirmInput.Position() == 0
	default:
		return false
	}
}

func (m *Settings) leaveEncryptionSettings() {
	m.encPasswordInput.SetValue("")
	m.encConfirmInput.SetValue("")
	m.encPasswordStrength = ""
	m.encPasswordInput.Blur()
	m.encConfirmInput.Blur()
	m.encError = ""
	m.leaveContent()
}

func (m *Settings) updateFocusedEncryptionInput(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.encFocusIndex {
	case encFieldPassword:
		before := m.encPasswordInput.Value()
		m.encPasswordInput, cmd = m.encPasswordInput.Update(msg)
		if m.encPasswordInput.Value() != before {
			m.handlePasswordChanged()
		}
	case encFieldConfirm:
		m.encConfirmInput, cmd = m.encConfirmInput.Update(msg)
	}
	return m, cmd
}

// encryptionPage shows the encryption status, or the password form that
// enables it with the focused field kept in view. Whether encryption is on
// comes from the cached secureMode, so drawing touches no file.
func (m *Settings) encryptionPage() settingsPage {
	page := settingsPage{key: "encryption", focusTop: -1, focusBot: -1, selected: -1}
	if m.encError != "" {
		page.note = lsStyles.danger.Render(m.encError)
	}

	if m.secureMode {
		// Disabling is the page's only action and enter runs it, so its
		// button is drawn focused (unless it is already running). The
		// disable prompt is drawn as a dialog over the whole view.
		page.header = lsStyles.success.Render(t("settings_encryption.enabled")) + "\n"
		page.setBody([]string{""})
		page.buttons = map[int][]settingsButton{0: {{
			label:   t("settings_encryption.disable_button"),
			field:   encDisableField,
			focused: !m.encDisabling,
		}}}
		page.help = t("settings_encryption.help_enabled")
		if m.encDisabling {
			page.inert = []string{keyEnter}
		}
		return page
	}

	page.header = lsStyles.muted.Render(t("settings_encryption.disabled")) + "\n"
	page.help = t("settings_encryption.help")
	switch {
	case m.encEnabling:
		// The form is locked while encryption runs.
		page.inert = []string{"tab", keyEnter}
	case m.encFocusIndex != encFieldEnable:
		// Enter only moves on to the next field until the button has the
		// focus: it saves nothing yet.
		page.inert = []string{keyEnter}
	}
	page.fields = make(map[int]int)
	var body []string
	field := func(i int, label, input string) {
		top := len(body)
		page.fields[top], page.fields[top+1] = i, i
		body = append(body, settingsFieldLabel(label, m.fieldFocused(m.encFocusIndex, i)), settingsIndent(input))
		if m.encFocusIndex == i {
			page.focusTop, page.focusBot = top, top+1
		}
	}

	field(encFieldPassword, t("settings_encryption.password_label"), m.encPasswordInput.View())
	body = append(body, "")
	if m.encPasswordStrength != "" {
		body = append(body, settingsIndent(m.renderPasswordStrength()), "")
	}
	field(encFieldConfirm, t("settings_encryption.confirm_label"), m.encConfirmInput.View())
	if status := m.renderPasswordMatch(); status != "" {
		body = append(body, settingsIndent(status))
	}
	body = append(body, "")

	row := len(body)
	body = append(body, "")
	page.buttons = map[int][]settingsButton{row: {{
		label:   t("settings_encryption.enable_button"),
		field:   encFieldEnable,
		focused: m.fieldFocused(m.encFocusIndex, encFieldEnable),
	}}}
	if m.encFocusIndex == encFieldEnable {
		page.focusTop, page.focusBot = row, row
	}
	if m.encEnabling {
		body = append(body, "", settingsIndent(lsStyles.muted.Render(t("settings_encryption.encrypting"))))
	}
	page.setBody(body)
	return page
}

func (m *Settings) renderPasswordMatch() string {
	password := m.encPasswordInput.Value()
	confirm := m.encConfirmInput.Value()
	if confirm == "" {
		return ""
	}
	if password == confirm {
		return lsStyles.success.Render(t("settings_encryption.passwords_match"))
	}
	return lsStyles.danger.Render(t("settings_encryption.passwords_do_not_match"))
}

func (m *Settings) handlePasswordChanged() {
	password := m.encPasswordInput.Value()
	if password == "" {
		m.encPasswordStrength = ""
		return
	}
	m.encPasswordStrength = m.passwordMeter.Strength(password)
}

func (m *Settings) renderPasswordStrength() string {
	label := t("settings_encryption.strength_label") + " "
	switch m.encPasswordStrength {
	case passwordstrength.Strong:
		return lsStyles.success.Render(label + t("settings_encryption.strength_strong"))
	case passwordstrength.Medium:
		return lsStyles.accent.Render(label + t("settings_encryption.strength_medium"))
	case passwordstrength.Weak:
		return lsStyles.danger.Render(label + t("settings_encryption.strength_weak"))
	}
	return lsStyles.danger.Render(label + t("settings_encryption.strength_weak"))
}
