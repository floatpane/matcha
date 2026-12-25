package sender

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/floatpane/matcha/clib"
	"github.com/floatpane/matcha/config"
)

type failingReader struct{}

func (failingReader) Read(p []byte) (int, error) {
	return 0, errors.New("simulated crypto/rand failure")
}

type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) {
	return 0, errors.New("simulated write failure")
}

func TestWriteQuotedPrintablePropagatesFlushError(t *testing.T) {
	err := writeQuotedPrintable(failingWriter{}, "hello")
	if err == nil {
		t.Fatal("expected quoted-printable write error, got nil")
	}
	if !strings.Contains(err.Error(), "quoted-printable encoding failed") {
		t.Fatalf("expected quoted-printable context, got %v", err)
	}
}

// TestSMIMEOuterBoundary_RandFailure ensures that a crypto/rand failure surfaces
// as an error rather than silently producing a predictable, time-based
// boundary that an attacker could collide with (issue #1127).
func TestSMIMEOuterBoundary_RandFailure(t *testing.T) {
	orig := randReader
	t.Cleanup(func() { randReader = orig })
	randReader = failingReader{}

	got, err := smimeOuterBoundary()
	if err == nil {
		t.Fatalf("expected error when crypto/rand fails, got boundary %q", got)
	}
	if got != "" {
		t.Errorf("expected empty boundary on error, got %q", got)
	}
}

// TestSMIMEOuterBoundary_Success ensures the happy path returns a non-empty,
// random-looking boundary with the expected prefix.
func TestSMIMEOuterBoundary_Success(t *testing.T) {
	b1, err := smimeOuterBoundary()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(b1, "signed-") {
		t.Errorf("boundary should start with 'signed-', got %q", b1)
	}
	// 12 random bytes => 24 hex chars; total length 7 + 24 = 31.
	if len(b1) != len("signed-")+24 {
		t.Errorf("unexpected boundary length: got %d (%q)", len(b1), b1)
	}
	b2, err := smimeOuterBoundary()
	if err != nil {
		t.Fatalf("unexpected error on second call: %v", err)
	}
	if b1 == b2 {
		t.Errorf("two consecutive boundaries should differ, both got %q", b1)
	}
}

// Ensure io is referenced even if a future refactor removes it indirectly.
var _ io.Reader = failingReader{}

func TestSMTPHelloHostname(t *testing.T) {
	orig := osHostname
	t.Cleanup(func() { osHostname = orig })

	osHostname = func() (string, error) { return "mail.example.com", nil }
	if got := smtpHelloHostname(); got != "mail.example.com" {
		t.Fatalf("expected hostname, got %q", got)
	}

	osHostname = func() (string, error) { return "", nil }
	if got := smtpHelloHostname(); got != "localhost" {
		t.Fatalf("expected localhost fallback for empty hostname, got %q", got)
	}

	osHostname = func() (string, error) { return "ignored", errors.New("hostname unavailable") }
	if got := smtpHelloHostname(); got != "localhost" {
		t.Fatalf("expected localhost fallback on error, got %q", got)
	}
}

// TestGenerateMessageID ensures the Message-ID has the correct format.
func TestGenerateMessageID(t *testing.T) {
	from := "test@example.com"
	msgID := generateMessageID(from)

	// Check if the message ID is enclosed in angle brackets.
	if !strings.HasPrefix(msgID, "<") || !strings.HasSuffix(msgID, ">") {
		t.Errorf("Message-ID should be enclosed in angle brackets, got %s", msgID)
	}

	// A Message-ID is <unique-part@domain>, where domain is the domain of the from address.
	unwrappedID := strings.Trim(msgID, "<>")

	// Ensure there's exactly one '@' symbol.
	if strings.Count(unwrappedID, "@") != 1 {
		t.Errorf("Message-ID should contain exactly one '@' symbol, got %s", msgID)
	}

	// Check that the ID ends with the domain of the 'from' address, preceded by an '@'.
	expectedSuffix := "@example.com"
	if !strings.HasSuffix(unwrappedID, expectedSuffix) {
		t.Errorf("Message-ID should end with '@' + domain. Got %s, expected suffix %s", unwrappedID, expectedSuffix)
	}

	// Check that the part before the suffix is not empty.
	randomPart := strings.TrimSuffix(unwrappedID, expectedSuffix)
	if randomPart == "" {
		t.Errorf("Message-ID has an empty random part, got %s", msgID)
	}
}

func TestExtractBareEmail(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "bare email",
			input:    "user@example.com",
			expected: "user@example.com",
		},
		{
			name:     "formatted with name",
			input:    "John Doe <user@example.com>",
			expected: "user@example.com",
		},
		{
			name:     "formatted with quoted name",
			input:    "\"John Doe\" <user@example.com>",
			expected: "user@example.com",
		},
		{
			name:     "empty string",
			input:    "",
			expected: "",
		},
		{
			name:     "invalid format returns as-is",
			input:    "not-an-email",
			expected: "not-an-email",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractBareEmail(tt.input)
			if got != tt.expected {
				t.Errorf("extractBareEmail(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func headerBlock(t *testing.T, raw []byte) string {
	t.Helper()
	block, _, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !ok {
		t.Fatal("message has no header/body separator")
	}
	return string(block)
}

func assertHeaders(t *testing.T, raw []byte) {
	t.Helper()
	block := headerBlock(t, raw)
	for line := range strings.SplitSeq(block, "\r\n") {
		if len(line) > 78 {
			t.Errorf("header line is %d characters (max 78): %q", len(line), line)
		}
	}

	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	dec := new(mime.WordDecoder)

	subject, err := dec.DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if want := "Grüße  Welt ✓"; subject != want {
		t.Errorf("Subject = %q, want %q", subject, want)
	}

	if got := msg.Header.Get("In-Reply-To"); got != "<abc@host>" {
		t.Errorf("In-Reply-To = %q, want %q", got, "<abc@host>")
	}

	wantRefs := []string{"<r1@host.example.com>", "<r2@host.example.com>", "<r3-with-a-longer-local-part@host.example.com>", "<r4-with-a-longer-local-part@host.example.com>", "<abc@host>"}
	if got := strings.Fields(msg.Header.Get("References")); !slices.Equal(got, wantRefs) {
		t.Errorf("References = %q, want %q", got, wantRefs)
	}

	to, err := msg.Header.AddressList("To")
	if err != nil {
		t.Fatalf("To: %v", err)
	}
	if len(to) != 2 || to[0].Name != "José Müller" || to[0].Address != "jose@example.org" || to[1].Address != "bob@example.org" {
		t.Errorf("To = %v, want José Müller <jose@example.org>, bob@example.org", to)
	}
	cc, err := msg.Header.AddressList("Cc")
	if err != nil {
		t.Fatalf("Cc: %v", err)
	}
	if len(cc) != 1 || cc[0].Name != "Zoë" {
		t.Errorf("Cc = %v, want Zoë", cc)
	}
}

func TestBuildEmailHeaders(t *testing.T) {
	account := &config.Account{Name: "Me", Email: "me@example.com", SendAsEmail: "Name <me@example.com>"}
	refs := []string{"<r1@host.example.com>", "abc@host", " r2@host.example.com ", "", "<r3-with-a-longer-local-part@host.example.com>", "r4-with-a-longer-local-part@host.example.com"}

	raw, err := BuildEmail(account,
		[]string{"José Müller <jose@example.org>", "bob@example.org"}, []string{"Zoë <zoe@example.org>"}, nil,
		"Grüße\r\nWelt ✓", "hello", "", nil, nil, "abc@host", refs, false, false, false, false)
	if err != nil {
		t.Fatalf("BuildEmail: %v", err)
	}
	assertHeaders(t, raw)

	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if id := msg.Header.Get("Message-ID"); !regexp.MustCompile(`^<[0-9a-f]+@example\.com>$`).MatchString(id) {
		t.Errorf("Message-ID = %q, want <hex@example.com>", id)
	}
}

func TestBuildEmailFromHeaderEncoded(t *testing.T) {
	account := &config.Account{Name: "Jörg Müller", Email: "me@example.com"}
	raw, err := BuildEmail(account, []string{"bob@example.org"}, nil, nil, "s", "hello", "", nil, nil, "", nil, false, false, false, false)
	if err != nil {
		t.Fatalf("BuildEmail: %v", err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	from, err := msg.Header.AddressList("From")
	if err != nil {
		t.Fatalf("From: %v", err)
	}
	if len(from) != 1 || from[0].Name != "Jörg Müller" || from[0].Address != "me@example.com" {
		t.Errorf("From = %v, want Jörg Müller <me@example.com>", from)
	}
	if strings.ContainsFunc(headerBlock(t, raw), func(r rune) bool { return r > 127 }) {
		t.Errorf("header block contains raw non-ASCII bytes:\n%s", headerBlock(t, raw))
	}
}

func TestMessageIDDomain(t *testing.T) {
	for in, want := range map[string]string{
		"me@example.com":                   "example.com",
		"Name <me@example.com>":            "example.com",
		"user@host@example.com":            "example.com",
		"":                                 "localhost",
		"no-at-sign":                       "localhost",
		"Name <catch-all@sub.example.org>": "sub.example.org",
	} {
		id := generateMessageID(in)
		if !strings.HasSuffix(id, "@"+want+">") || strings.Count(id, "@") != 1 {
			t.Errorf("generateMessageID(%q) = %q, want domain %q", in, id, want)
		}
	}
}

func TestWriteMessageHeadersCalendarReply(t *testing.T) {
	account := &config.Account{Name: "Me", Email: "me@example.com", SendAsEmail: "Name <me@example.com>"}
	refs := []string{"<r1@host.example.com>", "abc@host", " r2@host.example.com ", "", "<r3-with-a-longer-local-part@host.example.com>", "r4-with-a-longer-local-part@host.example.com"}

	var buf bytes.Buffer
	writeMessageHeaders(&buf, account, []string{"José Müller <jose@example.org>", "bob@example.org"}, []string{"Zoë <zoe@example.org>"}, "Grüße\r\nWelt ✓", "abc@host", refs)
	buf.WriteString("\r\nbody")
	assertHeaders(t, buf.Bytes())

	buf.Reset()
	writeMessageHeaders(&buf, account, []string{"bob@example.org"}, nil, "s", "  ", []string{"x"})
	buf.WriteString("\r\nbody")
	msg, err := mail.ReadMessage(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"In-Reply-To", "References", "Cc"} {
		if v := msg.Header.Get(h); v != "" {
			t.Errorf("%s = %q, want it omitted", h, v)
		}
	}
}

func armoredKeyFile(t *testing.T, entity *openpgp.Entity, private bool) string {
	t.Helper()
	var buf bytes.Buffer
	blockType := openpgp.PublicKeyType
	if private {
		blockType = openpgp.PrivateKeyType
	}
	w, err := armor.Encode(&buf, blockType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if private {
		err = entity.SerializePrivate(w, nil)
	} else {
		err = entity.Serialize(w)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key.asc")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBuildEmailPGPKeepsFoldedReferences(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("HOME", cfg)
	t.Setenv("XDG_CONFIG_HOME", cfg)

	entity, err := openpgp.NewEntity("Me", "", "me@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	account := &config.Account{
		Name: "Me", Email: "me@example.com",
		PGPPrivateKey: armoredKeyFile(t, entity, true),
		PGPPublicKey:  armoredKeyFile(t, entity, false),
	}
	// The first ID is as long as an Outlook one, so the header folds after it.
	refs := []string{"<DM6PR12MB4202C0FFEE0123456789ABCDEF01@DM6PR12MB4202.namprd12.prod.outlook.com>", "<r2@host.example.com>", "<r3-with-a-longer-local-part@host.example.com>"}
	want := append(append([]string{}, refs...), "<abc@host>")

	for name, tc := range map[string]struct{ sign, encrypt bool }{
		"sign":         {true, false},
		"encrypt":      {false, true},
		"sign+encrypt": {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := BuildEmail(account, nil, nil, nil, "Grüße", "hello", "", nil, nil, "abc@host", refs, false, false, tc.sign, tc.encrypt)
			if err != nil {
				t.Fatalf("BuildEmail: %v", err)
			}
			msg, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Fields(msg.Header.Get("References")); !slices.Equal(got, want) {
				t.Errorf("References = %q, want %q", got, want)
			}
			if got := msg.Header.Get("In-Reply-To"); got != "<abc@host>" {
				t.Errorf("In-Reply-To = %q", got)
			}
			if subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); subject != "Grüße" {
				t.Errorf("Subject = %q", subject)
			}
		})
	}
}

func TestWriteMessageHeadersLongSubjectIsFolded(t *testing.T) {
	account := &config.Account{Email: "me@example.com"}
	subject := strings.Repeat("Grüße Welt ", 12)

	var buf bytes.Buffer
	writeMessageHeaders(&buf, account, []string{"bob@example.org"}, nil, subject, "", nil)
	buf.WriteString("\r\nbody")

	if from := strings.SplitN(buf.String(), "\r\n", 2)[0]; from != "From: me@example.com" {
		t.Errorf("From line = %q, want bare address", from)
	}
	for line := range strings.SplitSeq(headerBlock(t, buf.Bytes()), "\r\n") {
		if len(line) > 90 {
			t.Errorf("header line is %d characters: %q", len(line), line)
		}
	}
	msg, err := mail.ReadMessage(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); got != subject {
		t.Errorf("Subject = %q, want %q", got, subject)
	}
}

func TestBuildEmailFoldsLongHeaders(t *testing.T) {
	recipients := make([]string, 200)
	for i := range recipients {
		recipients[i] = fmt.Sprintf(`"Doe, Jane %d" <jane.doe.%d@department.example.org>`, i, i)
	}
	want, err := mail.ParseAddressList(strings.Join(recipients, ", "))
	if err != nil {
		t.Fatal(err)
	}
	subject := strings.TrimSpace(strings.Repeat("a long subject ", 100))

	raw, err := BuildEmail(&config.Account{Email: "me@example.com"}, recipients, recipients, nil, subject, "hello", "", nil, nil, "", nil, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(headerBlock(t, raw), "\r\n") {
		if len(line) > 78 {
			t.Errorf("header line is %d characters (max 78): %.60q...", len(line), line)
		}
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"To", "Cc"} {
		got, err := msg.Header.AddressList(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.EqualFunc(got, want, func(a, b *mail.Address) bool { return *a == *b }) {
			t.Errorf("%s holds %d recipients, want the same %d: %v", name, len(got), len(want), got)
		}
	}
	if got := msg.Header.Get("Subject"); got != subject {
		t.Errorf("Subject = %q, want %q", got, subject)
	}
}

func TestFoldedHeaderKeepsTheFirstIDOnTheNameLine(t *testing.T) {
	long := "<" + strings.Repeat("x", 80) + "@example.com>"
	got := FoldedHeader("References", long+" <b@example.com>")
	if want := "References: " + long + "\r\n <b@example.com>"; got != want {
		t.Errorf("FoldedHeader = %q, want %q", got, want)
	}
}

func TestFoldedHeaderLeavesNoBlankLine(t *testing.T) {
	long := strings.Repeat("x", 80)
	got := FoldedHeader("Subject", long+"  "+long)
	if want := "Subject: " + long + " \r\n " + long; got != want {
		t.Errorf("FoldedHeader = %q, want %q", got, want)
	}
}

func TestBuildEmailKeepsRecipientsWithNothingToEncode(t *testing.T) {
	for _, to := range []string{"undisclosed-recipients:;", `"john doe"@example.com`} {
		raw, err := BuildEmail(&config.Account{Email: "me@example.com"}, []string{to}, nil, nil, "s", "hello", "", nil, nil, "", nil, false, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "\r\nTo: "+to+"\r\n") {
			t.Errorf("To %q was not kept as given:\n%s", to, headerBlock(t, raw))
		}
	}
}

func TestDetectPlaintextOnlyRequiresHTMLToAddNothing(t *testing.T) {
	const body = "hello there\n\nsecond paragraph"
	rendered := string(clib.MarkdownToHTML([]byte(body)))
	for _, tc := range []struct {
		name     string
		htmlBody string
		want     bool
	}{
		{"no html", "", true},
		{"html is the rendered body", rendered, true},
		{"extra html", rendered + "<p>forwarded</p>", false},
		{"unrelated html", "<b>other</b>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectPlaintextOnly(body, tc.htmlBody, nil, nil); got != tc.want {
				t.Fatalf("detectPlaintextOnly = %v, want %v", got, tc.want)
			}
		})
	}
}

// A reader joins the lines of flowed text that end in a space and drops a
// space at the start of the others.
func TestPlainTextIsNotFlowed(t *testing.T) {
	account, _, _ := newSMIMETestAccount(t)
	for _, sign := range []bool{false, true} {
		raw, err := BuildEmail(account, []string{"you@example.com"}, nil, nil, "s", "Thanks, \n John", "", nil, nil, "", nil, sign, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "Content-Type: text/plain") || strings.Contains(string(raw), "flowed") {
			t.Errorf("signed %v: the text is not sent as plain, fixed lines:\n%s", sign, raw)
		}
	}
}
