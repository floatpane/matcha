package i18n_test

import (
	"os"
	"strings"
	"testing"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
	_ "github.com/floatpane/matcha/i18n/languages"
)

func TestDetectLanguage(t *testing.T) {
	for _, tc := range []struct {
		config, language, lcAll, lcMessages, lang, want string
	}{
		{lang: "de_DE.UTF-8", want: "de"},
		{lang: "de_DE.UTF-8", lcMessages: "fr_FR", want: "fr"},
		{lang: "de_DE.UTF-8", lcMessages: "fr_FR", lcAll: "pl_PL", want: "pl"},
		{config: "uk", lang: "de_DE.UTF-8", want: "uk"},
		{language: "sv:pt_BR:de", lang: "sv_SE.UTF-8", want: "pt"},
		{lang: "sv_SE.UTF-8", want: "en"},
		{language: "de", lcAll: "C.UTF-8", lang: "de_DE.UTF-8", want: "en"},
		{lang: "POSIX", want: "en"},
		{want: "en"},
	} {
		t.Setenv("LANGUAGE", tc.language)
		t.Setenv("LC_ALL", tc.lcAll)
		t.Setenv("LC_MESSAGES", tc.lcMessages)
		t.Setenv("LANG", tc.lang)
		if got := i18n.DetectLanguage(&config.Config{Language: tc.config}); got != tc.want {
			t.Errorf("%+v: detected %q", tc, got)
		}
	}
}

// messages returns the messages of every language.
func messages(t *testing.T) map[string]i18n.MessageMap {
	t.Helper()
	all := map[string]i18n.MessageMap{}
	for _, locale := range i18n.AvailableLanguages() {
		data, err := os.ReadFile("locales/" + locale.Code + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if all[locale.Code], err = i18n.ParseJSON(data); err != nil {
			t.Fatal(err)
		}
	}
	return all
}

// In Russian the form for 1 is also that for 21, so "1 minute ago" must not
// have the number written out.
func TestPluralFormsForSeveralNumbersNameTheNumber(t *testing.T) {
	all := messages(t)
	for _, locale := range i18n.AvailableLanguages() {
		numbers := map[i18n.PluralForm]int{}
		for n := range 1000 {
			numbers[locale.PluralFunc(n)]++
		}
		for id, english := range all["en"] {
			if english.One == "" {
				continue // not a plural
			}
			for form, count := range numbers {
				if text := all[locale.Code][id].GetText(form); count > 1 && !strings.Contains(text, "{count}") {
					t.Errorf("%s: %s says %q for %d numbers", locale.Code, id, text, count)
				}
			}
		}
	}
}
