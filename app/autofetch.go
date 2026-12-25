package app

import (
	"log"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/internal/fetchcmd"
	"github.com/floatpane/matcha/tui"
)

const (
	// autoFetchIdle is how long the user must be idle before mail is fetched
	// on its own, so that the list does not change while they work with it.
	autoFetchIdle = 30 * time.Second
	// autoFetchCheck is how often to look whether mail is due.
	autoFetchCheck = 15 * time.Second
	// folderFreshFor is how long after a fetch a folder can be opened again
	// without another one.
	folderFreshFor = time.Minute
)

// wallClock is the time without its monotonic reading, which stands still
// while the computer sleeps. Tests replace it.
var wallClock = func() time.Time { return time.Now().Round(0) }

// fetchFolders fetches the folder lists and unread counts (a seam for tests).
var fetchFolders = fetchcmd.FetchFoldersCmd

// autoFetchMsg asks whether mail is due to be fetched.
type autoFetchMsg struct{ gen int }

// noteInput remembers when the user last did something.
func (m *Model) noteInput(msg tea.Msg) {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseMsg:
		m.lastInput = wallClock()
	}
}

func (m *Model) scheduleAutoFetch() tea.Cmd {
	gen := m.autoFetchGen
	return tea.Tick(autoFetchCheck, func(time.Time) tea.Msg { return autoFetchMsg{gen: gen} })
}

// autoFetch fetches the folder on screen, the inbox and the unread counts if
// the user is idle and they are older than the configured interval. It covers
// what new-mail notifications do not: other folders, mail read or removed
// elsewhere, and accounts whose server sends no notifications.
func (m *Model) autoFetch() tea.Cmd {
	interval := m.config.GetAutoFetchInterval()
	now := wallClock()
	if interval == 0 || now.Sub(m.lastInput) < autoFetchIdle {
		return nil
	}
	var cmds []tea.Cmd
	for _, folder := range []string{m.folderInbox.GetCurrentFolder(), emailstore.FolderInbox} {
		if now.Sub(m.fetchedAt[folder]) < interval {
			continue
		}
		if fetch := m.fetchFolder(folder); fetch != nil {
			m.fetchQuietly[folder] = true
			cmds = append(cmds, fetch)
		}
	}
	if len(cmds) > 0 {
		cmds = append(cmds, quietly(fetchFolders(m.config)))
	}
	return tea.Batch(cmds...)
}

// quietly drops an incomplete folder list instead of reporting the error: the
// user did not ask for it, and the list on screen is better.
func quietly(fetch tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		msg := fetch()
		if folders, ok := msg.(tui.FoldersFetchedMsg); ok && len(folders.Errors) > 0 {
			log.Printf("automatic fetch of the folders: %v", folders.Errors)
			return nil
		}
		return msg
	}
}
