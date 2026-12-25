package fetcher

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/floatpane/matcha/config"
)

// folderReplies makes a moveServer answer for folders that change.
type folderReplies struct {
	mu        sync.Mutex
	list      []string
	marked    []string // the list when the client asks which folder is which
	namespace string
	missing   string // does not exist until it is created
	refusal   string // of mail for the missing folder, unless it is TRYCREATE
	readOnly  bool   // creating it fails
}

func (f *folderReplies) reply(cmd string) ([]string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch verb, _, _ := strings.Cut(strings.TrimPrefix(cmd, "UID "), " "); verb {
	case "LIST":
		list := f.list
		if strings.Contains(cmd, "RETURN (SPECIAL-USE)") {
			list = f.marked
		}
		lines := make([]string, 0, len(list))
		for _, folder := range list {
			lines = append(lines, "LIST "+folder)
		}
		return lines, "OK LIST completed"
	case "NAMESPACE":
		return []string{"NAMESPACE " + f.namespace}, "OK NAMESPACE completed"
	case "CREATE":
		if f.readOnly {
			return nil, "NO [NOPERM] not allowed"
		}
		if cmd == `CREATE "`+f.missing+`"` {
			f.missing = ""
		}
	case "COPY", "MOVE", "APPEND":
		if f.missing != "" && strings.Contains(cmd, `"`+f.missing+`"`) {
			return nil, cmp.Or(f.refusal, "NO [TRYCREATE] no such folder")
		}
	}
	return nil, ""
}

func (f *folderReplies) set(list []string, missing string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list, f.missing = list, missing
}

// folderCommands returns the commands that name a folder, except SELECT.
func (s *moveServer) folderCommands(t *testing.T) []string {
	return slices.DeleteFunc(s.commands(t), func(cmd string) bool {
		verb, _, _ := strings.Cut(strings.TrimPrefix(cmd, "UID "), " ")
		return !slices.Contains([]string{"LIST", "CREATE", "MOVE", "COPY", "APPEND"}, verb)
	})
}

// TestSpecialFolderIsFoundByItsUsualName: where the server does not mark the
// folders, only one called exactly "Trash" or "Archive" was used, so deleting
// and archiving failed on all others.
func TestSpecialFolderIsFoundByItsUsualName(t *testing.T) {
	for name, tc := range map[string]struct {
		attr     imap.MailboxAttr
		fallback string
		list     []string
		want     string
	}{
		"below INBOX":             {imap.MailboxAttrTrash, "Trash", []string{`() "." "INBOX"`, `() "." "INBOX.Trash"`}, "INBOX.Trash"},
		"Exchange":                {imap.MailboxAttrTrash, "Trash", []string{`() "/" "Deleted Items"`}, "Deleted Items"},
		"Apple":                   {imap.MailboxAttrTrash, "Trash", []string{`() "/" "Deleted Messages"`}, "Deleted Messages"},
		"Gmail in Britain":        {imap.MailboxAttrTrash, "[Gmail]/Trash", []string{`(\Noselect) "/" "[Google Mail]"`, `() "/" "[Google Mail]/Bin"`}, "[Google Mail]/Bin"},
		"any case":                {imap.MailboxAttrArchive, "Archive", []string{`() NIL "ARCHIVES"`}, "ARCHIVES"},
		"sent":                    {imap.MailboxAttrSent, "Sent", []string{`() "/" "INBOX/Sent Items"`}, "INBOX/Sent Items"},
		"the marked one first":    {imap.MailboxAttrTrash, "Trash", []string{`(\Trash) "/" "Papierkorb"`, `() "/" "Trash"`}, "Papierkorb"},
		"the provider's own name": {imap.MailboxAttrTrash, "Deleted Items", []string{`() "/" "Trash"`, `() "/" "Deleted Items"`, `() "/" "Bin"`}, "Deleted Items"},
		"the exact name first":    {imap.MailboxAttrSent, "Sent", []string{`() "/" "INBOX/Sent"`, `() "/" "Sent"`, `() "/" "sent"`}, "Sent"},
		"the top level first":     {imap.MailboxAttrTrash, "Trash", []string{`() "/" "INBOX/Bin"`, `() "/" "Bin"`, `() "/" "[Old]/Bin"`}, "Bin"},
		"not another user's":      {imap.MailboxAttrTrash, "Trash", []string{`() "." "user.ann.Trash"`, `() "." "Work.Trash"`}, "Trash"},
		"not a mere container":    {imap.MailboxAttrArchive, "Archive", []string{`(\Noselect) "/" "Archives"`, `() "/" "Archives/2026"`}, "Archive"},
	} {
		t.Run(name, func(t *testing.T) {
			account := startMoveIMAPServer(t, &moveServer{list: tc.list})
			c, err := connectWithOptions(account, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if got, _ := getMailboxByAttr(c, tc.attr, tc.fallback); got != tc.want {
				t.Errorf("found %q, want %q", got, tc.want)
			}
		})
	}
}

// TestServerIsAskedForSpecialFolders: a server with SPECIAL-USE may leave out
// which folder is the trash unless it is asked (RFC 6154). The others are not
// asked, as they need not know the question.
func TestServerIsAskedForSpecialFolders(t *testing.T) {
	folders := &folderReplies{
		list:   []string{`() "/" "Papierkorb"`},
		marked: []string{`(\Trash) "/" "Papierkorb"`},
	}
	srv := &moveServer{caps: "MOVE UIDPLUS SPECIAL-USE LIST-EXTENDED", reply: folders.reply}
	account := startMoveIMAPServer(t, srv)
	if err := DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{5}); err != nil {
		t.Fatal(err)
	}
	assertSequence(t, srv.folderCommands(t), "LIST", `UID MOVE 5 "PAPIERKORB"`)
}

var specialFolderActions = map[string]func(*config.Account) error{
	"INBOX.Trash": func(a *config.Account) error {
		return DeleteEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5})
	},
	"INBOX.Archive": func(a *config.Account) error {
		return ArchiveEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5})
	},
	"INBOX.Sent": func(a *config.Account) error { return AppendToSentMailbox(a, []byte("Subject: hi\r\n\r\nbye\r\n")) },
}

// TestMissingSpecialFolderIsCreated: an account without a trash folder could
// not delete anything, nor save sent mail without a sent folder.
func TestMissingSpecialFolderIsCreated(t *testing.T) {
	for folder, action := range specialFolderActions {
		t.Run(folder, func(t *testing.T) {
			folders := &folderReplies{
				list:      []string{`() "." "INBOX"`},
				namespace: `(("INBOX." ".")) NIL NIL`, //nolint:dupword
				missing:   folder,
			}
			srv := &moveServer{caps: "MOVE UIDPLUS NAMESPACE", reply: folders.reply}
			account := startMoveIMAPServer(t, srv)
			for range 2 {
				if err := action(account); err != nil {
					t.Fatal(err)
				}
			}
			// The second time the folder is known.
			var got []string
			for _, cmd := range srv.folderCommands(t) {
				verb, _, _ := strings.Cut(strings.TrimPrefix(cmd, "UID "), " ")
				if verb != "LIST" && !strings.Contains(cmd, `"`+folder+`"`) {
					t.Errorf("%q does not go to %s", cmd, folder)
				}
				got = append(got, verb)
			}
			use := got[1]
			if want := []string{"LIST", use, "LIST", "CREATE", use, use}; !slices.Equal(got, want) {
				t.Errorf("commands = %q, want %q", got, want)
			}
		})
	}
}

// TestDeleteKeepsMailWhenThereIsNoTrash: mail must stay where it is when no
// trash folder can be created.
func TestDeleteKeepsMailWhenThereIsNoTrash(t *testing.T) {
	folders := &folderReplies{list: []string{`() "/" "INBOX"`}, missing: "Trash", readOnly: true}
	srv := &moveServer{caps: "UIDPLUS", reply: folders.reply}
	account := startMoveIMAPServer(t, srv)
	err := DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{5})
	if err == nil || !strings.Contains(err.Error(), "Trash") {
		t.Errorf("err = %v, want one that names the folder", err)
	}
	assertSequence(t, srv.mutations(t), "UID COPY")
}

// TestRenamedTrashIsLookedUpAgain: the remembered name is out of date once the
// folder is renamed elsewhere. It must not be created anew then.
func TestRenamedTrashIsLookedUpAgain(t *testing.T) {
	folders := &folderReplies{list: []string{`(\Trash) "/" "Trash"`}}
	srv := &moveServer{caps: "MOVE UIDPLUS", reply: folders.reply}
	account := startMoveIMAPServer(t, srv)
	for range 2 {
		if err := DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{5}); err != nil {
			t.Fatal(err)
		}
		folders.set([]string{`(\Trash) "/" "Papierkorb"`}, "Trash")
	}
	assertSequence(t, srv.folderCommands(t),
		"LIST", `UID MOVE 5 "TRASH"`,
		`UID MOVE 5 "TRASH"`, "LIST", `UID MOVE 5 "PAPIERKORB"`)
}

// TestGuessedFolderIsNotRemembered: some servers do not answer TRYCREATE for a
// folder that does not exist, so none is created. One that appears later must
// still be found.
func TestGuessedFolderIsNotRemembered(t *testing.T) {
	folders := &folderReplies{list: []string{`() "/" "INBOX"`}, missing: "Sent", refusal: "NO no such folder"}
	srv := &moveServer{reply: folders.reply}
	account := startMoveIMAPServer(t, srv)
	save := specialFolderActions["INBOX.Sent"]
	if err := save(account); err == nil {
		t.Error("saving to a folder that does not exist did not fail")
	}
	folders.set([]string{`() "/" "INBOX"`, `() "/" "Sent Items"`}, "Sent")
	if err := save(account); err != nil {
		t.Error(err)
	}
	assertSequence(t, srv.folderCommands(t), "LIST", `APPEND "SENT"`, "LIST", `APPEND "SENT ITEMS"`)
}

// TestArchiveIsReadWhereMailIsArchived: only Gmail archives to the folder that
// holds all mail, but every account read its archive there.
func TestArchiveIsReadWhereMailIsArchived(t *testing.T) {
	srv := &moveServer{list: []string{`(\Archive) "/" "Old"`, `(\All) "/" "Everything"`}}
	account := startMoveIMAPServer(t, srv)
	// What they return does not matter, only which folder they open.
	_, _ = FetchArchiveEmails(account, 10, 0)
	_, _, _, _ = FetchArchiveEmailBody(account, 5)
	_, _ = FetchArchiveAttachment(account, 5, "1", "")

	opened := slices.DeleteFunc(srv.commands(t), func(cmd string) bool { return !strings.HasPrefix(cmd, "SELECT ") })
	assertSequence(t, opened, `SELECT "OLD"`, `SELECT "OLD"`, `SELECT "OLD"`)
}

func folderNames(folders []Folder) []string {
	names := make([]string, 0, len(folders))
	for _, f := range folders {
		names = append(names, f.Name)
	}
	return names
}

// TestFoldersThatCannotBeOpenedAreLeftOut: "[Gmail]" only holds other folders,
// yet it was offered to open and to move mail to.
func TestFoldersThatCannotBeOpenedAreLeftOut(t *testing.T) {
	account := startMoveIMAPServer(t, &moveServer{list: []string{
		`(\HasNoChildren) "/" "INBOX"`,
		`(\HasChildren \Noselect) "/" "[Gmail]"`,
		`(\All) "/" "[Gmail]/All Mail"`,
		`(\NonExistent \HasChildren) "/" "Gone"`,
	}})
	folders, err := FetchFolders(account)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := folderNames(folders), []string{"INBOX", "[Gmail]/All Mail"}; !slices.Equal(got, want) {
		t.Errorf("folders = %q, want %q", got, want)
	}
}
