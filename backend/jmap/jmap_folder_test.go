package jmap

import (
	"testing"

	jmapclient "git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/mailbox"
)

func TestFolderName(t *testing.T) {
	byID := map[jmapclient.ID]*mailbox.Mailbox{
		"inbox":    {Name: "Inbox", Role: mailbox.RoleInbox},
		"receipts": {Name: "Receipts", ParentID: "inbox"},
		"work":     {Name: "Work"},
		"projects": {Name: "Projects", ParentID: "work"},
		"done":     {Name: "Done", ParentID: "projects"},
		"orphan":   {Name: "Orphan", ParentID: "gone"},
	}
	for id, want := range map[jmapclient.ID]string{
		"inbox":    "INBOX",
		"receipts": "INBOX/Receipts",
		"work":     "Work",
		"done":     "Work/Projects/Done",
		"orphan":   "Orphan",
	} {
		if got := folderName(byID[id], byID); got != want {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
}

func TestFolderNameSurvivesALoopOfParents(t *testing.T) {
	byID := map[jmapclient.ID]*mailbox.Mailbox{
		"a": {Name: "A", ParentID: "b"},
		"b": {Name: "B", ParentID: "a"},
	}
	if got := folderName(byID["a"], byID); got != "B/A" {
		t.Errorf("got %q, want B/A", got)
	}
}
