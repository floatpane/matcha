package main

import (
	"testing"

	"github.com/floatpane/matcha/i18n"
)

func TestInitLanguageUsesTheLanguageOfTheSystem(t *testing.T) {
	t.Setenv("LANGUAGE", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	initLanguage()
	if got := i18n.GetManager().GetLanguage(); got != "de" {
		t.Errorf("the language before there is a config is %q, want de", got)
	}
}
