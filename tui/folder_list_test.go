package tui

import (
	"testing"

	"github.com/floatpane/matcha/config"
)

// TestNewFolderListKeepsTheChosenFolder: the jump and the move box used to keep
// the row of the chosen folder, on which a new list may have another one.
func TestNewFolderListKeepsTheChosenFolder(t *testing.T) {
	kb := config.Keybinds
	before, after := []string{"INBOX", "Archive", "Work"}, []string{"INBOX", "Archive", "Bills", "Work"}
	open := func(t *testing.T, keys ...string) *FolderInbox {
		t.Helper()
		fi := newLayoutFolderInbox(t, before, []config.Account{{ID: "a1"}}, layoutTestEmails(2, "a1"), 100, 30)
		fi.SetAccountFolders("a1", before)
		if keys[0] == "" {
			fi.Update(JumpToFolderMsg{})
			keys = keys[1:]
		}
		for _, key := range keys {
			fi.Update(pressKey(t, key))
		}
		return fi
	}
	arrive := func(fi *FolderInbox, folders []string) {
		fi.SetFolders(folders)
		fi.SetAccountFolders("a1", folders)
		fi.View()
	}

	for name, keys := range map[string][]string{
		"jump, selected": {"", "j", "j"},
		"jump, filtered": {"", kb.Inbox.Filter, "w", "o", keyEnter},
	} {
		t.Run(name, func(t *testing.T) {
			fi := open(t, keys...)
			arrive(fi, after)
			fi.Update(pressKey(t, keyEnter))
			if got := fi.GetCurrentFolder(); got != "Work" {
				t.Errorf("jumped to %q, want Work", got)
			}
		})
	}

	t.Run("jump, filtered folder gone", func(t *testing.T) {
		fi := open(t, "", kb.Inbox.Filter, "w", "o")
		arrive(fi, before[:2]) // used to panic
		if got := fi.jumpNames(); len(got) != 0 {
			t.Errorf("the filter lists %q, want nothing", got)
		}
	})

	t.Run("move", func(t *testing.T) {
		fi := open(t, kb.Folder.Move, "j")
		arrive(fi, after)
		_, cmd := fi.Update(pressKey(t, keyEnter))
		if msg, ok := cmd().(MoveEmailToFolderMsg); !ok || msg.DestFolder != "Work" {
			t.Errorf("got %+v, want a move to Work", msg)
		}
	})

	t.Run("move, folder gone", func(t *testing.T) {
		fi := open(t, kb.Folder.Move, "j")
		arrive(fi, before[:2])
		if fi.movingEmail {
			t.Error("the box is still open, on another folder")
		}
	})
}
