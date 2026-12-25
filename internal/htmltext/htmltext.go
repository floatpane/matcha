// Package htmltext turns an HTML message body into readable plain text.
package htmltext

import (
	"bytes"
	"html"
	"regexp"
	"strings"
)

// blockTags are the tags whose content has lines of its own, with the number
// of newlines before it: two leave a blank line.
var blockTags = map[string]int{
	"p": 2, "h1": 2, "h2": 2, "h3": 2, "h4": 2, "h5": 2, "h6": 2,
	"div": 1, "tr": 1, "li": 1, "ul": 1, "ol": 1, "table": 1, "blockquote": 1, "pre": 1, "hr": 1,
	"address": 1, "article": 1, "aside": 1, "caption": 1, "center": 1, "dd": 1, "details": 1, "dl": 1, "dt": 1,
	"figcaption": 1, "figure": 1, "footer": 1, "form": 1, "header": 1, "main": 1, "nav": 1, "section": 1, "summary": 1,
}

var skipTags = map[string]bool{"script": true, "style": true, "head": true, "title": true}

var (
	spaces  = regexp.MustCompile(`[\s\x{a0}]+`)
	webLink = regexp.MustCompile(`(?i)\shref\s*=\s*["']?(https?://[^"'\s]+)`)
)

// HTMLToText extracts readable plain text from an HTML fragment or document
// without a full parser. Block elements end the current line and <br> starts
// a new one. Quotes are marked with "> ", and links are followed by their
// address. The content of script, style, head and title is dropped.
func HTMLToText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var t plainText
	for pos := 0; pos < len(s); {
		start := strings.IndexByte(s[pos:], '<')
		if start < 0 {
			t.write(s[pos:])
			break
		}
		t.write(s[pos : pos+start])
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
		if i := strings.IndexAny(name, " \t\n/"); i >= 0 {
			name = name[:i]
		}
		name = strings.ToLower(name)

		switch {
		case closing:
			t.end(name)
		case skipTags[name]:
			if skip := skipRawElement(s[pos:], name); skip >= 0 {
				pos += skip
			}
		default:
			t.begin(name, tag)
		}
	}
	return strings.TrimSpace(string(t.out))
}

// plainText is the text HTMLToText puts together.
type plainText struct {
	out    []byte
	pre    bool   // spaces and line breaks count
	quotes int    // how many quotes are open
	link   string // where the open link leads
	linkAt int    // where its text begins
}

// maxQuoteMarks keeps an email from blowing up its text with endless quotes.
const maxQuoteMarks = 10

func (t *plainText) write(s string) {
	s = html.UnescapeString(s)
	if !t.pre {
		s = spaces.ReplaceAllString(s, " ")
		if t.lineStart() || bytes.HasSuffix(t.out, []byte(" ")) {
			s = strings.TrimPrefix(s, " ")
		}
	}
	for line := range strings.Lines(s) {
		if t.lineStart() {
			t.out = append(t.out, strings.Repeat("> ", min(t.quotes, maxQuoteMarks))...)
		}
		t.out = append(t.out, line...)
	}
}

func (t *plainText) lineStart() bool {
	return len(t.out) == 0 || bytes.HasSuffix(t.out, []byte("\n"))
}

// endLine makes the text end in at least n newlines, two at most, unless it
// is empty.
func (t *plainText) endLine(n int) {
	t.out = bytes.TrimRight(t.out, " ")
	for len(t.out) > 0 && !bytes.HasSuffix(t.out, []byte("\n\n")[:n]) {
		t.out = append(t.out, '\n')
	}
}

func (t *plainText) begin(name, tag string) {
	if n := blockTags[name]; n > 0 {
		t.endLine(n)
	}
	switch name {
	case "br":
		if t.lineStart() {
			t.endLine(2)
		} else {
			t.endLine(1)
		}
	case "td", "th":
		t.write(" ")
	case "pre":
		t.pre = true
	case "blockquote":
		t.quotes++
	case "a":
		t.link, t.linkAt = "", len(t.out)
		if link := webLink.FindStringSubmatch(tag); link != nil {
			t.link = link[1]
		}
	}
}

func (t *plainText) end(name string) {
	if blockTags[name] > 0 {
		t.endLine(1)
	}
	switch name {
	case "pre":
		t.pre = false
	case "blockquote":
		t.quotes = max(t.quotes-1, 0)
	case "a":
		if t.link == "" {
			return
		}
		text := string(bytes.TrimSpace(t.out[min(t.linkAt, len(t.out)):]))
		_, address, _ := strings.Cut(t.link, "://")
		if text != "" && !strings.Contains(text, strings.TrimSuffix(address, "/")) {
			t.write(" <" + t.link + ">")
		}
		t.link = ""
	}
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
