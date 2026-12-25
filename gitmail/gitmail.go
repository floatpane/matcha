// Package gitmail applies patches received as email to a local git working
// tree. It is matcha's "git-mail" feature: a message produced by
// `git format-patch` / `git send-email` can be applied to a checkout without
// shelling out to git, using floatpane's parser and applier libraries.
//
//   - github.com/floatpane/go-mailpatch parses the RFC 5322 message into commit
//     metadata and a structured diff.
//   - github.com/floatpane/go-patchapply writes the diff to a directory,
//     confined to that directory and applied transactionally.
package gitmail

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"os/exec"
	"regexp"
	"strings"
	"time"

	mailpatch "github.com/floatpane/go-mailpatch"
	patchapply "github.com/floatpane/go-patchapply"
)

// Options controls how a patch is applied.
type Options struct {
	// Reverse unapplies the patch instead of applying it.
	Reverse bool
	// DryRun validates the patch against the tree but writes nothing.
	DryRun bool
}

// Summary describes the result of applying one patch message.
type Summary struct {
	// Subject is the patch subject with its "[PATCH n/m]" prefix stripped.
	Subject string
	// Author is the commit author ("Name <email>").
	Author string
	// Series is the position within a series, when the subject carried it.
	Series mailpatch.SeriesInfo
	// CoverLetter is true when the message is a "0/n" cover letter (nothing to
	// apply); Files is then empty.
	CoverLetter bool
	// Files lists what was created, updated, removed, or renamed.
	Files []patchapply.FileResult
}

func (o Options) applyOpts() *patchapply.Options {
	return &patchapply.Options{Reverse: o.Reverse, DryRun: o.DryRun}
}

func summarize(p *mailpatch.Patch, files []patchapply.FileResult) *Summary {
	return &Summary{
		Subject:     p.Subject,
		Author:      p.From,
		Series:      p.Series,
		CoverLetter: p.IsCoverLetter(),
		Files:       files,
	}
}

// checkPatch refuses what patchapply skips without an error: messages without
// a diff and changes to binary files.
func checkPatch(p *mailpatch.Patch) error {
	if !p.HasDiff() && !p.IsCoverLetter() {
		return fmt.Errorf("no patch found in %q", p.Subject)
	}
	for _, f := range p.Files {
		if f.IsBinary && f.Type != mailpatch.Deleted {
			return fmt.Errorf("%q changes %s, a binary file: use git am", p.Subject, f.Path())
		}
	}
	return nil
}

// Apply parses a single format-patch email (raw RFC 5322 bytes) and applies it
// to the working tree rooted at repoDir. A cover letter (a "0/n" message with
// no diff) applies cleanly as a no-op.
func Apply(raw []byte, repoDir string, opts Options) (*Summary, error) {
	p, err := mailpatch.ParseBytes(raw)
	if err != nil {
		return nil, fmt.Errorf("parse patch: %w", err)
	}
	if err := checkPatch(p); err != nil {
		return nil, err
	}
	fsys := patchapply.NewDirFS(repoDir)
	res, err := patchapply.ApplyPatch(fsys, p, opts.applyOpts())
	if err != nil {
		return nil, fmt.Errorf("apply %q: %w", p.Subject, err)
	}
	return summarize(p, res.Files), nil
}

// ApplySeries applies every patch in an mbox to repoDir in series order. The
// cover letter, if present, is summarized but applies nothing.
//
// It is not transactional across patches: if patch 3 of 5 conflicts, patches 1
// and 2 are already written. Pass Options.DryRun first to check the whole
// series, or reverse the applied prefix yourself on failure.
func ApplySeries(raw []byte, repoDir string, opts Options) ([]*Summary, error) {
	series, err := mailpatch.ParseSeries(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("parse series: %w", err)
	}

	fsys := patchapply.NewDirFS(repoDir)
	var summaries []*Summary

	if series.Cover != nil {
		summaries = append(summaries, summarize(series.Cover, nil))
	}
	for _, p := range series.Patches {
		if err := checkPatch(p); err != nil {
			return summaries, err
		}
		res, err := patchapply.ApplyPatch(fsys, p, opts.applyOpts())
		if err != nil {
			return summaries, fmt.Errorf("apply [%d/%d] %q: %w",
				p.Series.Index, p.Series.Total, p.Subject, err)
		}
		summaries = append(summaries, summarize(p, res.Files))
	}
	return summaries, nil
}

// IsPatch reports whether raw looks like an applicable patch email: it parses
// and carries a diff. Use it to decide whether to offer "apply" on a message.
func IsPatch(raw []byte) bool {
	p, err := mailpatch.ParseBytes(raw)
	return err == nil && p.HasDiff()
}

// SendOptions describes how to generate and send a patch email from a local repo.
type SendOptions struct {
	// To is the primary recipient address list, comma-separated (required).
	To string
	// Cc is the carbon-copy recipient list, comma-separated.
	Cc string
	// Subject overrides the patch subject. If empty, the commit subject is used.
	Subject string
	// Version is the series revision (1 default, 2 for v2, etc.).
	Version int
	// InReplyTo is the Message-ID this patch replies to (for threading).
	InReplyTo string
	// References is the full References header value (space-separated Message-IDs).
	References string
}

// gitTimeout bounds a single `git format-patch` run.
const gitTimeout = 30 * time.Second

// GeneratePatch generates a format-patch email for a single commit (or a
// commit range) from a local git repository. gitArgs are further options for
// git format-patch.
//
// git's stderr is captured and returned in the error instead of being written
// to the terminal: this runs while the TUI owns the screen.
func GeneratePatch(repoDir, commitRange string, gitArgs ...string) ([]byte, error) {
	args := append([]string{"format-patch", "--stdout"}, gitArgs...)
	// A single revision formats just that commit; ranges are passed as-is.
	if !strings.Contains(commitRange, "..") && !strings.Contains(commitRange, " ") {
		args = append(args, "-1", commitRange)
	} else {
		args = append(args, commitRange)
	}
	return formatPatch(repoDir, commitRange, args)
}

// GeneratePatchSeries generates a multi-patch mbox from a local git repository.
func GeneratePatchSeries(repoDir, commitRange string) ([]byte, error) {
	return formatPatch(repoDir, commitRange, []string{"format-patch", "--stdout", commitRange})
}

func formatPatch(repoDir, commitRange string, args []string) ([]byte, error) {
	if repoDir == "" {
		return nil, fmt.Errorf("repoDir is required")
	}
	if commitRange == "" {
		return nil, fmt.Errorf("commitRange is required")
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, fmt.Errorf("git not found in PATH: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	// The user's git config may turn these on. PatchEmails names the author and
	// links the emails itself, and git's cover letter is a template to edit.
	args = append(args, "--no-from", "--no-thread", "--no-attach", "--no-cover-letter")
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, fmt.Errorf("git format-patch failed: %w: %s", err, detail)
		}
		return nil, fmt.Errorf("git format-patch failed: %w", err)
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("git format-patch produced no output for range %q", commitRange)
	}
	return stdout.Bytes(), nil
}

var (
	// emailStart matches the line before every email in the output of git
	// format-patch, whose date is always the same.
	// ponytail: a commit message that quotes a whole patch email is cut there,
	// as by git mailsplit; format.mboxrd would tell the two apart.
	emailStart = regexp.MustCompile(`(?m)^From ([0-9a-f]{40,64}) Mon Sep 17 00:00:00 2001\n(From: )`)
	// authorHeader matches the From header, which git folds if it is long.
	authorHeader = regexp.MustCompile(`(?m)^From: (.*(?:\n .*)*)`)
	// sendHeaders match the headers that PatchEmails sets.
	sendHeaders = regexp.MustCompile(`(?m)^(?:Date|MIME-Version|Content-Transfer-Encoding): .*\n`)
	// fragileText matches what mail servers change: they end every line in CR
	// LF, and break lines of more than 998 characters.
	fragileText = regexp.MustCompile(`\r|[^\n]{999}`)
)

// PatchEmails returns the patches in the output of git format-patch as git
// send-email sends them for the address from: one email each, with the current
// date, the later ones in reply to the first. If somebody else wrote a commit,
// the text starts with a From line, where git am looks for the author: servers
// refuse mail that is not from the account's own address.
func PatchEmails(mbox []byte, from string) ([][]byte, error) {
	starts := emailStart.FindAllSubmatchIndex(mbox, -1)
	if len(starts) == 0 {
		return nil, fmt.Errorf("no patches in the output of git format-patch")
	}
	emails := make([][]byte, len(starts))
	address := strings.TrimSuffix(from[strings.LastIndex(from, "<")+1:], ">")
	date := time.Now().Add(-time.Duration(len(starts)) * time.Second)
	var firstID string
	for i, start := range starts {
		end := len(mbox)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		header, body, _ := strings.Cut(string(mbox[start[4]:end]), "\n\n")
		header = sendHeaders.ReplaceAllString(header+"\n", "")

		author := strings.ReplaceAll(authorHeader.FindStringSubmatch(header)[1], "\n ", " ")
		if decoded, err := new(mime.WordDecoder).DecodeHeader(author); err == nil {
			author = decoded
		}
		if author != from {
			body = "From: " + author + "\n\n" + body
		}
		header = authorHeader.ReplaceAllLiteralString(header, "From: "+from)

		date = date.Add(time.Second)
		id := fmt.Sprintf("<%s.%d.git.%s>", mbox[start[2]:start[3]], date.Unix(), address)
		header += "Date: " + date.Format(time.RFC1123Z) + "\nMessage-ID: " + id + "\n"
		if i == 0 {
			firstID = id
		} else {
			header += "In-Reply-To: " + firstID + "\nReferences: " + firstID + "\n"
		}

		encoding := "8bit"
		if fragileText.MatchString(body) {
			encoding, body = "quoted-printable", quotedPrintable(body)
		}
		header += "MIME-Version: 1.0\nContent-Transfer-Encoding: " + encoding + "\n"
		if !strings.Contains(header, "\nContent-Type: ") {
			header += "Content-Type: text/plain; charset=UTF-8\n"
		}
		emails[i] = []byte(strings.ReplaceAll(header+"\n"+body, "\n", "\r\n"))
	}
	return emails, nil
}

// quotedPrintable encodes every line of text on its own, so that a CR at its
// end is encoded too.
func quotedPrintable(text string) string {
	var b strings.Builder
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			b.WriteString("\n")
		}
		w := quotedprintable.NewWriter(&b)
		w.Binary = true
		_, _ = w.Write([]byte(line))
		_ = w.Close()
	}
	return strings.ReplaceAll(b.String(), "\r\n", "\n")
}

// FormatPatch constructs a format-patch email from structured data using
// the go-mailpatch Format function. This is useful when you have the diff
// already and want to construct a proper email without running git.
func FormatPatch(opts mailpatch.FormatOptions) ([]byte, error) {
	return mailpatch.Format(opts)
}

// ParsePatch parses raw format-patch email bytes and returns the structured Patch.
func ParsePatch(raw []byte) (*mailpatch.Patch, error) {
	return mailpatch.ParseBytes(raw)
}
