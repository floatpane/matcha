package view

import (
	"slices"
	"testing"
)

func TestExtractLinks(t *testing.T) {
	const first = "https://example.org/a?x=1&y=two%20words#part"
	const second = "http://example.net/wiki/A_(B)"
	for _, tc := range []struct {
		name, mime, body string
		want             []Link
	}{
		{"nested HTML", "text/html; charset=utf-8", `<a href="https://example.org/a?x=1&amp;y=two%20words#part">Read <b>Tom &amp; Jerry</b><br>now</a>
			<a href="http://example.net/wiki/A_(B)"></a><a href="https://example.org/a?x=1&amp;y=two%20words#part">again</a>`,
			[]Link{{"Read Tom & Jerry now", first}, {second, second}}},
		{"plain punctuation", "text/plain", "(" + second + "), <" + first + "> and " + second + ".",
			[]Link{{second, second}, {first, first}}},
		{"empty", "text/plain", "", nil},
		{"unsafe HTML", "text/html", `<a href="javascript:alert(1)">click</a><a href="mailto:x@example.org">mail</a>
			<a href="/relative">local</a><img src="https://example.org/pixel"><a href="file:///etc">file</a>`, nil},
		{"malformed", "text/plain", "ftp://example.org https:///path http://:80 https://bad:port https://host:99999 https://host/%zz https://host/a\x1bb", nil},
		{"label controls", "text/html", "<a href=\"https://example.org\">a\x1b\u009cb</a>", []Link{{"ab", "https://example.org"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractLinks(tc.body, tc.mime); !slices.Equal(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}
