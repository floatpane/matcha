// Package maildir implements the backend.Provider interface for local
// Maildir mailboxes (the `mutt -f Maildir` style). It is read/edit only —
// there is no SMTP transport, so SendEmail returns ErrNotSupported.
//
// Folder layout follows Maildir++:
//   - The configured root path is "INBOX".
//   - Sibling directories prefixed with "." (e.g. ".Sent", ".Archive") are
//     additional folders. Inner dots map to a "/" hierarchy.
package maildir

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	emaildir "github.com/emersion/go-maildir"
	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/charset"
	"github.com/floatpane/matcha/internal/loglevel"
)

const inboxFolder = "INBOX"

var messageIDRE = regexp.MustCompile(`<[^>]+>`)

func init() {
	backend.RegisterBackend("maildir", func(account *config.Account) (backend.Provider, error) {
		return New(account)
	})
}

// Provider implements backend.Provider against a local Maildir tree.
// Two on-disk layouts are supported:
//   - Maildir++ (dovecot style): the root itself is INBOX (has cur/new/tmp),
//     and subfolders are sibling directories prefixed with "." (e.g. ".Sent").
//   - Nested (mbsync/isync/fastmail style): the root contains one directory
//     per folder, each holding its own cur/new/tmp and any subfolders. INBOX
//     is the child directory named "INBOX", in upper or lower case.
//
// The layout is auto-detected at New() time by probing for `<root>/cur`.
type Provider struct {
	account *config.Account
	root    string
	nested  bool
}

// New creates a new Maildir provider for the given account.
func New(account *config.Account) (*Provider, error) {
	root := strings.TrimSpace(account.MaildirPath)
	if root == "" {
		return nil, fmt.Errorf("maildir path not configured")
	}

	root = os.ExpandEnv(root)
	if strings.HasPrefix(root, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			root = filepath.Join(home, root[2:])
		}
	}
	root = filepath.Clean(root)

	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("maildir path %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("maildir path %q is not a directory", root)
	}

	nested := false
	if _, err := os.Stat(filepath.Join(root, "cur")); err != nil {
		nested = true
	}

	return &Provider{account: account, root: root, nested: nested}, nil
}

// dirForFolder resolves a logical folder name to the on-disk Maildir directory.
// Maildir++ layout: "" and "INBOX" map to the root; other names become
// ".Sub.Folder" siblings. Nested layout: every folder but INBOX is a child
// directory named verbatim, with "/" preserved as a path separator.
func (p *Provider) dirForFolder(folder string) emaildir.Dir {
	if p.nested {
		first, rest, _ := strings.Cut(folder, "/")
		if first == "" || first == inboxFolder {
			first = p.inboxDir()
		}
		return emaildir.Dir(filepath.Join(p.root, first, filepath.FromSlash(rest)))
	}
	if folder == "" || strings.EqualFold(folder, inboxFolder) {
		return emaildir.Dir(p.root)
	}
	subdir := "." + strings.ReplaceAll(folder, "/", ".")
	return emaildir.Dir(filepath.Join(p.root, subdir))
}

// inboxDir returns the name of the INBOX directory in the nested layout.
// mbsync setups often call it "Inbox".
func (p *Provider) inboxDir() string {
	entries, _ := os.ReadDir(p.root)
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), inboxFolder) {
			return entry.Name()
		}
	}
	return inboxFolder
}

// archiveDir returns the on-disk path of the Archive folder for the active
// layout (".Archive" under Maildir++, "Archive" under nested).
func (p *Provider) archiveDir() string {
	if p.nested {
		return filepath.Join(p.root, "Archive")
	}
	return filepath.Join(p.root, ".Archive")
}

// FetchFolders returns INBOX plus any other folders, using whichever on-disk
// layout the provider detected.
func (p *Provider) FetchFolders(_ context.Context) ([]backend.Folder, error) {
	if p.nested {
		return p.nestedFolders()
	}

	entries, err := os.ReadDir(p.root)
	if err != nil {
		return nil, fmt.Errorf("maildir read root: %w", err)
	}

	folders := []backend.Folder{{Name: inboxFolder, Delimiter: "/"}}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, ".") || name == "." || name == ".." {
			continue
		}
		if _, err := os.Stat(filepath.Join(p.root, name, "cur")); err != nil {
			continue
		}
		logical := strings.ReplaceAll(strings.TrimPrefix(name, "."), ".", "/")
		folders = append(folders, backend.Folder{Name: logical, Delimiter: "/"})
	}
	return folders, nil
}

// nestedFolders returns INBOX plus every directory below the root, at any
// depth, that has a cur/.
func (p *Provider) nestedFolders() ([]backend.Folder, error) {
	folders := []backend.Folder{{Name: inboxFolder, Delimiter: "/"}}
	inbox := p.inboxDir()
	root := os.DirFS(p.root)
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case name == ".":
			return err
		case err != nil:
			return fs.SkipDir // unreadable, which must not hide the other folders
		case !entry.IsDir():
			return nil
		}
		if _, err := fs.Stat(root, name+"/cur"); err != nil {
			// Do not read all the mail, nor hidden directories such as .notmuch.
			if base := entry.Name(); base == "cur" || base == "new" || base == "tmp" || strings.HasPrefix(base, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if name == inbox {
			return nil
		}
		if sub, ok := strings.CutPrefix(name, inbox+"/"); ok {
			name = inboxFolder + "/" + sub
		}
		folders = append(folders, backend.Folder{Name: name, Delimiter: "/"})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("maildir read root: %w", err)
	}
	return folders, nil
}

// messages returns the messages in dir, except those marked as trashed. Files
// with names go-maildir cannot read are skipped, unless there is nothing else.
func messages(dir emaildir.Dir) ([]*emaildir.Message, error) {
	msgs, err := dir.Messages()
	var badName *emaildir.MailfileError
	var badFlags *emaildir.FlagError
	if len(msgs) > 0 && (errors.As(err, &badName) || errors.As(err, &badFlags)) {
		loglevel.Debugf("maildir: skipped files in %s: %v", dir, err)
		err = nil
	}
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(msgs, func(m *emaildir.Message) bool {
		return slices.Contains(m.Flags(), emaildir.FlagTrashed)
	}), nil
}

// FetchEmails returns messages from the folder, newest first. Any messages
// sitting in new/ are first promoted to cur/ (same semantics as mutt opening
// a Maildir): they remain unread (no Seen flag) but become trackable.
func (p *Provider) FetchEmails(_ context.Context, folder string, limit, offset uint32) ([]backend.Email, error) {
	dir := p.dirForFolder(folder)
	if _, err := dir.Unseen(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("maildir promote new/: %w", err)
	}
	msgs, err := messages(dir)
	if err != nil {
		return nil, fmt.Errorf("maildir messages: %w", err)
	}

	type entry struct {
		msg     *emaildir.Message
		modTime time.Time
	}
	entries := make([]entry, 0, len(msgs))
	for _, m := range msgs {
		info, err := os.Stat(m.Filename())
		if err != nil {
			continue
		}
		entries = append(entries, entry{msg: m, modTime: info.ModTime()})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.After(entries[j].modTime)
	})

	if int(offset) >= len(entries) {
		return []backend.Email{}, nil
	}
	end := int(offset) + int(limit)
	if end > len(entries) || limit == 0 {
		end = len(entries)
	}
	entries = entries[offset:end]

	emails := make([]backend.Email, 0, len(entries))
	for _, e := range entries {
		email, err := p.readHeader(e.msg)
		if err != nil {
			continue
		}
		emails = append(emails, email)
	}
	return emails, nil
}

// readHeader opens the message file and parses just enough to fill an Email.
func (p *Provider) readHeader(msg *emaildir.Message) (backend.Email, error) {
	rc, err := msg.Open()
	if err != nil {
		return backend.Email{}, err
	}
	defer rc.Close() //nolint:errcheck

	entity, err := message.Read(rc)
	if err != nil && entity == nil {
		return backend.Email{}, err
	}

	email := headerToEmail(&entity.Header, msg.Key(), p.account.ID)

	if slices.Contains(msg.Flags(), emaildir.FlagSeen) {
		email.IsRead = true
	}

	return email, nil
}

// FetchEmailBody returns the chosen body, MIME type, and attachments.
func (p *Provider) FetchEmailBody(_ context.Context, folder string, uid uint32) (string, string, []backend.Attachment, error) {
	msg, err := p.findMessageByUID(folder, uid)
	if err != nil {
		return "", "", nil, err
	}
	rc, err := msg.Open()
	if err != nil {
		return "", "", nil, fmt.Errorf("maildir open: %w", err)
	}
	defer rc.Close() //nolint:errcheck

	return parseMessageBody(rc)
}

// FetchAttachment returns the raw bytes of an attachment part.
func (p *Provider) FetchAttachment(_ context.Context, folder string, uid uint32, partID, _ string) ([]byte, error) {
	msg, err := p.findMessageByUID(folder, uid)
	if err != nil {
		return nil, err
	}
	rc, err := msg.Open()
	if err != nil {
		return nil, fmt.Errorf("maildir open: %w", err)
	}
	defer rc.Close() //nolint:errcheck

	return findAttachmentData(rc, partID)
}

// FetchRawMessage returns the full raw RFC822 message bytes.
func (p *Provider) FetchRawMessage(_ context.Context, folder string, uid uint32) ([]byte, error) {
	msg, err := p.findMessageByUID(folder, uid)
	if err != nil {
		return nil, err
	}
	rc, err := msg.Open()
	if err != nil {
		return nil, fmt.Errorf("maildir open: %w", err)
	}
	defer rc.Close() //nolint:errcheck

	return io.ReadAll(rc)
}

// MarkAsRead sets the Seen flag while preserving the others.
func (p *Provider) MarkAsRead(_ context.Context, folder string, uids []uint32) error {
	for _, uid := range uids {
		msg, err := p.findMessageByUID(folder, uid)
		if err != nil {
			return err
		}
		flags := msg.Flags()
		if slices.Contains(flags, emaildir.FlagSeen) {
			continue
		}
		if err := msg.SetFlags(append(flags, emaildir.FlagSeen)); err != nil {
			return err
		}
	}
	return nil
}

// MarkAsUnread removes the Seen flag while preserving the others.
func (p *Provider) MarkAsUnread(_ context.Context, folder string, uids []uint32) error {
	for _, uid := range uids {
		msg, err := p.findMessageByUID(folder, uid)
		if err != nil {
			return err
		}
		flags := msg.Flags()
		filtered := flags[:0]
		for _, fl := range flags {
			if fl != emaildir.FlagSeen {
				filtered = append(filtered, fl)
			}
		}
		if len(filtered) == len(flags) {
			continue // already unread
		}
		if err := msg.SetFlags(filtered); err != nil {
			return err
		}
	}
	return nil
}

// DeleteEmail removes the message file from disk.
func (p *Provider) DeleteEmail(_ context.Context, folder string, uid uint32) error {
	msg, err := p.findMessageByUID(folder, uid)
	if err != nil {
		return err
	}
	return msg.Remove()
}

// ArchiveEmail moves the message to the Archive subfolder if one exists.
func (p *Provider) ArchiveEmail(ctx context.Context, folder string, uid uint32) error {
	if _, err := os.Stat(filepath.Join(p.archiveDir(), "cur")); err != nil {
		return backend.ErrNotSupported
	}
	return p.MoveEmail(ctx, uid, folder, "Archive")
}

// MoveEmail relocates a message between two Maildir folders.
func (p *Provider) MoveEmail(_ context.Context, uid uint32, srcFolder, dstFolder string) error {
	msg, err := p.findMessageByUID(srcFolder, uid)
	if err != nil {
		return err
	}
	dst := p.dirForFolder(dstFolder)
	return msg.MoveTo(dst)
}

// DeleteEmails removes the listed messages from the folder.
func (p *Provider) DeleteEmails(ctx context.Context, folder string, uids []uint32) error {
	for _, uid := range uids {
		if err := p.DeleteEmail(ctx, folder, uid); err != nil {
			return err
		}
	}
	return nil
}

// ArchiveEmails archives the listed messages.
func (p *Provider) ArchiveEmails(ctx context.Context, folder string, uids []uint32) error {
	if _, err := os.Stat(filepath.Join(p.archiveDir(), "cur")); err != nil {
		return backend.ErrNotSupported
	}
	for _, uid := range uids {
		if err := p.MoveEmail(ctx, uid, folder, "Archive"); err != nil {
			return err
		}
	}
	return nil
}

// MoveEmails relocates the listed messages between folders.
func (p *Provider) MoveEmails(ctx context.Context, uids []uint32, srcFolder, dstFolder string) error {
	for _, uid := range uids {
		if err := p.MoveEmail(ctx, uid, srcFolder, dstFolder); err != nil {
			return err
		}
	}
	return nil
}

// SendEmail is not supported by the Maildir backend.
func (p *Provider) SendEmail(_ context.Context, _ *backend.OutgoingEmail) error {
	return backend.ErrNotSupported
}

// Search filters messages in a folder by the given query, parsing headers
// locally. Body matching scans the decoded body parts.
func (p *Provider) Search(_ context.Context, folder string, query backend.SearchQuery) ([]backend.Email, error) {
	dir := p.dirForFolder(folder)
	if _, err := dir.Unseen(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("maildir promote new/: %w", err)
	}
	msgs, err := messages(dir)
	if err != nil {
		return nil, fmt.Errorf("maildir messages: %w", err)
	}

	results := make([]backend.Email, 0)
	for _, m := range msgs {
		if query.LargerThan > 0 {
			info, err := os.Stat(m.Filename())
			if err != nil || info.Size() <= int64(query.LargerThan) {
				continue
			}
		}
		email, body, err := p.matchOpen(m)
		if err != nil {
			continue
		}
		if !matchesQuery(email, body, query) {
			continue
		}
		results = append(results, email)
	}
	slices.SortStableFunc(results, func(a, b backend.Email) int { return b.Date.Compare(a.Date) })
	if query.Limit > 0 && len(results) > int(query.Limit) {
		results = results[:query.Limit]
	}
	return results, nil
}

// matchOpen returns the email metadata and the text of all parts for search.
func (p *Provider) matchOpen(msg *emaildir.Message) (backend.Email, string, error) {
	rc, err := msg.Open()
	if err != nil {
		return backend.Email{}, "", err
	}
	defer rc.Close() //nolint:errcheck

	entity, err := message.Read(rc)
	if err != nil && entity == nil {
		return backend.Email{}, "", err
	}
	email := headerToEmail(&entity.Header, msg.Key(), p.account.ID)

	if slices.Contains(msg.Flags(), emaildir.FlagSeen) {
		email.IsRead = true
	}

	var body strings.Builder
	mr := gomail.NewReader(entity)
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		contentType, params, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if kind, _, _ := strings.Cut(contentType, "/"); kind != "" && kind != "text" && kind != "message" {
			continue
		}
		if data, err := io.ReadAll(part.Body); err == nil {
			body.WriteString(charset.Decode(data, params["charset"]))
		}
	}

	return email, body.String(), nil
}

// matchesQuery applies the parsed search filters to an email + body.
func matchesQuery(email backend.Email, body string, query backend.SearchQuery) bool {
	containsCI := func(haystack, needle string) bool {
		if needle == "" {
			return true
		}
		return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
	}
	if !containsCI(email.From, query.From) {
		return false
	}
	if query.To != "" {
		match := false
		for _, addr := range email.To {
			if containsCI(addr, query.To) {
				match = true
				break
			}
		}
		if !match {
			return false
		}
	}
	if !containsCI(email.Subject, query.Subject) {
		return false
	}
	if !containsCI(body, query.Body) {
		return false
	}
	for _, term := range query.Text {
		inTerm := func(s string) bool { return containsCI(s, term) }
		if !inTerm(email.Subject) && !inTerm(email.From) && !inTerm(body) && !slices.ContainsFunc(email.To, inTerm) {
			return false
		}
	}
	if !query.Since.IsZero() && email.Date.Before(query.Since) {
		return false
	}
	if !query.Before.IsZero() && email.Date.After(query.Before) {
		return false
	}
	return true
}

// Watch is not supported. Future: fsnotify on new/ to emit NotifyNewEmail.
func (p *Provider) Watch(_ context.Context, _ string) (<-chan backend.NotifyEvent, func(), error) {
	return nil, nil, backend.ErrNotSupported
}

// Close releases any provider-held resources. None for Maildir.
func (p *Provider) Close() error { return nil }

// Capabilities reports what the Maildir backend can do.
func (p *Provider) Capabilities() backend.Capabilities {
	_, hasArchive := os.Stat(filepath.Join(p.archiveDir(), "cur"))
	return backend.Capabilities{
		CanSend:         false,
		CanMove:         true,
		CanArchive:      hasArchive == nil,
		CanPush:         false,
		CanSearchServer: true,
		CanFetchFolders: true,
		SupportsSMIME:   false,
	}
}

// findMessageByUID locates a Maildir message by its UID hash.
func (p *Provider) findMessageByUID(folder string, uid uint32) (*emaildir.Message, error) {
	dir := p.dirForFolder(folder)
	msgs, err := messages(dir)
	if err != nil {
		return nil, fmt.Errorf("maildir messages: %w", err)
	}
	for _, m := range msgs {
		if hashUID(m.Key()) == uid {
			return m, nil
		}
	}
	return nil, fmt.Errorf("maildir: message with UID %d not found in %q", uid, folder)
}

// hashUID converts a Maildir base filename (the part before the flag suffix)
// into a stable uint32 identifier. Same FNV-style hash as the POP3 backend.
func hashUID(key string) uint32 {
	var hash uint32
	for _, c := range key {
		hash = hash*31 + uint32(c)
	}
	if hash == 0 {
		hash = 1
	}
	return hash
}

// headerToEmail converts a parsed message Header into a backend.Email.
func headerToEmail(header *message.Header, key, accountID string) backend.Email {
	from := charset.DecodeHeader(header.Get("From"))
	subject := charset.DecodeHeader(header.Get("Subject"))
	dateStr := header.Get("Date")
	messageID := header.Get("Message-ID")
	inReplyTo := firstMessageID(header.Get("In-Reply-To"))
	references := messageIDList(header.Get("References"))

	var to []string
	for _, toHeader := range []string{header.Get("To"), header.Get("Cc")} {
		if addrs, err := charset.ParseAddressList(toHeader); err == nil {
			for _, addr := range addrs {
				to = append(to, addr.Address)
			}
		}
	}

	var replyTo []string
	if replyToHeader := header.Get("Reply-To"); replyToHeader != "" {
		if addrs, err := charset.ParseAddressList(replyToHeader); err == nil {
			for _, addr := range addrs {
				replyTo = append(replyTo, addr.Address)
			}
		}
	}

	var date time.Time
	if dateStr != "" {
		if parsed, err := mail.ParseDate(dateStr); err == nil {
			date = parsed
		}
	}

	return backend.Email{
		UID:        hashUID(key),
		From:       from,
		To:         to,
		ReplyTo:    replyTo,
		Subject:    subject,
		Date:       date,
		MessageID:  messageID,
		InReplyTo:  inReplyTo,
		References: references,
		AccountID:  accountID,
	}
}

func firstMessageID(value string) string {
	ids := messageIDList(value)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

func messageIDList(value string) []string {
	matches := messageIDRE.FindAllString(value, -1)
	if len(matches) == 0 {
		return strings.Fields(value)
	}
	return matches
}

// parseMessageBody extracts the body text and attachments from a raw message.
// Mirrors the POP3 backend's logic since the on-wire representation is the
// same RFC822 stream.
func parseMessageBody(r io.Reader) (string, string, []backend.Attachment, error) {
	mr, err := gomail.CreateReader(r)
	if err != nil {
		body, rerr := io.ReadAll(r)
		if rerr != nil {
			return "", "", nil, rerr
		}
		return string(body), "", nil, nil
	}

	var bodyText string
	var htmlBody string
	var attachments []backend.Attachment
	partIdx := 0

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		partIdx++

		contentType, params, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if contentType == "" {
			contentType = "text/plain" // RFC 2045, section 5.2
		}
		disposition, dParams, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))

		data, readErr := io.ReadAll(part.Body)
		if readErr != nil {
			continue
		}

		switch {
		case disposition == "attachment" || (disposition == "inline" && !strings.HasPrefix(contentType, "text/")):
			filename := dParams["filename"]
			if filename == "" {
				_, cp, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
				filename = cp["name"]
			}
			att := backend.Attachment{
				Filename: charset.DecodeHeader(filename),
				PartID:   fmt.Sprintf("%d", partIdx),
				Data:     data,
				MIMEType: contentType,
				Inline:   disposition == "inline",
			}
			if cid := part.Header.Get("Content-ID"); cid != "" {
				att.ContentID = strings.Trim(cid, "<>")
			}
			attachments = append(attachments, att)
		case contentType == "text/html":
			htmlBody = charset.Decode(data, params["charset"])
		case contentType == "text/plain" && bodyText == "":
			bodyText = charset.Decode(data, params["charset"])
		}
	}

	if htmlBody != "" {
		return htmlBody, "text/html", attachments, nil
	}
	return bodyText, "text/plain", attachments, nil
}

// findAttachmentData walks a raw message to find attachment data by partID.
func findAttachmentData(r io.Reader, targetPartID string) ([]byte, error) {
	mr, err := gomail.CreateReader(r)
	if err != nil {
		return nil, fmt.Errorf("not a multipart message")
	}

	partIdx := 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		partIdx++

		if fmt.Sprintf("%d", partIdx) == targetPartID {
			return io.ReadAll(part.Body)
		}
	}

	return nil, fmt.Errorf("maildir: attachment part %s not found", targetPartID)
}

// Verify interface compliance at compile time.
var _ backend.Provider = (*Provider)(nil)
