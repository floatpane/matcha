// Package htmltext turns an HTML message body into readable plain text.
package htmltext

import (
	"html"
	"strings"
)

var blockTags = map[string]bool{
	"p": true, "div": true, "tr": true, "li": true, "ul": true, "ol": true, "table": true,
	"blockquote": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
}

var skipTags = map[string]bool{"script": true, "style": true, "head": true, "title": true}

// HTMLToText extracts readable plain text from an HTML fragment or document
// without a full parser. Block elements end the current line and <br> starts
// a new one. The content of script, style, head and title is dropped.
func HTMLToText(s string) string {
	var b strings.Builder
	newline := func() {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
	}
	for pos := 0; pos < len(s); {
		start := strings.IndexByte(s[pos:], '<')
		if start < 0 {
			b.WriteString(s[pos:])
			break
		}
		b.WriteString(s[pos : pos+start])
		pos += start
		if strings.HasPrefix(s[pos:], "<!--") {
			if end := strings.Index(s[pos:], "-->"); end >= 0 {
				pos += end + 3
				continue
			}
			break
		}
		end := strings.IndexByte(s[pos:], '>')
		if end < 0 {
			break
		}
		tag := s[pos+1 : pos+end]
		pos += end + 1

		name := tag
		closing := strings.HasPrefix(name, "/")
		name = strings.TrimLeft(name, "/")
		if i := strings.IndexAny(name, " \t\n"); i >= 0 {
			name = name[:i]
		}
		name = strings.ToLower(name)

		switch {
		case name == "br" && !closing:
			b.WriteByte('\n')
		case skipTags[name]:
			if !closing {
				if skip := skipRawElement(s[pos:], name); skip >= 0 {
					pos += skip
				}
			}
		case blockTags[name]:
			newline()
		}
	}
	lines := strings.Split(b.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(html.UnescapeString(lines[i]))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// skipRawElement returns the length of the content up to and including the
// closing "</name>" tag, or -1 when there is none.
func skipRawElement(s, name string) int {
	i := strings.Index(strings.ToLower(s), "</"+name)
	if i < 0 {
		return -1
	}
	i += len(name) + 2
	if j := strings.IndexByte(s[i:], '>'); j >= 0 {
		i += j + 1
	}
	return i
}
