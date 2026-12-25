package app

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// TestRemovingManyEmailsIsQuick: the lists used to be copied once for each
// email, and removing 1,000 of 10,000 froze the screen for seconds. The limit
// is relative to removing a single one, so that it also holds under -race and
// on slow machines.
func TestRemovingManyEmailsIsQuick(t *testing.T) {
	useFreshHome(t)
	m := enterInbox(t)
	const perAccount = 1500
	uids := make([]uint32, perAccount)
	emails := make([]fetcher.Email, 0, 2*perAccount)
	for i := range uids {
		uids[i] = uint32(i + 1)
		for _, accountID := range []string{"a", "b"} { // the UIDs of a mean other emails in b
			email := readMail(accountID, uids[i])
			email.MessageID = fmt.Sprintf("<%s%d@example.com>", accountID, i)
			emails = append(emails, email)
		}
	}
	serverFolderFetch(m, "INBOX", emails...)

	remove := func(uids []uint32) time.Duration {
		t.Helper()
		best := time.Duration(math.MaxInt64)
		for range 3 {
			start := time.Now()
			m.Update(tui.BatchDeleteEmailsMsg{UIDs: uids, AccountID: "a", Folder: "INBOX"})
			best = min(best, time.Since(start))

			left := perAccount - len(uids)
			if a, b := len(m.store.EmailsByAcct["a"]), len(m.store.EmailsByAcct["b"]); a != left || b != perAccount {
				t.Fatalf("after removing %d emails of a, %d of a and %d of b are left", len(uids), a, b)
			}
			for where, got := range map[string]int{
				"on screen":          inboxEmailCount(m.folderInbox),
				"in the store":       len(m.store.Emails),
				"in the folder list": len(m.store.FolderEmails["INBOX"]),
			} {
				if got != left+perAccount {
					t.Fatalf("after removing %d emails, %d are left %s, want %d", len(uids), got, where, left+perAccount)
				}
			}
			typeText(m, "u")
		}
		return best
	}
	one, many := remove(uids[:1]), remove(uids[:1000])
	if many > 10*one {
		t.Fatalf("removing 1,000 emails takes %v, and one takes %v", many, one)
	}
}
