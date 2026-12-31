package tui

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	calendar "github.com/floatpane/go-icalendar"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/cells"
	"github.com/floatpane/matcha/view"
)

// imageRequestID numbers image loads, so a view only takes the result of the
// load it asked for last.
var imageRequestID atomic.Uint64

type remoteImagesLoadedMsg struct {
	requestID uint64
	body      *view.RenderedBody
	err       error
	// userRequested is set for loads the user asked for (as opposed to
	// re-renders after a resize and loads that start by themselves, see
	// autoLoadRemoteImagesCmd), whose outcome is reported.
	userRequested bool
}

// inlineImagesDrawnMsg brings the body with its embedded images (see
// EmailView.drawInlineImagesCmd).
type inlineImagesDrawnMsg struct {
	requestID uint64
	body      *view.RenderedBody
}

// IsImagesResult reports whether msg is the result of an image load. A view
// takes only the result of the load it started last, so the app can hand it to
// the views it keeps off screen as well (one behind a file picker): one that
// missed it would wait for it forever.
func IsImagesResult(msg tea.Msg) bool {
	switch msg.(type) {
	case remoteImagesLoadedMsg, inlineImagesDrawnMsg:
		return true
	}
	return false
}

// LoadRemoteImagesMsg asks the email on screen (full screen or in the split
// preview) to load its remote images.
type LoadRemoteImagesMsg struct{}

// ImageProtocolChangedMsg tells the email on screen that the terminal's
// image support may have changed (inside tmux, another terminal may have
// attached), so that it draws its images again if needed.
type ImageProtocolChangedMsg struct{}

// BodyTransformer, if set, post-processes the rendered email body before it is
// placed in the viewport. main.go wires this up to the plugin manager so that
// plugins registered on the "email_body_render" hook can rewrite, recolor, or
// remove parts of the displayed body.
var BodyTransformer func(body string, email fetcher.Email) string

func applyBodyTransform(body string, email fetcher.Email) string {
	if BodyTransformer == nil {
		return body
	}
	return BodyTransformer(body, email)
}

type EmailView struct {
	viewport            viewport.Model
	width               int
	height              int
	email               fetcher.Email
	emailIndex          int
	attachmentCursor    int
	focusOnAttachments  bool
	accountID           string
	mailbox             MailboxKind
	folder              string // the folder the email is in; UIDs are only unique per folder
	disableImages       bool
	showImages          bool
	showRemoteImages    bool
	remoteImagesLoading bool
	remoteLoadID        uint64
	remoteBody          *view.RenderedBody
	remoteFailed        []string // remote image URLs the last load could not show
	remoteImageCount    int      // remote images the body refers to
	// inlineBody is the body as the load numbered inlineLoadID last drew it
	// with its embedded images; inlineLoading is set while one runs, and
	// inlineMissing while the body on screen has images that inlineBody lacks
	// in their size.
	inlineBody          *view.RenderedBody
	inlineLoadID        uint64
	inlineLoading       bool
	inlineMissing       bool
	links               []string // the body's web links (see bodyLinks)
	renderedProtocol    view.ImageProtocol
	resizedWhileLoading bool // the loading images were sized for an old viewport
	isSMIME             bool
	smimeTrusted        bool
	isEncrypted         bool
	isPGP               bool
	pgpTrusted          bool
	isPGPEncrypted      bool
	imagePlacements     []view.ImagePlacement
	pluginStatus        string
	pluginKeyBindings   []PluginKeyBinding
	hasCalendarInvite   bool
	calendarEvent       *calendar.Event
	originalICSData     []byte
	calendarFiles       []fetcher.Attachment // the .ics files, which email.Attachments leaves out
	isPreviewMode       bool
	columnOffset        int // screen column of the view's left edge (split panes)
	rowOffset           int // screen row of the view's top edge (split panes)
	isPatch             bool
	patchInfo           *view.PatchInfo
	// readOnly disables message actions (reply, delete, …); used when the
	// email is shown next to a reply in progress.
	readOnly bool
	// scroll is the body's scrollbar: its hover and drag state. Its numbers
	// come from the viewport before every use (see syncScrollbar).
	scroll Scrollbar
	// pointer is where the mouse pointer is, in the view's own cells, and
	// hover what it highlights there: an attachment row or a footer hint.
	// The pointer is forgotten when the view moves or changes size under
	// it (see setSize).
	pointer pointerPos
	hover   emailTarget
	// clicks recognizes double clicks on attachments.
	clicks clickTracker
	// chromeCache keeps the layout of everything around the body.
	chromeCache emailChromeCache
	// frame is how the host frames the view in its panel, if it does.
	frame emailFrame
	// dateLayout is the layout the header writes the date in, from the
	// user's settings (see SetDateFormat); emailDateLayout when empty.
	dateLayout string
	// autoLoadRemoteImages is whether the remote images load without the
	// user asking, from the user's settings (see SetAutoLoadRemoteImages).
	autoLoadRemoteImages bool
	// imagesSupported is whether the terminal shows images, as checked when
	// the view was laid out for its size and when the app said that may
	// have changed (ImageProtocolChangedMsg). The footer offers the image
	// keys by it: checking on every pointer move would be slow, since
	// inside tmux it runs tmux.
	imagesSupported bool
	// pluginBindingsSet counts the updates of pluginKeyBindings, which the
	// footer's layout is keyed on (see emailHintKey).
	pluginBindingsSet int
}

// NewEmailView creates the view of an email at the given size.
func NewEmailView(email fetcher.Email, emailIndex, width, height int, mailbox MailboxKind, disableImages bool) *EmailView {
	m := newEmailView(email, emailIndex, mailbox, disableImages)
	m.setSize(width, height)
	return m
}

// newEmailView creates the view of an email, not laid out yet: the
// constructors finish setting it up before its first layout.
func newEmailView(email fetcher.Email, emailIndex int, mailbox MailboxKind, disableImages bool) *EmailView {
	isSMIME := false
	smimeTrusted := false
	isEncrypted := false
	isPGP := false
	pgpTrusted := false
	isPGPEncrypted := false
	var filteredAtts, calendarFiles []fetcher.Attachment
	var calendarEvent *calendar.Event
	var originalICSData []byte

	for _, att := range email.Attachments {
		if att.Filename == "smime-status.internal" { //nolint:gocritic
			isSMIME = att.IsSMIMESignature || att.IsSMIMEEncrypted
			smimeTrusted = att.SMIMEVerified
			isEncrypted = att.IsSMIMEEncrypted
		} else if att.IsSMIMESignature || att.Filename == "smime.p7s" || att.Filename == "smime.p7m" || strings.HasPrefix(att.MIMEType, "application/pkcs7") {
			// Extract S/MIME status from detached signature attachments
			if att.IsSMIMESignature && !isSMIME {
				isSMIME = true
				smimeTrusted = att.SMIMEVerified
			}
			// Skip UI rendering
		} else if att.Filename == "pgp-status.internal" {
			isPGP = att.IsPGPSignature || att.IsPGPEncrypted
			pgpTrusted = att.PGPVerified
			isPGPEncrypted = att.IsPGPEncrypted
		} else if att.IsPGPSignature || att.Filename == "signature.asc" || att.MIMEType == "application/pgp-signature" || att.MIMEType == "application/pgp-encrypted" {
			// Extract PGP status from detached signature attachments
			if att.IsPGPSignature && !isPGP {
				isPGP = true
				pgpTrusted = att.PGPVerified
			}
			// Skip UI rendering
		} else if att.IsCalendarInvite {
			// Parse calendar invite if not already parsed
			if len(att.Data) > 0 && calendarEvent == nil {
				if event, err := calendar.ParseICS(att.Data); err == nil {
					calendarEvent = event
					originalICSData = att.Data
				}
			}
			// Don't show .ics in regular attachment list
			calendarFiles = append(calendarFiles, att)
		} else {
			filteredAtts = append(filteredAtts, att)
		}
	}
	email.Attachments = filteredAtts

	// Detect git patches and render with diff syntax highlighting.
	patchInfo := view.DetectPatch(email.Body, email.BodyMIMEType, email.Subject, email.From)

	m := &EmailView{
		viewport:          viewport.New(),
		email:             email,
		emailIndex:        emailIndex,
		accountID:         email.AccountID,
		mailbox:           mailbox,
		disableImages:     disableImages,
		showImages:        !disableImages,
		isSMIME:           isSMIME,
		smimeTrusted:      smimeTrusted,
		isEncrypted:       isEncrypted,
		isPGP:             isPGP,
		pgpTrusted:        pgpTrusted,
		isPGPEncrypted:    isPGPEncrypted,
		hasCalendarInvite: calendarEvent != nil,
		calendarEvent:     calendarEvent,
		originalICSData:   originalICSData,
		calendarFiles:     calendarFiles,
		isPatch:           patchInfo != nil,
		patchInfo:         patchInfo,
		inlineBody:        &view.RenderedBody{},
	}
	return m
}

// NewEmailViewPreview creates EmailView in preview mode with column and row
// offsets for out-of-band image rendering. rowOffset is non-zero in vertical
// split layouts where the preview sits below the inbox pane. Preview mode
// changes the footer, so it is set before the first layout.
func NewEmailViewPreview(email fetcher.Email, width, height, colOffset, rowOffset int, disableImages bool) *EmailView {
	return newFramedPreview(email, paneRect{x: colOffset, y: rowOffset, w: width, h: height}, emailFrame{}, disableImages)
}

// newFramedPreview creates the preview drawn at r on the screen, framed by
// its host's panel as f says. The frame changes the layout, so it is set
// before the first one: laying out (and rendering the body) twice would
// slow down opening the preview.
func newFramedPreview(email fetcher.Email, r paneRect, f emailFrame, disableImages bool) *EmailView {
	ev := newEmailView(email, 0, MailboxInbox, disableImages)
	ev.isPreviewMode = true
	ev.columnOffset = r.x
	ev.rowOffset = r.y
	ev.setFrame(f)
	ev.setSize(r.w, r.h)
	return ev
}

// SetRowOffset sets the screen row of the view's top edge. Parents that place
// the view inside a pane call this after layout so images line up. A view
// that moved forgets the pointer (see setSize).
func (m *EmailView) SetRowOffset(offset int) {
	if offset != m.rowOffset {
		m.pointer.clear()
	}
	m.rowOffset = offset
}

// SetColumnOffset sets the screen column of the view's left edge. A view
// that moved forgets the pointer (see setSize).
func (m *EmailView) SetColumnOffset(offset int) {
	if offset != m.columnOffset {
		m.pointer.clear()
	}
	m.columnOffset = offset
}

// SetFolder sets the folder the email is in, which the delete and archive
// actions carry.
func (m *EmailView) SetFolder(folder string) {
	m.folder = folder
}

// GetFolder returns the folder the email is in.
func (m *EmailView) GetFolder() string {
	return m.folder
}

// SetDateFormat sets the Go time layout the header writes the date in, the
// one the user picked for the inbox; empty restores the reader's own.
func (m *EmailView) SetDateFormat(layout string) {
	m.dateLayout = layout
}

// SetAutoLoadRemoteImages sets whether the email loads its remote images by
// itself when it opens (see Init), when the user shows its hidden images and
// when the terminal starts showing images: the user's choice to always load
// them. An encrypted email still waits for the user (see
// autoLoadRemoteImagesCmd).
func (m *EmailView) SetAutoLoadRemoteImages(v bool) {
	m.autoLoadRemoteImages = v
}

// SetSize resizes the view and re-lays out its body.
func (m *EmailView) SetSize(width, height int) {
	m.setSize(width, height)
}

// Init starts drawing the email's embedded images, and loading its remote
// images when the user chose to load them without asking (see
// SetAutoLoadRemoteImages).
func (m *EmailView) Init() tea.Cmd {
	return tea.Batch(m.drawInlineImagesCmd(), m.autoLoadRemoteImagesCmd())
}

// drawInlineImagesCmd renders the body with its embedded images in the
// background if some are missing on screen: a photo takes a good part of a
// second. One render runs at a time, so a resize does not start one for each
// of its steps: the next starts when its result comes in (see Update).
func (m *EmailView) drawInlineImagesCmd() tea.Cmd {
	if !m.inlineMissing || m.inlineLoading {
		return nil
	}
	m.inlineLoading = true
	m.inlineLoadID = imageRequestID.Add(1)
	body, mimeType, inline := m.email.Body, m.email.BodyMIMEType, inlineImagesFromAttachments(m.email.Attachments)
	id, bounds := m.inlineLoadID, m.imageBounds()
	return func() tea.Msg {
		rendered, err := view.RenderBody(body, mimeType, inline, H1Style, H2Style, BodyStyle, view.RenderOptions{Bounds: bounds})
		if err != nil {
			return nil // unreachable: the body on screen came from the same HTML
		}
		return inlineImagesDrawnMsg{requestID: id, body: rendered}
	}
}

// TakesText implements TextTaker.
func (m *EmailView) TakesText() bool { return false }

// handleComposeAction checks if the key matches reply, reply-all, or forward
// and returns the corresponding message. Returns false if no match.
func (m *EmailView) handleComposeAction(key string) (tea.Msg, bool) {
	kb := config.Keybinds
	switch key {
	case kb.Email.Reply:
		return ReplyToEmailMsg{Email: m.email, EncryptSMIME: m.isEncrypted, EncryptPGP: m.isPGPEncrypted}, true
	case kb.Email.ReplyAll:
		return ReplyAllEmailMsg{Email: m.email, EncryptSMIME: m.isEncrypted, EncryptPGP: m.isPGPEncrypted}, true
	case kb.Email.Forward:
		email := m.email
		email.Attachments = slices.Concat(email.Attachments, m.calendarFiles)
		return ForwardEmailMsg{Email: email, AccountID: m.accountID, Mailbox: m.mailbox, Folder: m.folder, EncryptSMIME: m.isEncrypted, EncryptPGP: m.isPGPEncrypted}, true
	}
	return nil, false
}

// Update handles msg, and draws the embedded images that are missing after it.
func (m *EmailView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	return model, tea.Batch(cmd, m.drawInlineImagesCmd())
}

func (m *EmailView) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if handled, handledCmd := m.handleKeyPress(msg); handled {
			model, c := handledCmd()
			m.syncLayout()
			return model, c
		}
	case tea.WindowSizeMsg:
		if msg.Width == m.width && msg.Height == m.height {
			return m, nil
		}
		m.setSize(msg.Width, msg.Height)
		if m.remoteImagesLoading {
			m.resizedWhileLoading = true
		} else if m.showRemoteImages {
			// Remote images were sized for the old viewport; reload them
			// (served from cache) so they fit the new one.
			return m, m.loadRemoteImagesCmd(false)
		}
		return m, nil
	case tea.MouseClickMsg:
		return m, m.handleMouseClick(msg)
	case tea.MouseMotionMsg:
		m.handleMouseMotion(msg)
		return m, nil
	case tea.MouseReleaseMsg:
		m.scroll.Release()
		return m, nil
	case LoadRemoteImagesMsg:
		return m, m.requestRemoteImages()
	case ImageProtocolChangedMsg:
		m.imagesSupported = view.ImageProtocolSupported()
		// A terminal that shows images now loads the remote ones too, if
		// the user chose that.
		return m, tea.Batch(m.redrawForImageProtocol(), m.autoLoadRemoteImagesCmd())
	case remoteImagesLoadedMsg:
		return m, m.remoteImagesLoaded(msg)
	case inlineImagesDrawnMsg:
		if msg.requestID == m.inlineLoadID {
			m.inlineLoading, m.inlineBody = false, msg.body
			m.regenerateBody()
			m.syncLayout()
		}
		return m, nil
	}

	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// handleKeyPress processes a key press in the email view. It returns a non-nil
// cmd function when the key was handled and the caller should return its
// result immediately.
func (m *EmailView) handleKeyPress(msg tea.KeyPressMsg) (bool, func() (tea.Model, tea.Cmd)) {
	kb := config.Keybinds
	if msg.String() == kb.Global.Cancel {
		if m.focusOnAttachments {
			m.focusOnAttachments = false
			return true, func() (tea.Model, tea.Cmd) { return m, nil }
		}
		return true, func() (tea.Model, tea.Cmd) {
			return m, func() tea.Msg { return BackToMailboxMsg{Mailbox: m.mailbox} }
		}
	}

	if m.focusOnAttachments {
		return m.handleAttachmentFocusKey(msg)
	}
	return m.handleEmailBodyKey(msg)
}

// handleAttachmentFocusKey handles key presses when the attachment list has
// focus.
func (m *EmailView) handleAttachmentFocusKey(msg tea.KeyPressMsg) (bool, func() (tea.Model, tea.Cmd)) {
	kb := config.Keybinds
	switch msg.String() {
	case "up", kb.Global.NavUp:
		if len(m.email.Attachments) > 0 {
			m.attachmentCursor = (m.attachmentCursor - 1 + len(m.email.Attachments)) % len(m.email.Attachments)
		}
		return true, func() (tea.Model, tea.Cmd) { return m, nil }
	case keyDown, kb.Global.NavDown:
		if len(m.email.Attachments) > 0 {
			m.attachmentCursor = (m.attachmentCursor + 1) % len(m.email.Attachments)
		}
		return true, func() (tea.Model, tea.Cmd) { return m, nil }
	case keyEnter:
		if cmd := m.downloadAttachmentCmd(); cmd != nil {
			return true, func() (tea.Model, tea.Cmd) { return m, cmd }
		}
	case kb.Email.FocusAttachments:
		m.focusOnAttachments = false
		return true, func() (tea.Model, tea.Cmd) { return m, nil }
	}
	return false, nil
}

// downloadAttachmentCmd returns the command that downloads the attachment
// under the cursor, or nil when there is none.
func (m *EmailView) downloadAttachmentCmd() tea.Cmd {
	if m.attachmentCursor < 0 || m.attachmentCursor >= len(m.email.Attachments) {
		return nil
	}
	selected := m.email.Attachments[m.attachmentCursor]
	msg := DownloadAttachmentMsg{
		Index:     m.emailIndex,
		UID:       m.email.UID,
		Filename:  selected.Filename,
		PartID:    selected.PartID,
		Data:      selected.Data,
		AccountID: m.accountID,
		Mailbox:   m.mailbox,
		Encoding:  selected.Encoding,
		Folder:    m.folder,
	}
	return func() tea.Msg { return msg }
}

func (m *EmailView) loadRemoteImagesKey() string {
	if config.Keybinds.Email.LoadRemoteImages != "" {
		return config.Keybinds.Email.LoadRemoteImages
	}
	return "I"
}

// canLoadRemoteImages reports whether the load-remote-images key does
// anything: images were not loaded yet, or some failed and can be retried.
func (m *EmailView) canLoadRemoteImages() bool {
	return view.ImageProtocolSupported() && !m.remoteImagesLoading &&
		(!m.showRemoteImages || len(m.remoteFailed) > 0)
}

// OffersRemoteImages reports whether loading remote images is worth
// offering: the email has some and they can still be (re)loaded.
func (m *EmailView) OffersRemoteImages() bool {
	return m.remoteImageCount > 0 && m.canLoadRemoteImages()
}

// requestRemoteImages starts a load the user asked for.
func (m *EmailView) requestRemoteImages() tea.Cmd {
	if !m.canLoadRemoteImages() {
		return nil
	}
	if !m.showImages {
		m.showImages = true
		m.regenerateBody()
	}
	cmd := m.loadRemoteImagesCmd(true)
	m.syncLayout()
	return cmd
}

// autoLoadRemoteImagesCmd loads the remote images by itself, when the user
// chose to load them without asking: only while the email's images are
// shown, the email has remote images and they are neither shown nor loading
// yet, and the terminal shows images (checked last, since inside tmux it
// runs tmux). The user did not ask for this email's images, so the load
// says nothing when images fail: the footer and the palette offer to retry
// them, as after any load, and they are not retried by themselves.
//
// An encrypted email waits for the user: in a tampered one, the remote
// images can carry the decrypted text to whoever tampered with it (EFAIL).
func (m *EmailView) autoLoadRemoteImagesCmd() tea.Cmd {
	if !m.autoLoadRemoteImages || !m.showImages || m.remoteImageCount == 0 ||
		m.showRemoteImages || m.isEncrypted || m.isPGPEncrypted || !m.canLoadRemoteImages() {
		return nil
	}
	cmd := m.loadRemoteImagesCmd(false)
	m.syncLayout()
	return cmd
}

// loadRemoteImagesCmd renders the body with remote images in the background.
// A load the user asked for retries every image; other loads (re-renders for
// a new size, loads that start by themselves) skip the ones that failed
// before, which would only fail again, slowly.
func (m *EmailView) loadRemoteImagesCmd(userRequested bool) tea.Cmd {
	m.remoteImagesLoading = true
	m.resizedWhileLoading = false
	m.remoteLoadID = imageRequestID.Add(1)
	body, mimeType := m.email.Body, m.email.BodyMIMEType
	inline := inlineImagesFromAttachments(m.email.Attachments)
	requestID := m.remoteLoadID
	bounds := m.imageBounds()
	skip := m.remoteImagesToSkip(userRequested)
	return func() tea.Msg {
		rendered, err := view.RenderBody(body, mimeType, inline, H1Style, H2Style, BodyStyle, view.RenderOptions{
			AllowRemoteImages: true,
			SkipRemoteImages:  skip,
			Bounds:            bounds,
		})
		return remoteImagesLoadedMsg{requestID: requestID, body: rendered, err: err, userRequested: userRequested}
	}
}

// redrawForImageProtocol draws the images again when the protocol they were
// drawn with is no longer the terminal's.
func (m *EmailView) redrawForImageProtocol() tea.Cmd {
	if !m.showImages || view.ActiveImageProtocol() == m.renderedProtocol {
		return nil
	}
	if m.showRemoteImages {
		if !m.remoteImagesLoading {
			return m.loadRemoteImagesCmd(false) // downloads come from the cache
		}
		m.resizedWhileLoading = true // reload once the current load is done
		return nil
	}
	m.regenerateBody()
	m.syncLayout()
	return nil
}

// remoteImagesToSkip returns the remote images a load should not download:
// none when the user asked (a retry), the ones that failed before otherwise.
func (m *EmailView) remoteImagesToSkip(userRequested bool) map[string]bool {
	if userRequested || len(m.remoteFailed) == 0 {
		return nil
	}
	skip := make(map[string]bool, len(m.remoteFailed))
	for _, u := range m.remoteFailed {
		skip[u] = true
	}
	return skip
}

// remoteImagesLoaded shows the result of a remote image load and, for loads
// the user asked for, reports images that could not be shown.
func (m *EmailView) remoteImagesLoaded(msg remoteImagesLoadedMsg) tea.Cmd {
	if !m.remoteImagesLoading || msg.requestID != m.remoteLoadID {
		return nil
	}
	m.remoteImagesLoading = false
	if msg.err != nil || msg.body == nil {
		// Keep showing the body without remote images and let the user retry.
		m.showRemoteImages = false
		m.syncLayout()
		if !msg.userRequested {
			return nil
		}
		reason := "unknown error"
		if msg.err != nil {
			reason = msg.err.Error()
		}
		return func() tea.Msg { return NotifyMsg{Message: "Could not load remote images: " + reason} }
	}
	m.showRemoteImages = true
	m.remoteBody = msg.body
	m.remoteFailed = msg.body.FailedRemoteImages
	if m.showImages {
		m.regenerateBody()
	}
	m.syncLayout()
	var cmds []tea.Cmd
	if m.resizedWhileLoading {
		// The images were sized for the viewport before the resize.
		cmds = append(cmds, m.loadRemoteImagesCmd(false))
	}
	if msg.userRequested {
		cmds = append(cmds, remoteImagesNotice(msg.body.RemoteImages, len(msg.body.FailedRemoteImages)))
	}
	return tea.Batch(cmds...)
}

// remoteImagesNotice reports a remote image load in which not every image
// could be shown.
func remoteImagesNotice(total, failed int) tea.Cmd {
	var notice tea.Msg
	switch {
	case total == 0:
		notice = InfoNotifyMsg{Message: "This email has no remote images", Duration: 3}
	case failed == 0:
		return nil
	case total == 1:
		notice = NotifyMsg{Message: "The remote image could not be loaded"}
	case failed == total:
		notice = NotifyMsg{Message: fmt.Sprintf("None of the %d remote images could be loaded", total)}
	default:
		notice = InfoNotifyMsg{Message: fmt.Sprintf("%d of %d remote images could not be loaded", failed, total), Duration: 4}
	}
	return func() tea.Msg { return notice }
}

// handleEmailBodyKey handles key presses when the email body has focus.
func (m *EmailView) handleEmailBodyKey(msg tea.KeyPressMsg) (bool, func() (tea.Model, tea.Cmd)) {
	kb := config.Keybinds
	switch msg.String() {
	case kb.Email.ToggleImages:
		if view.ImageProtocolSupported() {
			m.showImages = !m.showImages
			m.regenerateBody()
			// Showing the images loads the remote ones too, if the user
			// chose that.
			cmd := m.autoLoadRemoteImagesCmd()
			return true, func() (tea.Model, tea.Cmd) { return m, cmd }
		}
	case openLinkKey():
		cmd := m.openLinkCmd()
		return true, func() (tea.Model, tea.Cmd) { return m, cmd }
	case m.loadRemoteImagesKey():
		if m.canLoadRemoteImages() {
			cmd := m.requestRemoteImages()
			return true, func() (tea.Model, tea.Cmd) { return m, cmd }
		}
	case kb.Email.Reply, kb.Email.ReplyAll, kb.Email.Forward:
		if composeMsg, ok := m.handleComposeAction(msg.String()); ok {
			return true, func() (tea.Model, tea.Cmd) {
				return m, func() tea.Msg { return composeMsg }
			}
		}
	case kb.Email.Delete:
		accountID := m.accountID
		uid := m.email.UID
		mailbox := m.mailbox
		folder := m.folder
		return true, func() (tea.Model, tea.Cmd) {
			return m, func() tea.Msg {
				return DeleteEmailMsg{UID: uid, AccountID: accountID, Mailbox: mailbox, Folder: folder}
			}
		}
	case kb.Email.Archive:
		accountID := m.accountID
		uid := m.email.UID
		mailbox := m.mailbox
		folder := m.folder
		return true, func() (tea.Model, tea.Cmd) {
			return m, func() tea.Msg {
				return ArchiveEmailMsg{UID: uid, AccountID: accountID, Mailbox: mailbox, Folder: folder}
			}
		}
	case kb.Email.RsvpAccept, kb.Email.RsvpDecline, kb.Email.RsvpTentative:
		if m.hasCalendarInvite && m.calendarEvent != nil {
			response := rsvpResponseFromKey(msg.String(), kb)
			accountID := m.accountID
			originalICS := m.originalICSData
			event := m.calendarEvent
			inReplyTo := m.email.MessageID
			references := m.email.References
			return true, func() (tea.Model, tea.Cmd) {
				return m, func() tea.Msg {
					return SendRSVPMsg{
						OriginalICS: originalICS,
						Event:       event,
						Response:    response,
						AccountID:   accountID,
						InReplyTo:   inReplyTo,
						References:  references,
					}
				}
			}
		}
	case kb.Email.ApplyPatch:
		if m.isPatch && m.patchInfo != nil && m.patchInfo.HasDiff {
			return true, func() (tea.Model, tea.Cmd) {
				return m, func() tea.Msg {
					return ApplyPatchMsg{
						RawEmail:  m.email.Body,
						Subject:   m.email.Subject,
						From:      m.email.From,
						AccountID: m.accountID,
					}
				}
			}
		}
	case kb.Email.SendPatch:
		return true, func() (tea.Model, tea.Cmd) {
			return m, func() tea.Msg { return GoToSendPatchMsg{} }
		}
	case kb.Email.YankBody:
		return true, func() (tea.Model, tea.Cmd) {
			return m, copyToClipboard(m.yankBodyText(), "Email body copied to clipboard")
		}
	case kb.Email.YankHeaders:
		return true, func() (tea.Model, tea.Cmd) {
			return m, copyToClipboard(m.yankHeadersText(), "Email headers copied to clipboard")
		}
	case kb.Email.FocusAttachments:
		if len(m.email.Attachments) > 0 {
			m.focusOnAttachments = true
			return true, func() (tea.Model, tea.Cmd) { return m, nil }
		}
	}
	return false, nil
}

// rsvpResponseFromKey maps an RSVP key to its calendar response string.
func rsvpResponseFromKey(key string, kb config.KeybindsConfig) string {
	switch key {
	case kb.Email.RsvpAccept:
		return "ACCEPTED"
	case kb.Email.RsvpDecline:
		return "DECLINED"
	case kb.Email.RsvpTentative:
		return "TENTATIVE"
	}
	return ""
}

// imageBounds limits inline images to the visible body width, so they never
// spill into neighbouring panes. Sixel images are only drawn while wholly
// visible, so they are also kept within the body's height; Kitty images are
// clipped to the visible band as they scroll, so a tall image (a newsletter
// sent as one long picture) keeps its width and scrolls like text instead
// of being shrunk to a thin strip.
func (m *EmailView) imageBounds() view.ImageBounds {
	rows := max(1, m.viewport.Height())
	if view.ActiveImageProtocol() == view.ImageProtocolKitty {
		rows = max(rows, maxScrollingImageRows)
	}
	return view.ImageBounds{
		MaxCols: max(1, m.viewport.Width()-1),
		MaxRows: rows,
	}
}

// maxScrollingImageRows caps the height of an image that scrolls with the
// body, so a pathological image cannot fill thousands of rows.
const maxScrollingImageRows = 400

// renderedBody returns the processed body, using the downloaded remote images
// when the user opted in. Ordinary updates never touch the network, nor decode
// images: the embedded ones come from inlineBody.
func (m *EmailView) renderedBody() *view.RenderedBody {
	if m.showImages && m.showRemoteImages && m.remoteBody != nil {
		return m.remoteBody
	}
	inlineImages := inlineImagesFromAttachments(m.email.Attachments)
	rendered, err := view.RenderBody(m.email.Body, m.email.BodyMIMEType, inlineImages, H1Style, H2Style, BodyStyle, view.RenderOptions{
		DisableImages: !m.showImages,
		Bounds:        m.imageBounds(),
		Drawn:         m.inlineBody,
	})
	if err != nil {
		return &view.RenderedBody{Text: fmt.Sprintf("Error rendering body: %v", err)}
	}
	return rendered
}

// regenerateBody re-renders the email body for the current size and image
// settings. Image positions are resolved after wrapping, so they always match
// the final line layout.
func (m *EmailView) regenerateBody() {
	width := m.viewport.Width()
	m.inlineMissing = false
	if m.isPatch {
		if patchBody, ok := view.RenderPatchBody(m.email.Body, m.email.BodyMIMEType, m.email.Subject, m.email.From, width); ok {
			m.imagePlacements = nil
			patchBody = applyBodyTransform(patchBody, m.email)
			m.links = bodyLinks(patchBody)
			m.viewport.SetContent(wrapBodyToWidth(patchBody, width) + "\n")
			return
		}
	}
	rendered := m.renderedBody()
	m.renderedProtocol = view.ActiveImageProtocol()
	m.remoteImageCount = rendered.RemoteImages
	m.inlineMissing = rendered.ImagesMissing
	body := applyBodyTransform(rendered.Text, m.email)
	if strings.TrimSpace(body) == "" {
		body = emailViewStyles.faint.Render(t("email_view.no_text"))
	}
	m.links = bodyLinks(body)
	wrapped := wrapBodyToWidth(body, width)
	text, placements := rendered.Finalize(wrapped)
	m.imagePlacements = placements
	m.viewport.SetContent(text + "\n")
}

// setSize lays the view out for a new size and re-renders the body. A new
// size moves the layout under the pointer, and where the pointer rests on
// the new one is unknown until it moves again (the hosts forget it too):
// the view forgets it rather than highlight what is not under it.
func (m *EmailView) setSize(width, height int) {
	width, height = max(width, 1), max(height, 1)
	if width != m.width || height != m.height {
		m.pointer.clear()
	}
	m.width, m.height = width, height
	// Inside tmux, a resize is how another terminal attaching shows.
	m.imagesSupported = view.ImageProtocolSupported()
	m.viewport.SetWidth(m.bodyWidth())
	m.viewport.SetHeight(max(1, m.height-m.chromeHeight()))
	m.regenerateBody()
	// The help bar depends on the body (whether it has remote images), so
	// measure again and fit the body to the final height.
	if h := max(1, m.height-m.chromeHeight()); h != m.viewport.Height() {
		m.viewport.SetHeight(h)
		m.regenerateBody()
	}
}

// syncLayout re-applies the viewport height after state changes that alter
// the height of the surrounding chrome (help text, attachment focus, the
// host's frame), and wraps the body again when its width changed (the
// host took the scrollbar onto its border or gave it back). It reports
// whether the layout changed.
func (m *EmailView) syncLayout() bool {
	if m.width > 0 && m.viewport.Width() != m.bodyWidth() {
		m.setSize(m.width, m.height)
		return true
	}
	if h := max(1, m.height-m.chromeHeight()); h != m.viewport.Height() {
		m.viewport.SetHeight(h)
		return true
	}
	return false
}

// VisibleImages reports where the out-of-band images of this view are on
// screen: in the body's rows, from its left edge (bodyLeft). Kitty images
// that are partly scrolled out of the body are clipped to the visible band;
// Sixel images are only shown while fully visible. The layout is brought up
// to date first, like View does, so images and text agree.
func (m *EmailView) VisibleImages() []ScreenImage {
	if !m.showImages || len(m.imagePlacements) == 0 {
		return nil
	}
	m.syncLayout()
	top := m.viewport.YOffset()
	height := m.viewport.Height()
	originRow := m.rowOffset + m.bodyTop()
	originCol := m.columnOffset + m.bodyLeft()
	var out []ScreenImage
	for i, p := range m.imagePlacements {
		if p.Rows < 1 || p.Cols < 1 {
			continue
		}
		first := max(p.Line, top)
		last := min(p.Line+p.Rows, top+height)
		if first >= last {
			continue
		}
		img := ScreenImage{
			ID:        p.ID,
			Placement: uint32(i + 1),
			Protocol:  p.Protocol,
			Row:       originRow + first - top,
			Col:       originCol,
			Cols:      p.Cols,
			Rows:      last - first,
			Data:      p.Encoded,
		}
		switch p.Protocol {
		case view.ImageProtocolKitty:
			img.SrcW = p.PixelW
			img.SrcY = (first - p.Line) * p.PixelH / p.Rows
			img.SrcH = max(1, (last-p.Line)*p.PixelH/p.Rows-img.SrcY)
		case view.ImageProtocolSixel:
			if first != p.Line || last != p.Line+p.Rows {
				continue
			}
		case view.ImageProtocolKittyPlaceholder:
			// Drawn by the body text; listed so that it gets uploaded.
		case view.ImageProtocolNone, view.ImageProtocolHalfBlock:
			continue
		}
		out = append(out, img)
	}
	return out
}

// GetAccountID returns the account ID for this email
func (m *EmailView) GetAccountID() string {
	return m.accountID
}

// GetMailbox returns the mailbox kind for this email view
func (m *EmailView) GetMailbox() MailboxKind {
	return m.mailbox
}

// IsPreviewMode reports whether this EmailView is rendering inside the split
// preview pane rather than full-screen.
func (m *EmailView) IsPreviewMode() bool {
	return m.isPreviewMode
}

// IsPatch returns true if the currently viewed email is a git patch.
func (m *EmailView) IsPatch() bool {
	return m.isPatch
}

// GetPatchInfo returns the parsed patch metadata, or nil if not a patch.
func (m *EmailView) GetPatchInfo() *view.PatchInfo {
	return m.patchInfo
}

// SetPluginStatus sets a persistent status string from plugins, shown in the help bar.
func (m *EmailView) SetPluginStatus(status string) {
	m.pluginStatus = status
	m.syncLayout()
}

// SetPluginKeyBindings sets the plugin-registered key bindings for display in the help bar.
func (m *EmailView) SetPluginKeyBindings(bindings []PluginKeyBinding) {
	m.pluginKeyBindings = bindings
	m.pluginBindingsSet++
	m.syncLayout()
}

func inlineImagesFromAttachments(atts []fetcher.Attachment) []view.InlineImage {
	var imgs []view.InlineImage
	for _, att := range atts {
		if !att.Inline || len(att.Data) == 0 || att.ContentID == "" {
			continue
		}
		imgs = append(imgs, view.InlineImage{CID: att.ContentID, Data: att.Data})
	}
	return imgs
}

// wrapBodyToWidth renders the body with BodyStyle in the given width. Only
// the lines that are too long go through lipgloss: it reads the whole text
// many times over, which takes long for a long body.
func wrapBodyToWidth(body string, width int) string {
	var rows []string
	var widths []int
	widest := width
	for line := range strings.SplitSeq(strings.ReplaceAll(body, "\t", "    "), "\n") {
		w, plain := cells.Measure(line)
		if !plain {
			return BodyStyle.Width(width).Render(body)
		}
		if w <= width {
			rows, widths = append(rows, line), append(widths, w)
			continue
		}
		for row := range strings.SplitSeq(lipgloss.Wrap(line, width, ""), "\n") {
			w, _ := cells.Measure(row)
			widest = max(widest, w)
			rows, widths = append(rows, row), append(widths, w)
		}
	}
	for i, w := range widths {
		rows[i] += strings.Repeat(" ", widest-w)
	}
	return strings.Join(rows, "\n")
}

// GetEmail returns the email being viewed
func (m *EmailView) GetEmail() fetcher.Email {
	return m.email
}

// formatEventTime formats event start/end times
func formatEventTime(start, end time.Time) string {
	start = start.Local()
	end = end.Local()
	if start.Format("2006-01-02") == end.Format("2006-01-02") {
		// Same day
		return fmt.Sprintf("%s, %s - %s",
			start.Format("Mon Jan 2, 2006"),
			start.Format("3:04 PM"),
			end.Format("3:04 PM"))
	}
	// Multi-day
	return fmt.Sprintf("%s - %s",
		start.Format("Mon Jan 2 3:04 PM"),
		end.Format("Mon Jan 2 3:04 PM"))
}

// truncateString shortens s to at most maxLen display cells, appending "..."
// when it was cut. It never splits a multi-byte character.
func truncateString(s string, maxLen int) string {
	if ansi.StringWidth(s) <= maxLen {
		return s
	}
	return ansi.Truncate(s, maxLen, "") + "..."
}
