package fetcher

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
)

// syncedInbox makes a moveServer answer for an INBOX whose mail changes. Lock
// it to change the mail. It reports HIGHESTMODSEQ unless noModSeq is set, but
// only knows CHANGEDSINCE with condStore, too.
type syncedInbox struct {
	sync.Mutex
	condStore bool
	noModSeq  bool
	validity  uint32
	modSeq    uint64
	lastUID   uint32
	mails     []syncedMail
	limit     int              // the most messages one command is answered for, the newest
	refuses   bool             // whether a FETCH of more is refused, not cut
	hangUpAt  string           // the command at which the connection ends
	news      []string         // what the next answer tells about changes
	during    func(cmd string) // runs after each answer
	headers   []uint32         // the UIDs whose headers were fetched
}

type syncedMail struct {
	uid    uint32
	to     string
	seen   bool
	modSeq uint64
}

// startSyncServer returns an account that does not list mail to "other".
func startSyncServer(t *testing.T, condStore bool) (*syncedInbox, *moveServer, *config.Account) {
	t.Helper()
	testhome.Use(t, t.TempDir())
	inbox := &syncedInbox{validity: 1, condStore: condStore, limit: 1 << 20}
	srv := &moveServer{answer: inbox.answer}
	if condStore {
		srv.caps = "CONDSTORE"
	}
	account := startMoveIMAPServer(t, srv)
	account.CatchAll = false
	account.SharesMailbox = "other@example.com"
	t.Cleanup(CloseConnections)
	return inbox, srv, account
}

func (b *syncedInbox) deliver(to string) {
	b.lastUID++
	b.modSeq++
	b.mails = append(b.mails, syncedMail{uid: b.lastUID, to: to, modSeq: b.modSeq})
	b.news = append(b.news, fmt.Sprintf("* %d EXISTS", len(b.mails)))
}

func (b *syncedInbox) index(uid uint32) int {
	return slices.IndexFunc(b.mails, func(m syncedMail) bool { return m.uid == uid })
}

func (b *syncedInbox) setSeen(uid uint32, seen bool) {
	i := b.index(uid)
	b.modSeq++
	b.mails[i].seen, b.mails[i].modSeq = seen, b.modSeq
	b.news = append(b.news, fmt.Sprintf("* %d FETCH (FLAGS (%s))", i+1, b.mails[i].flags()))
}

func (b *syncedInbox) remove(uid uint32) {
	i := b.index(uid)
	b.modSeq++
	b.mails = slices.Delete(b.mails, i, i+1)
	b.news = append(b.news, fmt.Sprintf("* %d EXPUNGE", i+1))
}

func (m syncedMail) flags() string {
	if m.seen {
		return `\Seen`
	}
	return ""
}

func (b *syncedInbox) answer(_ int, cmd string) string {
	b.Lock()
	defer b.Unlock()
	if b.hangUpAt != "" && strings.HasPrefix(cmd, b.hangUpAt) {
		return hangUp
	}
	args, byUID := strings.CutPrefix(cmd, "UID ")
	fields := strings.Fields(args)
	var out []string
	if byUID {
		out, b.news = b.news, nil
	}
	status := "OK done"
	switch fields[0] {
	case "SELECT":
		b.news = nil
		out = append(out, fmt.Sprintf("* %d EXISTS", len(b.mails)), fmt.Sprintf("* OK [UIDVALIDITY %d] valid", b.validity))
		if !b.noModSeq {
			out = append(out, fmt.Sprintf("* OK [HIGHESTMODSEQ %d] highest", b.modSeq))
		}
	case "SEARCH":
		line := "* SEARCH"
		for _, m := range b.mails[max(0, len(b.mails)-b.limit):] {
			line += fmt.Sprintf(" %d", m.uid)
		}
		out = append(out, line)
	case "FETCH":
		var since uint64
		if _, modifier, ok := strings.Cut(cmd, "(CHANGEDSINCE "); ok {
			fmt.Sscan(strings.TrimSuffix(modifier, ")"), &since)
		}
		if len(b.mails) == 0 || since > 0 && (!b.condStore || b.noModSeq) ||
			!byUID && setHas(fields[1], uint32(len(b.mails)+1)) {
			return "TAG BAD not here"
		}
		var found []string
		for i, m := range b.mails {
			n := uint32(i + 1)
			if byUID {
				n = m.uid
			}
			if !setHas(fields[1], n) || since > 0 && m.modSeq <= since {
				continue
			}
			items := fmt.Sprintf("UID %d FLAGS (%s)", m.uid, m.flags())
			if strings.Contains(cmd, "ENVELOPE") {
				b.headers = append(b.headers, m.uid)
				items += fmt.Sprintf(` ENVELOPE ("Fri, 25 Dec 2026 10:00:00 +0000" %q NIL NIL NIL ((NIL NIL %q "example.com")) NIL NIL NIL NIL)`, b.subject(m), m.to) //nolint:dupword
			}
			found = append(found, fmt.Sprintf("* %d FETCH (%s)", i+1, items))
		}
		if over := len(found) - b.limit; over > 0 {
			found, status = found[over:], "OK [MESSAGELIMIT 1000 7] partial results"
			if b.refuses {
				found, status = nil, "NO [MESSAGELIMIT 1000] too many"
			}
		}
		out = append(out, found...)
	default:
		return usual
	}
	if b.during != nil {
		b.during(cmd)
	}
	return strings.Join(append(out, "TAG "+status), "\r\n")
}

// subject differs between emails that had the same UID one after the other.
func (b *syncedInbox) subject(m syncedMail) string {
	return fmt.Sprintf("mail %d of %d", m.uid, b.validity)
}

// setHas reports whether an IMAP set such as 1:3,5:* has n.
func setHas(set string, n uint32) bool {
	for part := range strings.SplitSeq(set, ",") {
		from, to, isRange := strings.Cut(part, ":")
		if !isRange {
			to = from
		}
		first, _ := strconv.ParseUint(from, 10, 32)
		last, err := strconv.ParseUint(to, 10, 32)
		if first <= uint64(n) && (err != nil || uint64(n) <= last) {
			return true
		}
	}
	return false
}

// checkSynced checks that a sync returned the same list as a full fetch does.
func checkSynced(t *testing.T, step string, account *config.Account, synced []Email) {
	t.Helper()
	fetched, err := FetchFolderEmails(account, "INBOX", 0, 0)
	if err != nil {
		t.Fatalf("%s: %v", step, err)
	}
	list := func(emails []Email) string {
		var b strings.Builder
		for _, e := range emails {
			fmt.Fprintf(&b, "%d %q read:%t\n", e.UID, e.Subject, e.IsRead)
		}
		return b.String()
	}
	if got, want := list(synced), list(fetched); got != want {
		t.Errorf("%s: synced\n%swant\n%s", step, got, want)
	}
}

// TestSyncFetchesHeadersOnlyForNewMail: a server without CONDSTORE used to send
// all headers for each sync.
func TestSyncFetchesHeadersOnlyForNewMail(t *testing.T) {
	t.Cleanup(func() { syncNow = time.Now })
	for name, condStore := range map[string]bool{"with CONDSTORE": true, "without CONDSTORE": false} {
		t.Run(name, func(t *testing.T) {
			syncNow = time.Now
			inbox, _, account := startSyncServer(t, condStore)
			for _, step := range []struct {
				name    string
				change  func()
				headers []uint32
			}{
				{"first sync", func() { inbox.deliver("user"); inbox.deliver("user"); inbox.deliver("other") }, []uint32{1, 2, 3}},
				{"nothing new", func() {}, nil},
				{"read elsewhere", func() { inbox.setSeen(1, true) }, nil},
				{"unread again", func() { inbox.setSeen(1, false); inbox.setSeen(2, true) }, nil},
				{"new mail", func() { inbox.deliver("user"); inbox.deliver("other") }, []uint32{4, 5}},
				{"removed elsewhere", func() { inbox.remove(2); inbox.remove(3) }, nil},
				{"no HIGHESTMODSEQ", func() { inbox.noModSeq = true; inbox.setSeen(1, true) }, nil},
				{"HIGHESTMODSEQ again", func() { inbox.noModSeq = false; inbox.setSeen(1, false) }, nil},
				{"UIDs of other mail", func() { inbox.validity++ }, []uint32{1, 4, 5}},
				{"a day later", func() { syncNow = func() time.Time { return time.Now().Add(fullSyncInterval) } }, []uint32{1, 4, 5}},
				{"all gone", func() { inbox.remove(1); inbox.remove(4); inbox.remove(5) }, nil},
				{"mail again", func() { inbox.deliver("user") }, []uint32{6}},
			} {
				inbox.Lock()
				step.change()
				inbox.headers = nil
				inbox.Unlock()
				emails, err := SyncFolderEmails(account, "INBOX")
				if err != nil {
					t.Fatalf("%s: %v", step.name, err)
				}
				inbox.Lock()
				if !slices.Equal(inbox.headers, step.headers) {
					t.Errorf("%s: fetched the headers of %v, want %v", step.name, inbox.headers, step.headers)
				}
				inbox.Unlock()
				checkSynced(t, step.name, account, emails)
			}
		})
	}
}

// TestNextSyncHasWhatChangedDuringTheLast: a sync may miss what changes while
// it runs, but not for good.
func TestNextSyncHasWhatChangedDuringTheLast(t *testing.T) {
	for condStore, commands := range map[bool][]string{
		true:  {"SELECT", "UID SEARCH", "UID FETCH 1:*", "UID FETCH 4:6"},
		false: {"SELECT", "UID FETCH 1:*", "UID FETCH 4:6"},
	} {
		for _, after := range commands {
			t.Run(fmt.Sprintf("CONDSTORE %t after %s", condStore, after), func(t *testing.T) {
				inbox, _, account := startSyncServer(t, condStore)
				syncInbox := func() []Email {
					t.Helper()
					emails, err := SyncFolderEmails(account, "INBOX")
					if err != nil {
						t.Fatal(err)
					}
					return emails
				}
				deliver := func(n int) {
					for range n {
						inbox.deliver("user")
					}
				}
				inbox.Lock()
				deliver(3)
				inbox.Unlock()
				syncInbox()

				inbox.Lock()
				deliver(3)
				inbox.headers = nil
				changed := false
				inbox.during = func(cmd string) {
					if changed || !strings.HasPrefix(cmd, after) {
						return
					}
					changed = true
					inbox.setSeen(1, true)
					inbox.setSeen(4, true)
					inbox.remove(2)
					inbox.remove(5)
					deliver(1)
				}
				inbox.Unlock()
				syncInbox()
				inbox.Lock()
				sent, again := changed, slices.Contains(inbox.headers, 3)
				inbox.Unlock()
				if !sent {
					t.Fatalf("the sync did not send %s", after)
				}
				if again {
					t.Error("fetched the headers of known mail because other mail was removed")
				}
				checkSynced(t, "next sync", account, syncInbox())
			})
		}
	}
}

// TestSyncNoticesAnIncompleteAnswer: a server with a limit for one command
// (RFC 9738) leaves out the older mail or refuses the command. That mail is not
// gone.
func TestSyncNoticesAnIncompleteAnswer(t *testing.T) {
	const limit = 1000 // the lowest that the RFC allows
	for _, refuses := range []bool{false, true} {
		t.Run(fmt.Sprintf("refused %t", refuses), func(t *testing.T) {
			inbox, _, account := startSyncServer(t, false)
			inbox.Lock()
			inbox.limit, inbox.refuses = limit, refuses
			for range limit + 3 {
				inbox.deliver("user")
			}
			inbox.Unlock()
			removeOne := func(cmd string) {
				if strings.HasPrefix(cmd, "SELECT") {
					inbox.remove(1)
				}
			}
			for _, step := range []struct {
				name   string
				during func(cmd string)
				want   int
			}{
				{"first sync", nil, limit + 3},
				{"nothing new", nil, limit + 3},
				{"removed during the sync", removeOne, limit + 2},
			} {
				inbox.Lock()
				inbox.during = step.during
				inbox.Unlock()
				emails, err := SyncFolderEmails(account, "INBOX")
				if err != nil {
					t.Fatalf("%s: %v", step.name, err)
				}
				if len(emails) != step.want {
					t.Errorf("%s: listed %d emails, want %d", step.name, len(emails), step.want)
				}
			}
		})
	}
}

// TestSyncEndsWithItsConnection: a lost connection is no reason to fetch
// everything over a new one.
func TestSyncEndsWithItsConnection(t *testing.T) {
	inbox, srv, account := startSyncServer(t, false)
	inbox.Lock()
	inbox.deliver("user")
	inbox.Unlock()
	if _, err := SyncFolderEmails(account, "INBOX"); err != nil {
		t.Fatal(err)
	}
	inbox.Lock()
	inbox.hangUpAt = "UID FETCH 1:*"
	inbox.Unlock()
	if _, err := SyncFolderEmails(account, "INBOX"); err == nil {
		t.Error("no error for a lost connection")
	}
	if n := srv.count("LOGIN"); n != 1 {
		t.Errorf("%d logins, want 1", n)
	}
}

// TestSyncAsksForUIDsAndFlagsAtOnce: the two answers take one round trip.
func TestSyncAsksForUIDsAndFlagsAtOnce(t *testing.T) {
	inbox, srv, account := startSyncServer(t, true)
	srv.hold = func(cmd string) bool { return strings.HasPrefix(cmd, "UID SEARCH") }
	for _, seen := range []bool{false, true} {
		inbox.Lock()
		inbox.deliver("user")
		inbox.setSeen(1, seen)
		inbox.Unlock()
		emails, err := SyncFolderEmails(account, "INBOX")
		if err != nil {
			t.Fatal(err)
		}
		checkSynced(t, "sync", account, emails)
	}
}

func TestMergeSync(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC) }
	known := []Email{
		{UID: 1, Subject: "deleted", Date: day(1)},
		{UID: 2, Subject: "read elsewhere", Date: day(2)},
		{UID: 3, Subject: "unchanged", Date: day(3), IsRead: true},
	}
	present := map[uint32]struct{}{2: {}, 3: {}, 4: {}}
	flags := map[uint32][]imap.Flag{2: {imap.FlagSeen}, 99: {imap.FlagSeen}} // 99: flag change of a mail we never listed
	fresh := []Email{{UID: 4, Subject: "new", Date: day(4)}}

	got := mergeSync(known, present, flags, fresh)

	want := []struct {
		uid  uint32
		read bool
	}{{4, false}, {3, true}, {2, true}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].UID != w.uid || got[i].IsRead != w.read {
			t.Fatalf("got[%d] = UID %d read %v, want UID %d read %v", i, got[i].UID, got[i].IsRead, w.uid, w.read)
		}
	}
}

func TestMergeSyncFreshReplacesKnownCopy(t *testing.T) {
	known := []Email{{UID: 5, Subject: "old copy"}}
	present := map[uint32]struct{}{5: {}}
	got := mergeSync(known, present, nil, []Email{{UID: 5, Subject: "new copy"}})
	if len(got) != 1 || got[0].Subject != "new copy" {
		t.Fatalf("got %+v", got)
	}
}

func TestNeedsFullSync(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	prev := config.FolderSyncState{UIDValidity: 7, HighestModSeq: 100, Filter: "a@x.com", FullAt: now.Add(-time.Hour)}
	sel := &imap.SelectData{UIDValidity: 7, NumMessages: 3}
	f := prev.Filter

	if needsFullSync(prev, true, sel, f, now) {
		t.Fatal("fresh state should sync incrementally")
	}
	none := prev
	none.UIDValidity = 0
	cases := map[string]func() bool{
		"no state":     func() bool { return needsFullSync(prev, false, sel, f, now) },
		"empty folder": func() bool { return needsFullSync(prev, true, &imap.SelectData{UIDValidity: 7}, f, now) },
		"no UIDVALIDITY": func() bool {
			return needsFullSync(none, true, &imap.SelectData{NumMessages: 3}, f, now)
		},
		"UIDVALIDITY change": func() bool {
			return needsFullSync(prev, true, &imap.SelectData{UIDValidity: 8, NumMessages: 3}, f, now)
		},
		"filter change": func() bool {
			return needsFullSync(prev, true, sel, syncFilter(&config.Account{Email: "a@x.com", CatchAll: true}), now)
		},
		"day since full": func() bool { return needsFullSync(prev, true, sel, f, now.Add(fullSyncInterval)) },
	}
	for name, full := range cases {
		if !full() {
			t.Errorf("%s: want full sync", name)
		}
	}
}

func TestCachedEmailRoundTripKeepsReplyTo(t *testing.T) {
	in := []Email{{UID: 1, ReplyTo: []string{"list@example.com"}, AccountID: "a"}}
	out := FromCachedEmails(ToCachedEmails(in))
	if len(out) != 1 || len(out[0].ReplyTo) != 1 || out[0].ReplyTo[0] != "list@example.com" {
		t.Fatalf("round trip = %+v", out)
	}
}

// TestSyncDoesNotCacheMailRemovedMeanwhile: the daemon syncs a folder while it
// removes an email from it.
func TestSyncDoesNotCacheMailRemovedMeanwhile(t *testing.T) {
	testhome.Use(t, t.TempDir())
	account, _ := startICloudIMAPServer(t)
	orig := syncNow
	t.Cleanup(func() { syncNow = orig })
	syncNow = func() time.Time { // called between opening the folder and listing it
		config.ForgetFolderEmails("INBOX", account.ID, []uint32{7617})
		return time.Now()
	}

	listed, err := SyncFolderEmails(account, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := config.LoadFolderEmailCache("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 3 || len(cached) != 2 {
		t.Fatalf("listed %d and cached %d emails, want 3 and 2", len(listed), len(cached))
	}
	for _, e := range cached {
		if e.UID == 7617 {
			t.Fatal("the sync cached the email that was removed while it ran")
		}
	}
}

// TestCacheFollowsMarksTheServerTook: the app opens with the cached list next
// time. A mark that did not reach the server must not get there: no sync would
// take it back before the next full one.
func TestCacheFollowsMarksTheServerTook(t *testing.T) {
	for name, tc := range map[string]struct {
		srv  *moveServer
		took bool
	}{
		"taken": {&moveServer{}, true},
		"lost":  {&moveServer{dropAt: "STORE"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			testhome.Use(t, t.TempDir())
			account := startMoveIMAPServer(t, tc.srv)
			if err := config.SaveFolderEmailCache("INBOX", []config.CachedEmail{{UID: 5, AccountID: account.ID}, {UID: 6, AccountID: account.ID}}); err != nil {
				t.Fatal(err)
			}
			if err := MarkEmailsAsReadInMailbox(t.Context(), account, "INBOX", []uint32{5}); (err == nil) != tc.took {
				t.Fatalf("setup: %v", err)
			}
			cached, err := config.LoadFolderEmailCache("INBOX")
			if err != nil {
				t.Fatal(err)
			}
			if cached[0].IsRead != tc.took || cached[1].IsRead {
				t.Fatalf("the cache holds %+v, want UID 5 read = %v", cached, tc.took)
			}
		})
	}
}

// A folder that is deleted and made again numbers its emails from the start,
// under a new UIDVALIDITY. The cached body of an old email must not be shown
// for the new one with its UID.
func TestRenumberedFolderLosesItsCachedBodies(t *testing.T) {
	testhome.Use(t, t.TempDir())
	user := imapmemserver.NewUser("user@example.com", "password")
	newFolder := func(folder string) {
		t.Helper()
		_ = user.Delete(folder)
		if err := user.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := user.Append(folder, strings.NewReader("To: user@example.com\r\n\r\nHi"), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	newFolder("Work")
	newFolder("Archive")
	account := serveMailbox(t, user, nil)

	const threshold = 1 << 20
	sync := func() {
		t.Helper()
		for _, folder := range []string{"Work", "Archive"} {
			if emails, err := SyncFolderEmails(account, folder); err != nil || len(emails) != 1 || emails[0].UID != 1 {
				t.Fatalf("sync of %s: %+v, %v; want the email with UID 1", folder, emails, err)
			}
		}
	}
	sync()
	for _, b := range []struct{ folder, accountID string }{{"Work", "a"}, {"Archive", "a"}, {"Work", "b"}} {
		if err := config.SaveEmailBody(b.folder, config.CachedEmailBody{UID: 1, AccountID: b.accountID, Body: "old"}, threshold); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	if config.GetCachedEmailBody("Work", 1, "a", threshold) == nil {
		t.Fatal("the body is gone although the folder is the same")
	}

	newFolder("Work")
	sync()
	if got := config.GetCachedEmailBody("Work", 1, "a", threshold); got != nil {
		t.Errorf("the new email shows the body of the old one, %q", got.Body)
	}
	if config.GetCachedEmailBody("Archive", 1, "a", threshold) == nil {
		t.Error("the body in another folder is gone")
	}
	if config.GetCachedEmailBody("Work", 1, "b", threshold) == nil {
		t.Error("the body of another account is gone")
	}
}
