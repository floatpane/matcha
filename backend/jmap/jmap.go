// Package jmap implements the backend.Provider interface using the JMAP protocol
// (RFC 8620 Core + RFC 8621 Mail).
package jmap

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	jmapclient "git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/core"
	"git.sr.ht/~rockorager/go-jmap/core/push"
	"git.sr.ht/~rockorager/go-jmap/mail"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"
	"git.sr.ht/~rockorager/go-jmap/mail/mailbox"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

const jmapMailboxIds = "mailboxIds"

// go-jmap's authenticated HTTP clients have no timeout, so a stalled server
// hung every caller forever (provider construction runs on the UI goroutine
// in some paths). Session setup gets a short bound; regular requests,
// including attachment downloads, a generous one.
const (
	jmapSetupTimeout   = 30 * time.Second
	jmapRequestTimeout = 5 * time.Minute
)

func init() {
	backend.RegisterBackend("jmap", func(account *config.Account) (backend.Provider, error) {
		return New(account)
	})
}

// Provider implements backend.Provider using JMAP.
type Provider struct {
	account   *config.Account
	client    *jmapclient.Client
	accountID jmapclient.ID
	maxGet    int // most emails the server returns at once

	mu         sync.Mutex
	mailboxes  map[string]jmapclient.ID // name -> ID
	roleToID   map[mailbox.Role]jmapclient.ID
	idToJMAPID map[uint32]jmapclient.ID // UID hash -> JMAP ID
}

// New creates a new JMAP provider.
func New(account *config.Account) (*Provider, error) {
	if account.JMAPEndpoint == "" {
		return nil, fmt.Errorf("JMAP endpoint URL not configured")
	}

	client := &jmapclient.Client{
		SessionEndpoint: account.JMAPEndpoint,
	}

	if account.AuthMethod == "oauth2" || account.AuthMethod == "token" || account.AuthMethod == "" {
		client.WithAccessToken(account.Password)
	} else {
		client.WithBasicAuth(account.Email, account.Password)
	}
	client.HttpClient.Timeout = jmapSetupTimeout

	if err := client.Authenticate(); err != nil {
		return nil, fmt.Errorf("jmap auth: %w", err)
	}

	acctID := client.Session.PrimaryAccounts[mail.URI]
	if acctID == "" {
		return nil, fmt.Errorf("jmap: no mail account found in session")
	}

	maxGet := 500 // the least a server should allow (RFC 8620, section 2)
	if c, ok := client.Session.Capabilities[jmapclient.CoreURI].(*core.Core); ok && int(c.MaxObjectsInGet) > 0 {
		maxGet = int(c.MaxObjectsInGet)
	}

	p := &Provider{
		account:    account,
		client:     client,
		accountID:  acctID,
		maxGet:     maxGet,
		mailboxes:  make(map[string]jmapclient.ID),
		roleToID:   make(map[mailbox.Role]jmapclient.ID),
		idToJMAPID: make(map[uint32]jmapclient.ID),
	}

	// Pre-fetch mailbox list
	if _, err := p.refreshMailboxes(); err != nil {
		return nil, fmt.Errorf("jmap mailboxes: %w", err)
	}
	client.HttpClient.Timeout = jmapRequestTimeout

	return p, nil
}

// do sends a request. go-jmap returns no error when a method failed or the
// server refused a change; it only lists them in the response.
func (p *Provider) do(req *jmapclient.Request) (*jmapclient.Response, error) {
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	for _, inv := range resp.Responses {
		var refused []map[jmapclient.ID]*jmapclient.SetError
		switch r := inv.Args.(type) {
		case *jmapclient.MethodError:
			return nil, fmt.Errorf("server error: %w", r)
		case *email.SetResponse:
			refused = append(refused, r.NotCreated, r.NotUpdated, r.NotDestroyed)
		case *emailsubmission.SetResponse:
			refused = append(refused, r.NotCreated, r.NotUpdated, r.NotDestroyed)
		}
		for _, changes := range refused {
			for _, e := range changes {
				// An email that is already gone must not stop the rest of a batch.
				if e.Type != "notFound" {
					return nil, fmt.Errorf("server refused the change: %w", &jmapclient.MethodError{Type: e.Type, Description: e.Description})
				}
			}
		}
	}
	return resp, nil
}

// refreshMailboxes loads the mailbox list, remembers the IDs and returns the
// folders.
func (p *Provider) refreshMailboxes() ([]backend.Folder, error) {
	req := &jmapclient.Request{}
	req.Invoke(&mailbox.Get{
		Account: p.accountID,
	})

	resp, err := p.do(req)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	var folders []backend.Folder
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.GetResponse); ok {
			byID := make(map[jmapclient.ID]*mailbox.Mailbox, len(r.List))
			for _, mbox := range r.List {
				byID[mbox.ID] = mbox
			}
			for _, mbox := range r.List {
				name := folderName(mbox, byID)
				p.mailboxes[name] = mbox.ID
				if mbox.Role != "" {
					p.roleToID[mbox.Role] = mbox.ID
				}
				folders = append(folders, backend.Folder{
					Name:      name,
					Delimiter: "/",
					Unread:    uint32(mbox.UnreadEmails),
				})
			}
		}
	}
	return folders, nil
}

// folderName returns the path of a mailbox, such as "Work/Archive". It
// reports the inbox as "INBOX" (servers like Fastmail call it "Inbox") so it
// matches the folder name the rest of the app uses.
func folderName(mbox *mailbox.Mailbox, byID map[jmapclient.ID]*mailbox.Mailbox) string {
	var path []string
	for range byID { // bounded, in case a server sends a loop of parents
		if mbox.Role == mailbox.RoleInbox {
			path = append(path, "INBOX")
			break
		}
		path = append(path, mbox.Name)
		parent, ok := byID[mbox.ParentID]
		if !ok {
			break
		}
		mbox = parent
	}
	slices.Reverse(path)
	return strings.Join(path, "/")
}

// roleID returns the mailbox ID for a role. The maps are rewritten by
// refreshMailboxes (FetchFolders) while other requests run on the same
// provider, so every access must hold p.mu.
func (p *Provider) roleID(role mailbox.Role) (jmapclient.ID, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, ok := p.roleToID[role]
	return id, ok
}

// resolveMailboxID maps a folder name to a JMAP mailbox ID.
func (p *Provider) resolveMailboxID(folder string) (jmapclient.ID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Direct name match
	if id, ok := p.mailboxes[folder]; ok {
		return id, nil
	}

	// Role-based fallback for common folder names
	nameToRole := map[string]mailbox.Role{
		"INBOX":   mailbox.RoleInbox,
		"Inbox":   mailbox.RoleInbox,
		"Sent":    mailbox.RoleSent,
		"Drafts":  mailbox.RoleDrafts,
		"Trash":   mailbox.RoleTrash,
		"Junk":    mailbox.RoleJunk,
		"Spam":    mailbox.RoleJunk,
		"Archive": mailbox.RoleArchive,
	}
	if role, ok := nameToRole[folder]; ok {
		if id, ok := p.roleToID[role]; ok {
			return id, nil
		}
	}

	return "", fmt.Errorf("jmap: mailbox %q not found", folder)
}

func (p *Provider) FetchEmails(_ context.Context, folder string, limit, offset uint32) ([]backend.Email, error) {
	mboxID, err := p.resolveMailboxID(folder)
	if err != nil {
		return nil, err
	}

	emails, err := p.queryEmails(&email.FilterCondition{InMailbox: mboxID}, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("jmap fetch: %w", err)
	}
	return emails, nil
}

// queryIDs returns the IDs of the emails that match filter, newest first, and
// remembers them for resolveUID.
func (p *Provider) queryIDs(filter email.Filter, limit, offset uint32) ([]jmapclient.ID, error) {
	var ids []jmapclient.ID
	for {
		query := &email.Query{
			Account: p.accountID,
			Filter:  filter,
			Sort: []*email.SortComparator{
				{Property: "receivedAt", IsAscending: false},
			},
			Position: int64(offset) + int64(len(ids)),
		}
		if limit > 0 {
			query.Limit = uint64(limit) - uint64(len(ids))
		}
		req := &jmapclient.Request{}
		req.Invoke(query)
		resp, err := p.do(req)
		if err != nil {
			return nil, err
		}

		more := false
		for _, inv := range resp.Responses {
			if r, ok := inv.Args.(*email.QueryResponse); ok {
				// Without this, a server that ignores Position would be asked forever.
				if len(r.IDs) > 0 && r.Position != uint64(query.Position) {
					return nil, fmt.Errorf("server returned the results from %d, not %d", r.Position, query.Position)
				}
				ids = append(ids, r.IDs...)
				// The server sets Limit when it returns fewer than asked for.
				more = r.Limit > 0 && uint64(len(r.IDs)) >= r.Limit
			}
		}
		if !more || (limit > 0 && len(ids) >= int(limit)) {
			break
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		p.idToJMAPID[jmapIDToUID(id)] = id
	}
	return ids, nil
}

// queryEmails returns the emails that match filter, newest first.
func (p *Provider) queryEmails(filter email.Filter, limit, offset uint32) ([]backend.Email, error) {
	ids, err := p.queryIDs(filter, limit, offset)
	if err != nil {
		return nil, err
	}

	var emails []backend.Email
	for chunk := range slices.Chunk(ids, p.maxGet) {
		req := &jmapclient.Request{}
		req.Invoke(&email.Get{
			Account: p.accountID,
			IDs:     chunk,
			Properties: []string{
				"id", "subject", "from", "to", "cc", "replyTo", "receivedAt",
				"keywords", "messageId", "inReplyTo", "references",
			},
		})
		resp, err := p.do(req)
		if err != nil {
			return nil, err
		}
		for _, inv := range resp.Responses {
			if r, ok := inv.Args.(*email.GetResponse); ok {
				for _, eml := range r.List {
					emails = append(emails, jmapEmailToBackend(eml, jmapIDToUID(eml.ID), p.account.ID))
				}
			}
		}
	}
	return emails, nil
}

func (p *Provider) Search(_ context.Context, folder string, query backend.SearchQuery) ([]backend.Email, error) {
	mboxID, err := p.resolveMailboxID(folder)
	if err != nil {
		return nil, err
	}

	emails, err := p.queryEmails(buildSearchFilter(mboxID, query), searchLimit(query), 0)
	if err != nil {
		return nil, fmt.Errorf("jmap search: %w", err)
	}
	return emails, nil
}

func buildSearchFilter(mboxID jmapclient.ID, query backend.SearchQuery) *email.FilterCondition {
	f := &email.FilterCondition{InMailbox: mboxID}
	if query.From != "" {
		f.From = query.From
	}
	if query.To != "" {
		f.To = query.To
	}
	if query.Subject != "" {
		f.Subject = query.Subject
	}
	if query.Body != "" {
		f.Body = query.Body
	}
	if !query.Since.IsZero() {
		f.After = &query.Since
	}
	if !query.Before.IsZero() {
		f.Before = &query.Before
	}
	if query.LargerThan > 0 {
		f.MinSize = uint64(query.LargerThan)
	}
	return f
}

func searchLimit(query backend.SearchQuery) uint32 {
	if query.Limit > 0 {
		return query.Limit
	}
	return 100
}

func (p *Provider) FetchEmailBody(_ context.Context, folder string, uid uint32) (string, string, []backend.Attachment, error) {
	jmapID, err := p.resolveUID(folder, uid)
	if err != nil {
		return "", "", nil, err
	}

	req := &jmapclient.Request{}
	req.Invoke(&email.Get{
		Account: p.accountID,
		IDs:     []jmapclient.ID{jmapID},
		Properties: []string{
			"id", "bodyValues", "htmlBody", "textBody", "attachments",
			"bodyStructure",
		},
		BodyProperties:      []string{"partId", "blobId", "size", "type", "name", "disposition", "cid"},
		FetchHTMLBodyValues: true,
		FetchTextBodyValues: true,
	})

	resp, err := p.do(req)
	if err != nil {
		return "", "", nil, fmt.Errorf("jmap body: %w", err)
	}

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.GetResponse); ok && len(r.List) > 0 {
			eml := r.List[0]

			// Get body text (prefer HTML). HTMLBody lists plain text when
			// there is no HTML version.
			var body, mimeType string
			for _, part := range slices.Concat(eml.HTMLBody, eml.TextBody) {
				if val, ok := eml.BodyValues[part.PartID]; ok && val.Value != "" {
					body = val.Value
					mimeType = part.Type
					break
				}
			}

			// Get attachments
			var atts []backend.Attachment
			for _, att := range eml.Attachments {
				a := backend.Attachment{
					Filename: att.Name,
					PartID:   string(att.BlobID),
					MIMEType: att.Type,
					Inline:   att.Disposition == "inline",
				}
				if att.CID != "" {
					a.ContentID = strings.Trim(att.CID, "<>")
				}
				atts = append(atts, a)
			}

			return body, mimeType, atts, nil
		}
	}

	return "", "", nil, fmt.Errorf("jmap: email not found")
}

func (p *Provider) FetchAttachment(_ context.Context, _ string, _ uint32, partID, _ string) ([]byte, error) {
	// partID is the blobId for JMAP
	blobID := jmapclient.ID(partID)
	reader, err := p.client.Download(p.accountID, blobID)
	if err != nil {
		return nil, fmt.Errorf("jmap download: %w", err)
	}
	defer reader.Close() //nolint:errcheck
	return io.ReadAll(reader)
}

// FetchRawMessage returns the full raw RFC822 message bytes by downloading
// the email's top-level blob via the JMAP download endpoint.
func (p *Provider) FetchRawMessage(_ context.Context, folder string, uid uint32) ([]byte, error) {
	jmapID, err := p.resolveUID(folder, uid)
	if err != nil {
		return nil, err
	}

	req := &jmapclient.Request{}
	req.Invoke(&email.Get{
		Account:    p.accountID,
		IDs:        []jmapclient.ID{jmapID},
		Properties: []string{"id", "blobId"},
	})

	resp, err := p.do(req)
	if err != nil {
		return nil, fmt.Errorf("jmap raw message: %w", err)
	}

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.GetResponse); ok && len(r.List) > 0 {
			eml := r.List[0]
			if eml.BlobID == "" {
				return nil, fmt.Errorf("jmap: email has no blobId")
			}
			reader, err := p.client.Download(p.accountID, eml.BlobID)
			if err != nil {
				return nil, fmt.Errorf("jmap download raw: %w", err)
			}
			defer reader.Close() //nolint:errcheck
			return io.ReadAll(reader)
		}
	}

	return nil, fmt.Errorf("jmap: email not found")
}

func (p *Provider) MarkAsRead(_ context.Context, folder string, uids []uint32) error {
	return p.setSeen(folder, uids, true)
}

func (p *Provider) MarkAsUnread(_ context.Context, folder string, uids []uint32) error {
	return p.setSeen(folder, uids, nil)
}

// setSeen updates the $seen keyword of all uids in one Email/set request.
func (p *Provider) setSeen(folder string, uids []uint32, seen any) error {
	if len(uids) == 0 {
		return nil
	}
	update := make(map[jmapclient.ID]jmapclient.Patch, len(uids))
	for _, uid := range uids {
		jmapID, err := p.resolveUID(folder, uid)
		if err != nil {
			return err
		}
		update[jmapID] = jmapclient.Patch{"keywords/$seen": seen}
	}

	req := &jmapclient.Request{}
	req.Invoke(&email.Set{Account: p.accountID, Update: update})
	_, err := p.do(req)
	return err
}

func (p *Provider) DeleteEmail(_ context.Context, folder string, uid uint32) error {
	jmapID, err := p.resolveUID(folder, uid)
	if err != nil {
		return err
	}

	trashID, hasTrash := p.roleID(mailbox.RoleTrash)
	folderID, _ := p.resolveMailboxID(folder)

	var patch jmapclient.Patch
	switch {
	case !hasTrash:
		// No trash, permanently delete
	case folderID != trashID:
		// Move to trash
		patch = jmapclient.Patch{jmapMailboxIds: map[jmapclient.ID]bool{trashID: true}}
	default:
		// Destroying an email deletes it from every mailbox, so one that is
		// filed elsewhere only leaves the trash (RFC 8621, section 4.6).
		elsewhere, err := p.inOtherMailbox(jmapID, trashID)
		if err != nil {
			return err
		}
		if elsewhere {
			patch = jmapclient.Patch{jmapMailboxIds + "/" + string(trashID): nil}
		}
	}

	change := &email.Set{Account: p.accountID}
	if patch != nil {
		change.Update = map[jmapclient.ID]jmapclient.Patch{jmapID: patch}
	} else {
		change.Destroy = []jmapclient.ID{jmapID}
	}
	req := &jmapclient.Request{}
	req.Invoke(change)
	_, err = p.do(req)
	return err
}

// inOtherMailbox reports whether an email is in any other mailbox than mboxID.
func (p *Provider) inOtherMailbox(jmapID, mboxID jmapclient.ID) (bool, error) {
	req := &jmapclient.Request{}
	req.Invoke(&email.Get{
		Account:    p.accountID,
		IDs:        []jmapclient.ID{jmapID},
		Properties: []string{"id", jmapMailboxIds},
	})
	resp, err := p.do(req)
	if err != nil {
		return false, err
	}
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.GetResponse); ok && len(r.List) > 0 {
			for id := range r.List[0].MailboxIDs {
				if id != mboxID {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func (p *Provider) ArchiveEmail(_ context.Context, folder string, uid uint32) error {
	jmapID, err := p.resolveUID(folder, uid)
	if err != nil {
		return err
	}

	archiveID, ok := p.roleID(mailbox.RoleArchive)
	if !ok {
		return fmt.Errorf("jmap: no archive mailbox found")
	}

	req := &jmapclient.Request{}
	req.Invoke(&email.Set{
		Account: p.accountID,
		Update: map[jmapclient.ID]jmapclient.Patch{
			jmapID: {jmapMailboxIds: map[jmapclient.ID]bool{archiveID: true}},
		},
	})
	_, err = p.do(req)
	return err
}

func (p *Provider) MoveEmail(_ context.Context, uid uint32, srcFolder, dstFolder string) error {
	jmapID, err := p.resolveUID(srcFolder, uid)
	if err != nil {
		return err
	}

	dstID, err := p.resolveMailboxID(dstFolder)
	if err != nil {
		return err
	}

	req := &jmapclient.Request{}
	req.Invoke(&email.Set{
		Account: p.accountID,
		Update: map[jmapclient.ID]jmapclient.Patch{
			jmapID: {jmapMailboxIds: map[jmapclient.ID]bool{dstID: true}},
		},
	})
	_, err = p.do(req)
	return err
}

func (p *Provider) DeleteEmails(ctx context.Context, folder string, uids []uint32) error {
	// JMAP can handle batch operations - loop through for now
	for _, uid := range uids {
		if err := p.DeleteEmail(ctx, folder, uid); err != nil {
			return err
		}
	}
	return nil
}

func (p *Provider) ArchiveEmails(ctx context.Context, folder string, uids []uint32) error {
	// JMAP can handle batch operations - loop through for now
	for _, uid := range uids {
		if err := p.ArchiveEmail(ctx, folder, uid); err != nil {
			return err
		}
	}
	return nil
}

func (p *Provider) MoveEmails(ctx context.Context, uids []uint32, srcFolder, dstFolder string) error {
	// JMAP can handle batch operations - loop through for now
	for _, uid := range uids {
		if err := p.MoveEmail(ctx, uid, srcFolder, dstFolder); err != nil {
			return err
		}
	}
	return nil
}

func (p *Provider) SendEmail(_ context.Context, msg *backend.OutgoingEmail) error {
	// Build the email as a draft first
	toAddrs := make([]*mail.Address, len(msg.To))
	for i, addr := range msg.To {
		toAddrs[i] = &mail.Address{Email: addr}
	}
	ccAddrs := make([]*mail.Address, len(msg.Cc))
	for i, addr := range msg.Cc {
		ccAddrs[i] = &mail.Address{Email: addr}
	}

	// Build raw RFC5322 message and upload as blob
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", p.account.FormatFromHeader())
	fmt.Fprintf(&buf, "To: %s\r\n", strings.Join(msg.To, ", "))
	if len(msg.Cc) > 0 {
		fmt.Fprintf(&buf, "Cc: %s\r\n", strings.Join(msg.Cc, ", "))
	}
	fmt.Fprintf(&buf, "Subject: %s\r\n", msg.Subject)
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	if msg.InReplyTo != "" {
		fmt.Fprintf(&buf, "In-Reply-To: %s\r\n", msg.InReplyTo)
	}
	if len(msg.References) > 0 {
		fmt.Fprintf(&buf, "References: %s\r\n", strings.Join(msg.References, " "))
	}
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")

	body := msg.HTMLBody
	ct := "text/html"
	if body == "" {
		body = msg.PlainBody
		ct = "text/plain"
	}
	fmt.Fprintf(&buf, "Content-Type: %s; charset=utf-8\r\n", ct)
	fmt.Fprintf(&buf, "\r\n%s", body)

	// Upload the blob
	uploadResp, err := p.client.Upload(p.accountID, &buf)
	if err != nil {
		return fmt.Errorf("jmap upload: %w", err)
	}

	// Create the email from the blob via Email/import would be ideal,
	// but we can use Email/set create with the uploaded blob
	draftsID, _ := p.roleID(mailbox.RoleDrafts)
	if draftsID == "" {
		// Use inbox as fallback
		draftsID, _ = p.roleID(mailbox.RoleInbox)
	}

	req := &jmapclient.Request{}

	// Import the uploaded blob as an email
	createID := jmapclient.ID("draft")
	req.Invoke(&email.Set{
		Account: p.accountID,
		Create: map[jmapclient.ID]*email.Email{
			createID: {
				BlobID:     uploadResp.ID,
				MailboxIDs: map[jmapclient.ID]bool{draftsID: true},
				Keywords:   map[string]bool{"$draft": true, "$seen": true},
			},
		},
	})

	// Build envelope recipients
	var rcptTo []*emailsubmission.Address
	for _, addr := range msg.To {
		rcptTo = append(rcptTo, &emailsubmission.Address{Email: addr})
	}
	for _, addr := range msg.Cc {
		rcptTo = append(rcptTo, &emailsubmission.Address{Email: addr})
	}
	for _, addr := range msg.Bcc {
		rcptTo = append(rcptTo, &emailsubmission.Address{Email: addr})
	}

	sentID, _ := p.roleID(mailbox.RoleSent)

	// Submit for sending
	subReq := &emailsubmission.Set{
		Account: p.accountID,
		Create: map[jmapclient.ID]*emailsubmission.EmailSubmission{
			"sub": {
				EmailID: "#draft",
				Envelope: &emailsubmission.Envelope{
					MailFrom: &emailsubmission.Address{Email: p.account.Email},
					RcptTo:   rcptTo,
				},
			},
		},
	}
	if sentID != "" {
		subReq.OnSuccessUpdateEmail = map[jmapclient.ID]jmapclient.Patch{
			"#sub": {
				jmapMailboxIds:    map[jmapclient.ID]bool{sentID: true},
				"keywords/$draft": nil,
			},
		}
	}
	req.Invoke(subReq)

	_, err = p.do(req)
	return err
}

func (p *Provider) FetchFolders(_ context.Context) ([]backend.Folder, error) {
	return p.refreshMailboxes()
}

func (p *Provider) Watch(_ context.Context, _ string) (<-chan backend.NotifyEvent, func(), error) {
	ch := make(chan backend.NotifyEvent, 16)

	// The event stream is long-lived, so it must not inherit the request
	// timeout: give it its own client sharing the authenticated transport.
	pushClient := &jmapclient.Client{
		HttpClient:      &http.Client{Transport: p.client.HttpClient.Transport},
		SessionEndpoint: p.client.SessionEndpoint,
		Session:         p.client.Session,
	}
	es := &push.EventSource{
		Client: pushClient,
		Handler: func(change *jmapclient.StateChange) {
			for _, typeState := range change.Changed {
				for objType := range typeState {
					if objType == "Email" || objType == "Mailbox" {
						ch <- backend.NotifyEvent{
							Type:      backend.NotifyNewEmail,
							AccountID: p.account.ID,
						}
					}
				}
			}
		},
		Ping: 30,
	}

	go func() {
		defer close(ch)
		_ = es.Listen()
	}()

	cancel := func() {
		es.Close()
	}

	return ch, cancel, nil
}

func (p *Provider) Close() error {
	return nil
}

// Verify interface compliance at compile time.
var _ backend.Provider = (*Provider)(nil)

// resolveUID returns the JMAP ID for the given uint32 UID. It checks the
// in-memory cache first (fast path when FetchEmails ran on the same instance),
// then falls back to querying the mailbox so the backend works correctly even
// when a fresh Provider instance is created per call.
func (p *Provider) resolveUID(folder string, uid uint32) (jmapclient.ID, error) {
	if id, err := p.lookupJMAPID(uid); err == nil {
		return id, nil
	}
	return p.resolveUIDByQuery(folder, uid)
}

// resolveUIDByQuery fetches the email IDs in the folder from JMAP via
// Email/query, newest first, until the hash of one matches uid. It also warms
// the local cache as a side effect.
func (p *Provider) resolveUIDByQuery(folder string, uid uint32) (jmapclient.ID, error) {
	mboxID, err := p.resolveMailboxID(folder)
	if err != nil {
		return "", fmt.Errorf("jmap: resolving mailbox for UID lookup: %w", err)
	}

	const page = 10000
	for offset := uint32(0); ; offset += page {
		ids, err := p.queryIDs(&email.FilterCondition{InMailbox: mboxID}, page, offset)
		if err != nil {
			return "", fmt.Errorf("jmap: querying IDs for UID lookup: %w", err)
		}
		if id, err := p.lookupJMAPID(uid); err == nil {
			return id, nil
		}
		if len(ids) < page {
			return "", fmt.Errorf("jmap: no email found for UID %d in folder %q", uid, folder)
		}
	}
}

// lookupJMAPID resolves a uint32 UID hash back to the JMAP string ID.
func (p *Provider) lookupJMAPID(uid uint32) (jmapclient.ID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, ok := p.idToJMAPID[uid]
	if !ok {
		return "", fmt.Errorf("jmap: no cached ID for UID %d", uid)
	}
	return id, nil
}

// jmapIDToUID converts a JMAP string ID to a uint32 hash for use as a UID.
func jmapIDToUID(id jmapclient.ID) uint32 {
	h := fnv.New32a()
	h.Write([]byte(id)) //nolint:gosec
	v := h.Sum32()
	if v == 0 {
		v = 1
	}
	return v
}

// jmapEmailToBackend converts a JMAP email to a backend.Email.
func jmapEmailToBackend(eml *email.Email, uid uint32, accountID string) backend.Email {
	e := backend.Email{
		UID:       uid,
		Subject:   eml.Subject,
		Date:      safeTime(eml.ReceivedAt),
		IsRead:    eml.Keywords["$seen"],
		AccountID: accountID,
	}
	if len(eml.From) > 0 {
		e.From = eml.From[0].String()
	}
	for _, addr := range slices.Concat(eml.To, eml.CC) {
		e.To = append(e.To, addr.Email)
	}
	for _, addr := range eml.ReplyTo {
		e.ReplyTo = append(e.ReplyTo, addr.Email)
	}
	if len(eml.MessageID) > 0 {
		e.MessageID = eml.MessageID[0]
	}
	if len(eml.InReplyTo) > 0 {
		e.InReplyTo = eml.InReplyTo[0]
	}
	e.References = append(e.References, eml.References...)
	return e
}

func safeTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
