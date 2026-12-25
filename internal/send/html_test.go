package send

import (
	"bytes"
	"log"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/floatpane/matcha/tui"
	"github.com/zalando/go-keyring"
)

// Recipients read either the text or the HTML of an email, so both have to
// say what the user wrote.
func TestBodyToHTML(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"line breaks", "Regards,\nJohn\n+49 123", "<p>Regards,<br>\nJohn<br>\n+49 123</p>\n"},
		{"Markdown", "**Yes**, see <https://x.example>", "<p><strong>Yes</strong>, see <a href=\"https://x.example\">https://x.example</a></p>\n"},
		{"text in angle brackets", "List<String> for <your-name>, a<b and c>d, no <title>", "<p>List&lt;String&gt; for &lt;your-name&gt;, a&lt;b and c&gt;d, no &lt;title&gt;</p>\n"},
		{"lines in angle brackets", "<?xml version='1.0'?>\n<a-list>\n    <item>**1**</item>\n</a-list>\nBye", "<p>&lt;?xml version='1.0'?&gt;<br>\n&lt;a-list&gt;<br>\n&lt;item&gt;<strong>1</strong>&lt;/item&gt;<br>\n&lt;/a-list&gt;<br>\nBye</p>\n"},
		{"code", "`<name>`\n\n```\n<name>\n```", "<p><code>&lt;name&gt;</code></p>\n<pre><code>&lt;name&gt;\n</code></pre>\n"},
		{"HTML", "<b>John</b><br>\nH<sub>2</sub>O <IMG src=\"https://x.example/logo.png\"><!-- note -->", "<p><b>John</b><br>\nH<sub>2</sub>O <IMG src=\"https://x.example/logo.png\"><!-- note --></p>\n"},
		{"block of HTML", "<table>\n<tr><td>John</td></tr>\n</table>", "<table>\n<tr><td>John</td></tr>\n</table>\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BodyToHTML(tc.body, "")
			if err != nil || strings.TrimSpace(got) != strings.TrimSpace(tc.want) {
				t.Errorf("got  %q, %v\nwant %q", got, err, tc.want)
			}
		})
	}
}

// The original email is not the user's Markdown: whatever is in it is quoted
// as text.
func TestReplyQuotesTheOriginalAsText(t *testing.T) {
	const intro = "Jan 2, 2026 at 3:04 PM, Ann <ann@example.com> wrote:"
	for _, tc := range []struct{ name, mimeType, body, wantText, wantHTML string }{
		{
			"plain text", "text/plain", "1986. A *great* year\r\n    <b>a</b> & b\r\n> older",
			"> 1986. A *great* year\r\n>     <b>a</b> & b\r\n> > older",
			"1986. A *great* year<br>    &lt;b&gt;a&lt;/b&gt; &amp; b<br>&gt; older",
		},
		{
			"HTML", "text/html", "<style>p { color: red }</style>\n<p>Hi <b>Bob</b>,</p>\n\n<p>one<br>\ntwo</p>",
			"> Hi Bob,\r\n> \r\n> one\r\n> two",
			"Hi Bob,<br><br>one<br>two",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := buildQueued(t, tui.SendEmailMsg{
				Subject: "Re: plan",
				Body:    "**Yes**",
				QuotedText: QuoteOriginal(fetcher.Email{
					From: "Ann <ann@example.com>", Date: time.Date(2026, 1, 2, 15, 4, 0, 0, time.Local),
					Body: tc.body, BodyMIMEType: tc.mimeType,
				}),
			})
			parts := walkParts(t, textproto.MIMEHeader(m.Header), m.Body)
			if want := "**Yes**\r\n\r\nOn " + intro + "\r\n" + tc.wantText; parts["text/plain"] != want {
				t.Errorf("text part %q\nwant      %q", parts["text/plain"], want)
			}
			html := strings.ReplaceAll(parts["text/html"], "\r\n", "\n")
			want := "<p><strong>Yes</strong></p>\n<p>On Jan 2, 2026 at 3:04 PM, Ann &lt;ann@example.com&gt; wrote:</p>\n<blockquote style=\"white-space:pre-wrap\">" + tc.wantHTML + "</blockquote>\n"
			if html != want {
				t.Errorf("HTML part %q\nwant      %q", html, want)
			}
		})
	}
}

// An image that could not be read used to be left out without a word.
func TestSendEmailFailsOnUnreadableImage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for body, missing := range map[string]string{
		"See ![chart](missing.png)":                                       "missing.png",
		"See ![chart](~/my charts/missing.png)":                           "~/my charts/missing.png",
		"See ![logo](https://x.example/logo.png)":                         "",
		"Write `![](a.png)`, ``![](a.png)`` or\n```\n`x` ![](a.png)\n```": "",
	} {
		svc := &recordingService{}
		msg := SendEmailCmd(&Dependencies{
			Service: svc,
			Config:  &config.Config{Accounts: []config.Account{{ID: "a", Email: "a@example.com"}}},
		}, tui.SendEmailMsg{
			To: "b@example.com", Body: body, AccountID: "a",
			QuotedText: "\n\nOn Monday, Ann wrote:\n> ![](attachment:logo.png)",
		})()
		res, _ := msg.(tui.EmailResultMsg)
		switch {
		case missing == "" && !svc.queued:
			t.Errorf("%q was not sent: %#v", body, msg)
		case missing != "" && (svc.queued || res.Err == nil || !strings.HasSuffix(res.Err.Error(), "image "+missing)):
			t.Errorf("%q: queued %v, got %#v, want an error naming the image", body, svc.queued, msg)
		}
	}
}

func TestRunSendCLIFailsOnUnreadableImage(t *testing.T) {
	testhome.Use(t, t.TempDir())
	keyring.MockInit()
	if err := config.SaveConfig(&config.Config{Accounts: []config.Account{{
		ID: "a", Email: "a@example.com", ServiceProvider: "custom", SMTPServer: "127.0.0.1", SMTPPort: 1,
	}}}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	code := 0
	RunSendCLI([]string{"--to", "b@example.com", "--subject", "s", "--body", "![chart](missing.png)"}, func(c int) { code = c })
	if code != 1 || !strings.Contains(output.String(), "Error: could not read image missing.png") {
		t.Errorf("exit code %d, want 1 and the image in %q", code, output.String())
	}
}
