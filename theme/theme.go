package theme

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/floatpane/matcha/config"
)

// Theme defines the color palette for the application.
type Theme struct {
	Name       string      `json:"name"`
	Accent     color.Color `json:"-"`
	AccentDark color.Color `json:"-"`
	AccentText color.Color `json:"-"`
	Secondary  color.Color `json:"-"`
	SubtleText color.Color `json:"-"`
	MutedText  color.Color `json:"-"`
	DimText    color.Color `json:"-"`
	Danger     color.Color `json:"-"`
	Warning    color.Color `json:"-"`
	Tip        color.Color `json:"-"`
	Link       color.Color `json:"-"`
	Directory  color.Color `json:"-"`
	Contrast   color.Color `json:"-"`

	// Border, SelectionBg and HoverBg are optional overrides for the idle
	// panel border, the selected row background and the hovered row
	// background. Nil means the UI derives them from the other colors and
	// the terminal background, which suits most themes.
	Border      color.Color `json:"-"`
	SelectionBg color.Color `json:"-"`
	HoverBg     color.Color `json:"-"`
}

// themeJSON is the JSON-serializable form of Theme using string color values.
type themeJSON struct {
	Name       string `json:"name"`
	Accent     string `json:"accent"`
	AccentDark string `json:"accent_dark"`
	AccentText string `json:"accent_text"`
	Secondary  string `json:"secondary"`
	SubtleText string `json:"subtle_text"`
	MutedText  string `json:"muted_text"`
	DimText    string `json:"dim_text"`
	Danger     string `json:"danger"`
	Warning    string `json:"warning"`
	Tip        string `json:"tip"`
	Link       string `json:"link"`
	Directory  string `json:"directory"`
	Contrast   string `json:"contrast"`

	// Optional keys; empty (or missing) means derived by the UI.
	Border      string `json:"border,omitempty"`
	SelectionBg string `json:"selection_bg,omitempty"`
	HoverBg     string `json:"hover_bg,omitempty"`
}

// optionalColor parses an optional theme color. Unlike the required keys,
// an empty or unparsable value yields nil, so the UI derives the color
// instead of drawing with no color at all (an invisible selection).
func optionalColor(s string) color.Color {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	c := lipgloss.Color(s)
	if _, invalid := c.(lipgloss.NoColor); invalid {
		return nil
	}
	return c
}

func themeFromJSON(j themeJSON) Theme {
	return Theme{
		Name:       j.Name,
		Accent:     lipgloss.Color(j.Accent),
		AccentDark: lipgloss.Color(j.AccentDark),
		AccentText: lipgloss.Color(j.AccentText),
		Secondary:  lipgloss.Color(j.Secondary),
		SubtleText: lipgloss.Color(j.SubtleText),
		MutedText:  lipgloss.Color(j.MutedText),
		DimText:    lipgloss.Color(j.DimText),
		Danger:     lipgloss.Color(j.Danger),
		Warning:    lipgloss.Color(j.Warning),
		Tip:        lipgloss.Color(j.Tip),
		Link:       lipgloss.Color(j.Link),
		Directory:  lipgloss.Color(j.Directory),
		Contrast:   lipgloss.Color(j.Contrast),

		Border:      optionalColor(j.Border),
		SelectionBg: optionalColor(j.SelectionBg),
		HoverBg:     optionalColor(j.HoverBg),
	}
}

// Built-in themes

var Matcha = Theme{
	Name:       "Matcha",
	Accent:     lipgloss.Color("42"),
	AccentDark: lipgloss.Color("#25A065"),
	AccentText: lipgloss.Color("#FFFDF5"),
	Secondary:  lipgloss.Color("244"),
	SubtleText: lipgloss.Color("245"),
	MutedText:  lipgloss.Color("247"),
	DimText:    lipgloss.Color("250"),
	Danger:     lipgloss.Color("196"),
	Warning:    lipgloss.Color("208"),
	Tip:        lipgloss.Color("214"),
	Link:       lipgloss.Color("#9BC4FF"),
	Directory:  lipgloss.Color("34"),
	Contrast:   lipgloss.Color("#000000"),
}

var Rose = Theme{
	Name:       "Rose",
	Accent:     lipgloss.Color("#E8729B"),
	AccentDark: lipgloss.Color("#B5547A"),
	AccentText: lipgloss.Color("#FFFDF5"),
	Secondary:  lipgloss.Color("244"),
	SubtleText: lipgloss.Color("245"),
	MutedText:  lipgloss.Color("247"),
	DimText:    lipgloss.Color("250"),
	Danger:     lipgloss.Color("196"),
	Warning:    lipgloss.Color("208"),
	Tip:        lipgloss.Color("214"),
	Link:       lipgloss.Color("#9BC4FF"),
	Directory:  lipgloss.Color("#E8729B"),
	Contrast:   lipgloss.Color("#000000"),
}

var Lavender = Theme{
	Name:       "Lavender",
	Accent:     lipgloss.Color("#B4A7D6"),
	AccentDark: lipgloss.Color("#8E7CC3"),
	AccentText: lipgloss.Color("#FFFDF5"),
	Secondary:  lipgloss.Color("244"),
	SubtleText: lipgloss.Color("245"),
	MutedText:  lipgloss.Color("247"),
	DimText:    lipgloss.Color("250"),
	Danger:     lipgloss.Color("196"),
	Warning:    lipgloss.Color("208"),
	Tip:        lipgloss.Color("214"),
	Link:       lipgloss.Color("#9BC4FF"),
	Directory:  lipgloss.Color("#B4A7D6"),
	Contrast:   lipgloss.Color("#000000"),
}

var Ocean = Theme{
	Name:       "Ocean",
	Accent:     lipgloss.Color("#5B9BD5"),
	AccentDark: lipgloss.Color("#3A7BBF"),
	AccentText: lipgloss.Color("#FFFDF5"),
	Secondary:  lipgloss.Color("244"),
	SubtleText: lipgloss.Color("245"),
	MutedText:  lipgloss.Color("247"),
	DimText:    lipgloss.Color("250"),
	Danger:     lipgloss.Color("196"),
	Warning:    lipgloss.Color("208"),
	Tip:        lipgloss.Color("214"),
	Link:       lipgloss.Color("#9BC4FF"),
	Directory:  lipgloss.Color("#5B9BD5"),
	Contrast:   lipgloss.Color("#000000"),
}

var Peach = Theme{
	Name:       "Peach",
	Accent:     lipgloss.Color("#FAB387"),
	AccentDark: lipgloss.Color("#E0956E"),
	AccentText: lipgloss.Color("#1E1E2E"),
	Secondary:  lipgloss.Color("244"),
	SubtleText: lipgloss.Color("245"),
	MutedText:  lipgloss.Color("247"),
	DimText:    lipgloss.Color("250"),
	Danger:     lipgloss.Color("#F38BA8"),
	Warning:    lipgloss.Color("#F9E2AF"),
	Tip:        lipgloss.Color("#F9E2AF"),
	Link:       lipgloss.Color("#89B4FA"),
	Directory:  lipgloss.Color("#FAB387"),
	Contrast:   lipgloss.Color("#1E1E2E"),
}

var CatppuccinMocha = Theme{
	Name:       "Catppuccin Mocha",
	Accent:     lipgloss.Color("#89B4FA"),
	AccentDark: lipgloss.Color("#74C7EC"),
	AccentText: lipgloss.Color("#1E1E2E"),
	Secondary:  lipgloss.Color("#6C7086"),
	SubtleText: lipgloss.Color("#7F849C"),
	MutedText:  lipgloss.Color("#9399B2"),
	DimText:    lipgloss.Color("#BAC2DE"),
	Danger:     lipgloss.Color("#F38BA8"),
	Warning:    lipgloss.Color("#FAB387"),
	Tip:        lipgloss.Color("#F9E2AF"),
	Link:       lipgloss.Color("#89DCEB"),
	Directory:  lipgloss.Color("#89B4FA"),
	Contrast:   lipgloss.Color("#1E1E2E"),
}

var Dracula = Theme{
	Name:       "Dracula",
	Accent:     lipgloss.Color("#BD93F9"),
	AccentDark: lipgloss.Color("#6272A4"),
	AccentText: lipgloss.Color("#F8F8F2"),
	Secondary:  lipgloss.Color("#6272A4"),
	SubtleText: lipgloss.Color("#6272A4"),
	MutedText:  lipgloss.Color("#F8F8F2"),
	DimText:    lipgloss.Color("#F8F8F2"),
	Danger:     lipgloss.Color("#FF5555"),
	Warning:    lipgloss.Color("#FFB86C"),
	Tip:        lipgloss.Color("#F1FA8C"),
	Link:       lipgloss.Color("#8BE9FD"),
	Directory:  lipgloss.Color("#BD93F9"),
	Contrast:   lipgloss.Color("#282A36"),
}

var Gruvbox = Theme{
	Name:       "Gruvbox",
	Accent:     lipgloss.Color("#FABD2F"),
	AccentDark: lipgloss.Color("#AF3A03"),
	AccentText: lipgloss.Color("#FBF1C7"),
	Secondary:  lipgloss.Color("#928374"),
	SubtleText: lipgloss.Color("#928374"),
	MutedText:  lipgloss.Color("#A89984"),
	DimText:    lipgloss.Color("#D5C4A1"),
	Danger:     lipgloss.Color("#FB4934"),
	Warning:    lipgloss.Color("#FE8019"),
	Tip:        lipgloss.Color("#FABD2F"),
	Link:       lipgloss.Color("#83A598"),
	Directory:  lipgloss.Color("#FABD2F"),
	Contrast:   lipgloss.Color("#282828"),
}

var Native = Theme{
	Name:       "Native",
	Accent:     lipgloss.Color("42"),
	AccentDark: lipgloss.Color("#25A065"),
	AccentText: lipgloss.Color("#FFFDF5"),
	Secondary:  lipgloss.Color("244"),
	SubtleText: lipgloss.Color("245"),
	MutedText:  lipgloss.Color("247"),
	DimText:    lipgloss.Color("250"),
	Danger:     lipgloss.Color("196"),
	Warning:    lipgloss.Color("208"),
	Tip:        lipgloss.Color("214"),
	Link:       lipgloss.Color("#9BC4FF"),
	Directory:  lipgloss.Color("34"),
	Contrast:   lipgloss.Color("#000000"),
}

// BuiltinThemes lists all built-in themes in display order.
var BuiltinThemes = []Theme{
	Matcha,
	Native,
	Rose,
	Lavender,
	Ocean,
	Peach,
	CatppuccinMocha,
	Dracula,
	Gruvbox,
}

// ActiveTheme is the currently active theme used for styling.
var ActiveTheme = Matcha

// SetTheme sets the active theme by name. Returns true if found.
// It searches built-in themes first, then custom themes.
func SetTheme(name string) bool {
	if name == "" {
		ActiveTheme = Matcha
		return true
	}
	for _, t := range BuiltinThemes {
		if strings.EqualFold(t.Name, name) {
			ActiveTheme = t
			return true
		}
	}
	// Try custom themes
	custom := LoadCustomThemes()
	for _, t := range custom {
		if strings.EqualFold(t.Name, name) {
			ActiveTheme = t
			return true
		}
	}
	return false
}

// AllThemes returns all available themes (built-in + custom).
func AllThemes() []Theme {
	all := make([]Theme, len(BuiltinThemes)) //nolint:prealloc
	copy(all, BuiltinThemes)
	all = append(all, LoadCustomThemes()...)
	return all
}

// LoadCustomThemes loads custom themes from the config directory's
// themes/*.json (~/.config/matcha/themes by default).
func LoadCustomThemes() []Theme {
	cfgDir, err := config.GetConfigDir()
	if err != nil {
		return nil
	}
	themesDir := filepath.Join(cfgDir, "themes")
	entries, err := os.ReadDir(themesDir)
	if err != nil {
		return nil
	}

	var themes []Theme
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(themesDir, entry.Name()))
		if err != nil {
			continue
		}
		var j themeJSON
		if err := json.Unmarshal(data, &j); err != nil {
			continue
		}
		if j.Name == "" {
			j.Name = strings.TrimSuffix(entry.Name(), ".json")
		}
		themes = append(themes, themeFromJSON(j))
	}
	return themes
}
