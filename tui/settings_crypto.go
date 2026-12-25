package tui

import (
	tea "charm.land/bubbletea/v2"
)

const cryptoConfigMaxFocus = cryptoFieldCancel

// cryptoAccountValid reports whether the account being edited still exists.
func (m *Settings) cryptoAccountValid() bool {
	return m.editingAccountIdx >= 0 && m.editingAccountIdx < len(m.cfg.Accounts)
}

func (m *Settings) updateSMIMEConfig(msg tea.KeyPressMsg) (*Settings, tea.Cmd) {
	if !m.cryptoAccountValid() {
		m.isCryptoConfig = false
		return m, nil
	}

	key := msg.Key()
	isEnter := key.Code == tea.KeyEnter || key.Code == tea.KeyReturn || key.Code == tea.KeyKpEnter
	isSpace := key.Code == tea.KeySpace

	switch msg.String() {
	case "esc":
		m.isCryptoConfig = false
		return m, nil
	case "tab", keyShiftTab, "up", keyDown:
		return m, m.cryptoNavigate(msg.String())
	}

	if isEnter {
		return m, m.cryptoHandleEnter()
	}
	if isSpace && m.cryptoToggle() {
		return m, nil
	}

	// Forward any remaining key press (typing, backspace, paste, cursor) to the
	// focused text input.
	return m, m.cryptoForwardInput(msg)
}

// cryptoSetFocus moves focus to index next, blurring every input and focusing
// the one (if any) bound to that row.
func (m *Settings) cryptoSetFocus(next int) tea.Cmd {
	m.cryptoFocusIndex = next
	m.smimeCertInput.Blur()
	m.smimeKeyInput.Blur()
	m.pgpPublicKeyInput.Blur()
	m.pgpPrivateKeyInput.Blur()
	m.pgpPINInput.Blur()

	switch m.cryptoFocusIndex {
	case cryptoFieldSMIMECert:
		return m.smimeCertInput.Focus()
	case cryptoFieldSMIMEKey:
		return m.smimeKeyInput.Focus()
	case cryptoFieldPGPPublic:
		return m.pgpPublicKeyInput.Focus()
	case cryptoFieldPGPPrivate:
		return m.pgpPrivateKeyInput.Focus()
	case cryptoFieldPIN:
		return m.pgpPINInput.Focus()
	}
	return nil
}

// cryptoNavigate handles tab/shift-tab/up/down, skipping the YubiKey PIN row
// (index 6) when the key source is not a YubiKey.
func (m *Settings) cryptoNavigate(s string) tea.Cmd {
	back := s == keyShiftTab || s == "up"
	if back {
		m.cryptoFocusIndex--
		if m.cryptoFocusIndex < 0 {
			m.cryptoFocusIndex = cryptoConfigMaxFocus
		}
	} else {
		m.cryptoFocusIndex++
		if m.cryptoFocusIndex > cryptoConfigMaxFocus {
			m.cryptoFocusIndex = 0
		}
	}
	if m.cryptoFocusIndex == cryptoFieldPIN && m.pgpKeySource != keyYubikey {
		if back {
			m.cryptoFocusIndex = cryptoFieldKeySource
		} else {
			m.cryptoFocusIndex = cryptoFieldPGPSign
		}
	}
	return m.cryptoSetFocus(m.cryptoFocusIndex)
}

// cryptoHandleEnter saves (row 8), cancels (row 9), or advances focus.
func (m *Settings) cryptoHandleEnter() tea.Cmd {
	switch m.cryptoFocusIndex {
	case cryptoFieldSave:
		acct := &m.cfg.Accounts[m.editingAccountIdx]
		acct.SMIMECert = m.smimeCertInput.Value()
		acct.SMIMEKey = m.smimeKeyInput.Value()
		acct.PGPPublicKey = m.pgpPublicKeyInput.Value()
		acct.PGPPrivateKey = m.pgpPrivateKeyInput.Value()
		acct.PGPKeySource = m.pgpKeySource
		acct.PGPPIN = m.pgpPINInput.Value()
		acct.SMIMESignByDefault, acct.PGPSignByDefault = m.smimeSign, m.pgpSign
		m.isCryptoConfig = false
		return tea.Batch(m.saveConfig(), func() tea.Msg { return ConfigSavedMsg{} })
	case cryptoFieldCancel:
		m.isCryptoConfig = false
		return nil
	default:
		next := m.cryptoFocusIndex + 1
		if next == cryptoFieldPIN && m.pgpKeySource != keyYubikey {
			next = cryptoFieldPGPSign
		}
		return m.cryptoSetFocus(next)
	}
}

// pgpKeySourceFile is the PGP key source that reads the private key from a
// file; the other one is a YubiKey (keyYubikey).
const pgpKeySourceFile = "file"

// cryptoKeySources are the options of the Key Source choice, in the order
// it draws them.
var cryptoKeySources = []string{pgpKeySourceFile, keyYubikey}

// cryptoPick acts on option of the focused field's control, as a click on
// it does: it picks that key source on the Key Source row and flips the
// switch of a Sign By Default row.
func (m *Settings) cryptoPick(option int) {
	if m.cryptoFocusIndex == cryptoFieldKeySource {
		if option >= 0 && option < len(cryptoKeySources) {
			m.pgpKeySource = cryptoKeySources[option]
		}
		return
	}
	m.cryptoToggle()
}

// cryptoToggleField reports whether field is one space toggles: a Sign By
// Default switch or the Key Source choice.
func cryptoToggleField(field int) bool {
	return field == cryptoFieldSMIMESign || field == cryptoFieldKeySource || field == cryptoFieldPGPSign
}

// cryptoToggle flips the boolean/choice rows (Sign By Default, Key Source).
// It reports whether the current row was a toggle.
func (m *Settings) cryptoToggle() bool {
	switch m.cryptoFocusIndex {
	case cryptoFieldSMIMESign:
		m.smimeSign = !m.smimeSign
	case cryptoFieldKeySource:
		if m.pgpKeySource == pgpKeySourceFile {
			m.pgpKeySource = keyYubikey
		} else {
			m.pgpKeySource = pgpKeySourceFile
		}
	case cryptoFieldPGPSign:
		m.pgpSign = !m.pgpSign
	default:
		return false
	}
	return true
}

// cryptoForwardInput routes a key press to the focused text input. The
// toggle/button rows (2, 5, 7, 8, 9) have no input and are no-ops.
func (m *Settings) cryptoForwardInput(msg tea.KeyPressMsg) tea.Cmd {
	var cmd tea.Cmd
	switch m.cryptoFocusIndex {
	case cryptoFieldSMIMECert:
		m.smimeCertInput, cmd = m.smimeCertInput.Update(msg)
	case cryptoFieldSMIMEKey:
		m.smimeKeyInput, cmd = m.smimeKeyInput.Update(msg)
	case cryptoFieldPGPPublic:
		m.pgpPublicKeyInput, cmd = m.pgpPublicKeyInput.Update(msg)
	case cryptoFieldPGPPrivate:
		m.pgpPrivateKeyInput, cmd = m.pgpPrivateKeyInput.Update(msg)
	case cryptoFieldPIN:
		m.pgpPINInput, cmd = m.pgpPINInput.Update(msg)
	}
	return cmd
}

// Fields of the crypto form, in focus order (see cryptoFocusIndex).
const (
	cryptoFieldSMIMECert = iota
	cryptoFieldSMIMEKey
	cryptoFieldSMIMESign
	cryptoFieldPGPPublic
	cryptoFieldPGPPrivate
	cryptoFieldKeySource
	cryptoFieldPIN
	cryptoFieldPGPSign
	cryptoFieldSave
	cryptoFieldCancel
)

// cryptoForm builds the body of the crypto form: each field is a label row,
// a value row and a blank row, and the form ends with the Save and Cancel
// buttons.
type cryptoForm struct {
	m     *Settings
	page  settingsPage
	lines []string
}

// section adds a section heading, in line with the field labels.
func (c *cryptoForm) section(title string) {
	c.lines = append(c.lines, settingsIndent(lsStyles.bold.Render(title)))
}

// field adds field i, keeping it on screen while it has the focus. controls
// are the switch or the choice options its value draws, in columns of the
// value.
func (c *cryptoForm) field(i int, label, value string, controls ...settingsControl) {
	focused := c.m.fieldFocused(c.m.cryptoFocusIndex, i)
	row := len(c.lines)
	if c.m.cryptoFocusIndex == i {
		c.page.focusTop, c.page.focusBot = row, row+1
	}
	c.page.fields[row], c.page.fields[row+1] = i, i
	for k := range controls {
		controls[k].x += settingsRowLead // the value row is indented
	}
	if len(controls) > 0 {
		c.page.controls[row+1] = controls
	}
	c.lines = append(c.lines, settingsFieldLabel(label, focused), settingsIndent(value), "")
}

// switchField adds field i, a switch that is on or off.
func (c *cryptoForm) switchField(i int, label string, on bool) {
	value := lsSwitch(on)
	c.field(i, label, value, switchControl(0, value)...)
}

// cryptoPage renders the S/MIME and PGP form of the account being edited,
// keeping the focused field (label and value) in view.
func (m *Settings) cryptoPage() settingsPage {
	if !m.cryptoAccountValid() {
		return settingsPage{focusTop: -1, focusBot: -1, selected: -1}
	}
	account := m.cfg.Accounts[m.editingAccountIdx]
	email := account.FetchEmail
	if email == "" {
		email = account.Email
	}
	form := cryptoForm{m: m, page: settingsPage{
		key:      "crypto",
		title:    settingsCategoryLabel(CategoryAccounts) + " › " + email,
		focusTop: -1,
		focusBot: -1,
		selected: -1,
		fields:   make(map[int]int),
		buttons:  make(map[int][]settingsButton),
		controls: make(map[int][]settingsControl),
		help:     "tab: next • enter: next/save • space: toggle • esc: cancel",
	}}
	if !cryptoToggleField(m.cryptoFocusIndex) {
		// Space types into a path field: its hint toggles nothing there.
		form.page.inert = []string{keySpaceBar}
	}

	form.section("S/MIME")
	form.field(cryptoFieldSMIMECert, "Certificate (PEM) Path:", m.smimeCertInput.View())
	form.field(cryptoFieldSMIMEKey, "Private Key (PEM) Path:", m.smimeKeyInput.View())
	form.switchField(cryptoFieldSMIMESign, "Sign By Default:", m.smimeSign)

	form.section("PGP")
	form.field(cryptoFieldPGPPublic, "Public Key Path:", m.pgpPublicKeyInput.View())
	form.field(cryptoFieldPGPPrivate, "Private Key Path:", m.pgpPrivateKeyInput.View())
	source, sources := keySourceChoice(m.pgpKeySource == keyYubikey)
	form.field(cryptoFieldKeySource, "Key Source:", source, sources...)
	if m.pgpKeySource == keyYubikey {
		form.field(cryptoFieldPIN, "YubiKey PIN:", m.pgpPINInput.View())
	}
	form.switchField(cryptoFieldPGPSign, "Sign By Default:", m.pgpSign)

	row := len(form.lines)
	if m.cryptoFocusIndex == cryptoFieldSave || m.cryptoFocusIndex == cryptoFieldCancel {
		form.page.focusTop, form.page.focusBot = row, row
	}
	form.page.buttons[row] = []settingsButton{
		{label: t("common.save"), field: cryptoFieldSave, focused: m.fieldFocused(m.cryptoFocusIndex, cryptoFieldSave)},
		{label: t("common.cancel"), field: cryptoFieldCancel, focused: m.fieldFocused(m.cryptoFocusIndex, cryptoFieldCancel)},
	}
	form.page.setBody(append(form.lines, ""))
	return form.page
}

// keySourceChoice draws the PGP key source as a choice between a key file
// and a YubiKey (cryptoKeySources), the chosen one marked, and returns
// where each option is drawn.
func keySourceChoice(yubikey bool) (string, []settingsControl) {
	chosen := 0
	if yubikey {
		chosen = 1
	}
	return settingsChoice([]string{"File", "YubiKey"}, chosen)
}
