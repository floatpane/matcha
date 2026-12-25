package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// replySplitSwitchKey moves focus between the composer and the original
// email. It must not be a printable key: the composer is a text editor, and a
// printable switch key (the old "[") made typing "[d" delete the email.
const replySplitSwitchKey = "ctrl+]"

// ReplySplitView shows the original email alongside the composer when replying.
//
//	horizontal → composer LEFT  | email RIGHT
//	vertical   → composer TOP   | email BOTTOM
//
// The email pane is read-only: it scrolls, can toggle images and lets the
// mouse pick and download its attachments, but its actions (delete,
// archive, reply, …) are disabled so keystrokes meant for the reply can
// never act on the original message.
type ReplySplitView struct {
	emailView     *EmailView
	composer      *Composer
	focusComposer bool // true = composer focused (default); false = email view focused
	orientation   string
	width, height int
	// subject is the original email's subject on one line, "" when it has
	// none: the email pane's title (see emailTitle).
	subject string

	// pointer is where the mouse pointer is; emailHovered is set while it
	// is over the email pane.
	pointer      pointerPos
	emailHovered bool
	// pressedIn is the pane the mouse button went down in: its drags and
	// its release go there, wherever the pointer is.
	pressedIn replyPane
}

// replyPane names a pane of the ReplySplitView.
type replyPane int

const (
	replyPaneNone replyPane = iota
	replyPaneComposer
	replyPaneEmail
)

// NewReplySplitView creates a split view for replying to an email. The
// composer becomes a pane: its card fills its side, in line with the email
// pane's panel.
func NewReplySplitView(
	email fetcher.Email,
	composer *Composer,
	orientation string,
	disableImages bool,
	width, height int,
) *ReplySplitView {
	m := &ReplySplitView{
		composer:      composer,
		orientation:   orientation,
		focusComposer: true,
		width:         width,
		height:        height,
		subject:       strings.TrimSpace(normalizeInboxRowText(email.Subject)),
	}
	composer.inPane = true
	r := m.emailContentRect()
	m.emailView = newFramedPreview(email, r, emailFrameOf(m.emailPanel()), disableImages)
	m.emailView.readOnly = true
	return m
}

// SetDateFormat sets the Go time layout the email's header writes its date
// in: the one the user picked for the inbox (config.GetDateFormat).
func (m *ReplySplitView) SetDateFormat(layout string) {
	m.emailView.SetDateFormat(layout)
}

// SetAutoLoadRemoteImages sets whether the original email loads its remote
// images without the user asking (config.AutoLoadRemoteImages): when the
// view starts (see Init) and when its hidden images are shown.
func (m *ReplySplitView) SetAutoLoadRemoteImages(v bool) {
	m.emailView.SetAutoLoadRemoteImages(v)
}

// Composer exposes the inner Composer so main.go can call composer-specific
// methods without knowing about ReplySplitView.
func (m *ReplySplitView) Composer() *Composer { return m.composer }

func (m *ReplySplitView) Init() tea.Cmd {
	return tea.Batch(m.emailView.Init(), m.composer.Init())
}

func (m *ReplySplitView) isVertical() bool {
	return m.orientation == config.SplitPaneVertical
}

// composerRect is the composer pane, at the origin: the composer's cells
// are the screen's.
func (m *ReplySplitView) composerRect() paneRect {
	w, h := max(1, m.width), max(1, m.height)
	if m.isVertical() {
		return paneRect{x: 0, y: 0, w: w, h: replySplitFirstPane(h, 8, 5)}
	}
	return paneRect{x: 0, y: 0, w: replySplitFirstPane(w, 40, 20), h: h}
}

// emailPaneRect is the email pane, including its panel's border. Beside
// the composer it is as tall as the composer's form, so that its border
// ends on the reply card's last row and the composer's footer row runs
// under the composer alone, with blank cells beside it that belong to
// neither pane (see paneAt). Under the composer it takes the rows below
// that footer row.
func (m *ReplySplitView) emailPaneRect() paneRect {
	c := m.composerRect()
	w, h := max(1, m.width), max(1, m.height)
	if m.isVertical() {
		return paneRect{x: 0, y: c.h, w: w, h: max(1, h-c.h)}
	}
	return paneRect{x: c.w, y: 0, w: max(1, w-c.w), h: replyFormRows(c.h)}
}

// replyFormRows is how many of the composer pane's rows its form (the
// reply's card) takes: all but the footer row of key hints and Send that
// the composer draws under the form once it has two rows (see formLayout).
func replyFormRows(paneRows int) int {
	if paneRows >= 2 {
		return paneRows - 1
	}
	return paneRows
}

// emailContentRect is where the email view is drawn: inside its panel.
func (m *ReplySplitView) emailContentRect() paneRect {
	p := m.emailPaneRect()
	x, y, w, h := m.emailPanel().Inner()
	return paneRect{x: p.x + x, y: p.y + y, w: max(1, w), h: max(1, h)}
}

// emailPanel is the email pane's frame, its lines a column in from its
// sides: in the focus color while the pane has focus, brightened while the
// pointer is over it otherwise (a click there focuses it). Like the folder
// screen's preview, it carries the email's subject in its top border when
// it has a border to carry it; the title takes no content row.
func (m *ReplySplitView) emailPanel() Panel {
	r := m.emailPaneRect()
	p := Panel{
		Width: r.w, Height: r.h, PadX: 1,
		Focused: !m.focusComposer,
		Hovered: m.focusComposer && m.emailHovered,
	}
	if p.Bordered() {
		p.Title, p.MutedTitle = m.emailTitle()
	}
	return p
}

// emailTitle is the email pane's title: the email's subject, muted since it
// is content rather than the pane's name, or the pane's name for an email
// without a subject. Under either the view's header starts at the sender
// line (see emailFrameOf).
func (m *ReplySplitView) emailTitle() (title string, muted bool) {
	if m.subject != "" {
		return m.subject, true
	}
	return t("email_view.original_message"), false
}

// paneAt is the pane at (x, y), replyPaneNone outside both: on the blank
// cells beside the composer's footer row, under the email pane, nothing is
// drawn, so the pointer, the wheel and a click there reach neither pane.
func (m *ReplySplitView) paneAt(x, y int) replyPane {
	switch {
	case m.emailPaneRect().contains(x, y):
		return replyPaneEmail
	case m.composerRect().contains(x, y):
		return replyPaneComposer
	}
	return replyPaneNone
}

// replySplitFirstPane sizes the composer: 60% when vertical, 50% when
// horizontal, but at least minFirst while leaving minSecond for the email.
func replySplitFirstPane(total, minFirst, minSecond int) int {
	size := total / 2
	if minFirst == 8 { // vertical: give the composer a bit more room
		size = total * 3 / 5
	}
	size = max(size, minFirst)
	if total-size < minSecond {
		size = total - minSecond
	}
	return max(1, min(size, total-1))
}

func (m *ReplySplitView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case remoteImagesLoadedMsg, inlineImagesDrawnMsg, LoadRemoteImagesMsg, ImageProtocolChangedMsg:
		_, cmd := m.emailView.Update(msg)
		return m, cmd

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		c := m.composerRect()
		_, cmd := m.composer.Update(tea.WindowSizeMsg{Width: c.w, Height: c.h})
		r := m.emailContentRect()
		m.emailView.SetColumnOffset(r.x)
		m.emailView.SetRowOffset(r.y)
		m.emailView.setFrame(emailFrameOf(m.emailPanel()))
		_, ecmd := m.emailView.Update(tea.WindowSizeMsg{Width: r.w, Height: r.h})
		return m, tea.Batch(cmd, ecmd)

	case tea.MouseWheelMsg:
		return m, m.routeWheel(msg)

	case tea.MouseClickMsg:
		// A click focuses the pane it lands in and acts there: the email
		// view maps it from screen cells with its own offsets. A click on
		// neither pane does nothing.
		m.pressedIn = m.paneAt(msg.X, msg.Y)
		switch m.pressedIn {
		case replyPaneEmail:
			// The click focuses the email pane, so a footer hint's key
			// pressed by it comes back from the root to the email pane.
			m.focusComposer = false
			_, cmd := m.emailView.Update(msg)
			return m, cmd
		case replyPaneComposer:
			m.focusComposer = true
			_, cmd := m.composer.Update(msg)
			return m, cmd
		default:
			return m, nil
		}

	case tea.MouseMotionMsg:
		return m, m.routeButton(msg, false)

	case tea.MouseReleaseMsg:
		return m, m.routeButton(msg, true)

	case tea.KeyPressMsg:
		s := msg.String()
		kb := config.Keybinds
		isSwitch := s == replySplitSwitchKey ||
			(msg.Text == "" && (s == kb.Folder.FocusInbox || s == kb.Folder.FocusPreview))
		if m.focusComposer {
			if isSwitch {
				m.focusComposer = false
				return m, nil
			}
			_, cmd := m.composer.Update(msg)
			return m, cmd
		}
		return m, m.updateEmailKey(msg, isSwitch)
	}

	// All other messages (spellcheck results, draft autosave, etc.) go to composer.
	_, cmd := m.composer.Update(msg)
	return m, cmd
}

// updateEmailKey handles a key while the email pane has focus. The pane
// only scrolls and toggles images, and moves through and downloads the
// attachments once a click focused them; the back and switch keys return
// the focus to the composer.
func (m *ReplySplitView) updateEmailKey(msg tea.KeyPressMsg, isSwitch bool) tea.Cmd {
	kb := config.Keybinds
	switch msg.String() {
	case kb.Global.Cancel, kb.Folder.FocusInbox, kb.Folder.FocusPreview:
		m.focusComposer = true
		return nil
	case kb.Email.ToggleImages, m.emailView.loadRemoteImagesKey():
		_, cmd := m.emailView.Update(msg)
		return cmd
	}
	if isSwitch {
		m.focusComposer = true
		return nil
	}
	if m.emailView.focusOnAttachments {
		if handled, run := m.emailView.handleAttachmentFocusKey(msg); handled {
			_, cmd := run()
			m.emailView.syncLayout()
			return cmd
		}
	}
	var cmd tea.Cmd
	m.emailView.viewport, cmd = m.emailView.viewport.Update(msg)
	return cmd
}

// routeWheel scrolls what is under the pointer: the email in the email
// pane, the composer's editors in its pane, and nothing over neither pane.
func (m *ReplySplitView) routeWheel(msg tea.MouseWheelMsg) tea.Cmd {
	switch m.paneAt(msg.X, msg.Y) {
	case replyPaneEmail:
		var cmd tea.Cmd
		m.emailView.viewport, cmd = m.emailView.viewport.Update(msg)
		return cmd
	case replyPaneComposer:
		_, cmd := m.composer.Update(msg)
		return cmd
	default:
		return nil
	}
}

// routeButton passes a drag (a move with the button held) or, when
// released, the release to the pane the button went down in, so a drag
// that strays over the other pane keeps going and its release always ends
// it. Without a press seen in a pane, the pane under the pointer gets it,
// and over neither pane neither does.
func (m *ReplySplitView) routeButton(msg tea.MouseMsg, released bool) tea.Cmd {
	pane := m.pressedIn
	if pane == replyPaneNone {
		mouse := msg.Mouse()
		pane = m.paneAt(mouse.X, mouse.Y)
	}
	if released {
		m.pressedIn = replyPaneNone
	}
	switch pane {
	case replyPaneEmail:
		_, cmd := m.emailView.Update(msg)
		return cmd
	case replyPaneComposer:
		_, cmd := m.composer.Update(msg)
		return cmd
	default:
		return nil
	}
}

// Hover passes the pointer to the pane it is over and takes it away from
// the other one (see Hoverer), or from both over neither: the composer's
// pane sits at the origin, so its cells are the composer's own, and the
// email view maps screen cells with its own offsets, its scrollbar on the
// panel's border included. Over the email pane it also brightens that
// pane's border while the composer has the focus. A move without a button
// held also proves that any press has been released.
func (m *ReplySplitView) Hover(x, y int) bool {
	m.pressedIn = replyPaneNone
	m.pointer.set(x, y)
	pane := m.paneAt(x, y) // none once the pointer left: (-1, -1)
	overEmail := pane == replyPaneEmail
	changed := m.focusComposer && overEmail != m.emailHovered
	m.emailHovered = overEmail
	cx, cy, ex, ey := -1, -1, -1, -1
	if pane == replyPaneComposer {
		cx, cy = x, y
	}
	if overEmail {
		ex, ey = x, y
	}
	composerChanged := m.composer.Hover(cx, cy)
	emailChanged := m.emailView.Hover(ex, ey)
	return composerChanged || emailChanged || changed
}

// PointerShape is the shape the pane under the pointer asks for: the
// composer's over its pane, the email view's over the email (see
// PointerShaper), and the default over neither, where the composer has no
// pointer.
func (m *ReplySplitView) PointerShape() string {
	switch {
	case !m.pointer.inside:
		return ""
	case m.emailHovered:
		return m.emailView.PointerShape()
	}
	return m.composer.PointerShape()
}

// View draws the composer's pane and, beside or under it, the email in its
// panel. Beside the composer the panel stops above the composer's footer
// row (see emailPaneRect): joined at the top, the cells beside that row
// are left blank.
func (m *ReplySplitView) View() tea.View {
	c := m.composerRect()
	composerPane := fitBox(m.composer.View().Content, c.w, c.h)
	emailPane := m.renderEmailPane()
	if m.isVertical() {
		return tea.NewView(lipgloss.JoinVertical(lipgloss.Left, composerPane, emailPane))
	}
	return tea.NewView(lipgloss.JoinHorizontal(lipgloss.Top, composerPane, emailPane))
}

// renderEmailPane draws the email in its panel with the email view's
// scrollbar on the panel's right border, as the folder screen's preview
// does. The view hears how the panel frames it first, its title included.
func (m *ReplySplitView) renderEmailPane() string {
	p := m.emailPanel()
	m.emailView.setFrame(emailFrameOf(p))
	p.Lines = strings.Split(m.emailView.View().Content, "\n")
	p.Scroll, p.ScrollTop, p.ScrollRows = m.emailView.borderScrollbar()
	return p.Render()
}

// VisibleImages reports the original email's out-of-band images.
func (m *ReplySplitView) VisibleImages() []ScreenImage {
	return m.emailView.VisibleImages()
}
