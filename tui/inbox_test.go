package tui

import (
	"bytes"
	"fmt"
	"image/color"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

func collectMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}

	// Try type assertion to see if it's a BatchMsg
	if batch, ok := msg.(tea.BatchMsg); ok {
		var msgs []tea.Msg
		for _, m := range batch {
			msgs = append(msgs, collectMsgs(m)...)
		}
		return msgs
	}

	// Otherwise it's a regular message
	return []tea.Msg{msg}
}

// TestInboxUpdate verifies the state transitions in the inbox view.
func TestInboxUpdate(t *testing.T) {
	// Create sample accounts
	accounts := []config.Account{
		{ID: "account-1", Email: "test1@example.com", Name: "Test User 1"},
		{ID: "account-2", Email: "test2@example.com", Name: "Test User 2"},
	}

	// Create a sample list of emails.
	sampleEmails := []fetcher.Email{
		{UID: 1, From: "a@example.com", Subject: "Email 1", Date: time.Now(), AccountID: "account-1"},
		{UID: 2, From: "b@example.com", Subject: "Email 2", Date: time.Now().Add(-time.Hour), AccountID: "account-1"},
		{UID: 3, From: "c@example.com", Subject: "Email 3", Date: time.Now().Add(-2 * time.Hour), AccountID: "account-2"},
	}

	inbox := NewInbox(sampleEmails, accounts)

	t.Run("Select email to view", func(t *testing.T) {
		// By default, the first item is selected (index 0).
		// Move down to the second item (index 1).
		inbox.list, _ = inbox.list.Update(tea.KeyPressMsg{Code: tea.KeyDown})

		// Simulate pressing Enter to view the selected email.
		_, cmd := inbox.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("Expected a command, but got nil.")
		}

		// Check the resulting message.
		msg := cmd()
		viewMsg, ok := msg.(ViewEmailMsg)
		if !ok {
			t.Fatalf("Expected a ViewEmailMsg, but got %T", msg)
		}

		// The index should match the selected item in the list.
		expectedIndex := 1
		if viewMsg.Index != expectedIndex {
			t.Errorf("Expected index %d, but got %d", expectedIndex, viewMsg.Index)
		}

		// Verify UID and AccountID are passed correctly
		expectedUID := uint32(2) // Second email has UID 2
		if viewMsg.UID != expectedUID {
			t.Errorf("Expected UID %d, but got %d", expectedUID, viewMsg.UID)
		}

		expectedAccountID := "account-1" // Second email belongs to account-1
		if viewMsg.AccountID != expectedAccountID {
			t.Errorf("Expected AccountID %q, but got %q", expectedAccountID, viewMsg.AccountID)
		}
	})
}

// TestInboxMultiAccountTabs verifies that tabs are created for multiple accounts.
func TestInboxMultiAccountTabs(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "test1@example.com", Name: "User 1"},
		{ID: "account-2", Email: "mail.example.com", FetchEmail: "test2@example.com", Name: "User 2"},
	}

	emails := []fetcher.Email{
		{UID: 1, From: "sender@example.com", Subject: "Test", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)

	// Should have 3 tabs: ALL + 2 accounts
	if len(inbox.tabs) != 3 {
		t.Errorf("Expected 3 tabs, got %d", len(inbox.tabs))
	}

	// First tab should be "ALL"
	if inbox.tabs[0].ID != "" {
		t.Errorf("Expected first tab ID to be empty (ALL), got %q", inbox.tabs[0].ID)
	}
	if inbox.tabs[0].Label != "ALL" {
		t.Errorf("Expected first tab label to be 'ALL', got %q", inbox.tabs[0].Label)
	}
	if inbox.tabs[1].Label != "test1@example.com" {
		t.Errorf("Expected first account tab to use FetchEmail, got %q", inbox.tabs[1].Label)
	}

	inbox.SetEmails(emails, accounts)
	if inbox.tabs[1].Label != "test1@example.com" || inbox.tabs[1].Email != "test1@example.com" {
		t.Errorf("Expected SetEmails to preserve FetchEmail tab display, got label=%q email=%q", inbox.tabs[1].Label, inbox.tabs[1].Email)
	}
}

func TestInboxSearchResultsFilterByActiveAccountTab(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "first@example.com"},
		{ID: "account-2", Email: "mail.example.com", FetchEmail: "second@example.com"},
	}

	inbox := NewInbox(nil, accounts)
	query := backend.ParseSearchQuery("quarterly")
	results := []fetcher.Email{
		{UID: 1, From: "a@example.com", To: []string{"first@example.com"}, Subject: "First", AccountID: "account-1"},
		{UID: 2, From: "b@example.com", To: []string{"second@example.com"}, Subject: "Second", AccountID: "account-2"},
	}

	model, _ := inbox.Update(ApplySearchResultsMsg{Query: query, Emails: results})
	inbox = model.(*Inbox)
	if got := len(inbox.list.Items()); got != 2 {
		t.Fatalf("expected all search results initially, got %d", got)
	}

	model, _ = inbox.Update(tea.KeyPressMsg{Code: tea.KeyRight, Text: "right"})
	inbox = model.(*Inbox)
	if got := len(inbox.list.Items()); got != 1 {
		t.Fatalf("expected account-filtered search results after tab switch, got %d", got)
	}
	item, ok := inbox.list.Items()[0].(item)
	if !ok {
		t.Fatalf("expected inbox item, got %T", inbox.list.Items()[0])
	}
	if item.accountID != "account-1" {
		t.Fatalf("expected account-1 result after first account tab, got %q", item.accountID)
	}

	email := inbox.GetEmailAtIndex(0)
	if email == nil || email.UID != 1 {
		t.Fatalf("GetEmailAtIndex should use filtered search results, got %#v", email)
	}
}

func TestInboxUnreadOnlyFiltersCurrentAccountAndUpdatesAfterRead(t *testing.T) {
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com"}, {ID: "b", FetchEmail: "b@example.com"}}
	emails := []fetcher.Email{
		{UID: 1, AccountID: "a", Subject: "A read", IsRead: true},
		{UID: 2, AccountID: "a", Subject: "A unread"},
		{UID: 3, AccountID: "b", Subject: "B unread"},
	}
	inbox := NewInbox(emails, accounts)
	inbox.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	if got := len(inbox.list.Items()); got != 2 {
		t.Fatalf("ALL unread view has %d items, want 2", got)
	}
	inbox.Update(tea.KeyPressMsg{Code: tea.KeyRight, Text: "right"})
	if got := len(inbox.list.Items()); got != 1 {
		t.Fatalf("account A unread view has %d items, want 1", got)
	}
	inbox.MarkEmailAsRead(2, "a")
	if got := len(inbox.list.Items()); got != 0 {
		t.Fatalf("read message remained in unread view: %d items", got)
	}
	inbox.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	if got := len(inbox.list.Items()); got != 2 {
		t.Fatalf("account A full view has %d items, want 2", got)
	}
}

func TestInboxUnreadOnlyPaginatesPastReadMessages(t *testing.T) {
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com"}, {ID: "b", FetchEmail: "b@example.com"}}
	inbox := NewInbox([]fetcher.Email{{UID: 1, AccountID: "a", IsRead: true}}, accounts)
	_, cmd := inbox.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	if cmd == nil {
		t.Fatal("empty unread view should fetch another page")
	}
	var got []string
	for _, msg := range collectMsgs(cmd) {
		if fetch, ok := msg.(FetchMoreEmailsMsg); ok {
			got = append(got, fetch.AccountID)
		}
	}
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("requested accounts %v, want a and b at once", got)
	}
	inbox.Update(EmailsAppendedMsg{Mailbox: MailboxInbox, AccountID: "a"})
	inbox.Update(EmailsAppendedMsg{Mailbox: MailboxInbox, AccountID: "b", Emails: []fetcher.Email{{UID: 2, AccountID: "b", Subject: "unread"}}})
	if got := len(inbox.list.Items()); got != 1 {
		t.Fatalf("unread page did not appear: %d items", got)
	}
}

func TestInboxUnreadOnlyStopsAutoFetchingAfterCap(t *testing.T) {
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com"}}
	inbox := NewInbox([]fetcher.Email{{UID: 1, AccountID: "a", IsRead: true}}, accounts)
	_, cmd := inbox.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	for page := 2; page <= maxUnreadFillPages+1; page++ {
		if cmd == nil {
			t.Fatalf("auto-fetch stopped before page %d", page)
		}
		_, cmd = inbox.Update(EmailsAppendedMsg{Mailbox: MailboxInbox, AccountID: "a", Emails: []fetcher.Email{{UID: uint32(page), AccountID: "a", IsRead: true}}})
	}
	if cmd != nil {
		t.Fatalf("unread view kept fetching past %d pages", maxUnreadFillPages)
	}
	if !strings.Contains(inbox.listInfo(), "older mail not loaded") {
		t.Fatalf("list info %q does not say older mail was not loaded", inbox.listInfo())
	}
	if _, cmd = inbox.Update(tea.KeyPressMsg{Code: 'j', Text: "j"}); cmd == nil {
		t.Fatal("a key press should allow another page")
	}
}

func TestInboxAllAccountsDedupesSharedMailboxByMessageID(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "edu@andrinoff.com"},
		{ID: "account-2", Email: "mail.example.com", FetchEmail: "me@andrinoff.com"},
		{ID: "account-3", Email: "mail.example.com", FetchEmail: "business@andrinoff.com"},
	}
	emails := []fetcher.Email{
		{UID: 81, MessageID: "<shared@example.com>", From: "drew@example.com", To: []string{"business@andrinoff.com"}, Subject: "Hey", AccountID: "account-1"},
		{UID: 82, MessageID: "<shared@example.com>", From: "drew@example.com", To: []string{"business@andrinoff.com"}, Subject: "Hey", AccountID: "account-2"},
		{UID: 83, MessageID: "<shared@example.com>", From: "drew@example.com", To: []string{"business@andrinoff.com"}, Subject: "Hey", AccountID: "account-3"},
	}

	inbox := NewInbox(emails, accounts)
	if got := len(inbox.allEmails); got != 1 {
		t.Fatalf("expected all accounts view to dedupe shared mailbox copies, got %d", got)
	}
	if got := len(inbox.emailsByAccount["account-1"]); got != 1 {
		t.Fatalf("expected per-account bucket to remain unchanged, got %d", got)
	}
	row := inbox.list.Items()[0].(item)
	if row.accountEmail != "business@andrinoff.com" {
		t.Fatalf("expected deduped row label to match recipient account, got %q", row.accountEmail)
	}
	if row.accountID != "account-3" {
		t.Fatalf("expected canonical row to use matching account copy, got %q", row.accountID)
	}
}

func TestInboxSearchResultsDedupedAcrossAccounts(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "edu@andrinoff.com"},
		{ID: "account-2", Email: "mail.example.com", FetchEmail: "business@andrinoff.com"},
	}
	inbox := NewInbox(nil, accounts)
	query := backend.ParseSearchQuery("osc8")
	results := []fetcher.Email{
		{UID: 81, MessageID: "<shared@example.com>", From: "drew@example.com", To: []string{"business@andrinoff.com"}, Subject: "Hey", AccountID: "account-1"},
		{UID: 82, MessageID: "<shared@example.com>", From: "drew@example.com", To: []string{"business@andrinoff.com"}, Subject: "Hey", AccountID: "account-2"},
	}

	model, _ := inbox.Update(ApplySearchResultsMsg{Query: query, Emails: results})
	inbox = model.(*Inbox)
	if got := len(inbox.searchResults); got != 1 {
		t.Fatalf("expected search results to dedupe shared mailbox copies, got %d", got)
	}
	row := inbox.list.Items()[0].(item)
	if row.accountEmail != "business@andrinoff.com" {
		t.Fatalf("expected search result label to match recipient account, got %q", row.accountEmail)
	}
}

func TestInboxAllAccountsDoesNotDedupeWhenMessageIDDiffers(t *testing.T) {
	date := time.Now()
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "first@example.com"},
		{ID: "account-2", Email: "mail.example.com", FetchEmail: "second@example.com"},
	}
	emails := []fetcher.Email{
		{UID: 1, MessageID: "<one@example.com>", From: "sender@example.com", To: []string{"first@example.com"}, Subject: "Same", Date: date, AccountID: "account-1"},
		{UID: 2, MessageID: "<two@example.com>", From: "sender@example.com", To: []string{"second@example.com"}, Subject: "Same", Date: date, AccountID: "account-2"},
	}

	inbox := NewInbox(emails, accounts)
	if got := len(inbox.allEmails); got != 2 {
		t.Fatalf("expected distinct Message-ID emails to remain visible, got %d", got)
	}
}

func TestInboxAccountLabelUsesMatchingRecipient(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "first@example.com"},
		{ID: "account-2", Email: "mail.example.com", FetchEmail: "second@example.com"},
	}
	emails := []fetcher.Email{
		{UID: 1, MessageID: "<first@example.com>", From: "a@example.com", To: []string{"Shared <shared@example.com>", "Second <second@example.com>"}, Subject: "First", AccountID: "account-1"},
		{UID: 2, From: "b@example.com", To: []string{"shared@example.com"}, Subject: "Fallback", AccountID: "account-2"},
	}

	inbox := NewInbox(emails, accounts)
	first := inbox.list.Items()[0].(item)
	if first.accountEmail != "second@example.com" {
		t.Fatalf("expected cross-account matching To recipient for account label, got %q", first.accountEmail)
	}
	second := inbox.list.Items()[1].(item)
	if second.accountEmail != "second@example.com" {
		t.Fatalf("expected FetchEmail fallback for unmatched recipient, got %q", second.accountEmail)
	}
}

func TestInboxCatchAllLabelIsAnAddressOfTheAccount(t *testing.T) {
	accounts := []config.Account{{ID: "account-1", Email: "me@mine.example", CatchAll: true}}
	emails := []fetcher.Email{
		{UID: 1, From: "a@example.com", To: []string{"bob@elsewhere.example", "sales@mine.example"}, Subject: "Alias", AccountID: "account-1"},
		{UID: 2, From: "b@example.com", To: []string{"list@lists.example"}, Subject: "Mailing list", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)
	for i, want := range []string{"sales@mine.example", "me@mine.example"} {
		if row := inbox.list.Items()[i].(item); row.accountEmail != want {
			t.Errorf("%s: the row names %q, want %q", row.title, row.accountEmail, want)
		}
	}
}

func TestInboxOpenSearchResultEmbedsEmailInViewMsg(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "mail.example.com", FetchEmail: "first@example.com"},
	}
	inbox := NewInbox(nil, accounts)
	searchResult := fetcher.Email{UID: 42, MessageID: "<search@example.com>", From: "sender@example.com", To: []string{"first@example.com"}, Subject: "Search", AccountID: "account-1"}
	model, _ := inbox.Update(ApplySearchResultsMsg{Query: backend.ParseSearchQuery("search"), Emails: []fetcher.Email{searchResult}})
	inbox = model.(*Inbox)

	_, cmd := inbox.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected open command")
	}
	msg := cmd()
	viewMsg, ok := msg.(ViewEmailMsg)
	if !ok {
		t.Fatalf("expected ViewEmailMsg, got %T", msg)
	}
	if viewMsg.Email == nil {
		t.Fatal("expected search result email to be embedded")
	}
	if viewMsg.Email.UID != searchResult.UID || viewMsg.Email.MessageID != searchResult.MessageID {
		t.Fatalf("embedded email mismatch: %#v", viewMsg.Email)
	}
}

func TestInboxClientSideFilterKeyStartsListFilter(t *testing.T) {
	accounts := []config.Account{{ID: "account-1", Email: "test@example.com"}}
	emails := []fetcher.Email{{UID: 1, From: "sender@example.com", Subject: "Test", AccountID: "account-1"}}

	inbox := NewInbox(emails, accounts)
	model, _ := inbox.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	inbox = model.(*Inbox)

	if inbox.list.FilterState() != list.Filtering {
		t.Fatalf("expected client-side filter state %s, got %s", list.Filtering, inbox.list.FilterState())
	}
}

// TestInboxSingleAccount verifies behavior with a single account.
func TestInboxSingleAccount(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test@example.com"},
	}

	emails := []fetcher.Email{
		{UID: 1, From: "sender@example.com", Subject: "Test", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)

	// Should have 0 tabs (visually)
	if len(inbox.tabs) != 1 {
		t.Errorf("Expected 1 phantom tab, got %d", len(inbox.tabs))
	}
}

// TestInboxNoAccounts verifies behavior with no accounts (legacy/edge case).
func TestInboxNoAccounts(t *testing.T) {
	emails := []fetcher.Email{
		{UID: 1, From: "sender@example.com", Subject: "Test"},
	}

	inbox := NewInbox(emails, nil)

	// Should have 1 tab: ALL only
	if len(inbox.tabs) != 1 {
		t.Errorf("Expected 1 tab, got %d", len(inbox.tabs))
	}
}

// TestInboxDeleteEmailMsg verifies that delete messages include account ID.
func TestInboxDeleteEmailMsg(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test@example.com"},
	}

	emails := []fetcher.Email{
		{UID: 123, From: "sender@example.com", Subject: "Test", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)

	// Simulate pressing 'd' to delete
	_, cmd := inbox.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	if cmd == nil {
		t.Fatal("Expected a command, but got nil.")
	}

	msg := cmd()
	deleteMsg, ok := msg.(DeleteEmailMsg)
	if !ok {
		t.Fatalf("Expected a DeleteEmailMsg, but got %T", msg)
	}

	if deleteMsg.UID != 123 {
		t.Errorf("Expected UID 123, got %d", deleteMsg.UID)
	}

	if deleteMsg.AccountID != "account-1" {
		t.Errorf("Expected AccountID 'account-1', got %q", deleteMsg.AccountID)
	}
}

// TestInboxArchiveEmailMsg verifies that archive messages include account ID.
func TestInboxArchiveEmailMsg(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test@example.com"},
	}

	emails := []fetcher.Email{
		{UID: 456, From: "sender@example.com", Subject: "Test", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)

	// Simulate pressing 'a' to archive
	_, cmd := inbox.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if cmd == nil {
		t.Fatal("Expected a command, but got nil.")
	}

	msg := cmd()
	archiveMsg, ok := msg.(ArchiveEmailMsg)
	if !ok {
		t.Fatalf("Expected an ArchiveEmailMsg, but got %T", msg)
	}

	if archiveMsg.UID != 456 {
		t.Errorf("Expected UID 456, got %d", archiveMsg.UID)
	}

	if archiveMsg.AccountID != "account-1" {
		t.Errorf("Expected AccountID 'account-1', got %q", archiveMsg.AccountID)
	}
}

// TestInboxRemoveEmail verifies that emails can be removed from the inbox.
func TestInboxRemoveEmail(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test@example.com"},
	}

	emails := []fetcher.Email{
		{UID: 1, From: "a@example.com", Subject: "Email 1", AccountID: "account-1"},
		{UID: 2, From: "b@example.com", Subject: "Email 2", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)

	// Remove the first email
	inbox.RemoveEmails([]uint32{1}, "account-1")

	// Check that only one email remains
	if len(inbox.allEmails) != 1 {
		t.Errorf("Expected 1 email after removal, got %d", len(inbox.allEmails))
	}

	if inbox.allEmails[0].UID != 2 {
		t.Errorf("Expected remaining email UID to be 2, got %d", inbox.allEmails[0].UID)
	}
}

// TestInboxGetEmailAtIndex verifies retrieving emails by index.
func TestInboxGetEmailAtIndex(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test@example.com"},
	}

	emails := []fetcher.Email{
		{UID: 1, From: "a@example.com", Subject: "Email 1", AccountID: "account-1"},
		{UID: 2, From: "b@example.com", Subject: "Email 2", AccountID: "account-1"},
	}

	inbox := NewInbox(emails, accounts)

	// Get email at index 0
	email := inbox.GetEmailAtIndex(0)
	if email == nil {
		t.Fatal("Expected email at index 0, got nil")
	}
	if email.UID != 1 {
		t.Errorf("Expected UID 1 at index 0, got %d", email.UID)
	}

	// Get email at invalid index
	email = inbox.GetEmailAtIndex(999)
	if email != nil {
		t.Error("Expected nil for invalid index, got non-nil")
	}

	// Get email at negative index
	email = inbox.GetEmailAtIndex(-1)
	if email != nil {
		t.Error("Expected nil for negative index, got non-nil")
	}
}

func TestFetchMoreTriggeredAtListEnd(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test@example.com"},
	}

	emails := []fetcher.Email{
		{UID: 1, From: "a@example.com", Subject: "Email 1", AccountID: "account-1", Date: time.Now()},
		{UID: 2, From: "b@example.com", Subject: "Email 2", AccountID: "account-1", Date: time.Now().Add(-time.Minute)},
	}

	inbox := NewInbox(emails, accounts)

	_, cmd := inbox.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	msgs := collectMsgs(cmd)

	var fetchMsg FetchMoreEmailsMsg
	for _, m := range msgs {
		if msg, ok := m.(FetchMoreEmailsMsg); ok {
			fetchMsg = msg
			break
		}
	}

	if fetchMsg.AccountID == "" {
		t.Fatal("expected a FetchMoreEmailsMsg when reaching end of the list")
	}

	if fetchMsg.Offset != uint32(len(emails)) {
		t.Fatalf("expected offset %d, got %d", len(emails), fetchMsg.Offset)
	}
	if fetchMsg.AccountID != "account-1" {
		t.Fatalf("expected account ID 'account-1', got %q", fetchMsg.AccountID)
	}
	if fetchMsg.Mailbox != MailboxInbox {
		t.Fatalf("expected MailboxInbox, got %s", fetchMsg.Mailbox)
	}

	// Default list height is 14, but our minimum limit is 20
	expectedLimit := uint32(20)
	if fetchMsg.Limit != expectedLimit {
		t.Fatalf("expected Limit %d, got %d", expectedLimit, fetchMsg.Limit)
	}
}

func TestTruncateEmailKeepsDomain(t *testing.T) {
	tests := []struct {
		name  string
		email string
		want  string
	}{
		{
			name:  "long local part keeps full domain",
			email: "verylongemail@gmail.com",
			want:  "verylong...@gmail.com",
		},
		{
			name:  "short email unchanged",
			email: "abc@gmail.com",
			want:  "abc@gmail.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateEmail(tt.email)
			if got != tt.want {
				t.Fatalf("truncateEmail(%q) = %q, want %q", tt.email, got, tt.want)
			}
		})
	}
}

// TestThreadedExpandShowsHeaderAndClickableEmails verifies that when a thread
// is expanded, the list contains a thread header row (for closing) followed by
// all individual emails as clickable items.
func TestThreadedExpandShowsHeaderAndClickableEmails(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test1@example.com", Name: "Test User 1"},
	}

	// Three emails in a thread: root, reply, reply-to-reply
	base := time.Now()
	emails := []fetcher.Email{
		{UID: 1, From: "a@example.com", Subject: "Thread topic", Date: base.Add(-2 * time.Hour), AccountID: "account-1", MessageID: "<m1@example.com>"},
		{UID: 2, From: "b@example.com", Subject: "Re: Thread topic", Date: base.Add(-1 * time.Hour), AccountID: "account-1", MessageID: "<m2@example.com>", InReplyTo: "<m1@example.com>"},
		{UID: 3, From: "c@example.com", Subject: "Re: Thread topic", Date: base, AccountID: "account-1", MessageID: "<m3@example.com>", InReplyTo: "<m2@example.com>"},
	}

	inbox := NewInbox(emails, accounts)
	inbox.SetDefaultThreaded(true)
	inbox.updateList()

	// Collapsed: should have 1 item (the thread root)
	items := inbox.list.Items()
	if len(items) != 1 {
		t.Fatalf("expected 1 collapsed thread item, got %d", len(items))
	}
	rootItem := items[0].(item)
	if !rootItem.threadRoot || rootItem.threadCount != 3 {
		t.Fatalf("expected thread root with count 3, got root=%v count=%d", rootItem.threadRoot, rootItem.threadCount)
	}

	// Expand the thread
	inbox.expanded[rootItem.threadKey] = true
	inbox.updateList()

	// Expanded: should have 4 items: header + 3 clickable emails
	items = inbox.list.Items()
	if len(items) != 4 {
		t.Fatalf("expected 4 items (header + 3 emails) when expanded, got %d", len(items))
	}

	// First item should be the thread header (not clickable)
	header := items[0].(item)
	if !header.threadHeader {
		t.Fatalf("expected first expanded item to be thread header, got threadHeader=%v", header.threadHeader)
	}
	if header.uid != 0 {
		t.Fatalf("thread header should have uid 0, got %d", header.uid)
	}

	// Remaining 3 items should be clickable emails with non-zero UIDs
	for i := 1; i < 4; i++ {
		emailItem := items[i].(item)
		if emailItem.uid == 0 {
			t.Fatalf("expanded email item %d should have non-zero uid", i)
		}
		if emailItem.threadHeader {
			t.Fatalf("expanded email item %d should not be a thread header", i)
		}
	}
}

// TestThreadedStatusBarCountsActualEmails verifies that totalEmailCount tracks
// the actual number of emails, not the number of thread items.
func TestThreadedStatusBarCountsActualEmails(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "test1@example.com", Name: "Test User 1"},
	}

	base := time.Now()
	emails := []fetcher.Email{
		{UID: 1, From: "a@example.com", Subject: "Thread topic", Date: base.Add(-2 * time.Hour), AccountID: "account-1", MessageID: "<m1@example.com>"},
		{UID: 2, From: "b@example.com", Subject: "Re: Thread topic", Date: base.Add(-1 * time.Hour), AccountID: "account-1", MessageID: "<m2@example.com>", InReplyTo: "<m1@example.com>"},
		{UID: 3, From: "c@example.com", Subject: "Re: Thread topic", Date: base, AccountID: "account-1", MessageID: "<m3@example.com>", InReplyTo: "<m2@example.com>"},
		{UID: 4, From: "d@example.com", Subject: "Standalone email", Date: base, AccountID: "account-1", MessageID: "<m4@example.com>"},
	}

	inbox := NewInbox(emails, accounts)
	inbox.SetDefaultThreaded(true)
	inbox.updateList()

	// 4 actual emails, but only 2 list items (1 thread + 1 standalone)
	if inbox.totalEmailCount != 4 {
		t.Fatalf("expected totalEmailCount=4, got %d", inbox.totalEmailCount)
	}
	if len(inbox.list.Items()) != 2 {
		t.Fatalf("expected 2 list items (thread + standalone), got %d", len(inbox.list.Items()))
	}

	// Expand the thread — still 4 emails, but now 5 list items (header + 3 + 1)
	inbox.expanded["<m1@example.com>"] = true
	inbox.updateList()
	if inbox.totalEmailCount != 4 {
		t.Fatalf("expected totalEmailCount=4 after expand, got %d", inbox.totalEmailCount)
	}
}

// TestItemDelegateKeepsSubjectWithinRowWidth renders the inbox delegate directly
// and checks that a row never draws past the list width.
func TestItemDelegateKeepsSubjectWithinRowWidth(t *testing.T) {
	RebuildStyles()

	when := time.Date(2020, time.January, 2, 15, 4, 5, 0, time.Local)
	const layout = "2006-01-02"
	dateStr := formatInboxDate(when, layout, true)
	inbox := &Inbox{
		dateFormat:    layout,
		detailedDates: true,
		selectedUIDs:  map[uint32]string{},
	}

	render := func(t *testing.T, width, index int, it item, selected, visual bool) string {
		t.Helper()
		inbox.visualMode = visual
		if visual {
			inbox.selectedUIDs = map[uint32]string{it.uid: it.accountID}
		} else {
			inbox.selectedUIDs = map[uint32]string{}
		}
		l := list.New([]list.Item{it}, itemDelegate{inbox: inbox}, max(width, 1), 10)
		l.SetWidth(width)
		if selected {
			l.Select(index)
		} else if l.Index() == index {
			l.Select(index + 1)
		}
		var buf bytes.Buffer
		itemDelegate{inbox: inbox}.Render(&buf, l, index, it)
		return buf.String()
	}

	assertBounded := func(t *testing.T, width int, rendered string) {
		t.Helper()
		if width <= 0 {
			if rendered != "" {
				t.Fatalf("width %d: want no visible content, got %q", width, rendered)
			}
			return
		}
		if !utf8.ValidString(rendered) {
			t.Fatalf("width %d: invalid UTF-8 %q", width, rendered)
		}
		if strings.ContainsAny(rendered, "\r\n\t") {
			t.Fatalf("width %d: embedded newline or tab in %q", width, rendered)
		}
		if got := lipgloss.Width(rendered); got > width {
			t.Fatalf("width %d: display width %d exceeds list width: %q", width, got, ansi.Strip(rendered))
		}
	}

	shortSubject := "Ship"
	longSubject := strings.Repeat("A", 180)
	base := func(title, from string) item {
		return item{
			title:  title,
			desc:   from,
			uid:    7,
			date:   when,
			isRead: true,
		}
	}

	t.Run("short and long subjects align dates", func(t *testing.T) {
		for _, width := range []int{40, 80, 120} {
			short := render(t, width, 0, base(shortSubject, "Ada <ada@example.com>"), false, false)
			long := render(t, width, 0, base(longSubject, "Ada <ada@example.com>"), false, false)
			assertBounded(t, width, short)
			assertBounded(t, width, long)

			shortPlain := ansi.Strip(short)
			longPlain := ansi.Strip(long)
			if !strings.Contains(shortPlain, shortSubject) || strings.Contains(shortPlain, "…") {
				t.Fatalf("width %d: short subject rendered %q", width, shortPlain)
			}
			if strings.Contains(longPlain, longSubject) || !strings.Contains(longPlain, "…") {
				t.Fatalf("width %d: long subject rendered %q", width, longPlain)
			}
			// The date is right-aligned, one blank cell from the row's end.
			if !strings.HasSuffix(shortPlain, dateStr+" ") || !strings.HasSuffix(longPlain, dateStr+" ") {
				t.Fatalf("width %d: date %q not right-aligned before the last cell in %q / %q", width, dateStr, shortPlain, longPlain)
			}
			shortEnd := lipgloss.Width(short)
			longEnd := lipgloss.Width(long)
			if shortEnd != width || longEnd != width {
				t.Fatalf("width %d: rows end at columns %d and %d, want both at %d (%q / %q)", width, shortEnd, longEnd, width, shortPlain, longPlain)
			}
			// The sender column has the same width on every row, so the
			// subjects start in the same column.
			if strings.Index(shortPlain, shortSubject) != strings.Index(longPlain, "AAA") {
				t.Fatalf("width %d: subjects start in different columns: %q / %q", width, shortPlain, longPlain)
			}
		}
	})

	t.Run("narrow widths and exact fit", func(t *testing.T) {
		it := base("SubjectAlpha", "Pat <pat@example.com>")
		// The lead cells, the narrowest sender column, the subject and the
		// date with a gap before each of them, and the blank last cell.
		exact := inboxRowLead + inboxMinSenderCells + inboxColumnGap +
			ansi.StringWidth("SubjectAlpha") + inboxColumnGap + ansi.StringWidth(dateStr) + inboxRowTrail
		if exact/4 > inboxMinSenderCells {
			t.Fatalf("fixture row of %d cells gets a wider sender column", exact)
		}

		for _, width := range []int{0, 1, 2, 4, 8, 16, 24, exact, exact - 1} {
			got := render(t, width, 0, it, false, false)
			assertBounded(t, width, got)
		}

		fit := ansi.Strip(render(t, exact, 0, it, false, false))
		if !strings.Contains(fit, "SubjectAlpha") || !strings.HasSuffix(fit, dateStr+" ") || strings.Contains(fit, "…") {
			t.Fatalf("exact width %d rendered %q", exact, fit)
		}
		over := ansi.Strip(render(t, exact-1, 0, it, false, false))
		if strings.Contains(over, "SubjectAlpha") && strings.HasSuffix(over, dateStr+" ") && !strings.Contains(over, "…") {
			t.Fatalf("one cell over width %d still shows a full row %q", exact-1, over)
		}
	})

	t.Run("date wider than the row", func(t *testing.T) {
		inbox.dateFormat = "Monday, 02 January 2006 15:04:05 -0700"
		t.Cleanup(func() { inbox.dateFormat = layout })
		it := base("Hi", "Ada <ada@example.com>")
		fullDate := formatInboxDate(it.date, inbox.dateFormat, true)
		if ansi.StringWidth(fullDate) <= 24 {
			t.Fatalf("fixture date %q is not wider than the row", fullDate)
		}
		for _, width := range []int{0, 1, 2, 4, 8, 16, 24} {
			got := render(t, width, 0, it, false, false)
			assertBounded(t, width, got)
			if strings.Contains(ansi.Strip(got), fullDate) {
				t.Fatalf("width %d kept wide date %q in %q", width, fullDate, ansi.Strip(got))
			}
		}
	})

	t.Run("selection markers stay inside the budget", func(t *testing.T) {
		it := base("SubjectAlpha", "Pat <pat@example.com>")
		exact := inboxRowLead + inboxMinSenderCells + inboxColumnGap +
			ansi.StringWidth("SubjectAlpha") + inboxColumnGap + ansi.StringWidth(dateStr) + inboxRowTrail

		// The cursor marker and the visual mark have cells of their own in
		// front of the sender, so they never take the subject's room.
		modes := []struct {
			name     string
			selected bool
			visual   bool
			lead     string
		}{
			{name: "unselected", lead: "   "},
			{name: "selected", selected: true, lead: "▌  "},
			{name: "visual", visual: true, lead: " ✓ "},
			{name: "cursor and visual", selected: true, visual: true, lead: "▌✓ "},
		}
		for _, mode := range modes {
			for _, width := range []int{0, 1, 2, 4, 8, 16, 24, 40, exact} {
				got := render(t, width, 0, it, mode.selected, mode.visual)
				assertBounded(t, width, got)
			}
			plain := ansi.Strip(render(t, exact, 0, it, mode.selected, mode.visual))
			if !strings.HasPrefix(plain, mode.lead+"Pat") {
				t.Fatalf("%s: lead %q not drawn in %q", mode.name, mode.lead, plain)
			}
			if !strings.Contains(plain, "SubjectAlpha") || strings.Contains(plain, "…") || !strings.HasSuffix(plain, dateStr+" ") {
				t.Fatalf("%s: marker took the subject's room in %q", mode.name, plain)
			}
		}
	})

	t.Run("unicode thread account and long sender", func(t *testing.T) {
		items := []item{
			base(strings.Repeat("件名", 40), "Ada <ada@example.com>"),
			base(strings.Repeat("e\u0301", 40), "Ada <ada@example.com>"),
			base(strings.Repeat("👨‍👩‍👧‍👦", 16)+" party", "Ada <ada@example.com>"),
			base(strings.Repeat("A", 400), "Ada <ada@example.com>"),
			base("Hello", strings.Repeat("B", 200)+" <long@example.com>"),
			{
				title: "All accounts", desc: "Ada <ada@example.com>", uid: 7, date: when, isRead: true,
				accountEmail: "verylongemail@gmail.com",
			},
			base("Standalone", "Ada <ada@example.com>"),
			{
				title: "Topic", desc: "Ada <ada@example.com>", uid: 7, date: when, isRead: true,
				threadRoot: true, threadCount: 3,
			},
			{
				title: "Topic", desc: "Ada <ada@example.com>", uid: 8, date: when, isRead: true,
				threadRoot: true, threadHeader: true, threadCount: 3, expanded: true,
			},
			{
				title: "DeepChild", desc: "Ada <ada@example.com>", uid: 9, date: when, isRead: true,
				threadChild: true, threadDepth: 12,
			},
		}
		for _, it := range items {
			for _, width := range []int{0, 1, 2, 4, 8, 16, 24, 40, 80, 120} {
				assertBounded(t, width, render(t, width, 0, it, false, false))
			}
		}

		cjk := ansi.Strip(render(t, 40, 0, items[0], false, false))
		if !strings.Contains(cjk, "…") {
			t.Fatalf("cjk subject was not ellipsized: %q", cjk)
		}
		combining := ansi.Strip(render(t, 40, 0, items[1], false, false))
		if !strings.Contains(combining, "…") {
			t.Fatalf("combining subject was not ellipsized: %q", combining)
		}
		emoji := ansi.Strip(render(t, 40, 0, items[2], false, false))
		if !strings.Contains(emoji, "…") {
			t.Fatalf("emoji subject was not ellipsized: %q", emoji)
		}
		unbroken := ansi.Strip(render(t, 40, 0, items[3], false, false))
		if strings.Contains(unbroken, items[3].title) || !strings.Contains(unbroken, "…") {
			t.Fatalf("unbroken subject rendered %q", unbroken)
		}
		sender := ansi.Strip(render(t, 80, 0, items[4], false, false))
		if strings.Contains(sender, strings.Repeat("B", 200)) || !strings.Contains(sender, "…") {
			t.Fatalf("long sender rendered %q", sender)
		}

		account := ansi.Strip(render(t, 120, 0, items[5], false, false))
		if !strings.Contains(account, truncateEmail("verylongemail@gmail.com")) {
			t.Fatalf("account indicator rendered %q", account)
		}
		// Rows are not numbered: a row far down the list starts like the
		// first one.
		far := ansi.Strip(render(t, 80, 99, base("Tenth", "Ada <ada@example.com>"), false, false))
		first := ansi.Strip(render(t, 80, 0, base("Tenth", "Ada <ada@example.com>"), false, false))
		if far != first || !strings.HasPrefix(far, "   Ada") {
			t.Fatalf("row 100 rendered %q, want %q", far, first)
		}
		root := ansi.Strip(render(t, 120, 0, items[7], false, false))
		if !strings.Contains(root, "Topic (3)") {
			t.Fatalf("thread root rendered %q", root)
		}
		header := ansi.Strip(render(t, 120, 0, items[8], false, false))
		if !strings.Contains(header, "Close thread (3)") {
			t.Fatalf("thread header rendered %q", header)
		}
		child := ansi.Strip(render(t, 120, 0, items[9], false, false))
		if !strings.Contains(child, "↳") || !strings.Contains(child, "DeepChild") {
			t.Fatalf("indented child rendered %q", child)
		}
	})

	t.Run("empty and embedded whitespace leave the item unchanged", func(t *testing.T) {
		empty := item{title: "", desc: "Ada <ada@example.com>", uid: 4, isRead: true}
		beforeTitle, beforeFilter := empty.title, empty.FilterValue()
		got := render(t, 80, 0, empty, false, false)
		assertBounded(t, 80, got)
		if empty.title != beforeTitle || empty.FilterValue() != beforeFilter {
			t.Fatalf("empty render mutated item title %q filter %q", empty.title, empty.FilterValue())
		}

		spaced := item{
			title:  "Hello\r\nWorld\t!",
			desc:   "Ann\nLee\t<ann@example.com>",
			uid:    5,
			date:   when,
			isRead: false,
		}
		title, filter := spaced.title, spaced.FilterValue()
		rendered := render(t, 120, 0, spaced, false, false)
		assertBounded(t, 120, rendered)
		plain := ansi.Strip(rendered)
		sender, subject := strings.Index(plain, "Ann Lee"), strings.Index(plain, "Hello World !")
		if sender < 0 || subject < sender {
			t.Fatalf("whitespace flattened to %q", plain)
		}
		if spaced.title != title || spaced.FilterValue() != filter || !strings.Contains(filter, "\n") {
			t.Fatalf("whitespace render mutated title %q filter %q", spaced.title, spaced.FilterValue())
		}

		read := render(t, 80, 0, base("Colors", "Ada <ada@example.com>"), false, false)
		unreadItem := base("Colors", "Ada <ada@example.com>")
		unreadItem.isRead = false
		unread := render(t, 80, 0, unreadItem, false, false)
		assertBounded(t, 80, read)
		assertBounded(t, 80, unread)
		if read == unread || !strings.Contains(read, "\x1b") || !strings.Contains(unread, "\x1b") {
			t.Fatalf("read/unread styles were not applied:\nread %q\nunread %q", read, unread)
		}
	})
}

// newScrollInbox returns a bare inbox of n emails at 80x20: a list panel of
// 17 email rows above the footer.
func newScrollInbox(t *testing.T, n int) *Inbox {
	t.Helper()
	RebuildStyles()
	inbox := NewInbox(layoutTestEmails(n, "a1"), []config.Account{{ID: "a1", Email: "me@example.com"}})
	inbox.SetSize(80, 20)
	if rows := inbox.visibleRows(); rows != 17 {
		t.Fatalf("inbox shows %d rows, want 17", rows)
	}
	return inbox
}

// TestInboxHoverOnlyRestyles: the pointer over a row lights the row up
// without moving the cursor or returning a command, Hover reports only
// changes of what is under the pointer, and leaving clears the hover.
func TestInboxHoverOnlyRestyles(t *testing.T) {
	inbox := newScrollInbox(t, 40)
	before := inbox.View().Content
	row := rowOf(before, "Sender 5 ")
	if row < 0 {
		t.Fatalf("row not rendered:\n%s", ansi.Strip(before))
	}

	if !inbox.Hover(10, row) {
		t.Fatal("hover over a row reported no change")
	}
	if got := inbox.hoverTarget(); got.kind != inboxTargetRow || got.index != 4 {
		t.Fatalf("hover target %+v, want row 4", got)
	}
	if inbox.Hover(12, row) {
		t.Fatal("moving along the same row reported a change")
	}
	after := inbox.View().Content
	if got := inbox.list.Index(); got != 0 {
		t.Fatalf("hover moved the cursor to %d", got)
	}
	if ansi.Strip(after) != ansi.Strip(before) {
		t.Fatalf("hover changed the text:\n%s", ansi.Strip(after))
	}
	if after == before {
		t.Fatal("hover did not restyle the row")
	}
	if inbox.PointerShape() != inboxHandPointer {
		t.Fatalf("pointer shape over a row is %q", inbox.PointerShape())
	}

	// Motion without a button reaches Hover through Update, with no command.
	if _, cmd := inbox.Update(tea.MouseMotionMsg{X: 10, Y: row + 1}); cmd != nil {
		t.Fatal("hover motion returned a command")
	}
	if got := inbox.hoverTarget(); got.kind != inboxTargetRow || got.index != 5 {
		t.Fatalf("hover target after motion %+v, want row 5", got)
	}

	if !inbox.Hover(-1, -1) {
		t.Fatal("the pointer leaving reported no change")
	}
	if got := inbox.hoverTarget(); got.kind != inboxTargetNone {
		t.Fatalf("hover target after leaving %+v", got)
	}
	if inbox.Hover(-1, -1) {
		t.Fatal("the pointer staying away reported a change")
	}
	if inbox.View().Content != before {
		t.Fatal("the frame after the pointer left differs from the first one")
	}
}

// TestInboxHoverKeepsDoubleClick: hovering other rows between the two clicks
// of a double click does not reset it.
func TestInboxHoverKeepsDoubleClick(t *testing.T) {
	inbox := newScrollInbox(t, 10)
	row := rowOf(inbox.View().Content, "Sender 3 ")
	click := tea.MouseClickMsg{X: 10, Y: row, Button: tea.MouseLeft}
	if _, cmd := inbox.Update(click); cmd != nil {
		t.Fatal("the first click opened the email")
	}
	inbox.Update(tea.MouseMotionMsg{X: 10, Y: row + 2})
	inbox.Update(tea.MouseMotionMsg{X: 10, Y: row})
	_, cmd := inbox.Update(click)
	if cmd == nil {
		t.Fatal("double click after a hover did not open the email")
	}
	msg := cmd()
	if view, ok := msg.(ViewEmailMsg); !ok || view.UID != 3 {
		t.Fatalf("double click produced %#v, want ViewEmailMsg for UID 3", msg)
	}
}

// TestInboxWheelScrollsWithoutMovingCursor: the wheel scrolls the window by
// three rows and leaves the cursor where it is until it would leave the
// window, then drags it along.
func TestInboxWheelScrollsWithoutMovingCursor(t *testing.T) {
	inbox := newScrollInbox(t, 100)
	for range 5 {
		inbox.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	check := func(step string, offset, cursor int) {
		t.Helper()
		if inbox.offset != offset || inbox.list.Index() != cursor {
			t.Fatalf("%s: offset %d cursor %d, want %d and %d", step, inbox.offset, inbox.list.Index(), offset, cursor)
		}
	}
	check("before", 0, 5)
	down := tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelDown}
	inbox.Update(down)
	check("one notch down", 3, 5)
	inbox.Update(down)
	check("two notches down", 6, 6)
	inbox.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelUp})
	check("one notch up", 3, 6)
}

// TestInboxKeysKeepCursorInScrolloff: moving with the keys keeps the cursor
// on screen with two rows of margin toward the edge it moves to, and the
// page keys move the cursor and the window by a screenful.
func TestInboxKeysKeepCursorInScrolloff(t *testing.T) {
	inbox := newScrollInbox(t, 100)
	rows := inbox.visibleRows()
	margin := scrollMargin(rows)
	maxOffset := 100 - rows
	check := func(dir string) {
		t.Helper()
		idx, off := inbox.list.Index(), inbox.offset
		if idx < off || idx >= off+rows {
			t.Fatalf("%s: cursor %d outside the window %d..%d", dir, idx, off, off+rows-1)
		}
		if dir == "down" && idx > off+rows-1-margin && off != maxOffset {
			t.Fatalf("down: cursor %d within %d rows of the bottom of %d..%d", idx, margin, off, off+rows-1)
		}
		if dir == "up" && idx < off+margin && off != 0 {
			t.Fatalf("up: cursor %d within %d rows of the top of %d..%d", idx, margin, off, off+rows-1)
		}
	}
	for i := range 99 {
		inbox.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		check("down")
		if i == rows-margin-1 && inbox.offset != 1 {
			t.Fatalf("cursor %d: window starts at %d, want 1", inbox.list.Index(), inbox.offset)
		}
	}
	for range 99 {
		inbox.Update(tea.KeyPressMsg{Code: tea.KeyUp})
		check("up")
	}

	inbox.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if inbox.list.Index() != rows || inbox.offset != rows {
		t.Fatalf("page down: cursor %d offset %d, want both %d", inbox.list.Index(), inbox.offset, rows)
	}
	inbox.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if inbox.list.Index() != 0 || inbox.offset != 0 {
		t.Fatalf("page up: cursor %d offset %d, want both 0", inbox.list.Index(), inbox.offset)
	}
}

// TestInboxScrollbarClickDragRelease: a press on the scrollbar's track jumps
// there and starts a drag, the drag scrolls wherever the pointer goes, and
// the release ends it; the cursor stays in the window throughout.
func TestInboxScrollbarClickDragRelease(t *testing.T) {
	inbox := newScrollInbox(t, 100)
	p := inbox.listPanel()
	x := p.ScrollbarColumn()
	top, height := p.ScrollTrack()
	if x < 0 || height <= 0 {
		t.Fatalf("no scrollbar: column %d track %d+%d", x, top, height)
	}
	cursorShown := func(step string) {
		t.Helper()
		if idx := inbox.list.Index(); idx < inbox.offset || idx >= inbox.offset+17 {
			t.Fatalf("%s: cursor %d outside the window from %d", step, idx, inbox.offset)
		}
	}

	if !inbox.Hover(x, top+height-1) || inbox.hoverTarget().kind != inboxTargetScrollbar {
		t.Fatalf("hover over the scrollbar: target %+v", inbox.hoverTarget())
	}
	inbox.Update(tea.MouseClickMsg{X: x, Y: top + height - 2, Button: tea.MouseLeft})
	if inbox.offset == 0 || !inbox.scroll.Dragging() {
		t.Fatalf("press on the track: offset %d dragging %v", inbox.offset, inbox.scroll.Dragging())
	}
	cursorShown("press")

	pressed := inbox.offset
	inbox.Update(tea.MouseMotionMsg{X: -5, Y: top, Button: tea.MouseLeft})
	if inbox.offset >= pressed {
		t.Fatalf("dragging up away from the bar left the offset at %d (was %d)", inbox.offset, pressed)
	}
	cursorShown("drag")

	inbox.Update(tea.MouseReleaseMsg{X: -5, Y: top, Button: tea.MouseLeft})
	if inbox.scroll.Dragging() {
		t.Fatal("the release did not end the drag")
	}
	released := inbox.offset
	inbox.Update(tea.MouseMotionMsg{X: x, Y: top + height - 1, Button: tea.MouseLeft})
	if inbox.offset != released {
		t.Fatalf("motion after the release scrolled from %d to %d", released, inbox.offset)
	}
}

// TestInboxMotionNeverFetchesMore: at the end of what is loaded, where the
// wheel asks for more mail, mouse motion and releases never do.
func TestInboxMotionNeverFetchesMore(t *testing.T) {
	inbox := newScrollInbox(t, 3)
	for _, msg := range []tea.Msg{
		tea.MouseMotionMsg{X: 10, Y: 2},
		tea.MouseMotionMsg{X: 10, Y: 3, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: 10, Y: 3, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: -1, Y: -1},
	} {
		if _, cmd := inbox.Update(msg); cmd != nil {
			t.Fatalf("%T %+v returned a command", msg, msg)
		}
	}
	if _, cmd := inbox.Update(tea.MouseWheelMsg{X: 10, Y: 2, Button: tea.MouseWheelDown}); cmd == nil {
		t.Fatal("the wheel at the end did not ask for more mail")
	}
}

// TestInboxClickRowWithoutHeader: with the header hidden by a plugin, a
// click still lands on the row drawn under the pointer.
func TestInboxClickRowWithoutHeader(t *testing.T) {
	old := uiProvider
	uiProvider = &stubUIProvider{visibility: map[string]bool{"header": false}}
	t.Cleanup(func() { uiProvider = old })

	inbox := newScrollInbox(t, 20)
	row := rowOf(inbox.View().Content, "Sender 4 ")
	if row < 0 {
		t.Fatalf("row not rendered:\n%s", ansi.Strip(inbox.View().Content))
	}
	inbox.Update(tea.MouseClickMsg{X: 10, Y: row, Button: tea.MouseLeft})
	if got := inbox.list.Index(); got != 3 {
		t.Fatalf("click on the row of Sender 4 selected index %d, want 3", got)
	}
}

// TestInboxFooterHintClickPressesKey: a click on a footer hint presses its
// key, the way the keyboard would; the list's navigation hints ("↑/k: up",
// "↓/j: down") are not clickable.
func TestInboxFooterHintClickPressesKey(t *testing.T) {
	inbox := newScrollInbox(t, 20)
	lines := strings.Split(ansi.Strip(inbox.View().Content), "\n")
	footer := lines[len(lines)-1]
	before, _, ok := strings.Cut(footer, "f: filter")
	if !ok {
		t.Fatalf("filter hint not in the footer %q", footer)
	}
	x := ansi.StringWidth(before)
	if inbox.Hover(x, len(lines)-1); inbox.hoverTarget().kind != inboxTargetHint {
		t.Fatalf("hover over the hint: target %+v", inbox.hoverTarget())
	}
	_, cmd := inbox.Update(tea.MouseClickMsg{X: x, Y: len(lines) - 1, Button: tea.MouseLeft})
	if press := hintKey(t, cmd); press.String() != "f" {
		t.Fatalf("click on the filter hint pressed %q, want the f key", press.String())
	}

	for _, nav := range []string{"↑/↓: navigate"} {
		col := strings.Index(footer, nav)
		if col < 0 {
			t.Fatalf("navigation hint %q not in the footer %q", nav, footer)
		}
		x := ansi.StringWidth(footer[:col])
		if inbox.Hover(x, len(lines)-1); inbox.hoverTarget().kind != inboxTargetNone {
			t.Errorf("hover over %q: target %+v, want none", nav, inbox.hoverTarget())
		}
		if _, cmd := inbox.Update(tea.MouseClickMsg{X: x, Y: len(lines) - 1, Button: tea.MouseLeft}); cmd != nil {
			t.Errorf("a click on %q pressed %#v", nav, cmd())
		}
	}
}

// TestInboxAccountsHintIsNotClickable: with several accounts the footer
// offers "←/→: accounts", keys that move opposite ways between the tabs. A
// click could press only one of them, so the hint takes neither the hand
// pointer nor clicks; the tabs above the list take both, and a click on
// one switches to it.
func TestInboxAccountsHintIsNotClickable(t *testing.T) {
	RebuildStyles()
	accounts := []config.Account{{ID: "a1", Email: "one@example.com"}, {ID: "a2", Email: "two@example.com"}}
	inbox := NewInbox(layoutTestEmails(5, "a1"), accounts)
	inbox.SetSize(160, 20)
	lines := strings.Split(ansi.Strip(inbox.View().Content), "\n")
	y := len(lines) - 1
	footer := lines[y]
	label := "←/→: accounts"
	col := strings.Index(footer, label)
	if col < 0 {
		t.Fatalf("%q not in the footer %q", label, footer)
	}
	x := ansi.StringWidth(footer[:col]) + 1
	if inbox.Hover(x, y); inbox.hoverTarget().kind != inboxTargetNone || inbox.PointerShape() != "" {
		t.Errorf("hover over %q: target %+v, pointer %q; want neither", label, inbox.hoverTarget(), inbox.PointerShape())
	}
	if _, cmd := inbox.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}); cmd != nil {
		t.Errorf("a click on %q pressed %#v", label, cmd())
	}
}

// TestInboxTabsHoverAndUnreadCounts: the account tabs show their unread
// counts when they fit, light up under the pointer without switching, and
// drop the counts before cutting the addresses on a narrow row.
func TestInboxTabsHoverAndUnreadCounts(t *testing.T) {
	RebuildStyles()
	accounts := []config.Account{
		{ID: "a1", Email: "me@example.com"},
		{ID: "a2", Email: "you@example.com"},
	}
	emails := append(layoutTestEmails(3, "a1"), layoutTestEmails(2, "a2")...)
	emails[0].IsRead = true
	inbox := NewInbox(emails, accounts)
	inbox.SetSize(100, 20)
	tabs, _, _ := strings.Cut(ansi.Strip(inbox.View().Content), "\n")
	for _, want := range []string{"All Accounts 4", "me@example.com 2", "you@example.com 2"} {
		if !strings.Contains(tabs, want) {
			t.Fatalf("tab row %q lacks %q", tabs, want)
		}
	}

	before, _, _ := strings.Cut(tabs, "you@example.com")
	x := ansi.StringWidth(before)
	if !inbox.Hover(x, 0) {
		t.Fatal("hover over a tab reported no change")
	}
	if got := inbox.hoverTarget(); got.kind != inboxTargetTab || got.index != 2 {
		t.Fatalf("hover target %+v, want tab 2", got)
	}
	if inbox.activeTabIndex != 0 || inbox.PointerShape() != inboxHandPointer {
		t.Fatalf("hover switched to tab %d or kept pointer %q", inbox.activeTabIndex, inbox.PointerShape())
	}

	// 50 cells fit the three labels whole, but not with their counts.
	inbox.SetSize(50, 20)
	narrow, _, _ := strings.Cut(ansi.Strip(inbox.View().Content), "\n")
	if strings.Contains(narrow, "All Accounts 4") || !strings.Contains(narrow, "you@example.com") {
		t.Fatalf("narrow tab row %q kept the counts or cut the addresses", narrow)
	}
}

// TestInboxMarkEmailAsReadRedrawsRow: marking an opened email read redraws
// its row as read and updates the unread count, also while a filter narrows
// the list, which stays applied.
func TestInboxMarkEmailAsReadRedrawsRow(t *testing.T) {
	inbox := newScrollInbox(t, 5)
	rowRead := func(uid uint32) bool {
		t.Helper()
		for _, li := range inbox.list.VisibleItems() {
			if it, ok := li.(item); ok && it.uid == uid {
				return it.isRead
			}
		}
		t.Fatalf("email %d is not listed", uid)
		return false
	}
	if inbox.unreadCount != 5 || rowRead(2) {
		t.Fatalf("fixture: %d unread, email 2 read %v", inbox.unreadCount, rowRead(2))
	}
	inbox.MarkEmailAsRead(2, "a1")
	if inbox.unreadCount != 4 || !rowRead(2) {
		t.Fatalf("after marking email 2 read: %d unread, row read %v", inbox.unreadCount, rowRead(2))
	}

	inbox.list.SetFilterText("Subject number 3")
	inbox.MarkEmailAsRead(3, "a1")
	if inbox.list.FilterState() != list.FilterApplied {
		t.Fatal("marking an email read dropped the filter")
	}
	if inbox.unreadCount != 3 || !rowRead(3) {
		t.Fatalf("filtered: %d unread, email 3 read %v", inbox.unreadCount, rowRead(3))
	}
	inbox.MarkEmailAsUnread(3, "a1")
	if inbox.unreadCount != 4 || rowRead(3) {
		t.Fatalf("after marking email 3 unread: %d unread, row read %v", inbox.unreadCount, rowRead(3))
	}
}

// TestInboxFilterInputShownWithoutHeader: with the header hidden by a
// plugin, the filter being typed still shows in the list panel's top
// border, the only place it is drawn.
func TestInboxFilterInputShownWithoutHeader(t *testing.T) {
	old := uiProvider
	uiProvider = &stubUIProvider{visibility: map[string]bool{"header": false}}
	t.Cleanup(func() { uiProvider = old })

	inbox := newScrollInbox(t, 20)
	inbox.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	for _, r := range "Sub" {
		inbox.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if !inbox.IsFiltering() {
		t.Fatal("f did not start the filter")
	}
	top, _, _ := strings.Cut(ansi.Strip(inbox.View().Content), "\n")
	if !strings.Contains(top, inboxFilterGlyph+" Sub") {
		t.Fatalf("the filter being typed is not drawn: top row %q", top)
	}
}

// TestInboxFollowsPluginVisibility: a plugin hiding the header (and with
// it the account tabs) or the footer while the inbox is shown gives the
// list the freed rows on the next frame, with the window still ending at
// the last email instead of a blank row; showing them again shrinks it.
func TestInboxFollowsPluginVisibility(t *testing.T) {
	old := uiProvider
	stub := &stubUIProvider{visibility: map[string]bool{}}
	uiProvider = stub
	t.Cleanup(func() { uiProvider = old })

	RebuildStyles()
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: "you@example.com"}}
	inbox := NewInbox(append(layoutTestEmails(20, "a1"), layoutTestEmails(20, "a2")...), accounts)
	inbox.SetSize(80, 20)
	inbox.scrollTo(40)
	for _, hidden := range [][]string{{"header"}, {"header", "status_bar"}, nil} {
		stub.visibility = map[string]bool{}
		for _, name := range hidden {
			stub.visibility[name] = false
		}
		content := inbox.View().Content
		assertFits(t, fmt.Sprintf("hidden %v", hidden), content, 80, 20)
		rows := inbox.visibleRows()
		if inbox.list.Height() != rows {
			t.Fatalf("hidden %v: the list is sized for %d rows, its panel has %d", hidden, inbox.list.Height(), rows)
		}
		if idx := inbox.list.Index(); idx < inbox.offset || idx >= inbox.offset+rows {
			t.Fatalf("hidden %v: cursor %d outside the window from %d", hidden, idx, inbox.offset)
		}
		if hidden != nil && inbox.offset+rows != 40 {
			t.Fatalf("hidden %v: window %d..%d of 40 emails", hidden, inbox.offset, inbox.offset+rows-1)
		}
	}
}

// TestInboxColumnsStayWhileScrolling: the account and date columns are as
// wide as the widest label and date of the whole list, so rows with wider
// ones scrolling into view move neither where the subjects start nor where
// they are cut.
func TestInboxColumnsStayWhileScrolling(t *testing.T) {
	RebuildStyles()
	long := "someone.with.a.very.long.address@example.com"
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: long}}
	mine := layoutTestEmails(30, "a1")
	for i := range mine {
		mine[i].Subject = fmt.Sprintf("Subject number %d %s", i+1, strings.Repeat("x", 60))
		mine[i].Date = time.Date(2025, time.May, 15, 12, 0, 0, 0, time.UTC)
	}
	theirs := layoutTestEmails(30, "a2")
	for i := range theirs {
		theirs[i].To = []string{long}
		theirs[i].Subject = fmt.Sprintf("Other subject %d", i+1)
		theirs[i].Date = time.Date(2025, time.September, 15, 12, 0, 0, 0, time.UTC)
	}
	inbox := NewInbox(append(mine, theirs...), accounts)
	inbox.SetDateFormat("January 2")
	inbox.SetDetailedDates(true)
	inbox.SetSize(100, 20)

	// columns returns the cells where the subject starts and where it is
	// cut (its ellipsis) on the row of subject, in the frame drawn now.
	columns := func(subject string) (start, cut int) {
		t.Helper()
		for line := range strings.SplitSeq(ansi.Strip(inbox.View().Content), "\n") {
			if before, _, ok := strings.Cut(line, subject); ok {
				head, _, cut := strings.Cut(line, "…")
				if !cut {
					t.Fatalf("the row of %q is not cut:\n%s", subject, line)
				}
				return ansi.StringWidth(before), ansi.StringWidth(head)
			}
		}
		t.Fatalf("%q is not on screen", subject)
		return 0, 0
	}
	start, cut := columns("Subject number 1 ")
	// The window then shows the other account's rows, with their longer
	// label and date, below the last ones of the first account.
	inbox.scrollTo(20)
	if s, c := columns("Subject number 21 "); s != start || c != cut {
		t.Fatalf("scrolling moved the subject column from %d..%d to %d..%d", start, cut, s, c)
	}
}

// cellsOnBackground reports, for every cell of a drawn line, whether it is
// drawn on the background bg the way paintRow paints rows.
func cellsOnBackground(line string, bg color.Color) []bool {
	on := ansi.Style{}.BackgroundColor(bg).String()
	var cells []bool
	painted := false
	var state byte
	for len(line) > 0 {
		seq, width, n, next := ansi.DecodeSequence(line, state, nil)
		if _, reset := sgrResets(seq); reset {
			painted = false
		}
		if seq == on {
			painted = true
		}
		for range width {
			cells = append(cells, painted)
		}
		state, line = next, line[n:]
	}
	return cells
}

// TestInboxRowDatesKeepClearOfTheBorder: every row ends in a blank cell, so
// the dates end one cell before the list panel's right border and its
// scrollbar; the rows still fill the panel's inner width, the cursor's bar
// covering that last cell too.
func TestInboxRowDatesKeepClearOfTheBorder(t *testing.T) {
	inbox := newScrollInbox(t, 40)
	x, y, w, h := inbox.listPanel().Inner()
	lines := strings.Split(inbox.View().Content, "\n")
	for row := y; row < y+h; row++ {
		plain := ansi.Strip(lines[row])
		if last, date := ansi.Cut(plain, x+w-1, x+w), ansi.Cut(plain, x+w-2, x+w-1); last != " " || date == " " {
			t.Fatalf("row %d does not end its date one cell before the border: %q", row, plain)
		}
	}
	cursor := cellsOnBackground(lines[y], ui.SelectionBg)
	for col := x; col < x+w; col++ {
		if !cursor[col] {
			t.Fatalf("the cursor's bar leaves column %d unpainted: %q", col, ansi.Strip(lines[y]))
		}
	}
	if cursor[x-1] || cursor[x+w] {
		t.Fatal("the cursor's bar covers the panel's border")
	}
}

// TestInboxNoHoverWhileFiltering: while a filter is being typed, a click on
// a row or the scrollbar does nothing, so neither lights up under the
// pointer nor asks for the hand pointer; once the filter is applied the
// rows do again.
func TestInboxNoHoverWhileFiltering(t *testing.T) {
	inbox := newScrollInbox(t, 20)
	inbox.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	for _, r := range "Sub" {
		inbox.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if !inbox.IsFiltering() {
		t.Fatal("f did not start the filter")
	}
	before := inbox.View().Content
	row := rowOf(before, "Sender 4 ")
	if row < 0 {
		t.Fatalf("row not rendered:\n%s", ansi.Strip(before))
	}
	p := inbox.listPanel()
	top, _ := p.ScrollTrack()
	for _, at := range [][2]int{{10, row}, {p.ScrollbarColumn(), top}} {
		if inbox.Hover(at[0], at[1]) {
			t.Fatalf("hover at %v reported a change while filtering", at)
		}
		if got := inbox.hoverTarget(); got.kind != inboxTargetNone || inbox.PointerShape() != "" {
			t.Fatalf("hover at %v while filtering: target %+v pointer %q", at, got, inbox.PointerShape())
		}
	}
	if inbox.View().Content != before {
		t.Fatal("hover restyled the list while filtering")
	}
	index := inbox.list.Index()
	if inbox.Update(tea.MouseClickMsg{X: 10, Y: row, Button: tea.MouseLeft}); inbox.list.Index() != index {
		t.Fatalf("a click while filtering moved the cursor to %d", inbox.list.Index())
	}

	inbox.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if inbox.list.FilterState() != list.FilterApplied {
		t.Fatal("enter did not apply the filter")
	}
	inbox.Hover(-1, -1)
	row = rowOf(inbox.View().Content, "Sender 4 ")
	if !inbox.Hover(10, row) || inbox.hoverTarget().kind != inboxTargetRow || inbox.PointerShape() != inboxHandPointer {
		t.Fatalf("with the filter applied the row is not hovered: target %+v", inbox.hoverTarget())
	}
}

// TestInboxEmptyStateWhenNothingMatches: a filter or a search that matches
// no email says so, rather than that there are no emails.
func TestInboxEmptyStateWhenNothingMatches(t *testing.T) {
	inbox := newScrollInbox(t, 20)
	inbox.list.SetFilterText("zzz")
	content := ansi.Strip(inbox.View().Content)
	if !strings.Contains(content, inboxFilterGlyph+" No matching emails") || strings.Contains(content, "No emails") {
		t.Fatalf("a filter matching nothing shows:\n%s", content)
	}

	inbox.list.ResetFilter()
	inbox.applySearchResults(backend.SearchQuery{Raw: "zzz"}, nil)
	content = ansi.Strip(inbox.View().Content)
	if !strings.Contains(content, inboxSearchGlyph+" No matching emails") || strings.Contains(content, "No emails") {
		t.Fatalf("a search without hits shows:\n%s", content)
	}
}

// TestVisualSelectionUsesFilteredRows covers #1803: with a filter applied the
// anchor and the cursor are indexes into the visible rows, so the picked UIDs
// must come from those rows and not from the unfiltered mailbox.
func TestVisualSelectionUsesFilteredRows(t *testing.T) {
	now := time.Now()
	emails := []fetcher.Email{
		{UID: 1, From: "bob@example.com", Subject: "invoice", Date: now, AccountID: "a1"},
		{UID: 2, From: "alice@example.com", Subject: "lunch", Date: now.Add(-time.Minute), AccountID: "a1"},
		{UID: 3, From: "carol@example.com", Subject: "notes", Date: now.Add(-2 * time.Minute), AccountID: "a1"},
		{UID: 4, From: "bob@example.com", Subject: "receipt", Date: now.Add(-3 * time.Minute), AccountID: "a1"},
	}
	inbox := NewInbox(emails, []config.Account{{ID: "a1", Email: "me@example.com"}})
	inbox.SetSize(80, 20)
	inbox.list.SetFilterText("bob")
	visible := inbox.list.VisibleItems()
	if len(visible) != 2 {
		t.Fatalf("filter shows %d rows, want 2", len(visible))
	}
	want := map[uint32]bool{}
	for _, it := range visible {
		want[it.(item).uid] = true
	}

	inbox.toggleVisualMode()
	inbox.list.CursorDown()
	inbox.updateVisualSelection()

	got := map[uint32]bool{}
	for uid := range inbox.selectedUIDs {
		got[uid] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("visual selection picked %v, want the filtered rows %v", got, want)
	}
}

// TestNormalizeInboxRowText: line breaks and tabs become spaces, and text
// without any comes back as it is without a copy.
func TestNormalizeInboxRowText(t *testing.T) {
	if got, want := normalizeInboxRowText("a\r\nb\tc\nd\re"), "a b c d e"; got != want {
		t.Errorf("normalizeInboxRowText = %q, want %q", got, want)
	}
	for _, s := range []string{"", "plain text", "Zoë ✉ 日本語 <a@example.com>"} {
		if got := normalizeInboxRowText(s); got != s {
			t.Errorf("normalizeInboxRowText(%q) = %q, want it unchanged", s, got)
		}
	}
	if n := testing.AllocsPerRun(100, func() { _ = normalizeInboxRowText("plain text") }); n != 0 {
		t.Errorf("normalizeInboxRowText of plain text allocates %v times, want 0", n)
	}
}

// TestInboxSetEmailsAllocations: rebuilding the list of 5000 emails builds
// the list model with its items in one pass. Building it with the items and
// then applying each setting re-paginated them every time and took about
// 68000 allocations and 26 MB a rebuild; one pass takes about 36000 and 9 MB.
func TestInboxSetEmailsAllocations(t *testing.T) {
	const maxAllocs, maxBytes = 52000, 17 << 20
	accounts := []config.Account{{ID: "a", Email: "a@example.com"}}
	emails := inboxBenchEmails(5000)
	inbox := NewInbox(emails, accounts)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	run := 0
	allocs := testing.AllocsPerRun(3, func() {
		run++
		inbox.SetEmails(emails[run%2:], accounts) // other emails than it lists
	})
	runtime.ReadMemStats(&after)
	bytesPerRun := (after.TotalAlloc - before.TotalAlloc) / 4

	if allocs > maxAllocs {
		t.Errorf("SetEmails of 5000 emails allocates %v times, want at most %d", allocs, maxAllocs)
	}
	if bytesPerRun > maxBytes {
		t.Errorf("SetEmails of 5000 emails allocates %d bytes, want at most %d", bytesPerRun, maxBytes)
	}
	if got := len(inbox.list.Items()); got != 5000 {
		t.Errorf("list has %d items, want 5000", got)
	}
}
