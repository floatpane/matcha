package tui

import (
	"fmt"
	"math/rand"
	"net/mail"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	threading "github.com/floatpane/jwz-go"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/i18n"
	"github.com/floatpane/matcha/internal/testhome"
)

// TestSmallChangesKeepTheRows: in a long folder, opening an email, a sync that
// brings nothing new and leaving the folder do not build its rows again, which
// takes at least one allocation for each of them.
func TestSmallChangesKeepTheRows(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(5000, "a1")
	for name, change := range map[string]func(*FolderInbox){
		"email opened": func(fi *FolderInbox) { fi.MarkEmailAsRead(2, "a1") },
		"sync without news": func(fi *FolderInbox) {
			fi.SetEmails(emails, accounts)
			fi.GetInbox().SetFolderName("INBOX")
		},
		"folder left": func(fi *FolderInbox) { switchToFolder(t, fi, "Archive") },
	} {
		t.Run(name, func(t *testing.T) {
			fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, accounts, slices.Clone(emails), 120, 30)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			change(fi)
			runtime.ReadMemStats(&after)
			if n := after.Mallocs - before.Mallocs; n > uint64(len(emails)/2) {
				t.Errorf("%d allocations for %d emails", n, len(emails))
			}
		})
	}
}

// conversationEmails returns emails of two accounts, some of them in
// conversations and some of them read.
func conversationEmails() []fetcher.Email {
	emails := append(layoutTestEmails(12, "a1"), layoutTestEmails(12, "a2")...)
	for i := range emails {
		emails[i].IsRead = i%3 == 0
		if i%4 == 1 {
			emails[i-1].InReplyTo = emails[i].MessageID
			emails[i-1].References = []string{emails[i].MessageID}
		}
	}
	return emails
}

// TestUpdatedListMatchesANewOne: whatever part of the list a change keeps, it
// ends up as if it was built from nothing.
func TestUpdatedListMatchesANewOne(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: "you@example.com"}}
	emails := conversationEmails()
	views := map[string]func(*Inbox){
		"all accounts": func(*Inbox) {},
		"account tab":  func(m *Inbox) { m.selectTab(2) },
		"unread only":  func(m *Inbox) { m.unreadOnly = true; m.updateList() },
		"filter":       func(m *Inbox) { m.list.SetFilterText("number 1") },
		"filtered unread": func(m *Inbox) {
			m.unreadOnly = true
			m.updateList()
			m.list.SetFilterText("number 1")
		},
		"search": func(m *Inbox) { m.applySearchResults(backend.SearchQuery{}, emails[:6]) },
		"conversations": func(m *Inbox) {
			m.SetDefaultThreaded(true)
		},
		"open conversation": func(m *Inbox) {
			m.SetDefaultThreaded(true)
			m.openSelected()
		},
		"filtered conversations": func(m *Inbox) {
			m.SetDefaultThreaded(true)
			m.list.SetFilterText("number 1")
		},
	}
	changes := map[string]func(*Inbox){
		"email read":        func(m *Inbox) { m.MarkEmailAsRead(2, "a1") },
		"email unread":      func(m *Inbox) { m.MarkEmailAsUnread(1, "a1") },
		"sync without news": func(m *Inbox) { m.SetEmails(emails, accounts) },
		"new email":         func(m *Inbox) { m.SetEmails(newMail(emails), accounts) },
		"email gone":        func(m *Inbox) { m.RemoveEmails([]uint32{1}, "a1") },
		"older emails": func(m *Inbox) {
			for uid := range uint32(2) {
				m.appendEmails("a2", []fetcher.Email{{UID: 90 + uid, AccountID: "a2", Subject: "Older number 1", References: []string{"<m3-a2@example.com>"}}})
			}
		},
	}
	for viewName, view := range views {
		for changeName, change := range changes {
			t.Run(viewName+"/"+changeName, func(t *testing.T) {
				inbox := NewInbox(emails, accounts)
				inbox.SetSize(100, 10)
				view(inbox)
				for range inbox.visibleRows() + 1 {
					inbox.Update(pressKey(t, "j"))
				}
				change(inbox)
				rows, index, pages, screen := inbox.list.VisibleItems(), inbox.list.Index(), inbox.list.Paginator.TotalPages, inbox.View().Content

				inbox.allEmails, inbox.searchResults = slices.Clone(inbox.allEmails), slices.Clone(inbox.searchResults)
				inbox.updateList()
				if !reflect.DeepEqual(rows, inbox.list.VisibleItems()) || index != inbox.list.Index() || pages != inbox.list.Paginator.TotalPages || screen != inbox.View().Content {
					t.Errorf("cursor on %d, %d pages:\n%s\nbuilt anew, cursor on %d, %d pages:\n%s", index, pages, ansi.Strip(screen),
						inbox.list.Index(), inbox.list.Paginator.TotalPages, ansi.Strip(inbox.View().Content))
				}
			})
		}
	}
}

// TestSyncWithOneChangeReachesTheList changes one field of a listed email at a
// time, as a sync does that repairs a subject or brings a flag: the list then
// holds and shows what a new one does.
func TestSyncWithOneChangeReachesTheList(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: "you@example.com"}}
	fields := reflect.TypeFor[fetcher.Email]()
	for i := range fields.NumField() {
		for _, threaded := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/threaded=%v", fields.Field(i).Name, threaded), func(t *testing.T) {
				emails := layoutTestEmails(4, "a1")
				inbox := NewInbox(emails, accounts)
				inbox.SetDefaultThreaded(threaded)
				inbox.updateList()

				emails = slices.Clone(emails)
				switch field := reflect.ValueOf(&emails[2]).Elem().Field(i).Addr().Interface().(type) {
				case *string:
					*field = emails[0].MessageID
				case *[]string:
					*field = []string{emails[0].MessageID, "you@example.com"}
				case *uint32:
					*field = 99
				case *bool:
					*field = !*field
				case *time.Time:
					*field = field.AddDate(0, 0, -3)
				case *[]fetcher.Attachment:
					*field = []fetcher.Attachment{{Filename: "a.txt"}}
				default:
					t.Fatalf("no other value for a %T", field)
				}
				inbox.SetEmails(emails, accounts)
				want := NewInbox(emails, accounts)
				want.SetDefaultThreaded(threaded)
				want.updateList()
				if !reflect.DeepEqual(inbox.allEmails, want.allEmails) || !reflect.DeepEqual(inbox.emailsByAccount, want.emailsByAccount) {
					t.Error("the list still holds the email as it was")
				}
				if got, want := inbox.list.Items(), want.list.Items(); !reflect.DeepEqual(got, want) {
					t.Errorf("the rows are\n%+v\nwant\n%+v", got, want)
				}
			})
		}
	}
}

// TestEditedAccountReachesTheList: the app edits its accounts in place, so the
// list cannot tell from the slice that the next sync brings another address.
func TestEditedAccountReachesTheList(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	emails := layoutTestEmails(3, "a1")
	for i := range emails {
		emails[i].To = nil
	}
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: "you@example.com"}}
	inbox := NewInbox(emails, accounts)
	inbox.SetSize(100, 20)
	accounts[0].FetchEmail = "new@example.com"
	inbox.SetEmails(emails, accounts)
	if screen := ansi.Strip(inbox.View().Content); strings.Contains(screen, "me@example.com") || strings.Count(screen, "new@example.com") != 4 {
		t.Errorf("the tab and the three rows do not show the new address:\n%s", screen)
	}

	emails[1].To = []string{"shop@example.com"}
	one := accounts[:1]
	inbox = NewInbox(emails, one)
	inbox.SetSize(100, 20)
	one[0].CatchAll = true
	inbox.SetEmails(emails, one)
	if screen := ansi.Strip(inbox.View().Content); !strings.Contains(screen, "shop@example.com") {
		t.Errorf("the rows of a catch-all account do not show the recipient:\n%s", screen)
	}
}

// TestFilterTakesOnlyItsOwnResults: every typed character searches the rows
// side by side with the ones before it, and any of them can end last.
func TestFilterTakesOnlyItsOwnResults(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	subjects := func(inbox *Inbox) []string {
		rows := inbox.list.VisibleItems()
		shown := make([]string, len(rows))
		for i, li := range rows {
			shown[i] = li.(item).title
		}
		return shown
	}
	// results runs the search cmd starts. The other commands blink the cursor.
	var results func(cmd tea.Cmd) tea.Msg
	results = func(cmd tea.Cmd) tea.Msg {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			return results(batch[len(batch)-1])
		}
		return msg
	}
	press := func(inbox *Inbox, key string) tea.Cmd {
		_, cmd := inbox.Update(pressKey(t, key))
		return cmd
	}

	inbox := newScrollInbox(t, 30)
	press(inbox, config.Keybinds.Inbox.Filter)
	older, newer := results(press(inbox, "3")), results(press(inbox, "0"))
	inbox.Update(newer)
	inbox.Update(older)
	if got, want := subjects(inbox), []string{"Subject number 30"}; !slices.Equal(got, want) {
		t.Errorf("the filter 30 shows %q, want %q", got, want)
	}

	inbox = newScrollInbox(t, 30)
	press(inbox, config.Keybinds.Inbox.Filter)
	older = results(press(inbox, "3"))
	inbox.RemoveEmails([]uint32{13}, "a1")
	inbox.Update(older)
	if got := subjects(inbox); len(got) != 3 || slices.Contains(got, "Subject number 13") {
		t.Errorf("the results from before an email was removed brought it back: %q", got)
	}
}

// TestColumnsFitEveryDate compares the measured columns with the widths of all
// labels and dates, in every date format of the settings and some that only
// the config file allows, whose dates are not all equally wide.
func TestColumnsFitEveryDate(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	layouts := []string{
		(&config.Config{DateFormat: config.DateFormatEU}).GetDateFormat(),
		(&config.Config{DateFormat: config.DateFormatUS}).GetDateFormat(),
		(&config.Config{DateFormat: config.DateFormatISO}).GetDateFormat(),
		"", "02 January 2006", "Monday, 02 Jan 2006 3:04 PM", "1/02/2006", "2/01/06 15:4:5.999", "02.01.2006 15:04 MST",
	}
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: "someone.with.a.long.address@example.com"}}
	random := rand.New(rand.NewSource(1))
	// age is a random one, away from where the text of a date changes.
	age := func() time.Duration {
		switch random.Intn(4) {
		case 0:
			return time.Duration(random.Intn(60))*time.Minute + 30*time.Second
		case 1:
			return time.Duration(1+random.Intn(23))*time.Hour + 30*time.Minute
		case 2:
			return time.Duration(1+random.Intn(6))*24*time.Hour + 30*time.Minute
		default:
			return time.Duration(8*24+random.Intn(3*365*24))*time.Hour + time.Duration(random.Int63n(int64(time.Hour)))
		}
	}
	for _, language := range []string{"en", "de", "uk", "ja"} {
		if err := i18n.GetManager().SetLanguage(language); err != nil {
			t.Fatal(err)
		}
		for _, layout := range layouts {
			for _, detailed := range []bool{false, true} {
				for range 40 {
					emails := layoutTestEmails(1+random.Intn(12), accounts[random.Intn(2)].ID)
					for i := range emails {
						emails[i].To, emails[i].Date = nil, time.Now().Add(-age())
					}
					emails[0].Date = time.Time{}
					inbox := NewInbox(emails, accounts)
					inbox.detailedDates = detailed
					inbox.SetDateFormat(layout)

					var account, date, compact int
					for _, li := range inbox.list.Items() {
						it := li.(item)
						account = max(account, ansi.StringWidth(it.accountLabel()))
						date = max(date, ansi.StringWidth(inbox.rowDate(it, false)))
						compact = max(compact, ansi.StringWidth(inbox.rowDate(it, true)))
					}
					if inbox.accountWidth != account || inbox.dateWidth != date || inbox.compactDateWidth != compact {
						t.Fatalf("%s, layout %q, detailed %v: columns %d, %d and %d wide, want %d, %d and %d", language, layout, detailed,
							inbox.accountWidth, inbox.dateWidth, inbox.compactDateWidth, account, date, compact)
					}
				}
			}
		}
	}
}

// TestExtractEmailAddressLikeNetMail compares the short way to the address in
// a recipient with net/mail's.
func TestExtractEmailAddressLikeNetMail(t *testing.T) {
	names := []string{
		"", "Ann", "Ann Lee", "Łukasz Müller 日本", "O'Brien & Co", "a.b", "...", "Lee, Ann", `"Lee, Ann"`, "Ann (at work)", "(Ann)",
		"ann@example.com", "=?utf-8?q?Ann?=", "=?x-none?q?Ann?=", "Ann =?x-none?q?Ann?= Lee", "a=b", "Ann\tLee", "Ann\x7f", "Ann\xff", "Ann\xff Lee",
		"\ufffd", "[Ann]", "Friends:", "Ann;", `Ann\`, "Ann\u00a0Lee", "<Ann>",
	}
	addresses := []string{
		"ann@example.com", "a.b+c_d-e@x-y.example", "A1@B2", ".a@b.c", "a.@b.c", "a..b@c.d", "a@b.", "a@.b", "a@b..c", "a@b@c", "a b@c", "a @b", "a@ b",
		"a@", "@b", "@", "a", "", "ann@[127.0.0.1]", `"a b"@c`, "a/b=c@d", "łukasz@example.com", "ann@example.com>", "<ann@example.com", "a\x00@b", "a(b)@c", "a@b (c)",
	}
	for _, name := range names {
		for _, address := range addresses {
			for _, value := range []string{address, name + " <" + address + ">", name + "<" + address + ">", "\t" + name + "  <" + address + "> ", name + " <" + address, name + " " + address + ">"} {
				want := strings.TrimSpace(value)
				if parsed, err := mail.ParseAddress(want); err == nil {
					want = strings.TrimSpace(parsed.Address)
				} else {
					want = strings.Trim(want, "<>")
				}
				if got := extractEmailAddress(value); got != want {
					t.Errorf("extractEmailAddress(%q) = %q, want %q", value, got, want)
				}
			}
		}
	}
	for _, value := range []string{"ann@example.com", "Ann Lee <ann@example.com>", "Łukasz <l.m+x@example.com>"} {
		if n := testing.AllocsPerRun(10, func() { extractEmailAddress(value) }); n != 0 {
			t.Errorf("extractEmailAddress(%q) allocates %v times: it was parsed", value, n)
		}
	}
}

// TestThreadsDoNotNeedBrackets: the threads are those that the Message-IDs
// make as they are in the emails.
func TestThreadsDoNotNeedBrackets(t *testing.T) {
	ids := []string{"<a@x>", "a@x", "<A@x>", "< a@x >", "<<a@x>", "<a@x>>", "<a@x> <b@x>", "<b@x>", "see <a@x>", "<a@x>\n", "<>", "< >", "<", ">", ""}
	for _, id := range ids {
		for _, parent := range ids {
			var headers []threading.EmailHeader
			emails := []fetcher.Email{{UID: 1, MessageID: id}, {UID: 2, InReplyTo: parent}, {UID: 3, References: []string{parent, "<b@x>"}}}
			for i := range emails {
				emails[i].Subject = fmt.Sprint("Subject ", i)
				headers = append(headers, threading.EmailHeader{
					ID: emails[i].MessageID, InReplyTo: emails[i].InReplyTo, References: emails[i].References,
					Subject: emails[i].Subject, EmailID: inboxEmailID(emails[i]),
				})
			}
			if got, _ := new(Inbox).buildThreads(emails); !reflect.DeepEqual(got, threading.Build(headers)) {
				t.Errorf("an email %q and replies to %q make other threads", id, parent)
			}
		}
	}
}
