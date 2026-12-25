package app

import (
	"slices"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/tui"
)

func TestContactsAndListsKeepNamesWithCommas(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)

	m.saveContactsAfterSend(tui.SendEmailMsg{To: `"Doe, John" <john@example.com>, bob@example.com`, AccountID: "acct"})
	found := config.SearchContactsForAccount("example.com", "acct")
	if len(found) != 2 || !slices.ContainsFunc(found, func(c config.Contact) bool { return c.Name == "Doe, John" && c.Email == "john@example.com" }) {
		t.Errorf("saved the contacts %+v, want Doe, John and bob", found)
	}

	m.Update(tui.SaveMailingListMsg{Name: "Team", Addresses: "Doe, John <john@example.com>; bob@example.com", EditIndex: -1})
	if got, want := m.config.MailingLists[0].Addresses, []string{`"Doe, John" <john@example.com>`, "bob@example.com"}; !slices.Equal(got, want) {
		t.Errorf("the list holds %q, want %q", got, want)
	}
}
