package clib

import "testing"

func TestMarkdownToHTMLKeepsLineBreaks(t *testing.T) {
	if got, want := string(MarkdownToHTML([]byte("John\nACME\n\nBye"))), "<p>John<br>\nACME</p>\n<p>Bye</p>\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
