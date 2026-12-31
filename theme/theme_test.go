package theme

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// TestOptionalColorsRoundTrip checks the optional border, selection_bg and
// hover_bg keys: set values survive a JSON round trip and become colors,
// while missing ones are left out of the JSON and stay nil (derived by the
// UI) rather than turning into lipgloss.NoColor.
func TestOptionalColorsRoundTrip(t *testing.T) {
	in := themeJSON{Name: "Custom", Accent: "42", Border: "#3a3a3a", SelectionBg: "236", HoverBg: "#2a2a2a"}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out themeJSON
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("round trip changed the theme JSON:\n got %+v\nwant %+v", out, in)
	}

	th := themeFromJSON(out)
	for name, got := range map[string][2]any{
		"border":       {th.Border, lipgloss.Color("#3a3a3a")},
		"selection_bg": {th.SelectionBg, lipgloss.Color("236")},
		"hover_bg":     {th.HoverBg, lipgloss.Color("#2a2a2a")},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}

	bare, err := json.Marshal(themeJSON{Name: "Bare", Accent: "42"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"border", "selection_bg", "hover_bg"} {
		if strings.Contains(string(bare), `"`+key+`"`) {
			t.Errorf("unset optional key %q was written: %s", key, bare)
		}
	}
}

// TestOptionalColorsDefaultToDerived makes sure themes without the optional
// keys (all existing custom themes) and themes with empty or unparsable
// values leave them nil, so the UI derives them.
func TestOptionalColorsDefaultToDerived(t *testing.T) {
	cases := map[string]string{
		"missing": `{"name": "Old", "accent": "42"}`,
		"empty":   `{"name": "Empty", "accent": "42", "border": "", "selection_bg": " ", "hover_bg": ""}`,
		"invalid": `{"name": "Typo", "accent": "42", "border": "#zz", "selection_bg": "grey", "hover_bg": "#12"}`,
	}
	for name, doc := range cases {
		var j themeJSON
		if err := json.Unmarshal([]byte(doc), &j); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		th := themeFromJSON(j)
		if th.Border != nil || th.SelectionBg != nil || th.HoverBg != nil {
			t.Errorf("%s: optional colors = %v, %v, %v, want nil (derived)", name, th.Border, th.SelectionBg, th.HoverBg)
		}
		if th.Accent != lipgloss.Color("42") {
			t.Errorf("%s: accent = %v, want 42", name, th.Accent)
		}
	}
}

// TestLoadCustomThemeReadsOptionalColors loads a theme file from the themes
// directory the way the theme picker does.
func TestLoadCustomThemeReadsOptionalColors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	dir := filepath.Join(home, ".config", "matcha", "themes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{"name": "Night", "accent": "#BD93F9", "selection_bg": "#44475A"}`
	if err := os.WriteFile(filepath.Join(dir, "night.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	themes := LoadCustomThemes()
	if len(themes) != 1 {
		t.Fatalf("loaded %d themes, want 1", len(themes))
	}
	if got := themes[0].SelectionBg; got != lipgloss.Color("#44475A") {
		t.Errorf("selection_bg = %v, want #44475A", got)
	}
	if themes[0].Border != nil || themes[0].HoverBg != nil {
		t.Errorf("unset optional colors should be nil, got %v and %v", themes[0].Border, themes[0].HoverBg)
	}
}

// TestBuiltinThemesLeaveOptionalColorsDerived pins that the built-in themes
// do not override the derived colors, so they follow the terminal background.
func TestBuiltinThemesLeaveOptionalColorsDerived(t *testing.T) {
	for _, th := range BuiltinThemes {
		if th.Border != nil || th.SelectionBg != nil || th.HoverBg != nil {
			t.Errorf("%s overrides a derived color", th.Name)
		}
	}
}

// TestSetThemeSelectsDracula checks that Dracula is a built-in preset that
// can be picked by name without a custom theme file, using the official
// Dracula palette (draculatheme.com).
func TestSetThemeSelectsDracula(t *testing.T) {
	home := t.TempDir() // no custom themes
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	saved := ActiveTheme
	t.Cleanup(func() { ActiveTheme = saved })

	if !SetTheme("dracula") {
		t.Fatal(`SetTheme("dracula") = false, want a built-in Dracula theme`)
	}
	if ActiveTheme.Name != "Dracula" {
		t.Fatalf("active theme = %q, want Dracula", ActiveTheme.Name)
	}
	for name, got := range map[string][2]any{
		"accent (purple)":       {ActiveTheme.Accent, lipgloss.Color("#BD93F9")},
		"secondary (comment)":   {ActiveTheme.Secondary, lipgloss.Color("#6272A4")},
		"danger (red)":          {ActiveTheme.Danger, lipgloss.Color("#FF5555")},
		"warning (orange)":      {ActiveTheme.Warning, lipgloss.Color("#FFB86C")},
		"link (cyan)":           {ActiveTheme.Link, lipgloss.Color("#8BE9FD")},
		"contrast (background)": {ActiveTheme.Contrast, lipgloss.Color("#282A36")},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}
}

// TestSetThemeSelectsGruvbox checks that Gruvbox is a built-in preset that
// can be picked by name without a custom theme file, using the official
// Gruvbox dark palette (github.com/morhetz/gruvbox).
func TestSetThemeSelectsGruvbox(t *testing.T) {
	home := t.TempDir() // no custom themes
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	saved := ActiveTheme
	t.Cleanup(func() { ActiveTheme = saved })

	if !SetTheme("gruvbox") {
		t.Fatal(`SetTheme("gruvbox") = false, want a built-in Gruvbox theme`)
	}
	if ActiveTheme.Name != "Gruvbox" {
		t.Fatalf("active theme = %q, want Gruvbox", ActiveTheme.Name)
	}
	for name, got := range map[string][2]any{
		"accent (bright yellow)": {ActiveTheme.Accent, lipgloss.Color("#FABD2F")},
		"secondary (gray)":       {ActiveTheme.Secondary, lipgloss.Color("#928374")},
		"danger (red)":           {ActiveTheme.Danger, lipgloss.Color("#FB4934")},
		"warning (orange)":       {ActiveTheme.Warning, lipgloss.Color("#FE8019")},
		"link (bright blue)":     {ActiveTheme.Link, lipgloss.Color("#83A598")},
		"contrast (background)":  {ActiveTheme.Contrast, lipgloss.Color("#282828")},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}
}
