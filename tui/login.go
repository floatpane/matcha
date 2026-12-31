package tui

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// Supported account protocols.
const (
	protocolIMAP    = "imap"
	protocolJMAP    = "jmap"
	protocolPOP3    = "pop3"
	protocolMaildir = "maildir"
)

// loginProtocols are the selectable protocols shown in the protocol control
// (see renderProtocol), in cycle order.
var loginProtocols = []string{protocolIMAP, protocolJMAP, protocolPOP3, protocolMaildir}

// Login holds the state for the login/add account form.
type Login struct {
	focusIndex int
	inputs     []textinput.Model
	showCustom bool // Show custom server fields
	useOAuth2  bool // Use OAuth2 instead of password (for gmail)
	isEditMode bool // Whether we're editing an existing account
	accountID  string
	hideTips   bool
	width      int
	height     int

	oauthStatus []string

	// savedValues are the inputs' values as the form was opened or last
	// saved: leaving with others asks first (confirmingDiscard).
	savedValues       []string
	confirmingDiscard bool
	// passwordPlaceholder says whether the edited account has a password
	// stored; empty when adding one.
	passwordPlaceholder string

	// freeScroll is set while the user scrolls the form with the mouse
	// (wheel or scrollbar): scroll is then the first form row drawn.
	// Otherwise the form follows the focused field (see loginLayout).
	freeScroll bool
	scroll     int
	scrollbar  Scrollbar
	pointer    pointerPos
}

const (
	inputProtocol = iota // "imap", "jmap", or "pop3"
	inputProvider        // "gmail", "icloud", or "custom"
	inputName
	inputEmail
	inputFetchEmail
	inputSendAsEmail
	inputAuthMethod // "password" or "oauth2" (shown for gmail)
	inputPassword
	inputIMAPServer
	inputIMAPPort
	inputSMTPServer
	inputSMTPPort
	inputSMTPUsername // optional SMTP login, defaults to the email
	inputSMTPPassword // optional SMTP password, defaults to the password
	inputInsecure
	inputCatchAll     // "true/false" — every address on the domain is the user's
	inputJMAPEndpoint // JMAP session URL
	inputPOP3Server
	inputPOP3Port
	inputMaildirPath // Local Maildir root path
	inputCount
)

// NewLogin creates a new login model for adding accounts.
func NewLogin(hideTips bool) *Login {
	m := &Login{
		inputs:   make([]textinput.Model, inputCount),
		hideTips: hideTips,
	}

	tiStyles := ThemedTextInputStyles()
	for i := range m.inputs {
		in := textinput.New()
		in.Prompt = "" // the label column names the field instead
		in.Placeholder = loginPlaceholder(i)
		in.SetStyles(tiStyles)

		switch i {
		case inputProtocol:
			// Drawn as the protocol control (see renderProtocol); the
			// textinput only holds the selected value. Seed a default so a
			// protocol is always selected.
			in.SetValue(loginProtocols[0])
		case inputPassword, inputSMTPPassword:
			in.EchoMode = textinput.EchoPassword
		}
		m.inputs[i] = in
	}
	m.MarkSaved()

	return m
}

// loginExamples are the placeholders of the fields whose values are not
// words, by input index: an example of what to type, as the label column
// already names the field. They read the same in every language.
var loginExamples = [inputCount]string{
	inputProvider:     "gmail, outlook, icloud, custom",
	inputFetchEmail:   "me@icloud.com, me@mac.com",
	inputSendAsEmail:  "alias@example.com",
	inputAuthMethod:   "password, oauth2, token",
	inputIMAPServer:   "imap.example.com",
	inputIMAPPort:     "993",
	inputSMTPServer:   "smtp.example.com",
	inputSMTPPort:     "587",
	inputSMTPUsername: "jdoe",
	inputInsecure:     "true / false",
	inputCatchAll:     "true / false",
	inputJMAPEndpoint: "https://api.fastmail.com/jmap/session",
	inputPOP3Server:   "pop.example.com",
	inputPOP3Port:     "995",
	inputMaildirPath:  "~/Mail",
}

// loginPlaceholder returns the placeholder of input field: a hint of what
// to type rather than the field's name, which its label already shows.
func loginPlaceholder(field int) string {
	switch field {
	case inputName:
		return t("login.display_name_placeholder")
	case inputEmail:
		return t("login.email_placeholder")
	case inputPassword, inputSMTPPassword:
		return t("login.password_placeholder")
	default:
		return loginExamples[field]
	}
}

// Init initializes the login model.
func (m *Login) Init() tea.Cmd {
	return textinput.Blink
}

// protocol returns the currently selected protocol (defaults to "imap").
func (m *Login) protocol() string {
	p := m.inputs[inputProtocol].Value()
	if p == "" {
		return protocolIMAP
	}
	return p
}

// cycleProtocol moves the protocol selection by delta (+1 next, -1 previous),
// wrapping around the loginProtocols list.
func (m *Login) cycleProtocol(delta int) {
	cur := m.protocol()
	idx := 0
	for i, p := range loginProtocols {
		if p == cur {
			idx = i
			break
		}
	}
	idx = (idx + delta + len(loginProtocols)) % len(loginProtocols)
	m.inputs[inputProtocol].SetValue(loginProtocols[idx])
}

// visibleFields returns the ordered list of input indices the user should see
// for the current protocol/provider/auth combination.
func (m *Login) visibleFields() []int {
	proto := m.protocol()
	provider := m.inputs[inputProvider].Value()
	hasOAuth := provider == "gmail" || provider == "outlook"

	fields := []int{inputProtocol}

	switch proto {
	case protocolJMAP:
		// JMAP: no provider selector, just endpoint + common fields
		fields = append(fields, inputName, inputEmail, inputFetchEmail, inputSendAsEmail, inputCatchAll, inputAuthMethod, inputPassword, inputJMAPEndpoint)
	case protocolPOP3:
		// POP3: custom server fields + SMTP for sending
		fields = append(fields, inputName, inputEmail, inputFetchEmail, inputSendAsEmail, inputCatchAll, inputPassword,
			inputPOP3Server, inputPOP3Port, inputSMTPServer, inputSMTPPort, inputSMTPUsername, inputSMTPPassword, inputInsecure)
	case protocolMaildir:
		// Maildir: mail is read from the local filesystem; SMTP is for sending
		fields = append(fields, inputName, inputEmail, inputFetchEmail, inputSendAsEmail, inputCatchAll, inputMaildirPath,
			inputSMTPServer, inputSMTPPort, inputSMTPUsername, inputSMTPPassword, inputInsecure)
	default:
		// IMAP (default): existing flow
		fields = append(fields, inputProvider, inputName, inputEmail, inputFetchEmail, inputSendAsEmail, inputCatchAll)
		if hasOAuth {
			fields = append(fields, inputAuthMethod)
		}
		if !m.useOAuth2 {
			fields = append(fields, inputPassword)
		}
		if m.showCustom {
			fields = append(fields, inputIMAPServer, inputIMAPPort, inputSMTPServer, inputSMTPPort, inputSMTPUsername, inputSMTPPassword, inputInsecure)
		}
	}

	return fields
}

// Update handles messages for the login model.
func (m *Login) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.confirmingDiscard {
		switch msg.(type) {
		case tea.WindowSizeMsg, tea.MouseReleaseMsg:
		default:
			return m, m.updateDiscard(msg)
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.sizeInputs()

	case tea.MouseClickMsg:
		return m, m.handleClick(msg)

	case tea.MouseWheelMsg:
		m.handleWheel(msg)
		return m, nil

	case tea.MouseMotionMsg:
		// Only motion with a button held reaches Update: a scrollbar drag.
		m.handleDrag(msg)
		return m, nil

	case tea.MouseReleaseMsg:
		m.scrollbar.Release()
		return m, nil

	case tea.KeyPressMsg:
		m.freeScroll = false // the form follows the focus again
		if model, cmd, done := m.handleKey(msg); done {
			return model, cmd
		}
	}

	// Update the focused input field. The protocol field is the protocol
	// control, not a text field, so it never consumes raw input here. The
	// other inputs are blurred and would ignore the message anyway.
	var cmd tea.Cmd
	if m.focusIndex != inputProtocol {
		m.inputs[m.focusIndex], cmd = m.inputs[m.focusIndex].Update(msg)
	}

	m.updateFlags()

	return m, cmd
}

// handleKey handles the keys the form itself owns: leaving it, the protocol
// control, the password visibility toggle and moving between fields. It
// reports false for keys the focused input should type.
func (m *Login) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if isLoginCancel(msg.String()) {
		if m.changed() {
			m.confirmingDiscard = true
			return m, nil, true
		}
		return m, m.answerDiscard(true), true
	}

	switch msg.String() {
	case keyLeft, keyRight, "h", "l", "space":
		// On the protocol control, left/right (or h/l, space) cycle the
		// selection instead of editing text. Elsewhere, fall through so the
		// focused textinput handles the key normally.
		if m.focusIndex == inputProtocol {
			if msg.String() == keyLeft || msg.String() == "h" {
				m.cycleProtocol(-1)
			} else {
				m.cycleProtocol(1)
			}
			m.updateFlags()
			return m, nil, true
		}

	case "ctrl+v":
		// Toggle password visibility while focused on a password field,
		// so typos in app-passwords are catchable without retyping.
		if m.focusIndex == inputPassword || m.focusIndex == inputSMTPPassword {
			in := &m.inputs[m.focusIndex]
			if in.EchoMode == textinput.EchoPassword {
				in.EchoMode = textinput.EchoNormal
			} else {
				in.EchoMode = textinput.EchoPassword
			}
			return m, nil, true
		}

	case keyEnter:
		m.updateFlags()
		visible := m.visibleFields()
		if m.focusIndex == visible[len(visible)-1] {
			if field, problem := m.missingField(); problem != "" {
				return m, tea.Batch(m.focusField(field), func() tea.Msg { return NotifyMsg{Message: problem} }), true
			}
			return m, m.submitForm(), true
		}
		return m, m.moveFocus(1), true

	case "tab", keyDown:
		return m, m.moveFocus(1), true

	case keyShiftTab, "up":
		return m, m.moveFocus(-1), true
	}
	return m, nil, false
}

// isLoginCancel reports whether key leaves the form: esc, or the configured
// cancel key unless it types text.
func isLoginCancel(key string) bool {
	return key == "esc" || (key == cancelKey() && !IsTypeableKey(key))
}

// MarkSaved takes the form as it is filled in now as saved: leaving it like
// this discards nothing.
func (m *Login) MarkSaved() {
	m.savedValues = m.values()
}

// values returns the value of every input.
func (m *Login) values() []string {
	values := make([]string, len(m.inputs))
	for i := range m.inputs {
		values[i] = m.inputs[i].Value()
	}
	return values
}

// changed reports whether leaving the form would discard something.
func (m *Login) changed() bool {
	return !slices.Equal(m.values(), m.savedValues)
}

// CancelCloses reports whether the cancel key opens or closes the question
// about discarding the changes instead of leaving the form.
func (m *Login) CancelCloses() bool {
	return m.changed()
}

// updateDiscard answers the open question about discarding the changes with
// a key or a click. It is modal: nothing else, such as pasted text, does
// anything.
func (m *Login) updateDiscard(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch key := msg.String(); {
		case key == "y" || key == "Y":
			return m.answerDiscard(true)
		case key == "n" || key == "N" || isLoginCancel(key):
			return m.answerDiscard(false)
		}
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return nil
		}
		if button := m.layout().dialog.buttonAt(msg.X, msg.Y); button >= 0 {
			return m.answerDiscard(button == lsDialogYes)
		}
	}
	return nil
}

// answerDiscard closes the question about discarding the changes: yes leaves
// the form, no goes back to the focused field, whose cursor stopped blinking
// meanwhile.
func (m *Login) answerDiscard(yes bool) tea.Cmd {
	m.confirmingDiscard = false
	if yes {
		return func() tea.Msg { return GoToChoiceMenuMsg{} }
	}
	return m.focusField(m.focusIndex)
}

// missingField returns the first field without which the account cannot work,
// and what to tell the user. A password is not among them, as pass_cmd can take
// its place.
func (m *Login) missingField() (field int, problem string) {
	required := []int{inputEmail}
	switch m.protocol() {
	case protocolJMAP:
		required = append(required, inputJMAPEndpoint)
	case protocolPOP3:
		required = append(required, inputPOP3Server)
	case protocolMaildir:
		required = []int{inputMaildirPath}
	default:
		if !slices.Contains([]string{"gmail", "outlook", "icloud", "custom"}, m.inputs[inputProvider].Value()) {
			return inputProvider, "Enter gmail, outlook, icloud or custom as " + t(loginLabelKeys[inputProvider])
		}
		if m.showCustom {
			required = append(required, inputIMAPServer)
		}
	}
	for _, field := range required {
		if strings.TrimSpace(m.inputs[field].Value()) == "" {
			return field, "Please fill in: " + t(loginLabelKeys[field])
		}
	}
	return 0, ""
}

// moveFocus moves the focus delta visible fields on, wrapping around.
func (m *Login) moveFocus(delta int) tea.Cmd {
	m.updateFlags()
	visible := m.visibleFields()

	// Find current position in visible fields
	curPos := 0
	for i, f := range visible {
		if f == m.focusIndex {
			curPos = i
			break
		}
	}
	curPos = (curPos + delta + len(visible)) % len(visible)
	return m.focusField(visible[curPos])
}

// focusField focuses input field and blurs every other one.
func (m *Login) focusField(field int) tea.Cmd {
	m.focusIndex = field
	var cmd tea.Cmd
	for i := range m.inputs {
		if i == field {
			cmd = m.inputs[i].Focus()
		} else {
			m.inputs[i].Blur()
		}
	}
	return cmd
}

// updateFlags recalculates showCustom and useOAuth2 from current inputs.
func (m *Login) updateFlags() {
	provider := m.inputs[inputProvider].Value()
	authMethod := m.inputs[inputAuthMethod].Value()
	m.showCustom = provider == "custom"
	// OAuth2 only exists for IMAP Gmail/Outlook. A stale "oauth2" left in the
	// auth field after switching provider or protocol must not hide the
	// password field (or submit an OAuth2 account for a custom server).
	m.useOAuth2 = m.protocol() == protocolIMAP &&
		(provider == "gmail" || provider == "outlook") &&
		authMethod == "oauth2"

	switch {
	case m.passwordPlaceholder != "":
		m.inputs[inputPassword].Placeholder = m.passwordPlaceholder
	case m.protocol() == protocolJMAP && (authMethod == "token" || authMethod == ""):
		m.inputs[inputPassword].Placeholder = "API Token"
	default:
		m.inputs[inputPassword].Placeholder = loginPlaceholder(inputPassword)
	}
}

// validPort parses a port string and returns the integer value if it is within
// the valid TCP/UDP port range (1-65535). Returns the fallback if the string is
// empty or invalid.
func validPort(s string, fallback int) int {
	if s == "" {
		return fallback
	}
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return fallback
	}
	return p
}

// submitForm builds and returns a Credentials message from the current inputs.
func (m *Login) submitForm() func() tea.Msg {
	imapPort := validPort(m.inputs[inputIMAPPort].Value(), 993)
	smtpPort := validPort(m.inputs[inputSMTPPort].Value(), 587)
	pop3Port := validPort(m.inputs[inputPOP3Port].Value(), 995)

	proto := m.protocol()

	var authMethod string
	switch {
	case proto == protocolJMAP:
		authMethod = m.inputs[inputAuthMethod].Value()
		if authMethod == "" {
			authMethod = "token"
		}
	case m.useOAuth2:
		authMethod = "oauth2"
	default:
		authMethod = "password"
	}

	insecure := m.inputs[inputInsecure].Value() == "true"
	catchAll := m.inputs[inputCatchAll].Value() == "true"

	return func() tea.Msg {
		return Credentials{
			Protocol:     proto,
			Provider:     m.inputs[inputProvider].Value(),
			Name:         m.inputs[inputName].Value(),
			Host:         m.inputs[inputEmail].Value(),
			FetchEmail:   m.inputs[inputFetchEmail].Value(),
			SendAsEmail:  m.inputs[inputSendAsEmail].Value(),
			CatchAll:     catchAll,
			Password:     m.inputs[inputPassword].Value(),
			IMAPServer:   m.inputs[inputIMAPServer].Value(),
			IMAPPort:     imapPort,
			SMTPServer:   m.inputs[inputSMTPServer].Value(),
			SMTPPort:     smtpPort,
			SMTPUsername: m.inputs[inputSMTPUsername].Value(),
			SMTPPassword: m.inputs[inputSMTPPassword].Value(),
			Insecure:     insecure,
			AuthMethod:   authMethod,
			JMAPEndpoint: m.inputs[inputJMAPEndpoint].Value(),
			POP3Server:   m.inputs[inputPOP3Server].Value(),
			POP3Port:     pop3Port,
			MaildirPath:  m.inputs[inputMaildirPath].Value(),
		}
	}
}

// tipText returns the contextual tip for the focused field.
func (m *Login) tipText() string {
	switch m.focusIndex {
	case inputProtocol:
		return "Use ←/→ to choose the protocol: imap (default), jmap, pop3, or maildir."
	case inputProvider:
		return "Enter your email provider (e.g., gmail, outlook, icloud) or 'custom'."
	case inputName:
		return "The name that will appear on emails you send."
	case inputEmail:
		return "Your full email address used to log in."
	case inputFetchEmail:
		return "Your email address. Separate several addresses of one mailbox with commas to get an account for each (e.g. me@icloud.com,me@mac.com)."
	case inputSendAsEmail:
		return "Optional From header override for outgoing email. Leave blank to send as the fetched address."
	case inputAuthMethod:
		if m.protocol() == protocolJMAP {
			return "Type 'token' for API token (Bearer auth, default) or 'password' for HTTP Basic auth."
		}
		return "Type 'oauth2' for OAuth2 or 'password' for app password."
	case inputPassword:
		return "Your password or an app-specific password if using 2FA."
	case inputIMAPServer:
		return "The server address for receiving emails."
	case inputIMAPPort:
		return "The port for the IMAP server (usually 993 for SSL)."
	case inputSMTPServer:
		return "The server address for sending emails."
	case inputSMTPPort:
		return "The port for the SMTP server (usually 587 for TLS)."
	case inputSMTPUsername:
		return "Optional SMTP login if it differs from your username. Leave blank to use your username."
	case inputSMTPPassword:
		return "Optional SMTP password. Leave blank to keep the stored one, or to use your password."
	case inputInsecure:
		return "Type 'true' to disable TLS certificate verification (not recommended)."
	case inputCatchAll:
		return "Type 'true' if every address on your domain is yours: replies then come from the address an email was sent to."
	case inputJMAPEndpoint:
		return "The JMAP session resource URL (e.g., https://api.fastmail.com/jmap/session)."
	case inputPOP3Server:
		return "The POP3 server address for receiving emails."
	case inputPOP3Port:
		return "The port for the POP3 server (usually 995 for SSL)."
	case inputMaildirPath:
		return "Local path to a Maildir directory (cur/new/tmp). Subfolders use .Foldername (Maildir++)."
	}
	return ""
}

// AddOAuthStatus appends a progress line from a running OAuth2 flow, shown below the form.
func (m *Login) AddOAuthStatus(line string) {
	m.oauthStatus = append(m.oauthStatus, line)
}

// SetEditMode sets the login form to edit an existing account.
func (m *Login) SetEditMode(accountID, protocol, provider, name, email, fetchEmail, sendAsEmail, imapServer string, imapPort int, smtpServer string, smtpPort int, insecure bool, jmapEndpoint, pop3Server string, pop3Port int, catchAll bool, maildirPath string) {
	m.isEditMode = true
	m.accountID = accountID

	if protocol == "" {
		protocol = protocolIMAP
	}
	m.inputs[inputProtocol].SetValue(protocol)
	m.inputs[inputProvider].SetValue(provider)
	m.inputs[inputName].SetValue(name)
	m.inputs[inputEmail].SetValue(email)
	m.inputs[inputFetchEmail].SetValue(fetchEmail)
	m.inputs[inputSendAsEmail].SetValue(sendAsEmail)
	if catchAll {
		m.inputs[inputCatchAll].SetValue("true")
	} else {
		m.inputs[inputCatchAll].SetValue("false")
	}
	m.inputs[inputInsecure].SetValue(strconv.FormatBool(insecure))
	m.showCustom = provider == "custom"

	if m.showCustom {
		m.inputs[inputIMAPServer].SetValue(imapServer)
		if imapPort != 0 {
			m.inputs[inputIMAPPort].SetValue(strconv.Itoa(imapPort))
		}
		m.inputs[inputSMTPServer].SetValue(smtpServer)
		if smtpPort != 0 {
			m.inputs[inputSMTPPort].SetValue(strconv.Itoa(smtpPort))
		}
	}

	if jmapEndpoint != "" {
		m.inputs[inputJMAPEndpoint].SetValue(jmapEndpoint)
	}
	if pop3Server != "" {
		m.inputs[inputPOP3Server].SetValue(pop3Server)
	}
	if pop3Port != 0 {
		m.inputs[inputPOP3Port].SetValue(strconv.Itoa(pop3Port))
	}
	// Also set SMTP for POP3 and Maildir, which can only receive mail
	if protocol == protocolPOP3 || protocol == protocolMaildir {
		m.inputs[inputSMTPServer].SetValue(smtpServer)
		if smtpPort != 0 {
			m.inputs[inputSMTPPort].SetValue(strconv.Itoa(smtpPort))
		}
	}
	if maildirPath != "" {
		m.inputs[inputMaildirPath].SetValue(maildirPath)
	}
	m.MarkSaved()
}

// SetSMTPUsername seeds the SMTP username field when editing an existing
// account. The SMTP password is never shown: left blank, it is kept.
func (m *Login) SetSMTPUsername(username string) {
	m.inputs[inputSMTPUsername].SetValue(username)
	m.MarkSaved()
}

// SetStoredPasswords says in the empty password fields whether the account
// being edited has a password and an SMTP password stored.
func (m *Login) SetStoredPasswords(password, smtpPassword bool) {
	placeholder := func(stored bool) string {
		if stored {
			return t("login.password_saved")
		}
		return t("login.password_not_set")
	}
	m.passwordPlaceholder = placeholder(password)
	m.inputs[inputSMTPPassword].Placeholder = placeholder(smtpPassword)
	m.updateFlags()
}

// SetAuthMethod seeds the auth-method field ("oauth2", "password" or "token")
// when editing an existing account, so saving the form keeps the account's
// authentication instead of silently switching it to a password login.
func (m *Login) SetAuthMethod(method string) {
	m.inputs[inputAuthMethod].SetValue(method)
	m.updateFlags()
	m.MarkSaved()
}

// GetAccountID returns the account ID being edited (if in edit mode).
func (m *Login) GetAccountID() string {
	return m.accountID
}

// IsEditMode returns whether the form is in edit mode.
func (m *Login) IsEditMode() bool {
	return m.isEditMode
}
