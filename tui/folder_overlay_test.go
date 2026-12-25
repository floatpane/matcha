package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// TestOverlaysLeaveMessagesToTheScreen: what arrives while the move or the
// jump box is open used to be lost.
func TestOverlaysLeaveMessagesToTheScreen(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(3, "a1")
	for name, open := range map[string]tea.Msg{
		"move box": pressKey(t, config.Keybinds.Folder.Move),
		"jump box": JumpToFolderMsg{},
	} {
		t.Run(name, func(t *testing.T) {
			fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, accounts, emails[:2], 160, 30)
			fi.OpenSplitPreview(1, "a1", nil)
			fi.Update(open)

			fi.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
			fi.Update(FolderEmailsAppendedMsg{FolderName: "INBOX", AccountID: "a1", Emails: emails[2:]})
			fi.Update(PreviewBodyFetchedMsg{UID: 1, AccountID: "a1", Folder: "INBOX", Body: "the text", BodyMIMEType: "text/plain"})
			if !fi.movingEmail && !fi.jumpingToFolder {
				t.Fatal("a message closed the box")
			}
			fi.Update(pressKey(t, config.Keybinds.Global.Cancel))

			content := fi.View().Content
			assertFillsScreen(t, name, content, 120, 20)
			screen := ansi.Strip(content)
			if !strings.Contains(screen, "Sender 3") {
				t.Errorf("the page of older mail is missing:\n%s", screen)
			}
			if !strings.Contains(screen, "the text") {
				t.Errorf("the preview is missing:\n%s", screen)
			}
		})
	}
}

// TestJumpBoxReplacesTheMoveBox: the command palette can open one over the
// other.
func TestJumpBoxReplacesTheMoveBox(t *testing.T) {
	fi := openMoveOverlay(t, []string{"INBOX", "Archive"})
	fi.Update(JumpToFolderMsg{})
	if fi.movingEmail || !fi.jumpingToFolder {
		t.Fatalf("move box open: %v, jump box open: %v", fi.movingEmail, fi.jumpingToFolder)
	}
}

// TestFooterSaysWhatCancelCloses: visual mode and a preview that is still
// loading are what the key ends, not the mail screen.
func TestFooterSaysWhatCancelCloses(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, accounts, layoutTestEmails(3, "a1"), 120, 30)
	fi.Update(pressKey(t, config.Keybinds.Inbox.VisualMode))
	if got, want := footerText(fi.View().Content), footerHint("esc", "folder_inbox.hint_cancel"); !strings.HasSuffix(got, want) {
		t.Errorf("footer in visual mode: %q, want it to end with %q", got, want)
	}
	fi.OpenSplitPreview(1, "a1", nil)
	if got, want := footerText(fi.View().Content), footerHint("esc", "key_hints.close_preview"); !strings.HasSuffix(got, want) {
		t.Errorf("footer while the preview loads: %q, want it to end with %q", got, want)
	}
}
