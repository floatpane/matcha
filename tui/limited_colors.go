package tui

import (
	"image/color"
	"math"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// Ranges of the 256-color palette: after the 16 basic colors come a
// 6×6×6 color cube and a 24-step gray ramp.
const (
	cubeFirst = 16
	cubeLast  = 231
	rampFirst = 232
	rampLast  = 255
)

// paletteMinStep is how much lighter or darker (in L*) than the terminal
// background a palette color picked for a background token must be, so it
// stays visible.
const paletteMinStep = 6

// minTint is the chroma (C*) below which a color counts as gray.
const minTint = 5

// limitedPalette reports whether the terminal shows some colors but not
// 24-bit ones, so the renderer converts every color to its palette.
func limitedPalette() bool {
	return terminalProfile > colorprofile.ASCII && terminalProfile < colorprofile.TrueColor
}

// fitPalette picks palette colors for the derived background tokens on a
// terminal with a limited palette, whose background is bg. Left to the
// renderer, the conversion favors hue: slightly tinted dark grays turn into
// saturated cube colors (a navy hover on many dark backgrounds) and
// different tokens can land on the same entry. Instead HoverBg and Border
// take the ramp gray nearest in lightness and SelectionBg the nearest
// tinted cube color, each shown differently from the background and from
// the others.
func fitPalette(bg, border, selection, hover color.Color) (fitBorder, fitSelection, fitHover color.Color) {
	used := make([]color.Color, 0, 3)
	used = append(used, terminalProfile.Convert(bg))
	fitHover = pickEntry(rampFirst, rampLast, hover, bg, used, lightnessGap(hover))
	used = append(used, terminalProfile.Convert(fitHover))
	fitBorder = pickEntry(rampFirst, rampLast, border, bg, used, lightnessGap(border))
	used = append(used, terminalProfile.Convert(fitBorder))
	fitSelection = pickEntry(cubeFirst, cubeLast, selection, bg, used, tintGap(selection))
	return fitBorder, fitSelection, fitHover
}

// lightnessGap measures how far a shown color is from want in lightness.
func lightnessGap(want color.Color) func(color.Color) float64 {
	l := lightness(want)
	return func(c color.Color) float64 { return math.Abs(lightness(c) - l) }
}

// tintGap measures how far a shown color is from want, ruling out grays
// when want is tinted, so the selection keeps the accent's hue.
func tintGap(want color.Color) func(color.Color) float64 {
	tinted := chroma(want) >= minTint
	return func(c color.Color) float64 {
		if tinted && chroma(c) < minTint {
			return math.Inf(1)
		}
		return labDistance(c, want)
	}
}

// pickEntry returns the palette entry in [first, last] whose shown color is
// nearest to want by gap, among those the terminal shows differently from
// every color in used (already converted to its palette) and at least
// paletteMinStep lighter or darker than bg. It returns want itself when no
// entry qualifies, leaving the conversion to the renderer.
func pickEntry(first, last int, want, bg color.Color, used []color.Color, gap func(color.Color) float64) color.Color {
	bgLightness := lightness(bg)
	var best color.Color
	bestGap := math.Inf(1)
	for i := first; i <= last; i++ {
		entry := ansi.IndexedColor(i)
		shown := terminalProfile.Convert(entry)
		if math.Abs(lightness(shown)-bgLightness) < paletteMinStep || containsColor(used, shown) {
			continue
		}
		if d := gap(shown); d < bestGap {
			best, bestGap = entry, d
		}
	}
	if best == nil {
		return want
	}
	return best
}

// containsColor reports whether c is one of colors.
func containsColor(colors []color.Color, c color.Color) bool {
	for _, other := range colors {
		if other == c {
			return true
		}
	}
	return false
}
