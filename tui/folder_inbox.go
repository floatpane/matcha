package tui

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

const sidebarWidth = 25

type PaneType int

const (
	FocusInbox PaneType = iota
	FocusPreview
)

// FolderInbox combines a folder sidebar with an email list.
type FolderInbox struct {
	// folders is what the sidebar lists: allFolders on the ALL tab, the
	// account's own on an account tab (see showFolders).
	folders         []string
	allFolders      []string
	accountFolders  map[string][]string
	unread          map[string]int
	activeFolderIdx int
	currentFolder   string
	inbox           *Inbox
	accounts        []config.Account
	width           int
	height          int

	// Move-to-folder overlay state
	movingEmail      bool
	moveTargetIdx    int
	moveUIDs         []uint32
	moveAccountID    string
	moveSourceFolder string

	// Jump-to-folder overlay state (from command palette)
	jumpingToFolder bool
	jumpTargetIdx   int
	jumpFilterInput textinput.Model
	jumpFiltered    []int // indices into folders when filtering

	// Image rendering preference, propagated from config.
	disableImages bool
	// autoLoadRemoteImages makes new previews load their remote images
	// without the user asking, propagated from config.
	autoLoadRemoteImages bool

	// sidebarOffset is the index of the first folder row drawn in the
	// sidebar when there are more folders than rows.
	sidebarOffset int

	// followedFolder is the active folder the sidebar last scrolled into
	// view (-1 before the first frame). The sidebar follows the active
	// folder only when it changes, so the wheel can scroll it freely.
	followedFolder int
	// sidebarRows is the number of folder rows the sidebar had when the
	// panes were last laid out; the sidebar follows the active folder
	// again when it changes.
	sidebarRows int
	// sidebarScroll is the scrollbar on the sidebar's right border.
	sidebarScroll Scrollbar
	// pointer is where the pointer was last seen, in screen cells.
	pointer pointerPos
	// drag is the pane the held button was pressed in (see folderDrag).
	drag folderDrag

	// overlayHit records where the move/jump overlay drew its items, for
	// mouse hit-testing.
	overlayHit overlayListHit
	// layoutCmd is the command of a relayout View made (see followLayout),
	// which View cannot send; the next Update sends it.
	layoutCmd tea.Cmd

	// Split pane state
	previewPane        *EmailView
	previewedUID       uint32
	previewedAccountID string
	// previewSearchEmail holds an Email handed in by OpenSplitPreview for hits
	// that do not live in m.inbox.allEmails (search results across folders).
	// findEmailByUID falls back to it when allEmails has no match.
	previewSearchEmail *fetcher.Email
	focusedPane        PaneType
	// splitOrientation controls the split-pane layout direction.
	// Either config.SplitPaneHorizontal (default) or config.SplitPaneVertical.
	splitOrientation string
}

// SetSplitOrientation sets the split pane orientation. When the preview is
// already open, the caller should issue a follow-up WindowSizeMsg so the panes
// re-layout under the new orientation.
func (m *FolderInbox) SetSplitOrientation(orientation string) {
	if orientation == config.SplitPaneVertical {
		m.splitOrientation = config.SplitPaneVertical
	} else {
		m.splitOrientation = config.SplitPaneHorizontal
	}
}

func (m *FolderInbox) isVerticalSplit() bool {
	return m.splitOrientation == config.SplitPaneVertical
}

// IsVerticalSplit reports whether the split pane is oriented vertically.
func (m *FolderInbox) IsVerticalSplit() bool {
	return m.isVerticalSplit()
}

// CloseSplitPreview closes the split preview pane and returns to inbox-only.
func (m *FolderInbox) CloseSplitPreview() {
	m.closeSplitPreview()
}

// GetPreviewedUID returns the UID of the email currently shown in the split
// preview pane, or 0 when no preview is open.
func (m *FolderInbox) GetPreviewedUID() uint32 {
	return m.previewedUID
}

// GetPreviewedAccountID returns the account ID of the email currently shown
// in the split preview pane, or "" when no preview is open.
func (m *FolderInbox) GetPreviewedAccountID() string {
	return m.previewedAccountID
}

func (m *FolderInbox) GetUnreadCountsCopy() map[string]int {
	if m.unread == nil {
		return make(map[string]int)
	}
	result := make(map[string]int)
	maps.Copy(result, m.unread)
	return result
}

// sortFolders sorts folder names with INBOX always first, then alphabetically.
func sortFolders(folders []string) []string {
	sorted := make([]string, len(folders))
	copy(sorted, folders)
	sort.SliceStable(sorted, func(i, j int) bool {
		iUpper := strings.ToUpper(sorted[i])
		jUpper := strings.ToUpper(sorted[j])
		if iUpper == keyINBOX {
			return true
		}
		if jUpper == keyINBOX {
			return false
		}
		return sorted[i] < sorted[j]
	})
	return sorted
}

// SetDateFormat propagates the configured date layout to the inner inbox
// and the split preview's header.
func (m *FolderInbox) SetDateFormat(layout string) {
	if m.inbox != nil {
		m.inbox.SetDateFormat(layout)
	}
	if m.previewPane != nil {
		m.previewPane.SetDateFormat(layout)
	}
}

// SetDetailedDates propagates the detailed date display toggle.
func (m *FolderInbox) SetDetailedDates(enabled bool) {
	if m.inbox != nil {
		m.inbox.SetDetailedDates(enabled)
	}
}

// SetDefaultThreaded propagates the global default threading toggle.
func (m *FolderInbox) SetDefaultThreaded(v bool) {
	if m.inbox != nil {
		m.inbox.SetDefaultThreaded(v)
	}
}

// SetDisableImages propagates the global image-display preference. Affects
// future split-view previews; an already-open preview keeps its current state.
func (m *FolderInbox) SetDisableImages(v bool) {
	m.disableImages = v
}

// SetAutoLoadRemoteImages propagates the choice to load remote images
// without asking. Like SetDisableImages, it affects future split-view
// previews; an already-open preview keeps its current state.
func (m *FolderInbox) SetAutoLoadRemoteImages(v bool) {
	m.autoLoadRemoteImages = v
}

// NewFolderInbox creates a new FolderInbox with the given folders and accounts.
func NewFolderInbox(folders []string, accounts []config.Account) *FolderInbox {
	folders = sortFolders(folders)
	currentFolder := keyINBOX
	if len(folders) > 0 {
		currentFolder = folders[0]
	}

	inbox := NewInbox(nil, accounts)
	inbox.SetFolderName(currentFolder)
	// The folder inbox draws the inbox's key-hint footer across the screen.
	inbox.embedded = true

	fi := &FolderInbox{
		folders:         folders,
		allFolders:      folders,
		activeFolderIdx: 0,
		currentFolder:   currentFolder,
		inbox:           inbox,
		accounts:        accounts,
		followedFolder:  -1,
	}
	inbox.footerHintsContext = fi.footerContext
	return fi
}

func (m *FolderInbox) Init() tea.Cmd {
	return nil
}

// Update handles msg, and sends along the command of a relayout View made.
func (m *FolderInbox) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	account := m.inbox.currentAccountID
	model, cmd := m.update(msg)
	if m.inbox.currentAccountID != account {
		cmd = tea.Batch(cmd, m.followAccountTab())
	}
	if m.layoutCmd != nil {
		cmd, m.layoutCmd = tea.Batch(m.layoutCmd, cmd), nil
	}
	return model, cmd
}

// update handles msg for Update: image messages go to the preview, the
// rest to the move or jump overlay while one is open, else to the mail
// screen, which passes on to the inbox what it does not handle itself.
func (m *FolderInbox) update(msg tea.Msg) (tea.Model, tea.Cmd) { //nolint:gocyclo
	switch msg := msg.(type) {
	case remoteImagesLoadedMsg, inlineImagesDrawnMsg, LoadRemoteImagesMsg, ImageProtocolChangedMsg:
		if m.previewPane != nil {
			_, cmd := m.previewPane.Update(msg)
			return m, cmd
		}
		return m, nil
	// A page can finish after the user switches folders or opens an overlay.
	// Only change the loading state of the folder that made the request.
	case FetchingMoreEmailsMsg:
		if msg.FolderName == "" || msg.FolderName == m.currentFolder {
			m.inbox.isFetching = true
		}
		return m, nil
	case FolderEmailsPageFailedMsg:
		if msg.FolderName == m.currentFolder {
			m.inbox.pageDone()
		}
		return m, nil
	}
	// An open overlay takes what the user types, pastes and clicks. The rest,
	// such as a new size or mail that arrives, is for the screen under it.
	switch msg.(type) {
	case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
		if m.movingEmail {
			return m.updateMoveOverlay(msg)
		}
		if m.jumpingToFolder {
			return m.updateJumpOverlay(msg)
		}
	}

	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		return m, m.handleMouseWheel(msg)

	case tea.MouseClickMsg:
		return m, m.handleMouseClick(msg)

	case tea.MouseMotionMsg:
		return m, m.handleMouseMotion(msg)

	case tea.MouseReleaseMsg:
		return m, m.handleMouseRelease(msg)

	case tea.KeyPressMsg:
		// Don't intercept keys while filtering
		if m.inbox.list.FilterState() == list.Filtering {
			break
		}

		// Don't intercept keys while the inbox search overlay is active.
		// Otherwise folder-level bindings like "m" (move) would shadow text input.
		if m.inbox.searchOverlay != nil {
			break
		}

		kb := config.Keybinds

		// Route input to preview pane when focused
		if m.previewPane != nil && m.focusedPane == FocusPreview {
			s := msg.String()
			if s != kb.Folder.FocusInbox && s != kb.Folder.FocusPreview && s != kb.Global.Cancel && s != "q" {
				var cmd tea.Cmd
				_, cmd = m.previewPane.Update(msg)
				return m, cmd
			}
		}

		switch msg.String() {
		case kb.Folder.FocusPreview:
			// Switch focus to preview pane
			if m.previewPane != nil && m.focusedPane == FocusInbox {
				m.focusedPane = FocusPreview
				return m, nil
			}
		case kb.Folder.FocusInbox:
			// Switch focus to inbox pane
			if m.previewPane != nil && m.focusedPane == FocusPreview {
				m.focusedPane = FocusInbox
				return m, nil
			}
		case kb.Folder.NextFolder:
			m.activeFolderIdx++
			if m.activeFolderIdx >= len(m.folders) {
				m.activeFolderIdx = 0
			}
			return m, m.switchFolder()
		case kb.Folder.PrevFolder:
			m.activeFolderIdx--
			if m.activeFolderIdx < 0 {
				m.activeFolderIdx = len(m.folders) - 1
			}
			return m, m.switchFolder()
		case kb.Global.Cancel:
			// Close split preview if open
			if m.hasSplit() {
				m.closeSplitPreview()
				return m, nil
			}
			// Otherwise let inbox handle (or parent)
		case kb.Folder.Move:
			// Start move-to-folder flow, unless the email's account has no
			// other folder to move to: the overlay would then draw nothing,
			// and take the keys unseen.
			if m.inbox.visualMode && len(m.inbox.selectedUIDs) > 0 {
				// Batch move
				acctID := ""
				for _, id := range m.inbox.selectedUIDs {
					acctID = id
					break
				}
				if len(m.moveFolderChoices(acctID)) == 0 {
					break
				}
				m.movingEmail = true
				m.clearHover()
				m.moveTargetIdx = 0
				m.moveUIDs = make([]uint32, len(m.inbox.selectionOrder))
				copy(m.moveUIDs, m.inbox.selectionOrder)
				m.moveAccountID = acctID
				m.moveSourceFolder = m.currentFolder
				return m, nil
			}
			// Single move
			selectedItem, ok := m.inbox.list.SelectedItem().(item)
			if ok && selectedItem.uid != 0 {
				if len(m.moveFolderChoices(selectedItem.accountID)) == 0 {
					break
				}
				m.movingEmail = true
				m.clearHover()
				m.moveTargetIdx = 0
				m.moveUIDs = []uint32{selectedItem.uid}
				m.moveAccountID = selectedItem.accountID
				m.moveSourceFolder = m.currentFolder
				return m, nil
			}
		}

	case InboxKeyMsg:
		focus, wasVisual := m.focusedPane, m.inbox.visualMode
		m.focusedPane = FocusInbox
		model, cmd := m.update(msg.Key)
		// Visual mode is driven by the keys that follow, so the list keeps
		// focus once it starts; search, filter and the move overlay take
		// keys whatever the focus.
		startedVisual := !wasVisual && m.inbox.visualMode
		if !startedVisual && (m.previewPane != nil || m.previewedUID != 0) {
			m.focusedPane = focus
		}
		return model, cmd

	case JumpToFolderMsg:
		// Start jump-to-folder flow from command palette
		m.movingEmail = false
		m.jumpingToFolder = true
		m.clearHover()
		m.jumpTargetIdx = 0
		// Initialize filter input
		ti := textinput.New()
		ti.Placeholder = t("folder_inbox.filter_placeholder")
		ti.Prompt = "> "
		ti.CharLimit = 64
		ti.SetStyles(ThemedTextInputStyles())
		m.jumpFilterInput = ti
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// The layout moved under the pointer.
		m.pointer.clear()
		return m, m.layoutPanes()

	case FolderEmailsFetchedMsg:
		// Ignore stale responses for folders the user has navigated away from
		if msg.FolderName != m.currentFolder {
			return m, nil
		}
		m.inbox.loading = false
		m.inbox.isFetching = false
		m.inbox.isRefreshing = false
		m.inbox.SetEmails(msg.Emails, m.accounts)
		m.inbox.SetFolderName(msg.FolderName)
		return m, m.wrapInboxCmd(m.inbox.continueUnreadFetch())

	case FolderEmailsAppendedMsg:
		if msg.FolderName != m.currentFolder {
			return m, nil
		}
		m.inbox.pageDone()
		m.inbox.appendEmails(msg.AccountID, msg.Emails)
		return m, m.wrapInboxCmd(m.inbox.continueUnreadFetch())

	case UpdatePreviewMsg:
		// Stale update, ignore
		if msg.UID == m.previewedUID && m.previewPane != nil {
			return m, nil
		}
		m.previewedUID = msg.UID
		m.previewedAccountID = msg.AccountID
		// Will trigger fetch in main.go
		return m, nil

	case PreviewBodyFetchedMsg:
		// Stale fetch or no preview active
		if msg.UID != m.previewedUID || msg.AccountID != m.previewedAccountID {
			return m, nil
		}
		if msg.Err != nil {
			// The app shows the error; a preview that has arrived stays.
			if m.previewPane == nil {
				m.closeSplitPreview()
			}
			return m, nil
		}
		// Find email and create preview
		email := m.findEmailByUID(msg.UID, msg.AccountID)
		if email == nil {
			return m, nil
		}
		// Update email with body
		email.Body = msg.Body
		email.BodyMIMEType = msg.BodyMIMEType
		email.Attachments = msg.Attachments
		// Create the preview at the exact size and screen position of the
		// preview pane so its images line up with the text, framed by the
		// preview panel from its first layout.
		r := m.previewContentRect()
		m.previewPane = newFramedPreview(*email, r, m.previewEmailFrame(), m.disableImages)
		m.previewPane.SetDateFormat(m.inbox.dateFormat)
		m.previewPane.SetFolder(msg.Folder)
		m.previewPane.SetAutoLoadRemoteImages(m.autoLoadRemoteImages)
		// The new preview starts like an opened email: Init loads its
		// remote images when the user chose that.
		return m, m.previewPane.Init()
	}

	// Forward to inbox
	var cmd tea.Cmd
	_, cmd = m.inbox.Update(msg)

	// Intercept FetchMoreEmailsMsg from inbox and convert to folder-aware version
	if cmd != nil {
		wrappedCmd := m.wrapInboxCmd(cmd)
		return m, wrappedCmd
	}

	return m, cmd
}

// wrapInboxCmd intercepts messages from the inbox and adds folder context.
// Many inbox updates (most clicks, for one) return no command, so a nil cmd
// stays nil.
func (m *FolderInbox) wrapInboxCmd(cmd tea.Cmd) tea.Cmd {
	// Capture the folder now: the command runs later, on another goroutine,
	// by which time the user may have switched folders.
	return withFolderContext(cmd, m.currentFolder)
}

func withFolderContext(cmd tea.Cmd, folder string) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		switch inner := cmd().(type) {
		case FetchMoreEmailsMsg:
			return FetchFolderMoreEmailsMsg{
				Offset:     inner.Offset,
				AccountID:  inner.AccountID,
				FolderName: folder,
				Limit:      inner.Limit,
			}
		case RequestRefreshMsg:
			inner.FolderName = folder
			return inner
		case SearchRequestedMsg:
			inner.FolderName = folder
			return inner
		case DeleteEmailMsg:
			inner.Folder = cmp.Or(inner.Folder, folder)
			return inner
		case ArchiveEmailMsg:
			inner.Folder = cmp.Or(inner.Folder, folder)
			return inner
		case BatchDeleteEmailsMsg:
			inner.Folder = cmp.Or(inner.Folder, folder)
			return inner
		case BatchArchiveEmailsMsg:
			inner.Folder = cmp.Or(inner.Folder, folder)
			return inner
		case ViewEmailMsg:
			inner.Folder = cmp.Or(inner.Folder, folder)
			return inner
		case tea.BatchMsg:
			// The ALL tab requests more mail for each account in a batch.
			wrapped := make(tea.BatchMsg, 0, len(inner))
			for _, c := range inner {
				if c != nil {
					wrapped = append(wrapped, withFolderContext(c, folder))
				}
			}
			return wrapped
		default:
			return inner
		}
	}
}

func (m *FolderInbox) updateMoveOverlay(msg tea.Msg) (tea.Model, tea.Cmd) {
	kb := config.Keybinds
	if press := m.overlayHit.hintPress(msg); press != "" {
		return m, hintPressCmd(press)
	}
	switch action, idx := m.overlayHit.mouse(msg, m.moveTargetIdx, len(m.moveFolderChoices(m.moveAccountID))); action {
	case overlayMouseSelect:
		m.moveTargetIdx = idx
		return m, nil
	case overlayMouseActivate:
		m.moveTargetIdx = idx
		return m.updateMoveOverlay(tea.KeyPressMsg{Code: tea.KeyEnter})
	case overlayMouseDismiss:
		m.closeMoveOverlay()
		return m, nil
	case overlayMouseNone:
	}
	if msg, ok := msg.(tea.KeyPressMsg); ok {
		switch msg.String() {
		case kb.Global.Cancel:
			m.closeMoveOverlay()
			return m, nil
		case "up", kb.Global.NavUp:
			m.moveTargetIdx--
			if m.moveTargetIdx < 0 {
				m.moveTargetIdx = len(m.moveFolderChoices(m.moveAccountID)) - 1
			}
			return m, nil
		case keyDown, kb.Global.NavDown:
			m.moveTargetIdx++
			choices := m.moveFolderChoices(m.moveAccountID)
			if m.moveTargetIdx >= len(choices) {
				m.moveTargetIdx = 0
			}
			return m, nil
		case keyEnter:
			choices := m.moveFolderChoices(m.moveAccountID)
			if len(choices) > 0 && m.moveTargetIdx < len(choices) {
				destFolder := choices[m.moveTargetIdx]
				uids, accountID, sourceFolder := m.moveUIDs, m.moveAccountID, m.moveSourceFolder
				m.closeMoveOverlay()
				m.inbox.exitVisualMode()

				if len(uids) > 1 {
					return m, func() tea.Msg {
						return BatchMoveEmailsMsg{
							UIDs:         uids,
							AccountID:    accountID,
							SourceFolder: sourceFolder,
							DestFolder:   destFolder,
						}
					}
				}
				return m, func() tea.Msg {
					return MoveEmailToFolderMsg{
						UID:          uids[0],
						AccountID:    accountID,
						SourceFolder: sourceFolder,
						DestFolder:   destFolder,
					}
				}
			}
		}
	}
	return m, nil
}

func (m *FolderInbox) updateJumpOverlay(msg tea.Msg) (tea.Model, tea.Cmd) {
	kb := config.Keybinds
	if press := m.overlayHit.hintPress(msg); press != "" {
		return m, hintPressCmd(press)
	}
	switch action, idx := m.overlayHit.mouse(msg, m.jumpTargetIdx, len(m.getJumpList())); action {
	case overlayMouseSelect:
		m.jumpTargetIdx = idx
		return m, nil
	case overlayMouseActivate:
		m.jumpTargetIdx = idx
		m.jumpFilterInput.Blur()
		return m.updateJumpOverlay(tea.KeyPressMsg{Code: tea.KeyEnter})
	case overlayMouseDismiss:
		m.closeJumpOverlay()
		return m, nil
	case overlayMouseNone:
	}

	// If filter input is focused, route all keys to it
	if m.jumpFilterInput.Focused() {
		if msg, ok := msg.(tea.KeyPressMsg); ok {
			switch msg.String() {
			case keyEnter:
				// Enter exits filter mode and focuses back on list
				m.jumpFilterInput.Blur()
				return m, nil
			case kb.Global.Cancel:
				// Esc cancels the entire jump overlay
				m.closeJumpOverlay()
				return m, nil
			case "ctrl+v":
				return m, PasteClipboard
			}
		}
		// All other keys and pasted text go to the filter input
		before := m.jumpFilterInput.Value()
		var cmd tea.Cmd
		m.jumpFilterInput, cmd = m.jumpFilterInput.Update(msg)
		if m.jumpFilterInput.Value() != before {
			m.applyJumpFilter()
			m.jumpTargetIdx = 0
		}
		return m, cmd
	}

	// Filter input not focused - handle navigation
	if msg, ok := msg.(tea.KeyPressMsg); ok {
		switch msg.String() {
		case kb.Global.Cancel:
			m.closeJumpOverlay()
			return m, nil
		case kb.Inbox.Filter:
			// Start filtering - focus the input
			m.jumpFilterInput.Focus()
			return m, textinput.Blink
		case "up", kb.Global.NavUp:
			list := m.getJumpList()
			if len(list) > 0 {
				m.jumpTargetIdx--
				if m.jumpTargetIdx < 0 {
					m.jumpTargetIdx = len(list) - 1
				}
			}
			return m, nil
		case keyDown, kb.Global.NavDown:
			list := m.getJumpList()
			if len(list) > 0 {
				m.jumpTargetIdx++
				if m.jumpTargetIdx >= len(list) {
					m.jumpTargetIdx = 0
				}
			}
			return m, nil
		case keyEnter:
			list := m.getJumpList()
			if len(list) > 0 && m.jumpTargetIdx < len(list) {
				m.activeFolderIdx = list[m.jumpTargetIdx]
				m.closeJumpOverlay()
				return m, m.switchFolder()
			}
		}
	}
	return m, nil
}

// applyJumpFilter filters the folder list based on the current filter string
func (m *FolderInbox) applyJumpFilter() {
	query := strings.ToLower(m.jumpFilterInput.Value())
	if query == "" {
		m.jumpFiltered = nil
		return
	}

	m.jumpFiltered = m.jumpFiltered[:0]
	for i, folder := range m.folders {
		if strings.Contains(strings.ToLower(folder), query) {
			m.jumpFiltered = append(m.jumpFiltered, i)
		}
	}
}

// getJumpList returns the indices of the folders the jump overlay lists:
// those matching the filter while there is one (possibly none), else all.
func (m *FolderInbox) getJumpList() []int {
	if m.jumpFilterInput.Value() != "" {
		return m.jumpFiltered
	}
	// Return indices for all folders
	all := make([]int, len(m.folders))
	for i := range m.folders {
		all[i] = i
	}
	return all
}

// jumpNames returns the folders the jump overlay lists (see getJumpList).
func (m *FolderInbox) jumpNames() []string {
	indices := m.getJumpList()
	names := make([]string, len(indices))
	for i, folderIdx := range indices {
		names[i] = m.folders[folderIdx]
	}
	return names
}

// moveFolderChoices returns the folders of the account the emails to move
// belong to, except the current one. On the ALL tab m.folders lists the
// folders of every account, which the emails' account may not have.
func (m *FolderInbox) moveFolderChoices(accountID string) []string {
	folders, ok := m.accountFolders[accountID]
	if !ok {
		folders = m.folders
	}
	var choices []string
	for _, f := range sortFolders(folders) {
		if f != m.currentFolder {
			choices = append(choices, f)
		}
	}
	return choices
}

// closeMoveOverlay closes the move overlay.
func (m *FolderInbox) closeMoveOverlay() {
	m.movingEmail = false
	m.clearHover()
}

// closeJumpOverlay closes the jump overlay and drops its filter.
func (m *FolderInbox) closeJumpOverlay() {
	m.jumpingToFolder = false
	m.jumpFilterInput.Blur()
	m.jumpFilterInput.SetValue("")
	m.jumpFiltered = nil
	m.clearHover()
}

// clearHover forgets the pointer, here and in the inbox, when what was under
// it moved or got covered: an overlay opened or closed, the folder changed.
func (m *FolderInbox) clearHover() {
	m.pointer.clear()
	m.inbox.pointer.clear()
}

func (m *FolderInbox) switchFolder() tea.Cmd {
	if m.activeFolderIdx >= 0 && m.activeFolderIdx < len(m.folders) {
		m.clearHover()
		prevFolder := m.currentFolder
		m.currentFolder = m.folders[m.activeFolderIdx]
		m.inbox.leaveFolder()
		if m.previewPane == nil && m.hasSplit() {
			// Still loading, and the body of another folder's email is
			// not shown once it arrives.
			m.closeSplitPreview()
		}
		m.inbox.loading = true
		// Clear current emails while loading, before the new name lists them.
		m.inbox.SetEmails(nil, m.accounts)
		m.inbox.SetFolderName(m.currentFolder)
		folder := m.currentFolder
		return func() tea.Msg {
			return SwitchFolderMsg{FolderName: folder, PreviousFolder: prevFolder}
		}
	}
	return nil
}

// followAccountTab lists the folders of the newly selected account tab and,
// when the current folder is not among them, opens the first one.
func (m *FolderInbox) followAccountTab() tea.Cmd {
	m.showFolders()
	if m.activeFolderIdx >= 0 {
		return nil
	}
	m.activeFolderIdx = 0
	return m.switchFolder()
}

// SetFolders updates the folders of all accounts together.
func (m *FolderInbox) SetFolders(folders []string) {
	m.changeFolders(func() { m.allFolders = folders })
}

// SetAccountFolders updates the folders of one account, which its tab
// lists instead of those of all accounts.
func (m *FolderInbox) SetAccountFolders(accountID string, folders []string) {
	if m.accountFolders == nil {
		m.accountFolders = make(map[string][]string)
	}
	m.changeFolders(func() { m.accountFolders[accountID] = folders })
}

// GetAccountFolders returns the folders of one account, none while they are
// not known.
func (m *FolderInbox) GetAccountFolders(accountID string) []string {
	return m.accountFolders[accountID]
}

// changeFolders makes a change to the folders and lists them. The jump and the
// move box only know the row of the folder selected in them, so it selects that
// folder again. When it is gone the move box closes: the mail must not go to
// another one.
func (m *FolderInbox) changeFolders(change func()) {
	selected := func(names []string, row int) string {
		if row < len(names) {
			return names[row]
		}
		return ""
	}
	jump := selected(m.jumpNames(), m.jumpTargetIdx)
	move := selected(m.moveFolderChoices(m.moveAccountID), m.moveTargetIdx)

	change()
	m.showFolders()

	m.applyJumpFilter()
	m.jumpTargetIdx = max(0, slices.Index(m.jumpNames(), jump))
	if row := slices.Index(m.moveFolderChoices(m.moveAccountID), move); row >= 0 {
		m.moveTargetIdx = row
	} else if m.movingEmail {
		m.closeMoveOverlay()
	}
}

// showFolders lists the selected account tab's folders, or all accounts'
// on the ALL tab and for an account whose folders are not known yet. A
// current folder that is not among them stays open, with none marked in the
// sidebar: its emails are still listed, and their UIDs mean others elsewhere.
func (m *FolderInbox) showFolders() {
	folders, ok := m.accountFolders[m.inbox.currentAccountID]
	if !ok {
		folders = m.allFolders
	}
	m.folders = sortFolders(folders)
	m.activeFolderIdx = slices.Index(m.folders, m.currentFolder)
	m.ensureActiveFolderVisible()
}

func (m *FolderInbox) SetUnreadCounts(counts map[string]int) {
	m.unread = counts
}

func (m *FolderInbox) DecrementUnreadCount(folder string) {
	if m.unread == nil {
		return
	}
	if m.unread[folder] > 0 {
		m.unread[folder]--
	}
}

// IncrementUnreadCount increases the unread counter for a folder. It is used to
// restore the counter when a delete/archive action is undone.
func (m *FolderInbox) IncrementUnreadCount(folder string) {
	if m.unread == nil {
		m.unread = make(map[string]int)
	}
	m.unread[folder]++
}

// SetEmails updates the inbox emails.
func (m *FolderInbox) SetEmails(emails []fetcher.Email, accounts []config.Account) {
	m.accounts = accounts
	m.inbox.SetEmails(emails, accounts)
}

// MarkEmailAsRead updates the visible list and fills the unread-only view if
// reading this message left too few rows.
func (m *FolderInbox) MarkEmailAsRead(uid uint32, accountID string) tea.Cmd {
	m.inbox.MarkEmailAsRead(uid, accountID)
	return m.wrapInboxCmd(m.inbox.continueUnreadFetch())
}

// ContinueUnreadFetch requests another page when the active unread-only list
// is still short after loading a folder from the cache or server.
func (m *FolderInbox) ContinueUnreadFetch() tea.Cmd {
	return m.wrapInboxCmd(m.inbox.continueUnreadFetch())
}

// GetCurrentFolder returns the currently selected folder name.
func (m *FolderInbox) GetCurrentFolder() string {
	return m.currentFolder
}

// IsJumpFilterActive reports whether the folder-jump filter input has focus
// and is taking typed text.
func (m *FolderInbox) IsJumpFilterActive() bool {
	return m.jumpingToFolder && m.jumpFilterInput.Focused()
}

// TakesText implements TextTaker.
func (m *FolderInbox) TakesText() bool { return m.inbox.TakesText() || m.IsJumpFilterActive() }

// HasSplitPreview reports whether the split preview pane is currently open.
func (m *FolderInbox) HasSplitPreview() bool {
	return m.previewPane != nil
}

// GetPreviewPane returns the split preview EmailView, or nil when no preview
// is open.
func (m *FolderInbox) GetPreviewPane() *EmailView {
	return m.previewPane
}

// GetInbox returns the embedded inbox.
func (m *FolderInbox) GetInbox() *Inbox {
	return m.inbox
}

// GetAccounts returns the accounts.
func (m *FolderInbox) GetAccounts() []config.Account {
	return m.accounts
}

// RemoveEmails takes emails of folder off the list, if it shows that folder,
// and closes the split preview if it shows one of them: a key pressed there
// would act on it again. The preview stays open while the user looks at
// other folders, so the two need not show the same one.
func (m *FolderInbox) RemoveEmails(folder string, uids []uint32, accountID string) {
	if folder == m.currentFolder {
		m.inbox.RemoveEmails(uids, accountID)
	}
	previewFolder := m.currentFolder
	if m.previewPane != nil {
		previewFolder = m.previewPane.GetFolder()
	}
	if folder == previewFolder && accountID == m.previewedAccountID && slices.Contains(uids, m.previewedUID) {
		m.closeSplitPreview()
	}
}

// RestoreHits lists emails that RemoveEmails removed among the results of a
// search again. The folder's own list gets them back through SetEmails.
func (m *FolderInbox) RestoreHits(uids []uint32, accountID string) {
	for _, uid := range uids {
		delete(m.inbox.removedHits, inboxEmailID(fetcher.Email{UID: uid, AccountID: accountID}))
	}
	m.inbox.updateList()
}

// footerContext is what the folder screen adds to the inbox's footer (see
// inboxFooterContext): the next-folder key while the sidebar shows more
// than one folder, the pane keys while a split preview is open (its focus
// keys act only once the preview has arrived), and no keys at all while the
// move or jump overlay lists its own.
func (m *FolderInbox) footerContext() inboxFooterContext {
	preview := m.previewPane != nil
	return inboxFooterContext{
		folders:        m.effectiveSidebarWidth() > 0 && len(m.folders) > 1,
		preview:        preview,
		previewFocused: preview && m.focusedPane == FocusPreview,
		split:          m.hasSplit(),
		overlay:        m.movingEmail || m.jumpingToFolder,
	}
}

// SetLoadingEmails sets the loading state.
func (m *FolderInbox) SetLoadingEmails(loading bool) {
	m.inbox.loading = loading
	m.inbox.isFetching = loading
}

// SetRefreshing sets the refreshing state (used when user presses "r").
func (m *FolderInbox) SetRefreshing(refreshing bool) {
	m.inbox.isRefreshing = refreshing
}

// GetFolders returns the current folder list.
func (m *FolderInbox) GetFolders() []string {
	return m.folders
}

// paneRect is a rectangle of screen cells.
type paneRect struct {
	x, y, w, h int
}

func (r paneRect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// hasSplit reports whether the split preview (or its loading placeholder) is shown.
func (m *FolderInbox) hasSplit() bool {
	return m.previewPane != nil || m.previewedUID != 0
}

// CancelCloses reports whether the cancel key closes or ends something on the
// mail screen, rather than leave it.
func (m *FolderInbox) CancelCloses() bool {
	return m.movingEmail || m.jumpingToFolder || m.hasSplit() || m.inbox.CancelCloses()
}

// contentRect is the area right of the sidebar.
func (m *FolderInbox) contentRect() paneRect {
	s := m.effectiveSidebarWidth()
	return paneRect{x: s, y: 0, w: max(1, m.width-s), h: m.availableHeight()}
}

// inboxPaneRect is the area of the email list.
func (m *FolderInbox) inboxPaneRect() paneRect {
	c := m.contentRect()
	if !m.hasSplit() {
		return c
	}
	if m.isVerticalSplit() {
		return paneRect{x: c.x, y: c.y, w: c.w, h: splitFirstPaneSize(c.h, 5)}
	}
	return paneRect{x: c.x, y: c.y, w: splitFirstPaneSize(c.w, 30), h: c.h}
}

// previewPaneRect is the whole preview pane, including its separator border.
func (m *FolderInbox) previewPaneRect() paneRect {
	c := m.contentRect()
	in := m.inboxPaneRect()
	if m.isVerticalSplit() {
		return paneRect{x: c.x, y: c.y + in.h, w: c.w, h: max(1, c.h-in.h)}
	}
	return paneRect{x: c.x + in.w, y: c.y, w: max(1, c.w-in.w), h: c.h}
}

// splitFirstPaneSize returns the size of the first (inbox) pane of a split
// that is total cells long: 40%, but at least minPane, leaving the second
// pane at least minPane too when possible.
func splitFirstPaneSize(total, minPane int) int {
	size := max(total*2/5, minPane)
	if total-size < minPane {
		size = total / 2
	}
	return max(1, min(size, total-1))
}

// layoutPanes sizes the inbox and preview to the current layout. It returns
// the preview's follow-up command, if any (remote image reloads). The
// sidebar shows the active folder again only when its rows changed: the
// panes are laid out again at the same size too (opening an email in the
// preview), which must not undo the wheel's scrolling.
func (m *FolderInbox) layoutPanes() tea.Cmd {
	in := m.inboxPaneRect()
	m.inbox.SetSize(in.w, in.h)
	if rows := m.sidebarFolderRows(); rows != m.sidebarRows {
		m.sidebarRows = rows
		m.ensureActiveFolderVisible()
	}
	if m.previewPane == nil {
		return nil
	}
	r := m.previewContentRect()
	m.previewPane.SetColumnOffset(r.x)
	m.previewPane.SetRowOffset(r.y)
	m.previewPane.setFrame(m.previewEmailFrame())
	if r.w == m.previewPane.width && r.h == m.previewPane.height {
		return nil
	}
	_, cmd := m.previewPane.Update(tea.WindowSizeMsg{Width: r.w, Height: r.h})
	return cmd
}

// followLayout lays the panes out again when the layout changed without a
// resize: a plugin showed or hid the footer or the sidebar, which resizes
// or moves the inbox and the preview. On the frames without such a change
// it only compares sizes. View calls it and cannot send the preview's
// follow-up command (its remote images reloading at the new size), so it
// keeps that for the next Update.
func (m *FolderInbox) followLayout() {
	if m.width <= 0 || m.height <= 0 || !m.layoutStale() {
		return
	}
	// The layout moved under the pointer.
	m.clearHover()
	m.layoutCmd = tea.Batch(m.layoutCmd, m.layoutPanes())
}

// layoutStale reports whether the inbox or the preview is sized or placed
// for another layout than the current one.
func (m *FolderInbox) layoutStale() bool {
	in := m.inboxPaneRect()
	if m.inbox.width != in.w || m.inbox.height != in.h {
		return true
	}
	if m.previewPane == nil {
		return false
	}
	r, v := m.previewContentRect(), m.previewPane
	return v.columnOffset != r.x || v.rowOffset != r.y || v.width != r.w || v.height != r.h
}

// VisibleImages reports the preview's out-of-band images. Images are hidden
// while an overlay is drawn on top of the preview. The app places them
// before it draws, and the panel's title may have come or gone since the
// last frame (a plugin hid the header, the previewed email left the loaded
// mail), which moves the body: the preview hears how the panel frames it
// first, as it does when it is drawn.
func (m *FolderInbox) VisibleImages() []ScreenImage {
	if m.previewPane == nil || m.movingEmail || m.jumpingToFolder || m.inbox.IsSearchOverlayOpen() {
		return nil
	}
	m.previewPane.setFrame(m.previewEmailFrame())
	return m.previewPane.VisibleImages()
}

// OpenSplitPreview opens the split preview pane for a specific email.
// email may be non-nil for hits coming from search results (which are not in
// m.inbox.allEmails); when set, it is used as a fallback by findEmailByUID
// so the preview can render without a follow-up lookup.
func (m *FolderInbox) OpenSplitPreview(uid uint32, accountID string, email *fetcher.Email) {
	m.previewPane = nil // Will be created when body arrives
	m.previewedUID = uid
	m.previewedAccountID = accountID
	m.previewSearchEmail = email
	m.focusedPane = FocusPreview
	m.layoutPanes()
}

// closeSplitPreview closes the preview pane and returns to inbox-only
func (m *FolderInbox) closeSplitPreview() {
	m.previewPane = nil
	m.previewedUID = 0
	m.previewedAccountID = ""
	m.previewSearchEmail = nil
	m.focusedPane = FocusInbox
	m.layoutPanes()
}

// findEmailByUID finds email in inbox by UID and account ID. Falls back to
// the email handed in by OpenSplitPreview so search hits that are not in
// allEmails (cross-folder or uncached) still render in the preview pane.
func (m *FolderInbox) findEmailByUID(uid uint32, accountID string) *fetcher.Email {
	for i := range m.inbox.allEmails {
		if m.inbox.allEmails[i].UID == uid && m.inbox.allEmails[i].AccountID == accountID {
			return &m.inbox.allEmails[i]
		}
	}
	if m.previewSearchEmail != nil &&
		m.previewSearchEmail.UID == uid &&
		m.previewSearchEmail.AccountID == accountID {
		return m.previewSearchEmail
	}
	return nil
}

// effectiveSidebarWidth returns the width consumed by the sidebar (including
// its right border and padding) when visible, or 0 when a plugin has hidden it
// via matcha.ui.set_visible("sidebar", false). All width-calculation methods
// call this so the inbox and preview panes expand to fill the freed space.
func (m *FolderInbox) effectiveSidebarWidth() int {
	if !isUIVisible("sidebar") {
		return 0
	}
	// Leave the inbox some room on very narrow terminals.
	if m.width > 0 && m.width < sidebarWidth+20 {
		return 0
	}
	return sidebarWidth
}

// availableHeight returns the number of rows the panes take: all but the
// key-hint footer's row at the bottom, which a plugin may hide.
func (m *FolderInbox) availableHeight() int {
	if isUIVisible("status_bar") {
		return max(1, m.height-1)
	}
	return max(1, m.height)
}

// fitBox pads or truncates s so that it is exactly width cells wide and
// height lines tall. It keeps panes from pushing their neighbours around.
func fitBox(s string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		w := ansi.StringWidth(line)
		if w > width {
			lines[i] = ansi.Truncate(line, width, "")
			w = ansi.StringWidth(lines[i])
		}
		if w < width {
			lines[i] += strings.Repeat(" ", width-w)
		}
	}
	blank := strings.Repeat(" ", width)
	for len(lines) < height {
		lines = append(lines, blank)
	}
	return strings.Join(lines, "\n")
}
