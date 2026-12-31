package tui

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/floatpane/matcha/plugin"
)

func settingsKey(s string) tea.KeyPressMsg {
	switch s {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

// settingsRowOf returns the screen row of the first rendered line containing
// needle, or -1.
func settingsRowOf(t *testing.T, s *Settings, needle string) int {
	t.Helper()
	for i, line := range strings.Split(ansi.Strip(s.View().Content), "\n") {
		if strings.Contains(line, needle) {
			return i
		}
	}
	t.Fatalf("%q not found in settings view", needle)
	return -1
}

// TestSettingsDeletePromptDoesNotLeakAcrossCategories reproduces the crash
// where a delete prompt opened under Accounts survived esc and was rendered
// (and indexed) by the empty Mailing Lists page.
func TestSettingsDeletePromptDoesNotLeakAcrossCategories(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{
		Accounts: []config.Account{{ID: "a", Email: "a@example.com"}},
	})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	// The original crash: Settings → Accounts → d → esc → j j. Esc now
	// answers the prompt; a second esc returns to the menu, from where j j
	// previews the empty Mailing Lists page.
	for _, k := range []string{"j", "enter", "d", "esc", "j", "j", "esc", "j", "j"} {
		s.Update(settingsKey(k))
		_ = s.View() // must not panic
	}
	if s.activeCategory != CategoryMailingLists || s.activePane != PaneMenu {
		t.Fatalf("expected the Mailing Lists preview, got category %d pane %d", s.activeCategory, s.activePane)
	}
	if s.accountsConfirmingDelete || s.listsConfirmingDelete {
		t.Fatal("no delete prompt may survive leaving the page")
	}

	// Even a stale flag must not be able to index another category's list.
	s.accountsConfirmingDelete = true
	s.activePane = PaneContent
	_ = s.View()
	s.activePane = PaneMenu
	s.accountsConfirmingDelete = false

	// Opening the lists page and pressing y must not act on a prompt that
	// was opened elsewhere.
	s.cfg.MailingLists = []config.MailingList{{Name: "keep me"}}
	s.Update(settingsKey("enter"))
	s.Update(settingsKey("y"))
	if len(s.cfg.MailingLists) != 1 {
		t.Fatal("y on the mailing lists page deleted a list without a prompt")
	}
}

// TestSettingsEscCancelsPromptBeforeLeaving keeps esc on a pending prompt:
// it answers "no" instead of jumping to the menu with the prompt still set.
func TestSettingsEscCancelsPromptBeforeLeaving(t *testing.T) {
	s := NewSettings(&config.Config{
		Accounts: []config.Account{{ID: "a", Email: "a@example.com"}},
	})
	s.openCategory(CategoryAccounts)
	s.Update(settingsKey("d"))
	if !s.accountsConfirmingDelete {
		t.Fatal("d should open the delete prompt")
	}
	s.Update(settingsKey("esc"))
	if s.accountsConfirmingDelete {
		t.Fatal("esc should cancel the delete prompt")
	}
	if s.activePane != PaneContent {
		t.Fatal("esc on a prompt should stay on the page")
	}
}

// TestSettingsMenuClickOpensCategory checks the menu click rows against the
// rendered view (the first category used to be off by one) and that a click
// opens a category exactly like enter does.
func TestSettingsMenuClickOpensCategory(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	if got, want := s.categoriesStartY(), settingsRowOf(t, s, "▌ General"); got != want {
		t.Fatalf("categoriesStartY() = %d, but General is drawn on row %d", got, want)
	}

	row := settingsRowOf(t, s, "Accounts")
	s.Update(tea.MouseClickMsg{X: 5, Y: row, Button: tea.MouseLeft})
	if s.activeCategory != CategoryAccounts || s.activePane != PaneContent || s.menuCursor != int(CategoryAccounts) {
		t.Fatalf("click on Accounts opened category %d (pane %d, menu %d)", s.activeCategory, s.activePane, s.menuCursor)
	}

	// Like enter, a click on App Encryption focuses the password field.
	s.leaveContent()
	row = settingsRowOf(t, s, "App Encryption")
	s.Update(tea.MouseClickMsg{X: 5, Y: row, Button: tea.MouseLeft})
	if s.activeCategory != CategoryEncryption {
		t.Fatalf("click opened category %d, want encryption", s.activeCategory)
	}
	if !config.IsSecureModeEnabled() && !s.encPasswordInput.Focused() {
		t.Fatal("opening encryption by click should focus the password input")
	}
}

// TestSettingsContentClickSelectsVisibleRow clicks rows of a scrolled list:
// a click selects the row under the pointer, a double click activates it.
func TestSettingsContentClickSelectsVisibleRow(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.openCategory(CategoryGeneral)
	s.generalCursor = len(s.buildGeneralOptions()) - 1 // scrolls the list

	label := i18nT("settings_general.show_original_on_reply")
	row := settingsRowOf(t, s, label)
	s.Update(tea.MouseClickMsg{X: 40, Y: row, Button: tea.MouseLeft})
	if got := s.buildGeneralOptions()[s.generalCursor].labelKey; got != "settings_general.show_original_on_reply" {
		t.Fatalf("click selected %q", got)
	}

	accounts := NewSettings(&config.Config{Accounts: []config.Account{
		{ID: "a", Email: "a@example.com"},
		{ID: "b", Email: "b@example.com"},
	}})
	accounts.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	accounts.openCategory(CategoryAccounts)
	row = settingsRowOf(t, accounts, "b@example.com")
	accounts.Update(tea.MouseClickMsg{X: 40, Y: row, Button: tea.MouseLeft})
	if accounts.accountsCursor != 1 || accounts.isCryptoConfig {
		t.Fatalf("single click should only select (cursor %d, crypto %v)", accounts.accountsCursor, accounts.isCryptoConfig)
	}
	accounts.Update(tea.MouseClickMsg{X: 40, Y: row, Button: tea.MouseLeft})
	if !accounts.isCryptoConfig || accounts.editingAccountIdx != 1 {
		t.Fatal("double click should activate the account like enter")
	}
}

// testSettingsConfig is a config with one account, for the settings tests.
func testSettingsConfig() *config.Config {
	return &config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com", Name: "Alice", FetchEmail: "a@example.com"}}}
}

// newCryptoSettings returns a w x h settings screen showing the crypto form
// of the account of testSettingsConfig.
func newCryptoSettings(t *testing.T, w, h int) *Settings {
	t.Helper()
	s := NewSettings(testSettingsConfig())
	s.Update(tea.WindowSizeMsg{Width: w, Height: h})
	s.openCategory(CategoryAccounts)
	s.Update(settingsKey("enter"))
	if !s.isCryptoConfig {
		t.Fatal("enter on the account should open its crypto settings")
	}
	return s
}

// cellInRow returns the column of the first text on row y of frame.
func cellInRow(t *testing.T, frame string, y int, text string) int {
	t.Helper()
	line := ansi.Strip(strings.Split(frame, "\n")[y])
	i := strings.Index(line, text)
	if i < 0 {
		t.Fatalf("%q is not on row %d: %q", text, y, line)
	}
	return ansi.StringWidth(line[:i])
}

// generalIndex returns the place of the General option labelled key in
// the page's list.
func generalIndex(t *testing.T, s *Settings, key string) int {
	t.Helper()
	for i, opt := range s.buildGeneralOptions() {
		if opt.labelKey == key {
			return i
		}
	}
	t.Fatalf("there is no General option %q", key)
	return -1
}

// TestSettingsViewFitsScreen draws every page, previewed from the menu and
// opened, the crypto form, the delete confirmation and the encryption form
// with an error, at a wide, a common and a narrow size: always exactly the
// screen, with the help bar of an open page on it.
func TestSettingsViewFitsScreen(t *testing.T) {
	testhome.Use(t, t.TempDir())
	for _, size := range [][2]int{{120, 36}, {80, 24}, {60, 20}} {
		w, h := size[0], size[1]
		for cat := range settingsCategoryCount {
			s := NewSettings(testSettingsConfig())
			s.Update(tea.WindowSizeMsg{Width: w, Height: h})
			s.menuCursor, s.activeCategory = cat, SettingsCategory(cat)
			assertExactSize(t, fmt.Sprintf("category %d previewed", cat), s.View().Content, w, h)
			s.openCategory(SettingsCategory(cat))
			view := s.View().Content
			assertExactSize(t, fmt.Sprintf("category %d", cat), view, w, h)
			if !strings.Contains(ansi.Strip(view), i18nT("settings.help_content")) {
				t.Errorf("%dx%d category %d: help bar not on screen", w, h, cat)
			}
		}

		assertExactSize(t, "crypto form", newCryptoSettings(t, w, h).View().Content, w, h)

		s := NewSettings(testSettingsConfig())
		s.Update(tea.WindowSizeMsg{Width: w, Height: h})
		s.openCategory(CategoryAccounts)
		s.Update(settingsKey("d"))
		if !s.dialogOpen() {
			t.Fatal("d should ask to delete the account")
		}
		assertExactSize(t, "delete confirmation", s.View().Content, w, h)

		s.openCategory(CategoryEncryption)
		s.encError = i18nT("settings_encryption.error_mismatch")
		assertExactSize(t, "encryption form", s.View().Content, w, h)
	}
}

// TestSettingsEncryptionSubmitsOnce locks the form while encryption runs and
// clears a stale error once it succeeds. The returned commands are never
// executed: they would enable secure mode for real.
func TestSettingsEncryptionSubmitsOnce(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if config.IsSecureModeEnabled() {
		t.Skip("secure mode is enabled in this environment")
	}
	s := NewSettings(&config.Config{})
	s.openCategory(CategoryEncryption)
	s.encPasswordInput.SetValue("correct horse")
	s.encConfirmInput.SetValue("correct horse")
	s.encFocusIndex = 2

	if _, cmd := s.Update(settingsKey("enter")); cmd == nil || !s.encEnabling {
		t.Fatal("enter on the button should start encryption")
	}
	if _, cmd := s.Update(settingsKey("enter")); cmd != nil {
		t.Fatal("a second enter while encrypting must not submit again")
	}

	s.encError = "previous failure"
	s.Update(SecureModeEnabledMsg{})
	if s.encError != "" || s.encEnabling {
		t.Fatalf("success should clear the error and the busy state (err %q)", s.encError)
	}
}

// TestSettingsRestoreStateSyncsMenu keeps the menu highlight on the category
// that is shown after a restore (e.g. returning from the contact editor).
func TestSettingsRestoreStateSyncsMenu(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.RestoreState(SettingsState{ActivePane: PaneContent, ActiveCategory: CategoryContacts})
	if s.menuCursor != int(CategoryContacts) {
		t.Fatalf("menu highlights %d while showing contacts", s.menuCursor)
	}
}

func TestSettingsLanguageCyclesThroughTranslations(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	cfg := &config.Config{Language: "en"}
	m := NewSettings(cfg)
	language := generalIndex(t, m, "settings_general.language")
	seen := map[string]bool{}
	for range 20 {
		m.handleGeneralOption(language, "enter") // used to divide by zero with no registered languages
		if cfg.Language == "" || i18n.GetManager().GetLanguage() != cfg.Language {
			t.Fatalf("language %q was selected but %q is active", cfg.Language, i18n.GetManager().GetLanguage())
		}
		seen[cfg.Language] = true
	}
	if len(seen) < 2 {
		t.Fatalf("cycling the language visited only %v", seen)
	}
}

// Without a language in the config, matcha uses that of the system.
func TestSettingsShowTheLanguageInUse(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	if err := i18n.GetManager().SetLanguage("de"); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	m := NewSettings(cfg)
	language := generalIndex(t, m, "settings_general.language")
	if got, want := m.buildGeneralOptions()[language].value, getLanguageLabel("de"); got != want {
		t.Errorf("the settings show %q, want %q", got, want)
	}
	m.handleGeneralOption(language, "enter")
	if cfg.Language != "en" {
		t.Errorf("the language after German is %q, want the next one, en", cfg.Language)
	}
}

// TestSettingsHoverHighlightsWithoutMoving hovers a category: the hover
// restyles the row but moves nothing, the same cell again reports no
// change, and the pointer leaving clears the hover.
func TestSettingsHoverHighlightsWithoutMoving(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	before := s.View().Content

	x, y := 5, s.categoriesStartY()+int(CategoryTheme)
	if !s.Hover(x, y) {
		t.Fatal("hovering a category should report a change")
	}
	if s.Hover(x, y) {
		t.Fatal("hovering the same cell again should report no change")
	}
	if s.menuCursor != int(CategoryGeneral) || s.activeCategory != CategoryGeneral {
		t.Fatalf("hover moved the menu to %d", s.menuCursor)
	}
	if got := s.PointerShape(); got != listScreenPointer {
		t.Fatalf("pointer over a category is %q", got)
	}
	if s.View().Content == before {
		t.Fatal("the hovered category should be highlighted")
	}
	if !s.Hover(-1, -1) {
		t.Fatal("the pointer leaving should clear the hover")
	}
	if s.View().Content != before || s.PointerShape() != "" {
		t.Fatal("clearing the hover should restore the view and the pointer")
	}
}

// TestSettingsViewDoesNotChangeState draws a page whose focus moved off
// screen outside Update: both draws scroll to the focus the same way and
// neither changes the stored scroll state.
func TestSettingsViewDoesNotChangeState(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	s.openCategory(CategoryGeneral)
	s.generalCursor = len(s.buildGeneralOptions()) - 1

	stored := maps.Clone(s.scroll)
	first := s.View().Content
	if second := s.View().Content; second != first {
		t.Fatal("two draws in a row differ")
	}
	if !maps.Equal(stored, s.scroll) {
		t.Fatalf("View changed the scroll state from %v to %v", stored, s.scroll)
	}
	if s.frame().start == 0 {
		t.Fatal("the page should be drawn scrolled to the focused option")
	}
}

// settingsTrack returns the screen column of frame f's scrollbar and the
// screen rows its track spans.
func settingsTrack(f settingsFrame) (x, top, bottom int) {
	bar := f.scrollbar(Scrollbar{}, false)
	top, height := f.scrollPanel(&bar).ScrollTrack()
	return f.contentX + f.content.ScrollbarColumn(), top, top + height - 1
}

// TestSettingsScrollbarClickAndDrag scrolls a long list with its
// scrollbar: a press low on the track jumps down, dragging the thumb to
// the top scrolls back, and the release ends the drag. The list's cursor
// moves along into the rows shown, as in every other list.
func TestSettingsScrollbarClickAndDrag(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	s.openCategory(CategoryGeneral)
	f := s.frame()
	if f.end-f.start >= f.page.bodyLen {
		t.Fatal("the general page should not fit at 80x16")
	}
	x, top, bottom := settingsTrack(f)

	s.Update(tea.MouseClickMsg{X: x, Y: bottom, Button: tea.MouseLeft})
	if f = s.frame(); f.start == 0 {
		t.Fatal("a press low on the track should scroll down")
	}
	if s.generalCursor < f.start || s.generalCursor >= f.end {
		t.Fatalf("the cursor %d is outside the rows shown, %d..%d", s.generalCursor, f.start, f.end)
	}
	if !s.bar.Dragging() {
		t.Fatal("a press on the track should start a drag")
	}
	s.Update(tea.MouseMotionMsg{X: x, Y: top, Button: tea.MouseLeft})
	if f = s.frame(); f.start != 0 {
		t.Fatalf("dragging to the top left the page at row %d", f.start)
	}
	if s.generalCursor >= f.end {
		t.Fatalf("the cursor %d is below the rows shown, %d..%d", s.generalCursor, f.start, f.end)
	}
	s.Update(tea.MouseReleaseMsg{X: x, Y: top, Button: tea.MouseLeft})
	if s.bar.Dragging() {
		t.Fatal("the release should end the drag")
	}
}

// TestSettingsScrollbarThenKeysGoOn scrolls a list down with the scrollbar
// and then moves on with a wheel notch and a key: the list goes on from
// the rows the scrollbar showed instead of jumping back to the old cursor.
// (The tip under the list follows the cursor, so the window itself may
// grow or shrink by a row on the way.)
func TestSettingsScrollbarThenKeysGoOn(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	s.openCategory(CategoryGeneral)
	x, _, bottom := settingsTrack(s.frame())
	s.Update(tea.MouseClickMsg{X: x, Y: bottom, Button: tea.MouseLeft})
	s.Update(tea.MouseReleaseMsg{X: x, Y: bottom, Button: tea.MouseLeft})
	f := s.frame()
	if f.start == 0 {
		t.Fatal("a press low on the track should scroll down")
	}
	if s.generalCursor < f.start || s.generalCursor >= f.end {
		t.Fatalf("the scrollbar left the cursor %d outside the rows shown, %d..%d", s.generalCursor, f.start, f.end)
	}

	for _, step := range []struct {
		name string
		msg  tea.Msg
	}{
		{"a wheel notch", tea.MouseWheelMsg{X: 40, Y: 5, Button: tea.MouseWheelDown}},
		{"down", tea.KeyPressMsg{Code: tea.KeyDown}},
	} {
		cursor := s.generalCursor
		s.Update(step.msg)
		f = s.frame()
		if s.generalCursor != cursor+1 || s.generalCursor < f.start || s.generalCursor >= f.end {
			t.Fatalf("%s moved the cursor from %d to %d with rows %d..%d shown; want the next row, shown", step.name, cursor, s.generalCursor, f.start, f.end)
		}
	}
}

// TestSettingsScrollbarKeepsFormFocus scrolls the crypto form with its
// scrollbar: unlike a list, a form keeps its focus where it is.
func TestSettingsScrollbarKeepsFormFocus(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := newCryptoSettings(t, 100, 20)
	x, _, bottom := settingsTrack(s.frame())
	s.Update(tea.MouseClickMsg{X: x, Y: bottom, Button: tea.MouseLeft})
	if s.frame().start == 0 {
		t.Fatal("a press low on the track should scroll the form down")
	}
	if s.cryptoFocusIndex != cryptoFieldSMIMECert {
		t.Fatalf("the scrollbar moved the form's focus to field %d", s.cryptoFocusIndex)
	}
}

// TestSettingsCryptoCancelButtonClick clicks the Cancel button of an
// account's crypto form, which leaves the form like enter on it.
func TestSettingsCryptoCancelButtonClick(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := newCryptoSettings(t, 100, 40)
	x, y := cellOf(t, s.View().Content, i18nT("common.cancel"))
	if !s.Hover(x, y) || s.PointerShape() != listScreenPointer {
		t.Fatal("the Cancel button should take the hover and the pointer hand")
	}
	s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if s.isCryptoConfig {
		t.Fatal("clicking Cancel should leave the crypto settings")
	}
}

// TestSettingsDeleteDialogButtons answers the delete confirmation with the
// mouse: No keeps the account, Yes deletes it.
func TestSettingsDeleteDialogButtons(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}}})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.openCategory(CategoryAccounts)

	s.Update(settingsKey("d"))
	_, noX, y := confirmButtonCells(t, s.View().Content)
	s.Update(tea.MouseClickMsg{X: noX, Y: y, Button: tea.MouseLeft})
	if s.dialogOpen() {
		t.Fatal("clicking No should close the confirmation")
	}

	s.Update(settingsKey("d"))
	yesX, _, y := confirmButtonCells(t, s.View().Content)
	_, cmd := s.Update(tea.MouseClickMsg{X: yesX, Y: y, Button: tea.MouseLeft})
	if s.dialogOpen() || cmd == nil {
		t.Fatal("clicking Yes should answer the confirmation")
	}
	if msg, ok := cmd().(DeleteAccountMsg); !ok || msg.AccountID != "a" {
		t.Fatalf("clicking Yes sent %#v, want the account deleted", msg)
	}
}

// TestSettingsKeySourceClickPicksOption clicks the options of the crypto
// form's Key Source choice: each click picks the option clicked, however
// often it is clicked, while a click on the label or between the options
// only focuses the field.
func TestSettingsKeySourceClickPicksOption(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := newCryptoSettings(t, 100, 40)
	view := s.View().Content
	fileX, y := cellOf(t, view, "File")
	yubiX := cellInRow(t, view, y, "YubiKey")
	click := func(x, y int) {
		s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	}

	if !s.Hover(yubiX, y) || s.PointerShape() != listScreenPointer {
		t.Fatal("an option should take the hover and the pointer hand")
	}
	if s.View().Content == view {
		t.Fatal("the hovered option should be highlighted")
	}
	s.Hover(-1, -1)

	for i, step := range []struct {
		x    int
		want string
	}{
		{yubiX, keyYubikey}, {yubiX, keyYubikey},
		{fileX, "file"}, {fileX, "file"},
		{fileX - 2, "file"}, // the option's mark
		{yubiX, keyYubikey},
	} {
		click(step.x, y)
		if s.pgpKeySource != step.want || s.cryptoFocusIndex != cryptoFieldKeySource {
			t.Fatalf("click %d at column %d: source %q, focus %d; want %q on the key source", i, step.x, s.pgpKeySource, s.cryptoFocusIndex, step.want)
		}
	}

	s.cryptoSetFocus(cryptoFieldSMIMECert)
	labelX, labelY := cellOf(t, s.View().Content, "Key Source:")
	click(labelX, labelY)
	if s.cryptoFocusIndex != cryptoFieldKeySource || s.pgpKeySource != keyYubikey {
		t.Fatalf("a click on the label should only focus the field (focus %d, source %q)", s.cryptoFocusIndex, s.pgpKeySource)
	}
	click(fileX+len("File")+1, y) // between the options
	if s.pgpKeySource != keyYubikey {
		t.Fatal("a click between the options should pick none")
	}
}

// TestSettingsSwitchClicksFlipAtOnce clicks switches on the General page,
// in a plugin's settings and in the crypto form: everywhere a single click
// on a switch flips it, a second one flips it back, and a click on its
// label only selects the row or focuses the field.
func TestSettingsSwitchClicksFlipAtOnce(t *testing.T) {
	click := func(s *Settings, x, y int) {
		s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	}

	t.Run("general", func(t *testing.T) {
		testhome.Use(t, t.TempDir())
		cfg := &config.Config{}
		s := NewSettings(cfg)
		s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		s.openCategory(CategoryGeneral)
		view := s.View().Content
		labelX, y := cellOf(t, view, i18nT("settings_general.hide_tips"))
		switchX := cellInRow(t, view, y, lsSwitchOff)
		click(s, labelX, y)
		if cfg.HideTips || s.generalCursor != generalIndex(t, s, "settings_general.hide_tips") {
			t.Fatalf("a click on the label should only select the option (on %v, cursor %d)", cfg.HideTips, s.generalCursor)
		}
		click(s, switchX, y)
		if !cfg.HideTips {
			t.Fatal("a click on the switch should flip it")
		}
		click(s, switchX, y)
		if cfg.HideTips {
			t.Fatal("a second click on the switch should flip it back")
		}
	})

	t.Run("plugin", func(t *testing.T) {
		home := t.TempDir()
		testhome.Use(t, home)
		dir := filepath.Join(home, ".config", "matcha", "plugins")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		src := `require("matcha").settings({flag = {type = "boolean", default = false, label = "Flag"}})`
		if err := os.WriteFile(filepath.Join(dir, "demo.lua"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		plugins := plugin.NewManager()
		defer plugins.Close()
		plugins.LoadPlugins()
		flag := func() bool {
			v, _ := plugins.GetSettingValue("demo", "flag")
			on, _ := v.(bool)
			return on
		}

		s := NewSettings(&config.Config{})
		s.SetPlugins(plugins)
		s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		s.openCategory(CategoryPlugins)
		s.Update(settingsKey("enter")) // the demo plugin's settings
		view := s.View().Content
		labelX, y := cellOf(t, view, "Flag")
		switchX := cellInRow(t, view, y, lsSwitchOff)
		click(s, labelX, y)
		if flag() {
			t.Fatal("a click on the label should only select the setting")
		}
		click(s, switchX, y)
		if !flag() {
			t.Fatal("a click on the switch should flip it")
		}
	})

	t.Run("crypto form", func(t *testing.T) {
		testhome.Use(t, t.TempDir())
		s := newCryptoSettings(t, 100, 40)
		view := s.View().Content
		labelX, labelY := cellOf(t, view, "Sign By Default:")
		switchX := cellInRow(t, view, labelY+1, lsSwitchOff)
		click(s, labelX, labelY)
		if s.cryptoFocusIndex != cryptoFieldSMIMESign || s.smimeSign {
			t.Fatalf("a click on the label should only focus the field (focus %d)", s.cryptoFocusIndex)
		}
		click(s, switchX, labelY+1)
		if !s.smimeSign {
			t.Fatal("a click on the switch should flip it")
		}
		click(s, switchX, labelY+1)
		if s.smimeSign {
			t.Fatal("a second click on the switch should flip it back")
		}
	})
}

// TestSettingsEncryptionPageDrawsCachedState draws the encryption page
// from the cached secure-mode state, which entering the page and the
// results of enabling and disabling refresh: drawing, which hover repeats
// on every pointer move, never checks the disk.
func TestSettingsEncryptionPageDrawsCachedState(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if config.IsSecureModeEnabled() {
		t.Skip("secure mode is enabled in this environment")
	}
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.openCategory(CategoryEncryption)
	enabled := i18nT("settings_encryption.enabled")
	shown := func() bool { return strings.Contains(ansi.Strip(s.View().Content), enabled) }
	if shown() {
		t.Fatal("encryption is off: the password form should be shown")
	}
	s.secureMode = true // what the cache holds once encryption is on
	if !shown() {
		t.Fatal("the page should follow the cached state")
	}
	s.Update(SecureModeDisabledMsg{})
	if s.secureMode || shown() {
		t.Fatal("the result of disabling should refresh the cached state")
	}
}

// TestSettingsHoverReusesLayout moves the pointer around: the screen is
// laid out once for all the moves and PointerShape reuses what Hover
// found, until a message changes the model. The pointer shape then
// follows the new layout under the resting pointer.
func TestSettingsHoverReusesLayout(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := s.View().Content
	y := 23
	x := cellInRow(t, view, y, "select") // the menu's "right/enter: select" hint
	s.Hover(x, y)
	kept := s.hover
	if kept == nil || s.PointerShape() != listScreenPointer {
		t.Fatal("a footer hint should take the pointer hand")
	}
	s.Hover(x+1, y)
	s.Hover(5, s.categoriesStartY())
	s.Hover(x, y)
	if s.PointerShape(); s.hover != kept {
		t.Fatal("pointer moves should reuse the layout")
	}

	s.Update(settingsKey("enter")) // General opens: the footer only says how to go back
	if s.hover != nil {
		t.Fatal("a message should drop the kept layout")
	}
	if got := s.PointerShape(); got != "" {
		t.Fatalf("the pointer rests on the new footer's blank, yet asks for %q", got)
	}
}

// TestSettingsCachesRefreshOnPageEntry adds a theme and a signature while
// Settings is open: pages show the values read when they were entered (no
// disk I/O per render), and entering a page reads them anew.
func TestSettingsCachesRefreshOnPageEntry(t *testing.T) {
	home := t.TempDir()
	testhome.Use(t, home)
	s := NewSettings(&config.Config{})
	// Tall enough to show a custom theme below all the built-in ones.
	s.Update(tea.WindowSizeMsg{Width: 120, Height: 44})
	shown := func(text string) bool { return strings.Contains(ansi.Strip(s.View().Content), text) }

	dir := filepath.Join(home, ".config", "matcha", "themes")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "zz.json"), []byte(`{"name": "Zz Test Theme", "accent": "#BD93F9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.menuCursor, s.activeCategory = int(CategoryTheme), CategoryTheme
	if shown("Zz Test Theme") {
		t.Fatal("the themes should be the ones read when Settings opened")
	}
	s.openCategory(CategoryTheme)
	if !shown("Zz Test Theme") {
		t.Fatal("entering the Theme page should list a theme added since")
	}

	notSet := i18nT("settings_general.signature_not_configured")
	s.openCategory(CategoryGeneral)
	if !shown(notSet) {
		t.Fatal("no signature is set yet")
	}
	if err := config.SaveSignature("Best,\nMe"); err != nil {
		t.Fatal(err)
	}
	if !shown(notSet) {
		t.Fatal("the General page should show the value read when it was entered")
	}
	s.openCategory(CategoryGeneral)
	if shown(notSet) {
		t.Fatal("entering the General page should read the new signature")
	}
}

// TestSettingsWheelScrollsPaneUnderPointer turns the wheel over each pane
// whichever has the focus: the pane under the pointer scrolls and the focus
// stays where it was.
func TestSettingsWheelScrollsPaneUnderPointer(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if config.IsSecureModeEnabled() {
		t.Skip("secure mode is enabled in this environment")
	}
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	f := s.frame()
	if f.page.bodyLen <= f.avail {
		t.Fatal("the General page should not fit at this size")
	}
	overMenu := tea.MouseWheelMsg{X: 5, Y: s.categoriesStartY(), Button: tea.MouseWheelDown}
	overContent := tea.MouseWheelMsg{X: f.contentX + 10, Y: 3, Button: tea.MouseWheelDown}

	// Over the page the menu previews: the page scrolls, selecting nothing.
	s.Update(overContent)
	if s.activePane != PaneMenu || s.menuCursor != int(CategoryGeneral) || s.generalCursor != 0 {
		t.Fatalf("the wheel over the preview moved the menu or the page's cursor (pane %d, menu %d, cursor %d)", s.activePane, s.menuCursor, s.generalCursor)
	}
	if got := s.frame().start; got != 1 {
		t.Fatalf("the wheel over the preview should scroll it a row, it starts at row %d", got)
	}

	// Over the menu while it has the focus: the next category is previewed.
	s.Update(overMenu)
	if s.activePane != PaneMenu || s.activeCategory != CategoryAccounts {
		t.Fatalf("the wheel over the focused menu showed category %d (pane %d), want Accounts", s.activeCategory, s.activePane)
	}

	// Over the menu while a page has the focus: the next category's page
	// takes its place, still focused, and the page's own cursor stays.
	s.openCategory(CategoryGeneral)
	s.Update(overMenu)
	if s.activePane != PaneContent || s.activeCategory != CategoryAccounts || s.menuCursor != int(CategoryAccounts) {
		t.Fatalf("the wheel over the menu showed category %d (pane %d, menu %d), want Accounts in the focused content", s.activeCategory, s.activePane, s.menuCursor)
	}

	// A form with typed input keeps it: the wheel over the menu leaves it.
	s.openCategory(CategoryEncryption)
	s.encPasswordInput.SetValue("typed")
	s.Update(overMenu)
	if s.activeCategory != CategoryEncryption || s.encPasswordInput.Value() != "typed" {
		t.Fatal("the wheel over the menu should leave an open form alone")
	}
}

// TestSettingsFooterBackHintGoesBack clicks "left/esc: back to menu" on the
// encryption form, where left only moves the cursor of the focused field:
// the click goes back to the menu all the same. On a sub-form, whose esc
// cancels the form and where left moves within a field, the footer shows
// no way back.
func TestSettingsFooterBackHintGoesBack(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if config.IsSecureModeEnabled() {
		t.Skip("secure mode is enabled in this environment")
	}
	s := NewSettings(testSettingsConfig())
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.openCategory(CategoryEncryption)
	s.encPasswordInput.SetValue("secret")
	if s.encryptionInputCursorAtStart() {
		t.Fatal("the cursor should be after the typed password, where left moves it")
	}
	x, y := cellOf(t, s.View().Content, i18nT("settings.help_content"))
	_, cmd := s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	s.Update(hintKey(t, cmd))
	if s.activePane != PaneMenu {
		t.Fatal("clicking the way back should return to the menu")
	}

	if strings.Contains(ansi.Strip(newCryptoSettings(t, 100, 40).View().Content), i18nT("settings.help_content")) {
		t.Fatal("the crypto form has no key back to the menu, so its footer should not offer one")
	}
}

// TestSettingsPageHintsDoWhatTheySay clicks the crypto form's
// "space: toggle" hint: on a path field, where space would type a space,
// the hint is drawn but not clickable; on a switch it flips the switch.
func TestSettingsPageHintsDoWhatTheySay(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := newCryptoSettings(t, 100, 40)
	x, y := cellOf(t, s.View().Content, "space: toggle")
	if s.Hover(x, y) || s.PointerShape() != "" {
		t.Fatal("on a path field the space hint should be neither highlighted nor clickable")
	}
	if _, cmd := s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}); cmd != nil {
		t.Fatal("a click on the space hint of a path field should press nothing")
	}

	s.cryptoSetFocus(cryptoFieldSMIMESign)
	x, y = cellOf(t, s.View().Content, "space: toggle")
	_, cmd := s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if key := hintKey(t, cmd); key.String() != keySpaceBar {
		t.Fatalf("on a switch the space hint pressed %q, want space", key.String())
	} else {
		s.Update(key)
	}
	if !s.smimeSign {
		t.Fatal("pressing space on the switch should turn it on")
	}
}

// TestSettingsHoverReportsOnlyDrawnChanges hovers what draws no hover: the
// selected category, the selected row and a form field report no change,
// while still taking the pointer hand where a click acts.
func TestSettingsHoverReportsOnlyDrawnChanges(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if config.IsSecureModeEnabled() {
		t.Skip("secure mode is enabled in this environment")
	}
	s := NewSettings(&config.Config{})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if s.Hover(5, s.categoriesStartY()) {
		t.Fatal("hovering the selected category should report no change")
	}
	if s.PointerShape() != listScreenPointer {
		t.Fatal("the selected category is still clickable")
	}

	s.openCategory(CategoryGeneral)
	s.Hover(-1, -1)
	before := s.View().Content
	x, y := cellOf(t, before, i18nT(s.buildGeneralOptions()[0].labelKey))
	if s.Hover(x, y) || s.View().Content != before {
		t.Fatal("hovering the selected row should change nothing")
	}
	if !s.Hover(x, y+1) {
		t.Fatal("hovering the next row should report a change")
	}
	if !s.Hover(x, y) {
		t.Fatal("moving back onto the selected row clears the hover of the other")
	}

	s.openCategory(CategoryEncryption)
	s.Hover(-1, -1)
	x, y = cellOf(t, s.View().Content, i18nT("settings_encryption.confirm_label"))
	if s.Hover(x, y) {
		t.Fatal("hovering a form field should report no change")
	}
	if s.PointerShape() != listScreenPointer {
		t.Fatal("a form field is still clickable")
	}
}

// TestSettingsPreviewRowsLightUp hovers the entries of a page the menu only
// previews: a click there opens the page and selects the entry, so the
// entry under the pointer lights up as it does in the open page, under the
// pointer hand, while nothing moves and the menu keeps the focus. Off the
// entries no entry is lit, though a click still opens the page; a click on
// a switch of the preview selects its row without flipping it.
func TestSettingsPreviewRowsLightUp(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{Accounts: []config.Account{
		{ID: "a", Email: "a@example.com"},
		{ID: "b", Email: "b@example.com"},
	}})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.Update(settingsKey("j"))
	if s.activePane != PaneMenu || s.activeCategory != CategoryAccounts {
		t.Fatalf("expected the Accounts preview, got category %d pane %d", s.activeCategory, s.activePane)
	}
	hoverBg := ansi.Style{}.BackgroundColor(ui.HoverBg).String()
	lit := func(y int) bool { return strings.Contains(strings.Split(s.View().Content, "\n")[y], hoverBg) }
	before := s.View().Content
	x, y := cellOf(t, before, "b@example.com")

	if !s.Hover(x, y) {
		t.Fatal("hovering an entry of the preview should report a change")
	}
	if s.Hover(x+1, y) {
		t.Fatal("moving along the same entry should report no change")
	}
	if !lit(y) {
		t.Fatalf("the entry under the pointer is not lit up: %q", strings.Split(s.View().Content, "\n")[y])
	}
	if ansi.Strip(s.View().Content) != ansi.Strip(before) {
		t.Fatal("the hover changed what is drawn where")
	}
	if s.activePane != PaneMenu || s.menuCursor != int(CategoryAccounts) || s.accountsCursor != 0 {
		t.Fatalf("the hover moved the focus or the selection (pane %d, menu %d, entry %d)", s.activePane, s.menuCursor, s.accountsCursor)
	}
	if got := s.PointerShape(); got != listScreenPointer {
		t.Fatalf("pointer over an entry of the preview is %q", got)
	}

	if !s.Hover(x, y+3) || lit(y) {
		t.Fatal("the pointer leaving the entries should put their hover out")
	}
	if got := s.PointerShape(); got != listScreenPointer {
		t.Fatalf("a click anywhere on the preview opens the page, yet the pointer there is %q", got)
	}

	s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if s.activePane != PaneContent || s.activeCategory != CategoryAccounts || s.accountsCursor != 1 {
		t.Fatalf("the click opened category %d (pane %d) with entry %d selected, want Accounts with entry 1", s.activeCategory, s.activePane, s.accountsCursor)
	}
	if s.isCryptoConfig {
		t.Fatal("a single click on the preview should only select the entry")
	}

	s.leaveContent()
	s.Update(settingsKey("k"))
	view := s.View().Content
	_, y = cellOf(t, view, i18nT("settings_general.hide_tips"))
	x = cellInRow(t, view, y, lsSwitchOff)
	s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if s.activePane != PaneContent || s.generalCursor != generalIndex(t, s, "settings_general.hide_tips") || s.cfg.HideTips {
		t.Fatalf("a click on a switch of the preview should open General with its row selected and the switch as it was (pane %d, entry %d, on %v)", s.activePane, s.generalCursor, s.cfg.HideTips)
	}
}

// TestSettingsPreviewDoubleClickOnlySelects double-clicks entries of pages
// the menu only previews. The first click opens the page and selects the
// entry; it is no half of a double click, so the second, which hits the
// same entry in the open page, selects it again rather than acting on it:
// the account's form stays closed and the option keeps its value.
func TestSettingsPreviewDoubleClickOnlySelects(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{Accounts: []config.Account{
		{ID: "a", Email: "a@example.com"},
		{ID: "b", Email: "b@example.com"},
	}})
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	doubleClick := func(text string) {
		t.Helper()
		x, y := cellOf(t, s.View().Content, text)
		s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if s.activePane != PaneContent {
			t.Fatalf("a click on %q in the preview should open the page", text)
		}
		if gx, gy := cellOf(t, s.View().Content, text); gx != x || gy != y {
			t.Fatalf("%q moved from (%d, %d) to (%d, %d) as the page opened", text, x, y, gx, gy)
		}
		s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	}

	s.Update(settingsKey("j"))
	doubleClick("b@example.com")
	if s.activeCategory != CategoryAccounts || s.accountsCursor != 1 || s.isCryptoConfig {
		t.Fatalf("a double click on an account of the preview should open Accounts with it selected and its form closed (category %d, entry %d, form %v)", s.activeCategory, s.accountsCursor, s.isCryptoConfig)
	}

	s.leaveContent()
	s.Update(settingsKey("k"))
	doubleClick(i18nT("settings_general.hide_tips"))
	if s.activeCategory != CategoryGeneral || s.generalCursor != generalIndex(t, s, "settings_general.hide_tips") || s.cfg.HideTips {
		t.Fatalf("a double click on an option of the preview should open General with it selected and its value kept (category %d, entry %d, on %v)", s.activeCategory, s.generalCursor, s.cfg.HideTips)
	}
}

// TestSettingsNarrowScreenKeepsGeneralValues opens General on screens
// narrower than 80 columns, also in languages with long category names:
// the menu gives way, so every option's value is drawn whole and the
// screen keeps its size. At 80 columns the menu keeps the width it has on
// wider screens.
func TestSettingsNarrowScreenKeepsGeneralValues(t *testing.T) {
	testhome.Use(t, t.TempDir())
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	for _, lang := range []string{"en", "fr", "pt"} {
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		if settingsMenuWidth(80) != settingsMenuWidth(200) {
			t.Errorf("%s: the menu is %d wide at 80 columns, %d on a wide screen", lang, settingsMenuWidth(80), settingsMenuWidth(200))
		}
		for _, w := range []int{79, 64, 56, 48} {
			s := NewSettings(&config.Config{DateFormat: config.DateFormatUS})
			s.Update(tea.WindowSizeMsg{Width: w, Height: 32})
			s.openCategory(CategoryGeneral)
			view := s.View().Content
			assertExactSize(t, lang+" general", view, w, 32)
			lines := strings.Split(ansi.Strip(view), "\n")
			f := s.frame()
			_, iy, _, _ := f.content.Inner()
			for i, opt := range s.buildGeneralOptions() {
				value := ansi.Strip(generalValue(opt))
				if line := lines[iy+f.bodyTop+i-f.start]; !strings.Contains(line, value) {
					t.Errorf("%s at %d columns: %q is cut off in %q", lang, w, value, line)
				}
			}
		}
	}
}

// accountText returns the text of the account row of line that starts with
// label: what the content panel draws from there to its right border.
func accountText(line, label string) string {
	_, rest, ok := strings.Cut(line, label)
	if !ok {
		return ""
	}
	text := label + rest
	if end := strings.Index(text, "│"); end >= 0 {
		text = text[:end]
	}
	return strings.TrimRight(text, " ")
}

// TestSettingsAccountRowsNameTheirParts draws the Accounts page in English
// and German: each row is the account's name, then, muted and joined with
// " · ", the address its mail is fetched for, where the mail comes from
// (the provider, the server of a custom IMAP account, else the protocol,
// also for a custom IMAP account without a server)
// and, translated, what is set up for it. An account without a name is
// labelled with its address. On a narrow screen a row too long is cut with
// an ellipsis, never right after a separator, and the screen keeps its
// size.
func TestSettingsAccountRowsNameTheirParts(t *testing.T) {
	testhome.Use(t, t.TempDir())
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	cfg := &config.Config{Accounts: []config.Account{
		{ID: "maildir", Name: "Ada Lovelace", Email: "ada@matcha.email", ServiceProvider: config.ProviderCustom, Protocol: "maildir", MaildirPath: t.TempDir()},
		{ID: "gmail", Name: "Bob Builder", Email: "bob@gmail.com", FetchEmail: "bob@gmail.com", ServiceProvider: "gmail", SMIMECert: "cert.pem", SMIMEKey: "key.pem", PGPPublicKey: "public.asc", PGPPrivateKey: "private.asc", CatchAll: true},
		{ID: "custom", Name: "Carol", Email: "carol@login.example", FetchEmail: "carol@work.example", ServiceProvider: config.ProviderCustom, IMAPServer: "imap.work.example"},
		{ID: "jmap", Email: "dave@example.org", Protocol: "jmap"},
		{ID: "bare", Name: "Eve", Email: "eve@example.com", ServiceProvider: config.ProviderCustom},
	}}
	open := func(w, h int) *Settings {
		s := NewSettings(cfg)
		s.Update(tea.WindowSizeMsg{Width: w, Height: h})
		s.openCategory(CategoryAccounts)
		s.accountSignatures["gmail"] = true
		return s
	}
	type row struct{ label, details string }
	rowsOf := func() []row {
		tags := strings.Join([]string{
			i18nT("settings_accounts.smime"), i18nT("settings_accounts.pgp"),
			i18nT("settings_accounts.signature"), i18nT("settings_accounts.catch_all"),
		}, " · ")
		return []row{
			{"Ada Lovelace", " · ada@matcha.email · maildir"},
			{"Bob Builder", " · bob@gmail.com · gmail · " + tags},
			{"Carol", " · carol@work.example · custom · imap.work.example"},
			{"dave@example.org", " · jmap"},
			{"Eve", " · eve@example.com · imap"},
		}
	}

	for _, lang := range []string{"en", "de"} {
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		s := open(120, 36)
		lines := strings.Split(s.View().Content, "\n")
		for _, want := range rowsOf() {
			y := settingsRowOf(t, s, want.label+want.details)
			if text := accountText(ansi.Strip(lines[y]), want.label); strings.ContainsAny(text, "()[]") {
				t.Errorf("%s: the row of %s still has brackets: %q", lang, want.label, text)
			}
			if !strings.Contains(lines[y], lsStyles.muted.Render(want.details)) {
				t.Errorf("%s: the details of %s are not muted: %q", lang, want.label, lines[y])
			}
		}
	}

	for _, w := range []int{64, 50} {
		s := open(w, 16)
		view := s.View().Content
		assertExactSize(t, "accounts", view, w, 16)
		lines := strings.Split(ansi.Strip(view), "\n")
		for _, want := range rowsOf() {
			full := want.label + want.details
			text := accountText(lines[settingsRowOf(t, s, want.label)], want.label)
			if text == full {
				continue
			}
			kept, cut := strings.CutSuffix(text, hintEllipsis)
			if !cut || !strings.HasPrefix(full, kept) || strings.HasSuffix(kept, " ") || strings.HasSuffix(kept, "·") {
				t.Errorf("at %d columns the row of %s is %q: want %q cut with an ellipsis after a word", w, want.label, text, full)
			}
		}
	}
}

// TestSettingsGeneralKeyHelpWorks opens General: its panel ends with key
// help, like the other pages, naming keys that work there. A click on
// "enter/space: toggle/edit" presses enter, which flips the selected
// option; the arrows name no single key, so a click on them presses
// nothing.
func TestSettingsGeneralKeyHelpWorks(t *testing.T) {
	testhome.Use(t, t.TempDir())
	cfg := &config.Config{}
	s := NewSettings(cfg)
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.openCategory(CategoryGeneral)
	view := s.View().Content
	assertExactSize(t, "general", view, 80, 24)

	x, y := cellOf(t, view, "enter/space: toggle/edit")
	if !s.Hover(x, y) || s.PointerShape() != listScreenPointer {
		t.Fatal("the enter/space hint should light up under the pointer hand")
	}
	_, cmd := s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	key := hintKey(t, cmd)
	if key.String() != keyEnter {
		t.Fatalf("the hint pressed %q, want enter", key.String())
	}
	s.Update(key)
	if !cfg.DisableImages {
		t.Fatal("pressing enter should flip the selected option")
	}

	x, y = cellOf(t, s.View().Content, "↑/↓: navigate")
	if _, cmd := s.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}); cmd != nil {
		t.Fatal("a click on the arrows should press nothing")
	}
}

// TestSettingsLoadRemoteImagesSwitch finds the switch that loads remote
// images without asking right after Disable Image Display, off by default.
// Enter, space and a click on the switch each flip it, and each change is
// saved and reported (ConfigSavedMsg), so that the app hands it on to the
// emails opened next; a click on its label only selects it.
func TestSettingsLoadRemoteImagesSwitch(t *testing.T) {
	testhome.Use(t, t.TempDir())
	cfg := &config.Config{}
	s := NewSettings(cfg)
	s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.openCategory(CategoryGeneral)

	const key = "settings_general.auto_load_remote_images"
	idx := generalIndex(t, s, key)
	if images := generalIndex(t, s, "settings_general.disable_images"); idx != images+1 {
		t.Fatalf("the switch is option %d, want %d: right after Disable Image Display", idx, images+1)
	}
	if opt := s.buildGeneralOptions()[idx]; !opt.toggle || opt.on {
		t.Fatalf("the option should be a switch, off by default (switch %v, on %v)", opt.toggle, opt.on)
	}
	if label := i18nT(key); label != "Load Remote Images" {
		t.Fatalf("the switch is labelled %q", label)
	}
	saved := func(cmd tea.Cmd) bool {
		for _, msg := range collectMsgs(cmd) {
			if _, ok := msg.(ConfigSavedMsg); ok {
				return true
			}
		}
		return false
	}

	s.generalCursor = idx
	for _, step := range []struct {
		key  tea.KeyPressMsg
		want bool
	}{
		{tea.KeyPressMsg{Code: tea.KeyEnter}, true},
		{tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, false},
	} {
		_, cmd := s.Update(step.key)
		if ok := saved(cmd); cfg.AutoLoadRemoteImages != step.want || !ok {
			t.Fatalf("%s left the switch at %v (saved: %v), want %v", step.key, cfg.AutoLoadRemoteImages, ok, step.want)
		}
	}

	s.generalCursor = 0
	view := s.View().Content
	labelX, y := cellOf(t, view, i18nT(key))
	switchX := cellInRow(t, view, y, lsSwitchOff)
	s.Update(tea.MouseClickMsg{X: labelX, Y: y, Button: tea.MouseLeft})
	if cfg.AutoLoadRemoteImages || s.generalCursor != idx {
		t.Fatalf("a click on the label should only select the switch (on %v, cursor %d)", cfg.AutoLoadRemoteImages, s.generalCursor)
	}
	_, cmd := s.Update(tea.MouseClickMsg{X: switchX, Y: y, Button: tea.MouseLeft})
	if ok := saved(cmd); !cfg.AutoLoadRemoteImages || !ok {
		t.Fatalf("a click on the switch should turn it on and save it (on %v, saved %v)", cfg.AutoLoadRemoteImages, ok)
	}
	s.Update(tea.MouseClickMsg{X: switchX, Y: y, Button: tea.MouseLeft})
	if cfg.AutoLoadRemoteImages {
		t.Fatal("a second click on the switch should turn it off")
	}
}

// TestSettingsGeneralOptionsChangeTheirOwnSetting acts on each option of the
// General page by its place in the list, as its keys and a click on its
// switch do: each changes the setting its label names and no other, so the
// list and the code that acts on it stay in step when an option is added.
// Edit Signature opens the signature editor and changes nothing.
func TestSettingsGeneralOptionsChangeTheirOwnSetting(t *testing.T) {
	testhome.Use(t, t.TempDir())
	mouse := config.MouseEnabled
	t.Cleanup(func() {
		config.MouseEnabled = mouse
		_ = i18n.GetManager().SetLanguage("en")
	})
	settings := map[string]func(*config.Config) any{
		"settings_general.disable_images":                     func(c *config.Config) any { return c.DisableImages },
		"settings_general.auto_load_remote_images":            func(c *config.Config) any { return c.AutoLoadRemoteImages },
		"settings_general.hide_tips":                          func(c *config.Config) any { return c.HideTips },
		"settings_general.disable_notifications":              func(c *config.Config) any { return c.DisableNotifications },
		"settings_general.silent_notifications":               func(c *config.Config) any { return c.SilentNotifications },
		"settings_general.disable_daemon":                     func(c *config.Config) any { return c.DisableDaemon },
		"settings_general.enable_split_pane":                  func(c *config.Config) any { return c.EnableSplitPane },
		"settings_general.split_pane_orientation":             func(c *config.Config) any { return c.GetSplitPaneOrientation() },
		"settings_general.enable_threaded":                    func(c *config.Config) any { return c.EnableThreaded },
		"settings_general.enable_detailed_dates":              func(c *config.Config) any { return c.EnableDetailedDates },
		"settings_general.spellcheck":                         func(c *config.Config) any { return c.DisableSpellcheck },
		"settings_general.spell_suggestions":                  func(c *config.Config) any { return c.DisableSpellSuggestions },
		"settings_general.date_format":                        func(c *config.Config) any { return c.DateFormat },
		"settings_general.language":                           func(c *config.Config) any { return c.Language },
		"settings_general.mouse_support":                      func(*config.Config) any { return config.MouseEnabled != nil && *config.MouseEnabled },
		"settings_general.show_original_on_reply":             func(c *config.Config) any { return c.ShowOriginalOnReply },
		"settings_general.show_cc_bcc_by_default":             func(c *config.Config) any { return c.ShowCcBccByDefault },
		"settings_general.suggest_contacts_from_all_accounts": func(c *config.Config) any { return c.SuggestContactsFromAllAccounts },
		"settings_general.auto_fetch":                         func(c *config.Config) any { return c.AutoFetchMinutes },
	}
	read := func(cfg *config.Config) map[string]any {
		values := make(map[string]any, len(settings))
		for key, get := range settings {
			values[key] = get(cfg)
		}
		return values
	}

	for i, opt := range NewSettings(&config.Config{}).buildGeneralOptions() {
		config.MouseEnabled = nil
		_ = i18n.GetManager().SetLanguage("en")
		cfg := &config.Config{Language: "en"}
		s := NewSettings(cfg)
		before := read(cfg)
		press := "space"
		if opt.labelKey == "settings_general.signature" {
			press = keyEnter // space does not open the editor
		}
		_, cmd := s.handleGeneralOption(i, press)
		var changed []string
		for key, value := range read(cfg) {
			if value != before[key] {
				changed = append(changed, key)
			}
		}
		slices.Sort(changed)

		if opt.labelKey == "settings_general.signature" {
			msgs := collectMsgs(cmd)
			if len(changed) != 0 || len(msgs) != 1 {
				t.Errorf("option %d, %s, changed %v and sent %v; want the signature editor alone", i, opt.labelKey, changed, msgs)
			} else if _, ok := msgs[0].(GoToSignatureEditorMsg); !ok {
				t.Errorf("option %d, %s, sent %#v; want the signature editor", i, opt.labelKey, msgs[0])
			}
			continue
		}
		if len(changed) != 1 || changed[0] != opt.labelKey {
			t.Errorf("option %d, %s, changed %v", i, opt.labelKey, changed)
		}
	}
}

// TestSettingsAutoFetchCyclesThroughIntervals starts from the default and
// comes back to it by way of off; an interval set by hand goes to the next
// longer one.
func TestSettingsAutoFetchCyclesThroughIntervals(t *testing.T) {
	testhome.Use(t, t.TempDir())
	s := NewSettings(&config.Config{})
	option := generalIndex(t, s, "settings_general.auto_fetch")
	for _, want := range []string{"15 min", "30 min", onOff(false), "1 min", "5 min"} {
		s.handleGeneralOption(option, "space")
		if got := s.buildGeneralOptions()[option].value; got != want {
			t.Fatalf("the option shows %q, want %q", got, want)
		}
	}
	s.cfg.AutoFetchMinutes = 7
	s.handleGeneralOption(option, "space")
	if s.cfg.AutoFetchMinutes != 15 {
		t.Fatalf("7 minutes became %d, want 15", s.cfg.AutoFetchMinutes)
	}
}

// TestSettingsLoadRemoteImagesIsTranslatedInEveryLocale checks the label of
// the switch that loads remote images without asking.
func TestSettingsLoadRemoteImagesIsTranslatedInEveryLocale(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	type locale struct {
		Language string `json:"language"`
		Messages struct {
			SettingsGeneral map[string]string `json:"settings_general"`
		} `json:"messages"`
	}
	const english = "Load Remote Images"
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l locale
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		switch text := strings.TrimSpace(l.Messages.SettingsGeneral["auto_load_remote_images"]); {
		case text == "":
			t.Errorf("%s: settings_general.auto_load_remote_images is missing", l.Language)
		case l.Language == "en" && text != english:
			t.Errorf("en: settings_general.auto_load_remote_images is %q, want %q", text, english)
		case l.Language != "en" && text == english:
			t.Errorf("%s: settings_general.auto_load_remote_images is not translated", l.Language)
		}
	}
}

// The switches of the crypto form used to change the account at once, so
// cancel kept them, and the mail service never heard of saved changes.
func TestSettingsCryptoFormAppliesOnlyWhenSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		field int
		saved bool
	}{"save": {cryptoFieldSave, true}, "cancel": {cryptoFieldCancel, false}} {
		t.Run(name, func(t *testing.T) {
			testhome.Use(t, t.TempDir())
			s := newCryptoSettings(t, 100, 40)
			for _, field := range []int{cryptoFieldSMIMESign, cryptoFieldPGPSign} {
				s.cryptoSetFocus(field)
				s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			}
			if a := s.cfg.Accounts[0]; a.SMIMESignByDefault || a.PGPSignByDefault {
				t.Fatal("the switches changed the account before the form was saved")
			}
			s.cryptoSetFocus(tc.field)
			_, cmd := s.Update(settingsKey("enter"))
			if a := s.cfg.Accounts[0]; a.SMIMESignByDefault != tc.saved || a.PGPSignByDefault != tc.saved {
				t.Errorf("signing by default is %v and %v, want %v", a.SMIMESignByDefault, a.PGPSignByDefault, tc.saved)
			}
			reported := false
			if cmd != nil {
				_, reported = cmd().(ConfigSavedMsg)
			}
			if reported != tc.saved {
				t.Errorf("reported the change to the mail service: %v, want %v", reported, tc.saved)
			}
		})
	}
}
