package htmlsanitizer

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Marketing email often carries every block twice, a desktop and a mobile
// copy, and hides one of them with CSS: inline (display:none, or a zero
// max-height with hidden overflow) or through a class that a <style> block
// hides by default and a media query reveals (or the reverse, for
// "mobile-first" mail). The sanitizer drops all CSS, which would make both
// copies show, so hidden content is removed first, as a desktop-width
// browser would hide it.

// viewportWidth is the screen width, in CSS pixels, media queries are
// evaluated against: a terminal reading pane is desktop-sized.
const viewportWidth = 800

var (
	cssCommentRE      = regexp.MustCompile(`(?s)/\*.*?\*/`)
	displayNoneRE     = regexp.MustCompile(`(?i)(^|[;\s])display\s*:\s*none`)
	displayRE         = regexp.MustCompile(`(?i)(?:^|[;\s])display\s*:\s*([a-z-]+)\s*(!\s*important)?`)
	mediaWidthRE      = regexp.MustCompile(`(?i)\(\s*(min|max)-(?:device-)?width\s*:\s*([0-9.]+)\s*(px|em|rem)?\s*\)`)
	mediaFeatureRE    = regexp.MustCompile(`\([^)]*\)`)
	zeroMaxHeightRE   = regexp.MustCompile(`(?i)(^|[;\s])max-height\s*:\s*0(px|em|rem|%)?\s*(!important)?\s*(;|$)`)
	overflowHiddenRE  = regexp.MustCompile(`(?i)(^|[;\s])overflow\s*:\s*hidden`)
	simpleClassSelRE  = regexp.MustCompile(`^[a-zA-Z0-9]*((\.[\w-]+)+)$`)
	declarationBodyRE = regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
)

// StripHidden removes elements an email hides by default. It returns the
// input unchanged when it cannot parse it or finds nothing to remove.
func StripHidden(src []byte) []byte {
	lower := bytes.ToLower(src)
	if !bytes.Contains(lower, []byte("display")) && !bytes.Contains(lower, []byte("max-height")) &&
		!bytes.Contains(lower, []byte("width")) && !bytes.Contains(lower, []byte("height")) {
		return src
	}
	doc, err := html.Parse(bytes.NewReader(src))
	if err != nil {
		return src
	}
	rules := map[string]classDisplay{}
	order := 0
	collectClassDisplay(doc, rules, &order)

	changed := false
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode && isHidden(c, rules) {
				n.RemoveChild(c)
				changed = true
			} else {
				if c.Type == html.ElementNode && c.Data == "img" && styleSizeToAttrs(c) {
					changed = true
				}
				walk(c)
			}
			c = next
		}
	}
	walk(doc)
	if !changed {
		return src
	}
	var out bytes.Buffer
	if err := html.Render(&out, doc); err != nil {
		return src
	}
	return out.Bytes()
}

// isHidden reports whether n is hidden. rules maps a class selector key to
// the display rule that wins for it at viewportWidth; only an !important
// rule that shows the element overrides an inline display:none.
func isHidden(n *html.Node, rules map[string]classDisplay) bool {
	switch n.Data {
	case "html", "head", "body":
		return false
	}
	inlineHidden, classHidden, classShown := false, false, false
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "hidden":
			return true
		case "style":
			if displayNoneRE.MatchString(a.Val) {
				inlineHidden = true
			}
			if zeroMaxHeightRE.MatchString(a.Val) && overflowHiddenRE.MatchString(a.Val) {
				return true
			}
		case "class":
			classes := strings.Fields(a.Val)
			for sel, r := range rules {
				if hasAllClasses(classes, strings.Split(sel, ".")) {
					if r.hidden {
						classHidden = true
					} else if r.important {
						classShown = true
					}
				}
			}
		}
	}
	if classHidden {
		return true
	}
	return inlineHidden && !classShown
}

func hasAllClasses(have, want []string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			if h == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// classDisplay is the winning display declaration for a class selector.
type classDisplay struct {
	hidden    bool
	important bool
	order     int
}

// collectClassDisplay walks the <style> blocks and records, per simple
// class selector ("mobile", or "show.mobile" for .show.mobile), the display
// rule that wins at viewportWidth: !important beats normal, then later
// beats earlier.
func collectClassDisplay(n *html.Node, out map[string]classDisplay, order *int) {
	if n.Type == html.ElementNode && n.Data == "style" {
		var css strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				css.WriteString(c.Data)
			}
		}
		for _, m := range declarationBodyRE.FindAllStringSubmatch(applicableRules(css.String()), -1) {
			d := displayRE.FindStringSubmatch(m[2])
			if d == nil {
				continue
			}
			rule := classDisplay{
				hidden:    strings.EqualFold(d[1], "none"),
				important: d[2] != "",
			}
			for _, sel := range strings.Split(m[1], ",") {
				sm := simpleClassSelRE.FindStringSubmatch(strings.TrimSpace(sel))
				if sm == nil {
					continue
				}
				*order++
				rule.order = *order
				key := strings.TrimPrefix(sm[1], ".")
				if prev, ok := out[key]; ok && prev.important && !rule.important {
					continue
				}
				out[key] = rule
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectClassDisplay(c, out, order)
	}
}

// applicableRules returns css without comments and at-rules, except that
// the contents of @media blocks whose query matches a desktop screen of
// viewportWidth are kept in place.
func applicableRules(css string) string {
	css = cssCommentRE.ReplaceAllString(css, "")
	var b strings.Builder
	for i := 0; i < len(css); {
		if css[i] != '@' {
			b.WriteByte(css[i])
			i++
			continue
		}
		// The at-rule's prelude runs to ';' (no block) or '{'.
		j := i
		for j < len(css) && css[j] != '{' && css[j] != ';' {
			j++
		}
		if j >= len(css) || css[j] == ';' {
			i = j + 1
			continue
		}
		prelude := css[i:j]
		start := j + 1
		depth := 0
		for ; j < len(css); j++ {
			if css[j] == '{' {
				depth++
			} else if css[j] == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		end := min(j, len(css))
		if mediaMatches(prelude) {
			b.WriteString(applicableRules(css[start:end]))
		}
		i = end + 1
	}
	return b.String()
}

// mediaMatches evaluates an "@media ..." prelude for a screen viewportWidth
// pixels wide. Features other than min/max-width make a query not match.
func mediaMatches(prelude string) bool {
	p := strings.ToLower(strings.TrimSpace(prelude))
	if !strings.HasPrefix(p, "@media") {
		return false
	}
	for _, q := range strings.Split(strings.TrimPrefix(p, "@media"), ",") {
		if mediaQueryMatches(q) {
			return true
		}
	}
	return false
}

func mediaQueryMatches(q string) bool {
	q = strings.TrimSpace(q)
	if strings.HasPrefix(q, "not ") || strings.Contains(q, "print") || strings.Contains(q, "speech") {
		return false
	}
	widths := mediaWidthRE.FindAllStringSubmatch(q, -1)
	if len(mediaFeatureRE.FindAllString(q, -1)) != len(widths) {
		return false // some other feature (orientation, dark mode, ...)
	}
	for _, w := range widths {
		v, err := strconv.ParseFloat(w[2], 64)
		if err != nil {
			return false
		}
		if w[3] == "em" || w[3] == "rem" {
			v *= 16
		}
		if (w[1] == "min" && viewportWidth < v) || (w[1] == "max" && viewportWidth > v) {
			return false
		}
	}
	return true
}

var cssSizeRE = regexp.MustCompile(`(?i)(?:^|[;\s])(width|height)\s*:\s*([0-9]+)(?:\.[0-9]+)?\s*(px)?\s*(?:!\s*important)?\s*(?:;|$)`)

// styleSizeToAttrs copies an image's CSS pixel width and height onto its
// width and height attributes (where those are missing or not a plain
// number), since the sanitizer drops style but keeps them. Senders often
// ship icons far larger than they display them. Reports whether it changed
// anything.
func styleSizeToAttrs(n *html.Node) bool {
	var style string
	attrs := map[string]int{}
	for i, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "style":
			style = a.Val
		case "width", "height":
			attrs[strings.ToLower(a.Key)] = i
		}
	}
	if style == "" {
		return false
	}
	changed := false
	for _, m := range cssSizeRE.FindAllStringSubmatch(style, -1) {
		key := strings.ToLower(m[1])
		if m[2] == "0" {
			continue
		}
		if i, ok := attrs[key]; ok {
			if _, err := strconv.Atoi(strings.TrimSpace(n.Attr[i].Val)); err == nil {
				continue // the attribute already gives a size
			}
			n.Attr[i].Val = m[2]
		} else {
			n.Attr = append(n.Attr, html.Attribute{Key: key, Val: m[2]})
			attrs[key] = len(n.Attr) - 1
		}
		changed = true
	}
	return changed
}
