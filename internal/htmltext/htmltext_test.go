package htmltext

import "testing"

func TestHTMLToText(t *testing.T) {
	in := "<p>Hello<br>world</p><ul><li>one</li><li>two</li></ul><script>x()</script><style>s</style>"
	if got := HTMLToText(in); got != "Hello\nworld\none\ntwo" {
		t.Fatalf("got %q", got)
	}
}
