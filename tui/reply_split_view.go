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
// The email pane is read-only: it scrolls and can toggle images, but its
// actions (delete, archive, reply, …) are disabled so keystrokes meant for
// the reply can never act on the original message.
type ReplySplitView struct {
	emailView     *EmailView
	composer      *Composer
	focusComposer bool // true = composer focused (default); false = email view focused
	orientation   string
	width, height int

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

// NewReplySplitView creates a split view for replying to an email.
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
	}
	r := m.emailContentRect()
	m.emailView = NewEmailViewPreview(email, r.w, r.h, r.x, r.y, disableImages)
	m.emailView.readOnly = true
	return m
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

// emailPaneRect is the email pane, including its panel's border.
func (m *ReplySplitView) emailPaneRect() paneRect {
	c := m.composerRect()
	w, h := max(1, m.width), max(1, m.height)
	if m.isVertical() {
		return paneRect{x: 0, y: c.h, w: w, h: max(1, h-c.h)}
	}
	return paneRect{x: c.w, y: 0, w: max(1, w-c.w), h: h}
}

// emailContentRect is where the email view is drawn: inside its panel.
func (m *ReplySplitView) emailContentRect() paneRect {
	p := m.emailPaneRect()
	x, y, w, h := m.emailPanel(nil).Inner()
	return paneRect{x: p.x + x, y: p.y + y, w: max(1, w), h: max(1, h)}
}

// emailPanel frames the email pane's lines, a column in from its sides:
// in the focus color while the pane has focus, brightened while the
// pointer is over it otherwise (a click there focuses it).
func (m *ReplySplitView) emailPanel(lines []string) Panel {
	p := m.emailPaneRect()
	return Panel{
		Width: p.w, Height: p.h, Lines: lines, PadX: 1,
		Focused: !m.focusComposer,
		Hovered: m.focusComposer && m.emailHovered,
	}
}

// paneAt is the pane at (x, y).
func (m *ReplySplitView) paneAt(x, y int) replyPane {
	if m.emailPaneRect().contains(x, y) {
		return replyPaneEmail
	}
	return replyPaneComposer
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
	case remoteImagesLoadedMsg, LoadRemoteImagesMsg, ImageProtocolChangedMsg:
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
		_, ecmd := m.emailView.Update(tea.WindowSizeMsg{Width: r.w, Height: r.h})
		return m, tea.Batch(cmd, ecmd)

	case tea.MouseWheelMsg:
		if m.emailPaneRect().contains(msg.X, msg.Y) {
			var cmd tea.Cmd
			m.emailView.viewport, cmd = m.emailView.viewport.Update(msg)
			return m, cmd
		}
		_, cmd := m.composer.Update(msg)
		return m, cmd

	case tea.MouseClickMsg:
		m.pressedIn = m.paneAt(msg.X, msg.Y)
		if m.pressedIn == replyPaneEmail {
			// The click focuses the email pane, so a footer hint's key
			// pressed by it comes back from the root to the email pane.
			m.focusComposer = false
			if m.emailHintAt(msg.X, msg.Y) {
				return m, m.emailView.handleMouseClick(msg)
			}
			return m, nil
		}
		m.focusComposer = true
		_, cmd := m.composer.Update(msg)
		return m, cmd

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
		// Email pane focused: it only scrolls and toggles images.
		switch s {
		case kb.Global.Cancel, kb.Folder.FocusInbox, kb.Folder.FocusPreview:
			m.focusComposer = true
			return m, nil
		case kb.Email.ToggleImages, m.emailView.loadRemoteImagesKey():
			_, cmd := m.emailView.Update(msg)
			return m, cmd
		}
		if isSwitch {
			m.focusComposer = true
			return m, nil
		}
		var cmd tea.Cmd
		m.emailView.viewport, cmd = m.emailView.viewport.Update(msg)
		return m, cmd
	}

	// All other messages (spellcheck results, draft autosave, etc.) go to composer.
	_, cmd := m.composer.Update(msg)
	return m, cmd
}

// routeButton passes a drag (a move with the button held) or, when
// released, the release to the pane the button went down in, so a drag
// that strays over the other pane keeps going and its release always ends
// it. Without a press seen, the pane under the pointer gets it.
func (m *ReplySplitView) routeButton(msg tea.MouseMsg, released bool) tea.Cmd {
	pane := m.pressedIn
	if pane == replyPaneNone {
		mouse := msg.Mouse()
		pane = m.paneAt(mouse.X, mouse.Y)
	}
	if released {
		m.pressedIn = replyPaneNone
	}
	if pane == replyPaneEmail {
		_, cmd := m.emailView.Update(msg)
		return cmd
	}
	_, cmd := m.composer.Update(msg)
	return cmd
}

// Hover passes the pointer to the composer while it is over the composer's
// pane, which sits at the origin so its cells are the composer's own, and
// takes the composer's hover away when it leaves; over the email pane it
// brightens that pane's border and lights up the email's footer hint under
// it (see Hoverer). A move without a button held also proves that any
// press has been released.
func (m *ReplySplitView) Hover(x, y int) bool {
	m.pressedIn = replyPaneNone
	m.pointer.set(x, y)
	overEmail := m.pointer.inside && m.paneAt(x, y) == replyPaneEmail
	changed := m.focusComposer && overEmail != m.emailHovered
	m.emailHovered = overEmail
	if m.hoverEmailHint(x, y) {
		changed = true
	}
	if !m.pointer.inside || overEmail {
		x, y = -1, -1
	}
	return m.composer.Hover(x, y) || changed
}

// hoverEmailHint passes the pointer to the email view while it is over one
// of the email's footer hints, and takes it away anywhere else: the hints
// light up as on every footer, while the read-only email's attachments,
// which take no clicks here, do not. It reports whether the email view's
// drawing changed.
func (m *ReplySplitView) hoverEmailHint(x, y int) bool {
	relaid := m.emailView.syncLayout()
	if !m.emailHovered || !m.emailHintAt(x, y) {
		x, y = -1, -1
	}
	return m.emailView.Hover(x, y) || relaid
}

// emailHintAt reports whether screen cell (x, y) holds one of the email
// pane's clickable footer hints ("back to reply", "toggle images"): a
// click there presses its key like on every footer.
func (m *ReplySplitView) emailHintAt(x, y int) bool {
	ev := m.emailView
	return ev.targetAt(x-ev.columnOffset, y-ev.rowOffset).kind == emailTargetHint
}

// PointerShape is the composer's shape over its pane; over the email, the
// hand over a footer hint and the default elsewhere (see PointerShaper).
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
// panel.
func (m *ReplySplitView) View() tea.View {
	c := m.composerRect()
	composerPane := fitBox(m.composer.View().Content, c.w, c.h)
	emailPane := m.emailPanel(strings.Split(m.emailView.View().Content, "\n")).Render()
	if m.isVertical() {
		return tea.NewView(lipgloss.JoinVertical(lipgloss.Left, composerPane, emailPane))
	}
	return tea.NewView(lipgloss.JoinHorizontal(lipgloss.Top, composerPane, emailPane))
}

// VisibleImages reports the original email's out-of-band images.
func (m *ReplySplitView) VisibleImages() []ScreenImage {
	return m.emailView.VisibleImages()
}
