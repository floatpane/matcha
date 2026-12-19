package palette

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/export"
	"github.com/floatpane/matcha/tui"
	"github.com/floatpane/matcha/view"
)

// quitBinding is the key the app treats as "quit" (saving any open draft
// first); the Quit command replays it.
const quitBinding = "ctrl+c"

// New creates a new, closed Palette wrapper.
func New() *Palette {
	return &Palette{}
}

// Palette is a thin wrapper around the command palette model.
type Palette struct {
	*tui.CommandPalette
	open bool
}

func (p *Palette) Open(commands []tui.PaletteCommand, width, height int) tea.Cmd {
	p.CommandPalette = tui.NewCommandPalette(commands, width, height)
	p.open = true
	return p.Init()
}

func (p *Palette) Close() {
	p.open = false
	p.CommandPalette = nil
}

func (p *Palette) IsOpen() bool {
	return p.open
}

func (p *Palette) SetOpen(open bool) {
	p.open = open
}

func (p *Palette) UpdateSize(width, height int) {
	if p.CommandPalette != nil {
		p.SetSize(width, height)
	}
}

func (p *Palette) Render(content string, width, height int) string {
	if p.CommandPalette == nil {
		return content
	}
	return p.CommandPalette.Render(content, width, height)
}

func (p *Palette) HandleKey(msg tea.KeyPressMsg) tea.Cmd {
	if p.CommandPalette == nil {
		return nil
	}
	switch msg.String() {
	case "enter":
		action := p.SelectedCmd()
		return action
	default:
		return p.Update(msg)
	}
}

// HandleMouse routes a mouse event to the open palette. The wheel moves the
// selection; a left click on a command row runs that command and closes the
// palette (like enter); a left click on a key hint under the commands
// presses its key (see tui.CommandPalette.PressHintAt); a left click
// outside the palette box closes it; the scrollbar scrolls on click and
// drag. The palette is modal, so callers should not forward the event any
// further while it is open. The geometry matches Render with the size last
// passed to Open/UpdateSize.
func (p *Palette) HandleMouse(msg tea.MouseMsg) tea.Cmd {
	if p.CommandPalette == nil {
		return nil
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		return p.Update(msg)
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return nil
		}
		if press := p.PressHintAt(msg.X, msg.Y); press != nil {
			return press
		}
		hit, inside := p.ClickAt(msg.X, msg.Y)
		if hit {
			action := p.SelectedCmd()
			p.Close()
			return action
		}
		if !inside {
			p.Close()
		}
	case tea.MouseMotionMsg:
		if msg.Button == tea.MouseLeft {
			p.DragTo(msg.Y)
		}
	case tea.MouseReleaseMsg:
		p.EndDrag()
	}
	return nil
}

// Hover follows the pointer at screen cell (x, y) over the open palette:
// the command under it becomes the selection. (-1, -1) means the pointer
// left. It reports whether the palette needs redrawing.
func (p *Palette) Hover(x, y int) bool {
	if p.CommandPalette == nil {
		return false
	}
	return p.HoverAt(x, y)
}

// PointerShape returns the mouse pointer shape for the cell under the
// pointer: "pointer" over a command, the scrollbar or a clickable key
// hint, "" otherwise.
func (p *Palette) PointerShape() string {
	if p.CommandPalette == nil {
		return ""
	}
	return p.CommandPalette.PointerShape()
}

// Allowed reports whether the command palette may be opened for the active view.
func Allowed(current tea.Model) bool {
	switch v := current.(type) {
	case *tui.Login, *tui.SignatureEditor, *tui.MailingListEditor, *tui.ContactEditor,
		*tui.PasswordPrompt, *tui.FilePicker, *tui.SaveFilePicker, tui.Status, *tui.Status:
		return false
	case *tui.Composer:
		return true
	case *tui.Inbox:
		return !v.IsSearchActive() && !v.IsFilterActive()
	case *tui.FolderInbox:
		if inbox := v.GetInbox(); inbox != nil {
			return !inbox.IsSearchActive() && !inbox.IsFilterActive()
		}
	}
	return true
}

// BuildCommands assembles context-specific and global palette commands.
func BuildCommands(current tea.Model, folderInbox *tui.FolderInbox, cfg *config.Config) []tui.PaletteCommand {
	kb := config.Keybinds
	unreadOnlyKey := kb.Inbox.ToggleUnreadOnly
	if unreadOnlyKey == "" {
		unreadOnlyKey = "U"
	}
	var cmds []tui.PaletteCommand
	splitEnabled := cfg != nil && cfg.EnableSplitPane

	switch v := current.(type) {
	case *tui.Composer:
		cmds = append(cmds,
			tui.PaletteCommand{Title: "Toggle CC/BCC fields", Keywords: "cc bcc carbon copy blind show hide", Action: func() tea.Msg { return tui.ToggleCcBccMsg{} }},
		)
	case *tui.EmailView:
		loadRemoteImagesKey := kb.Email.LoadRemoteImages
		if loadRemoteImagesKey == "" {
			loadRemoteImagesKey = "I"
		}
		cmds = append(cmds,
			tui.PaletteCommand{Title: "Reply", Hint: kb.Email.Reply, Keywords: "respond answer", Action: KeyAction(kb.Email.Reply)},
			tui.PaletteCommand{Title: "Forward", Hint: kb.Email.Forward, Keywords: "fwd send on", Action: KeyAction(kb.Email.Forward)},
			tui.PaletteCommand{Title: "Archive email", Hint: kb.Email.Archive, Keywords: "file store", Action: KeyAction(kb.Email.Archive)},
			tui.PaletteCommand{Title: "Delete email", Hint: kb.Email.Delete, Keywords: "trash remove", Action: KeyAction(kb.Email.Delete)},
			tui.PaletteCommand{Title: "Toggle images", Hint: kb.Email.ToggleImages, Keywords: "pictures show hide", Action: KeyAction(kb.Email.ToggleImages)},
		)
		if v.OffersRemoteImages() {
			cmds = append(cmds,
				tui.PaletteCommand{Title: "Load remote images", Hint: loadRemoteImagesKey, Keywords: "remote content privacy tracking", Action: KeyAction(loadRemoteImagesKey)},
			)
		}
		if !v.IsPreviewMode() && splitEnabled {
			cmds = append(cmds,
				tui.PaletteCommand{Title: "Change to split view", Keywords: "split pane preview side by side layout", Action: func() tea.Msg { return tui.OpenSplitFromFullscreenMsg{} }},
			)
		}
		cmds = append(cmds, EmailExportCommands(v, folderInbox)...)
	case *tui.Inbox, *tui.FolderInbox:
		listKey := KeyAction
		if _, ok := current.(*tui.FolderInbox); ok {
			listKey = inboxKeyAction
		}
		cmds = append(cmds,
			tui.PaletteCommand{Title: "Refresh", Hint: kb.Inbox.Refresh, Keywords: "reload sync fetch", Action: listKey(kb.Inbox.Refresh)},
			tui.PaletteCommand{Title: "Search mail", Hint: kb.Inbox.Search, Keywords: "find query", Action: listKey(kb.Inbox.Search)},
			tui.PaletteCommand{Title: "Filter", Hint: kb.Inbox.Filter, Keywords: "narrow", Action: listKey(kb.Inbox.Filter)},
			tui.PaletteCommand{Title: "Toggle threaded view", Hint: kb.Inbox.ToggleThreaded, Keywords: "conversation thread", Action: listKey(kb.Inbox.ToggleThreaded)},
			tui.PaletteCommand{Title: "Toggle unread-only view", Hint: unreadOnlyKey, Keywords: "unread read filter", Action: listKey(unreadOnlyKey)},
			tui.PaletteCommand{Title: "Select / visual mode", Hint: kb.Inbox.VisualMode, Keywords: "multi batch", Action: listKey(kb.Inbox.VisualMode)},
			tui.PaletteCommand{Title: "Archive selected", Hint: kb.Inbox.Archive, Keywords: "file store", Action: listKey(kb.Inbox.Archive)},
			tui.PaletteCommand{Title: "Delete selected", Hint: kb.Inbox.Delete, Keywords: "trash remove", Action: listKey(kb.Inbox.Delete)},
			tui.PaletteCommand{Title: "Move to folder", Hint: kb.Folder.Move, Keywords: "file relocate", Action: listKey(kb.Folder.Move)},
			tui.PaletteCommand{Title: "Jump to folder", Keywords: "navigate switch folder go", Action: func() tea.Msg { return tui.JumpToFolderMsg{} }},
		)
		if fi, ok := current.(*tui.FolderInbox); ok && fi.HasSplitPreview() {
			if fi.IsVerticalSplit() {
				cmds = append(cmds,
					tui.PaletteCommand{Title: "Change layout to horizontal", Keywords: "split pane orientation layout side by side", Action: func() tea.Msg { return tui.ToggleSplitOrientationMsg{} }},
				)
			} else {
				cmds = append(cmds,
					tui.PaletteCommand{Title: "Change layout to vertical", Keywords: "split pane orientation layout stacked top bottom", Action: func() tea.Msg { return tui.ToggleSplitOrientationMsg{} }},
				)
			}
			cmds = append(cmds,
				tui.PaletteCommand{Title: "Open in full screen", Keywords: "fullscreen full screen maximize expand", Action: func() tea.Msg { return tui.OpenFullscreenFromSplitMsg{} }},
			)
			if ev := fi.GetPreviewPane(); ev != nil {
				if ev.OffersRemoteImages() {
					cmds = append(cmds,
						tui.PaletteCommand{Title: "Load remote images", Keywords: "remote content privacy tracking preview", Action: func() tea.Msg { return tui.LoadRemoteImagesMsg{} }},
					)
				}
				cmds = append(cmds, EmailExportCommands(ev, folderInbox)...)
			}
		}
	}

	cmds = append(cmds,
		tui.PaletteCommand{Title: "Compose new email", Keywords: "write new mail send", Action: func() tea.Msg { return tui.GoToSendMsg{} }},
		tui.PaletteCommand{Title: "Go to Inbox", Keywords: "mail folders", Action: func() tea.Msg { return tui.GoToInboxMsg{} }},
		tui.PaletteCommand{Title: "Drafts", Keywords: "saved unsent", Action: func() tea.Msg { return tui.GoToDraftsMsg{} }},
		tui.PaletteCommand{Title: "Plugin marketplace", Keywords: "plugins install extensions", Action: func() tea.Msg { return tui.GoToMarketplaceMsg{} }},
		tui.PaletteCommand{Title: "Settings", Keywords: "preferences config accounts theme", Action: func() tea.Msg { return tui.GoToSettingsMsg{} }},
		tui.PaletteCommand{Title: "Main menu", Keywords: "home start choice", Action: func() tea.Msg { return tui.GoToChoiceMenuMsg{} }},
		// Quit replays ctrl+c so it takes the app's normal quit path, which
		// saves an open draft and shuts the service down before exiting.
		tui.PaletteCommand{Title: "Quit Matcha", Hint: quitBinding, Keywords: "exit close", Action: KeyAction(quitBinding)},
	)
	return cmds
}

// EmailExportCommands builds export and browser commands for an email view.
func EmailExportCommands(ev *tui.EmailView, folderInbox *tui.FolderInbox) []tui.PaletteCommand {
	email := ev.GetEmail()
	accountID := ev.GetAccountID()
	folderName := folderNameFromInbox(folderInbox)

	exportAction := func(format string) func() tea.Msg {
		return func() tea.Msg {
			return tui.GoToSaveFilePickerMsg{
				Email:         email,
				Account:       accountID,
				Folder:        folderName,
				Mailbox:       ev.GetMailbox(),
				Format:        format,
				SuggestedName: export.SuggestFilename(email.Subject, format),
			}
		}
	}
	openInBrowserAction := func() tea.Msg {
		return tui.OpenEmailInBrowserMsg{
			Email:   email,
			Account: accountID,
			Folder:  folderName,
		}
	}

	formatCommands := []tui.PaletteCommand{
		{Title: "Export as HTML", Keywords: "export save html file", Action: exportAction("html")},
		{Title: "Export as Markdown", Keywords: "export save markdown md file", Action: exportAction("markdown")},
		{Title: "Export as plain text", Keywords: "export save plain text txt body file", Action: exportAction("text")},
		{Title: "Export as EML", Keywords: "export save eml raw rfc822 original file", Action: exportAction("eml")},
	}

	return []tui.PaletteCommand{
		{Title: "Export as…", Keywords: "export save html markdown md plain text txt eml raw rfc822 original file", Action: func() tea.Msg {
			return tui.OpenPaletteMsg{Commands: formatCommands}
		}},
		{Title: "Open links…", Keywords: "urls hyperlinks browser", Action: func() tea.Msg {
			links := view.ExtractLinks(email.Body, email.BodyMIMEType)
			if len(links) == 0 {
				return tui.InfoNotifyMsg{Message: "No HTTP or HTTPS links in this email"}
			}
			commands := make([]tui.PaletteCommand, 0, len(links))
			for _, link := range links {
				title := link.URL
				if link.Label != link.URL {
					title = link.Label + " — " + title
				}
				// Show the actual host first even when the URL includes user info.
				if link.Label != link.URL || strings.Contains(link.URL, "@") {
					title = view.HTTPLinkHost(link.URL) + " — " + title
				}
				commands = append(commands, tui.PaletteCommand{
					Title:  title,
					Action: func() tea.Msg { return tui.OpenLinkMsg{URL: link.URL} },
				})
			}
			return tui.OpenPaletteMsg{Commands: commands}
		}},
		{Title: "Open in browser", Keywords: "open browser web view original", Action: openInBrowserAction},
	}
}

func folderNameFromInbox(folderInbox *tui.FolderInbox) string {
	if folderInbox != nil {
		return folderInbox.GetCurrentFolder()
	}
	return "INBOX"
}

// KeyAction returns a palette action that replays a keybinding as a synthetic key press.
// The key comes as a tui.HintPressMsg, which the root handles exactly as the
// typed key but without hiding the pointer: a command run with the mouse
// (a click on its row or on "enter: run") leaves the pointer where it is
// and lit up, and one run from the keyboard has hidden it already.
func KeyAction(binding string) func() tea.Msg {
	if binding == "" {
		return nil
	}
	k := KeyMsgFromBinding(binding)
	return func() tea.Msg { return tui.HintPressMsg{Key: k} }
}

// inboxKeyAction is KeyAction for the folder screen: the key goes to the
// mail list even while the split preview has focus (see tui.InboxKeyMsg).
func inboxKeyAction(binding string) func() tea.Msg {
	if binding == "" {
		return nil
	}
	k := KeyMsgFromBinding(binding)
	return func() tea.Msg { return tui.InboxKeyMsg{Key: k} }
}

var namedKeyCodes = map[string]rune{
	"tab":       tea.KeyTab,
	"enter":     tea.KeyEnter,
	"return":    tea.KeyEnter,
	"esc":       tea.KeyEscape,
	"escape":    tea.KeyEscape,
	"space":     tea.KeySpace,
	"backspace": tea.KeyBackspace,
	"delete":    tea.KeyDelete,
	"up":        tea.KeyUp,
	"down":      tea.KeyDown,
	"left":      tea.KeyLeft,
	"right":     tea.KeyRight,
	"home":      tea.KeyHome,
	"end":       tea.KeyEnd,
	"pgup":      tea.KeyPgUp,
	"pgdown":    tea.KeyPgDown,
}

// KeyMsgFromBinding turns a keybinding string into a synthetic key press.
func KeyMsgFromBinding(s string) tea.KeyPressMsg {
	parts := strings.Split(s, "+")
	base := parts[len(parts)-1]

	var mod tea.KeyMod
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			mod |= tea.ModCtrl
		case "alt", "opt", "option":
			mod |= tea.ModAlt
		case "shift":
			mod |= tea.ModShift
		case "meta", "cmd", "command":
			mod |= tea.ModMeta
		case "super", "win":
			mod |= tea.ModSuper
		case "hyper":
			mod |= tea.ModHyper
		}
	}

	if code, ok := namedKeyCodes[base]; ok {
		return tea.KeyPressMsg{Code: code, Mod: mod}
	}

	r := []rune(base)
	if len(r) == 0 {
		return tea.KeyPressMsg{Mod: mod}
	}
	km := tea.KeyPressMsg{Code: r[0], Mod: mod}
	if mod == 0 {
		km.Text = base
	}
	return km
}
