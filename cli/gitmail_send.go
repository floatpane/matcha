package cli

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"mime"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/gitmail"
	"github.com/floatpane/matcha/internal/address"
	"github.com/floatpane/matcha/sender"
)

// RunSendPatch handles the "matcha send-patch" subcommand: generate a patch
// from a local git repository and send it via email.
func RunSendPatch(args []string) error {
	fs := flag.NewFlagSet("send-patch", flag.ExitOnError)
	repo := fs.String("repo", ".", "path to the git repository")
	to := fs.String("to", "", "recipient(s), comma-separated (required)")
	cc := fs.String("cc", "", "cc recipient(s), comma-separated")
	subject := fs.String("subject", "", "override patch subject (defaults to commit subject)")
	version := fs.Int("version", 1, "patch series version (e.g. 2 for v2)")
	from := fs.String("from", "", "sender account email (defaults to first configured account)")
	rangeArg := fs.String("range", "HEAD~1..HEAD", "git commit range (e.g. HEAD~3..HEAD, origin/main..HEAD)")
	help := fs.Bool("h", false, "show help")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if *help {
		fmt.Println("Usage: matcha send-patch [flags]")
		fmt.Println("")
		fmt.Println("Generate a patch from a local git repository and send it via email.")
		fmt.Println("Uses `git format-patch --stdout` to generate the patch, then sends")
		fmt.Println("the resulting RFC 5322 email via your configured SMTP account.")
		fmt.Println("")
		fmt.Println("Flags:")
		fs.PrintDefaults()
		fmt.Println("")
		fmt.Println("Examples:")
		fmt.Println("  matcha send-patch --to reviewer@example.com --repo ~/src/proj --range HEAD~1..HEAD")
		fmt.Println("  matcha send-patch --to list@example.org --repo . --range origin/main..HEAD --version 2")
		return nil
	}

	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	if *to == "" {
		return fmt.Errorf("--to is required")
	}

	// Generate the patch
	var gitArgs []string
	if *version > 1 {
		gitArgs = append(gitArgs, "-v", strconv.Itoa(*version))
	}
	rawPatch, err := gitmail.GeneratePatch(*repo, *rangeArg, gitArgs...)
	if err != nil {
		return fmt.Errorf("failed to generate patch: %w", err)
	}

	// If subject override is set, we need to reformat the patch email.
	// For simplicity, we just override the Subject header in the raw bytes.
	if *subject != "" {
		rawPatch = overrideSubject(rawPatch, *subject)
	}

	_, account, err := resolveAccount(*from)
	if err != nil {
		return err
	}

	emails, err := gitmail.PatchEmails(rawPatch, account.FormatFromHeader())
	if err != nil {
		return err
	}
	if *subject != "" && len(emails) > 1 {
		return fmt.Errorf("--subject needs a single patch, but %s has %d", *rangeArg, len(emails))
	}
	for i, email := range emails {
		if err := sendPatchEmail(account, *to, *cc, email); err != nil {
			if i > 0 {
				err = fmt.Errorf("sent %d of %d patches, then: %w", i, len(emails), err)
			}
			return err
		}
	}

	fmt.Println("Patch sent successfully.")
	return nil
}

// sendPatchEmail sends one of the emails of PatchEmails.
func sendPatchEmail(account *config.Account, to, cc string, rawPatch []byte) error {
	// Inject the To and Cc headers from the CLI into the raw message so the
	// delivered and sent copies actually contain the recipients. git
	// format-patch --stdout does not emit To or Cc headers by default.
	rawPatch = rewriteToHeader(rawPatch, to)
	rawPatch = rewriteCcHeader(rawPatch, cc)

	// Parse the patch to extract recipients
	p, err := gitmail.ParsePatch(rawPatch)
	if err != nil {
		return fmt.Errorf("failed to parse generated patch: %w", err)
	}

	// Collect all recipients from the To and Cc headers
	recipients := slices.Concat(splitEmailAddrs(p.Header.Get("To")), splitEmailAddrs(p.Header.Get("Cc")))
	if len(recipients) == 0 {
		return fmt.Errorf("no recipients found")
	}

	// Send via SMTP
	account.LoadPasswords()
	if err := sender.DeliverRaw(account, recipients, rawPatch); err != nil {
		return fmt.Errorf("failed to send patch: %w", err)
	}

	// Append to sent folder. For Gmail this is skipped because Gmail
	// automatically saves a copy of messages sent through its SMTP servers.
	if account.ServiceProvider != "gmail" {
		if err := fetcher.AppendToSentMailbox(account, rawPatch); err != nil {
			log.Printf("Warning: patch sent, but could not copy to Sent folder: %v", err)
		}
	}
	return nil
}

// subjectHeader matches a Subject header from git, which folds long titles.
var subjectHeader = regexp.MustCompile(`(?m)^Subject: (\[[^]\n]*\] )?.*(?:\n .*)*`)

// overrideSubject replaces the title in the Subject header of a patch email
// from git and keeps the "[PATCH v2]" before it.
func overrideSubject(raw []byte, subject string) []byte {
	header := subjectHeader.FindSubmatch(raw)
	if header == nil {
		return raw
	}
	title := strings.ReplaceAll(mime.QEncoding.Encode("utf-8", subject), "?= =?", "?=\n =?")
	return bytes.Replace(raw, header[0], slices.Concat([]byte("Subject: "), header[1], []byte(title)), 1)
}

// splitEmailAddrs splits a list of recipients (see address.Split).
func splitEmailAddrs(s string) []string {
	return address.Split(s)
}

// rewriteToHeader replaces or inserts a To header in a raw RFC 5322 message.
func rewriteToHeader(raw []byte, to string) []byte {
	if to == "" {
		return raw
	}
	return rewriteHeader(raw, "To", strings.Join(splitEmailAddrs(to), ", "))
}

// rewriteCcHeader replaces or inserts a Cc header in a raw RFC 5322 message.
func rewriteCcHeader(raw []byte, cc string) []byte {
	if cc == "" {
		return raw
	}
	return rewriteHeader(raw, "Cc", strings.Join(splitEmailAddrs(cc), ", "))
}

// rewriteHeader replaces the first header matching name (case-insensitive) in
// raw, or inserts it after the From header if it does not exist. Preserves the
// line ending style (\r\n or \n) used in the input.
func rewriteHeader(raw []byte, name, value string) []byte {
	lowerName := strings.ToLower(name)
	s := string(raw)
	sep := "\n"
	if strings.Contains(s, "\r\n") {
		sep = "\r\n"
	}
	value = strings.ReplaceAll(sender.FoldedHeader(name, value), "\r\n", sep)
	lines := strings.Split(s, sep)

	found := false
	for i, line := range lines {
		if line == "" {
			break // the text may have such lines too
		}
		if strings.HasPrefix(strings.ToLower(line), lowerName+":") {
			lines[i] = value
			found = true
			break
		}
	}
	if !found {
		// Insert after the From header so the new header stays in the
		// message header block.
		for i, line := range lines {
			if strings.HasPrefix(strings.ToLower(line), "from:") {
				lines = append(lines[:i+1], append([]string{value}, lines[i+1:]...)...)
				break
			}
		}
	}
	return []byte(strings.Join(lines, sep))
}
