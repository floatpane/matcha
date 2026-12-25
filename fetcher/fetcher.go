package fetcher

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/textproto"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-pgpmail"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/charset"
	"github.com/floatpane/matcha/internal/loglevel"
	"github.com/floatpane/matcha/pgp"
)

// debugIMAPFile holds a single shared file handle for IMAP debug logging,
// opened once via debugIMAPOnce to avoid leaking a descriptor per connection.
var (
	debugIMAPFile *os.File
	debugIMAPOnce sync.Once
)

const (
	mimeTextPlain = "text/plain"
	mimeTextHTML  = "text/html"
	// defaultArchiveMailbox is the IMAP folder name used as the archive
	// destination for any provider that does not have a custom mapping
	// (e.g. Gmail's "[Gmail]/All Mail").
	defaultArchiveMailbox = "Archive"
	// AllEmailsLimit means fetch every message in the folder.
	AllEmailsLimit = uint32(0)
)

func getDebugIMAPWriter() io.Writer {
	debugIMAPOnce.Do(func() {
		if path := os.Getenv("DEBUG_IMAP"); path != "" {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err == nil {
				debugIMAPFile = f
			}
		}
	})
	if debugIMAPFile != nil {
		return debugIMAPFile
	}
	return nil
}

// CloseDebugFiles cleans up debug file handles opened during the session.
func CloseDebugFiles() {
	if debugIMAPFile != nil {
		if err := debugIMAPFile.Close(); err != nil {
			loglevel.Debugf("IMAP file close error: %v", err)
		}
		debugIMAPFile = nil
	}
}

// Attachment holds data for an email attachment.
type Attachment struct {
	Filename         string
	PartID           string // Keep PartID to fetch on demand
	Data             []byte
	Encoding         string // Store encoding for proper decoding
	MIMEType         string // Full MIME type (e.g., image/png)
	ContentID        string // Content-ID for inline assets (e.g., cid: references)
	Inline           bool   // True when the part is meant to be displayed inline
	IsSMIMESignature bool   // True if this attachment is an S/MIME signature
	SMIMEVerified    bool   // True if the S/MIME signature was verified successfully
	IsSMIMEEncrypted bool   // True if the S/MIME content was successfully decrypted
	IsPGPSignature   bool   // True if this attachment is a PGP signature
	PGPVerified      bool   // True if the PGP signature was verified successfully
	IsPGPEncrypted   bool   // True if the PGP content was successfully decrypted
	IsCalendarInvite bool   // True if this attachment is a calendar invite (.ics)
	CalendarEvent    any    // Parsed calendar event (calendar.Event pointer)
}

type Email struct {
	UID          uint32
	From         string
	To           []string
	ReplyTo      []string
	Subject      string
	Body         string
	BodyMIMEType string // mimeTextHTML or mimeTextPlain; empty when unknown (legacy cache rows). Lets the renderer skip markdown→HTML for already-HTML bodies.
	Date         time.Time
	IsRead       bool
	MessageID    string
	InReplyTo    string
	References   []string
	Attachments  []Attachment
	AccountID    string // ID of the account this email belongs to
}

var headerMessageIDRE = regexp.MustCompile(`<[^>]+>`)

// Folder represents an IMAP mailbox/folder.
type Folder struct {
	Name       string
	Delimiter  string
	Unread     uint32
	Attributes []string
}

// formatAddress returns "Name <email>" when a Name is present,
// otherwise just "email".
func formatAddress(addr imap.Address) string {
	email := addr.Addr()
	if addr.Name != "" {
		return envelopeText(addr.Name) + " <" + email + ">"
	}
	return email
}

// envelopeText returns a subject or name of an envelope as UTF-8. Its encoded
// words are decoded already, but raw 8-bit text is still as sent.
func envelopeText(s string) string {
	return charset.Decode([]byte(s), "")
}

func hasSeenFlag(flags []imap.Flag) bool {
	return slices.Contains(flags, imap.FlagSeen)
}

// normalizeGmailAddress canonicalizes a Gmail address by stripping the "+tag"
// subaddress and removing dots from the local part. Gmail treats
// "u.s.e.r+tag@gmail.com" and "user@gmail.com" as the same mailbox.
func normalizeGmailAddress(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at < 0 {
		return addr
	}
	local, domain := addr[:at], addr[at:]
	if plus := strings.Index(local, "+"); plus >= 0 {
		local = local[:plus]
	}
	local = strings.ReplaceAll(local, ".", "")
	return local + domain
}

// addressMatches reports whether candidate matches the configured fetch email.
// For Gmail accounts, subaddressed forms ("local+tag@gmail.com") and dotted
// forms ("l.o.c.a.l@gmail.com") also match.
// fetchEmail must already be lowercased and trimmed.
func addressMatches(candidate, fetchEmail string, account *config.Account) bool {
	candidate = strings.ToLower(strings.TrimSpace(candidate))
	if candidate == "" || fetchEmail == "" {
		return false
	}
	if candidate == fetchEmail {
		return true
	}
	if account != nil && strings.EqualFold(account.ServiceProvider, "gmail") {
		return normalizeGmailAddress(candidate) == normalizeGmailAddress(fetchEmail)
	}
	return false
}

// bareAddress returns the address in "Name <address>". Unlike net/mail it
// accepts the names formatAddress leaves unquoted, such as "Doe, Jane".
func bareAddress(s string) string {
	if i := strings.LastIndex(s, "<"); i >= 0 {
		s = strings.TrimSuffix(strings.TrimSpace(s[i+1:]), ">")
	}
	return strings.TrimSpace(s)
}

// ownAddresses lists the addresses the account is set up with, in lower case.
func ownAddresses(account *config.Account) []string {
	addrs := []string{account.Email, account.FetchEmail, account.SendAsEmail}
	for i, addr := range addrs {
		addrs[i] = strings.ToLower(bareAddress(addr))
	}
	return addrs
}

// IsOwnAddress reports whether addr is an address the account is set up with
// (see addressMatches).
func IsOwnAddress(addr string, account *config.Account) bool {
	return slices.ContainsFunc(ownAddresses(account), func(own string) bool {
		return addressMatches(bareAddress(addr), own, account)
	})
}

// CatchAllAddress returns the address among addrs that mail for a catch-all
// account was sent to, or "". Every address on its domain is taken to be the
// user's, but the ones the account is set up with come first: on a domain
// shared with others, another one may be a colleague's.
func CatchAllAddress(addrs []string, account *config.Account) string {
	if !account.CatchAll {
		return ""
	}
	if i := slices.IndexFunc(addrs, func(addr string) bool { return IsOwnAddress(addr, account) }); i >= 0 {
		return bareAddress(addrs[i])
	}
	owned := ownAddresses(account)
	for _, addr := range addrs {
		addr = bareAddress(addr)
		_, domain, ok := strings.Cut(strings.ToLower(addr), "@")
		if ok && slices.ContainsFunc(owned, func(own string) bool { return strings.HasSuffix(own, "@"+domain) }) {
			return addr
		}
	}
	return ""
}

// deliveryHeadersMatch checks if any of the Delivered-To, X-Forwarded-To, or
// X-Original-To headers contain the given email address. This catches
// auto-forwarded emails where the envelope To/Cc don't match the local account.
func deliveryHeadersMatch(data []byte, fetchEmail string, account *config.Account) bool {
	if len(data) == 0 {
		return false
	}
	// Parse as MIME headers
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(data)))
	headers, err := reader.ReadMIMEHeader()
	if err != nil && len(headers) == 0 {
		return false
	}
	for _, key := range []string{"Delivered-To", "X-Forwarded-To", "X-Original-To"} {
		for _, val := range headers.Values(key) {
			if addressMatches(val, fetchEmail, account) {
				return true
			}
		}
	}
	return false
}

func headerMessageIDs(data []byte, key string) []string {
	if len(data) == 0 {
		return nil
	}
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(data)))
	headers, err := reader.ReadMIMEHeader()
	if err != nil && len(headers) == 0 {
		return nil
	}
	var ids []string
	for _, value := range headers.Values(key) {
		matches := headerMessageIDRE.FindAllString(value, -1)
		if len(matches) == 0 {
			for field := range strings.FieldsSeq(value) {
				ids = append(ids, strings.TrimSpace(field))
			}
			continue
		}
		for _, match := range matches {
			ids = append(ids, strings.TrimSpace(match))
		}
	}
	return ids
}

func firstEnvelopeInReplyTo(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// readRawMessage returns the text of a raw message, its MIME type and its
// attachments. These hold their data but no part ID, since the message may
// have been inside an encrypted one, and the server does not know its parts.
func readRawMessage(raw []byte) (body, mimeType string, atts []Attachment) {
	body, mimeType, parts := backend.ReadMessage(raw)
	atts = backendAttachmentsToFetcher(parts)
	for i := range atts {
		atts[i].PartID = ""
	}
	return body, mimeType, atts
}

// parsePartID converts a string part ID like "1.2.3" to []int{1, 2, 3}.
// Special cases: "TEXT" maps to empty with PartSpecifierText (handled by caller).
func parsePartID(partID string) []int {
	if partID == "" || partID == "TEXT" {
		return nil
	}
	var parts []int
	for s := range strings.SplitSeq(partID, ".") {
		n := 0
		for _, c := range s {
			if c >= '0' && c <= '9' {
				n = n*10 + int(c-'0')
			}
		}
		parts = append(parts, n)
	}
	return parts
}

// getBodyStructureBoundary extracts the boundary parameter from a multipart body structure.
func getBodyStructureBoundary(bs imap.BodyStructure) string {
	if mp, ok := bs.(*imap.BodyStructureMultiPart); ok {
		if mp.Extended != nil && mp.Extended.Params != nil {
			return mp.Extended.Params["boundary"]
		}
	}
	return ""
}

// uidsToUIDSet converts a slice of uint32 UIDs to an imap.UIDSet.
func uidsToUIDSet(uids []uint32) imap.UIDSet {
	var uidSet imap.UIDSet
	for _, uid := range uids {
		uidSet.AddNum(imap.UID(uid))
	}
	return uidSet
}

func connect(account *config.Account) (*imapclient.Client, error) {
	return connectWithOptions(account, nil)
}

// connectContext connects like connect but gives up when ctx is done. A
// connection that completes after that is closed.
func connectContext(ctx context.Context, account *config.Account, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	type result struct {
		c   *imapclient.Client
		err error
	}
	done := make(chan result, 1)
	go func() {
		c, err := connectWithOptions(account, &imapclient.Options{UnilateralDataHandler: handler})
		done <- result{c, err}
	}()
	select {
	case r := <-done:
		return r.c, r.err
	case <-ctx.Done():
		go func() {
			if r := <-done; r.c != nil {
				r.c.Close() //nolint:errcheck,gosec
			}
		}()
		return nil, ctx.Err()
	}
}

// Limits on waiting for a server; tests shorten them.
var (
	dialTimeout  = 30 * time.Second
	replyTimeout = 2 * time.Minute
	// idleReplyTimeout is longer than the 28 minutes after which go-imap
	// sends IDLE again, which the server answers.
	idleReplyTimeout = 30 * time.Minute
)

// deadlineConn fails a read that waits longer than maxWait. go-imap clears the
// read deadline between responses, so a server that stops answering would
// block a command forever.
type deadlineConn struct {
	net.Conn
	maxWait time.Duration
}

func (c deadlineConn) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		t = time.Now().Add(c.maxWait)
	}
	return c.Conn.SetReadDeadline(t)
}

func dial(addr string, maxWait time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", addr, dialTimeout) //nolint:noctx
	if err != nil {
		return nil, err
	}
	return deadlineConn{conn, maxWait}, nil
}

// dialTLS is imapclient.DialTLS over a deadlineConn.
func dialTLS(addr string, maxWait time.Duration, options *imapclient.Options) (*imapclient.Client, error) {
	conn, err := dial(addr, maxWait)
	if err != nil {
		return nil, err
	}
	tlsConfig := options.TLSConfig.Clone()
	tlsConfig.NextProtos = []string{"imap"}
	tlsConn := tls.Client(conn, tlsConfig)
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		conn.Close() //nolint:errcheck,gosec
		return nil, err
	}
	return imapclient.New(tlsConn, options), nil
}

// dialStartTLS is imapclient.DialStartTLS over a deadlineConn.
func dialStartTLS(addr string, maxWait time.Duration, options *imapclient.Options) (*imapclient.Client, error) {
	conn, err := dial(addr, maxWait)
	if err != nil {
		return nil, err
	}
	return imapclient.NewStartTLS(conn, options)
}

func connectWithOptions(account *config.Account, extraOpts *imapclient.Options) (*imapclient.Client, error) {
	imapServer := account.GetIMAPServer()
	imapPort := account.GetIMAPPort()

	if imapServer == "" {
		return nil, fmt.Errorf("unsupported service_provider: %s", account.ServiceProvider)
	}

	addr := fmt.Sprintf("%s:%d", imapServer, imapPort)

	options := &imapclient.Options{
		WordDecoder: charset.WordDecoder,
		TLSConfig: &tls.Config{
			ServerName:         imapServer,
			InsecureSkipVerify: account.Insecure, //nolint:gosec
			MinVersion:         tls.VersionTLS12,
			ClientSessionCache: account.GetClientSessionCache(),
			VerifyConnection: func(cs tls.ConnectionState) error {
				loglevel.Debugf("IMAP TLS connection resumed: %t", cs.DidResume)
				return nil
			},
		},
	}
	if extraOpts != nil {
		options.UnilateralDataHandler = extraOpts.UnilateralDataHandler
		options.DebugWriter = extraOpts.DebugWriter
	}
	if w := getDebugIMAPWriter(); w != nil {
		options.DebugWriter = w
	}
	maxWait := replyTimeout
	if options.UnilateralDataHandler != nil {
		maxWait = idleReplyTimeout
	}

	var c *imapclient.Client
	var err error

	// Port 993 always uses implicit TLS. For all other ports, try STARTTLS
	// first to support local bridges (e.g. Proton Mail Bridge) that serve
	// IMAP on non-standard ports. If STARTTLS fails, fall back to implicit
	// TLS for servers that use non-standard ports for implicit TLS
	// (e.g. GreenMail on port 3993).
	if imapPort == 993 {
		c, err = dialTLS(addr, maxWait, options)
		if err != nil {
			return nil, err
		}
	} else {
		c, err = dialStartTLS(addr, maxWait, options)
		if err != nil {
			// STARTTLS failed; try implicit TLS.
			c, err = dialTLS(addr, maxWait, options)
			if err != nil {
				return nil, err
			}
		}
	}

	if err := c.WaitGreeting(); err != nil {
		c.Close() //nolint:errcheck,gosec
		return nil, err
	}

	// Authenticate using OAuth2 (XOAUTH2) or plain password
	if account.IsOAuth2() {
		token, err := config.GetOAuth2Token(account.Email)
		if err != nil {
			c.Close() //nolint:errcheck,gosec
			return nil, fmt.Errorf("oauth2: %w", err)
		}
		if err := c.Authenticate(newXOAuth2Client(account.Email, token)); err != nil {
			c.Close() //nolint:errcheck,gosec
			return nil, fmt.Errorf("XOAUTH2 %w: %w", errLogin, err)
		}
	} else {
		password := account.ResolvePassword()
		if password == "" {
			c.Close() //nolint:errcheck,gosec
			return nil, fmt.Errorf("no password available for %s: keyring or pass_cmd returned nothing (see https://docs.matcha.email/Features/PassCmd)", account.Email)
		}
		if err := c.Login(account.Email, password).Wait(); err != nil {
			c.Close() //nolint:errcheck,gosec
			return nil, fmt.Errorf("%w: %w", errLogin, err)
		}
	}

	return c, nil
}

func getSentMailbox(account *config.Account) string {
	switch account.ServiceProvider {
	case config.ProviderGmail:
		return "[Gmail]/Sent Mail"
	case "outlook":
		return "Sent Items"
	case "icloud":
		return "Sent Messages"
	default:
		return "Sent"
	}
}

var errNoMailboxWithAttr = errors.New("no mailbox found with attribute")

// usualFolderNames are what servers and mail programs call a special folder,
// in lower case.
var usualFolderNames = map[imap.MailboxAttr][]string{
	imap.MailboxAttrSent:    {"sent", "sent items", "sent messages", "sent mail"},
	imap.MailboxAttrTrash:   {"trash", "deleted items", "deleted messages", "bin"},
	imap.MailboxAttrArchive: {"archive", "archives"},
}

// getMailboxByAttr finds the mailbox the server marks with the given IMAP
// attribute (e.g., \All, \Sent, \Trash) or, when it marks none, the one called
// fallback or by another usual name. An error comes with a guess, which for
// errNoMailboxWithAttr is the name to create the mailbox with.
func getMailboxByAttr(c *imapclient.Client, attr imap.MailboxAttr, fallback string) (string, error) {
	var opts *imap.ListOptions
	if caps := c.Caps(); caps.Has(imap.CapSpecialUse) && caps.Has(imap.CapListExtended) {
		// A server may leave the marks out when they are not asked for.
		opts = &imap.ListOptions{ReturnSpecialUse: true}
	}
	listCmd := c.List("", "*", opts)
	defer listCmd.Close() //nolint:errcheck

	var foundMailbox string
	named := make(map[string]string) // by lower case name
	for {
		data := listCmd.Next()
		if data == nil {
			break
		}
		if !canOpen(data) {
			continue
		}
		if slices.Contains(data.Attrs, attr) || (foundMailbox == "" && data.Mailbox == fallback) {
			foundMailbox = data.Mailbox
		}
		// A folder deeper down may be another user's, or the "Archive" of one
		// project. INBOX and "[Google Mail]" hold the user's own.
		parent, name, nested := strings.CutLast(data.Mailbox, string(data.Delim))
		if !nested {
			named[strings.ToLower(data.Mailbox)] = data.Mailbox
		} else if name = strings.ToLower(name); named[name] == "" && (strings.EqualFold(parent, "INBOX") || strings.HasPrefix(parent, "[")) {
			named[name] = data.Mailbox
		}
	}

	if err := listCmd.Close(); err != nil {
		return fallback, err
	}

	if foundMailbox != "" {
		return foundMailbox, nil
	}
	for _, name := range usualFolderNames[attr] {
		if mailbox, ok := named[name]; ok {
			return mailbox, nil
		}
	}
	return personalPrefix(c) + fallback, fmt.Errorf("%w %s", errNoMailboxWithAttr, attr)
}

// canOpen reports whether a listed folder can be opened. Some, such as
// "[Gmail]", only hold other folders.
func canOpen(data *imap.ListData) bool {
	return !slices.Contains(data.Attrs, imap.MailboxAttrNoSelect) && !slices.Contains(data.Attrs, imap.MailboxAttrNonExistent)
}

// personalPrefix returns what the names of the user's own folders start with
// on this server, such as "INBOX."; mostly nothing.
func personalPrefix(c *imapclient.Client) string {
	if !c.Caps().Has(imap.CapNamespace) {
		return ""
	}
	ns, err := c.Namespace().Wait()
	if err != nil || len(ns.Personal) == 0 {
		return ""
	}
	return ns.Personal[0].Prefix
}

func buildDeliveryHeaderSection() *imap.FetchItemBodySection {
	return &imap.FetchItemBodySection{
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"Delivered-To", "X-Forwarded-To", "X-Original-To", "References"},
		Peek:         true,
	}
}

func determineFetchEmail(account *config.Account) string {
	fetchEmail := strings.ToLower(strings.TrimSpace(account.FetchEmail))
	if fetchEmail == "" {
		fetchEmail = strings.ToLower(strings.TrimSpace(account.Email))
	}
	return fetchEmail
}

func determineChunkSize(limit uint32) uint32 {
	chunkSize := uint32(1000)
	if limit != 0 && limit < chunkSize {
		chunkSize = limit
	}
	return chunkSize
}

func trimEmailsToLimit(emails []Email, limit uint32) []Email {
	if limit != 0 && len(emails) > int(limit) {
		return emails[:limit]
	}
	return emails
}

func fetchIMAPEmails(account *config.Account, mailbox string, limit, offset uint32) ([]Email, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()

	selectData, err := c.Select(mailbox, nil).Wait()
	if err != nil {
		return nil, err
	}
	emails, _, err := fetchSelectedEmails(&c, account, mailbox, selectData.NumMessages, limit, offset)
	return emails, err
}

// headerFilter turns fetched header messages into Emails for one account,
// leaving out mail addressed to another address of a shared mailbox.
type headerFilter struct {
	account       *config.Account
	fetchEmail    string
	isSentMailbox bool
	section       *imap.FetchItemBodySection
}

func newHeaderFilter(c *imapclient.Client, account *config.Account, mailbox string) *headerFilter {
	sentMailbox, err := getMailboxByAttr(c, imap.MailboxAttrSent, getSentMailbox(account))
	if err != nil {
		sentMailbox = getSentMailbox(account)
	}
	return &headerFilter{
		account:       account,
		fetchEmail:    determineFetchEmail(account),
		isSentMailbox: mailbox == sentMailbox,
		section:       buildDeliveryHeaderSection(),
	}
}

func (f *headerFilter) fetchOptions() *imap.FetchOptions {
	return &imap.FetchOptions{
		Envelope:    true,
		UID:         true,
		Flags:       true,
		BodySection: []*imap.FetchItemBodySection{f.section},
	}
}

// build returns the emails kept for the account and the UIDs left out. Mail
// another program flagged \Deleted is in neither: once the flag is gone, the
// next sync must take it for new.
func (f *headerFilter) build(msgs []*imapclient.FetchMessageBuffer) (kept []Email, skipped []uint32) {
	msgs = slices.DeleteFunc(msgs, func(msg *imapclient.FetchMessageBuffer) bool {
		return slices.Contains(msg.Flags, imap.FlagDeleted)
	})
	kept = filterAndBuildBatchEmails(msgs, f.fetchEmail, f.account, f.isSentMailbox, f.section)
	keptUIDs := make(map[uint32]struct{}, len(kept))
	for _, e := range kept {
		keptUIDs[e.UID] = struct{}{}
	}
	for _, msg := range msgs {
		if _, ok := keptUIDs[uint32(msg.UID)]; !ok {
			skipped = append(skipped, uint32(msg.UID))
		}
	}
	return kept, skipped
}

// fetchSelectedEmails fetches headers of the selected mailbox newest first,
// in chunks. It also returns the UIDs fetched but left out by the filter.
func fetchSelectedEmails(c **imapclient.Client, account *config.Account, mailbox string, numMessages, limit, offset uint32) ([]Email, []uint32, error) {
	if numMessages == 0 || numMessages <= offset {
		return []Email{}, nil, nil
	}

	cursor := numMessages - offset
	filter := newHeaderFilter(*c, account, mailbox)
	chunkSize := determineChunkSize(limit)
	fetchAll := limit == 0

	var allEmails []Email
	var allSkipped []uint32
	for (fetchAll || len(allEmails) < int(limit)) && cursor > 0 {
		from := uint32(1)
		if cursor > chunkSize {
			from = cursor - chunkSize + 1
		}

		var seqset imap.SeqSet
		seqset.AddRange(from, cursor)

		batchMsgs, err := fetchEnvelopes(c, account, mailbox, seqset, filter.fetchOptions())
		if err != nil {
			return nil, nil, err
		}

		batchEmails, skipped := filter.build(batchMsgs)

		// Sort batch Newest -> Oldest by UID desc
		sort.Slice(batchEmails, func(i, j int) bool {
			return batchEmails[i].UID > batchEmails[j].UID
		})

		allEmails = append(allEmails, batchEmails...)
		allSkipped = append(allSkipped, skipped...)
		cursor = from - 1
	}

	return trimEmailsToLimit(allEmails, limit), allSkipped, nil
}

func filterAndBuildBatchEmails(batchMsgs []*imapclient.FetchMessageBuffer, fetchEmail string, account *config.Account, isSentMailbox bool, deliveryHeaderSection *imap.FetchItemBodySection) []Email {
	var batchEmails []Email
	for _, msg := range batchMsgs {
		if msg.Envelope == nil {
			continue
		}

		var fromAddr string
		if len(msg.Envelope.From) > 0 {
			fromAddr = formatAddress(msg.Envelope.From[0])
		}

		var toAddrList []string
		for _, addr := range msg.Envelope.To {
			toAddrList = append(toAddrList, addr.Addr())
		}
		for _, addr := range msg.Envelope.Cc {
			toAddrList = append(toAddrList, addr.Addr())
		}

		var replyToAddrList []string
		for _, addr := range msg.Envelope.ReplyTo {
			replyToAddrList = append(replyToAddrList, addr.Addr())
		}

		if !messageMatchesAccount(msg, toAddrList, fetchEmail, account, isSentMailbox, deliveryHeaderSection) {
			continue
		}

		headerData := msg.FindBodySection(deliveryHeaderSection)
		batchEmails = append(batchEmails, Email{
			UID:        uint32(msg.UID),
			From:       fromAddr,
			To:         toAddrList,
			ReplyTo:    replyToAddrList,
			Subject:    envelopeText(msg.Envelope.Subject),
			Date:       msg.Envelope.Date,
			IsRead:     hasSeenFlag(msg.Flags),
			MessageID:  msg.Envelope.MessageID,
			InReplyTo:  firstEnvelopeInReplyTo(msg.Envelope.InReplyTo),
			References: headerMessageIDs(headerData, "References"),
			AccountID:  account.ID,
		})
	}
	return batchEmails
}

// messageMatchesAccount reports whether the account lists the message. It
// lists its whole mailbox, as the headers of mail to a list, to an alias or in
// Bcc need not name its address. Accounts that share a mailbox each list the
// mail for their own address, and the first one also what is for none of them.
func messageMatchesAccount(msg *imapclient.FetchMessageBuffer, toAddrList []string, fetchEmail string, account *config.Account, isSentMailbox bool, deliveryHeaderSection *imap.FetchItemBodySection) bool {
	if account.CatchAll || account.SharesMailbox == "" {
		return true
	}
	isFor := func(address string) bool {
		if isSentMailbox {
			return len(msg.Envelope.From) > 0 && addressMatches(msg.Envelope.From[0].Addr(), address, account)
		}
		for _, r := range toAddrList {
			if addressMatches(r, address, account) {
				return true
			}
		}
		return deliveryHeadersMatch(msg.FindBodySection(deliveryHeaderSection), address, account)
	}
	if isFor(fetchEmail) || isSentMailbox && isFor(strings.ToLower(account.GetSendAsEmail())) {
		return true
	}
	if !account.ListsRest {
		return false
	}
	for other := range strings.SplitSeq(strings.ToLower(account.SharesMailbox), ",") {
		if isFor(strings.TrimSpace(other)) {
			return false
		}
	}
	return true
}

func FetchMailboxEmails(account *config.Account, mailbox string, limit, offset uint32) ([]Email, error) {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return nil, err
		}
		defer p.Close() //nolint:errcheck
		emails, err := p.FetchEmails(context.Background(), mailbox, limit, offset)
		if err != nil {
			return nil, err
		}
		return backendEmailsToFetcher(emails), nil
	}

	return fetchIMAPEmails(account, mailbox, limit, offset)
}

// errTextNotSent is returned when the server lists a text for an email but
// does not send it.
var errTextNotSent = errors.New("the server did not send the text of this email")

// FetchEmailBodyFromMailbox returns the chosen body, its MIME type
// (mimeTextHTML or mimeTextPlain; empty if it could not be resolved), the
// parsed attachments, and any error. The MIME type lets the renderer
// skip the markdown→HTML pre-pass for already-HTML bodies. A body that is
// empty without an error means that the email has no text.
//
// Message parsing runs on untrusted input, so a panic anywhere below
// (MIME, S/MIME, PGP decoders) is converted into an error instead of
// crashing the caller (a Bubble Tea command or a daemon handler).
func FetchEmailBodyFromMailbox(account *config.Account, mailbox string, uid uint32) (body, mimeType string, atts []Attachment, err error) {
	defer func() {
		if r := recover(); r != nil {
			body, mimeType, atts = "", "", nil
			err = fmt.Errorf("could not parse message %d: %v", uid, r)
		}
	}()
	// An email without a text is not suspicious, but one whose text is listed
	// and does not come is: the server may send it when asked again.
	for range 3 {
		body, mimeType, atts, err = fetchEmailBodyFromMailbox(account, mailbox, uid, false)
		if !errors.Is(err, errTextNotSent) {
			break
		}
	}
	return body, mimeType, atts, err
}

// fetchEmailBodyFromMailbox returns ErrNotPrefetched if prefetch is set and
// canPrefetch leaves the email out.
func fetchEmailBodyFromMailbox(account *config.Account, mailbox string, uid uint32, prefetch bool) (string, string, []Attachment, error) { //nolint:gocyclo
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return "", "", nil, err
		}
		defer p.Close() //nolint:errcheck
		body, mimeType, atts, err := p.FetchEmailBody(context.Background(), mailbox, uid)
		if err != nil {
			return "", "", nil, err
		}
		return body, mimeType, backendAttachmentsToFetcher(atts), nil
	}

	c, err := connect(account)
	if err != nil {
		return "", "", nil, err
	}
	defer c.Close() //nolint:errcheck

	if _, err := c.Select(mailbox, nil).Wait(); err != nil {
		return "", "", nil, err
	}

	uidSet := imap.UIDSetNum(imap.UID(uid))

	// fetched holds parts as they were sent, by their ID. The empty ID stands
	// for the whole message.
	fetched := make(map[string][]byte)
	fetchParts := func(partIDs ...string) error {
		sections := make([]*imap.FetchItemBodySection, len(partIDs))
		for i, partID := range partIDs {
			sections[i] = &imap.FetchItemBodySection{Part: parsePartID(partID), Peek: true}
		}
		msgs, err := c.Fetch(uidSet, &imap.FetchOptions{BodySection: sections}).Collect()
		if err != nil || len(msgs) == 0 {
			return err
		}
		for i, partID := range partIDs {
			if data := msgs[0].FindBodySection(sections[i]); data != nil {
				fetched[partID] = data
			}
		}
		return nil
	}

	// fetchPart returns a part as it was sent, or nil if the server left it out.
	fetchPart := func(partID string) ([]byte, error) {
		if _, ok := fetched[partID]; !ok {
			if err := fetchParts(partID); err != nil {
				return nil, err
			}
		}
		return fetched[partID], nil
	}

	// fetchAhead fetches parts together. If the server refuses that or leaves
	// some out, fetchPart gets them one by one.
	fetchAhead := func(partIDs []string) {
		for ids := range slices.Chunk(partIDs, maxPartsPerFetch) {
			if err := fetchParts(ids...); err != nil {
				loglevel.Debugf("fetcher: fetching %d parts together: %v", len(ids), err)
			}
		}
	}

	fetchWholeMessage := func() ([]byte, error) {
		raw, err := fetchPart("")
		if err == nil && raw == nil {
			err = errors.New("could not fetch whole message")
		}
		return raw, err
	}

	fetchInlinePart := func(partID, encoding string) ([]byte, error) {
		rawBytes, err := fetchPart(partID)
		if err != nil {
			return nil, err
		}
		if rawBytes == nil {
			return nil, fmt.Errorf("could not get inline part body %s", partID)
		}
		return backend.DecodePart(rawBytes, encoding), nil
	}

	// The sender comes from the From header, not ENVELOPE: iCloud can send
	// envelopes go-imap cannot parse, which drops the connection (#1797).
	fromSection := &imap.FetchItemBodySection{
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"From"},
		Peek:         true,
	}
	fetchCmd := c.Fetch(uidSet, &imap.FetchOptions{
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection:   []*imap.FetchItemBodySection{fromSection},
	})
	bsMsgs, err := fetchCmd.Collect()
	if err != nil {
		if prefetch {
			return "", "", nil, err // the raw message can be large, or signed
		}
		rawBytes, rawErr := FetchRawMessageFromMailbox(account, mailbox, uid)
		if rawErr != nil {
			return "", "", nil, fmt.Errorf("body structure fetch failed: %w; raw fetch also failed: %w", err, rawErr)
		}
		body, mimeType, atts := readRawMessage(rawBytes)
		return body, mimeType, atts, nil
	}

	if len(bsMsgs) == 0 || bsMsgs[0].BodyStructure == nil {
		return "", "", nil, fmt.Errorf("no message or body structure found with UID %d", uid)
	}

	msg := bsMsgs[0]
	if prefetch && !canPrefetch(msg.BodyStructure) {
		return "", "", nil, ErrNotPrefetched
	}

	var senderEmail string
	if from := envelopeFromHeader(msg.FindBodySection(fromSection)).From; len(from) > 0 {
		senderEmail = from[0].Addr()
	}

	var attachments []Attachment
	var extractedBody string // Used if we intercept and decrypt a payload
	// MIME type of extractedBody. Set alongside every assignment to extractedBody
	// so the renderer can skip the markdown→HTML pre-pass for HTML payloads while
	// still letting markdown error messages render formatted.
	var extractedBodyMIMEType string

	// Handle multipart/digest (e.g. Mailman MIME digests) by parsing the
	// full raw message with a real MIME reader. The BodyStructure walk below
	// does not descend into the message/rfc822 parts of a digest, so it
	// would only ever find the outer text/plain (the digest masthead).
	isDigest := false
	msg.BodyStructure.Walk(func(path []int, part imap.BodyStructure) bool {
		if mp, ok := part.(*imap.BodyStructureMultiPart); ok &&
			strings.EqualFold(mp.Subtype, "digest") {
			isDigest = true
			return false
		}
		return true
	})

	if isDigest {
		if raw, err := fetchWholeMessage(); err == nil {
			if body, atts, ok := parseDigest(raw); ok {
				return body, mimeTextPlain, atts, nil
			}
		}
		loglevel.Debugf("fetcher: multipart/digest detected but parseDigest found no messages; falling back")
	}

	parts := backend.Parts(msg.BodyStructure)
	hasText := slices.ContainsFunc(parts, func(p backend.Part) bool { return p.Text })
	isPGPMessage := slices.ContainsFunc(parts, func(p backend.Part) bool { return p.MIMEType == "application/pgp-encrypted" })

	fetchAhead(partsToOpen(parts))
	body, bodyMIMEType, bodyErr := backend.Text(parts, func(p backend.Part) ([]byte, error) {
		data, err := fetchPart(p.ID)
		if err == nil && len(data) == 0 && p.Size > 0 {
			err = errTextNotSent // the email would look as if it had no text
		}
		return data, err
	})
	shown := backend.ShownParts(parts, body)
	var images []string
	for _, p := range parts {
		if _, ok := fetched[p.ID]; !ok && isImage(p) && shown[p.ID] {
			images = append(images, p.ID)
		}
	}
	fetchAhead(images)

	checkPart := func(part backend.Part) {
		partID, filename, mimeType, contentID := part.ID, part.Filename, part.MIMEType, part.ContentID
		isInline := part.Disposition == "inline" || shown[partID]

		// === S/MIME ENCRYPTION AND OPAQUE VERIFICATION ===
		if isSMIMEMessage(part) {
			data, err := fetchInlinePart(partID, part.Encoding)
			if err != nil && partID == "1" {
				// Fallback for single-part messages where PEEK[1] fails
				data, err = fetchInlinePart("TEXT", part.Encoding)
			}

			if err != nil {
				extractedBody = fmt.Sprintf("**S/MIME Error:** Failed to fetch encrypted part from IMAP server: %v\n", err)
				extractedBodyMIMEType = mimeTextPlain
			} else {
				// parseSMIMEPayload also retries with a manual base64 decode for
				// servers that drop the transfer-encoding header, and never panics
				// on malformed (attacker-controlled) payloads.
				p7, p7Raw, parseErr := parseSMIMEPayload(data)

				if parseErr != nil {
					extractedBody = fmt.Sprintf("**S/MIME Error:** Failed to parse PKCS7 payload: %v\n", parseErr)
					extractedBodyMIMEType = mimeTextPlain
				} else {
					var innerBytes []byte
					isEncrypted, isOpaqueSigned, smimeTrusted := false, false, false
					decryptionErr := ""

					// 1. Try to Decrypt
					if account.SMIMECert != "" && account.SMIMEKey != "" {
						cData, err1 := os.ReadFile(account.SMIMECert)
						kData, err2 := os.ReadFile(account.SMIMEKey)
						if err1 != nil || err2 != nil {
							decryptionErr = fmt.Sprintf("Failed to read cert/key files. Cert: %v, Key: %v", err1, err2)
						} else {
							cBlock, _ := pem.Decode(cData)
							kBlock, _ := pem.Decode(kData)
							if cBlock == nil || kBlock == nil {
								decryptionErr = "Failed to decode PEM blocks from cert/key files."
							} else {
								cert, err3 := x509.ParseCertificate(cBlock.Bytes)
								var privKey any
								var err4 error
								if key, err := x509.ParsePKCS8PrivateKey(kBlock.Bytes); err == nil {
									privKey = key
								} else if key, err := x509.ParsePKCS1PrivateKey(kBlock.Bytes); err == nil {
									privKey = key
								} else if key, err := x509.ParseECPrivateKey(kBlock.Bytes); err == nil {
									privKey = key
								} else {
									err4 = errors.New("unsupported private key format")
								}

								if err3 != nil || err4 != nil {
									decryptionErr = fmt.Sprintf("Failed to parse cert/key. Cert: %v, Key: %v", err3, err4)
								} else {
									dec, err := safePKCS7Decrypt(p7, p7Raw, cert, privKey)
									if err == nil {
										innerBytes = dec
										isEncrypted = true
										// Outlook signs a message before it encrypts it.
										if inner := backend.ParseMessage(dec); len(inner) == 1 && isSMIMEMessage(inner[0]) {
											if signed, _, err := parseSMIMEPayload(inner[0].Content()); err == nil {
												p7 = signed
											}
										}
									} else {
										decryptionErr = fmt.Sprintf("PKCS7 Decrypt failed: %v", err)
									}
								}
							}
						}
					} else {
						// Only set error if it actually is enveloped data (encrypted)
						// If it's just opaque signed, we shouldn't error out.
						decryptionErr = "S/MIME Cert or Key path is missing in settings."
					}

					// 2. Check if it's an opaque signature
					if len(p7.Signers) > 0 {
						isOpaqueSigned = true
						innerBytes = p7.Content
						decryptionErr = "" // Clear encryption error because it wasn't encrypted to begin with
						roots, _ := x509.SystemCertPool()
						if roots == nil {
							roots = x509.NewCertPool()
						}
						if err := safePKCS7VerifyWithChain(p7, roots); err == nil {
							smimeTrusted = true
						}
					}

					// 3. Parse Inner MIME payload
					if len(innerBytes) > 0 {
						body, bodyMIMEType, atts := readRawMessage(innerBytes)
						if extractedBody == "" {
							extractedBody, extractedBodyMIMEType = body, bodyMIMEType
						}
						attachments = append(attachments, atts...)
						attachments = append(attachments, Attachment{
							Filename:         "smime-status.internal",
							IsSMIMESignature: isOpaqueSigned,
							SMIMEVerified:    smimeTrusted,
							IsSMIMEEncrypted: isEncrypted,
						})
						return // Stop checking IMAP structure, we hijacked it
					}
					extractedBody = fmt.Sprintf("**S/MIME Decryption Failed:** %s\n", decryptionErr)
					extractedBodyMIMEType = mimeTextPlain
				}
			}
		}

		// === S/MIME DETACHED SIGNATURE VERIFICATION ===
		if isSMIMESignature(part) {
			att := Attachment{
				Filename:         filename,
				PartID:           partID,
				Encoding:         part.Encoding,
				MIMEType:         mimeType,
				ContentID:        contentID,
				Inline:           isInline,
				IsSMIMESignature: true,
			}
			if data, err := fetchInlinePart(partID, part.Encoding); err == nil {
				att.Data = data
				p7, err := safePKCS7Parse(data)
				if err == nil {
					boundary := getBodyStructureBoundary(msg.BodyStructure)
					if boundary != "" {
						rawEmail, err := fetchWholeMessage()
						if err == nil {
							fullBoundary := []byte("--" + boundary)
							firstIdx := bytes.Index(rawEmail, fullBoundary)
							if firstIdx != -1 {
								startIdx := firstIdx + len(fullBoundary)
								if startIdx < len(rawEmail) && rawEmail[startIdx] == '\r' {
									startIdx++
								}
								if startIdx < len(rawEmail) && rawEmail[startIdx] == '\n' {
									startIdx++
								}
								secondIdx := bytes.Index(rawEmail[startIdx:], fullBoundary)
								if secondIdx != -1 {
									endIdx := startIdx + secondIdx
									if endIdx > 0 && rawEmail[endIdx-1] == '\n' {
										endIdx--
									}
									if endIdx > 0 && rawEmail[endIdx-1] == '\r' {
										endIdx--
									}
									signedData := rawEmail[startIdx:endIdx]
									canonical := bytes.ReplaceAll(signedData, []byte("\r\n"), []byte("\n"))
									canonical = bytes.ReplaceAll(canonical, []byte("\n"), []byte("\r\n"))

									roots, _ := x509.SystemCertPool()
									if roots == nil {
										roots = x509.NewCertPool()
									}

									p7.Content = canonical
									if err := safePKCS7VerifyWithChain(p7, roots); err == nil {
										att.SMIMEVerified = true
									} else {
										p7.Content = append(canonical, '\r', '\n') //nolint:gocritic
										if err := safePKCS7VerifyWithChain(p7, roots); err == nil {
											att.SMIMEVerified = true
										} else {
											p7.Content = bytes.TrimRight(canonical, "\r\n")
											if err := safePKCS7VerifyWithChain(p7, roots); err == nil {
												att.SMIMEVerified = true
											}
										}
									}
								}
							}
						}
					}
				}
			}
			attachments = append(attachments, att)
		}

		// === PGP ENCRYPTED MESSAGE DETECTION ===
		// PGP encrypted messages have two parts: version info and encrypted data.
		// We handle decryption when we find the encrypted data part (application/octet-stream).
		// Skip the version info part (application/pgp-encrypted) and continue processing.
		if isPossiblePGPData(part) {
			// This might be PGP encrypted data
			loglevel.Debugf("pgp: fetching part %s (encoding=%s, mime=%s)", partID, part.Encoding, mimeType)
			data, err := fetchInlinePart(partID, part.Encoding)
			loglevel.Debugf("pgp: fetchInlinePart returned len=%d err=%v", len(data), err)
			if err == nil && bytes.Contains(data, []byte("-----BEGIN PGP MESSAGE-----")) {
				// This is PGP encrypted content
				loglevel.Debugf("pgp: decrypting part %s", partID)
				decrypted, decErr := decryptPGPMessage(data, account)
				loglevel.Debugf("pgp: decryptPGPMessage returned len=%d decErr=%v", len(decrypted), decErr)
				switch {
				case hasText && !isPGPMessage && !hasContentType(decrypted):
					// An encrypted file, so the text stays and the file is listed
				case decErr == nil:
					body, bodyMIMEType, atts := readRawMessage(decrypted)
					if body == "" && len(atts) == 0 {
						body, bodyMIMEType = strings.TrimSpace(string(decrypted)), mimeTextPlain
					}
					if extractedBody == "" {
						extractedBody, extractedBodyMIMEType = body, bodyMIMEType
					}
					attachments = append(attachments, atts...)
					attachments = append(attachments, Attachment{
						Filename:       "pgp-status.internal",
						IsPGPEncrypted: true,
						PGPVerified:    true,
					})
					return // What was inside is listed instead
				case !errors.Is(decErr, errPGPKeyNotConfigured):
					extractedBody = fmt.Sprintf("**PGP Decryption Failed:** %s\n", decErr)
					extractedBodyMIMEType = mimeTextPlain
				default:
					extractedBody = "**PGP Encrypted:** Key not configured\n"
					extractedBodyMIMEType = mimeTextPlain
				}
				part.Filename = cmp.Or(filename, "encrypted.asc")
			}
		}

		// === PGP DETACHED SIGNATURE VERIFICATION ===
		if isPGPSignature(part) { //nolint:gocritic
			att := Attachment{
				Filename:       filename,
				PartID:         partID,
				Encoding:       part.Encoding,
				MIMEType:       mimeType,
				ContentID:      contentID,
				Inline:         isInline,
				IsPGPSignature: true,
			}

			if data, err := fetchInlinePart(partID, part.Encoding); err == nil {
				att.Data = data

				// Try to verify the signature
				boundary := getBodyStructureBoundary(msg.BodyStructure)
				if boundary != "" {
					rawEmail, err := fetchWholeMessage()
					if err == nil {
						// Extract signed content (similar to S/MIME)
						fullBoundary := []byte("--" + boundary)
						firstIdx := bytes.Index(rawEmail, fullBoundary)
						if firstIdx != -1 {
							startIdx := firstIdx + len(fullBoundary)
							if startIdx < len(rawEmail) && rawEmail[startIdx] == '\r' {
								startIdx++
							}
							if startIdx < len(rawEmail) && rawEmail[startIdx] == '\n' {
								startIdx++
							}
							secondIdx := bytes.Index(rawEmail[startIdx:], fullBoundary)
							if secondIdx != -1 {
								endIdx := startIdx + secondIdx
								if endIdx > 0 && rawEmail[endIdx-1] == '\n' {
									endIdx--
								}
								if endIdx > 0 && rawEmail[endIdx-1] == '\r' {
									endIdx--
								}
								signedData := rawEmail[startIdx:endIdx]

								// Verify PGP signature
								verified := verifyPGPSignature(signedData, data, account, senderEmail)
								att.PGPVerified = verified
							}
						}
					}
				}
			}
			attachments = append(attachments, att)
		} else if isCalendarInvite(part) {
			// === CALENDAR INVITE DETECTION ===
			att := Attachment{
				Filename:         part.Name(),
				PartID:           partID,
				Encoding:         part.Encoding,
				MIMEType:         mimeType,
				IsCalendarInvite: true,
			}

			// Fetch and parse calendar data
			if data, err := fetchInlinePart(partID, part.Encoding); err == nil {
				att.Data = data
				// Parse will be done lazily in calendar package when needed
			}
			attachments = append(attachments, att)
		} else if part.Attachment {
			att := Attachment{
				Filename:  part.Name(),
				PartID:    partID,
				Encoding:  part.Encoding, // Store encoding for proper decoding
				MIMEType:  mimeType,
				ContentID: contentID,
				Inline:    isInline,
			}
			// Other images are only fetched on demand, like any file.
			if isImage(part) && (fetched[partID] != nil || shown[partID]) {
				if data, err := fetchInlinePart(partID, part.Encoding); err == nil {
					att.Data = data
				}
			}
			attachments = append(attachments, att)
		}
	}

	for _, part := range parts {
		checkPart(part)
	}

	// If we hijacked and decrypted the body, return it immediately
	if extractedBodyMIMEType != "" {
		return extractedBody, extractedBodyMIMEType, attachments, nil
	}

	if os.Getenv("DEBUG_KITTY_IMAGES") != "" {
		msg := fmt.Sprintf("[kitty-img] body selection %+v\n", parts)
		log.Print(msg)
		if path := os.Getenv("DEBUG_KITTY_LOG"); path != "" {
			// Use a closure with defer so a panic between open and
			// WriteString doesn't leak the file descriptor (#894).
			func() {
				f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
				if err != nil {
					return
				}
				defer f.Close() //nolint:errcheck
				_, _ = f.WriteString(msg)
			}()
		}
	}
	if bodyErr != nil {
		return "", "", nil, bodyErr
	}
	return body, bodyMIMEType, attachments, nil
}

const (
	// maxPartsPerFetch keeps a FETCH below the 1000 bytes that RFC 2683
	// recommends for a command.
	maxPartsPerFetch = 50
	// maxImagesAhead limits, in encoded bytes, the images that are fetched
	// before it is known whether the text shows them.
	maxImagesAhead = 1 << 20
)

// partsToOpen returns the IDs of the parts to fetch for opening a message.
// Files that are only offered for download are not among them.
func partsToOpen(parts []backend.Part) []string {
	var ids []string
	isHTML := slices.ContainsFunc(parts, func(p backend.Part) bool { return p.Text && p.MIMEType == mimeTextHTML })
	isSigned := false
	imagesLeft := uint32(maxImagesAhead)
	for _, p := range parts {
		switch {
		case isSMIMESignature(p), isPGPSignature(p):
			isSigned = true
		case p.Text, isSMIMEMessage(p), isPossiblePGPData(p), isCalendarInvite(p):
		case isHTML && isImage(p) && p.ContentID != "" && p.Disposition != "attachment" && p.Size <= imagesLeft:
			imagesLeft -= p.Size
		default:
			continue
		}
		ids = append(ids, p.ID)
	}
	if isSigned {
		ids = append(ids, "") // the whole message, to check the signature
	}
	return ids
}

// isPossiblePGPData detects the encrypted data part of a PGP message.
// Match: filename ends with .asc, OR anonymous application/octet-stream (RFC 3156
// encrypted data part has no filename). The previous "7bit" encoding check was
// dropped because IMAP servers return "7BIT" (uppercase) while the default for
// nil encoding in go-imap is "7bit" (lowercase) — the mismatch silently blocked
// all decryption attempts.
func isPossiblePGPData(p backend.Part) bool {
	return p.MIMEType != "application/pgp-keys" && // an attached public key
		(strings.Contains(strings.ToLower(p.Filename), ".asc") || p.MIMEType == "application/octet-stream" && p.Filename == "")
}

func isPGPSignature(p backend.Part) bool {
	return p.Filename == "signature.asc" || p.MIMEType == "application/pgp-signature"
}

func isCalendarInvite(p backend.Part) bool {
	return p.MIMEType == "text/calendar" || strings.HasSuffix(strings.ToLower(p.Filename), ".ics")
}

func isImage(p backend.Part) bool {
	return strings.HasPrefix(p.MIMEType, "image/")
}

func FetchAttachmentFromMailbox(account *config.Account, mailbox string, uid uint32, partID string, encoding string) ([]byte, error) {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return nil, err
		}
		defer p.Close() //nolint:errcheck
		return p.FetchAttachment(context.Background(), mailbox, uid, partID, encoding)
	}
	if partID == "" {
		return nil, errors.New("attachment has no part ID") // that would fetch the whole message
	}

	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	if _, err := c.Select(mailbox, nil).Wait(); err != nil {
		return nil, err
	}

	uidSet := imap.UIDSetNum(imap.UID(uid))
	part := parsePartID(partID)
	section := &imap.FetchItemBodySection{
		Part: part,
		Peek: true,
	}

	fetchCmd := c.Fetch(uidSet, &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{section},
	})
	msgs, err := fetchCmd.Collect()
	if err != nil {
		return nil, err
	}

	if len(msgs) == 0 {
		return nil, fmt.Errorf("could not fetch attachment")
	}

	rawBytes := msgs[0].FindBodySection(section)
	if rawBytes == nil {
		return nil, fmt.Errorf("could not get attachment body")
	}

	return backend.DecodePart(rawBytes, encoding), nil
}

// accountSlots holds one single-slot channel per account, the lock withIMAP
// takes. A channel rather than a mutex so waiting can be cut short by ctx.
var accountSlots = struct {
	sync.Mutex
	slots map[string]chan struct{}
}{slots: map[string]chan struct{}{}}

func accountSlot(account *config.Account) chan struct{} {
	key := accountKey(account)
	accountSlots.Lock()
	defer accountSlots.Unlock()
	slot, ok := accountSlots.slots[key]
	if !ok {
		slot = make(chan struct{}, 1)
		accountSlots.slots[key] = slot
	}
	return slot
}

// accountKey identifies an account's server and login, so it changes when
// either does.
func accountKey(account *config.Account) string {
	return strings.Join([]string{account.ID, account.GetIMAPServer(), strconv.Itoa(account.GetIMAPPort()), account.Email}, "\x00")
}

// actionTimeout limits one action on the server; tests shorten it.
var actionTimeout = time.Minute

// withIMAP connects and runs fn on the connection. The connection is closed
// when ctx is done or after actionTimeout, so a server that stops answering
// cannot block fn; the error then wraps that of the context.
//
// Actions of one account run one at a time, so they cannot use up the
// server's per-account connection limit. The time an action waits for its
// turn is not part of its actionTimeout, or the last of many quick deletes
// would fail before it started; it only gives up when ctx is done. fn must
// not call withIMAP for the same account.
func withIMAP(ctx context.Context, account *config.Account, fn func(c *imapclient.Client) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	slot := accountSlot(account)
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, actionTimeout)
		defer cancel()
	case <-ctx.Done():
		return ctx.Err()
	}
	c, err := connectContext(ctx, account, nil)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() }) //nolint:errcheck,gosec
	defer c.Close()                                      //nolint:errcheck
	defer stop()

	if err := fn(c); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
			return fmt.Errorf("%w: %w", ctxErr, err)
		}
		return err
	}
	return nil
}

func moveEmail(ctx context.Context, account *config.Account, uid uint32, sourceMailbox, destMailbox string) error {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		return p.MoveEmail(ctx, uid, sourceMailbox, destMailbox)
	}

	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(sourceMailbox, nil).Wait(); err != nil {
			return err
		}
		return moveUIDSet(c, imap.UIDSetNum(imap.UID(uid)), destMailbox)
	})
}

// MarkEmailsAsReadInMailbox sets \Seen on all uids over one connection.
func MarkEmailsAsReadInMailbox(ctx context.Context, account *config.Account, mailbox string, uids []uint32) error {
	return setSeen(ctx, account, mailbox, uids, true)
}

// MarkEmailsAsUnreadInMailbox clears \Seen on all uids over one connection.
func MarkEmailsAsUnreadInMailbox(ctx context.Context, account *config.Account, mailbox string, uids []uint32) error {
	return setSeen(ctx, account, mailbox, uids, false)
}

func setSeen(ctx context.Context, account *config.Account, mailbox string, uids []uint32, seen bool) error {
	if len(uids) == 0 {
		return nil
	}

	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		if seen {
			return p.MarkAsRead(ctx, mailbox, uids)
		}
		return p.MarkAsUnread(ctx, mailbox, uids)
	}

	op := imap.StoreFlagsDel
	if seen {
		op = imap.StoreFlagsAdd
	}
	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(mailbox, nil).Wait(); err != nil {
			return err
		}
		return c.Store(uidsToUIDSet(uids), &imap.StoreFlags{
			Op:     op,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagSeen},
		}, nil).Close()
	})
}

// archiveAttr returns the attribute of the account's archive folder: \All for
// Gmail, otherwise \Archive.
func archiveAttr(account *config.Account) imap.MailboxAttr {
	if account.ServiceProvider == config.ProviderGmail {
		return imap.MailboxAttrAll
	}
	return imap.MailboxAttrArchive
}

// ponytail: folder names are kept until the server says that the folder is
// gone, so if another folder becomes the trash while the old one still exists,
// it is used only after a restart.
var specialMailboxes = struct {
	sync.Mutex
	names map[string]string
}{names: map[string]string{}}

// specialMailboxName is getMailboxByAttr that remembers the folder it found, so
// each delete or archive does not repeat a full LIST. A guess is not
// remembered, as the folder may appear later under another name.
func specialMailboxName(c *imapclient.Client, account *config.Account, attr imap.MailboxAttr, fallback string) (string, error) {
	key := accountKey(account) + "\x00" + string(attr)
	specialMailboxes.Lock()
	name, ok := specialMailboxes.names[key]
	specialMailboxes.Unlock()
	if ok {
		return name, nil
	}

	name, err := getMailboxByAttr(c, attr, fallback)
	if err == nil {
		rememberSpecialMailbox(account, attr, name)
	}
	return name, err
}

func rememberSpecialMailbox(account *config.Account, attr imap.MailboxAttr, name string) {
	specialMailboxes.Lock()
	specialMailboxes.names[accountKey(account)+"\x00"+string(attr)] = name
	specialMailboxes.Unlock()
}

// moveUIDSet moves messages to dest. go-imap's own fallback for servers
// without MOVE pipelines COPY, STORE and EXPUNGE without waiting for COPY, so
// a failed COPY would still delete the messages. Here the source is only
// flagged and expunged once COPY has succeeded.
// The caller must have selected the source mailbox.
func moveUIDSet(c *imapclient.Client, uidSet imap.UIDSet, dest string) error {
	if c.Caps().Has(imap.CapMove) {
		_, err := c.Move(uidSet, dest).Wait()
		return err
	}
	if _, err := c.Copy(uidSet, dest).Wait(); err != nil {
		return err
	}
	return flagAndExpunge(c, uidSet)
}

// moveToSpecialMailbox runs move with the account's folder for attr. When the
// server answers that this folder does not exist, it is created and move runs
// again.
func moveToSpecialMailbox(c *imapclient.Client, account *config.Account, attr imap.MailboxAttr, fallback string, move func(dest string) error) error {
	dest, lookupErr := specialMailboxName(c, account, attr, fallback)
	err := move(dest)
	if isTryCreate(err) {
		if dest, err = createSpecialMailbox(c, account, attr, fallback); err != nil {
			return err
		}
		return move(dest)
	}
	if err == nil && errors.Is(lookupErr, errNoMailboxWithAttr) {
		rememberSpecialMailbox(account, attr, dest) // it exists, though not listed
	}
	return err
}

func isTryCreate(err error) bool {
	imapErr, ok := errors.AsType[*imap.Error](err)
	return ok && imapErr.Code == imap.ResponseCodeTryCreate
}

// createSpecialMailbox creates the account's folder for attr after the server
// said that it does not exist, and returns its name. The folder may just have
// another name than the remembered one by now, so it is looked up again first.
func createSpecialMailbox(c *imapclient.Client, account *config.Account, attr imap.MailboxAttr, fallback string) (string, error) {
	name, err := getMailboxByAttr(c, attr, fallback)
	if errors.Is(err, errNoMailboxWithAttr) {
		if err := c.Create(name, nil).Wait(); err != nil {
			return "", fmt.Errorf("could not create the folder %q: %w", name, err)
		}
		_ = c.Subscribe(name).Wait() // some programs only show these folders
	} else if err != nil {
		return "", err
	}
	rememberSpecialMailbox(account, attr, name)
	return name, nil
}

// flagAndExpunge permanently removes the messages from the selected mailbox.
func flagAndExpunge(c *imapclient.Client, uidSet imap.UIDSet) error {
	if err := c.Store(uidSet, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagDeleted},
	}, nil).Close(); err != nil {
		return err
	}
	if c.Caps().Has(imap.CapUIDPlus) {
		return c.UIDExpunge(uidSet).Close()
	}
	return c.Expunge().Close()
}

// deleteUIDSet moves messages to the trash folder. Messages already in the
// trash are flagged \Deleted and expunged, since moving them onto themselves
// is not a valid delete and this is how permanent deletion happens there.
// The caller must have selected the source mailbox.
func deleteUIDSet(c *imapclient.Client, account *config.Account, mailbox string, uidSet imap.UIDSet) error {
	return moveToSpecialMailbox(c, account, imap.MailboxAttrTrash, getTrashMailbox(account), func(trash string) error {
		if !strings.EqualFold(mailbox, trash) {
			return moveUIDSet(c, uidSet, trash)
		}
		return flagAndExpunge(c, uidSet)
	})
}

// archiveUIDSet moves messages to the archive folder.
// The caller must have selected the source mailbox.
func archiveUIDSet(c *imapclient.Client, account *config.Account, uidSet imap.UIDSet) error {
	return moveToSpecialMailbox(c, account, archiveAttr(account), getArchiveMailbox(account), func(archive string) error {
		return moveUIDSet(c, uidSet, archive)
	})
}

func DeleteEmailFromMailbox(ctx context.Context, account *config.Account, mailbox string, uid uint32) error {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		return p.DeleteEmail(ctx, mailbox, uid)
	}

	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(mailbox, nil).Wait(); err != nil {
			return err
		}
		return deleteUIDSet(c, account, mailbox, imap.UIDSetNum(imap.UID(uid)))
	})
}

func ArchiveEmailFromMailbox(ctx context.Context, account *config.Account, mailbox string, uid uint32) error {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		return p.ArchiveEmail(ctx, mailbox, uid)
	}

	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(mailbox, nil).Wait(); err != nil {
			return err
		}
		return archiveUIDSet(c, account, imap.UIDSetNum(imap.UID(uid)))
	})
}

// Batch operations for multiple emails

// DeleteEmailsFromMailbox deletes multiple emails from a mailbox (batch operation)
func DeleteEmailsFromMailbox(ctx context.Context, account *config.Account, mailbox string, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}

	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		return p.DeleteEmails(ctx, mailbox, uids)
	}

	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(mailbox, nil).Wait(); err != nil {
			return err
		}
		return deleteUIDSet(c, account, mailbox, uidsToUIDSet(uids))
	})
}

// ArchiveEmailsFromMailbox archives multiple emails from a mailbox (batch operation)
func ArchiveEmailsFromMailbox(ctx context.Context, account *config.Account, mailbox string, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}

	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		return p.ArchiveEmails(ctx, mailbox, uids)
	}

	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(mailbox, nil).Wait(); err != nil {
			return err
		}
		return archiveUIDSet(c, account, uidsToUIDSet(uids))
	})
}

// MoveEmailsToFolder moves multiple emails to a different folder (batch operation)
func MoveEmailsToFolder(ctx context.Context, account *config.Account, uids []uint32, sourceFolder, destFolder string) error {
	if len(uids) == 0 {
		return nil
	}

	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return err
		}
		defer p.Close() //nolint:errcheck
		return p.MoveEmails(ctx, uids, sourceFolder, destFolder)
	}

	return withIMAP(ctx, account, func(c *imapclient.Client) error {
		if _, err := c.Select(sourceFolder, nil).Wait(); err != nil {
			return err
		}
		return moveUIDSet(c, uidsToUIDSet(uids), destFolder)
	})
}

// Convenience wrappers defaulting to INBOX for existing call sites.

func FetchEmails(account *config.Account, limit, offset uint32) ([]Email, error) {
	return FetchMailboxEmails(account, "INBOX", limit, offset)
}

func FetchSentEmails(account *config.Account, limit, offset uint32) ([]Email, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	sentMailbox, err := getMailboxByAttr(c, imap.MailboxAttrSent, getSentMailbox(account))
	if err != nil {
		sentMailbox = getSentMailbox(account)
	}

	return FetchMailboxEmails(account, sentMailbox, limit, offset)
}

func FetchEmailBody(account *config.Account, uid uint32) (string, string, []Attachment, error) {
	return FetchEmailBodyFromMailbox(account, "INBOX", uid)
}

func FetchSentEmailBody(account *config.Account, uid uint32) (string, string, []Attachment, error) {
	c, err := connect(account)
	if err != nil {
		return "", "", nil, err
	}
	defer c.Close() //nolint:errcheck

	sentMailbox, err := getMailboxByAttr(c, imap.MailboxAttrSent, getSentMailbox(account))
	if err != nil {
		sentMailbox = getSentMailbox(account)
	}

	return FetchEmailBodyFromMailbox(account, sentMailbox, uid)
}

func FetchAttachment(account *config.Account, uid uint32, partID string, encoding string) ([]byte, error) {
	return FetchAttachmentFromMailbox(account, "INBOX", uid, partID, encoding)
}

func FetchSentAttachment(account *config.Account, uid uint32, partID string, encoding string) ([]byte, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	sentMailbox, err := getMailboxByAttr(c, imap.MailboxAttrSent, getSentMailbox(account))
	if err != nil {
		sentMailbox = getSentMailbox(account)
	}

	return FetchAttachmentFromMailbox(account, sentMailbox, uid, partID, encoding)
}

// AppendToSentMailbox appends a raw RFC822 message to the Sent mailbox via IMAP APPEND.
// Accounts served by other backends have no IMAP Sent mailbox (POP3 has no
// server-side folders at all), so it is a no-op for them.
func AppendToSentMailbox(account *config.Account, rawMsg []byte) error {
	if hasBackendProvider(account) {
		return nil
	}
	err := appendToSentMailbox(account, rawMsg, specialMailboxName)
	if isTryCreate(err) {
		// Over a new connection: go-imap cannot go on with one on which the
		// server refused a message.
		err = appendToSentMailbox(account, rawMsg, createSpecialMailbox)
	}
	return err
}

func appendToSentMailbox(account *config.Account, rawMsg []byte, find func(*imapclient.Client, *config.Account, imap.MailboxAttr, string) (string, error)) error {
	c, err := connect(account)
	if err != nil {
		return err
	}
	defer c.Close() //nolint:errcheck

	sentMailbox, err := find(c, account, imap.MailboxAttrSent, getSentMailbox(account))
	if sentMailbox == "" {
		return err
	}
	appendCmd := c.Append(sentMailbox, int64(len(rawMsg)), &imap.AppendOptions{
		Flags: []imap.Flag{imap.FlagSeen},
		Time:  time.Now(),
	})
	if _, err := appendCmd.Write(rawMsg); err != nil {
		return err
	}
	if err := appendCmd.Close(); err != nil {
		return err
	}
	_, err = appendCmd.Wait()
	return err
}

// getTrashMailbox returns the trash mailbox name for the account
func getTrashMailbox(account *config.Account) string {
	switch account.ServiceProvider {
	case config.ProviderGmail:
		return "[Gmail]/Trash"
	case "outlook":
		return "Deleted Items"
	case "icloud":
		return "Deleted Messages"
	default:
		return "Trash"
	}
}

// getArchiveMailbox returns the archive/all mail mailbox name for the account
func getArchiveMailbox(account *config.Account) string {
	switch account.ServiceProvider {
	case config.ProviderGmail:
		return "[Gmail]/All Mail"
	case "outlook", "icloud":
		return defaultArchiveMailbox
	default:
		return defaultArchiveMailbox
	}
}

// FetchTrashEmails fetches emails from the trash folder
func FetchTrashEmails(account *config.Account, limit, offset uint32) ([]Email, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	// Try to find trash by attribute first
	trashMailbox, err := getMailboxByAttr(c, imap.MailboxAttrTrash, getTrashMailbox(account))
	if err != nil {
		// Fallback to hardcoded path
		trashMailbox = getTrashMailbox(account)
	}

	return FetchMailboxEmails(account, trashMailbox, limit, offset)
}

// FetchArchiveEmails fetches emails from the archive/all mail folder
// Archive contains all emails, so we match where user is sender OR recipient
func FetchArchiveEmails(account *config.Account, limit, offset uint32) ([]Email, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()

	// Try to find archive by attribute first (Gmail uses \All)
	archiveMailbox, err := getMailboxByAttr(c, archiveAttr(account), getArchiveMailbox(account))
	if err != nil {
		// Fallback to hardcoded path
		archiveMailbox = getArchiveMailbox(account)
	}

	selectData, err := c.Select(archiveMailbox, nil).Wait()
	if err != nil {
		return nil, err
	}

	if selectData.NumMessages == 0 {
		return []Email{}, nil
	}

	to := selectData.NumMessages - offset
	from := uint32(1)
	if to > limit {
		from = to - limit + 1
	}

	if to < 1 {
		return []Email{}, nil
	}

	var seqset imap.SeqSet
	seqset.AddRange(from, to)

	// Delivery header section for matching auto-forwarded emails
	deliveryHeaderSection := &imap.FetchItemBodySection{
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"Delivered-To", "X-Forwarded-To", "X-Original-To", "References"},
		Peek:         true,
	}

	msgs, err := fetchEnvelopes(&c, account, archiveMailbox, seqset, &imap.FetchOptions{
		Envelope:    true,
		UID:         true,
		Flags:       true,
		BodySection: []*imap.FetchItemBodySection{deliveryHeaderSection},
	})
	if err != nil {
		return nil, err
	}

	// Determine which email to filter on: prefer Account.FetchEmail, fallback to Account.Email
	fetchEmail := strings.ToLower(strings.TrimSpace(account.FetchEmail))
	if fetchEmail == "" {
		fetchEmail = strings.ToLower(strings.TrimSpace(account.Email))
	}

	var emails []Email
	for _, msg := range msgs {
		if msg.Envelope == nil || slices.Contains(msg.Flags, imap.FlagDeleted) {
			continue
		}

		var fromAddr string
		if len(msg.Envelope.From) > 0 {
			fromAddr = formatAddress(msg.Envelope.From[0])
		}

		var toAddrList []string
		for _, addr := range msg.Envelope.To {
			toAddrList = append(toAddrList, addr.Addr())
		}
		for _, addr := range msg.Envelope.Cc {
			toAddrList = append(toAddrList, addr.Addr())
		}

		// For archive/All Mail, match emails where user is sender OR recipient
		matched := false
		if account.CatchAll {
			matched = true
		} else {
			// Check if user is the sender
			if addressMatches(fromAddr, fetchEmail, account) {
				matched = true
			}
			// Check if user is a recipient
			if !matched {
				for _, r := range toAddrList {
					if addressMatches(r, fetchEmail, account) {
						matched = true
						break
					}
				}
			}
			// Check delivery headers for auto-forwarded emails
			if !matched {
				headerData := msg.FindBodySection(deliveryHeaderSection)
				matched = deliveryHeadersMatch(headerData, fetchEmail, account)
			}
		}

		if !matched {
			continue
		}

		headerData := msg.FindBodySection(deliveryHeaderSection)
		emails = append(emails, Email{
			UID:        uint32(msg.UID),
			From:       fromAddr,
			To:         toAddrList,
			Subject:    envelopeText(msg.Envelope.Subject),
			Date:       msg.Envelope.Date,
			IsRead:     hasSeenFlag(msg.Flags),
			MessageID:  msg.Envelope.MessageID,
			InReplyTo:  firstEnvelopeInReplyTo(msg.Envelope.InReplyTo),
			References: headerMessageIDs(headerData, "References"),
			AccountID:  account.ID,
		})
	}

	// Reverse to get newest first
	for i, j := 0, len(emails)-1; i < j; i, j = i+1, j-1 {
		emails[i], emails[j] = emails[j], emails[i]
	}

	return emails, nil
}

// FetchTrashEmailBody fetches the body of an email from trash
func FetchTrashEmailBody(account *config.Account, uid uint32) (string, string, []Attachment, error) {
	c, err := connect(account)
	if err != nil {
		return "", "", nil, err
	}
	defer c.Close() //nolint:errcheck

	trashMailbox, err := getMailboxByAttr(c, imap.MailboxAttrTrash, getTrashMailbox(account))
	if err != nil {
		trashMailbox = getTrashMailbox(account)
	}

	return FetchEmailBodyFromMailbox(account, trashMailbox, uid)
}

// FetchArchiveEmailBody fetches the body of an email from archive
func FetchArchiveEmailBody(account *config.Account, uid uint32) (string, string, []Attachment, error) {
	c, err := connect(account)
	if err != nil {
		return "", "", nil, err
	}
	defer c.Close() //nolint:errcheck

	archiveMailbox, err := getMailboxByAttr(c, archiveAttr(account), getArchiveMailbox(account))
	if err != nil {
		archiveMailbox = getArchiveMailbox(account)
	}

	return FetchEmailBodyFromMailbox(account, archiveMailbox, uid)
}

// FetchTrashAttachment fetches an attachment from trash
func FetchTrashAttachment(account *config.Account, uid uint32, partID string, encoding string) ([]byte, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	trashMailbox, err := getMailboxByAttr(c, imap.MailboxAttrTrash, getTrashMailbox(account))
	if err != nil {
		trashMailbox = getTrashMailbox(account)
	}

	return FetchAttachmentFromMailbox(account, trashMailbox, uid, partID, encoding)
}

// FetchArchiveAttachment fetches an attachment from archive
func FetchArchiveAttachment(account *config.Account, uid uint32, partID string, encoding string) ([]byte, error) {
	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	archiveMailbox, err := getMailboxByAttr(c, archiveAttr(account), getArchiveMailbox(account))
	if err != nil {
		archiveMailbox = getArchiveMailbox(account)
	}

	return FetchAttachmentFromMailbox(account, archiveMailbox, uid, partID, encoding)
}

// FetchFolders lists all IMAP folders/mailboxes for an account.
func FetchFolders(account *config.Account) ([]Folder, error) {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return nil, err
		}
		defer p.Close() //nolint:errcheck
		folders, err := p.FetchFolders(context.Background())
		if err != nil {
			return nil, err
		}
		return backendFoldersToFetcher(folders), nil
	}

	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	// Only request the unseen count inline via LIST ... RETURN (STATUS (UNSEEN))
	// when the server advertises LIST-STATUS (RFC 5819). Servers without it
	// (e.g. Proton Mail Bridge, Exchange Online) either reject the RETURN
	// argument outright or send a reply go-imap can't parse (#1408). For those
	// we fall back to a per-mailbox STATUS below.
	hasListStatus := c.Caps().Has(imap.CapListStatus)
	listOpts := &imap.ListOptions{}
	if hasListStatus {
		listOpts.ReturnStatus = &imap.StatusOptions{NumUnseen: true}
	}

	listCmd := c.List("", "*", listOpts)
	defer listCmd.Close() //nolint:errcheck

	var folders []Folder
	for {
		data := listCmd.Next()
		if data == nil {
			break
		}
		if !canOpen(data) {
			continue
		}
		delim := ""
		if data.Delim != 0 {
			delim = string(data.Delim)
		}

		var unread uint32
		if data.Status != nil && data.Status.NumUnseen != nil {
			unread = *data.Status.NumUnseen
		}

		var attrs []string
		for _, a := range data.Attrs {
			attrs = append(attrs, string(a))
		}
		folders = append(folders, Folder{
			Name:       data.Mailbox,
			Delimiter:  delim,
			Unread:     unread,
			Attributes: attrs,
		})
	}

	if err := listCmd.Close(); err != nil {
		return nil, err
	}

	// Without LIST-STATUS the LIST reply carries no unseen counts, so issue a
	// STATUS per mailbox to populate them.
	if !hasListStatus {
		for i := range folders {
			status, err := c.Status(folders[i].Name, &imap.StatusOptions{NumUnseen: true}).Wait()
			if err != nil {
				// A single failing mailbox shouldn't abort the whole listing;
				// leave its unread count at zero.
				loglevel.Debugf("STATUS UNSEEN failed for %q: %v", folders[i].Name, err)
				continue
			}
			if status.NumUnseen != nil {
				folders[i].Unread = *status.NumUnseen
			}
		}
	}

	// These counts include unread mail flagged \Deleted, which is not listed.
	// ponytail: only INBOX is counted without it, as that takes opening the
	// folder. Do it for every folder with unread mail if it matters there.
	inbox := slices.IndexFunc(folders, func(f Folder) bool { return f.Name == "INBOX" })
	if inbox >= 0 && folders[inbox].Unread > 0 {
		if unread, err := countUnread(c, "INBOX"); err != nil {
			loglevel.Debugf("counting unread mail in INBOX failed: %v", err)
		} else {
			folders[inbox].Unread = unread
		}
	}

	for i := range folders {
		folders[i].Unread = listedUnread(c, account, folders[i].Name, folders[i].Unread)
	}
	return folders, nil
}

// countUnread counts the unread mail of a folder that is not flagged \Deleted.
func countUnread(c *imapclient.Client, mailbox string) (uint32, error) {
	if _, err := c.Select(mailbox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return 0, err
	}
	unread, err := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen, imap.FlagDeleted}}, nil).Wait()
	if err != nil {
		return 0, err
	}
	return uint32(len(unread.AllUIDs())), nil
}

// MoveEmailToFolder moves an email from one folder to another via IMAP.
func MoveEmailToFolder(ctx context.Context, account *config.Account, uid uint32, sourceFolder, destFolder string) error {
	return moveEmail(ctx, account, uid, sourceFolder, destFolder)
}

// FetchFolderEmails fetches emails from an arbitrary folder.
func FetchFolderEmails(account *config.Account, folder string, limit, offset uint32) ([]Email, error) {
	return FetchMailboxEmails(account, folder, limit, offset)
}

// FetchFolderEmailBody fetches the body of an email from an arbitrary folder.
func FetchFolderEmailBody(account *config.Account, folder string, uid uint32) (string, string, []Attachment, error) {
	return FetchEmailBodyFromMailbox(account, folder, uid)
}

// FetchFolderAttachment fetches an attachment from an arbitrary folder.
func FetchFolderAttachment(account *config.Account, folder string, uid uint32, partID string, encoding string) ([]byte, error) {
	return FetchAttachmentFromMailbox(account, folder, uid, partID, encoding)
}

// FetchRawMessageFromMailbox fetches the full raw RFC822 message bytes for the
// given UID in the given mailbox. This is used for exporting emails and opening
// them in a browser. It supports both backend-provider accounts (maildir, JMAP)
// and direct IMAP connections.
func FetchRawMessageFromMailbox(account *config.Account, mailbox string, uid uint32) ([]byte, error) {
	if hasBackendProvider(account) {
		p, err := newBackendProvider(account)
		if err != nil {
			return nil, err
		}
		defer p.Close() //nolint:errcheck
		return p.FetchRawMessage(context.Background(), mailbox, uid)
	}

	c, err := connect(account)
	if err != nil {
		return nil, err
	}
	defer c.Close() //nolint:errcheck

	if _, err := c.Select(mailbox, nil).Wait(); err != nil {
		return nil, err
	}

	uidSet := imap.UIDSetNum(imap.UID(uid))
	wholeSection := &imap.FetchItemBodySection{Peek: true}
	fetchCmd := c.Fetch(uidSet, &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{wholeSection},
	})
	msgs, err := fetchCmd.Collect()
	if err != nil {
		return nil, err
	}
	if len(msgs) > 0 {
		if data := msgs[0].FindBodySection(wholeSection); data != nil {
			return data, nil
		}
	}
	return nil, fmt.Errorf("could not fetch raw message")
}

// GetSentMailbox returns the sent mailbox name for the account.
func GetSentMailbox(account *config.Account) string {
	return getSentMailbox(account)
}

// GetTrashMailbox returns the trash mailbox name for the account.
func GetTrashMailbox(account *config.Account) string {
	return getTrashMailbox(account)
}

// GetArchiveMailbox returns the archive mailbox name for the account.
func GetArchiveMailbox(account *config.Account) string {
	return getArchiveMailbox(account)
}

// parseDigest parses a multipart/digest raw message and returns a
// human-readable concatenation of the digested messages, plus their
// attachments.
//
// It is used instead of the regular BodyStructure walk because the walk
// does not descend into the message/rfc822 parts of a digest (it only
// sees the outer multipart), so it would never find the individual
// messages. Parsing the full raw message with go-message handles the
// nesting correctly.
func parseDigest(raw []byte) (body string, atts []Attachment, ok bool) {
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return "", nil, false
	}

	var prelude []string
	var out []string
	found := false

	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		cType, params, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))

		// RFC 2046 §5.1.5: parts inside multipart/digest default to message/rfc822
		// when no Content-Type header is present.
		if cType == "" || strings.EqualFold(cType, "message/rfc822") {
			msgBody, msgAtts := parseRFC822Part(p.Body)
			if msgBody != "" {
				out = append(out, msgBody)
				atts = append(atts, msgAtts...)
				found = true
			}
			continue
		}

		if strings.EqualFold(cType, "text/plain") {
			if decoded, err := io.ReadAll(p.Body); err == nil {
				prelude = append(prelude, charset.Decode(decoded, params["charset"]))
			}
		}
	}

	if !found {
		return "", nil, false
	}

	var sb strings.Builder
	if len(prelude) > 0 {
		sb.WriteString(strings.Join(prelude, "\n"))
		sb.WriteString("\n")
	}
	sb.WriteString(strings.Join(out, "\n\n"))
	return sb.String(), atts, true
}

// parseRFC822Part parses a single message/rfc822 body and returns a
// formatted representation of its headers and body, plus its attachments.
func parseRFC822Part(r io.Reader) (string, []Attachment) {
	mr, err := mail.CreateReader(r)
	if err != nil {
		return "", nil
	}

	var from, subject, date string
	subject = charset.DecodeHeader(mr.Header.Get("Subject"))
	if v, err := mr.Header.Date(); err == nil {
		date = v.Format(time.RFC1123Z)
	}
	from = charset.DecodeHeader(mr.Header.Get("From"))

	var body string
	var htmlBody string
	var atts []Attachment

	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		cType, cParams, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))

		switch {
		case strings.EqualFold(cType, "text/plain") && body == "":
			b, _ := io.ReadAll(p.Body)
			body = charset.Decode(b, cParams["charset"])
		case strings.EqualFold(cType, "text/html") && htmlBody == "":
			b, _ := io.ReadAll(p.Body)
			htmlBody = string(b)
		default:
			fn := cParams["name"]
			if disp, dParams, _ := mime.ParseMediaType(p.Header.Get("Content-Disposition")); disp == "attachment" {
				if dParams["filename"] != "" {
					fn = dParams["filename"]
				}
			}
			if fn != "" {
				data, _ := io.ReadAll(p.Body)
				atts = append(atts, Attachment{
					Filename: charset.DecodeHeader(fn),
					MIMEType: cType,
					Data:     data,
				})
			}
		}
	}

	if body == "" && htmlBody != "" {
		body = "[Only HTML, not shown]"
	}

	sep := strings.Repeat("─", 56)
	var sb strings.Builder
	sb.WriteString(sep)
	sb.WriteByte('\n')
	sb.WriteString("From:    ")
	sb.WriteString(from)
	sb.WriteByte('\n')
	sb.WriteString("Subject: ")
	sb.WriteString(subject)
	sb.WriteByte('\n')
	sb.WriteString("Date:    ")
	sb.WriteString(date)
	sb.WriteByte('\n')
	sb.WriteString(sep)
	sb.WriteByte('\n')
	sb.WriteString(body)
	sb.WriteByte('\n')
	for _, a := range atts {
		sb.WriteString("  📎 ")
		sb.WriteString(a.Filename)
		sb.WriteString(" (")
		sb.WriteString(a.MIMEType)
		sb.WriteString(")\n")
	}

	return sb.String(), atts
}

// loadPGPKeyring builds an openpgp.EntityList from the account's public key
// and any keys stored in the pgp/ config directory.
func loadPGPKeyring(account *config.Account) openpgp.EntityList {
	var keyring openpgp.EntityList

	readKeys := func(path string) {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		entities, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(data))
		if err != nil {
			entities, err = openpgp.ReadKeyRing(bytes.NewReader(data))
			if err != nil {
				return
			}
		}
		keyring = append(keyring, entities...)
	}

	// Load account's own public key
	if account.PGPPublicKey != "" {
		readKeys(account.PGPPublicKey)
	}

	// Load all keys from the pgp/ config directory
	cfgDir, err := config.GetConfigDir()
	if err == nil {
		pgpDir := cfgDir + "/pgp"
		entries, err := os.ReadDir(pgpDir)
		if err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				name := entry.Name()
				if strings.HasSuffix(name, ".asc") || strings.HasSuffix(name, ".gpg") {
					readKeys(pgpDir + "/" + name)
				}
			}
		}
	}

	return keyring
}

// hasContentType reports whether decrypted content is a message with a header,
// and not only a text or a file.
func hasContentType(decrypted []byte) bool {
	header, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(decrypted))).ReadMIMEHeader()
	return err == nil && header.Get("Content-Type") != ""
}

// errPGPKeyNotConfigured indicates a PGP provider could not be constructed for
// the account, so an encrypted message cannot be decrypted.
var errPGPKeyNotConfigured = errors.New("pgp: key not configured")

// decryptPGPMessage decrypts a PGP-encrypted payload with the account's private
// key. The payload may be a bare ASCII-armored OpenPGP message (the body of the
// application/octet-stream part of a server-side encrypted message, such as
// mailbox.org's Encrypted Inbox) or a complete RFC 3156 multipart/encrypted MIME
// entity. Both forms are handled so server-side encryption decrypts the same way
// as client-side PGP/MIME. Passing the raw armor straight to a MIME parser is
// what used to fail with a malformed-header error before the key was ever used.
func decryptPGPMessage(encryptedData []byte, account *config.Account) ([]byte, error) {
	provider, err := pgp.NewProvider(account)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPGPKeyNotConfigured, err)
	}
	if pgp.IsBareArmoredMessage(encryptedData) {
		return provider.DecryptBare(encryptedData)
	}
	return provider.Decrypt(encryptedData)
}

// verifyPGPSignature verifies a PGP detached signature against signed content.
// When local keyring verification fails and senderEmail is non-empty, it
// attempts a WKD lookup for the sender's key and retries.
func verifyPGPSignature(signedContent, signatureData []byte, account *config.Account, senderEmail string) bool {
	keyring := loadPGPKeyring(account)
	if len(keyring) == 0 && senderEmail == "" {
		return false
	}

	if verifyWithKeyringLocal(signedContent, signatureData, keyring) {
		return true
	}

	if senderEmail == "" {
		return false
	}

	entity, err := pgp.LookupWKD(senderEmail)
	if err != nil {
		return false
	}

	cfgDir, err := config.GetConfigDir()
	if err == nil {
		_ = pgp.CacheWKDKey(cfgDir+"/pgp", senderEmail, entity)
	}

	keyring = append(keyring, entity)
	return verifyWithKeyringLocal(signedContent, signatureData, keyring)
}

func verifyWithKeyringLocal(signedContent, signatureData []byte, keyring openpgp.EntityList) bool {
	if len(keyring) == 0 {
		return false
	}

	boundary := "pgp-verify-boundary"
	var msg bytes.Buffer
	msg.WriteString("Content-Type: multipart/signed; boundary=\"")
	msg.WriteString(boundary)
	msg.WriteString("\"; micalg=pgp-sha256; protocol=\"application/pgp-signature\"\r\n\r\n")
	msg.WriteString("--")
	msg.WriteString(boundary)
	msg.WriteString("\r\n")
	msg.Write(signedContent)
	msg.WriteString("\r\n--")
	msg.WriteString(boundary)
	msg.WriteString("\r\n")
	msg.WriteString("Content-Type: application/pgp-signature\r\n\r\n")
	msg.Write(signatureData)
	msg.WriteString("\r\n--")
	msg.WriteString(boundary)
	msg.WriteString("--\r\n")

	mr, err := pgpmail.Read(&msg, keyring, nil, nil)
	if err != nil {
		return false
	}

	if mr.MessageDetails == nil {
		return false
	}

	_, _ = io.ReadAll(mr.MessageDetails.UnverifiedBody)

	return mr.MessageDetails.SignatureError == nil
}
