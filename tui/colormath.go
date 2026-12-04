package tui

import (
	"image/color"
	"math"

	"charm.land/lipgloss/v2"
)

// The poles derived colors move towards to stand out from the terminal
// background, and the backgrounds assumed while the real one is unknown.
var (
	black color.Color = color.RGBA{A: 0xff}
	white color.Color = color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
)

// blendSteps is the resolution of the blends: 101 stops give 1% steps.
const blendSteps = 101

// blend mixes from towards to by amount (0 = from, 1 = to) in CIELAB space.
// It goes through lipgloss.Blend1D, which converts ANSI 16/256 and hex
// colors alike, so themes using ANSI codes such as "42" blend correctly.
func blend(from, to color.Color, amount float64) color.Color {
	stops := lipgloss.Blend1D(blendSteps, from, to)
	if len(stops) == 0 {
		return from
	}
	amount = min(1, max(0, amount))
	return stops[int(math.Round(amount*(blendSteps-1)))]
}

// stepFrom returns the first color on the way from bg towards to whose
// lightness differs from bg's by at least step (in L*), or to when none
// does. A fixed perceptual step stands out equally on any background,
// unlike a fixed blend, which barely moves a background that is already
// close to the target.
func stepFrom(bg, to color.Color, step float64) color.Color {
	base := lightness(bg)
	for _, c := range lipgloss.Blend1D(blendSteps, bg, to) {
		if math.Abs(lightness(c)-base) >= step {
			return c
		}
	}
	return to
}

// readableOn returns c when it has at least the given contrast ratio
// against bg, else the first color on the way from c towards toward (black
// or white) that has, toward itself when none does. NoColor, the terminal's
// own text color, is returned as it is.
func readableOn(c, bg, toward color.Color, ratio float64) color.Color {
	if isNoColor(c) || contrast(c, bg) >= ratio {
		return c
	}
	for _, step := range lipgloss.Blend1D(blendSteps, c, toward) {
		if contrast(step, bg) >= ratio {
			return step
		}
	}
	return toward
}

// isNoColor reports whether c is unset or lipgloss.NoColor, both of which
// leave the terminal's default color in place.
func isNoColor(c color.Color) bool {
	if c == nil {
		return true
	}
	_, none := c.(lipgloss.NoColor)
	return none
}

// linearRGB returns the linear-light sRGB components of c, each 0..1. A nil
// color counts as black.
func linearRGB(c color.Color) (r, g, b float64) {
	if c == nil {
		return 0, 0, 0
	}
	cr, cg, cb, _ := c.RGBA()
	return linearChannel(cr), linearChannel(cg), linearChannel(cb)
}

// linearChannel undoes the sRGB transfer curve of a 16-bit channel.
func linearChannel(v uint32) float64 {
	s := float64(v) / 0xffff
	if s <= 0.04045 {
		return s / 12.92
	}
	return math.Pow((s+0.055)/1.055, 2.4)
}

// luminance is the relative luminance of c as WCAG defines it: 0 for black,
// 1 for white.
func luminance(c color.Color) float64 {
	r, g, b := linearRGB(c)
	return 0.2126*r + 0.7152*g + 0.0722*b
}

// contrast is the WCAG contrast ratio of two colors, from 1 (none) to 21
// (black on white). Body text wants 4.5, large or secondary marks 3.
func contrast(a, b color.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// isDarkColor reports whether light text reads better on c than dark text.
func isDarkColor(c color.Color) bool {
	return contrast(c, white) > contrast(c, black)
}

// lab converts c to CIE L*a*b* (D65 white): L* is the perceived lightness
// from 0 to 100, a* and b* the green-red and blue-yellow axes.
func lab(c color.Color) (l, a, b float64) {
	r, g, bl := linearRGB(c)
	x := (0.4124564*r + 0.3575761*g + 0.1804375*bl) / 0.95047
	y := 0.2126729*r + 0.7151522*g + 0.0721750*bl
	z := (0.0193339*r + 0.1191920*g + 0.9503041*bl) / 1.08883
	fx, fy, fz := labCurve(x), labCurve(y), labCurve(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

// labCurve is the CIELAB companding function.
func labCurve(t float64) float64 {
	const d = 6.0 / 29
	if t > d*d*d {
		return math.Cbrt(t)
	}
	return t/(3*d*d) + 4.0/29
}

// lightness is the CIE L* of c: 0 for black, 100 for white, with equal
// steps looking equally far apart.
func lightness(c color.Color) float64 {
	l, _, _ := lab(c)
	return l
}

// chroma is how colorful c is (CIE C*): 0 for grays.
func chroma(c color.Color) float64 {
	_, a, b := lab(c)
	return math.Hypot(a, b)
}

// labDistance is the CIE76 color difference of two colors; about 2.3 is
// just noticeable.
func labDistance(p, q color.Color) float64 {
	pl, pa, pb := lab(p)
	ql, qa, qb := lab(q)
	return math.Sqrt((pl-ql)*(pl-ql) + (pa-qa)*(pa-qa) + (pb-qb)*(pb-qb))
}
