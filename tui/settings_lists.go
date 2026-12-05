package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m *Settings) updateMailingLists(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.listsConfirmingDelete {
		switch msg.String() {
		case "y", "Y":
			m.listsConfirmingDelete = false
			if m.listsCursor < len(m.cfg.MailingLists) {
				m.cfg.MailingLists = append(m.cfg.MailingLists[:m.listsCursor], m.cfg.MailingLists[m.listsCursor+1:]...)
				if m.listsCursor >= len(m.cfg.MailingLists) && m.listsCursor > 0 {
					m.listsCursor--
				}
				return m, m.saveConfig()
			}
		case "n", "N", "esc":
			m.listsConfirmingDelete = false
		}
		return m, nil
	}

	switch msg.String() {
	case "up", "k":
		itemCount := len(m.cfg.MailingLists) + 1
		m.listsCursor = (m.listsCursor - 1 + itemCount) % itemCount
	case keyDown, "j":
		itemCount := len(m.cfg.MailingLists) + 1
		m.listsCursor = (m.listsCursor + 1) % itemCount
	case "d":
		if m.listsCursor < len(m.cfg.MailingLists) {
			m.listsConfirmingDelete = true
		}
	case "e":
		return m, m.editMailingListCmd()
	case keyEnter:
		if m.listsCursor == len(m.cfg.MailingLists) {
			return m, func() tea.Msg { return GoToAddMailingListMsg{} }
		}
		// "enter: select" on an existing list opens it for editing.
		return m, m.editMailingListCmd()
	}
	return m, nil
}

// editMailingListCmd opens the editor for the list under the cursor (nil on
// the "Add New" row).
func (m *Settings) editMailingListCmd() tea.Cmd {
	if m.listsCursor < 0 || m.listsCursor >= len(m.cfg.MailingLists) {
		return nil
	}
	list := m.cfg.MailingLists[m.listsCursor]
	idx := m.listsCursor
	addresses := strings.Join(list.Addresses, ", ")
	return func() tea.Msg {
		return GoToEditMailingListMsg{
			Index:     idx,
			Name:      list.Name,
			Addresses: addresses,
		}
	}
}

// mailingListsPage lists the mailing lists followed by "Add New Mailing
// List". The rows are drawn when shown.
func (m *Settings) mailingListsPage() settingsPage {
	lists, selected := m.cfg.MailingLists, m.pageSelection(m.listsCursor)
	header := ""
	if len(lists) == 0 {
		header = lsStyles.muted.Render(t("settings_mailing_lists.no_lists")) + "\n"
	}
	var inert []string
	if m.listsCursor == len(lists) {
		// The add row has no list to edit or delete.
		inert = []string{"e", "d"}
	}
	return settingsPage{
		key:      "lists",
		header:   header,
		bodyLen:  len(lists) + 1,
		focusTop: m.listsCursor,
		focusBot: m.listsCursor,
		help:     t("settings_mailing_lists.help"),
		inert:    inert,
		rows:     true,
		selected: selected,
		line: func(i int) string {
			if i == len(lists) {
				return settingsAddRow(t("settings_mailing_lists.add_list"), i == selected)
			}
			addrCount := tn("settings_mailing_lists.address_count", len(lists[i].Addresses), map[string]interface{}{
				keyCount: len(lists[i].Addresses),
			})
			rest := " " + lsStyles.muted.Render("- "+addrCount)
			return settingsRow(lists[i].Name, rest, i == selected)
		},
	}
}
