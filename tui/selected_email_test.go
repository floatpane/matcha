package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// actedOn presses keys and returns the UIDs the last of them acts on.
func actedOn(t *testing.T, fi *FolderInbox, keys ...string) []uint32 {
	t.Helper()
	var cmd tea.Cmd
	for _, key := range keys {
		_, cmd = fi.Update(pressKey(t, key))
	}
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case DeleteEmailMsg:
		return []uint32{msg.UID}
	case BatchDeleteEmailsMsg:
		return msg.UIDs
	case MoveEmailToFolderMsg:
		return []uint32{msg.UID}
	case BatchMoveEmailsMsg:
		return msg.UIDs
	}
	return nil
}

// newMail returns emails with a newer one, UID 100, in front.
func newMail(emails []fetcher.Email) []fetcher.Email {
	arrived := emails[0]
	arrived.UID, arrived.Subject, arrived.MessageID, arrived.Date = 100, "Just arrived", "<new@example.com>", time.Now()
	return append([]fetcher.Email{arrived}, emails...)
}

// TestKeysHitTheEmailTheUserSees: the list used to keep the cursor and the
// picked range by row number, so mail that arrived made a key act on another
// email than the selected one.
func TestKeysHitTheEmailTheUserSees(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	kb := config.Keybinds
	for name, tc := range map[string]struct {
		before, after []string
		want          []uint32
	}{
		"selected email":           {[]string{"j"}, []string{kb.Inbox.Delete}, []uint32{2}},
		"email picked before":      {[]string{"j", kb.Inbox.VisualMode}, []string{kb.Inbox.Delete}, []uint32{2}},
		"range extended after":     {[]string{"j", kb.Inbox.VisualMode}, []string{"j", kb.Inbox.Delete}, []uint32{2, 3}},
		"range to the end":         {[]string{"j", kb.Inbox.VisualMode}, []string{"G", kb.Inbox.Delete}, []uint32{2, 3, 4}},
		"nothing chosen yet":       {nil, []string{kb.Inbox.Delete}, []uint32{100}},
		"one picked email, moved":  {[]string{"j", kb.Inbox.VisualMode}, []string{kb.Folder.Move, keyEnter}, []uint32{2}},
		"range, moved":             {[]string{kb.Inbox.VisualMode, "j"}, []string{kb.Folder.Move, keyEnter}, []uint32{1, 2}},
		"move box open meanwhile":  {[]string{"j", kb.Folder.Move}, []string{keyEnter}, []uint32{2}},
		"moved after another move": {[]string{kb.Folder.Move, keyEnter, "j", kb.Inbox.VisualMode}, []string{kb.Folder.Move, keyEnter}, []uint32{2}},
	} {
		t.Run(name, func(t *testing.T) {
			emails := layoutTestEmails(4, "a1")
			fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, accounts, emails, 120, 30)
			actedOn(t, fi, tc.before...)
			fi.SetEmails(newMail(emails), accounts)
			if got := actedOn(t, fi, tc.after...); !slices.Equal(got, tc.want) {
				t.Errorf("%q, new mail, %q acts on %v, want %v", tc.before, tc.after, got, tc.want)
			}
		})
	}
}

// TestDeletedEmailLeavesTheCursorOnTheNext is the one case in which the row
// counts: the selected email is gone.
func TestDeletedEmailLeavesTheCursorOnTheNext(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, accounts, layoutTestEmails(4, "a1"), 120, 30)
	actedOn(t, fi, "j")
	fi.GetInbox().RemoveEmails([]uint32{2}, "a1")
	if got := actedOn(t, fi, config.Keybinds.Inbox.Delete); !slices.Equal(got, []uint32{3}) {
		t.Fatalf("delete after the selected email went acts on %v, want 3", got)
	}
}

// TestPicksEndWhenTheirAnchorIsGone: without it the range could only be
// guessed.
func TestPicksEndWhenTheirAnchorIsGone(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, accounts, layoutTestEmails(4, "a1"), 120, 30)
	actedOn(t, fi, config.Keybinds.Inbox.VisualMode, "j")
	fi.GetInbox().RemoveEmails([]uint32{1}, "a1")
	if fi.inbox.visualMode || len(fi.inbox.selectedUIDs) != 0 {
		t.Fatalf("still picking %v", fi.inbox.selectionOrder)
	}
}

// TestFilterSurvivesRefresh: a refresh used to end the filter, so the rest of
// what the user typed ran as shortcuts, and a key acted on mail that the
// filter had hidden.
func TestFilterSurvivesRefresh(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(4, "a1")
	emails[1].Subject, emails[3].Subject = "Invoice May", "Invoice April"
	kb := config.Keybinds

	fi := newLayoutFolderInbox(t, []string{"INBOX"}, accounts, emails, 120, 30)
	for _, key := range []string{kb.Inbox.Filter, "i", "n", "v"} {
		fi.Update(pressKey(t, key))
	}
	fi.SetEmails(newMail(emails), accounts)
	if !fi.inbox.IsFiltering() {
		t.Fatal("the refresh ended the filter that was being typed")
	}
	if got := actedOn(t, fi, kb.Inbox.Delete); got != nil {
		t.Fatalf("a letter typed into the filter deleted %v", got)
	}
	if got := fi.inbox.list.FilterInput.Value(); got != "inv"+kb.Inbox.Delete {
		t.Fatalf("the filter holds %q", got)
	}

	fi = newLayoutFolderInbox(t, []string{"INBOX"}, accounts, emails, 120, 30)
	fi.inbox.list.SetFilterText("Invoice")
	if got := actedOn(t, fi, kb.Inbox.Delete); !slices.Equal(got, []uint32{2}) {
		t.Fatalf("delete in the filtered list acts on %v, want 2", got)
	}
	fi.inbox.RemoveEmails([]uint32{2}, "a1")
	if got := actedOn(t, fi, kb.Inbox.Delete); !slices.Equal(got, []uint32{4}) {
		t.Fatalf("the next delete acts on %v, want 4, the other email the filter shows", got)
	}
}

// TestFolderSwitchForgetsThePreviousFolder: UIDs are only unique within a
// folder, so nothing picked or found in one may be acted on in the next.
func TestFolderSwitchForgetsThePreviousFolder(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	kb := config.Keybinds
	for name, prepare := range map[string]func(*FolderInbox, []fetcher.Email){
		"picked emails": func(fi *FolderInbox, _ []fetcher.Email) {
			actedOn(t, fi, kb.Inbox.VisualMode, "j")
		},
		"search results": func(fi *FolderInbox, emails []fetcher.Email) {
			fi.Update(ApplySearchResultsMsg{Emails: emails[:2]})
		},
		"filter": func(fi *FolderInbox, _ []fetcher.Email) {
			fi.inbox.list.SetFilterText("number 1")
		},
		"refresh": func(fi *FolderInbox, _ []fetcher.Email) {
			fi.SetRefreshing(true)
		},
		"scrolled list": func(fi *FolderInbox, _ []fetcher.Email) {
			actedOn(t, fi, "j", "j")
		},
	} {
		t.Run(name, func(t *testing.T) {
			emails := layoutTestEmails(4, "a1")
			fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, accounts, emails, 120, 30)
			prepare(fi, emails)
			switchToFolder(t, fi, "Archive")
			archived := []fetcher.Email{{UID: 2, AccountID: "a1", Subject: "Archived"}, {UID: 1, AccountID: "a1", Subject: "Older"}}
			fi.SetEmails(archived, accounts)
			fi.SetLoadingEmails(false)
			view := ansi.Strip(fi.View().Content)
			if !strings.Contains(view, "Archived") || strings.Contains(view, "Subject number") || strings.Contains(view, "Refreshing") {
				t.Errorf("the next folder shows:\n%s", view)
			}
			if got := actedOn(t, fi, kb.Inbox.Delete); !slices.Equal(got, []uint32{2}) {
				t.Errorf("delete acts on %v, want 2, the first email", got)
			}
		})
	}
}

// TestRefreshKeepsTheRowsInPlace: mail that arrives above a scrolled list
// does not push the rows the user reads.
func TestRefreshKeepsTheRowsInPlace(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(60, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, accounts, emails, 120, 20)
	for range 30 {
		fi.Update(pressKey(t, "j"))
	}
	row := func() int {
		return slices.IndexFunc(strings.Split(ansi.Strip(fi.View().Content), "\n"), func(line string) bool {
			return strings.Contains(line, "Subject number 31 ")
		})
	}
	before := row()
	fi.SetEmails(newMail(emails), accounts)
	if after := row(); before < 0 || after != before {
		t.Fatalf("the selected email moved from line %d to %d", before, after)
	}
}
