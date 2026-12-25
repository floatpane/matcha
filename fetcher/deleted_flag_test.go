package fetcher

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/floatpane/matcha/backend"
)

// flaggedMail makes a moveServer answer for a mailbox with CONDSTORE whose
// flags change. The UIDs are the sequence numbers.
type flaggedMail struct {
	mu     sync.Mutex
	flags  []string // of UID 1, 2, ...
	modSeq int
}

func (m *flaggedMail) set(flags ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flags = flags
	m.modSeq++
}

func (m *flaggedMail) reply(cmd string) ([]string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cmd = strings.TrimPrefix(cmd, "UID ")
	verb, args, _ := strings.Cut(cmd, " ")
	switch verb {
	case "LIST":
		return []string{`LIST () "/" INBOX`}, "OK LIST completed"
	case "STATUS":
		return []string{fmt.Sprintf("STATUS INBOX (UNSEEN %d)", len(m.search("UNSEEN")))}, "OK STATUS completed"
	case "SELECT", "EXAMINE":
		return []string{
			fmt.Sprintf("%d EXISTS", len(m.flags)),
			"OK [UIDVALIDITY 1] valid",
			fmt.Sprintf("OK [HIGHESTMODSEQ %d] highest", m.modSeq),
		}, "OK " + verb + " completed"
	case "SEARCH":
		return []string{strings.Join(append([]string{"SEARCH"}, m.search(args)...), " ")}, "OK SEARCH completed"
	case "FETCH":
		var lines []string
		set, _, _ := strings.Cut(args, " ")
		for i, flags := range m.flags {
			if uid := i + 1; inNumSet(set, uid) {
				lines = append(lines, fmt.Sprintf(`%d FETCH (UID %d FLAGS (%s) ENVELOPE ("Fri, 25 Dec 2026 10:%02d:00 +0000" "mail %d" NIL NIL NIL NIL NIL NIL NIL NIL))`, uid, uid, flags, uid, uid)) //nolint:dupword
			}
		}
		return lines, "OK FETCH completed"
	}
	return nil, ""
}

func (m *flaggedMail) search(criteria string) []string {
	var uids []string
	for i, flags := range m.flags {
		if strings.Contains(criteria, "UNDELETED") && strings.Contains(flags, `\Deleted`) ||
			strings.Contains(criteria, "UNSEEN") && strings.Contains(flags, `\Seen`) {
			continue
		}
		uids = append(uids, strconv.Itoa(i+1))
	}
	return uids
}

func inNumSet(set string, n int) bool {
	for part := range strings.SplitSeq(set, ",") {
		from, to, isRange := strings.Cut(part, ":")
		first, _ := strconv.Atoi(from)
		last, err := strconv.Atoi(to)
		if !isRange {
			last = first
		} else if err != nil { // "*"
			last = n
		}
		if first <= n && n <= last {
			return true
		}
	}
	return false
}

func uidsOf(emails []Email) []uint32 {
	uids := make([]uint32, 0, len(emails))
	for _, e := range emails {
		uids = append(uids, e.UID)
	}
	slices.Sort(uids)
	return uids
}

// TestMailFlaggedDeletedElsewhereIsHidden: some programs only flag what the
// user deletes, and Matcha went on listing it. It must come back when the flag
// is removed, whether the sync first saw it with the flag or without.
func TestMailFlaggedDeletedElsewhereIsHidden(t *testing.T) {
	for name, caps := range map[string]string{"with CONDSTORE": "CONDSTORE", "without CONDSTORE": ""} {
		t.Run(name, func(t *testing.T) { testFlaggedMailIsHidden(t, caps) })
	}
}

func testFlaggedMailIsHidden(t *testing.T, caps string) {
	mail := &flaggedMail{}
	account := startMoveIMAPServer(t, &moveServer{caps: caps, reply: mail.reply})
	account.ID = t.Name()

	for _, step := range []struct {
		flags  []string
		want   []uint32
		unread uint32
	}{
		{[]string{"", `\Deleted`, `\Seen`}, []uint32{1, 3}, 1},
		{[]string{`\Deleted`, "", `\Seen \Deleted`}, []uint32{2}, 1},
		{[]string{"", "", `\Seen`}, []uint32{1, 2, 3}, 2},
	} {
		mail.set(step.flags...)
		for name, list := range map[string]func() ([]Email, error){
			"sync":    func() ([]Email, error) { return SyncFolderEmails(account, "INBOX") },
			"fetch":   func() ([]Email, error) { return FetchFolderEmails(account, "INBOX", 0, 0) },
			"search":  func() ([]Email, error) { return SearchMailbox(account, "INBOX", backend.SearchQuery{Subject: "mail"}) },
			"archive": func() ([]Email, error) { return FetchArchiveEmails(account, 10, 0) },
		} {
			emails, err := list()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := uidsOf(emails); !slices.Equal(got, step.want) {
				t.Errorf("%s with the flags %q = %v, want %v", name, step.flags, got, step.want)
			}
		}
		folders, err := FetchFolders(account)
		if err != nil {
			t.Fatal(err)
		}
		if len(folders) != 1 || folders[0].Unread != step.unread {
			t.Errorf("folders with the flags %q = %+v, want INBOX with %d unread", step.flags, folders, step.unread)
		}
	}
}
