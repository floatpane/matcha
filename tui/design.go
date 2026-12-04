package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/floatpane/matcha/theme"
)

// uiTokens are the semantic colors every screen draws with. Views use them
// instead of raw theme colors so the whole UI shares one look, and so the
// derived colors (text grays, selection, hover, borders) can follow the
// terminal's own background color and palette instead of assuming a dark
// truecolor terminal.
type uiTokens struct {
	// Accent is the brand color, reserved for focus, selection markers,
	// unread dots, links and primary actions. Draw marks (bars, dots,
	// borders, thumbs) with it; text takes AccentStrong.
	Accent color.Color
	// AccentStrong is the accent for text: the accent itself where it reads
	// on the terminal background, else moved towards black (light
	// terminals) or white (dark ones) until it does.
	AccentStrong color.Color
	// Fg is primary text: the terminal's default foreground.
	Fg color.Color
	// FgMuted is secondary text, such as read mail and labels. It always
	// reads more clearly than FgFaint.
	FgMuted color.Color
	// FgFaint is tertiary text: separators, hints, dates of read mail.
	FgFaint color.Color
	// Border draws idle panel borders and scrollbar tracks.
	Border color.Color
	// BorderFocus draws the border of the focused panel.
	BorderFocus color.Color
	// SelectionBg is the background of the selected (cursor) row.
	SelectionBg color.Color
	// SelectionFg is the color of text without a color of its own on
	// SelectionBg: NoColor (the terminal's) when that suits the background,
	// an explicit color otherwise (see textOn).
	SelectionFg color.Color
	// HoverBg is the background of the row or button under the pointer.
	HoverBg color.Color
	// HoverFg is to HoverBg what SelectionFg is to SelectionBg.
	HoverFg color.Color
	// Danger colors destructive actions and errors.
	Danger color.Color
	// Warning colors warnings.
	Warning color.Color
	// Success colors confirmations.
	Success color.Color
	// Contrast is text drawn on a solid Accent background.
	Contrast color.Color
}

// The terminal as last reported by the program: its background color
// (until it answers, or when it never does, the background is unknown and
// assumed dark, which is what most terminals use) and its color profile
// (assumed truecolor until Bubble Tea reports it at startup).
var (
	terminalBg      color.Color
	terminalDark    = true
	terminalProfile = colorprofile.TrueColor
)

// ui holds the active design tokens. It is built at package init, so code
// that never calls RebuildStyles (tests, standalone screens) still draws with
// real colors, and rebuilt by RebuildStyles.
//
// The tokens change while the program runs: the terminal reports its
// background and color profile after the first screen is built, and the
// user can switch themes. Build styles from them when rendering; a style
// stored when a view is constructed keeps the old colors.
var ui = buildTokens(theme.ActiveTheme)

// SetTerminalBackground records the terminal's background color and whether
// it is dark, as reported in reply to tea.RequestBackgroundColor. Derived
// tokens blend with the real background once it is known; a nil color means
// unknown, which selects the fallbacks for the given darkness. Call
// RebuildStyles afterwards to apply it.
func SetTerminalBackground(c color.Color, dark bool) {
	terminalBg = c
	terminalDark = dark
}

// SetColorProfile records how many colors the terminal shows, as reported
// by tea.ColorProfileMsg. Below truecolor the derived backgrounds are picked
// from the terminal's palette (see fitPalette). Call RebuildStyles
// afterwards to apply it.
func SetColorProfile(p colorprofile.Profile) {
	terminalProfile = p
}

// How the derived colors move away from the terminal background.
const (
	borderBlend    = 0.45 // towards theme.Secondary
	selectionBlend = 0.25 // towards theme.Accent
	hoverStep      = 8.0  // L* towards the opposite pole (white on dark terminals)
	mutedBlend     = 0.62 // derived FgMuted, towards the opposite pole
	faintBlend     = 0.45 // derived FgFaint, towards the opposite pole
)

// Minimum contrast ratios against the background.
const (
	accentTextContrast = 4.5 // AccentStrong, like body text
	mutedTextContrast  = 4.5 // derived FgMuted
	faintTextContrast  = 3.0 // FgFaint: hints and separators, still legible
)

// selectionDarken makes the fallback selection on a dark terminal whose
// background is unknown: a deep shade of the accent.
const selectionDarken = 0.68

// Explicit text colors for painted backgrounds on which the terminal's own
// text color may not read (see textOn).
var (
	lightText color.Color = lipgloss.Color("#e4e4e4")
	darkText  color.Color = lipgloss.Color("#1c1c1c")
)

// background returns the terminal background, or the one assumed while it
// is unknown: black on a dark terminal, white on a light one.
func background() color.Color {
	switch {
	case terminalBg != nil:
		return terminalBg
	case terminalDark:
		return black
	default:
		return white
	}
}

// pole is the color derived text and hover colors move towards to stand
// out from the background: white on a dark terminal, black on a light one.
func pole() color.Color {
	if terminalDark {
		return white
	}
	return black
}

// buildTokens derives the design tokens from a theme and the terminal
// recorded by SetTerminalBackground and SetColorProfile.
func buildTokens(t theme.Theme) uiTokens {
	bg, toward := background(), pole()
	muted, faint := textColors(t, bg, toward)
	border, selection, hover := backgroundTokens(t, bg)
	return uiTokens{
		Accent:       t.Accent,
		AccentStrong: readableOn(t.Accent, bg, toward, accentTextContrast),
		Fg:           lipgloss.NoColor{},
		FgMuted:      muted,
		FgFaint:      faint,
		Border:       border,
		BorderFocus:  t.Accent,
		SelectionBg:  selection,
		SelectionFg:  textOn(selection),
		HoverBg:      hover,
		HoverFg:      textOn(hover),
		Danger:       t.Danger,
		Warning:      t.Warning,
		Success:      t.Accent,
		Contrast:     t.Contrast,
	}
}

// textColors returns FgMuted and FgFaint: the theme's MutedText and
// Secondary where they read in that order on bg (muted text clearer than
// faint text, faint text at least faintTextContrast), as the built-in
// themes do on dark terminals. Themes are made for dark terminals; on light
// ones those grays are too pale and the wrong way round (the muted gray
// lighter than the faint one), so both are then derived from the
// background instead, moving towards the pole toward.
func textColors(t theme.Theme, bg, toward color.Color) (muted, faint color.Color) {
	mutedContrast, faintContrast := contrast(t.MutedText, bg), contrast(t.Secondary, bg)
	if mutedContrast > faintContrast && faintContrast >= faintTextContrast {
		return t.MutedText, t.Secondary
	}
	muted = readableOn(blend(bg, toward, mutedBlend), bg, toward, mutedTextContrast)
	faint = readableOn(blend(bg, toward, faintBlend), bg, toward, faintTextContrast)
	return muted, faint
}

// backgroundTokens returns Border, SelectionBg and HoverBg. The theme's
// overrides win; otherwise they are derived from the known background, or
// fall back to fixed shades while it is unknown, and are then fitted to the
// terminal's palette when it is limited.
func backgroundTokens(t theme.Theme, bg color.Color) (border, selection, hover color.Color) {
	border, selection, hover = derivedBackgrounds(t, bg)
	if limitedPalette() {
		border, selection, hover = fitPalette(bg, border, selection, hover)
	}
	return orDerived(t.Border, border), orDerived(t.SelectionBg, selection), orDerived(t.HoverBg, hover)
}

// derivedBackgrounds derives Border, SelectionBg and HoverBg from the
// terminal background. While it is unknown, the fallbacks are fixed shades
// that suit most dark (or light) backgrounds, and the selection is a deep
// shade of the accent on dark terminals and a pale tint (white blended
// towards the accent) on light ones.
func derivedBackgrounds(t theme.Theme, bg color.Color) (border, selection, hover color.Color) {
	switch {
	case terminalBg != nil:
		return blend(bg, t.Secondary, borderBlend), blend(bg, t.Accent, selectionBlend), stepFrom(bg, pole(), hoverStep)
	case terminalDark:
		return lipgloss.Color("238"), lipgloss.Darken(t.Accent, selectionDarken), lipgloss.Color("236")
	default:
		return lipgloss.Color("250"), blend(white, t.Accent, selectionBlend), lipgloss.Color("254")
	}
}

// orDerived returns a theme's override when it sets one, else the derived
// color.
func orDerived(override, derived color.Color) color.Color {
	if override != nil {
		return override
	}
	return derived
}

// textOn returns the color for text without a color of its own drawn on
// the painted background bg. Once the terminal background is known and bg
// is as dark (or as light) as it, the terminal's text color was chosen to
// read on such a background, so NoColor keeps it. Otherwise (while the
// background is only assumed, or for a theme override from the other side)
// the text gets an explicit color: light on a dark bg, dark on a light one.
func textOn(bg color.Color) color.Color {
	if isNoColor(bg) || (terminalBg != nil && isDarkColor(bg) == terminalDark) {
		return lipgloss.NoColor{}
	}
	if isDarkColor(bg) {
		return lightText
	}
	return darkText
}
