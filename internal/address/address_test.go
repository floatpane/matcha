package address

import (
	"net/mail"
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	for list, want := range map[string][]string{
		"":                                nil,
		" , ; ":                           nil,
		"a@x.example, b@x.example, ":      {"a@x.example", "b@x.example"},
		"Alice <a@x.example>,b@x.example": {"Alice <a@x.example>", "b@x.example"},
		`<"john, doe"@x.example>`:         {`<"john, doe"@x.example>`},

		// Names with commas, quoted or not.
		`"Doe, Jane" <j@x.example>, b@x.example`:                       {`"Doe, Jane" <j@x.example>`, "b@x.example"},
		"Doe, Jane <j@x.example>":                                      {`"Doe, Jane" <j@x.example>`},
		"b@x.example, Doe, Jane, PhD <j@x.example>, Bob <b@y.example>": {"b@x.example", `"Doe, Jane, PhD" <j@x.example>`, "Bob <b@y.example>"},
		"Doe, Jane (IT, Berlin) <j@x.example>":                         {`"Doe, Jane (IT, Berlin)" <j@x.example>`},
		"山田, 太郎 <t@x.example>":                                         {`"山田, 太郎" <t@x.example>`},
		`Jane "JJ, the Boss" Doe <j@x.example>`:                        {`"Jane \"JJ, the Boss\" Doe" <j@x.example>`},

		// Pasted from Outlook.
		"Doe, Jane <j@x.example>; Smith, John <s@x.example>;": {`"Doe, Jane" <j@x.example>`, `"Smith, John" <s@x.example>`},
		`"A; B" <a@x.example>; b@x.example, c@x.example`:      {`"A; B" <a@x.example>`, "b@x.example", "c@x.example"},

		// Not understood: every piece is there to be reported.
		"alice, Bob <b@x.example>":             {"alice", "Bob <b@x.example>"},
		"bob.x.example, Bob <b@x.example>":     {"bob.x.example", "Bob <b@x.example>"},
		"bob@, Jane <j@x.example>":             {"bob@", "Jane <j@x.example>"},
		"Doe, j@x.example":                     {"Doe", "j@x.example"},
		"Doe, <j@x.example>":                   {"Doe", "<j@x.example>"},
		`Doe, "Jane" <j@x.example>`:            {"Doe", `"Jane" <j@x.example>`},
		"Doe; Bob <b@x.example>":               {"Doe", "Bob <b@x.example>"},
		"j@x.example, Doe, Jane":               {"j@x.example", "Doe", "Jane"},
		`Jane "Doe <j@x.example>, b@x.example`: {`"Jane \"Doe" <j@x.example>, b@x.example`},
	} {
		if got := Split(list); !slices.Equal(got, want) {
			t.Errorf("Split(%q)\n got %q\nwant %q", list, got, want)
		}
	}
}

// What Quote returns can be read back, by net/mail and by Split.
func TestQuoteKeepsNames(t *testing.T) {
	for _, name := range []string{
		"Alice Example", "J. K. Rowling", "Doe, Jane", "Müller, Jörg", "dependabot[bot]", "ACME: Support", "A; B",
		"John (Sales)", "john@x.example", "a <b> c", `Jane "JJ" Doe`, `back\slash`, "山田 太郎",
	} {
		quoted := Quote(name + " <j@x.example>")
		addr, err := mail.ParseAddress(quoted)
		if err != nil || addr.Name != name || addr.Address != "j@x.example" {
			t.Errorf("%q was quoted as %s, which reads %v (%v)", name, quoted, addr, err)
		}
		if got := Split(quoted + ", b@x.example"); !slices.Equal(got, []string{quoted, "b@x.example"}) {
			t.Errorf("%s was split into %q", quoted, got)
		}
	}
	for _, unchanged := range []string{`"Doe, Jane" <j@x.example>`, "Alice <a@x.example>", "<a@x.example>", "a@x.example", ""} {
		if got := Quote(unchanged); got != unchanged {
			t.Errorf("Quote(%q) = %q", unchanged, got)
		}
	}
}

func TestBare(t *testing.T) {
	for mailbox, want := range map[string]string{
		"j@x.example":                         "j@x.example",
		"Doe, Jane <j@x.example>":             "j@x.example",
		`"Doe, Jane" <j@x.example>`:           "j@x.example",
		`Jane <"jane doe"@x.example>`:         `"jane doe"@x.example`,
		"=?utf-8?q?J=C3=B6rg?= <j@x.example>": "j@x.example",
	} {
		if got, err := Bare(mailbox); err != nil || got != want {
			t.Errorf("Bare(%q) = %q, %v; want %q", mailbox, got, err, want)
		}
	}
	for _, invalid := range []string{"", "alice", "bob@", "Jane <>", "a@x.example, b@x.example", strings.Repeat("x", 3) + " <j@x.example"} {
		if got, err := Bare(invalid); err == nil {
			t.Errorf("Bare(%q) = %q, want an error", invalid, got)
		}
	}
}
