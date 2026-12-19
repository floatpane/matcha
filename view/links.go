package view

import (
	"bytes"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Link keeps the original destination separate from the email's display text.
type Link struct {
	Label string
	URL   string
}

func unsafeLinkRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}

// HTTPLinkHost returns the hostname of an eligible browser destination, or "".
func HTTPLinkHost(raw string) string {
	if !utf8.ValidString(raw) || hasTerminalControls(raw) || strings.ContainsAny(raw, `\<>"`) ||
		strings.ContainsFunc(raw, unicode.IsSpace) || strings.ContainsFunc(raw, unsafeLinkRune) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return ""
		}
	}
	// Parse leaves the query opaque, including invalid percent escapes.
	if _, err := url.QueryUnescape(u.RawQuery); err != nil {
		return ""
	}
	return u.Hostname()
}

var plainLink = regexp.MustCompile("(?i)\\bhttps?://[^\\s<>\"`]+")

func trimLink(raw string) string {
	raw = strings.TrimRight(raw, ".,;:!?'”’")
	for _, pair := range [][2]string{{"(", ")"}, {"[", "]"}, {"{", "}"}} {
		extra := strings.Count(raw, pair[1]) - strings.Count(raw, pair[0])
		for extra > 0 && strings.HasSuffix(raw, pair[1]) {
			raw = strings.TrimSuffix(raw, pair[1])
			extra--
		}
	}
	return raw
}

// ExtractLinks collects unique HTTP(S) links in body order without loading resources.
func ExtractLinks(body, mimeType string) []Link {
	var links []Link
	seen := make(map[string]bool)
	add := func(raw, label string) {
		if seen[raw] || HTTPLinkHost(raw) == "" {
			return
		}
		seen[raw] = true
		label = strings.Join(strings.Fields(stripTerminalControls(label)), " ")
		label = strings.Map(func(r rune) rune {
			if unsafeLinkRune(r) {
				return -1
			}
			return r
		}, label)
		if label == "" {
			label = raw
		}
		links = append(links, Link{Label: label, URL: raw})
	}

	mediaType, _, _ := strings.Cut(mimeType, ";")
	if !strings.EqualFold(strings.TrimSpace(mediaType), BodyMIMETypeHTML) {
		for _, raw := range plainLink.FindAllString(body, -1) {
			add(trimLink(raw), "")
		}
		return links
	}

	doc, err := html.Parse(bytes.NewReader(htmlSanitizer.SanitizeBytes([]byte(body))))
	if err != nil {
		return nil
	}
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		for _, attr := range node.Attr {
			if attr.Key == "href" {
				add(attr.Val, anchorText(node))
				break
			}
		}
	}
	return links
}

func anchorText(anchor *html.Node) string {
	var text strings.Builder
	for node := range anchor.Descendants() {
		if node.Type == html.TextNode {
			text.WriteString(node.Data)
		} else if node.Type == html.ElementNode && node.Data == "br" {
			text.WriteByte(' ')
		}
	}
	return text.String()
}
