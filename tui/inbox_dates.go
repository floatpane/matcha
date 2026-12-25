package tui

import (
	"strings"
	"time"
	"unicode"
)

// datePart is what an element of a Go time layout writes, as far as the
// compact dates of narrow rows tell the elements apart.
type datePart int

const (
	// datePartOther is what compact dates leave out: the weekday, the time
	// of day and the zone.
	datePartOther datePart = iota
	datePartYear
	datePartMonth
	datePartDay
)

// layoutElements are the elements of Go time layouts (see the time
// package) and what each writes, every one before the shorter ones it
// starts with ("2006" before "2", "15" before "1"). Zones and fractional
// seconds are read as text, which goes with the time of day it follows.
var layoutElements = []struct {
	text string
	part datePart
}{
	{"January", datePartMonth}, {"Monday", datePartOther}, {"2006", datePartYear},
	{"Jan", datePartMonth}, {"Mon", datePartOther}, {"MST", datePartOther},
	{"002", datePartOther}, {"__2", datePartOther},
	{"01", datePartMonth}, {"02", datePartDay}, {"03", datePartOther},
	{"04", datePartOther}, {"05", datePartOther}, {"06", datePartYear},
	{"15", datePartOther}, {"_2", datePartDay}, {"PM", datePartOther}, {"pm", datePartOther},
	{"1", datePartMonth}, {"2", datePartDay}, {"3", datePartOther},
	{"4", datePartOther}, {"5", datePartOther},
}

// layoutElementAt reports the layout element s starts with and its length
// in bytes; a length of 0 when s starts with text.
func layoutElementAt(s string) (datePart, int) {
	for _, e := range layoutElements {
		if strings.HasPrefix(s, e.text) {
			return e.part, len(e.text)
		}
	}
	return datePartOther, 0
}

// compactDateLayout cuts layout, a Go time layout, down to the day and the
// month, and the year when withYear is set, in the layout's own order and
// separators: "02/01/2006 15:04" becomes "02/01", or "02/01/2006" with the
// year. Narrow rows date older emails with it, so a date keeps the look the
// user chose but leaves the subject room. A kept element keeps the text up
// to the next element, the last one only the letters glued to it (the 日
// of "01月02日"), so no separator dangles. A layout without both a day and
// a month comes back whole, as does the empty one, whose default is short.
func compactDateLayout(layout string, withYear bool) string {
	var b strings.Builder
	var day, month, keep bool
	// end is where the last kept element ends in b.
	end := 0
	for i := 0; i < len(layout); {
		part, n := layoutElementAt(layout[i:])
		if n == 0 {
			if keep {
				b.WriteByte(layout[i])
			}
			i++
			continue
		}
		day = day || part == datePartDay
		month = month || part == datePartMonth
		keep = part == datePartDay || part == datePartMonth || (withYear && part == datePartYear)
		if keep {
			b.WriteString(layout[i : i+n])
			end = b.Len()
		}
		i += n
	}
	if !day || !month {
		return layout
	}
	out := b.String()
	tail := out[end:]
	return out[:end] + tail[:len(tail)-len(strings.TrimLeftFunc(tail, unicode.IsLetter))]
}

// isFixedWidth reports whether layout writes all dates of a year equally wide,
// as those in the settings do. It compares a date that is short in every
// element of a layout with two that are long, one with the longest month name
// and one with a long month number.
func isFixedWidth(layout string) bool {
	short := time.Date(2026, time.May, 1, 1, 1, 1, 0, time.UTC) // a Friday
	zone := time.FixedZone("", 49500)
	for _, long := range []time.Time{
		time.Date(2026, time.September, 16, 23, 10, 10, 123456789, zone), // a Wednesday
		time.Date(2026, time.December, 16, 23, 10, 10, 123456789, zone),
	} {
		if len(long.Format(layout)) != len(short.Format(layout)) {
			return false
		}
	}
	return true
}
