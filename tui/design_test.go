package tui

import (
	"image/color"
	"reflect"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/theme"
)

// useTerminalBackground sets the detected terminal background for one test
// and restores the previous state (and the styles built from it) afterwards.
func useTerminalBackground(t *testing.T, bg color.Color, dark bool) {
	t.Helper()
	prevBg, prevDark := terminalBg, terminalDark
	t.Cleanup(func() {
		SetTerminalBackground(prevBg, prevDark)
		RebuildStyles()
	})
	SetTerminalBackground(bg, dark)
}

// useColorProfile sets the terminal's color profile for one test and
// restores the previous one (and the styles built from it) afterwards.
func useColorProfile(t *testing.T, p colorprofile.Profile) {
	t.Helper()
	prev := terminalProfile
	t.Cleanup(func() {
		SetColorProfile(prev)
		RebuildStyles()
	})
	SetColorProfile(p)
}

// testBackgrounds are terminal backgrounds the tokens must work on: plain
// black and white, common dark and light color schemes (several slightly
// tinted, which limited palettes convert badly) and unknown ones.
var testBackgrounds = []struct {
	name string
	bg   color.Color
	dark bool
}{
	{"black", lipgloss.Color("#000000"), true},
	{"white", lipgloss.Color("#ffffff"), false},
	{"mocha", lipgloss.Color("#1e1e2e"), true},
	{"tokyo night", lipgloss.Color("#1a1b26"), true},
	{"gnome dark", lipgloss.Color("#171421"), true},
	{"solarized dark", lipgloss.Color("#002b36"), true},
	{"ubuntu", lipgloss.Color("#300a24"), true},
	{"gruvbox dark", lipgloss.Color("#282828"), true},
	{"solarized light", lipgloss.Color("#fdf6e3"), false},
	{"latte", lipgloss.Color("#eff1f5"), false},
	{"unknown dark", nil, true},
	{"unknown light", nil, false},
}

// nilTokens lists the token fields that are nil.
func nilTokens(tok uiTokens) []string {
	var missing []string
	v := reflect.ValueOf(tok)
	for i := range v.NumField() {
		if v.Field(i).IsNil() {
			missing = append(missing, v.Type().Field(i).Name)
		}
	}
	return missing
}

func rgb(c color.Color) [3]uint32 {
	r, g, b, _ := c.RGBA()
	return [3]uint32{r >> 8, g >> 8, b >> 8}
}

func TestTokensAreSetAtPackageInit(t *testing.T) {
	if missing := nilTokens(ui); len(missing) > 0 {
		t.Fatalf("tokens without RebuildStyles are nil: %v", missing)
	}
}

func TestTokensAreSetForEveryBuiltinTheme(t *testing.T) {
	for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI} {
		useColorProfile(t, profile)
		for _, bg := range testBackgrounds {
			useTerminalBackground(t, bg.bg, bg.dark)
			for _, th := range theme.BuiltinThemes {
				if missing := nilTokens(buildTokens(th)); len(missing) > 0 {
					t.Errorf("%s on %s (%v): nil tokens %v", th.Name, bg.name, profile, missing)
				}
			}
		}
	}
}

func TestTokensDifferBetweenDarkAndLightTerminals(t *testing.T) {
	cases := []struct {
		name        string
		dark, light color.Color
	}{
		{"unknown background", nil, nil},
		{"known background", lipgloss.Color("#101010"), lipgloss.Color("#fafafa")},
	}
	for _, c := range cases {
		useTerminalBackground(t, c.dark, true)
		dark := buildTokens(theme.Matcha)
		useTerminalBackground(t, c.light, false)
		light := buildTokens(theme.Matcha)
		if rgb(dark.Border) == rgb(light.Border) {
			t.Errorf("%s: border is %v on both dark and light terminals", c.name, rgb(dark.Border))
		}
		if rgb(dark.SelectionBg) == rgb(light.SelectionBg) {
			t.Errorf("%s: selection is %v on both dark and light terminals", c.name, rgb(dark.SelectionBg))
		}
		if rgb(dark.HoverBg) == rgb(light.HoverBg) {
			t.Errorf("%s: hover is %v on both dark and light terminals", c.name, rgb(dark.HoverBg))
		}
		if !isDark(dark.SelectionBg) || isDark(light.SelectionBg) {
			t.Errorf("%s: selection %v (dark) / %v (light) does not suit the background", c.name, rgb(dark.SelectionBg), rgb(light.SelectionBg))
		}
	}
}

// isDark reports whether a color is closer to black than to white.
func isDark(c color.Color) bool {
	v := rgb(c)
	return v[0]+v[1]+v[2] < 3*128
}

// TestTextTokensReadOnEveryBackground checks the text grays and the accent
// text against every background: muted text reads more clearly than faint
// text, faint text stays legible and accent text reads like body text. The
// themes' own grays are made for dark terminals and fail this on light ones.
func TestTextTokensReadOnEveryBackground(t *testing.T) {
	for _, bg := range testBackgrounds {
		useTerminalBackground(t, bg.bg, bg.dark)
		shown := background()
		for _, th := range theme.BuiltinThemes {
			tok := buildTokens(th)
			muted, faint := contrast(tok.FgMuted, shown), contrast(tok.FgFaint, shown)
			if muted <= faint {
				t.Errorf("%s on %s: muted text contrast %.2f is not above faint text %.2f", th.Name, bg.name, muted, faint)
			}
			if faint < faintTextContrast {
				t.Errorf("%s on %s: faint text contrast %.2f, want at least %.1f", th.Name, bg.name, faint, faintTextContrast)
			}
			if accent := contrast(tok.AccentStrong, shown); accent < accentTextContrast {
				t.Errorf("%s on %s: accent text contrast %.2f, want at least %.1f", th.Name, bg.name, accent, accentTextContrast)
			}
		}
	}
}

// TestAccentStrongKeepsAReadableAccent checks that the accent text is the
// accent itself wherever that reads, so dark terminals keep the brand color.
func TestAccentStrongKeepsAReadableAccent(t *testing.T) {
	useTerminalBackground(t, lipgloss.Color("#000000"), true)
	if tok := buildTokens(theme.Matcha); tok.AccentStrong != tok.Accent {
		t.Errorf("accent text on black = %v, want the accent %v", rgb(tok.AccentStrong), rgb(tok.Accent))
	}
	useTerminalBackground(t, lipgloss.Color("#ffffff"), false)
	if tok := buildTokens(theme.Matcha); lightness(tok.AccentStrong) >= lightness(tok.Accent) {
		t.Errorf("accent text on white = %v, want a darker shade of %v", rgb(tok.AccentStrong), rgb(tok.Accent))
	}
}

// TestHoverStandsOutOnEveryBackground checks that the hover background is a
// clear step (at least hoverStep in L*) away from the terminal background,
// towards the opposite pole: lighter on dark terminals, darker on light ones.
func TestHoverStandsOutOnEveryBackground(t *testing.T) {
	for _, bg := range testBackgrounds {
		useTerminalBackground(t, bg.bg, bg.dark)
		shown := background()
		for _, th := range theme.BuiltinThemes {
			hover := buildTokens(th).HoverBg
			step := lightness(hover) - lightness(shown)
			if !bg.dark {
				step = -step
			}
			if step < hoverStep {
				t.Errorf("%s on %s: hover %v is %.1f L* towards the pole from the background, want at least %.0f", th.Name, bg.name, rgb(hover), step, hoverStep)
			}
		}
	}
}

// TestSelectionStandsOutOnEveryBackground checks that the selection never
// matches the background (lipgloss.Lighten used to clip it to white on
// light terminals) and that text without a color of its own reads on the
// selection and hover backgrounds: either the token gives it a color with
// body-text contrast, or the terminal's own text color suits the painted
// background because it is on the same side as the terminal's.
func TestSelectionStandsOutOnEveryBackground(t *testing.T) {
	for _, bg := range testBackgrounds {
		useTerminalBackground(t, bg.bg, bg.dark)
		shown := background()
		for _, th := range theme.BuiltinThemes {
			tok := buildTokens(th)
			if d := labDistance(tok.SelectionBg, shown); d < paletteMinStep {
				t.Errorf("%s on %s: selection %v is only %.1f from the background %v", th.Name, bg.name, rgb(tok.SelectionBg), d, rgb(shown))
			}
			for _, pair := range [][2]color.Color{{tok.SelectionFg, tok.SelectionBg}, {tok.HoverFg, tok.HoverBg}} {
				fg, painted := pair[0], pair[1]
				switch {
				case isNoColor(fg) && (bg.bg == nil || isDarkColor(painted) != bg.dark):
					t.Errorf("%s on %s: background %v leaves the text to the terminal's color", th.Name, bg.name, rgb(painted))
				case !isNoColor(fg) && contrast(fg, painted) < 4.5:
					t.Errorf("%s on %s: text %v on %v has contrast %.2f, want 4.5", th.Name, bg.name, rgb(fg), rgb(painted), contrast(fg, painted))
				}
			}
		}
	}
}

// TestTextOnPaintedBackgrounds checks when painted backgrounds bring their
// own text color.
func TestTextOnPaintedBackgrounds(t *testing.T) {
	cases := []struct {
		name     string
		terminal color.Color
		dark     bool
		painted  color.Color
		want     color.Color
	}{
		{"dark selection on a known dark terminal", lipgloss.Color("#101010"), true, lipgloss.Color("#203020"), lipgloss.NoColor{}},
		{"light selection on a known light terminal", lipgloss.Color("#fafafa"), false, lipgloss.Color("#d0f0e0"), lipgloss.NoColor{}},
		{"light override on a dark terminal", lipgloss.Color("#101010"), true, lipgloss.Color("#f0f0f0"), darkText},
		{"dark override on a light terminal", lipgloss.Color("#fafafa"), false, lipgloss.Color("#123456"), lightText},
		{"dark guess on an unknown terminal", nil, true, lipgloss.Color("236"), lightText},
		{"light guess on an unknown terminal", nil, false, lipgloss.Color("254"), darkText},
		{"no background", lipgloss.Color("#101010"), true, lipgloss.NoColor{}, lipgloss.NoColor{}},
	}
	for _, c := range cases {
		useTerminalBackground(t, c.terminal, c.dark)
		if got := textOn(c.painted); got != c.want {
			t.Errorf("%s: text color %v, want %v", c.name, got, c.want)
		}
	}
}

// TestLimitedPaletteTokens checks the background tokens as a terminal with
// 256 or 16 colors shows them: every token differs from the background and
// from the others (the selection used to match the hover, and the hover the
// background), and the hover stays gray instead of turning into a saturated
// palette color (a navy hover on tinted dark backgrounds).
func TestLimitedPaletteTokens(t *testing.T) {
	for _, profile := range []colorprofile.Profile{colorprofile.ANSI256, colorprofile.ANSI} {
		useColorProfile(t, profile)
		for _, bg := range testBackgrounds {
			useTerminalBackground(t, bg.bg, bg.dark)
			shownBg := profile.Convert(background())
			for _, th := range theme.BuiltinThemes {
				tok := buildTokens(th)
				name := th.Name + " on " + bg.name + " (" + profile.String() + ")"
				shown := map[string]color.Color{
					"background": shownBg,
					"hover":      profile.Convert(tok.HoverBg),
					"border":     profile.Convert(tok.Border),
					"selection":  profile.Convert(tok.SelectionBg),
				}
				for a, ca := range shown {
					for b, cb := range shown {
						if a < b && ca == cb {
							t.Errorf("%s: %s and %s both show as %v", name, a, b, ca)
						}
					}
				}
				if c := chroma(shown["hover"]); c >= minTint {
					t.Errorf("%s: hover shows as the tinted %v (chroma %.1f), want a gray", name, rgb(shown["hover"]), c)
				}
				if profile != colorprofile.ANSI256 {
					continue
				}
				if i := ansi.Convert256(tok.HoverBg); i < rampFirst || i > rampLast {
					t.Errorf("%s: hover is palette color %d, want one of the gray ramp", name, i)
				}
				if ansi.Convert256(tok.HoverBg) == ansi.Convert256(background()) {
					t.Errorf("%s: hover and background are both palette color %d", name, ansi.Convert256(tok.HoverBg))
				}
				if ansi.Convert256(tok.SelectionBg) == ansi.Convert256(tok.HoverBg) {
					t.Errorf("%s: selection and hover are both palette color %d", name, ansi.Convert256(tok.HoverBg))
				}
			}
		}
	}
}

// TestTruecolorTokensAreNotQuantized checks that palette fitting only runs
// below truecolor.
func TestTruecolorTokensAreNotQuantized(t *testing.T) {
	useTerminalBackground(t, lipgloss.Color("#1e1e2e"), true)
	useColorProfile(t, colorprofile.TrueColor)
	tok := buildTokens(theme.Matcha)
	for name, c := range map[string]color.Color{"border": tok.Border, "selection": tok.SelectionBg, "hover": tok.HoverBg} {
		if _, indexed := c.(ansi.IndexedColor); indexed {
			t.Errorf("%s = palette color %v on a truecolor terminal", name, c)
		}
	}
}

func TestThemeOverridesWinOverDerivedTokens(t *testing.T) {
	th := theme.Matcha
	th.Border = lipgloss.Color("#123456")
	th.SelectionBg = lipgloss.Color("#654321")
	th.HoverBg = lipgloss.Color("17")
	for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
		useColorProfile(t, profile)
		for _, bg := range []color.Color{nil, lipgloss.Color("#ffffff")} {
			useTerminalBackground(t, bg, bg == nil)
			tok := buildTokens(th)
			if tok.Border != th.Border || tok.SelectionBg != th.SelectionBg || tok.HoverBg != th.HoverBg {
				t.Errorf("background %v (%v): tokens %v/%v/%v ignore the theme overrides", bg, profile, tok.Border, tok.SelectionBg, tok.HoverBg)
			}
		}
	}
}

func TestKnownBackgroundIsBlended(t *testing.T) {
	bg := lipgloss.Color("#000000")
	useTerminalBackground(t, bg, true)
	tok := buildTokens(theme.Matcha)
	for name, c := range map[string]color.Color{"border": tok.Border, "selection": tok.SelectionBg, "hover": tok.HoverBg} {
		if v := rgb(c); v == rgb(bg) || v == rgb(lipgloss.Color("238")) || v == rgb(lipgloss.Color("236")) {
			t.Errorf("%s = %v: not blended with the known background", name, v)
		}
	}
}

// TestColorMathWorksWithANSIColors guards the derivations for themes that
// use ANSI codes (Matcha's accent is "42"): lipgloss must convert them to
// their palette RGB instead of treating them as black.
func TestColorMathWorksWithANSIColors(t *testing.T) {
	accent := lipgloss.Color("42") // #00d787
	if got := rgb(accent); got != [3]uint32{0x00, 0xd7, 0x87} {
		t.Fatalf("ANSI 42 converts to %v, want 00d787", got)
	}

	dark := rgb(lipgloss.Darken(accent, selectionDarken))
	if dark == [3]uint32{} || dark[1] <= dark[0] || dark[1] <= dark[2] {
		t.Errorf("darkened ANSI accent = %v, want a dark green", dark)
	}
	pale := rgb(blend(white, accent, selectionBlend))
	if pale == rgb(white) || pale[0] < 0x80 || pale[1] < 0xe0 || pale[1] <= pale[0] {
		t.Errorf("white blended towards the ANSI accent = %v, want a pale green tint", pale)
	}

	mixed := rgb(blend(lipgloss.Color("0"), accent, selectionBlend)) // basic black
	if mixed == [3]uint32{} || mixed[1] <= mixed[0] || mixed[1] <= mixed[2] {
		t.Errorf("blend(black, ANSI 42) = %v, want a dark green", mixed)
	}
	if mixed[1] >= 0xd7 {
		t.Errorf("blend(black, ANSI 42, %.2f) = %v, should stay much darker than the accent", selectionBlend, mixed)
	}
}

func TestBlendEndpoints(t *testing.T) {
	from, to := lipgloss.Color("#000000"), lipgloss.Color("#ffffff")
	if got := rgb(blend(from, to, 0)); got != rgb(from) {
		t.Errorf("blend at 0 = %v, want the start color", got)
	}
	if got := rgb(blend(from, to, 1)); got != rgb(to) {
		t.Errorf("blend at 1 = %v, want the end color", got)
	}
	if got := rgb(blend(from, to, 7)); got != rgb(to) {
		t.Errorf("blend past 1 = %v, want it clamped to the end color", got)
	}
	if got := blend(nil, to, 0.5); got != to {
		t.Errorf("blend with a nil start = %v, want the other color", got)
	}
}

// TestContrastMatchesWCAG checks the contrast ratio against known WCAG
// values, since the text tokens are chosen by it.
func TestContrastMatchesWCAG(t *testing.T) {
	if got := contrast(black, white); got < 20.99 || got > 21.01 {
		t.Errorf("black on white = %.3f, want 21", got)
	}
	if got := contrast(lipgloss.Color("#777777"), white); got < 4.47 || got > 4.49 {
		t.Errorf("#777777 on white = %.3f, want 4.48", got)
	}
	if got := contrast(lipgloss.Color("#123456"), lipgloss.Color("#123456")); got != 1 {
		t.Errorf("a color on itself = %.3f, want 1", got)
	}
}

// TestStepFromMovesByTheStep checks that the hover step is the same
// perceived distance on any background.
func TestStepFromMovesByTheStep(t *testing.T) {
	for _, bg := range []color.Color{black, lipgloss.Color("#1e1e2e"), lipgloss.Color("#f0f0f0"), white} {
		to := white
		if !isDarkColor(bg) {
			to = black
		}
		got := stepFrom(bg, to, hoverStep)
		if d := lightness(got) - lightness(bg); d*d < hoverStep*hoverStep || d*d > (hoverStep+2)*(hoverStep+2) {
			t.Errorf("stepFrom(%v) = %v, %.1f L* away, want about %.0f", rgb(bg), rgb(got), d, hoverStep)
		}
	}
}

// TestReadableOnReachesTheRatio checks that readableOn only moves a color
// that does not read, and just far enough.
func TestReadableOnReachesTheRatio(t *testing.T) {
	accent := lipgloss.Color("#a6e3a1") // a pale green, unreadable on white
	got := readableOn(accent, white, black, accentTextContrast)
	if c := contrast(got, white); c < accentTextContrast {
		t.Fatalf("readableOn = %v with contrast %.2f, want at least %.1f", rgb(got), c, accentTextContrast)
	}
	if got := readableOn(accent, black, white, accentTextContrast); got != accent {
		t.Errorf("an accent that already reads was changed to %v", rgb(got))
	}
	if got := readableOn(lipgloss.NoColor{}, white, black, accentTextContrast); got != (lipgloss.NoColor{}) {
		t.Errorf("NoColor was changed to %v", got)
	}
}

func TestRebuildStylesRebuildsTokens(t *testing.T) {
	useTerminalBackground(t, nil, true)
	RebuildStyles()
	darkSelection := rgb(ui.SelectionBg)
	useTerminalBackground(t, lipgloss.Color("#ffffff"), false)
	RebuildStyles()
	if rgb(ui.SelectionBg) == darkSelection {
		t.Fatal("RebuildStyles kept the tokens of the previous terminal background")
	}
}
