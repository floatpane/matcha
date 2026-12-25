package notifications

import (
	"cmp"
	"fmt"
	"log"
	"strings"
	"unicode"

	"github.com/floatpane/matcha/clib/macos"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/notify"
)

// maxListed is how many new emails one notification lists.
const maxListed = 4

// send is a seam for tests over notify.Send.
var send = notify.Send

// NewMailEvent describes new mail in a folder, newest first.
func NewMailEvent(accountID, folder string, arrived []fetcher.Email) daemonrpc.NewMailEvent {
	ev := daemonrpc.NewMailEvent{AccountID: accountID, Folder: folder, Count: len(arrived)}
	for _, e := range arrived[:min(len(arrived), maxListed)] {
		ev.Emails = append(ev.Emails, daemonrpc.NewMailSummary{From: e.From, Subject: e.Subject})
	}
	return ev
}

// SendNewMail sends a desktop notification for new mail, unless they are
// turned off, and returns once the desktop has accepted it.
func SendNewMail(cfg *config.Config, ev daemonrpc.NewMailEvent) {
	if cfg == nil || cfg.DisableNotifications {
		return
	}
	title, body := newMailText(cfg, ev)
	if err := send(title, body, !cfg.SilentNotifications); err != nil {
		log.Printf("could not show a notification: %v", err)
	}
}

// newMailText names the sender and subject of one new email, or lists several.
func newMailText(cfg *config.Config, ev daemonrpc.NewMailEvent) (title, body string) {
	account := ev.AccountID
	if acct := cfg.GetAccountByID(ev.AccountID); acct != nil {
		account = acct.Email
	}
	if len(ev.Emails) == 0 {
		return "Matcha", fmt.Sprintf("New mail in %s (%s)", ev.Folder, account)
	}

	var lines []string
	if ev.Count == 1 {
		title = senderName(ev.Emails[0].From)
		lines = append(lines, subjectLine(ev.Emails[0].Subject))
	} else {
		title = fmt.Sprintf("%d new emails", ev.Count)
		for _, e := range ev.Emails {
			lines = append(lines, senderName(e.From)+": "+subjectLine(e.Subject))
		}
		if more := ev.Count - len(ev.Emails); more > 0 {
			lines = append(lines, fmt.Sprintf("and %d more", more))
		}
	}
	if len(cfg.Accounts) > 1 {
		lines = append(lines, account)
	}
	return title, strings.Join(lines, "\n")
}

// senderName is the name in "Name <address>", or else the address.
func senderName(from string) string {
	name, address, _ := strings.Cut(printable(from), "<")
	return cmp.Or(strings.Trim(name, ` "`), strings.TrimSuffix(address, ">"), "Unknown sender")
}

func subjectLine(subject string) string {
	return cmp.Or(printable(subject), "(no subject)")
}

// printable keeps line breaks and other control characters of an email out of
// a notification.
func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

// SyncUnreadBadge sets the macOS dock badge to the unread count, if enabled.
func SyncUnreadBadge(cfg *config.Config, store interface{ CountUnread() int }) {
	if cfg != nil && cfg.DisableNotifications {
		return
	}
	count := store.CountUnread()
	_ = macos.SetBadge(count)
}

// CountUnread counts unread emails across all stores, deduplicated by UID.
func CountUnread(emailsByAcct, folderEmails map[string][]fetcher.Email) int {
	count := 0
	seen := make(map[string]struct{})
	for _, emails := range emailsByAcct {
		for _, e := range emails {
			if e.IsRead {
				continue
			}
			key := fmt.Sprintf("%s:%d", e.AccountID, e.UID)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			count++
		}
	}
	for _, emails := range folderEmails {
		for _, e := range emails {
			if e.IsRead {
				continue
			}
			key := fmt.Sprintf("%s:%d", e.AccountID, e.UID)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			count++
		}
	}
	return count
}
