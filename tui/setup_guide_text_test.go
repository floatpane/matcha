package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/i18n"
)

// setupTextKeys are the setup group's keys of the text the setup guide's
// steps and the tour's tooltips draw.
var setupTextKeys = []string{
	"welcome_text", "welcome_steps",
	"feature_accounts", "feature_threads", "feature_plugins", "feature_themes",
	"feature_encryption", "feature_spellcheck", "feature_search", "feature_contacts",
	"helper_text", "mailto_text", "mailto_mail_app", "mouse_text", "mouse_later", "done_text",
	"tour_welcome_text", "tour_unread_text", "tour_navigate_text", "tour_try_text",
	"tour_open_text", "tour_read_text", "tour_power_text",
}

// TestSetupGuideTextIsTranslatedInEveryLocale checks every locale words the
// setup guide's text in its own language, as it does the titles and hints
// drawn next to it, and keeps the place where the mouse step names the
// settings page.
func TestSetupGuideTextIsTranslatedInEveryLocale(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	type locale struct {
		Language string `json:"language"`
		Messages struct {
			Setup map[string]string `json:"setup"`
		} `json:"messages"`
	}
	var english map[string]string
	locales := make([]locale, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l locale
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if l.Language == "en" {
			english = l.Messages.Setup
		}
		locales = append(locales, l)
	}
	for _, l := range locales {
		for _, key := range setupTextKeys {
			switch text := l.Messages.Setup[key]; {
			case text == "":
				t.Errorf("%s: setup.%s is missing", l.Language, key)
			case l.Language != "en" && text == english[key]:
				t.Errorf("%s: setup.%s is not translated", l.Language, key)
			}
		}
		if later := l.Messages.Setup["mouse_later"]; !strings.Contains(later, "{path}") {
			t.Errorf("%s: setup.mouse_later = %q, want a {path} placeholder", l.Language, later)
		}
	}
}

// TestSetupGuideDrawsTranslatedText draws the text of every step, of the
// mailto step's note for Mail.app and of every tooltip of the tour in
// German: all of it is German, none of it left in English, the mouse step
// names the settings page as the settings screen does and the tour's
// sidebar names the inbox as its pane (and the real sidebar) do.
func TestSetupGuideDrawsTranslatedText(t *testing.T) {
	english := make(map[string]string, len(setupTextKeys))
	for _, key := range setupTextKeys {
		english[key] = overriddenT("setup." + key)
	}
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	if err := i18n.GetManager().SetLanguage("de"); err != nil {
		t.Fatal(err)
	}

	m := NewSetupGuide(true, false, nil, nil)
	m.mailtoStatus = setupStatusDone
	var rows []string
	draw := func(b setupText) {
		for _, row := range b.rows {
			rows = append(rows, strings.TrimSpace(ansi.Strip(row())))
		}
	}
	const wide = 1000 // no text wraps
	for step := setupStepWelcome; step <= setupStepDone; step++ {
		m.step = step
		draw(m.stepBody(wide))
	}
	for step := range tourSteps {
		m.showcaseTourStep = step
		draw(m.tourBody(wide))
	}
	drawn := strings.Join(rows, "\n")

	for _, key := range setupTextKeys {
		if strings.Contains(drawn, english[key]) {
			t.Errorf("setup.%s is drawn in English: %q", key, english[key])
		}
		if key != "mouse_later" && !strings.Contains(drawn, overriddenT("setup."+key)) {
			t.Errorf("setup.%s is not drawn: %q", key, overriddenT("setup."+key))
		}
	}
	page := overriddenT("settings.title") + " → " + overriddenT("settings.category_general")
	if want := tpl("setup.mouse_later", map[string]interface{}{"path": page}); !strings.Contains(drawn, want) {
		t.Errorf("the mouse step should say %q:\n%s", want, drawn)
	}
	if sidebar := ansi.Strip(m.viewTourSidebar(24, 10)); !strings.Contains(sidebar, overriddenT("inbox.title")) {
		t.Errorf("the tour's sidebar should name the inbox %q:\n%s", overriddenT("inbox.title"), sidebar)
	}
}
