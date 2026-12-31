package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

func (m *Settings) updateAccounts(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.isCryptoConfig {
		var m2 *Settings
		var cmd tea.Cmd
		m2, cmd = m.updateSMIMEConfig(msg)
		return m2, cmd
	}

	if m.accountsConfirmingDelete {
		switch msg.String() {
		case "y", "Y":
			m.accountsConfirmingDelete = false
			if m.accountsCursor < len(m.cfg.Accounts) {
				accountID := m.cfg.Accounts[m.accountsCursor].ID
				return m, func() tea.Msg {
					return DeleteAccountMsg{AccountID: accountID}
				}
			}
		case "n", "N", "esc":
			m.accountsConfirmingDelete = false
		}
		return m, nil
	}

	switch msg.String() {
	case "up", "k":
		itemCount := len(m.cfg.Accounts) + 1
		m.accountsCursor = (m.accountsCursor - 1 + itemCount) % itemCount
	case keyDown, "j":
		itemCount := len(m.cfg.Accounts) + 1
		m.accountsCursor = (m.accountsCursor + 1) % itemCount
	case "d":
		if m.accountsCursor < len(m.cfg.Accounts) {
			m.accountsConfirmingDelete = true
		}
	case "e":
		if m.accountsCursor < len(m.cfg.Accounts) {
			acc := m.cfg.Accounts[m.accountsCursor]
			return m, func() tea.Msg {
				return GoToEditAccountMsg{
					AccountID:    acc.ID,
					Provider:     acc.ServiceProvider,
					Name:         acc.Name,
					Email:        acc.Email,
					FetchEmail:   acc.FetchEmail,
					SendAsEmail:  acc.SendAsEmail,
					CatchAll:     acc.CatchAll,
					IMAPServer:   acc.IMAPServer,
					IMAPPort:     acc.IMAPPort,
					SMTPServer:   acc.SMTPServer,
					SMTPPort:     acc.SMTPPort,
					SMTPUsername: acc.SMTPUsername,
					Insecure:     acc.Insecure,
					Protocol:     acc.Protocol,
					JMAPEndpoint: acc.JMAPEndpoint,
					POP3Server:   acc.POP3Server,
					POP3Port:     acc.POP3Port,
					MaildirPath:  acc.MaildirPath,
					AuthMethod:   acc.AuthMethod,

					HasPassword:     acc.Password != "" || acc.PassCmd != "",
					HasSMTPPassword: acc.SMTPPassword != "",
				}
			}
		}
	case "s": // Edit account signature
		if m.accountsCursor < len(m.cfg.Accounts) {
			// Capture the ID now: the command runs on another goroutine.
			accountID := m.cfg.Accounts[m.accountsCursor].ID
			return m, func() tea.Msg { return GoToSignatureEditorMsg{AccountID: accountID} }
		}
	case "c": // Quick shortcut to crypto config
		if m.accountsCursor < len(m.cfg.Accounts) {
			m.enterCryptoConfig()
			return m, textinput.Blink
		}
	case keyEnter:
		if m.accountsCursor == len(m.cfg.Accounts) {
			return m, func() tea.Msg { return GoToAddAccountMsg{} }
		} else if m.accountsCursor < len(m.cfg.Accounts) {
			m.enterCryptoConfig()
			return m, textinput.Blink
		}
	}
	return m, nil
}

func (m *Settings) enterCryptoConfig() {
	m.isCryptoConfig = true
	m.editingAccountIdx = m.accountsCursor
	acc := m.cfg.Accounts[m.accountsCursor]

	m.smimeCertInput.SetValue(acc.SMIMECert)
	m.smimeKeyInput.SetValue(acc.SMIMEKey)
	m.pgpPublicKeyInput.SetValue(acc.PGPPublicKey)
	m.pgpPrivateKeyInput.SetValue(acc.PGPPrivateKey)
	if acc.PGPKeySource == "" {
		m.pgpKeySource = pgpKeySourceFile
	} else {
		m.pgpKeySource = acc.PGPKeySource
	}
	m.pgpPINInput.SetValue(acc.PGPPIN)
	m.smimeSign, m.pgpSign = acc.SMIMESignByDefault, acc.PGPSignByDefault

	m.cryptoFocusIndex = 0
	m.smimeCertInput.Focus()
	m.smimeKeyInput.Blur()
	m.pgpPublicKeyInput.Blur()
	m.pgpPrivateKeyInput.Blur()
	m.pgpPINInput.Blur()
}

// accountsPage lists the configured accounts followed by "Add New Account",
// for a panel width cells wide inside, and previews the signature of the
// selected one if it has its own. The rows are drawn when shown.
func (m *Settings) accountsPage(width int) settingsPage {
	if m.isCryptoConfig {
		return m.cryptoPage()
	}

	accounts, signatures, selected := m.cfg.Accounts, m.accountSignatures, m.pageSelection(m.accountsCursor)
	header := ""
	if len(accounts) == 0 {
		header = lsStyles.muted.Render(t("settings_accounts.no_accounts")) + "\n"
	}
	var inert []string
	if m.accountsCursor == len(accounts) {
		// The add row has no account to edit or delete: enter adds one.
		inert = []string{keyEnter, "e", "s", "d"}
	}
	var preview []string
	if m.accountsCursor < len(accounts) {
		preview = m.accountPreviews[accounts[m.accountsCursor].ID].rows(settingsTextWidth(width))
	}
	return settingsPage{
		key:      "accounts",
		header:   header,
		bodyLen:  len(accounts) + 1,
		focusTop: m.accountsCursor,
		focusBot: m.accountsCursor,
		help:     t("settings_accounts.help"),
		inert:    inert,
		rows:     true,
		selected: selected,
		preview:  preview,
		line: func(i int) string {
			if i == len(accounts) {
				return settingsAddRow(t("settings_accounts.add_account"), i == selected)
			}
			return accountRow(accounts[i], signatures[accounts[i].ID], i == selected, settingsTextWidth(width))
		},
	}
}

// accountDetailSeparator joins the parts of an account's row.
const accountDetailSeparator = " · "

// accountRow draws an account's row with room cells for its text: its
// name, then, muted, its address, where its mail comes from and what is
// set up for it, all joined with accountDetailSeparator. An account without
// a name is labelled with its address. A row too wide is cut with an
// ellipsis (see fitAccountRow), so the name, then the address, are what
// stay on screen.
func accountRow(account config.Account, hasSignature, selected bool, room int) string {
	label, details := account.Name, accountDetails(account, hasSignature)
	if address := account.GetFetchEmail(); address != "" {
		if label == "" {
			label = address
		} else {
			details = append([]string{address}, details...)
		}
	}
	rest := strings.Join(details, accountDetailSeparator)
	if label != "" {
		rest = accountDetailSeparator + rest
	}
	// Names and servers are typed by the user: a tab or a line break in
	// one would break the row.
	label, rest = fitAccountRow(labelSpaces.Replace(label), labelSpaces.Replace(rest), room)
	if rest != "" {
		rest = lsStyles.muted.Render(rest)
	}
	return settingsRow(label, rest, selected)
}

// fitAccountRow cuts the plain text of an account's row, its label and the
// details after it, to room cells: what does not fit is replaced by an
// ellipsis, which never follows a separator left dangling at the cut.
func fitAccountRow(label, rest string, room int) (string, string) {
	text := label + rest
	if ansi.StringWidth(text) <= room {
		return label, rest
	}
	// The text is plain, so what is kept is a prefix of it: the label cut
	// short, or the label whole and the start of the details.
	kept := strings.TrimRight(ansi.Truncate(text, max(0, room-1), ""), " ·")
	if len(kept) <= len(label) {
		return kept + hintEllipsis, ""
	}
	return label, kept[len(label):] + hintEllipsis
}

// accountDetails lists where an account's mail comes from (see
// accountSource) and then, in the user's language, what is set up for it:
// S/MIME, PGP, a signature of its own and catch-all.
func accountDetails(account config.Account, hasSignature bool) []string {
	details := []string{accountSource(account)}
	if account.SMIMECert != "" && account.SMIMEKey != "" {
		details = append(details, t("settings_accounts.smime"))
	}
	if account.PGPPublicKey != "" && account.PGPPrivateKey != "" {
		details = append(details, t("settings_accounts.pgp"))
	}
	if hasSignature {
		details = append(details, t("settings_accounts.signature"))
	}
	if account.CatchAll {
		details = append(details, t("settings_accounts.catch_all"))
	}
	return details
}

// accountSource names where an account's mail comes from: the provider of
// an IMAP account (gmail, outlook, icloud), "custom · <server>" for an
// IMAP server of the user's own, or else the protocol (imap, jmap, pop3,
// maildir), which is all a custom account without a server, or an account
// on another protocol, has to show.
func accountSource(account config.Account) string {
	protocol := account.Protocol
	if protocol == "" {
		protocol = protocolIMAP
	}
	if protocol != protocolIMAP {
		return protocol
	}
	switch account.ServiceProvider {
	case "", config.ProviderCustom:
		if server := strings.TrimSpace(account.IMAPServer); server != "" {
			return config.ProviderCustom + accountDetailSeparator + server
		}
		return protocolIMAP
	default:
		return account.ServiceProvider
	}
}

// settingsAddRow builds the row that adds an entry to a list: a plus in the
// accent before the label.
func settingsAddRow(label string, selected bool) string {
	if selected {
		label = lsStyles.bold.Render(label)
	}
	return selectionMarker(selected) + " " + lsStyles.mark.Render("+") + " " + label
}
