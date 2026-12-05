package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
)

func (m *Settings) updateContacts(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.contactsConfirming {
		switch msg.String() {
		case "y", "Y":
			m.contactsConfirming = false
			if m.contactsCursor < len(m.contactsList) {
				var cmd tea.Cmd
				if err := config.DeleteContact(m.contactsList[m.contactsCursor].Email); err != nil {
					cmd = settingsErrorCmd("Could not delete contact", err)
				}
				m.contactsList = config.GetNamedContacts()
				if m.contactsCursor >= len(m.contactsList) && m.contactsCursor > 0 {
					m.contactsCursor--
				}
				return m, cmd
			}
		case "n", "N", "esc":
			m.contactsConfirming = false
		}
		return m, nil
	}

	itemCount := len(m.contactsList) + 1 // +1 for "Add New Contact"

	switch msg.String() {
	case "up", "k":
		m.contactsCursor = (m.contactsCursor - 1 + itemCount) % itemCount
	case keyDown, "j":
		m.contactsCursor = (m.contactsCursor + 1) % itemCount
	case "d":
		if m.contactsCursor < len(m.contactsList) {
			m.contactsConfirming = true
		}
	case "e":
		if m.contactsCursor < len(m.contactsList) {
			c := m.contactsList[m.contactsCursor]
			return m, func() tea.Msg {
				return GoToEditContactMsg{
					OriginalEmail: c.Email,
					Name:          c.Name,
					Email:         c.Email,
				}
			}
		}
	case keyEnter:
		if m.contactsCursor == len(m.contactsList) {
			return m, func() tea.Msg { return GoToAddContactMsg{} }
		}
		if m.contactsCursor < len(m.contactsList) {
			c := m.contactsList[m.contactsCursor]
			return m, func() tea.Msg {
				return GoToEditContactMsg{
					OriginalEmail: c.Email,
					Name:          c.Name,
					Email:         c.Email,
				}
			}
		}
	}
	return m, nil
}

// contactsPage lists the named contacts followed by "Add New Contact". The
// rows are drawn when shown: a long address book costs no more to lay out
// than a screenful.
func (m *Settings) contactsPage() settingsPage {
	contacts, selected := m.contactsList, m.pageSelection(m.contactsCursor)
	header := ""
	if len(contacts) == 0 {
		header = lsStyles.muted.Render(t("settings_contacts.no_contacts")) + "\n"
	}
	var inert []string
	if m.contactsCursor == len(contacts) {
		// The add row has no contact to edit or delete.
		inert = []string{"e", "d"}
	}
	return settingsPage{
		key:      "contacts",
		header:   header,
		bodyLen:  len(contacts) + 1,
		focusTop: m.contactsCursor,
		focusBot: m.contactsCursor,
		help:     t("settings_contacts.help"),
		inert:    inert,
		rows:     true,
		selected: selected,
		line: func(i int) string {
			if i == len(contacts) {
				return settingsAddRow(t("settings_contacts.add_contact"), i == selected)
			}
			rest := "  " + lsStyles.muted.Render("<"+contacts[i].Email+">")
			return settingsRow(contacts[i].Name, rest, i == selected)
		},
	}
}
