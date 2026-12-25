package send

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/floatpane/matcha/clib"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/htmltext"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// QuoteOriginal returns the original email the way it is quoted below a reply.
func QuoteOriginal(email fetcher.Email) string {
	body := email.Body
	if email.BodyMIMEType == "text/html" {
		body = htmltext.HTMLToText(body)
	}
	return fmt.Sprintf("\n\nOn %s, %s wrote:\n> %s", email.Date.Local().Format("Jan 2, 2006 at 3:04 PM"), email.From, strings.ReplaceAll(body, "\n", "\n> "))
}

var (
	// imageOrCode matches the images in Markdown, and code to pass over it.
	imageOrCode  = regexp.MustCompile("(?s)```.*?```|`+[^`]*`+|!\\[[^\\]]*\\]\\(([^)]*)\\)")
	visibleImage = regexp.MustCompile(`(?i)^(https?|cid|data):`)
	doubleBreak  = regexp.MustCompile(`(?i)(<br ?/?>) *<br>\n`)
	tagStart     = regexp.MustCompile(`^</?([A-Za-z][A-Za-z0-9-]*)([^>]*)`)
)

// BodyToHTML converts the text of an email to HTML once its images are
// extracted. The user writes in Markdown; the quoted text at the end of body
// is somebody else's and shown as it is. An image that is still a path could
// not be read, and the email must not go out without it.
func BodyToHTML(body, quotedText string) (string, error) {
	own := strings.TrimSuffix(body, quotedText)
	for _, image := range imageOrCode.FindAllStringSubmatch(own, -1) {
		if path := image[1]; path != "" && !visibleImage.MatchString(path) {
			return "", fmt.Errorf("could not read image %s", path)
		}
	}
	ownHTML := clib.MarkdownToHTML([]byte(escapeBrackets(own)))
	// The end of a line that ends in <br> is not another line break.
	ownHTML = doubleBreak.ReplaceAll(ownHTML, []byte("$1\n"))
	return string(ownHTML) + quoteToHTML(body[len(own):]), nil
}

func quoteToHTML(quotedText string) string {
	if quotedText == "" {
		return ""
	}
	toHTML := func(s string) string { return strings.ReplaceAll(html.EscapeString(s), "\n", "<br>") }
	intro, quote, _ := strings.Cut(strings.TrimLeft(strings.ReplaceAll(quotedText, "\r\n", "\n"), "\n"), "\n> ")
	return "<p>" + toHTML(intro) + "</p>\n<blockquote style=\"white-space:pre-wrap\">" + toHTML(strings.ReplaceAll(quote, "\n> ", "\n")) + "</blockquote>\n"
}

// escapeBrackets puts a backslash before what Markdown takes for a tag but is
// not HTML, so that it is shown.
func escapeBrackets(md string) string {
	for {
		var brackets []int
		doc := goldmark.DefaultParser().Parse(text.NewReader([]byte(md)))
		_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
			var tag *text.Segments
			switch node := node.(type) {
			case *ast.RawHTML:
				tag = node.Segments
			case *ast.HTMLBlock:
				tag = node.Lines()
			}
			if tag != nil && entering {
				start := tag.At(0).Start
				start += strings.IndexByte(md[start:], '<')
				if !isHTML(md[start:]) {
					brackets = append(brackets, start)
				}
			}
			return ast.WalkContinue, nil
		})
		if len(brackets) == 0 {
			return md
		}
		// The rest of an escaped block of HTML is text now and can hold more.
		for _, i := range slices.Backward(brackets) {
			md = md[:i] + `\` + md[i:]
		}
	}
}

// htmlTags are the HTML elements that make sense in an email.
var htmlTags = strings.Fields(`a abbr address article aside b big blockquote body br caption center cite code
	col colgroup dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 head header hr
	html i img ins kbd li link main mark meta nav ol p pre q s samp section small span strike strong style sub
	summary sup table tbody td tfoot th thead time title tr tt u ul var wbr`)

// isHTML reports whether s starts with a tag that is meant as HTML. Markdown
// takes anything in angle brackets for a tag, so that List<String>,
// <your-name> and "a<b and c>d" would vanish. A tag counts if HTML has it and
// it has attributes, ends somewhere or never has to.
func isHTML(s string) bool {
	tag := tagStart.FindStringSubmatch(s)
	if tag == nil {
		return strings.HasPrefix(s, "<!") // a comment or a declaration
	}
	name, attributes := tag[1], tag[2]
	return slices.Contains(htmlTags, strings.ToLower(name)) &&
		(strings.Contains(attributes, "=") || strings.Contains(s, "</"+name+">") ||
			slices.Contains([]string{"br", "hr", "li", "p", "wbr"}, strings.ToLower(name)))
}
