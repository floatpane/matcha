package tui

import (
	"fmt"
	"maps"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	threading "github.com/floatpane/jwz-go"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

type item struct {
	title, desc   string
	originalIndex int
	uid           uint32
	accountID     string
	accountEmail  string
	date          time.Time
	isRead        bool
	threadKey     string
	threadCount   int
	threadRoot    bool
	threadHeader  bool
	threadChild   bool
	threadDepth   int
	expanded      bool

	// sender, subject and accountTag are the texts the item's row shows,
	// worked out once by prepare; prepared tells they are set.
	sender, subject, accountTag string
	prepared                    bool
}

func (i item) Title() string       { return i.title }
func (i item) Description() string { return i.desc }
func (i item) FilterValue() string { return i.title + " " + i.desc }

func searchKey() string {
	if config.Keybinds.Inbox.Search != "" {
		return config.Keybinds.Inbox.Search
	}
	return "/"
}

func filterKey() string {
	if config.Keybinds.Inbox.Filter != "" {
		return config.Keybinds.Inbox.Filter
	}
	return "f"
}

func commandPaletteKey() string {
	return config.Keybinds.Global.CommandPalette
}

// normalizeInboxRowText replaces embedded line breaks and tabs with spaces so
// sender and subject text stay on the single list row.
func normalizeInboxRowText(s string) string {
	if !strings.ContainsAny(s, "\r\n\t") {
		return s
	}
	return labelSpaces.Replace(s)
}

// relativeDateKeys are the i18n keys a relative date is written with: the
// text for under a minute, then the plural messages for minutes, hours and
// days.
type relativeDateKeys struct {
	now, minutes, hours, days string
}

// Relative dates in full ("6 hours ago") and in the compact form of narrow
// rows ("6h").
var (
	fullDateKeys    = relativeDateKeys{now: "time.just_now", minutes: "time.minute_ago", hours: "time.hour_ago", days: "time.day_ago"}
	compactDateKeys = relativeDateKeys{now: "time.short_now", minutes: "time.short_minute", hours: "time.short_hour", days: "time.short_day"}
)

// formatInboxDate formats a time as relative unless detailed dates are enabled
// or the timestamp is older than a week. Absolute dates use the caller-supplied
// Go time layout.
// When layout is empty, falls back to the built-in short/long defaults.
func formatInboxDate(timestamp time.Time, layout string, detailedDates bool) string {
	return formatRowDate(timestamp, layout, detailedDates, false)
}

// formatRowDate is formatInboxDate for a row of the email list: compact
// writes a relative date in the short form ("6h" for "6 hours ago") and an
// older one in the compact layout ("27/11" for "27/11/2026 14:30", see
// compactDateLayout), which leave a narrow row's subject more room. Every
// date reads the same either way while detailed dates are on.
func formatRowDate(timestamp time.Time, layout string, detailedDates, compact bool) string {
	if timestamp.IsZero() {
		return ""
	}
	now := time.Now()
	if detailedDates {
		return formatAbsoluteDate(timestamp, layout, now)
	}
	keys := fullDateKeys
	if compact {
		keys = compactDateKeys
	}
	d := now.Sub(timestamp)

	switch {
	case d < time.Minute:
		return t(keys.now)
	case d < time.Hour:
		mins := int(d.Minutes())
		return tn(keys.minutes, mins, map[string]any{keyCount: mins})
	case d < 24*time.Hour:
		hours := int(d.Hours())
		return tn(keys.hours, hours, map[string]any{keyCount: hours})
	case d < 7*24*time.Hour:
		days := int(d.Hours() / 24)
		return tn(keys.days, days, map[string]any{keyCount: days})
	default:
		if compact {
			layout = compactDateLayout(layout, timestamp.Local().Year() != now.Year())
		}
		return formatAbsoluteDate(timestamp, layout, now)
	}
}

func formatAbsoluteDate(timestamp time.Time, layout string, now time.Time) string {
	timestamp = timestamp.Local()
	if layout != "" {
		return timestamp.Format(layout)
	}
	if timestamp.Year() == now.Year() {
		return timestamp.Format("Jan 02")
	}
	return timestamp.Format("Jan 02, 2006")
}

// parseSenderName extracts the display name from a "Name <email>" string,
// falling back to the local part of the email address.
func parseSenderName(from string) string {
	if idx := strings.Index(from, " <"); idx > 0 {
		return strings.TrimSpace(from[:idx])
	}
	// No display name — use local part of email
	if idx := strings.Index(from, "@"); idx > 0 {
		return from[:idx]
	}
	return from
}

// truncateEmail shortens an email for display. It measures display cells,
// so it never splits a multi-byte character.
func truncateEmail(email string) string {
	maxLength := 18

	if ansi.StringWidth(email) <= maxLength {
		return email
	}

	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return ansi.Truncate(email, maxLength-3, "") + "..."
	}

	local := parts[0]
	domain := parts[1]

	// Keep full domain visible (e.g. ...@gmail.com) and truncate local part first.
	if ansi.StringWidth(local) > 8 {
		return ansi.Truncate(local, 8, "") + "...@" + domain
	}

	return local + "@" + domain
}

// AccountTab represents a tab for an account
type AccountTab struct {
	ID    string
	Label string
	Email string
}

type Inbox struct {
	list               list.Model
	isFetching         bool
	isRefreshing       bool
	emailsCount        int
	totalEmailCount    int // actual number of emails (not threads) for status bar
	accounts           []config.Account
	emailsByAccount    map[string][]fetcher.Email
	allEmails          []fetcher.Email
	tabs               []AccountTab
	activeTabIndex     int
	width              int
	height             int
	currentAccountID   string // Empty means "ALL"
	emailCountByAcct   map[string]int
	mailbox            MailboxKind
	folderName         string          // Custom folder name override for title
	noMoreByAccount    map[string]bool // Per-account: true when pagination returns 0 results
	footerHintsContext func() inboxFooterContext
	pluginStatus       string // Persistent status text set by plugins
	pluginKeyBindings  []PluginKeyBinding
	searchOverlay      *SearchOverlay
	searchActive       bool
	searchQuery        string
	searchResults      []fetcher.Email
	removedHits        map[string]bool // Search results that RemoveEmails took off the list, by inboxEmailID
	unreadOnly         bool
	unreadFillPages    int
	pendingPages       int
	threaded           map[string]bool
	expanded           map[string]bool
	defaultThreaded    bool

	// Visual mode state (Vim-style multi-select)
	visualMode     bool              // Whether visual mode is active
	visualAnchor   int               // Index where visual selection started
	touched        bool              // Whether the user has used the list since the folder was opened
	selectedUIDs   map[uint32]string // map[uid]accountID for selected emails
	selectionOrder []uint32          // Ordered list of UIDs for display

	// dateFormat is the Go reference-time layout used for absolute dates
	// older than a week. When empty, the built-in defaults apply.
	dateFormat    string
	detailedDates bool

	// embedded is set when a FolderInbox shows the inbox: the folder inbox
	// draws the key-hint footer across the whole screen, so the inbox
	// leaves it out.
	embedded bool
	// loading shows the loading state instead of the empty one while a
	// folder's first emails are on their way (set by FolderInbox).
	loading bool
	// focused draws the list panel's border in the focus color: the folder
	// inbox sets it while a split preview could take the keys instead.
	focused bool
	// offset is the index, into the list's visible items, of the first row
	// drawn: the list scrolls row by row instead of by pages.
	offset int
	// unreadCount is the number of unread emails listed.
	unreadCount int
	// tabUnread is the number of unread emails of each account tab, in the
	// order of tabs (see countTabUnread).
	tabUnread []int
	// accountWidth and dateWidth are the widths of the rows' account and
	// date columns, measured over the whole list (see measureColumns) so
	// the columns keep their place while the list scrolls;
	// compactDateWidth is the date column's width on narrow rows, which
	// write dates in the compact form (see compactRowDates).
	accountWidth, dateWidth, compactDateWidth int
	// scroll is the scrollbar on the list panel's right border.
	scroll Scrollbar
	// pointer is where the pointer was last seen, in cells of the inbox.
	pointer pointerPos
	// clicks recognizes double clicks on rows.
	clicks clickTracker

	// rowAccounts are the accounts as the rows show them, and accountTags the
	// rows' account labels with the shortened form of each.
	rowAccounts []rowAccount
	accountTags map[string]string
	// threads and threadIndex are what buildThreads made of threadEmails, kept
	// since opening a conversation or an email changes neither.
	threads      []threading.Thread
	threadIndex  map[string]int
	threadEmails []fetcher.Email
	// filterRun numbers the searches for the rows a filter matches. They run
	// side by side, one per typed character, and only the last one counts.
	filterRun int
}

// rowAccount is what the rows show of an account.
type rowAccount struct {
	id, email, address string
	catchAll           bool
	// The other addresses that fetcher.CatchAllAddress goes by.
	login, sendAs, provider string
}

func rowAccountsOf(accounts []config.Account) []rowAccount {
	rows := make([]rowAccount, len(accounts))
	for i, acc := range accounts {
		email := accountDisplayEmail(acc)
		rows[i] = rowAccount{
			id: acc.ID, email: email, address: extractEmailAddress(email), catchAll: acc.CatchAll,
			login: acc.Email, sendAs: acc.SendAsEmail, provider: acc.ServiceProvider,
		}
	}
	return rows
}

// SetDateFormat configures the Go time layout used to render absolute
// dates in the email list. Pass the value returned by
// config.Config.GetDateFormat.
func (m *Inbox) SetDateFormat(layout string) {
	m.dateFormat = layout
	m.measureColumns()
}

// SetDetailedDates configures whether the email list should always render
// absolute dates instead of recent relative dates.
func (m *Inbox) SetDetailedDates(enabled bool) {
	m.detailedDates = enabled
	m.updateList()
}

func NewInbox(emails []fetcher.Email, accounts []config.Account) *Inbox {
	return NewInboxWithMailbox(emails, accounts, MailboxInbox)
}

func NewSentInbox(emails []fetcher.Email, accounts []config.Account) *Inbox {
	return NewInboxWithMailbox(emails, accounts, MailboxSent)
}

func NewTrashInbox(emails []fetcher.Email, accounts []config.Account) *Inbox {
	return NewInboxWithMailbox(emails, accounts, MailboxTrash)
}

func NewArchiveInbox(emails []fetcher.Email, accounts []config.Account) *Inbox {
	return NewInboxWithMailbox(emails, accounts, MailboxArchive)
}

func NewInboxWithMailbox(emails []fetcher.Email, accounts []config.Account, mailbox MailboxKind) *Inbox {
	// Build tabs: empty for single account, "ALL" + accounts for multiple
	tabs := make([]AccountTab, 0, 1+len(accounts))
	if len(accounts) <= 1 {
		tabs = []AccountTab{{ID: "", Label: "", Email: ""}}
	} else {
		tabs = append(tabs, AccountTab{ID: "", Label: "ALL", Email: ""})
		for _, acc := range accounts {
			// Use FetchEmail for display, fall back to Email if not set
			displayEmail := accountDisplayEmail(acc)
			tabs = append(tabs, AccountTab{ID: acc.ID, Label: displayEmail, Email: displayEmail})
		}
	}

	// Group emails by account
	emailsByAccount := make(map[string][]fetcher.Email)
	for _, email := range emails {
		emailsByAccount[email.AccountID] = append(emailsByAccount[email.AccountID], email)
	}

	// Track email counts per account
	emailCountByAcct := make(map[string]int)
	for accID, accEmails := range emailsByAccount {
		emailCountByAcct[accID] = len(accEmails)
	}

	inbox := &Inbox{
		accounts:         accounts,
		emailsByAccount:  emailsByAccount,
		allEmails:        dedupeEmailsForAccounts(emails, accounts),
		tabs:             tabs,
		activeTabIndex:   0,
		currentAccountID: "",
		emailCountByAcct: emailCountByAcct,
		mailbox:          mailbox,
		threaded:         make(map[string]bool),
		expanded:         make(map[string]bool),
		visualMode:       false,
		selectedUIDs:     make(map[uint32]string),
		selectionOrder:   []uint32{},
	}

	inbox.updateList()
	return inbox
}

// NewInboxSingleAccount creates an inbox for a single account (legacy support)
func NewInboxSingleAccount(emails []fetcher.Email) *Inbox {
	return NewInbox(emails, nil)
}

// updateList rebuilds the list from the emails to show. The filter stays, and
// so does the selected email, with the window around it: mail comes and goes
// while the user aims at a row, and a key must not hit another email than the
// one they see selected. Until they use the list, its first row is selected.
func (m *Inbox) updateList() {
	oldIndex := m.list.Index()
	selected, _ := m.list.SelectedItem().(item)
	var anchor item
	if rows := m.list.VisibleItems(); m.visualMode && m.visualAnchor < len(rows) {
		anchor, _ = rows[m.visualAnchor].(item)
	}
	filterState, filterInput := m.list.FilterState(), m.list.FilterInput

	displayEmails := m.displayEmails()
	m.emailsCount = len(displayEmails)
	m.totalEmailCount = len(displayEmails)
	m.unreadCount = countUnread(displayEmails)
	m.countTabUnread()

	var showAccountLabel bool
	if m.searchActive {
		showAccountLabel = len(m.accounts) > 1
	} else if m.currentAccountID == "" {
		showAccountLabel = len(m.accounts) > 1
	}

	if !showAccountLabel && len(m.accounts) == 1 && m.accounts[0].CatchAll {
		showAccountLabel = true
	}

	m.rowAccounts, m.accountTags = rowAccountsOf(m.accounts), make(map[string]string)
	items := m.itemsForEmails(displayEmails, showAccountLabel)

	// The inbox draws the list's window, title, counts and help itself;
	// the list model keeps the items, the filter and the selection.
	l := list.New(nil, itemDelegate{inbox: m}, 20, 14)
	l.SetShowTitle(false)
	l.SetShowFilter(false)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	l.FilterInput.Prompt = inboxFilterGlyph + " "
	l.FilterInput.SetStyles(ThemedTextInputStyles())
	// The items go in once, after the setters: each setter repaginates the
	// whole item set. A fresh list is unfiltered, so this returns no command.
	// The keys follow, as they were set on a list that already had its items.
	l.SetItems(items)
	setInboxListKeys(&l)

	m.list = l
	m.filterRun++
	if filterState != list.Unfiltered {
		m.list.SetFilterText(filterInput.Value())
		if filterState == list.Filtering {
			m.list.SetFilterState(filterState)
			m.list.FilterInput = filterInput
		}
	}
	m.measureColumns()
	m.sizeList()

	// An email that is gone leaves the cursor on its row, now the next one's.
	currentIndex := oldIndex
	if row := m.rowOf(selected); row >= 0 && m.touched {
		currentIndex = row
	}
	currentIndex = max(0, min(currentIndex, len(m.list.VisibleItems())-1))
	m.list.Select(currentIndex)
	if m.visualMode {
		if m.visualAnchor = m.rowOf(anchor); m.visualAnchor < 0 {
			m.exitVisualMode()
		}
	}
	// The rows moved: what was under the pointer is gone.
	m.pointer.clear()
	if m.offset > 0 {
		m.offset = max(0, m.offset+currentIndex-oldIndex)
	}
	m.followCursor(currentIndex)
}

// rowOf returns the index of the row that shows what it did before the list
// was rebuilt, or -1. A thread stays selected as it opens and closes.
func (m *Inbox) rowOf(it item) int {
	if it.uid == 0 && it.threadKey == "" {
		return -1
	}
	return slices.IndexFunc(m.list.VisibleItems(), func(li list.Item) bool {
		row, ok := li.(item)
		if !ok {
			return false
		}
		if it.threadRoot && row.threadRoot && it.threadKey == row.threadKey {
			return true
		}
		return it.uid != 0 && it.uid == row.uid && it.accountID == row.accountID
	})
}

// setInboxListKeys sets the list model's key bindings for the inbox: the
// configured navigation and filter keys, page keys on pgup/pgdown, no quit
// keys (the app quits) and no full help (the footer has one row).
func setInboxListKeys(l *list.Model) {
	l.DisableQuitKeybindings()
	l.KeyMap.ShowFullHelp = key.NewBinding()
	l.KeyMap.CloseFullHelp = key.NewBinding()
	l.KeyMap.Filter = key.NewBinding(key.WithKeys(filterKey()), key.WithHelp(filterKey(), t("inbox.filter")))
	l.KeyMap.NextPage = key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "next page"))
	l.KeyMap.PrevPage = key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "prev page"))
	l.KeyMap.CursorUp = key.NewBinding(
		key.WithKeys("up", kbKey(config.Keybinds.Global.NavUp, "k")),
		key.WithHelp(joinKeys("↑", kbKey(config.Keybinds.Global.NavUp, "k")), "up"),
	)
	l.KeyMap.CursorDown = key.NewBinding(
		key.WithKeys("down", kbKey(config.Keybinds.Global.NavDown, "j")),
		key.WithHelp(joinKeys("↓", kbKey(config.Keybinds.Global.NavDown, "j")), "down"),
	)
	if cancel := kbKey(config.Keybinds.Global.Cancel, "esc"); cancel != "esc" {
		l.KeyMap.ClearFilter = key.NewBinding(key.WithKeys(cancel), key.WithHelp(cancel, "clear filter"))
		l.KeyMap.CancelWhileFiltering = key.NewBinding(key.WithKeys(cancel), key.WithHelp(cancel, "cancel"))
	}
}

// countUnread counts the unread emails.
func countUnread(emails []fetcher.Email) int {
	n := 0
	for _, email := range emails {
		if !email.IsRead {
			n++
		}
	}
	return n
}

func (m *Inbox) displayEmails() []fetcher.Email {
	var emails []fetcher.Email
	switch {
	case m.searchActive:
		emails = m.filteredSearchResults()
	case m.currentAccountID == "":
		emails = m.allEmails
	default:
		emails = m.emailsByAccount[m.currentAccountID]
	}
	if !m.unreadOnly {
		return emails
	}
	unread := make([]fetcher.Email, 0, len(emails))
	for _, email := range emails {
		if !email.IsRead {
			unread = append(unread, email)
		}
	}
	return unread
}

func (m *Inbox) filteredSearchResults() []fetcher.Email {
	filtered := make([]fetcher.Email, 0, len(m.searchResults))
	for _, email := range m.searchResults {
		if (m.currentAccountID == "" || email.AccountID == m.currentAccountID) && !m.removedHits[inboxEmailID(email)] {
			filtered = append(filtered, email)
		}
	}
	return filtered
}

func (m *Inbox) accountLabelForEmail(email fetcher.Email) string {
	owner := slices.IndexFunc(m.rowAccounts, func(acc rowAccount) bool { return acc.id == email.AccountID })
	if owner >= 0 {
		if addr := fetcher.CatchAllAddress(email.To, &m.accounts[owner]); addr != "" {
			return addr
		}
	}

	// The first account among the recipients.
	first, label := len(m.rowAccounts), ""
	for _, recipient := range email.To {
		address := extractEmailAddress(recipient)
		if i := slices.IndexFunc(m.rowAccounts[:first], func(acc rowAccount) bool { return strings.EqualFold(acc.address, address) }); i >= 0 {
			first, label = i, address
		}
	}
	if first < len(m.rowAccounts) {
		return label
	}

	if owner >= 0 {
		return m.rowAccounts[owner].email
	}
	return ""
}

func dedupeEmailsForAccounts(emails []fetcher.Email, accounts []config.Account) []fetcher.Email {
	if len(emails) <= 1 {
		return slices.Clone(emails)
	}

	accountByID := make(map[string]config.Account, len(accounts))
	for _, acc := range accounts {
		accountByID[acc.ID] = acc
	}

	deduped := make([]fetcher.Email, 0, len(emails))
	indexByKey := make(map[string]int, len(emails))
	for _, email := range emails {
		key := emailDedupKey(email)
		if existingIndex, ok := indexByKey[key]; ok {
			existing := deduped[existingIndex]
			if !emailMatchesOwningAccount(existing, accountByID) && emailMatchesOwningAccount(email, accountByID) {
				deduped[existingIndex] = email
			}
			continue
		}
		indexByKey[key] = len(deduped)
		deduped = append(deduped, email)
	}
	return deduped
}

// shownCopy returns the email the list shows for email: email itself, or
// the copy of it another account holds, which took its place when the
// emails were merged (see dedupeEmailsForAccounts).
func (m *Inbox) shownCopy(email fetcher.Email) fetcher.Email {
	shown := m.displayEmails()
	if slices.ContainsFunc(shown, func(e fetcher.Email) bool {
		return e.UID == email.UID && e.AccountID == email.AccountID
	}) {
		return email
	}
	key := emailDedupKey(email)
	if i := slices.IndexFunc(shown, func(e fetcher.Email) bool { return emailDedupKey(e) == key }); i >= 0 {
		return shown[i]
	}
	return email
}

func emailDedupKey(email fetcher.Email) string {
	if email.MessageID != "" {
		return email.MessageID
	}
	// Malformed messages can omit Message-ID, so fall back to stable visible metadata.
	return fmt.Sprintf("%s|%s|%d", email.From, email.Subject, email.Date.UnixNano())
}

func emailMatchesOwningAccount(email fetcher.Email, accountByID map[string]config.Account) bool {
	acc, ok := accountByID[email.AccountID]
	if !ok {
		return false
	}
	fetchEmail := accountDisplayEmail(acc)
	for _, recipient := range email.To {
		if sameEmailAddress(recipient, fetchEmail) {
			return true
		}
	}
	return false
}

func accountDisplayEmail(acc config.Account) string {
	if acc.FetchEmail != "" {
		return acc.FetchEmail
	}
	return acc.Email
}

func sameEmailAddress(a, b string) bool {
	return strings.EqualFold(extractEmailAddress(a), extractEmailAddress(b))
}

func extractEmailAddress(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if address, ok := plainAddress(value); ok {
		return address
	}
	if addr, err := mail.ParseAddress(value); err == nil {
		return strings.TrimSpace(addr.Address)
	}
	return strings.Trim(value, "<>")
}

// plainAddress returns the address in "user@host" or "Name <user@host>", if
// value is so simple that net/mail would read it the same way. Its parser is
// slow for every recipient of every email listed.
func plainAddress(value string) (address string, ok bool) {
	name, address := "", value
	if rest, found := strings.CutSuffix(value, ">"); found {
		name, address, _ = strings.Cut(rest, "<")
	}
	local, domain, _ := strings.Cut(address, "@")
	return address, isDotAtom(local) && isDotAtom(domain) && !strings.ContainsFunc(name, func(r rune) bool {
		return r < ' ' || r == utf8.RuneError || strings.ContainsRune("()<>[]:;@\\,\"=\x7f", r)
	})
}

// isDotAtom reports whether s is words of letters, digits, -, _ and + with
// single dots between them.
func isDotAtom(s string) bool {
	word := false
	for i := range len(s) {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '_', c == '+':
			word = true
		case c == '.' && word:
			word = false
		default:
			return false
		}
	}
	return word
}

func (m *Inbox) itemsForEmails(displayEmails []fetcher.Email, showAccountLabel bool) []list.Item {
	if !m.isThreaded() {
		items := make([]list.Item, len(displayEmails))
		for i, email := range displayEmails {
			items[i] = m.itemForEmail(email, i, showAccountLabel).prepare()
		}
		return items
	}

	threads, emailIndex := m.buildThreads(displayEmails)
	var items []list.Item
	for _, thread := range threads {
		key := threadItemKey(thread.Root)
		root := firstEmailNode(thread.Root)
		if root == nil {
			continue
		}
		idx := emailIndex[root.EmailID]
		rootEmail := displayEmails[idx]
		latest := latestEmailNode(thread.Root)
		if latest == nil {
			latest = root
		}

		rootItem := m.itemForEmail(rootEmail, idx, showAccountLabel)
		rootItem.title = firstNonEmpty(root.Subject, thread.Subject)
		rootItem.desc = latest.Sender
		rootItem.date = thread.LatestAt
		rootItem.isRead = threadRead(displayEmails, emailIndex, thread.Root)
		rootItem.threadKey = key
		rootItem.threadCount = thread.Count
		rootItem.threadRoot = true
		rootItem.expanded = m.expanded[key]

		if m.expanded[key] {
			// When expanded, insert a thread header row for collapsing,
			// then render the root email as a clickable item, then children.
			headerItem := item{
				title:        firstNonEmpty(root.Subject, thread.Subject),
				desc:         latest.Sender,
				date:         thread.LatestAt,
				isRead:       threadRead(displayEmails, emailIndex, thread.Root),
				threadKey:    key,
				threadCount:  thread.Count,
				threadRoot:   true,
				threadHeader: true,
				expanded:     true,
			}
			items = append(items, headerItem)

			// Root email as a clickable item
			clickableRoot := m.itemForEmail(rootEmail, idx, showAccountLabel)
			clickableRoot.threadKey = key
			clickableRoot.threadCount = thread.Count
			clickableRoot.threadChild = true
			clickableRoot.threadDepth = 1
			items = append(items, clickableRoot)

			items = appendThreadChildren(items, m, displayEmails, emailIndex, showAccountLabel, thread.Root.Children, 2)
		} else {
			items = append(items, rootItem)
		}
	}
	for i, li := range items {
		items[i] = li.(item).prepare()
	}
	return items
}

// buildThreads groups emails into conversations; index maps the thread id
// of every email (see inboxEmailID) to its place in emails. It returns what
// it made last while emails is the same slice: only the read state of an email
// changes in place, and threads do not hold that.
func (m *Inbox) buildThreads(emails []fetcher.Email) (threads []threading.Thread, index map[string]int) {
	if len(emails) > 0 && len(emails) == len(m.threadEmails) && &emails[0] == &m.threadEmails[0] {
		return m.threads, m.threadIndex
	}
	index = make(map[string]int, len(emails))
	headers := make([]threading.EmailHeader, 0, len(emails))
	for i, email := range emails {
		id := inboxEmailID(email)
		index[id] = i
		references := make([]string, len(email.References))
		for j, reference := range email.References {
			references[j] = bareMessageID(reference)
		}
		headers = append(headers, threading.EmailHeader{
			ID:         bareMessageID(email.MessageID),
			InReplyTo:  bareMessageID(email.InReplyTo),
			References: references,
			Subject:    email.Subject,
			Date:       email.Date,
			EmailID:    id,
			Sender:     email.From,
		})
	}
	m.threads, m.threadIndex, m.threadEmails = threading.Build(headers), index, emails
	return m.threads, m.threadIndex
}

// bareMessageID takes the angle brackets off a Message-ID. The threading
// library would do it as well, but with regular expressions.
func bareMessageID(id string) string {
	if n := len(id); n > 2 && id[0] == '<' && id[n-1] == '>' && !strings.ContainsAny(id[1:n-1], "<>") {
		return id[1 : n-1]
	}
	return id
}

// openThreadOf opens the closed thread that holds email, which then has no
// row of its own, and reports whether it did.
func (m *Inbox) openThreadOf(email fetcher.Email) bool {
	if !m.isThreaded() {
		return false
	}
	threads, _ := m.buildThreads(m.displayEmails())
	id := inboxEmailID(email)
	for _, thread := range threads {
		if key := threadItemKey(thread.Root); !m.expanded[key] && threadHolds(thread.Root, id) {
			m.expanded[key] = true
			m.updateList()
			return true
		}
	}
	return false
}

// threadHolds reports whether the thread under node holds the email whose
// thread ID is emailID (see inboxEmailID).
func threadHolds(node *threading.ThreadNode, emailID string) bool {
	if node == nil {
		return false
	}
	if node.EmailID == emailID {
		return true
	}
	return slices.ContainsFunc(node.Children, func(child *threading.ThreadNode) bool {
		return threadHolds(child, emailID)
	})
}

func appendThreadChildren(items []list.Item, m *Inbox, emails []fetcher.Email, emailIndex map[string]int, showAccountLabel bool, nodes []*threading.ThreadNode, depth int) []list.Item {
	for _, node := range nodes {
		if node.EmailID != "" {
			idx := emailIndex[node.EmailID]
			child := m.itemForEmail(emails[idx], idx, showAccountLabel)
			child.threadChild = true
			child.threadDepth = depth
			items = append(items, child)
		}
		items = appendThreadChildren(items, m, emails, emailIndex, showAccountLabel, node.Children, depth+1)
	}
	return items
}

func (m *Inbox) itemForEmail(email fetcher.Email, index int, showAccountLabel bool) item {
	accountEmail := ""
	if showAccountLabel {
		accountEmail = m.accountLabelForEmail(email)
	}
	tag, ok := m.accountTags[accountEmail]
	if !ok {
		tag = truncateEmail(accountEmail)
		m.accountTags[accountEmail] = tag
	}

	return item{
		title:         email.Subject,
		desc:          email.From,
		originalIndex: index,
		uid:           email.UID,
		accountID:     email.AccountID,
		accountEmail:  accountEmail,
		accountTag:    tag,
		date:          email.Date,
		isRead:        email.IsRead,
	}
}

// getBaseTitle names what the inbox lists: its folder, or its mailbox.
func (m *Inbox) getBaseTitle() string {
	if m.folderName != "" {
		return folderDisplayName(m.folderName)
	}
	switch m.mailbox {
	case MailboxSent:
		return t("inbox.sent")
	case MailboxTrash:
		return t("inbox.trash")
	case MailboxArchive:
		return t("common.archive")
	default:
		return t("inbox.title")
	}
}

func (m *Inbox) folderKey() string {
	if m.folderName != "" {
		return m.folderName
	}
	return string(m.mailbox)
}

// SetDefaultThreaded sets the global default threading state used when no
// per-folder override exists. Pass Config.EnableThreaded.
func (m *Inbox) SetDefaultThreaded(v bool) {
	m.defaultThreaded = v
	// Drop the in-memory cache so the new default takes effect for folders
	// without an explicit override.
	m.threaded = nil
	m.expanded = nil
	m.updateList()
}

func (m *Inbox) isThreaded() bool {
	if m.threaded == nil {
		m.threaded = make(map[string]bool)
	}
	if m.expanded == nil {
		m.expanded = make(map[string]bool)
	}
	key := m.folderKey()
	if _, ok := m.threaded[key]; !ok {
		m.threaded[key] = config.IsFolderThreaded(key, m.defaultThreaded)
	}
	return m.threaded[key]
}

func (m *Inbox) toggleThreaded() {
	if m.threaded == nil {
		m.threaded = make(map[string]bool)
	}
	key := m.folderKey()
	next := !m.isThreaded()
	m.threaded[key] = next
	if !next {
		m.expanded = make(map[string]bool)
	}
	_ = config.SetFolderThreaded(key, next)
}

func (m *Inbox) toggleThreadedKey() string {
	if config.Keybinds.Inbox.ToggleThreaded != "" {
		return config.Keybinds.Inbox.ToggleThreaded
	}
	return "T"
}

func (m *Inbox) toggleUnreadOnlyKey() string {
	if config.Keybinds.Inbox.ToggleUnreadOnly != "" {
		return config.Keybinds.Inbox.ToggleUnreadOnly
	}
	return "U"
}

// maxUnreadFillPages caps how many pages the unread-only view loads on its
// own; a folder with little unread mail would otherwise be downloaded in full.
// Each key press allows another round.
const maxUnreadFillPages = 3

// continueUnreadFetch fills an unread-only view from subsequent pages when
// the loaded messages do not provide enough visible rows.
func (m *Inbox) continueUnreadFetch() tea.Cmd {
	if !m.unreadOnly || !m.shouldFetchMore() {
		return nil
	}
	if m.unreadFillPages >= maxUnreadFillPages {
		return nil
	}
	cmds := m.fetchMoreCmds()
	if len(cmds) == 0 {
		return nil
	}
	m.unreadFillPages++
	m.pendingPages = len(cmds)
	m.isFetching = true
	return tea.Batch(cmds...)
}

// pageDone records one finished page request. In the ALL tab every account
// is asked at once, so the view keeps loading until the last one answers.
func (m *Inbox) pageDone() {
	if m.pendingPages > 0 {
		m.pendingPages--
	}
	m.isFetching = m.pendingPages > 0
}

func (m *Inbox) Init() tea.Cmd {
	return nil
}

func (m *Inbox) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseClickMsg, tea.MouseWheelMsg:
		m.touched = true
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		return m, m.handleMouseWheel(msg)

	case tea.MouseClickMsg:
		return m, m.handleMouseClick(msg)

	case tea.MouseMotionMsg:
		// Pointer motion never reaches the list, which has no use for it.
		m.handleMouseMotion(msg)
		return m, nil

	case tea.MouseReleaseMsg:
		return m, m.handleMouseRelease()

	case tea.KeyPressMsg:
		m.unreadFillPages = 0
		if cmd, handled := m.handleKey(msg); handled {
			return m, cmd
		}

	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		if m.searchOverlay != nil {
			return m, nil
		}
		return m, m.fetchMoreIfNeeded()

	case SearchResultsMsg:
		if m.searchOverlay == nil {
			return m, nil
		}
		return m, m.searchOverlay.Update(msg, m.mailbox, m.currentAccountID)

	case ApplySearchResultsMsg:
		m.applySearchResults(msg.Query, msg.Emails)
		return m, nil

	case FetchingMoreEmailsMsg:
		if msg.FolderName != "" && msg.FolderName != m.folderKey() {
			return m, nil
		}
		m.isFetching = true
		return m, nil

	case FolderEmailsPageFailedMsg:
		if msg.FolderName == m.folderKey() {
			m.pageDone()
		}
		return m, nil

	case EmailsAppendedMsg:
		if msg.Mailbox != m.mailbox {
			return m, nil
		}
		m.pageDone()
		m.appendEmails(msg.AccountID, msg.Emails)
		return m, m.continueUnreadFetch()

	case RefreshingEmailsMsg:
		if msg.Mailbox == m.mailbox {
			m.isRefreshing = true
		}
		return m, nil

	case EmailsRefreshedMsg:
		// Only clear the refreshing indicator. The actual email data is
		// merged by the main model (preserving paginated emails) and
		// pushed to us via SetEmails, so we must not overwrite it here.
		if msg.Mailbox == m.mailbox {
			m.isRefreshing = false
		}
		return m, nil

	case filterResultMsg:
		if msg.run != m.filterRun {
			return m, nil
		}
		return m, m.updateListModel(msg.rows)
	}
	cmd := m.updateListModel(msg)
	if m.searchOverlay != nil { // pasted text
		cmd = tea.Batch(cmd, m.searchOverlay.Update(msg, m.mailbox, m.currentAccountID))
	}
	return m, cmd
}

// filterResultMsg are the rows a filter matches, with the number of the search
// that found them (see Inbox.filterRun).
type filterResultMsg struct {
	run  int
	rows list.FilterMatchesMsg
}

// withFilterRun makes cmd report the rows it finds as those of search run.
func withFilterRun(cmd tea.Cmd, run int) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		switch msg := cmd().(type) {
		case list.FilterMatchesMsg:
			return filterResultMsg{run: run, rows: msg}
		case tea.BatchMsg:
			for i, c := range msg {
				msg[i] = withFilterRun(c, run)
			}
			return msg
		default:
			return msg
		}
	}
}

// updateListModel passes msg on to the list model (keys it navigates or
// filters with, its own messages), keeps the cursor in the window, and asks
// for more mail when a key brings the window to the end of what is loaded.
func (m *Inbox) updateListModel(msg tea.Msg) tea.Cmd {
	index, count, filter := m.list.Index(), len(m.list.VisibleItems()), m.list.FilterValue()
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	if m.list.FilterValue() != filter {
		m.filterRun++
		cmd = withFilterRun(cmd, m.filterRun)
	}
	if m.list.Index() != index || len(m.list.VisibleItems()) != count {
		m.followCursor(index)
		m.updateVisualSelection()
	}
	if _, isKey := msg.(tea.KeyPressMsg); !isKey {
		return cmd // the app runs no command for many of its own messages
	}
	return tea.Batch(cmd, m.fetchMoreIfNeeded())
}

// handleKey handles the inbox's own keys and reports whether it did; the
// others go on to the list model.
func (m *Inbox) handleKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.searchOverlay != nil {
		if msg.String() == config.Keybinds.Global.Cancel {
			m.closeSearchOverlay()
			return nil, true
		}
		return m.searchOverlay.Update(msg, m.mailbox, m.currentAccountID), true
	}
	if m.list.FilterState() == list.Filtering {
		// Don't allow visual mode while filtering
		if m.visualMode {
			m.exitVisualMode()
		}
		return nil, false
	}
	if key.Matches(msg, m.list.KeyMap.NextPage, m.list.KeyMap.PrevPage) {
		pages := 1
		if key.Matches(msg, m.list.KeyMap.PrevPage) {
			pages = -1
		}
		m.pageBy(pages)
		m.updateVisualSelection()
		return m.fetchMoreIfNeeded(), true
	}
	kb := config.Keybinds
	switch msg.String() {
	case searchKey():
		m.openSearchOverlay()
		return m.searchOverlay.Init(), true
	case m.toggleThreadedKey():
		m.toggleThreaded()
		m.updateList()
		return nil, true
	case m.toggleUnreadOnlyKey():
		m.unreadOnly = !m.unreadOnly
		m.exitVisualMode()
		m.updateList()
		return m.continueUnreadFetch(), true
	case kb.Inbox.VisualMode:
		m.toggleVisualMode()
		return nil, true
	case kb.Global.Cancel:
		if m.searchActive {
			m.leaveSearch()
			m.updateList()
			return nil, true
		}
		if m.visualMode {
			// Exit visual mode on cancel key
			m.exitVisualMode()
			return nil, true
		}
	case kb.Global.NavDown, keyDown, kb.Global.NavUp, "up":
		if m.visualMode {
			// Let the list handle navigation first
			from := m.list.Index()
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(msg)
			m.followCursor(from)
			// Then update selection
			m.updateVisualSelection()
			return cmd, true
		}
	case "left", kb.Inbox.PrevTab:
		if len(m.tabs) > 1 {
			m.selectTab((m.activeTabIndex + len(m.tabs) - 1) % len(m.tabs))
			return m.continueUnreadFetch(), true
		}
	case keyRight, kb.Inbox.NextTab:
		if len(m.tabs) > 1 {
			m.selectTab((m.activeTabIndex + 1) % len(m.tabs))
			return m.continueUnreadFetch(), true
		}
	case kb.Inbox.Delete:
		return m.removeSelected(false)
	case kb.Inbox.Archive:
		return m.removeSelected(true)
	case kb.Inbox.Refresh:
		return m.refresh(), true
	case kb.Inbox.Open:
		if cmd := m.openSelected(); cmd != nil {
			return cmd, true
		}
		if _, ok := m.list.SelectedItem().(item); ok {
			return nil, true
		}
	}
	return nil, false
}

// toggleVisualMode enters visual mode, anchored at and picking the selected
// email, or leaves it.
func (m *Inbox) toggleVisualMode() {
	if m.visualMode {
		m.exitVisualMode()
		return
	}
	m.visualMode = true
	m.visualAnchor = m.list.Index()
	if selectedItem, ok := m.list.SelectedItem().(item); ok {
		m.selectedUIDs = map[uint32]string{selectedItem.uid: selectedItem.accountID}
		m.selectionOrder = []uint32{selectedItem.uid}
	}
}

// exitVisualMode leaves visual mode and drops the emails it picked.
func (m *Inbox) exitVisualMode() {
	m.visualMode = false
	m.selectedUIDs = make(map[uint32]string)
	m.selectionOrder = []uint32{}
}

// isPicked reports whether the item is picked in visual mode.
func (m *Inbox) isPicked(it item) bool {
	if !m.visualMode {
		return false
	}
	accountID, ok := m.selectedUIDs[it.uid]
	return ok && accountID == it.accountID
}

// leaveFolder drops everything that belongs to the folder shown until now, as
// UIDs mean another email in the next one.
func (m *Inbox) leaveFolder() {
	m.exitVisualMode()
	m.leaveSearch()
	m.closeSearchOverlay()
	m.isRefreshing, m.isFetching = false, false
	m.touched = false
	m.list.Select(0)
	m.offset = 0
}

// leaveSearch goes back from the results of a search to the folder.
func (m *Inbox) leaveSearch() {
	m.searchActive, m.searchQuery, m.searchResults = false, "", nil
	m.list.ResetFilter()
}

// selectTab shows the emails of account tab i, leaving visual mode.
func (m *Inbox) selectTab(i int) {
	m.activeTabIndex = i
	m.currentAccountID = m.tabs[i].ID
	m.exitVisualMode()
	m.list.ResetFilter()
	m.updateList()
}

// removeSelected deletes (or archives) the emails picked in visual mode,
// else the selected email. It reports false when there is nothing to
// remove, letting the key reach the list.
func (m *Inbox) removeSelected(archive bool) (tea.Cmd, bool) {
	mailbox := m.mailbox
	if m.visualMode && len(m.selectedUIDs) > 0 {
		uids := make([]uint32, len(m.selectionOrder))
		copy(uids, m.selectionOrder)
		accountID := ""
		for _, aid := range m.selectedUIDs {
			accountID = aid // Get any account (all should be same in single-account selection)
			break
		}
		m.exitVisualMode()
		if archive {
			return func() tea.Msg { return BatchArchiveEmailsMsg{UIDs: uids, AccountID: accountID, Mailbox: mailbox} }, true
		}
		return func() tea.Msg { return BatchDeleteEmailsMsg{UIDs: uids, AccountID: accountID, Mailbox: mailbox} }, true
	}
	selectedItem, ok := m.list.SelectedItem().(item)
	if !ok || selectedItem.uid == 0 {
		return nil, false
	}
	if archive {
		return func() tea.Msg {
			return ArchiveEmailMsg{UID: selectedItem.uid, AccountID: selectedItem.accountID, Mailbox: mailbox}
		}, true
	}
	return func() tea.Msg {
		return DeleteEmailMsg{UID: selectedItem.uid, AccountID: selectedItem.accountID, Mailbox: mailbox}
	}, true
}

// refresh asks the app to fetch the mailbox's newest emails.
func (m *Inbox) refresh() tea.Cmd {
	m.isRefreshing = true
	// Copy counts to avoid race conditions if used elsewhere (though here it's just passing data)
	counts := make(map[string]int)
	maps.Copy(counts, m.emailCountByAcct)
	mailbox := m.mailbox
	return func() tea.Msg {
		return RequestRefreshMsg{Mailbox: mailbox, Counts: counts}
	}
}

// appendEmails adds a page of an account's older emails, or records that
// the account has no more when the page is empty.
func (m *Inbox) appendEmails(accountID string, emails []fetcher.Email) {
	if len(emails) == 0 {
		if m.noMoreByAccount == nil {
			m.noMoreByAccount = make(map[string]bool)
		}
		m.noMoreByAccount[accountID] = true
		return
	}
	// Add emails to the appropriate account
	for _, email := range emails {
		m.emailsByAccount[email.AccountID] = append(m.emailsByAccount[email.AccountID], email)
		m.allEmails = append(m.allEmails, email)
	}
	m.emailCountByAcct[accountID] = len(m.emailsByAccount[accountID])
	m.updateList()
}

// openSearchOverlay opens the search box over the list.
func (m *Inbox) openSearchOverlay() {
	m.searchOverlay = NewSearchOverlay(m.width, m.height)
	m.searchOverlay.dateFormat, m.searchOverlay.detailedDates = m.dateFormat, m.detailedDates
	m.pointer.clear()
}

// closeSearchOverlay closes the search box.
func (m *Inbox) closeSearchOverlay() {
	m.searchOverlay = nil
	m.pointer.clear()
}

// applySearchResults lists the results of a search in place of the folder.
func (m *Inbox) applySearchResults(query backend.SearchQuery, emails []fetcher.Email) {
	m.closeSearchOverlay()
	m.searchActive = true
	m.searchQuery = query.Raw
	m.searchResults = dedupeEmailsForAccounts(emails, m.accounts)
	m.removedHits = make(map[string]bool)
	m.exitVisualMode()
	m.list.ResetFilter()
	m.updateList()
}

// fetchMoreIfNeeded returns the commands that request more mail when the
// window has reached the end of what is loaded, else nil.
func (m *Inbox) fetchMoreIfNeeded() tea.Cmd {
	if m.unreadOnly {
		return m.continueUnreadFetch()
	}
	if !m.shouldFetchMore() {
		return nil
	}
	cmds := m.fetchMoreCmds()
	m.pendingPages, m.isFetching = len(cmds), len(cmds) > 0
	return tea.Batch(cmds...)
}

// shouldFetchMore reports whether more mail should be requested: the window
// or the cursor reached the last loaded email, nothing is being fetched yet
// and the accounts may have more. Not while a filter or a search narrows the
// list: what it shows does not end where the loaded mail does.
func (m *Inbox) shouldFetchMore() bool {
	if m.isFetching || m.isRefreshing {
		return false
	}
	if m.searchActive {
		return false
	}
	if m.allAccountsExhausted() {
		return false
	}
	total := len(m.list.Items())
	if (total == 0 && !m.unreadOnly) || m.list.FilterState() != list.Unfiltered {
		return false
	}
	return m.offset+m.visibleRows() >= total || m.list.Index() >= total-1
}

// allAccountsExhausted returns true if all relevant accounts have no more emails to fetch.
func (m *Inbox) allAccountsExhausted() bool {
	if len(m.noMoreByAccount) == 0 {
		return false
	}
	if m.currentAccountID != "" {
		return m.noMoreByAccount[m.currentAccountID]
	}
	// "ALL" view: all accounts must be exhausted
	for _, acc := range m.accounts {
		if !m.noMoreByAccount[acc.ID] {
			return false
		}
	}
	return len(m.accounts) > 0
}

// fetchMoreCmds requests the next page of older emails of every account
// the list shows, at least a screenful of them.
func (m *Inbox) fetchMoreCmds() []tea.Cmd {
	var cmds []tea.Cmd
	limit := uint32(max(m.visibleRows(), 20))

	if m.currentAccountID == "" {
		if len(m.accounts) == 0 {
			return nil
		}
		for _, acc := range m.accounts {
			accountID := acc.ID
			if m.noMoreByAccount[accountID] {
				continue
			}
			offset := uint32(len(m.emailsByAccount[accountID]))
			cmds = append(cmds, func(id string, off uint32) tea.Cmd {
				return func() tea.Msg {
					return FetchMoreEmailsMsg{Offset: off, AccountID: id, Mailbox: m.mailbox, Limit: limit}
				}
			}(accountID, offset))
		}
		return cmds
	}

	if m.noMoreByAccount[m.currentAccountID] {
		return nil
	}
	offset := uint32(len(m.emailsByAccount[m.currentAccountID]))
	cmds = append(cmds, func(id string, off uint32) tea.Cmd {
		return func() tea.Msg {
			return FetchMoreEmailsMsg{Offset: off, AccountID: id, Mailbox: m.mailbox, Limit: limit}
		}
	}(m.currentAccountID, offset))
	return cmds
}

// openSelected opens the selected email, or expands/collapses a thread.
func (m *Inbox) openSelected() tea.Cmd {
	selectedItem, ok := m.list.SelectedItem().(item)
	if !ok {
		return nil
	}
	// Thread header row: collapse the thread
	if selectedItem.threadHeader {
		m.expanded[selectedItem.threadKey] = false
		m.updateList()
		return nil
	}
	// Collapsed thread root: expand it
	if selectedItem.threadRoot && selectedItem.threadCount > 1 && !selectedItem.expanded {
		m.expanded[selectedItem.threadKey] = true
		m.updateList()
		return nil
	}
	if selectedItem.uid == 0 {
		return nil
	}
	idx := selectedItem.originalIndex
	uid := selectedItem.uid
	accountID := selectedItem.accountID
	mailbox := m.mailbox
	var email *fetcher.Email
	if m.searchActive {
		email = m.GetEmailAtIndex(idx)
	}
	return func() tea.Msg {
		return ViewEmailMsg{Index: idx, UID: uid, AccountID: accountID, Mailbox: mailbox, Email: email}
	}
}

// GetCurrentAccountID returns the currently selected account ID
func (m *Inbox) GetCurrentAccountID() string {
	return m.currentAccountID
}

func (m *Inbox) IsSearchActive() bool {
	return m != nil && (m.searchOverlay != nil || m.searchActive)
}

func (m *Inbox) IsSearchOverlayOpen() bool {
	return m != nil && m.searchOverlay != nil
}

// IsFiltering reports whether the user is typing a list filter.
func (m *Inbox) IsFiltering() bool {
	return m != nil && m.list.FilterState() == list.Filtering
}

// TakesText implements TextTaker.
func (m *Inbox) TakesText() bool { return m.IsSearchOverlayOpen() || m.IsFiltering() }

func (m *Inbox) IsFilterActive() bool {
	return m != nil && (m.list.FilterState() == list.Filtering || m.list.FilterState() == list.FilterApplied)
}

// CancelCloses reports whether the cancel key closes or ends something in the
// list, rather than leave it.
func (m *Inbox) CancelCloses() bool {
	return m.visualMode || m.IsSearchActive() || m.IsFilterActive()
}

// GetEmailAtIndex returns the email at the given index for the current view
func (m *Inbox) GetEmailAtIndex(index int) *fetcher.Email {
	displayEmails := m.displayEmails()

	if index >= 0 && index < len(displayEmails) {
		return &displayEmails[index]
	}
	return nil
}

func (m *Inbox) GetMailbox() MailboxKind {
	return m.mailbox
}

// GetSelectedEmail returns the currently selected email, or nil if none is
// selected: the row that closes a thread is no email.
func (m *Inbox) GetSelectedEmail() *fetcher.Email {
	selectedItem, ok := m.list.SelectedItem().(item)
	if !ok || selectedItem.uid == 0 {
		return nil
	}
	return m.GetEmailAtIndex(selectedItem.originalIndex)
}

// MarkEmailAsRead marks an email as read by UID and account ID, updating it in all stores.
func (m *Inbox) MarkEmailAsRead(uid uint32, accountID string) {
	m.setRead(uid, accountID, true)
}

// MarkEmailAsUnread marks an email as unread by UID and account ID, updating it in all stores.
func (m *Inbox) MarkEmailAsUnread(uid uint32, accountID string) {
	m.setRead(uid, accountID, false)
}

// setRead sets an email's read state in every store the inbox lists from
// and updates its row. The list is rebuilt only where more than that changes:
// an unread-only list loses the row, and a conversation's sums up its emails.
func (m *Inbox) setRead(uid uint32, accountID string, read bool) {
	listed := false
	for _, emails := range [][]fetcher.Email{m.allEmails, m.emailsByAccount[accountID], m.searchResults} {
		for i := range emails {
			if emails[i].UID == uid && emails[i].AccountID == accountID {
				emails[i].IsRead = read
				listed = true
				break
			}
		}
	}
	if !listed {
		return
	}
	if m.unreadOnly || m.isThreaded() {
		m.updateList()
		return
	}
	m.unreadCount = countUnread(m.displayEmails())
	m.countTabUnread()
	index := m.list.Index()
	rows := slices.Clone(m.list.Items()) // a filter may be reading the old ones
	for i, li := range rows {
		if it, ok := li.(item); ok && it.uid == uid && it.accountID == accountID {
			it.isRead = read
			rows[i] = it
		}
	}
	if cmd := m.list.SetItems(rows); cmd != nil {
		// Filter again now so the filtered rows show the change.
		m.filterRun++
		m.list, _ = m.list.Update(cmd())
		m.sizeList()
		m.list.Select(index)
	}
}

// updateVisualSelection updates the selected UIDs based on anchor and current index
func (m *Inbox) updateVisualSelection() {
	if !m.visualMode {
		return
	}

	currentIdx := m.list.Index()
	start := m.visualAnchor
	end := currentIdx

	if start > end {
		start, end = end, start
	}

	// Clear and rebuild selection
	m.selectedUIDs = make(map[uint32]string)
	m.selectionOrder = []uint32{}

	// The anchor and the cursor index the rows on screen, not the mailbox (#1803).
	items := m.list.VisibleItems()
	firstAccountID := ""
	for i := start; i <= end && i < len(items); i++ {
		if itm, ok := items[i].(item); ok {
			if itm.uid == 0 {
				continue
			}
			// Ensure all selected emails are from the same account (prevent cross-account batch ops)
			if firstAccountID == "" {
				firstAccountID = itm.accountID
			}
			if itm.accountID != firstAccountID {
				// Don't add emails from different accounts
				continue
			}

			if _, exists := m.selectedUIDs[itm.uid]; !exists {
				m.selectedUIDs[itm.uid] = itm.accountID
				m.selectionOrder = append(m.selectionOrder, itm.uid)
			}
		}
	}
}

// RemoveEmails takes emails off the list and off the results of a search.
func (m *Inbox) RemoveEmails(uids []uint32, accountID string) {
	removed := fetcher.WithUIDs(accountID, uids)
	m.emailsByAccount[accountID] = slices.DeleteFunc(slices.Clone(m.emailsByAccount[accountID]), removed)
	m.allEmails = slices.DeleteFunc(slices.Clone(m.allEmails), removed)
	for _, e := range m.searchResults {
		if removed(e) {
			m.removedHits[inboxEmailID(e)] = true
		}
	}
	m.updateList()
}

// SetSize sets the width and height of the inbox, then updates the list.
func (m *Inbox) SetSize(width, height int) {
	if width != m.width || height != m.height {
		// The layout moved under the pointer.
		m.pointer.clear()
	}
	m.width = width
	m.height = height
	m.sizeList()
	m.followCursor(m.list.Index())
	if m.searchOverlay != nil {
		m.searchOverlay.Update(tea.WindowSizeMsg{Width: width, Height: height}, m.mailbox, m.currentAccountID)
	}
}

// SetFolderName sets a custom folder name for the inbox title.
func (m *Inbox) SetFolderName(name string) {
	if name == m.folderName {
		return
	}
	m.folderName = name
	m.updateList()
}

// SetPluginStatus sets a persistent status string from plugins, shown at
// the right end of the footer.
func (m *Inbox) SetPluginStatus(status string) {
	m.pluginStatus = status
}

// SetPluginKeyBindings sets the plugin-registered key bindings for display in the help bar.
func (m *Inbox) SetPluginKeyBindings(bindings []PluginKeyBinding) {
	m.pluginKeyBindings = bindings
}

// SetEmails updates all emails (used after fetch). Most fetches bring nothing
// new, and then the rows stay as they are.
func (m *Inbox) SetEmails(emails []fetcher.Email, accounts []config.Account) {
	allEmails := dedupeEmailsForAccounts(emails, accounts)
	emailsByAccount := make(map[string][]fetcher.Email)
	for _, email := range emails {
		emailsByAccount[email.AccountID] = append(emailsByAccount[email.AccountID], email)
	}
	// The rows' own copy of the accounts, as the app edits its accounts in place.
	sameRows := slices.Equal(rowAccountsOf(accounts), m.rowAccounts) &&
		slices.EqualFunc(allEmails, m.allEmails, sameRow) &&
		maps.EqualFunc(emailsByAccount, m.emailsByAccount, func(a, b []fetcher.Email) bool { return slices.EqualFunc(a, b, sameRow) })

	m.accounts = accounts
	m.noMoreByAccount = make(map[string]bool)
	for _, acc := range accounts {
		// The app syncs whole folders. Only a JMAP server may list fewer
		// emails than there are.
		m.noMoreByAccount[acc.ID] = acc.Protocol != "jmap"
	}
	m.pendingPages = 0
	if sameRows {
		// In place, to keep the conversations that were built from them.
		copy(m.allEmails, allEmails)
		for id, accountEmails := range emailsByAccount {
			copy(m.emailsByAccount[id], accountEmails)
		}
		m.measureColumns() // relative dates have changed since
		return
	}
	m.allEmails = allEmails
	m.emailsByAccount = emailsByAccount

	// Rebuild tabs: empty for single account, "ALL" + accounts for multiple
	tabs := make([]AccountTab, 0, 1+len(accounts))
	if len(accounts) <= 1 {
		tabs = []AccountTab{{ID: "", Label: "", Email: ""}}
	} else {
		tabs = append(tabs, AccountTab{ID: "", Label: "ALL", Email: ""})
		for _, acc := range accounts {
			displayEmail := accountDisplayEmail(acc)
			tabs = append(tabs, AccountTab{ID: acc.ID, Label: displayEmail, Email: displayEmail})
		}
	}
	m.tabs = tabs

	// Update email counts
	m.emailCountByAcct = make(map[string]int)
	for accID, accEmails := range m.emailsByAccount {
		m.emailCountByAcct[accID] = len(accEmails)
	}

	m.updateList()
}

// sameRow reports whether a and b make the same row, alone and in a
// conversation.
func sameRow(a, b fetcher.Email) bool {
	return a.UID == b.UID && a.AccountID == b.AccountID && a.IsRead == b.IsRead && a.Date.Equal(b.Date) &&
		a.From == b.From && a.Subject == b.Subject && slices.Equal(a.To, b.To) &&
		a.MessageID == b.MessageID && a.InReplyTo == b.InReplyTo && slices.Equal(a.References, b.References)
}

func inboxEmailID(email fetcher.Email) string {
	return email.AccountID + ":" + strconv.FormatUint(uint64(email.UID), 10)
}

func threadItemKey(node *threading.ThreadNode) string {
	if node == nil {
		return ""
	}
	if node.EmailID != "" {
		return node.EmailID
	}
	for _, child := range node.Children {
		if key := threadItemKey(child); key != "" {
			return key
		}
	}
	return ""
}

func firstEmailNode(node *threading.ThreadNode) *threading.ThreadNode {
	if node == nil {
		return nil
	}
	if node.EmailID != "" {
		return node
	}
	for _, child := range node.Children {
		if first := firstEmailNode(child); first != nil {
			return first
		}
	}
	return nil
}

func latestEmailNode(node *threading.ThreadNode) *threading.ThreadNode {
	if node == nil {
		return nil
	}
	var latest *threading.ThreadNode
	if node.EmailID != "" {
		latest = node
	}
	for _, child := range node.Children {
		candidate := latestEmailNode(child)
		if candidate == nil {
			continue
		}
		if latest == nil || candidate.Date.After(latest.Date) ||
			(candidate.Date.Equal(latest.Date) && candidate.EmailID < latest.EmailID) {
			latest = candidate
		}
	}
	return latest
}

func threadRead(emails []fetcher.Email, emailIndex map[string]int, node *threading.ThreadNode) bool {
	if node == nil {
		return true
	}
	read := true
	if node.EmailID != "" {
		if idx, ok := emailIndex[node.EmailID]; ok && !emails[idx].IsRead {
			read = false
		}
	}
	for _, child := range node.Children {
		if !threadRead(emails, emailIndex, child) {
			read = false
		}
	}
	return read
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
