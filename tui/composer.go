package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"uuid"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	shortcode "github.com/floatpane/go-emoji-shortcode"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/address"
	"github.com/floatpane/matcha/pgp"
	"github.com/floatpane/matcha/spellcheck"
)

// spellcheckReadyMsg is delivered when the background spellcheck loader
// finishes (either downloading the default dictionary or loading an
// already-installed one).
type spellcheckReadyMsg struct {
	checker *spellcheck.Checker
}

// ToggleCcBccMsg is sent when the user toggles CC/BCC field visibility.
type ToggleCcBccMsg struct{}

// helpStyle draws help and hint text (rebuilt by RebuildStyles).
var helpStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

const (
	focusFrom = iota
	focusTo
	focusCc
	focusBcc
	focusSubject
	focusBody
	focusSignature
	focusAttachment
	focusEncryptSMIME
	focusSignSMIME
	focusSignPGP
	focusEncryptPGP
	focusSend
)

// keySpaceBar is how Bubble Tea v2 reports the space bar in KeyPressMsg.String().
const keySpaceBar = "space"

// truncateLines clips every line of s to at most w cells (no-op when w <= 0).
func truncateLines(s string, w int) string {
	if w <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if lipgloss.Width(l) > w {
			lines[i] = ansi.Truncate(l, w, "…")
		}
	}
	return strings.Join(lines, "\n")
}

// clampRendered guarantees a rendered view never exceeds w columns or h rows
// (a non-positive limit is ignored).
func clampRendered(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	if h > 0 && len(lines) > h {
		lines = lines[:h]
	}
	if w > 0 {
		for i, l := range lines {
			if lipgloss.Width(l) > w {
				lines[i] = ansi.Truncate(l, w, "")
			}
		}
	}
	return strings.Join(lines, "\n")
}

// Composer model holds the state of the email composition UI.
type Composer struct {
	focusIndex       int
	toInput          textinput.Model
	ccInput          textinput.Model
	bccInput         textinput.Model
	fromError        string
	toError          string
	ccError          string
	bccError         string
	subjectInput     textinput.Model
	bodyInput        textarea.Model
	signatureInput   textarea.Model
	attachmentPaths  []string
	forwarded        *config.ForwardedMessage // original message of a forward; its attachments follow attachmentPaths in the list
	attachmentNames  map[string]string
	attachmentCursor int
	encryptSMIME     bool
	signSMIME        bool
	signPGP          bool
	encryptPGP       bool
	width            int
	height           int
	confirmingExit   bool
	hideTips         bool

	// inPane is set while the composer is a pane of a split, beside another
	// panel (see ReplySplitView): its card then fills the area, neither
	// capped nor centred, and keeps its border down to
	// composerPaneCardMinWidth columns, so that the two panels line up.
	inPane bool

	// Multi-account support
	accounts            []config.Account
	selectedAccountIdx  int
	showAccountPicker   bool
	accountPickerCursor int             // highlighted picker row; applied on enter/click, dropped on esc
	fromInput           textinput.Model // editable From when account is catch-all

	// Mouse hit map of the last rendered frame (one entry per row, relative to
	// the composer's top-left corner), the cell the body editor starts at and
	// the footer hints drawn (hint hits index them).
	rowHits     [][]composerHit
	bodyRow     int
	bodyX       int
	footerHints []keyHint
	// dialogDrawn is the dialog the last frame showed over the form, so a
	// click only answers a dialog that was on screen.
	dialogDrawn composerDialog

	// pointer is where the mouse pointer is, in composer cells, and hover
	// the element drawn hovered in the frame being rendered (see Hover).
	pointer pointerPos
	hover   hoverTarget

	// The body window (composer_body.go): bodyH rows of the body editor
	// from row bodyScroll on, its scrollbar, and where the caret was when
	// the window last followed it.
	bodyH       int
	bodyScroll  int
	bodyBar     Scrollbar
	bodyCaretAt bodyCaret
	// bodyView is the body editor's last rendering, split into rows, and
	// bodyViewAt the editor state it shows (see bodyViewLines).
	bodyView   []string
	bodyViewAt bodyViewKey

	// styleGen is the composerStyleGen the inputs were last styled with.
	styleGen int

	// mode is what the composer writes, as set with SetMode. forwarding is
	// set when its first body holds a forwarded message: a composer whose
	// mode was never set (a reopened draft) goes by it (see composeMode).
	mode       ComposeMode
	forwarding bool

	// Contact suggestions
	suggestions        []config.Contact
	selectedSuggestion int
	showSuggestions    bool
	lastToValue        string

	// Draft persistence. saved is the email as it was opened or last saved
	// (see Unsaved).
	draftID string
	saved   config.Draft

	// CC/BCC visibility
	showCcBcc bool

	// Reply context
	inReplyTo  string
	references []string

	// Hidden quoted text (appended to body when sending, but not shown in editor)
	quotedText string

	// Plugin status text shown in the help bar
	pluginStatus      string
	pluginKeyBindings []PluginKeyBinding

	// Plugin prompt overlay
	showPluginPrompt        bool
	pluginPromptInput       textinput.Model
	pluginPromptPlaceholder string

	// Emoji shortcode suggestions (e.g. :smile: -> 😄).
	emojiSuggestions    []string
	emojiSelected       int
	emojiShow           bool
	emojiShortcode      string
	emojiShortcodeStart int // byte offset of the leading ':' in the current line
	emojiShortcodeEnd   int // byte offset of the end of the shortcode in the current line
	emojiShortcodeLine  int // index of the logical line containing the shortcode

	spellChecker            *spellcheck.Checker
	spellSuggestions        []string
	spellSelected           int
	spellShow               bool
	spellWordOnLine         int    // index of the logical line containing the word
	spellWordLineStart      int    // byte offset of the word within its logical line
	spellWordLineEnd        int    // byte offset of the word's end within its logical line
	spellWord               string // the misspelled word (as currently in body)
	spellLastBody           string // last body value we computed suggestions for
	spellLastCursorRow      int
	spellLastCursorCol      int
	disableSpellcheck       bool
	disableSpellSuggestions bool

	// WKD key download confirmation
	wkdConfirmRecipients []string // recipients missing local keys, awaiting confirmation

	// PGP keys discovered for recipients (local or WKD). Used to decide when to
	// show the PGP encryption toggle.
	pgpKeysAvailable map[string]bool
	// pgpLookedUp holds the recipients refreshPGPKeyAvailability last saw.
	pgpLookedUp []string

	// smimeCerts caches whether a recipient has an S/MIME certificate.
	smimeCerts smimeCertLookup
}

// NewComposer initializes a new composer model.
func NewComposer(from, to, subject, body string, hideTips bool) *Composer {
	m := &Composer{
		draftID:          uuid.New().String(),
		hideTips:         hideTips,
		attachmentNames:  make(map[string]string),
		pgpKeysAvailable: make(map[string]bool),
		showCcBcc:        true, // Default to showing CC/BCC for backward compatibility
	}

	// The envelope inputs have no prompt: the label gutter names them.
	m.toInput = newComposerInput(t("composer.to_placeholder"))
	m.toInput.SetValue(to)
	m.ccInput = newComposerInput(t("composer.cc_placeholder"))
	m.bccInput = newComposerInput(t("composer.bcc_placeholder"))
	m.subjectInput = newComposerInput(t("composer.subject_placeholder"))
	m.subjectInput.SetValue(subject)
	m.fromInput = newComposerInput(t("composer.from_placeholder"))

	m.bodyInput = newComposerBody(t("composer.body_placeholder"), body)
	m.bodyH = composerUnsizedBodyRows
	m.hover = noHover
	m.forwarding = strings.Contains(body, forwardedMessageMarker)

	m.signatureInput = newComposerEditor(t("composer.signature_placeholder"))
	m.signatureInput.SetHeight(3)
	m.updateSignature()
	m.styleInputs()

	// Start focus on To field (From is selectable but not a text input)
	m.focusIndex = focusTo
	m.toInput.Focus()

	return m
}

// forwardedMessageMarker opens the original message the app puts in the
// body of a forward (app.go, ForwardEmailMsg). It tells a forward apart
// when the composer was not told its mode (see composeMode).
const forwardedMessageMarker = "---------- Forwarded message ----------"

// ComposeMode is what a composer writes: a new message, a reply or a
// forward. The composer's card names it in its title.
type ComposeMode int

const (
	// composeModeUnset is the mode of a composer nobody told: it goes by
	// its content (see composeMode).
	composeModeUnset ComposeMode = iota
	// ComposeNew writes a new message.
	ComposeNew
	// ComposeReply writes a reply, to the sender or to everyone.
	ComposeReply
	// ComposeForward forwards a message.
	ComposeForward
)

// SetMode says what the composer writes. The app sets it when it opens the
// composer to reply or to forward, so the title does not depend on the
// body's text.
func (m *Composer) SetMode(mode ComposeMode) {
	m.mode = mode
}

// composeMode is the mode set with SetMode. A composer opened without one,
// such as a reopened draft, goes by its content: a body holding a forwarded
// message is a forward, and a composer that knows the message it answers is
// a reply.
func (m *Composer) composeMode() ComposeMode {
	switch {
	case m.mode != composeModeUnset:
		return m.mode
	case m.forwarding:
		return ComposeForward
	case m.inReplyTo != "" || m.quotedText != "":
		return ComposeReply
	}
	return ComposeNew
}

// newComposerInput builds an envelope text input.
func newComposerInput(placeholder string) textinput.Model {
	in := textinput.New()
	in.Placeholder = placeholder
	in.Prompt = ""
	return in
}

// newComposerEditor builds the body or signature editor: no prompt or line
// numbers, and no line limit (the default MaxHeight of 99 stops Enter at
// the 99th line, which a long forwarded message reaches).
func newComposerEditor(placeholder string) textarea.Model {
	ta := textarea.New()
	ta.Placeholder = placeholder
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.MaxHeight = 0
	// The textarea measures its gutter (prompt and line numbers) in
	// SetWidth, and maps clicks past the gutter it measured: without this
	// call an editor the layout never resizes would still count the default
	// prompt and put a clicked caret two columns left of the click.
	ta.SetWidth(ta.Width())
	return ta
}

func normalizeEmailList(value string) (string, bool) {
	recipients := address.Split(value)
	for i, recipient := range recipients {
		bare, err := address.Bare(recipient)
		if err != nil {
			return strings.TrimSpace(value), false
		}
		// A name with a comma stays in sight, in case it was meant as two
		// recipients.
		if !strings.Contains(recipient, ",") {
			recipients[i] = bare
		}
	}
	return strings.Join(recipients, ", "), true
}

func (m *Composer) hasAnyRecipient() bool {
	return strings.TrimSpace(m.toInput.Value()) != "" ||
		strings.TrimSpace(m.ccInput.Value()) != "" ||
		strings.TrimSpace(m.bccInput.Value()) != ""
}

func (m *Composer) validateFromField() bool { //nolint:unparam
	if !m.isCatchAllAccount() {
		m.fromError = ""
		return true
	}
	value := address.Quote(m.fromInput.Value())
	if _, err := address.Bare(value); err != nil {
		m.fromError = t("composer.invalid_email")
		return false
	}
	m.fromInput.SetValue(value)
	m.fromError = ""
	return true
}

func (m *Composer) validateEmailField(focus int) bool { //nolint:unparam
	var input *textinput.Model
	var setError func(string)
	switch focus {
	case focusTo:
		input = &m.toInput
		setError = func(err string) { m.toError = err }
	case focusCc:
		input = &m.ccInput
		setError = func(err string) { m.ccError = err }
	case focusBcc:
		input = &m.bccInput
		setError = func(err string) { m.bccError = err }
	default:
		return true
	}

	normalized, ok := normalizeEmailList(input.Value())
	if !ok {
		setError(t("composer.invalid_email"))
		return false
	}
	input.SetValue(normalized)
	setError("")
	return true
}

func (m *Composer) canSendEmail() bool {
	m.validateFromField()
	m.validateEmailField(focusTo)
	m.validateEmailField(focusCc)
	m.validateEmailField(focusBcc)
	return m.fromError == "" && m.toError == "" && m.ccError == "" && m.bccError == ""
}

// updateSignature updates the signature input based on the current selected account.
func (m *Composer) updateSignature() {
	if len(m.accounts) > 0 && m.selectedAccountIdx < len(m.accounts) {
		acc := &m.accounts[m.selectedAccountIdx]
		if sig, err := config.LoadSignatureForAccount(acc); err == nil && sig != "" {
			m.signatureInput.SetValue(sig)
		} else if sig, err := config.LoadSignature(); err == nil && sig != "" {
			m.signatureInput.SetValue(sig)
		} else {
			m.signatureInput.SetValue("")
		}
		// Seed the editable From address for catch-all accounts.
		m.fromInput.SetValue(acc.FormatFromHeader())
		return
	}

	if sig, err := config.LoadSignature(); err == nil && sig != "" {
		m.signatureInput.SetValue(sig)
	} else {
		m.signatureInput.SetValue("")
	}
}

// updatePGPDefaults seeds signPGP from the selected account's PGPSignByDefault.
func (m *Composer) updatePGPDefaults() {
	if acc := m.getSelectedAccount(); acc != nil {
		m.signPGP = acc.PGPSignByDefault
	}
}

func (m *Composer) updateSMIMEDefaults() {
	if acc := m.getSelectedAccount(); acc != nil {
		m.signSMIME = acc.SMIMESignByDefault
	}
}

func (m *Composer) signSMIMEEnabled() bool {
	acc := m.getSelectedAccount()
	if !pgp.HasSMIMESetup(acc) {
		return false
	}
	return m.signSMIME
}

func (m *Composer) pgpRecipients() []string {
	var recipients []string
	for _, s := range []string{m.toInput.Value(), m.ccInput.Value(), m.bccInput.Value()} {
		for _, r := range address.Split(s) {
			if email, err := address.Bare(r); err == nil {
				r = email
			}
			recipients = append(recipients, r)
		}
	}
	return recipients
}

func (m *Composer) hasPGPKeyAvailable() bool {
	for _, email := range m.pgpRecipients() {
		if m.pgpKeysAvailable[email] {
			return true
		}
	}
	return false
}

func (m *Composer) missingRecipientKeys() []string {
	var missing []string
	for _, email := range m.pgpRecipients() {
		if !m.pgpKeysAvailable[email] {
			missing = append(missing, email)
		}
	}
	return missing
}

// hasSMIMECertForAnyRecipient reports whether some recipient has an S/MIME
// certificate. Looking one up reads the disk, and the answer decides which
// crypto chips the form draws on every frame (pointer moves included), so it
// is kept per account and recipient list.
func (m *Composer) hasSMIMECertForAnyRecipient() bool {
	acc := m.getSelectedAccount()
	if !pgp.HasSMIMESetup(acc) {
		return false
	}
	recipients := m.pgpRecipients()
	key := strings.Join(append([]string{acc.ID, acc.Email}, recipients...), "\n")
	if m.smimeCerts.known && m.smimeCerts.key == key {
		return m.smimeCerts.found
	}
	found := slices.ContainsFunc(recipients, func(email string) bool {
		return pgp.HasSMIMECertForRecipient(email, acc)
	})
	m.smimeCerts = smimeCertLookup{key: key, found: found, known: true}
	return found
}

// smimeCertLookup is the last answer of hasSMIMECertForAnyRecipient, for
// the account and recipients in key.
type smimeCertLookup struct {
	key          string
	found, known bool
}

// refreshPGPKeyAvailability looks up the keys of the recipients added since
// the last call. It runs on every key typed in a recipient field, and a lookup
// is a web request: for all of a long list that would be hundreds per key.
func (m *Composer) refreshPGPKeyAvailability() tea.Cmd {
	recipients := m.pgpRecipients()
	var cmds []tea.Cmd
	for _, email := range recipients {
		if !m.pgpKeysAvailable[email] && !slices.Contains(m.pgpLookedUp, email) {
			cmds = append(cmds, m.lookupPGPKeyCmd(email))
		}
	}
	m.pgpLookedUp = recipients
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m *Composer) lookupPGPKeyCmd(email string) tea.Cmd {
	return func() tea.Msg {
		found, err := pgp.HasLocalKeyForRecipient(email)
		if err == nil && found {
			return pgpKeyFoundMsg{email: email, source: "local"}
		}
		entity, err := pgp.LookupWKD(email)
		if err != nil {
			return nil
		}
		return pgpKeyFoundMsg{email: email, source: "wkd", entity: entity}
	}
}

type pgpKeyFoundMsg struct {
	email  string
	source string
	entity any
}

// pgpKeyInstalledMsg reports the outcome of a confirmed WKD key download.
type pgpKeyInstalledMsg struct {
	email  string
	ok     bool
	notice tea.Msg // notification to surface to the user
}

func (m *Composer) installPGPKeyCmd(email string) tea.Cmd {
	return func() tea.Msg {
		cfgDir, err := config.GetConfigDir()
		if err != nil {
			return pgpKeyInstalledMsg{email: email, notice: NotifyMsg{Message: "PGP: could not determine config directory"}}
		}
		pgpDir := cfgDir + "/pgp"
		entity, err := pgp.LookupWKD(email)
		if err != nil {
			return pgpKeyInstalledMsg{email: email, notice: NotifyMsg{Message: fmt.Sprintf("PGP: could not download key for %s", email)}}
		}
		if err := pgp.CacheWKDKey(pgpDir, email, entity); err != nil {
			return pgpKeyInstalledMsg{email: email, notice: NotifyMsg{Message: fmt.Sprintf("PGP: could not save key for %s", email)}}
		}
		return pgpKeyInstalledMsg{email: email, ok: true, notice: InfoNotifyMsg{Message: fmt.Sprintf("PGP key downloaded for %s", email), Duration: 2}}
	}
}

// visibleCryptoToggles lists the crypto toggles shown for the current
// account and recipients, in display order. An enabled encryption toggle stays
// visible even when it no longer applies (e.g. the recipient with a key was
// removed), so the user can always see it and turn it off.
func (m *Composer) visibleCryptoToggles() []int {
	selAcc := m.getSelectedAccount()
	hasSMIME := pgp.HasSMIMESetup(selAcc)
	hasPGP := pgp.HasPGPSetup(selAcc)

	var toggles []int
	if m.encryptSMIME || (hasSMIME && m.hasSMIMECertForAnyRecipient()) {
		toggles = append(toggles, focusEncryptSMIME)
	}
	if hasSMIME {
		toggles = append(toggles, focusSignSMIME)
	}
	if hasPGP {
		toggles = append(toggles, focusSignPGP)
	}
	if m.encryptPGP || (hasPGP && m.hasPGPKeyAvailable()) {
		toggles = append(toggles, focusEncryptPGP)
	}
	return toggles
}

// ccBccVisible reports whether the Cc/Bcc rows are shown. They are always
// shown when they hold recipients, so nobody is ever mailed invisibly.
func (m *Composer) ccBccVisible() bool {
	return m.showCcBcc ||
		strings.TrimSpace(m.ccInput.Value()) != "" ||
		strings.TrimSpace(m.bccInput.Value()) != ""
}

func (m *Composer) orderedFocusIndices() []int {
	minFocus := focusFrom
	// Skip From field if only one non-catch-all account (nothing to switch or edit)
	if len(m.accounts) <= 1 && !m.isCatchAllAccount() {
		minFocus = focusTo
	}

	indices := make([]int, 0, 8+len(m.visibleCryptoToggles())+1)
	indices = append(indices,
		focusFrom,
		focusTo,
	)
	if m.ccBccVisible() {
		indices = append(indices, focusCc, focusBcc)
	}
	indices = append(indices,
		focusSubject,
		focusBody,
		focusSignature,
		focusAttachment,
	)
	indices = append(indices, m.visibleCryptoToggles()...)
	indices = append(indices, focusSend)

	result := make([]int, 0, len(indices))
	for _, idx := range indices {
		if idx >= minFocus {
			result = append(result, idx)
		}
	}
	return result
}

func (m *Composer) advanceFocus(focusList []int) {
	m.cycleFocus(focusList, 1)
}

func (m *Composer) retreatFocus(focusList []int) {
	m.cycleFocus(focusList, -1)
}

func (m *Composer) cycleFocus(focusList []int, delta int) {
	if len(focusList) == 0 {
		return
	}
	pos := -1
	for i, f := range focusList {
		if f == m.focusIndex {
			pos = i
			break
		}
	}
	if pos == -1 {
		if delta > 0 {
			pos = -1
		} else {
			pos = len(focusList)
		}
	}
	pos += delta
	pos = ((pos % len(focusList)) + len(focusList)) % len(focusList)
	m.focusIndex = focusList[pos]
}

// NewComposerWithAccounts initializes a composer with multiple account support.
func NewComposerWithAccounts(accounts []config.Account, selectedAccountID string, to, subject, body string, hideTips bool) *Composer {
	m := NewComposer("", to, subject, body, hideTips)
	m.accounts = accounts
	m.showCcBcc = true // Will be updated by caller if needed

	// Find the selected account index
	for i, acc := range accounts {
		if acc.ID == selectedAccountID {
			m.selectedAccountIdx = i
			break
		}
	}
	m.updateSignature()
	m.updatePGPDefaults()
	m.updateSMIMEDefaults()

	return m
}

// ResetConfirmation ensures a restored draft isnt stuck in the exit prompt.
func (m *Composer) ResetConfirmation() {
	m.confirmingExit = false
}

// SetFromOverride pre-fills the editable From field (used for catch-all replies).
func (m *Composer) SetFromOverride(addr string) {
	m.fromInput.SetValue(addr)
}

// SetSpellcheckOptions toggles spellcheck features for this composer. Pass
// disableCheck=true to skip dictionary download/highlighting entirely;
// disableSuggestions=true keeps inline underlines but suppresses the popup.
func (m *Composer) SetSpellcheckOptions(disableCheck, disableSuggestions bool) {
	m.disableSpellcheck = disableCheck
	m.disableSpellSuggestions = disableSuggestions
	if disableCheck {
		m.spellChecker = nil
		m.spellShow = false
		m.spellSuggestions = nil
	}
}

func (m *Composer) Init() tea.Cmd {
	if m.saved.ID == "" { // not when it comes back to the screen
		m.saved = m.ToDraft()
	}
	cmds := []tea.Cmd{textinput.Blink}
	if !m.disableSpellcheck {
		cmds = append(cmds, loadSpellcheckCmd())
	}
	if pgp.HasPGPSetup(m.getSelectedAccount()) {
		cmds = append(cmds, m.refreshPGPKeyAvailability()) // a reply has recipients
	}
	return tea.Batch(cmds...)
}

// loadSpellcheckCmd ensures the default dictionary is downloaded and
// loaded into a new Checker. Network errors are swallowed: spellcheck is a
// non-essential overlay, so the composer continues to work normally.
func loadSpellcheckCmd() tea.Cmd {
	return func() tea.Msg {
		lang, err := spellcheck.EnsureDefault()
		if err != nil {
			return spellcheckReadyMsg{checker: nil}
		}
		c := spellcheck.NewChecker()
		if err := c.LoadLang(lang); err != nil {
			return spellcheckReadyMsg{checker: nil}
		}
		return spellcheckReadyMsg{checker: c}
	}
}

// updateSpellSuggestions inspects the body cursor position and refreshes
// the suggestion popup. It only fires when the cursor sits at the end of
// a misspelled word.
func (m *Composer) updateSpellSuggestions() {
	m.spellShow = false
	m.spellSuggestions = nil
	m.spellWord = ""

	if m.disableSpellcheck || m.disableSpellSuggestions {
		return
	}
	if m.spellChecker == nil || !m.spellChecker.Loaded() {
		return
	}
	if m.focusIndex != focusBody {
		return
	}

	value := m.bodyInput.Value()
	row := m.bodyInput.Line()
	col := m.bodyInput.Column()
	lines := strings.Split(value, "\n")
	if row < 0 || row >= len(lines) {
		return
	}
	line := lines[row]
	lineRunes := []rune(line)
	if col > len(lineRunes) {
		col = len(lineRunes)
	}

	// Walk back from cursor while we have letters or internal connectors.
	end := col
	start := col
	for start > 0 {
		r := lineRunes[start-1]
		if isWordContinuation(r) {
			start--
			continue
		}
		break
	}
	// If the word is preceded by a colon, the user is typing an emoji shortcode;
	// skip spellcheck so the emoji picker can handle it.
	if start > 0 && lineRunes[start-1] == ':' {
		return
	}
	// Trim leading connectors so the word starts on a letter.
	for start < end && !isLetter(lineRunes[start]) {
		start++
	}
	// Don't suggest replacements while the user is still mid-apostrophe or
	// mid-hyphen: the word isn't finished, and accepting requires the cursor
	// to sit right at the end of the word.
	if end > start && !isLetter(lineRunes[end-1]) {
		return
	}
	if end-start < 2 {
		return
	}

	word := string(lineRunes[start:end])
	if !spellcheck.IsCheckable(word) {
		return
	}
	if m.spellChecker.Check(word) {
		return
	}

	suggestions := m.spellChecker.Suggest(word, 5)
	if len(suggestions) == 0 {
		return
	}

	m.spellSuggestions = suggestions
	m.spellSelected = 0
	m.spellShow = true
	m.spellWord = word

	// Byte offsets within the current line, needed by the accept handler.
	m.spellWordLineStart = len(string(lineRunes[:start]))
	m.spellWordLineEnd = len(string(lineRunes[:end]))
	m.spellWordOnLine = row

	// Cache cursor position so a no-op key (e.g. arrow without movement)
	// doesn't redundantly recompute suggestions.
	m.spellLastBody = value
	m.spellLastCursorRow = row
	m.spellLastCursorCol = col
}

// updateEmojiSuggestions inspects the body cursor position and refreshes the
// emoji shortcode suggestion popup. It triggers when the user has typed a ':'
// followed by at least two word characters before the cursor on the same line.
func (m *Composer) updateEmojiSuggestions() {
	m.emojiShow = false
	m.emojiSuggestions = nil
	m.emojiShortcode = ""

	if m.focusIndex != focusBody {
		return
	}

	value := m.bodyInput.Value()
	row := m.bodyInput.Line()
	col := m.bodyInput.Column()
	lines := strings.Split(value, "\n")
	if row < 0 || row >= len(lines) {
		return
	}
	line := lines[row]
	lineRunes := []rune(line)
	if col > len(lineRunes) {
		col = len(lineRunes)
	}

	// Walk back from cursor while we have valid shortcode characters.
	end := col
	start := col
	for start > 0 {
		r := lineRunes[start-1]
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			start--
			continue
		}
		break
	}
	if start == 0 || start > len(lineRunes) || lineRunes[start-1] != ':' {
		return
	}
	if end-start < 2 {
		return
	}
	code := string(lineRunes[start:end])
	if code == "" {
		return
	}

	matches := shortcode.Suggest(code)
	if len(matches) == 0 {
		return
	}

	// Render each suggestion as "shortcode :emoji".
	suggestions := make([]string, 0, len(matches))
	for _, match := range matches {
		suggestions = append(suggestions, match.Code+" "+match.Emoji)
	}
	m.emojiSuggestions = suggestions
	m.emojiSelected = 0
	m.emojiShow = true
	m.emojiShortcode = code

	m.emojiShortcodeLine = row
	m.emojiShortcodeStart = len(string(lineRunes[:start-1])) // start of ':'
	m.emojiShortcodeEnd = len(string(lineRunes[:end]))
}

// acceptEmojiSuggestion replaces the typed shortcode (including the leading
// colon) with the selected emoji character.
func (m *Composer) acceptEmojiSuggestion() {
	if !m.emojiShow || len(m.emojiSuggestions) == 0 {
		return
	}
	if m.emojiSelected < 0 || m.emojiSelected >= len(m.emojiSuggestions) {
		return
	}
	// Only accept if the cursor is still right after the typed shortcode.
	row := m.bodyInput.Line()
	col := m.bodyInput.Column()
	lines := strings.Split(m.bodyInput.Value(), "\n")
	// The offsets were recorded when the popup opened; if the body changed
	// since (e.g. via the external editor) they may no longer fit the line.
	if row != m.emojiShortcodeLine || row >= len(lines) || m.emojiShortcodeEnd > len(lines[row]) {
		m.emojiShow = false
		m.emojiSuggestions = nil
		return
	}
	endRunes := len([]rune(lines[row][:m.emojiShortcodeEnd]))
	if col != endRunes {
		m.emojiShow = false
		m.emojiSuggestions = nil
		return
	}

	selected := m.emojiSuggestions[m.emojiSelected]
	parts := strings.SplitN(selected, " ", 2)
	if len(parts) != 2 {
		return
	}
	emoji := strings.TrimSpace(parts[1])
	if emoji == "" {
		return
	}

	// Delete the colon plus the typed shortcode characters.
	codeRuneLen := len([]rune(m.emojiShortcode)) + 1
	for range codeRuneLen {
		m.bodyInput, _ = m.bodyInput.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	m.bodyInput.InsertString(emoji)
	m.invalidateBodyView()

	m.emojiShow = false
	m.emojiSuggestions = nil
	m.emojiShortcode = ""
}

// acceptSpellSuggestion replaces the misspelled word currently under the
// cursor with the selected suggestion. It works by sending backspace key
// events to the textarea (so the textarea's own bookkeeping stays in
// sync) and then inserting the replacement text.
func (m *Composer) acceptSpellSuggestion() {
	if !m.spellShow || len(m.spellSuggestions) == 0 {
		return
	}
	if m.spellSelected < 0 || m.spellSelected >= len(m.spellSuggestions) {
		return
	}
	suggestion := m.spellSuggestions[m.spellSelected]

	// Only replace when the cursor is still at the end of the word we
	// recorded — otherwise the user moved and the popup is stale.
	row := m.bodyInput.Line()
	col := m.bodyInput.Column()
	lines := strings.Split(m.bodyInput.Value(), "\n")
	// The offsets were recorded when the popup opened; if the body changed
	// since (e.g. via the external editor) they may no longer fit the line.
	if row != m.spellWordOnLine || row >= len(lines) || m.spellWordLineEnd > len(lines[row]) {
		m.spellShow = false
		m.spellSuggestions = nil
		return
	}
	endRunes := len([]rune(lines[row][:m.spellWordLineEnd]))
	if col != endRunes {
		m.spellShow = false
		m.spellSuggestions = nil
		return
	}

	wordRuneLen := len([]rune(m.spellWord))
	for range wordRuneLen {
		m.bodyInput, _ = m.bodyInput.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	m.bodyInput.InsertString(suggestion)
	m.invalidateBodyView()

	m.spellShow = false
	m.spellSuggestions = nil
	m.spellWord = ""
}

func isWordContinuation(r rune) bool {
	return isLetter(r) || r == '\'' || r == '’' || r == '-'
}

func isLetter(r rune) bool {
	if r < 0x80 {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
	}
	return unicode.IsLetter(r)
}

func (m *Composer) getFromAddress() string {
	if len(m.accounts) > 0 && m.selectedAccountIdx < len(m.accounts) {
		return m.accounts[m.selectedAccountIdx].FormatFromHeader()
	}
	return ""
}

func (m *Composer) isCatchAllAccount() bool {
	if len(m.accounts) > 0 && m.selectedAccountIdx < len(m.accounts) {
		return m.accounts[m.selectedAccountIdx].CatchAll
	}
	return false
}

func (m *Composer) getSelectedAccount() *config.Account {
	if len(m.accounts) > 0 && m.selectedAccountIdx < len(m.accounts) {
		return &m.accounts[m.selectedAccountIdx]
	}
	return nil
}

// formatAttachmentName is how an attachment chip names a file: its name and
// size ("report.pdf · 1.2 MB"), or just the name when it can't be read.
func formatAttachmentName(path string) string {
	name := filepath.Base(path)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return name
	}
	return name + " · " + tfs(info.Size())
}

func (m *Composer) attachmentDisplayName(path string) string {
	if name, ok := m.attachmentNames[path]; ok {
		return name
	}
	return filepath.Base(path)
}

// attachmentCount is the number of picked files plus forwarded attachments.
// Indexes below len(attachmentPaths) are files; the rest are forwarded parts.
func (m *Composer) attachmentCount() int {
	return len(m.attachmentPaths) + len(m.forwardedAttachments())
}

func (m *Composer) forwardedAttachments() []config.ForwardedAttachment {
	if m.forwarded == nil {
		return nil
	}
	return m.forwarded.Attachments
}

// forwardedAttachmentFailed reports whether a forwarded attachment cannot be
// sent: it did not load, or it loaded empty.
func forwardedAttachmentFailed(att config.ForwardedAttachment) bool {
	return att.Err != "" || len(att.Data) == 0
}

func (m *Composer) clampAttachmentCursor() {
	n := m.attachmentCount()
	if m.attachmentCursor >= n {
		m.attachmentCursor = n - 1
	}
	if m.attachmentCursor < 0 {
		m.attachmentCursor = 0
	}
}

func (m *Composer) removeSelectedAttachment() {
	m.clampAttachmentCursor()
	m.removeAttachment(m.attachmentCursor)
}

func suggestionDisplay(s config.Contact, suggestionWidth int) string {
	display := s.Email
	if len(s.Addresses) > 0 {
		display = fmt.Sprintf("%s (%s)", s.Name, strings.Join(s.Addresses, ", "))
		return truncateSuggestionDisplay(display, suggestionWidth)
	} else if s.Name != "" && s.Name != s.Email {
		display = fmt.Sprintf("%s <%s>", s.Name, s.Email)
	}
	return display
}

// suggestionDisplayWidth is the text width available to a contact suggestion
// inside the suggestion box (border, padding and "> " marker take 6 cells).
func suggestionDisplayWidth(width int) int {
	if width <= 0 {
		return 40
	}
	return max(width-6, 1)
}

func truncateSuggestionDisplay(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 0 {
		return ""
	}
	if maxLen <= 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}

// setFocusTo blurs all inputs, sets focusIndex to the given constant, and
// focuses the corresponding input widget.
func (m *Composer) setFocusTo(focus int) tea.Cmd {
	m.fromInput.Blur()
	m.toInput.Blur()
	m.ccInput.Blur()
	m.bccInput.Blur()
	m.subjectInput.Blur()
	m.bodyInput.Blur()
	m.signatureInput.Blur()
	m.invalidateBodyView() // focusing it again restarts its cursor's blink
	m.spellShow = false
	m.spellSuggestions = nil
	if focus != focusTo {
		// Contact suggestions belong to the To field; leaving it must not
		// leave them armed (Enter would otherwise rewrite To).
		m.showSuggestions = false
		m.suggestions = nil
	}
	m.focusIndex = focus
	switch focus {
	case focusFrom:
		if m.isCatchAllAccount() {
			return m.fromInput.Focus()
		}
	case focusTo:
		return m.toInput.Focus()
	case focusCc:
		return m.ccInput.Focus()
	case focusBcc:
		return m.bccInput.Focus()
	case focusSubject:
		return m.subjectInput.Focus()
	case focusBody:
		return m.bodyInput.Focus()
	case focusSignature:
		return m.signatureInput.Focus()
	}
	return nil
}

// Update handles msg and looks up the PGP keys of the recipients once they
// change, whether they are typed, pasted or picked from the suggestions.
func (m *Composer) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	keysFor := func() [4]string {
		return [4]string{m.GetSelectedAccountID(), m.toInput.Value(), m.ccInput.Value(), m.bccInput.Value()}
	}
	before := keysFor()
	if paste, ok := msg.(tea.PasteMsg); ok {
		paste.Content = lineBreaks(paste.Content)
		msg = paste
	}
	model, cmd := m.update(msg)
	if keysFor() != before && pgp.HasPGPSetup(m.getSelectedAccount()) {
		cmd = tea.Batch(cmd, m.refreshPGPKeyAvailability())
	}
	return model, cmd
}

func (m *Composer) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case ToggleCcBccMsg:
		return m, m.toggleCcBcc()

	case tea.MouseMsg:
		return m, m.handleMouse(msg)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// Size the inputs and editors to the card, and the hit map to the
		// frame the new size shows.
		_ = m.render()
		return m, nil

	case spellcheckReadyMsg:
		if msg.checker != nil {
			m.spellChecker = msg.checker
			m.updateSpellSuggestions()
		}
		return m, nil

	case pgpKeyFoundMsg:
		if msg.email != "" {
			m.pgpKeysAvailable[msg.email] = true
		}
		if msg.source == "wkd" {
			return m, func() tea.Msg {
				return InfoNotifyMsg{Message: fmt.Sprintf("PGP key found for %s", msg.email), Duration: 2}
			}
		}
		return m, nil

	case pgpKeyInstalledMsg:
		return m, m.handleKeyInstalled(msg)

	case FileSelectedMsg:
		m.addAttachments(msg.Paths)
		return m, nil

	case tea.KeyPressMsg:
		if handled, cmd := m.handleKeyPress(msg); handled {
			return m, cmd
		}
	}

	switch m.focusIndex {
	case focusFrom:
		if m.isCatchAllAccount() {
			previousFromValue := m.fromInput.Value()
			m.fromInput, cmd = m.fromInput.Update(msg)
			cmds = append(cmds, cmd)
			if m.fromInput.Value() != previousFromValue {
				m.fromError = ""
			}
		}
	case focusTo:
		previousToValue := m.toInput.Value()
		m.toInput, cmd = m.toInput.Update(msg)
		cmds = append(cmds, cmd)

		// Check if To field value changed and update suggestions
		currentValue := m.toInput.Value()
		if currentValue != m.lastToValue {
			if currentValue != previousToValue {
				m.toError = ""
			}
			m.lastToValue = currentValue

			// Extract the last comma-separated part for searching
			parts := strings.Split(currentValue, ",")
			lastPart := strings.TrimSpace(parts[len(parts)-1])

			if len(lastPart) >= 2 {
				m.suggestions = config.SearchContactsForAccount(lastPart, m.GetSelectedAccountID())
				m.showSuggestions = len(m.suggestions) > 0
				m.selectedSuggestion = 0
			} else {
				m.showSuggestions = false
				m.suggestions = nil
			}
		}
	case focusCc:
		previousCcValue := m.ccInput.Value()
		m.ccInput, cmd = m.ccInput.Update(msg)
		cmds = append(cmds, cmd)
		if m.ccInput.Value() != previousCcValue {
			m.ccError = ""
		}
	case focusBcc:
		previousBccValue := m.bccInput.Value()
		m.bccInput, cmd = m.bccInput.Update(msg)
		cmds = append(cmds, cmd)
		if m.bccInput.Value() != previousBccValue {
			m.bccError = ""
		}
	case focusSubject:
		m.subjectInput, cmd = m.subjectInput.Update(msg)
		cmds = append(cmds, cmd)
	case focusBody:
		prevBody := m.bodyInput.Value()
		prevRow := m.bodyInput.Line()
		prevCol := m.bodyInput.Column()
		m.bodyInput, cmd = m.bodyInput.Update(msg)
		m.invalidateBodyView() // an edit, a cursor blink
		cmds = append(cmds, cmd)
		// Only recompute suggestions when the body state actually changes.
		// Cursor-blink ticks otherwise reset spellSelected to 0 every blink.
		if m.bodyInput.Value() != prevBody ||
			m.bodyInput.Line() != prevRow ||
			m.bodyInput.Column() != prevCol {
			m.updateSpellSuggestions()
			m.updateEmojiSuggestions()
		}
	case focusSignature:
		m.signatureInput, cmd = m.signatureInput.Update(msg)
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

// addAttachments appends newly picked files, skipping ones already attached.
func (m *Composer) addAttachments(paths []string) {
	for _, newPath := range paths {
		if slices.Contains(m.attachmentPaths, newPath) {
			continue
		}
		m.attachmentPaths = append(m.attachmentPaths, newPath)
		m.attachmentNames[newPath] = formatAttachmentName(newPath)
	}
	m.clampAttachmentCursor()
}

// handleKeyInstalled records a key downloaded after the WKD confirmation.
func (m *Composer) handleKeyInstalled(msg pgpKeyInstalledMsg) tea.Cmd {
	if msg.ok {
		m.pgpKeysAvailable[msg.email] = true
	}
	if msg.notice == nil {
		return nil
	}
	notice := msg.notice
	return func() tea.Msg { return notice }
}

// handleKeyPress processes keys for dialogs, popups and form navigation. It
// reports false when the key should go to the focused input instead.
func (m *Composer) handleKeyPress(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if handled, cmd := m.handleDialogKey(msg); handled {
		return true, cmd
	}
	if m.handlePopupKey(msg) {
		return true, nil
	}
	if handled, cmd := m.handleFormKey(msg); handled {
		return true, cmd
	}
	return m.pageBodyKey(msg), nil
}

// handleDialogKey routes keys to whichever modal dialog is open. The
// questions answer y or n, esc meaning no; the plugin prompt and the
// account picker take enter and esc, and the prompt's input every other key.
func (m *Composer) handleDialogKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	d := m.openDialog()
	key := msg.String()
	switch d {
	case noDialog:
		return false, nil
	case dialogPluginPrompt:
		if key == keyEnter || key == "esc" {
			return true, m.answerDialog(d, key == keyEnter)
		}
		var cmd tea.Cmd
		m.pluginPromptInput, cmd = m.pluginPromptInput.Update(msg)
		return true, cmd
	case dialogAccountPicker:
		switch key {
		case "up", "k":
			m.moveAccountCursor(-1)
		case keyDown, "j":
			m.moveAccountCursor(1)
		case keyEnter, "esc":
			return true, m.answerDialog(d, key == keyEnter)
		}
		return true, nil
	default:
		switch key {
		case "y", "Y":
			return true, m.answerDialog(d, true)
		case "n", "N", "esc":
			return true, m.answerDialog(d, false)
		}
		return true, nil
	}
}

// handlePopupKey handles the contact, spelling and emoji suggestion popups.
// Each popup only reacts while the field it belongs to has focus.
func (m *Composer) handlePopupKey(msg tea.KeyPressMsg) bool {
	sk := config.Keybinds.Composer
	if m.focusIndex == focusTo && m.showSuggestions && len(m.suggestions) > 0 {
		switch msg.String() {
		case "up", "ctrl+p":
			if m.selectedSuggestion > 0 {
				m.selectedSuggestion--
			}
			return true
		case keyDown, "ctrl+n":
			if m.selectedSuggestion < len(m.suggestions)-1 {
				m.selectedSuggestion++
			}
			return true
		case "tab", keyEnter:
			m.acceptContactSuggestion(m.selectedSuggestion)
			return true
		case "esc":
			m.showSuggestions = false
			m.suggestions = nil
			return true
		}
		// The prev-field key closes the suggestions and then moves focus.
		if msg.String() == sk.PrevField {
			m.showSuggestions = false
			m.suggestions = nil
		}
	}

	if m.focusIndex == focusBody && m.spellShow && len(m.spellSuggestions) > 0 {
		switch msg.String() {
		case sk.SpellPrev:
			if m.spellSelected > 0 {
				m.spellSelected--
			}
			return true
		case sk.SpellNext:
			if m.spellSelected < len(m.spellSuggestions)-1 {
				m.spellSelected++
			}
			return true
		case sk.SpellAccept:
			m.acceptSpellSuggestion()
			return true
		case sk.SpellDismiss, "esc":
			m.spellShow = false
			m.spellSuggestions = nil
			return true
		}
	}

	if m.focusIndex == focusBody && m.emojiShow && len(m.emojiSuggestions) > 0 {
		switch msg.String() {
		case sk.SpellPrev:
			if m.emojiSelected > 0 {
				m.emojiSelected--
			}
			return true
		case sk.SpellNext:
			if m.emojiSelected < len(m.emojiSuggestions)-1 {
				m.emojiSelected++
			}
			return true
		case sk.SpellAccept, "tab":
			m.acceptEmojiSuggestion()
			return true
		case sk.SpellDismiss, "esc":
			m.emojiShow = false
			m.emojiSuggestions = nil
			return true
		}
	}
	return false
}

// handleFormKey handles navigation and activation keys of the form itself.
func (m *Composer) handleFormKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	kb := config.Keybinds
	if n := m.attachmentCount(); m.focusIndex == focusAttachment && n > 0 {
		switch msg.String() {
		case "up", kb.Global.NavUp:
			m.attachmentCursor = (m.attachmentCursor - 1 + n) % n
			return true, nil
		case keyDown, kb.Global.NavDown:
			m.attachmentCursor = (m.attachmentCursor + 1) % n
			return true, nil
		}
	}

	switch msg.String() {
	case kb.Global.Quit:
		if IsTypeableKey(msg.String()) {
			break
		}
		return true, tea.Quit
	case kb.Composer.ExternalEditor:
		return true, func() tea.Msg { return OpenEditorMsg{} }
	case kb.Global.Cancel:
		m.confirmingExit = true
		return true, nil
	case kb.Composer.NextField, kb.Composer.PrevField:
		return true, m.cycleFieldFocus(msg.String() == kb.Composer.PrevField)
	case kb.Composer.Delete:
		if m.focusIndex == focusAttachment && m.attachmentCount() > 0 {
			m.removeSelectedAttachment()
			return true, nil
		}
	case keyEnter, keySpaceBar:
		return m.activateFocused(msg.String() == keyEnter)
	}
	return false, nil
}

// cycleFieldFocus moves focus to the next (or previous) field, validating the
// address field being left.
func (m *Composer) cycleFieldFocus(backwards bool) tea.Cmd {
	previousFocus := m.focusIndex
	focusList := m.orderedFocusIndices()
	if backwards {
		m.retreatFocus(focusList)
	} else {
		m.advanceFocus(focusList)
	}

	if previousFocus == focusFrom {
		m.validateFromField()
	} else if previousFocus != m.focusIndex {
		m.validateEmailField(previousFocus)
	}

	cmd := m.setFocusTo(m.focusIndex)
	if m.focusIndex == focusBody {
		m.updateSpellSuggestions()
		m.updateEmojiSuggestions()
	}
	return cmd
}

// activateFocused handles enter/space on the focused element. It reports
// false when the key should reach the focused input instead (e.g. a space
// typed into a text field).
func (m *Composer) activateFocused(isEnter bool) (bool, tea.Cmd) {
	switch m.focusIndex {
	case focusFrom:
		if isEnter && len(m.accounts) > 1 {
			m.openAccountPicker()
			return true, nil
		}
		// A space belongs to the editable From field of catch-all accounts.
		return isEnter || !m.isCatchAllAccount(), nil
	case focusAttachment:
		if isEnter {
			return true, func() tea.Msg { return GoToFilePickerMsg{} }
		}
	case focusEncryptSMIME, focusSignSMIME, focusSignPGP, focusEncryptPGP:
		m.toggleCrypto(m.focusIndex)
		return true, nil
	case focusSend:
		if isEnter {
			return true, m.sendCmd()
		}
	}
	return false, nil
}

// openAccountPicker opens the account picker on the selected account. It
// does nothing with a single account.
func (m *Composer) openAccountPicker() {
	if len(m.accounts) <= 1 {
		return
	}
	m.accountPickerCursor = m.selectedAccountIdx
	m.showAccountPicker = true
}

// toggleCrypto flips one of the S/MIME / PGP toggles. Turning PGP encryption
// on first asks to fetch any recipient keys that are missing.
func (m *Composer) toggleCrypto(focus int) {
	switch focus {
	case focusEncryptSMIME:
		m.encryptSMIME = !m.encryptSMIME
	case focusSignSMIME:
		m.signSMIME = !m.signSMIME
	case focusSignPGP:
		m.signPGP = !m.signPGP
	case focusEncryptPGP:
		if !m.encryptPGP {
			if missing := m.missingRecipientKeys(); len(missing) > 0 {
				m.wkdConfirmRecipients = missing
				return
			}
		}
		m.encryptPGP = !m.encryptPGP
	}
}

// sendCmd validates the form and returns the command that sends it.
func (m *Composer) sendCmd() tea.Cmd {
	if !m.canSendEmail() {
		msg := t("composer.invalid_email_fields")
		return func() tea.Msg { return NotifyMsg{Message: msg} }
	}
	if !m.hasAnyRecipient() {
		msg := t("composer.recipient_required")
		return func() tea.Msg { return NotifyMsg{Message: msg} }
	}
	if m.hasFailedForwardedAttachment() {
		msg := t("composer.attachment_failed_remove")
		return func() tea.Msg { return NotifyMsg{Message: msg} }
	}
	acc := m.getSelectedAccount()
	accountID := ""
	if acc != nil {
		accountID = acc.ID
	}
	fromOverride := ""
	if m.isCatchAllAccount() {
		fromOverride = m.fromInput.Value()
	}
	// Like S/MIME signing, PGP signing only applies when the account has a key.
	signPGP := m.signPGP && pgp.HasPGPSetup(acc)
	return func() tea.Msg {
		return SendEmailMsg{
			To:              m.toInput.Value(),
			Cc:              m.ccInput.Value(),
			Bcc:             m.bccInput.Value(),
			Subject:         m.subjectInput.Value(),
			Body:            m.bodyInput.Value(),
			AttachmentPaths: m.attachmentPaths,
			AccountID:       accountID,
			FromOverride:    fromOverride,
			QuotedText:      m.quotedText,
			Forwarded:       m.forwarded,
			InReplyTo:       m.inReplyTo,
			References:      m.references,
			Signature:       m.signatureInput.Value(),
			SignSMIME:       m.signSMIMEEnabled(),
			EncryptSMIME:    m.encryptSMIME,
			SignPGP:         signPGP,
			EncryptPGP:      m.encryptPGP,
		}
	}
}

// acceptContactSuggestion replaces the address being typed in To with the
// suggestion at index i.
func (m *Composer) acceptContactSuggestion(i int) {
	if i < 0 || i >= len(m.suggestions) {
		return
	}
	selected := m.suggestions[i]

	var newEmail string
	switch {
	case len(selected.Addresses) > 0:
		// Mailing list: emit just the addresses to maintain valid email formatting
		newEmail = strings.Join(selected.Addresses, ", ")
	case selected.Name != "" && selected.Name != selected.Email:
		newEmail = address.Quote(fmt.Sprintf("%s <%s>", selected.Name, selected.Email))
	default:
		newEmail = selected.Email
	}

	parts := strings.Split(m.toInput.Value(), ",")
	if len(parts) == 1 {
		parts[0] = newEmail
	} else {
		parts[len(parts)-1] = " " + newEmail
	}

	finalValue := strings.Join(parts, ",")
	if !strings.HasSuffix(finalValue, ", ") {
		finalValue += ", "
	}

	m.toInput.SetValue(finalValue)
	m.toInput.SetCursor(len(finalValue))
	m.toError = ""
	m.lastToValue = m.toInput.Value()
	m.showSuggestions = false
	m.suggestions = nil
}

// selectAccount switches the sending account and reloads its defaults.
func (m *Composer) selectAccount(i int) {
	if i < 0 || i >= len(m.accounts) || i == m.selectedAccountIdx {
		return
	}
	m.selectedAccountIdx = i
	m.updateSignature()
	m.updatePGPDefaults()
	m.updateSMIMEDefaults()
}

// View renders the composer. Whenever the size is known it fits exactly
// inside the last tea.WindowSizeMsg, so it can also be embedded as a pane.
func (m *Composer) View() tea.View {
	v := tea.NewView(m.render())
	if config.MouseEnabled != nil && *config.MouseEnabled {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

// render draws the composer and records its hit map: the form, with the
// open dialog over it.
func (m *Composer) render() string {
	d := m.openDialog()
	m.dialogDrawn = d
	if d == noDialog {
		return m.renderForm()
	}
	return m.renderDialog(d)
}

// tipText is the contextual tip for the focused element, in the user's
// language. The recipient fields and Send share their wording with the
// placeholders and the send prompt.
func (m *Composer) tipText() string {
	switch m.focusIndex {
	case focusFrom:
		return t("composer.tip_from")
	case focusTo:
		return t("composer.to_placeholder")
	case focusCc:
		return t("composer.cc_placeholder")
	case focusBcc:
		return t("composer.bcc_placeholder")
	case focusSubject:
		return t("composer.tip_subject")
	case focusBody:
		if m.spellShow && len(m.spellSuggestions) > 0 {
			sk := config.Keybinds.Composer
			return tpl("composer.tip_spelling", map[string]any{
				"accept": sk.SpellAccept, "next": sk.SpellNext, "prev": sk.SpellPrev, "dismiss": sk.SpellDismiss,
			})
		}
		return t("composer.tip_body")
	case focusSignature:
		return t("composer.tip_signature")
	case focusAttachment:
		return tpl("composer.tip_attachments", map[string]any{"remove": config.Keybinds.Composer.Delete})
	case focusEncryptSMIME:
		return t("composer.tip_encrypt_smime")
	case focusSignSMIME:
		return t("composer.tip_sign_smime")
	case focusSignPGP:
		return t("composer.tip_sign_pgp")
	case focusEncryptPGP:
		return t("composer.tip_encrypt_pgp")
	case focusSend:
		return t("composer.send_confirm")
	}
	return ""
}

// SetAccounts sets the available accounts for sending.
func (m *Composer) SetAccounts(accounts []config.Account) {
	m.accounts = accounts
	if m.selectedAccountIdx >= len(accounts) {
		m.selectedAccountIdx = 0
	}
	m.updateSignature()
}

// SetSelectedAccount sets the selected account by ID.
func (m *Composer) SetSelectedAccount(accountID string) {
	for i, acc := range m.accounts {
		if acc.ID == accountID {
			m.selectedAccountIdx = i
			m.updateSignature()
			return
		}
	}
}

// GetSelectedAccountID returns the ID of the currently selected account.
func (m *Composer) GetSelectedAccountID() string {
	if len(m.accounts) > 0 && m.selectedAccountIdx < len(m.accounts) {
		return m.accounts[m.selectedAccountIdx].ID
	}
	return ""
}

// GetDraftID returns the draft ID for this composer.
func (m *Composer) GetDraftID() string {
	return m.draftID
}

// SetDraftID sets the draft ID (for loading existing drafts).
func (m *Composer) SetDraftID(id string) {
	m.draftID = id
}

// GetTo returns the current To field value.
func (m *Composer) GetTo() string {
	return m.toInput.Value()
}

// SetTo updates the To field with new content.
func (m *Composer) SetTo(to string) {
	m.toInput.SetValue(to)
}

// GetCc returns the current Cc field value.
func (m *Composer) GetCc() string {
	return m.ccInput.Value()
}

// SetCc updates the Cc field with new content.
func (m *Composer) SetCc(cc string) {
	m.ccInput.SetValue(cc)
}

// GetBcc returns the current Bcc field value.
func (m *Composer) GetBcc() string {
	return m.bccInput.Value()
}

// SetBcc updates the Bcc field with new content.
func (m *Composer) SetBcc(bcc string) {
	m.bccInput.SetValue(bcc)
}

// ToggleCcBcc toggles the visibility of CC/BCC fields.
func (m *Composer) ToggleCcBcc() {
	m.toggleCcBcc()
}

func (m *Composer) toggleCcBcc() tea.Cmd {
	m.showCcBcc = !m.showCcBcc
	return m.leaveHiddenCcBcc()
}

// SetShowCcBcc sets the visibility of CC/BCC fields.
func (m *Composer) SetShowCcBcc(show bool) {
	m.showCcBcc = show
	m.leaveHiddenCcBcc()
}

// leaveHiddenCcBcc moves focus off Cc/Bcc once those rows are hidden, so
// typing never goes into an invisible field.
func (m *Composer) leaveHiddenCcBcc() tea.Cmd {
	if m.ccBccVisible() || (m.focusIndex != focusCc && m.focusIndex != focusBcc) {
		return nil
	}
	return m.setFocusTo(focusSubject)
}

// GetShowCcBcc returns whether CC/BCC fields are visible.
func (m *Composer) GetShowCcBcc() bool {
	return m.showCcBcc
}

// GetSubject returns the current Subject field value.
func (m *Composer) GetSubject() string {
	return m.subjectInput.Value()
}

// SetSubject updates the Subject field with new content.
func (m *Composer) SetSubject(subject string) {
	m.subjectInput.SetValue(subject)
}

// GetBody returns the current Body field value.
func (m *Composer) GetBody() string {
	return m.bodyInput.Value()
}

// SetBody updates the Body field with new content.
func (m *Composer) SetBody(body string) {
	m.bodyInput.SetValue(lineBreaks(body))
	m.invalidateBodyView()
	// Open spelling/emoji popups hold offsets into the previous text.
	m.closeBodyPopups()
}

// GetAttachmentPaths returns the current attachment paths.
func (m *Composer) GetAttachmentPaths() []string {
	return m.attachmentPaths
}

// GetSignature returns the current signature value.
func (m *Composer) GetSignature() string {
	return m.signatureInput.Value()
}

// SetReplyContext sets the reply context for the draft.
func (m *Composer) SetReplyContext(inReplyTo string, references []string) {
	m.inReplyTo = inReplyTo
	m.references = references
}

// SetQuotedText sets the hidden quoted text that will be appended when sending.
func (m *Composer) SetQuotedText(text string) {
	m.quotedText = text
}

// SetEncryption sets whether the email is encrypted. The app does so for a
// reply to an encrypted email and for a forward of one.
func (m *Composer) SetEncryption(encryptSMIME, encryptPGP bool) {
	m.encryptSMIME, m.encryptPGP = encryptSMIME, encryptPGP
}

// SetForwarded attaches the original message of a forward. Its body is sent
// as-is below the user's text and its files join the attachment list.
func (m *Composer) SetForwarded(f *config.ForwardedMessage) {
	m.forwarded = f
	m.clampAttachmentCursor()
}

// GetForwarded returns the forwarded original message, if any.
func (m *Composer) GetForwarded() *config.ForwardedMessage {
	return m.forwarded
}

// hasFailedForwardedAttachment reports whether a forwarded attachment did
// not load or loaded empty, which blocks sending until it is removed.
func (m *Composer) hasFailedForwardedAttachment() bool {
	return slices.ContainsFunc(m.forwardedAttachments(), forwardedAttachmentFailed)
}

// GetQuotedText returns the hidden quoted text.
func (m *Composer) GetQuotedText() string {
	return m.quotedText
}

// GetInReplyTo returns the In-Reply-To header value.
func (m *Composer) GetInReplyTo() string {
	return m.inReplyTo
}

// GetReferences returns the References header values.
func (m *Composer) GetReferences() []string {
	return m.references
}

// SetPluginStatus sets a persistent status string from plugins, shown in the help bar.
func (m *Composer) SetPluginStatus(status string) {
	m.pluginStatus = status
}

// SetPluginKeyBindings sets the plugin-registered key bindings for display in the help bar.
func (m *Composer) SetPluginKeyBindings(bindings []PluginKeyBinding) {
	m.pluginKeyBindings = bindings
}

// ShowPluginPrompt opens the plugin prompt dialog, asking placeholder. The
// question is shown above the input, which starts empty.
func (m *Composer) ShowPluginPrompt(placeholder string) {
	m.pluginPromptPlaceholder = placeholder
	m.pluginPromptInput = textinput.New()
	m.pluginPromptInput.SetStyles(composerInputStyles())
	m.pluginPromptInput.Prompt = "> "
	m.pluginPromptInput.SetWidth(40) // refitted to the window when rendered
	m.pluginPromptInput.Focus()
	m.showPluginPrompt = true
}

// HidePluginPrompt deactivates the plugin prompt overlay.
func (m *Composer) HidePluginPrompt() {
	m.showPluginPrompt = false
}

// HasContent reports whether the composer holds anything worth persisting.
// It is used to avoid saving empty drafts when the user quits the composer.
func (m *Composer) HasContent() bool {
	return m.hasAnyRecipient() ||
		strings.TrimSpace(m.subjectInput.Value()) != "" ||
		strings.TrimSpace(m.bodyInput.Value()) != "" ||
		m.attachmentCount() > 0
}

// Unsaved reports whether the email has changed since it was opened or last
// saved, and still holds something.
func (m *Composer) Unsaved() bool {
	now, saved := m.ToDraft(), m.saved
	// Moving through the recipient fields tidies them up.
	for _, list := range []*string{&now.To, &now.Cc, &now.Bcc, &saved.To, &saved.Cc, &saved.Bcc} {
		*list, _ = normalizeEmailList(*list)
	}
	return m.HasContent() && !reflect.DeepEqual(now, saved)
}

// MarkSaved records that the email was saved as draft.
func (m *Composer) MarkSaved(draft config.Draft) {
	m.saved = draft
}

// ToDraft converts the composer state to a Draft for saving.
func (m *Composer) ToDraft() config.Draft {
	signature := m.signatureInput.Value()
	return config.Draft{
		ID:              m.draftID,
		To:              m.toInput.Value(),
		Cc:              m.ccInput.Value(),
		Bcc:             m.bccInput.Value(),
		Subject:         m.subjectInput.Value(),
		Body:            m.bodyInput.Value(),
		Signature:       &signature,
		AttachmentPaths: m.attachmentPaths,
		AccountID:       m.GetSelectedAccountID(),
		FromOverride:    m.fromInput.Value(),
		InReplyTo:       m.inReplyTo,
		References:      m.references,
		QuotedText:      m.quotedText,
		Forwarded:       m.forwarded,
		SignSMIME:       m.signSMIME,
		EncryptSMIME:    m.encryptSMIME,
		SignPGP:         m.signPGP,
		EncryptPGP:      m.encryptPGP,
	}
}

// NewComposerFromDraft creates a composer from an existing draft.
func NewComposerFromDraft(draft config.Draft, accounts []config.Account, hideTips bool) *Composer {
	m := NewComposerWithAccounts(accounts, draft.AccountID, draft.To, draft.Subject, draft.Body, hideTips)
	m.ccInput.SetValue(draft.Cc)
	m.bccInput.SetValue(draft.Bcc)
	m.draftID = draft.ID
	if draft.Signature != nil {
		m.signatureInput.SetValue(*draft.Signature)
	}
	m.attachmentPaths = draft.AttachmentPaths
	m.attachmentNames = make(map[string]string, len(m.attachmentPaths))
	for _, path := range m.attachmentPaths {
		m.attachmentNames[path] = formatAttachmentName(path)
	}
	m.clampAttachmentCursor()
	if m.isCatchAllAccount() && draft.FromOverride != "" {
		m.fromInput.SetValue(draft.FromOverride)
	}
	m.inReplyTo = draft.InReplyTo
	m.references = draft.References
	m.quotedText = draft.QuotedText
	m.forwarded = draft.Forwarded
	m.signSMIME = draft.SignSMIME
	m.encryptSMIME = draft.EncryptSMIME
	m.signPGP = draft.SignPGP
	m.encryptPGP = draft.EncryptPGP
	return m
}
