package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
	"github.com/floatpane/matcha/internal/testhome"
)

// signatureSettings opens the General page at w x h with the Signature
// option selected and signature saved.
func signatureSettings(t *testing.T, signature string, w, h int) *Settings {
	t.Helper()
	testhome.Use(t, t.TempDir())
	if err := config.SaveSignature(signature); err != nil {
		t.Fatal(err)
	}
	return openSignatureOption(t, &config.Config{}, w, h)
}

func openSignatureOption(t *testing.T, cfg *config.Config, w, h int) *Settings {
	t.Helper()
	s := NewSettings(cfg)
	s.Update(tea.WindowSizeMsg{Width: w, Height: h})
	s.openCategory(CategoryGeneral)
	s.generalCursor = generalIndex(t, s, "settings_general.signature")
	s.Update(nil)
	return s
}

// settingsText is the settings screen as plain text.
func settingsText(s *Settings) string {
	return ansi.Strip(s.View().Content)
}

func TestSettingsSignaturePreview(t *testing.T) {
	s := signatureSettings(t, "Best,\n**Ann** [Lee](https://example.com)", 100, 40)
	view := settingsText(s)
	title := settingsRowOf(t, s, i18nT("settings_general.signature_preview"))
	if best := settingsRowOf(t, s, "Best,"); best != title+1 {
		t.Errorf("the signature starts on row %d, want it below the title on row %d", best, title)
	}
	// As in an email: the line break stays and the Markdown is drawn.
	if name := settingsRowOf(t, s, "Ann Lee"); name != title+2 {
		t.Errorf("the name is on row %d, want %d", name, title+2)
	}
	if strings.Contains(view, "**") || strings.Contains(view, "[Lee]") {
		t.Errorf("the preview shows Markdown:\n%s", view)
	}

	// Another option has no preview, and hidden tips leave it alone.
	s.cfg.HideTips = true
	if !strings.Contains(settingsText(s), "Ann Lee") {
		t.Error("hiding the tips should not hide the preview")
	}
	s.Update(settingsKey("j"))
	if strings.Contains(settingsText(s), "Ann Lee") {
		t.Error("the preview should only show while the signature is selected")
	}
}

// The app builds a new Settings when the signature editor closes, so the
// preview shows what was just written.
func TestSettingsSignaturePreviewFollowsEditor(t *testing.T) {
	s := signatureSettings(t, "Old name", 100, 40)
	editor := NewSignatureEditor("")
	editor.textarea.SetValue("New name")
	_, cmd := editor.Update(settingsKey("esc"))
	if _, ok := cmd().(GoToSettingsMsg); !ok {
		t.Fatal("esc should save the signature and go back to Settings")
	}
	if view := settingsText(s); !strings.Contains(view, "Old name") {
		t.Fatalf("drawing should not read the signature again:\n%s", view)
	}

	back := NewSettings(s.cfg)
	back.RestoreState(s.GetState())
	back.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	if view := settingsText(back); !strings.Contains(view, "New name") || strings.Contains(view, "Old name") {
		t.Fatalf("the preview should show the new signature:\n%s", view)
	}
}

func TestSettingsSignaturePreviewWithoutText(t *testing.T) {
	for _, signature := range []string{"", " \n\t\n", "\x1b\x07"} {
		s := signatureSettings(t, signature, 100, 40)
		if view := settingsText(s); strings.Contains(view, i18nT("settings_general.signature_preview")) {
			t.Errorf("%q has nothing to preview:\n%s", signature, view)
		}
	}
	// Markdown takes this for a tag and draws nothing.
	s := signatureSettings(t, "<my name>", 100, 40)
	if view := settingsText(s); !strings.Contains(view, "<my name>") {
		t.Errorf("a signature that draws as nothing should show as typed:\n%s", view)
	}
}

func TestSettingsSignaturePreviewReadError(t *testing.T) {
	home := t.TempDir()
	testhome.Use(t, home)
	// A directory in the file's place cannot be read.
	if err := os.MkdirAll(filepath.Join(home, ".config", "matcha", "signature.txt"), 0o750); err != nil {
		t.Fatal(err)
	}
	s := openSignatureOption(t, &config.Config{}, 100, 40)
	want, _, _ := strings.Cut(i18nT("settings_general.signature_error"), "{")
	view := settingsText(s)
	if !strings.Contains(view, want) {
		t.Errorf("the error should be shown:\n%s", view)
	}
	if strings.Contains(view, "{error}") {
		t.Errorf("the error's text is missing:\n%s", view)
	}
}

// Whatever the signature holds and however small the screen, the screen
// keeps its size, the option stays visible and the tip is not pushed out.
func TestSettingsSignaturePreviewFits(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	signatures := map[string]string{
		"many lines":  strings.Repeat("A line\n", 50),
		"long line":   strings.Repeat("many words ", 40),
		"long word":   "https://example.com/" + strings.Repeat("x", 300),
		"wide":        strings.Repeat("署名😀", 60),
		"controls":    "a\tb\r\nc\rd\x1b[2J\x1b]0;title\x07\u009b31me",
		"table":       "| a | b |\n|---|---|\n| 1 | " + strings.Repeat("2", 90) + " |",
		"rule, quote": "___\n> " + strings.Repeat("quoted ", 20),
	}
	for name, signature := range signatures {
		for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 20}, {48, 16}, {30, 10}, {20, 5}} {
			for _, lang := range []string{"en", "uk"} {
				if err := i18n.GetManager().SetLanguage(lang); err != nil {
					t.Fatal(err)
				}
				w, h := size[0], size[1]
				s := signatureSettings(t, signature, w, h)
				content := s.View().Content
				assertExactSize(t, name+" "+lang, content, w, h)
				if strings.Contains(content, "\x1b[2J") || strings.Contains(content, "\x1b]0;") {
					t.Errorf("%s: a control sequence of the signature reached the screen", name)
				}
				f := s.frame()
				if s.generalCursor < f.start || s.generalCursor >= f.end {
					t.Errorf("%s at %dx%d: the option is off screen (rows %d-%d)", name, w, h, f.start, f.end)
				}
				if got := len(f.extra); got > 0 && !strings.Contains(ansi.Strip(strings.Join(f.extra, " ")), "Tip:") {
					t.Errorf("%s at %dx%d: the preview pushed the tip out", name, w, h)
				}
				if name == "many lines" && h >= 24 {
					if last := ansi.Strip(f.extra[len(f.extra)-1]); last != hintEllipsis {
						t.Errorf("%dx%d: the cut preview ends in %q", w, h, last)
					}
				}
			}
		}
	}
}

func TestCutPreview(t *testing.T) {
	rows := strings.Split(strings.Repeat("row\n", 11)+"row", "\n")
	for _, tc := range []struct{ rows, room, want int }{
		{5, 5, 5}, {5, 4, 4}, {5, 3, 0}, {3, 3, 3}, {12, 100, settingsPreviewRows}, {2, -1, 0}, {0, 0, 0},
	} {
		got := cutPreview(rows[:tc.rows], tc.room)
		if len(got) != tc.want {
			t.Errorf("%d rows in %d: got %d, want %d", tc.rows, tc.room, len(got), tc.want)
		}
		if cut := len(got) > 0 && ansi.Strip(got[len(got)-1]) == hintEllipsis; cut != (tc.want > 0 && tc.want < tc.rows) {
			t.Errorf("%d rows in %d: ends in an ellipsis: %v", tc.rows, tc.room, cut)
		}
	}
}

// An account previews its own signature; one that uses the global signature
// has none to preview, and neither has the row that adds an account.
func TestSettingsAccountSignaturePreview(t *testing.T) {
	testhome.Use(t, t.TempDir())
	if err := config.SaveSignature("Global text"); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveSignatureForAccount("file", "Work text"); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(&config.Config{Accounts: []config.Account{
		{ID: "file", Email: "a@example.com"},
		{ID: "inline", Email: "b@example.com", Signature: "Inline text"},
		{ID: "none", Email: "c@example.com"},
	}})
	s.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	s.openCategory(CategoryAccounts)
	for i, want := range []string{"Work text", "Inline text", "", ""} {
		view := settingsText(s)
		for _, text := range []string{"Work text", "Inline text", "Global text"} {
			if shown := strings.Contains(view, text); shown != (text == want) {
				t.Errorf("row %d: %q shown: %v", i, text, shown)
			}
		}
		s.Update(settingsKey("j"))
	}
}

// Selecting the option shows its preview, which can scroll the option away
// from the pointer. A double click still opens the editor.
func TestSettingsSignatureDoubleClick(t *testing.T) {
	s := signatureSettings(t, strings.Repeat("A line\n", 5), 80, 24)
	s.generalCursor = 0
	s.Update(nil)
	x, y := cellOf(t, s.View().Content, i18nT("settings_general.signature"))
	click := tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
	if _, cmd := s.Update(click); cmd != nil {
		t.Fatal("one click should only select the option")
	}
	if _, moved := cellOf(t, s.View().Content, i18nT("settings_general.signature")); moved == y {
		t.Fatal("the option did not move, so this tests nothing")
	}
	_, cmd := s.Update(click)
	if cmd == nil {
		t.Fatal("a double click should open the signature editor")
	}
	if _, ok := cmd().(GoToSignatureEditorMsg); !ok {
		t.Fatalf("a double click sent %T", cmd())
	}
}
