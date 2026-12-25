package maildir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

// seenSuffix returns the on-disk suffix go-maildir appends for a message that
// carries only the Seen flag. Windows uses ';' instead of ':' because ':' is
// reserved in NTFS filenames.
func seenSuffix() string {
	if runtime.GOOS == "windows" {
		return ";2,S"
	}
	return ":2,S"
}

// makeMaildir creates a root + the named Maildir++ subfolders.
func makeMaildir(t *testing.T, subfolders ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, sub := range []string{"cur", "new", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	for _, folder := range subfolders {
		for _, sub := range []string{"cur", "new", "tmp"} {
			if err := os.MkdirAll(filepath.Join(root, folder, sub), 0o755); err != nil {
				t.Fatalf("mkdir subfolder %s/%s: %v", folder, sub, err)
			}
		}
	}
	return root
}

// dropMessage writes a fake delivered message into the new/ dir of a Maildir.
// The filename intentionally has no flag suffix (delivered state).
func dropMessage(t *testing.T, dir, key, subject, body string, deliveredAt time.Time) {
	t.Helper()
	contents := fmt.Sprintf(
		"From: alice@example.com\r\n"+
			"To: me@local\r\n"+
			"Subject: %s\r\n"+
			"Date: %s\r\n"+
			"Message-ID: <%s@local>\r\n"+
			"\r\n"+
			"%s\r\n",
		subject, deliveredAt.Format(time.RFC1123Z), key, body,
	)
	path := filepath.Join(dir, "new", key)
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write message: %v", err)
	}
	// Match deliveredAt so sort-by-mtime is deterministic.
	if err := os.Chtimes(path, deliveredAt, deliveredAt); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

func newProvider(t *testing.T, root string) *Provider {
	t.Helper()
	p, err := New(&config.Account{ID: "acct1", MaildirPath: root})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func TestNewRejectsMissingPath(t *testing.T) {
	if _, err := New(&config.Account{ID: "x"}); err == nil {
		t.Fatal("expected error for empty MaildirPath")
	}
	if _, err := New(&config.Account{ID: "x", MaildirPath: "/this/does/not/exist"}); err == nil {
		t.Fatal("expected error for nonexistent path")
	}
}

func TestFetchFoldersListsInboxAndSubfolders(t *testing.T) {
	root := makeMaildir(t, ".Sent", ".Archive")
	p := newProvider(t, root)

	folders, err := p.FetchFolders(context.Background())
	if err != nil {
		t.Fatalf("FetchFolders: %v", err)
	}

	names := make(map[string]bool, len(folders))
	for _, f := range folders {
		names[f.Name] = true
	}
	for _, want := range []string{"INBOX", "Sent", "Archive"} {
		if !names[want] {
			t.Errorf("expected folder %q in %v", want, names)
		}
	}
}

func TestFetchEmailsNewestFirst(t *testing.T) {
	root := makeMaildir(t)
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	dropMessage(t, root, "1700000000.older.host", "first", "old body", t0)
	dropMessage(t, root, "1700000100.newer.host", "second", "new body", t0.Add(time.Hour))

	p := newProvider(t, root)
	emails, err := p.FetchEmails(context.Background(), "INBOX", 50, 0)
	if err != nil {
		t.Fatalf("FetchEmails: %v", err)
	}
	if len(emails) != 2 {
		t.Fatalf("want 2 emails, got %d", len(emails))
	}
	if emails[0].Subject != "second" {
		t.Errorf("want newest first, got %q", emails[0].Subject)
	}
	if emails[1].Subject != "first" {
		t.Errorf("want oldest second, got %q", emails[1].Subject)
	}
	if emails[0].UID == 0 || emails[0].UID == emails[1].UID {
		t.Errorf("UIDs must be nonzero and distinct: %d vs %d", emails[0].UID, emails[1].UID)
	}
	if emails[0].IsRead {
		t.Error("freshly delivered message should not be read")
	}
}

func TestFetchEmailsRespectsLimitOffset(t *testing.T) {
	root := makeMaildir(t)
	base := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	for i := range 5 {
		key := fmt.Sprintf("1700000%03d.M%dP1.host", i, i)
		dropMessage(t, root, key, fmt.Sprintf("msg%d", i), "body", base.Add(time.Duration(i)*time.Minute))
	}

	p := newProvider(t, root)
	page, err := p.FetchEmails(context.Background(), "INBOX", 2, 1)
	if err != nil {
		t.Fatalf("FetchEmails: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("want 2, got %d", len(page))
	}
	if page[0].Subject != "msg3" || page[1].Subject != "msg2" {
		t.Errorf("want msg3,msg2 — got %q,%q", page[0].Subject, page[1].Subject)
	}
}

func TestMarkAsReadAddsSeenFlag(t *testing.T) {
	root := makeMaildir(t)
	dropMessage(t, root, "1700000000.x.host", "subj", "body", time.Now())

	p := newProvider(t, root)
	emails, err := p.FetchEmails(context.Background(), "INBOX", 10, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchEmails setup: %v / %d", err, len(emails))
	}

	if err := p.MarkAsRead(context.Background(), "INBOX", []uint32{emails[0].UID}); err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}

	curFiles, _ := os.ReadDir(filepath.Join(root, "cur"))
	if len(curFiles) != 1 {
		t.Fatalf("want 1 file in cur/, got %d", len(curFiles))
	}
	if !strings.HasSuffix(curFiles[0].Name(), seenSuffix()) {
		t.Errorf("want %s suffix, got %q", seenSuffix(), curFiles[0].Name())
	}

	emails, err = p.FetchEmails(context.Background(), "INBOX", 10, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchEmails post-flag: %v / %d", err, len(emails))
	}
	if !emails[0].IsRead {
		t.Error("email should report IsRead=true after MarkAsRead")
	}
}

func TestDeleteEmailRemovesFile(t *testing.T) {
	root := makeMaildir(t)
	dropMessage(t, root, "1700000000.del.host", "del", "body", time.Now())

	p := newProvider(t, root)
	emails, _ := p.FetchEmails(context.Background(), "INBOX", 10, 0)
	if len(emails) != 1 {
		t.Fatalf("setup: want 1 email, got %d", len(emails))
	}

	if err := p.DeleteEmail(context.Background(), "INBOX", emails[0].UID); err != nil {
		t.Fatalf("DeleteEmail: %v", err)
	}

	newFiles, _ := os.ReadDir(filepath.Join(root, "new"))
	curFiles, _ := os.ReadDir(filepath.Join(root, "cur"))
	if len(newFiles)+len(curFiles) != 0 {
		t.Errorf("expected no files left, got new=%d cur=%d", len(newFiles), len(curFiles))
	}
}

func TestMoveEmailRelocates(t *testing.T) {
	root := makeMaildir(t, ".Archive")
	dropMessage(t, root, "1700000000.mv.host", "mv", "body", time.Now())

	p := newProvider(t, root)
	emails, _ := p.FetchEmails(context.Background(), "INBOX", 10, 0)
	if len(emails) != 1 {
		t.Fatalf("setup: want 1 email, got %d", len(emails))
	}

	if err := p.MoveEmail(context.Background(), emails[0].UID, "INBOX", "Archive"); err != nil {
		t.Fatalf("MoveEmail: %v", err)
	}

	inboxFiles, _ := os.ReadDir(filepath.Join(root, "new"))
	if len(inboxFiles) != 0 {
		t.Errorf("expected INBOX empty, got %d files", len(inboxFiles))
	}
	archiveCur, _ := os.ReadDir(filepath.Join(root, ".Archive", "cur"))
	archiveNew, _ := os.ReadDir(filepath.Join(root, ".Archive", "new"))
	if len(archiveCur)+len(archiveNew) != 1 {
		t.Errorf("expected 1 file in .Archive, got cur=%d new=%d", len(archiveCur), len(archiveNew))
	}
}

func TestArchiveEmailRequiresArchiveFolder(t *testing.T) {
	root := makeMaildir(t) // no .Archive
	dropMessage(t, root, "1700000000.a.host", "a", "body", time.Now())

	p := newProvider(t, root)
	emails, _ := p.FetchEmails(context.Background(), "INBOX", 10, 0)
	err := p.ArchiveEmail(context.Background(), "INBOX", emails[0].UID)
	if !errors.Is(err, backend.ErrNotSupported) {
		t.Errorf("want ErrNotSupported, got %v", err)
	}
}

func TestSendEmailNotSupported(t *testing.T) {
	root := makeMaildir(t)
	p := newProvider(t, root)
	if err := p.SendEmail(context.Background(), &backend.OutgoingEmail{}); !errors.Is(err, backend.ErrNotSupported) {
		t.Errorf("want ErrNotSupported, got %v", err)
	}
}

func TestSearchFiltersBySubject(t *testing.T) {
	root := makeMaildir(t)
	t0 := time.Now()
	dropMessage(t, root, "k1.host", "alpha report", "x", t0)
	dropMessage(t, root, "k2.host", "beta notice", "y", t0)

	p := newProvider(t, root)
	results, err := p.Search(context.Background(), "INBOX", backend.SearchQuery{Subject: "alpha"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || !strings.Contains(results[0].Subject, "alpha") {
		t.Errorf("want one alpha result, got %+v", results)
	}
}

// TestSearchFindsPlainWordsAnywhere: a plain word was only looked for in the
// body.
func TestSearchFindsPlainWordsAnywhere(t *testing.T) {
	root := makeMaildir(t)
	t0 := time.Now()
	dropMessage(t, root, "k1.host", "alpha report", "numbers inside", t0)
	dropMessage(t, root, "k2.host", "beta notice", "the alpha numbers", t0.Add(time.Hour))
	p := newProvider(t, root)
	for query, want := range map[string]string{
		"alpha":          "beta notice,alpha report",
		"alpha report":   "alpha report",
		"ALICE beta":     "beta notice",
		"me@local":       "beta notice,alpha report",
		"body:alpha":     "beta notice",
		`"beta numbers"`: "",
	} {
		results, err := p.Search(context.Background(), "INBOX", backend.ParseSearchQuery(query))
		if err != nil {
			t.Fatal(err)
		}
		if got := joinedSubjects(results); got != want {
			t.Errorf("search %q found %q, want %q", query, got, want)
		}
	}
}

func TestSearchHonoursSizeAndLimit(t *testing.T) {
	root := makeMaildir(t)
	t0 := time.Now()
	dropMessage(t, root, "k1.host", "oldest", "x", t0.Add(-2*time.Hour))
	dropMessage(t, root, "k2.host", "large", strings.Repeat("x", 5000), t0.Add(-time.Hour))
	dropMessage(t, root, "k3.host", "newest", "x", t0)
	p := newProvider(t, root)
	for want, query := range map[string]backend.SearchQuery{
		"large":        {LargerThan: 5000},
		"newest,large": {Limit: 2},
	} {
		results, err := p.Search(context.Background(), "INBOX", query)
		if err != nil {
			t.Fatal(err)
		}
		if got := joinedSubjects(results); got != want {
			t.Errorf("search %+v found %q, want %q", query, got, want)
		}
	}
}

func joinedSubjects(emails []backend.Email) string {
	list := make([]string, len(emails))
	for i, e := range emails {
		list[i] = e.Subject
	}
	return strings.Join(list, ",")
}

func TestCapabilitiesReflectsArchivePresence(t *testing.T) {
	root := makeMaildir(t)
	pNoArchive := newProvider(t, root)
	if pNoArchive.Capabilities().CanArchive {
		t.Error("CanArchive should be false without .Archive subfolder")
	}

	rootWithArchive := makeMaildir(t, ".Archive")
	pArchive := newProvider(t, rootWithArchive)
	caps := pArchive.Capabilities()
	if !caps.CanArchive {
		t.Error("CanArchive should be true when .Archive exists")
	}
	if caps.CanSend {
		t.Error("CanSend must be false for Maildir")
	}
	if !caps.CanFetchFolders {
		t.Error("CanFetchFolders must be true")
	}
}

// makeNestedMaildir creates an mbsync/isync-style tree: the root has no
// cur/new/tmp of its own; each named subdirectory is a self-contained
// Maildir folder.
func makeNestedMaildir(t *testing.T, folders ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, folder := range folders {
		for _, sub := range []string{"cur", "new", "tmp"} {
			if err := os.MkdirAll(filepath.Join(root, folder, sub), 0o755); err != nil {
				t.Fatalf("mkdir %s/%s: %v", folder, sub, err)
			}
		}
	}
	return root
}

func folderNames(folders []backend.Folder) []string {
	names := make([]string, 0, len(folders))
	for _, f := range folders {
		names = append(names, f.Name)
	}
	return names
}

func subjects(emails []backend.Email) []string {
	out := make([]string, 0, len(emails))
	for _, e := range emails {
		out = append(out, e.Subject)
	}
	return out
}

// TestNestedLayoutOfMbsync uses the layout of mbsync's documentation: the
// inbox is called "Inbox", and folders can lie in directories that are no
// folders themselves.
func TestNestedLayoutOfMbsync(t *testing.T) {
	root := makeNestedMaildir(t, "Archive", "Inbox", "Inbox/Receipts", "[Gmail]/Sent Mail", "tmp")
	// Neither a folder nor worth reading.
	if err := os.MkdirAll(filepath.Join(root, ".notmuch", "hooks", "cur"), 0o755); err != nil {
		t.Fatal(err)
	}
	for folder, dir := range map[string]string{"INBOX": "Inbox", "INBOX/Receipts": "Inbox/Receipts", "[Gmail]/Sent Mail": "[Gmail]/Sent Mail"} {
		dropMessage(t, filepath.Join(root, filepath.FromSlash(dir)), "1700000000.a.host", "in "+folder, "body", time.Now())
	}
	p := newProvider(t, root)

	folders, err := p.FetchFolders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := folderNames(folders), []string{"INBOX", "Archive", "INBOX/Receipts", "[Gmail]/Sent Mail", "tmp"}; !slices.Equal(got, want) {
		t.Errorf("folders = %q, want %q", got, want)
	}
	for _, folder := range []string{"INBOX", "INBOX/Receipts", "[Gmail]/Sent Mail"} {
		emails, err := p.FetchEmails(context.Background(), folder, 0, 0)
		if err != nil || !slices.Equal(subjects(emails), []string{"in " + folder}) {
			t.Fatalf("%s holds %q, %v", folder, subjects(emails), err)
		}
		if err := p.MoveEmail(context.Background(), emails[0].UID, folder, "Archive"); err != nil {
			t.Errorf("moving from %s: %v", folder, err)
		}
	}
}

func TestNestedLayoutBehindASymlink(t *testing.T) {
	link := filepath.Join(t.TempDir(), "mail")
	if err := os.Symlink(makeNestedMaildir(t, "INBOX", "Work/Done"), link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	folders, err := newProvider(t, link).FetchFolders(context.Background())
	if want := []string{"INBOX", "Work/Done"}; err != nil || !slices.Equal(folderNames(folders), want) {
		t.Errorf("folders = %q, %v; want %q", folderNames(folders), err, want)
	}
}

func TestUnreadableDirectoryDoesNotHideTheOtherFolders(t *testing.T) {
	root := makeNestedMaildir(t, "INBOX", "Locked/Sub", "Work")
	locked := filepath.Join(root, "Locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("permissions do not keep this user out")
	}
	folders, err := newProvider(t, root).FetchFolders(context.Background())
	if want := []string{"INBOX", "Work"}; err != nil || !slices.Equal(folderNames(folders), want) {
		t.Errorf("folders = %q, %v; want %q", folderNames(folders), err, want)
	}
}

// putInCur writes a message into the cur/ dir of a Maildir. The name ends in
// flags, such as ":2,S", or in whatever else suffix says.
func putInCur(t *testing.T, dir, name, subject string) {
	t.Helper()
	raw := "From: alice@example.com\r\nSubject: " + subject + "\r\n\r\nbody\r\n"
	if err := os.WriteFile(filepath.Join(dir, "cur", name), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFilesWithOddNamesDoNotBreakTheFolder(t *testing.T) {
	root := makeMaildir(t, ".Archive")
	separator := seenSuffix()[:1]
	putInCur(t, root, "1.host"+seenSuffix(), "good")
	putInCur(t, root, "2.host", "no flags")
	putInCur(t, root, "3.host"+separator+"1,x", "experimental flags")
	p := newProvider(t, root)
	ctx := context.Background()

	emails, err := p.FetchEmails(ctx, "INBOX", 0, 0)
	if err != nil || !slices.Equal(subjects(emails), []string{"good"}) {
		t.Fatalf("FetchEmails = %q, %v; want the good one", subjects(emails), err)
	}
	if found, err := p.Search(ctx, "INBOX", backend.SearchQuery{Subject: "good"}); err != nil || len(found) != 1 {
		t.Errorf("Search = %q, %v; want the good one", subjects(found), err)
	}
	uid := emails[0].UID
	if err := p.MarkAsUnread(ctx, "INBOX", []uint32{uid}); err != nil {
		t.Errorf("MarkAsUnread: %v", err)
	}
	if err := p.ArchiveEmail(ctx, "INBOX", uid); err != nil {
		t.Errorf("ArchiveEmail: %v", err)
	}

	// With nothing else to show, the reason is better than an empty folder.
	if emails, err := p.FetchEmails(ctx, "INBOX", 0, 0); err == nil {
		t.Errorf("FetchEmails of a folder with only odd names = %q without an error", subjects(emails))
	}
}

func TestTrashedMailIsLeftOut(t *testing.T) {
	root := makeMaildir(t)
	putInCur(t, root, "1.host"+seenSuffix()+"T", "deleted in another program")
	putInCur(t, root, "2.host"+seenSuffix(), "kept")
	p := newProvider(t, root)

	emails, err := p.FetchEmails(context.Background(), "INBOX", 0, 0)
	if err != nil || !slices.Equal(subjects(emails), []string{"kept"}) {
		t.Errorf("FetchEmails = %q, %v; want only the kept one", subjects(emails), err)
	}
	found, err := p.Search(context.Background(), "INBOX", backend.SearchQuery{From: "alice"})
	if err != nil || !slices.Equal(subjects(found), []string{"kept"}) {
		t.Errorf("Search = %q, %v; want only the kept one", subjects(found), err)
	}
}

func TestRecipientsIncludeCc(t *testing.T) {
	root := makeMaildir(t)
	raw := "From: alice@example.com\r\nTo: me@local\r\nCc: Bob <bob@example.com>, carol@example.com\r\n\r\nbody\r\n"
	if err := os.WriteFile(filepath.Join(root, "new", "1.host"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	emails, err := newProvider(t, root).FetchEmails(context.Background(), "INBOX", 0, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchEmails = %+v, %v; want one message", emails, err)
	}
	if want := []string{"me@local", "bob@example.com", "carol@example.com"}; !slices.Equal(emails[0].To, want) {
		t.Errorf("To = %q, want %q", emails[0].To, want)
	}
}

func TestNestedLayoutListsFoldersAndFetchesInbox(t *testing.T) {
	root := makeNestedMaildir(t, "INBOX", "Sent", "Archive", "Drafts")
	dropMessage(t, filepath.Join(root, "INBOX"), "1700000000.n.host", "nested hi", "body", time.Now())

	p := newProvider(t, root)
	if !p.nested {
		t.Fatal("expected nested layout to be detected")
	}

	folders, err := p.FetchFolders(context.Background())
	if err != nil {
		t.Fatalf("FetchFolders: %v", err)
	}
	if len(folders) == 0 || folders[0].Name != "INBOX" {
		t.Errorf("INBOX should be listed first, got %+v", folders)
	}
	names := map[string]bool{}
	for _, f := range folders {
		names[f.Name] = true
	}
	for _, want := range []string{"INBOX", "Sent", "Archive", "Drafts"} {
		if !names[want] {
			t.Errorf("missing folder %q in %v", want, names)
		}
	}

	emails, err := p.FetchEmails(context.Background(), "INBOX", 10, 0)
	if err != nil {
		t.Fatalf("FetchEmails: %v", err)
	}
	if len(emails) != 1 || emails[0].Subject != "nested hi" {
		t.Errorf("want 1 message with subject 'nested hi', got %+v", emails)
	}

	if !p.Capabilities().CanArchive {
		t.Error("CanArchive should be true when Archive subfolder exists in nested layout")
	}
}

// deliver writes a raw message into the new/ dir of a Maildir.
func deliver(t *testing.T, dir, key, raw string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "new", key), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMailInAnyCharset(t *testing.T) {
	for name, tt := range map[string]struct{ contentType, body, want string }{
		"known charset":   {"Content-Type: text/plain; charset=koi8-r\r\n", "\xf0\xd2\xc9\xd7\xc5\xd4", "Привет"},
		"unknown charset": {"Content-Type: text/html; charset=x-nobody-knows\r\n", "caf\xe9", "café"},
		"no content type": {"", "caf\xe9", "café"},
	} {
		t.Run(name, func(t *testing.T) {
			root := makeMaildir(t)
			deliver(t, root, "1700000000.a.host", "From: =?gb2312?B?xOO6ww==?= <alice@example.com>\r\n"+
				"To: =?gb2312?B?xOO6ww==?= <me@local>\r\nSubject: =?koi8-r?B?8NLJ18XU?=\r\n"+tt.contentType+"\r\n"+tt.body)
			p := newProvider(t, root)

			emails, err := p.FetchEmails(context.Background(), "INBOX", 0, 0)
			if err != nil || len(emails) != 1 {
				t.Fatalf("FetchEmails = %+v, %v; want one message", emails, err)
			}
			got := emails[0]
			if got.Subject != "Привет" || got.From != "你好 <alice@example.com>" || !slices.Equal(got.To, []string{"me@local"}) {
				t.Errorf("listed %q from %q to %q", got.Subject, got.From, got.To)
			}
			body, _, _, err := p.FetchEmailBody(context.Background(), "INBOX", got.UID)
			if err != nil || body != tt.want {
				t.Errorf("body = %q, %v; want %q", body, err, tt.want)
			}
		})
	}
}

func TestTextAttachmentIsKeptAsSent(t *testing.T) {
	root := makeMaildir(t)
	deliver(t, root, "1700000000.a.host", "Content-Type: multipart/mixed; boundary=b\r\n\r\n"+
		"--b\r\nContent-Type: text/plain; charset=windows-1251\r\nContent-Transfer-Encoding: base64\r\n\r\nz/Do4uXy\r\n"+
		"--b\r\nContent-Type: text/csv; charset=windows-1251\r\nContent-Transfer-Encoding: base64\r\n"+
		"Content-Disposition: attachment; filename=\"=?windows-1251?B?z/Do4uXy?=.csv\"\r\n\r\nz/Do4uXy\r\n--b--\r\n")
	const sent = "\xcf\xf0\xe8\xe2\xe5\xf2"
	p := newProvider(t, root)
	found, err := p.Search(context.Background(), "INBOX", backend.SearchQuery{Body: "Привет"})
	if err != nil || len(found) != 1 {
		t.Fatalf("searching the text = %+v, %v; want the message", found, err)
	}

	body, _, atts, err := p.FetchEmailBody(context.Background(), "INBOX", found[0].UID)
	if err != nil || body != "Привет" {
		t.Errorf("body = %q, %v; want Привет", body, err)
	}
	if len(atts) != 1 || atts[0].Filename != "Привет.csv" || string(atts[0].Data) != sent {
		t.Fatalf("attachments = %+v, want Привет.csv as sent", atts)
	}
	data, err := p.FetchAttachment(context.Background(), "INBOX", found[0].UID, atts[0].PartID, "")
	if err != nil || string(data) != sent {
		t.Errorf("FetchAttachment = %x, %v; want %x", data, err, sent)
	}
}

func TestUnreadableDateIsTheDateOfArrival(t *testing.T) {
	root := makeMaildir(t)
	deliver(t, root, "1700000000.a.host", "Received: from a by b; Thu, 24 Dec 2026 12:00:00 +0000\r\nDate: Do, 24 Dez 2026 13:00\r\n\r\nhi")
	emails, err := newProvider(t, root).FetchEmails(context.Background(), "INBOX", 0, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchEmails = %+v, %v; want one message", emails, err)
	}
	if want := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC); !emails[0].Date.Equal(want) {
		t.Errorf("date = %v, want %v", emails[0].Date, want)
	}
}
