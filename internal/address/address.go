// Package address reads lists of email addresses as people type them and other
// mail programs write them, which net/mail is too strict for.
package address

import (
	"net/mail"
	"strings"
)

var escaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// Quote returns mailbox, written as "Name <email>", with the name in quotes if
// it holds characters that have a meaning in a list of addresses.
func Quote(mailbox string) string {
	mailbox = strings.TrimSpace(mailbox)
	i := strings.LastIndex(mailbox, "<")
	if i < 0 {
		return mailbox
	}
	name := strings.TrimSpace(mailbox[:i])
	quoted := len(name) > 1 && strings.HasPrefix(name, `"`) && strings.HasSuffix(name, `"`)
	if quoted || !strings.ContainsAny(name, `()<>[]:;@\,"`) {
		return mailbox
	}
	return `"` + escaper.Replace(name) + `" ` + mailbox[i:]
}

// Bare returns the email address of mailbox without the name, as SMTP needs it.
func Bare(mailbox string) (string, error) {
	parsed, err := mail.ParseAddress(Quote(mailbox))
	if err != nil {
		return "", err
	}
	// String puts back the quotes of a local part that needs them.
	return strings.Trim((&mail.Address{Address: parsed.Address}).String(), "<>"), nil
}

// Split returns the recipients in list, quoted as by Quote. They are separated
// by commas or, as Outlook writes them, semicolons. An unquoted name may hold
// commas itself: Doe, Jane <jane@example.com> is one recipient. Text that is no
// address is returned as well, for the caller to report.
func Split(list string) []string {
	var recipients []string
	for _, group := range fields(list, ';') {
		parts := fields(group, ',')
		start := 0 // of the parts that may belong to one name
		for i, part := range parts {
			switch bracket := strings.LastIndex(part, "<"); {
			case bracket < 0 && maybeName(part):
				continue
			case bracket > 0 && part[0] != '"':
				recipients = append(recipients, Quote(strings.Join(parts[start:i+1], ", ")))
			default:
				recipients = append(append(recipients, parts[start:i]...), Quote(part))
			}
			start = i + 1
		}
		recipients = append(recipients, parts[start:]...)
	}
	return recipients
}

// maybeName reports whether part can be the start of a name with commas. A
// broken address, or a word in lower case such as a nickname, is rather a
// recipient of its own, who must not silently get lost in the next one's name.
func maybeName(part string) bool {
	lower := part == strings.ToLower(part) && part != strings.ToUpper(part)
	return !lower && !strings.Contains(part, "@")
}

// fields splits s at every sep outside quotes and angle brackets, and leaves
// out blank fields.
func fields(s string, sep rune) []string {
	var out []string
	start := 0
	add := func(end int) {
		if field := strings.TrimSpace(s[start:end]); field != "" {
			out = append(out, field)
		}
	}
	inQuotes, escaped, inAngle := false, false, false
	for i, r := range s {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = inQuotes
		case r == '"':
			inQuotes = !inQuotes
		case inQuotes:
		case r == '<' || r == '>':
			inAngle = r == '<'
		case r == sep && !inAngle:
			add(i)
			start = i + 1
		}
	}
	add(len(s))
	return out
}
