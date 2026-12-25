package htmltext

import (
	"strings"
	"testing"
)

func TestHTMLToText(t *testing.T) {
	in := "<p>Hello<br>world</p><ul><li>one</li><li>two</li></ul><script>x()</script><style>s</style>"
	if got := HTMLToText(in); got != "Hello\nworld\none\ntwo" {
		t.Fatalf("got %q", got)
	}
}

// The text of an email goes into replies, forwards and exports, where people
// read it.
func TestHTMLToTextIsReadable(t *testing.T) {
	for _, tc := range []struct{ name, html, want string }{
		{"the layout of the source is not text", "<html>\r\n<body>\r\n\r\n    <table>\r\n      <tr>\r\n\r\n        <td>Hello\r\n          <b>there</b></td>\r\n      </tr>\r\n    </table>\r\n</body>\r\n</html>", "Hello there"},
		{"Outlook", "<p class=MsoNormal>Hello,<o:p></o:p></p>\n\n<p class=MsoNormal><o:p>&nbsp;</o:p></p>\n\n<p class=MsoNormal>a line that Word\nhas wrapped<o:p></o:p></p>", "Hello,\n\na line that Word has wrapped"},
		{"Gmail", `<div dir="ltr">Hello,<div><br></div><div>one</div><div>two</div></div>`, "Hello,\n\none\ntwo"},
		{"paragraphs", "<h1>Title</h1><p>one<br/>two</p><p>three</p>", "Title\n\none\ntwo\n\nthree"},
		{"cells", "<table><tr><th>Name</th><th>Price</th></tr><tr><td>Ink</td><td>5&nbsp;&euro;</td></tr></table>", "Name Price\nInk 5 €"},
		{"code", "<p>Try</p><pre>if x {\r\n    y()\r\n}\r\n</pre>and   <b>that</b>\nis all", "Try\nif x {\n    y()\n}\nand that is all"},
		{"who wrote what", "<div>Yes.</div><blockquote><div>Can we meet?</div><blockquote><pre>old\nolder</pre></blockquote>Bob</blockquote>Ann", "Yes.\n> Can we meet?\n> > old\n> > older\n> Bob\nAnn"},
		{"links", `See <a class="x" href="https://x.example/d?a=1&amp;b=2">the plan</a></a>, <a href='https://x.example/'>x.example</a> or <a href="mailto:ann@x.example">Ann</a>.<a href="https://x.example/logo"><img src="logo.png"></a>`, "See the plan <https://x.example/d?a=1&b=2>, x.example or Ann."},
		{"broken", "</blockquote></a><pre>one   <a href=https://x.example/d><br></a></pre><blockquote>two<", "one\n> two"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTMLToText(tc.html); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

// An email must not be able to use up the memory with the marks of its quotes.
func TestEndlessQuotesStayShort(t *testing.T) {
	const n = 1000
	in := strings.Repeat("<blockquote>", n) + strings.Repeat("x<br>", n)
	if got := len(HTMLToText(in)); got > 2*len(in) {
		t.Errorf("%d bytes of HTML became %d bytes of text", len(in), got)
	}
}
