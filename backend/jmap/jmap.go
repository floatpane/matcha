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
	"strings"
	"sync"
	"time"

	jmapclient "git.sr.ht/~rockorager/go-jmap"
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

	p := &Provider{
		account:    account,
		client:     client,
		accountID:  acctID,
		mailboxes:  make(map[string]jmapclient.ID),
		roleToID:   make(map[mailbox.Role]jmapclient.ID),
		idToJMAPID: make(map[uint32]jmapclient.ID),
	}

	// Pre-fetch mailbox list
	if err := p.refreshMailboxes(); err != nil {
		return nil, fmt.Errorf("jmap mailboxes: %w", err)
	}
	client.HttpClient.Timeout = jmapRequestTimeout

	return p, nil
}

func (p *Provider) refreshMailboxes() error {
	req := &jmapclient.Request{}
	req.Invoke(&mailbox.Get{
		Account: p.accountID,
	})

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.GetResponse); ok {
			for _, mbox := range r.List {
				p.mailboxes[folderName(mbox)] = mbox.ID
				if mbox.Role != "" {
					p.roleToID[mbox.Role] = mbox.ID
				}
			}
		}
	}
	return nil
}

// folderName reports the inbox as "INBOX" (servers like Fastmail call it
// "Inbox") so it matches the folder name the rest of the app uses.
func folderName(mbox *mailbox.Mailbox) string {
	if mbox.Role == mailbox.RoleInbox {
		return "INBOX"
	}
	return mbox.Name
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

	req := &jmapclient.Request{}

	queryCall := &email.Query{
		Account: p.accountID,
		Filter:  &email.FilterCondition{InMailbox: mboxID},
		Sort: []*email.SortComparator{
			{Property: "receivedAt", IsAscending: false},
		},
		Position: int64(offset),
	}
	if limit > 0 {
		queryCall.Limit = uint64(limit)
	}
	queryCallID := req.Invoke(queryCall)

	req.Invoke(&email.Get{
		Account: p.accountID,
		ReferenceIDs: &jmapclient.ResultReference{
			ResultOf: queryCallID,
			Name:     "Email/query",
			Path:     "/ids",
		},
		Properties: []string{
			"id", "subject", "from", "to", "replyTo", "receivedAt",
			"preview", "keywords", jmapMailboxIds, "hasAttachment",
			"messageId", "inReplyTo", "references",
		},
	})

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jmap fetch: %w", err)
	}

	var emails []backend.Email
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.GetResponse); ok {
			for _, eml := range r.List {
				uid := jmapIDToUID(eml.ID)
				p.mu.Lock()
				p.idToJMAPID[uid] = eml.ID
				p.mu.Unlock()

				e := jmapEmailToBackend(eml, uid, p.account.ID)
				emails = append(emails, e)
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

	req := &jmapclient.Request{}
	queryCallID := req.Invoke(&email.Query{
		Account: p.accountID,
		Filter:  buildSearchFilter(mboxID, query),
		Sort: []*email.SortComparator{
			{Property: "receivedAt", IsAscending: false},
		},
		Limit: uint64(searchLimit(query)),
	})

	req.Invoke(&email.Get{
		Account: p.accountID,
		ReferenceIDs: &jmapclient.ResultReference{
			ResultOf: queryCallID,
			Name:     "Email/query",
			Path:     "/ids",
		},
		Properties: []string{
			"id", "subject", "from", "to", "replyTo", "receivedAt",
			"preview", "keywords", jmapMailboxIds, "hasAttachment",
			"messageId",
		},
	})

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jmap search: %w", err)
	}

	var emails []backend.Email
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.GetResponse); ok {
			for _, eml := range r.List {
				uid := jmapIDToUID(eml.ID)
				p.mu.Lock()
				p.idToJMAPID[uid] = eml.ID
				p.mu.Unlock()

				emails = append(emails, jmapEmailToBackend(eml, uid, p.account.ID))
			}
		}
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
	f.Text = searchText(query.Text)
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

// searchText joins terms for the "text" filter, which wants every word of it to
// match. A term with spaces or quotes has to be quoted (RFC 8621, section
// 4.4.1); the others are not, as the server may find "invoices" for "invoice".
func searchText(terms []string) string {
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `'`, `\'`)
	quoted := make([]string, len(terms))
	for i, term := range terms {
		quoted[i] = term
		if strings.ContainsAny(term, " \t\"'\\") {
			quoted[i] = `"` + escape.Replace(term) + `"`
		}
	}
	return strings.Join(quoted, " ")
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

	resp, err := p.client.Do(req)
	if err != nil {
		return "", "", nil, fmt.Errorf("jmap body: %w", err)
	}

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.GetResponse); ok && len(r.List) > 0 {
			eml := r.List[0]

			// Get body text (prefer HTML)
			var body, mimeType string
			for _, part := range eml.HTMLBody {
				if val, ok := eml.BodyValues[part.PartID]; ok {
					body = val.Value
					mimeType = "text/html"
					break
				}
			}
			if body == "" {
				for _, part := range eml.TextBody {
					if val, ok := eml.BodyValues[part.PartID]; ok {
						body = val.Value
						mimeType = "text/plain"
						break
					}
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

	resp, err := p.client.Do(req)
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
	_, err := p.client.Do(req)
	return err
}

func (p *Provider) DeleteEmail(_ context.Context, folder string, uid uint32) error {
	jmapID, err := p.resolveUID(folder, uid)
	if err != nil {
		return err
	}

	trashID, ok := p.roleID(mailbox.RoleTrash)
	if !ok {
		// No trash, permanently delete
		req := &jmapclient.Request{}
		req.Invoke(&email.Set{
			Account: p.accountID,
			Destroy: []jmapclient.ID{jmapID},
		})
		_, err = p.client.Do(req)
		return err
	}

	// Move to trash
	req := &jmapclient.Request{}
	req.Invoke(&email.Set{
		Account: p.accountID,
		Update: map[jmapclient.ID]jmapclient.Patch{
			jmapID: {jmapMailboxIds: map[jmapclient.ID]bool{trashID: true}},
		},
	})
	_, err = p.client.Do(req)
	return err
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
	_, err = p.client.Do(req)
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
	_, err = p.client.Do(req)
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

	_, err = p.client.Do(req)
	return err
}

func (p *Provider) FetchFolders(_ context.Context) ([]backend.Folder, error) {
	if err := p.refreshMailboxes(); err != nil {
		return nil, err
	}

	req := &jmapclient.Request{}
	req.Invoke(&mailbox.Get{
		Account: p.accountID,
	})

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}

	var folders []backend.Folder
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.GetResponse); ok {
			for _, mbox := range r.List {
				folders = append(folders, backend.Folder{
					Name:      folderName(mbox),
					Delimiter: "/",
				})
			}
		}
	}

	return folders, nil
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

// resolveUIDByQuery fetches all email IDs in the folder from JMAP via
// Email/query, hashes each one, and returns the ID whose hash matches uid.
// It also warms the local cache as a side effect.
func (p *Provider) resolveUIDByQuery(folder string, uid uint32) (jmapclient.ID, error) {
	mboxID, err := p.resolveMailboxID(folder)
	if err != nil {
		return "", fmt.Errorf("jmap: resolving mailbox for UID lookup: %w", err)
	}

	req := &jmapclient.Request{}
	req.Invoke(&email.Query{
		Account: p.accountID,
		Filter:  &email.FilterCondition{InMailbox: mboxID},
		Limit:   10000,
	})

	resp, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("jmap: querying IDs for UID lookup: %w", err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.QueryResponse); ok {
			for _, id := range r.IDs {
				h := jmapIDToUID(id)
				p.idToJMAPID[h] = id
				if h == uid {
					return id, nil
				}
			}
		}
	}
	return "", fmt.Errorf("jmap: no email found for UID %d in folder %q", uid, folder)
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
	for _, addr := range eml.To {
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
