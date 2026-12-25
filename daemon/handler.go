package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"time"
	"uuid"

	udsrpc "github.com/floatpane/go-uds-jsonrpc"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/httpclient"
)

// fetchTimeout bounds the handlers that read from the mail server. Those that
// change mail wait for their turn first; see httpclient.MailActionTimeout.
const fetchTimeout = 60 * time.Second

// decodeParams unmarshals raw JSON params into T. A nil/empty payload yields
// the zero value.
func decodeParams[T any](params json.RawMessage) (T, error) {
	var p T
	if params != nil {
		if err := json.Unmarshal(params, &p); err != nil {
			return p, err
		}
	}
	return p, nil
}

// parseError wraps a params-decoding failure with the parse error code so the
// server forwards it verbatim instead of mapping to ErrCodeInternal.
func parseError(err error) error {
	return &daemonrpc.Error{Code: daemonrpc.ErrCodeParse, Message: err.Error()}
}

// codeUnreachable makes the client able to tell a mail server that could not
// be reached from one that refused: it tries the first again later.
func codeUnreachable(handle udsrpc.HandlerFunc) udsrpc.HandlerFunc {
	return func(ctx context.Context, conn *daemonrpc.Conn, params json.RawMessage) (any, error) {
		result, err := handle(ctx, conn, params)
		if backend.IsUnreachable(err) {
			err = &daemonrpc.Error{Code: daemonrpc.ErrCodeUnreachable, Message: err.Error()}
		}
		return result, err
	}
}

func (d *Daemon) handlePing(_ context.Context, _ *daemonrpc.Conn, _ json.RawMessage) (any, error) {
	return daemonrpc.PingResult{Pong: true, Build: daemonrpc.Build}, nil
}

func (d *Daemon) handleGetStatus(_ context.Context, _ *daemonrpc.Conn, _ json.RawMessage) (any, error) {
	d.mu.RLock()
	accounts := make([]string, 0, len(d.config.Accounts))
	for _, acct := range d.config.Accounts {
		accounts = append(accounts, acct.Email)
	}
	d.mu.RUnlock()

	return daemonrpc.StatusResult{
		Running:  true,
		Uptime:   int64(time.Since(d.startTime).Seconds()),
		Accounts: accounts,
		PID:      os.Getpid(),
		Build:    daemonrpc.Build,
	}, nil
}

func (d *Daemon) handleShutdown(_ context.Context, _ *daemonrpc.Conn, _ json.RawMessage) (any, error) {
	d.Shutdown()
	return true, nil
}

func (d *Daemon) handleGetAccounts(_ context.Context, _ *daemonrpc.Conn, _ json.RawMessage) (any, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	infos := make([]daemonrpc.AccountInfo, 0, len(d.config.Accounts))
	for _, acct := range d.config.Accounts {
		protocol := acct.Protocol
		if protocol == "" {
			protocol = "imap"
		}
		infos = append(infos, daemonrpc.AccountInfo{
			ID:       acct.ID,
			Name:     acct.Name,
			Email:    acct.Email,
			Protocol: protocol,
		})
	}
	return infos, nil
}

func (d *Daemon) handleReloadConfig(_ context.Context, _ *daemonrpc.Conn, _ json.RawMessage) (any, error) {
	if err := d.ReloadConfig(); err != nil {
		return nil, err
	}
	return true, nil
}

func (d *Daemon) handleFetchEmails(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.FetchEmailsParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	emails, err := p.FetchEmails(ctx, args.Folder, args.Limit, args.Offset)
	if err != nil {
		return nil, err
	}
	return emails, nil
}

func (d *Daemon) handleFetchEmailBody(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.FetchEmailBodyParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	body, mimeType, attachments, err := p.FetchEmailBody(ctx, args.Folder, args.UID)
	if err != nil {
		return nil, err
	}

	// Convert backend.Attachment to daemonrpc.AttachmentInfo for wire transfer.
	var attInfos []daemonrpc.AttachmentInfo
	for _, att := range attachments {
		attInfos = append(attInfos, daemonrpc.AttachmentInfo{
			Filename: att.Filename,
			PartID:   att.PartID,
			Encoding: att.Encoding,
			MIMEType: att.MIMEType,
		})
	}

	return daemonrpc.FetchEmailBodyResult{
		Body:         body,
		BodyMIMEType: mimeType,
		Attachments:  attInfos,
	}, nil
}

func (d *Daemon) handleSearch(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.SearchParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	// The daemon receives the raw query string and is responsible for parsing it.
	query := backend.ParseSearchQuery(args.Query)

	emails, err := p.Search(ctx, args.Folder, query)
	if err != nil {
		return nil, err
	}
	return emails, nil
}

func (d *Daemon) handleDeleteEmails(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.DeleteEmailsParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, httpclient.MailActionTimeout)
	defer cancel()

	if err := p.DeleteEmails(ctx, args.Folder, args.UIDs); err != nil {
		return nil, err
	}
	config.ForgetFolderEmails(args.Folder, args.AccountID, args.UIDs)
	return true, nil
}

func (d *Daemon) handleArchiveEmails(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.ArchiveEmailsParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, httpclient.MailActionTimeout)
	defer cancel()

	if err := p.ArchiveEmails(ctx, args.Folder, args.UIDs); err != nil {
		return nil, err
	}
	config.ForgetFolderEmails(args.Folder, args.AccountID, args.UIDs)
	return true, nil
}

func (d *Daemon) handleMoveEmails(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.MoveEmailsParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, httpclient.MailActionTimeout)
	defer cancel()

	if err := p.MoveEmails(ctx, args.UIDs, args.SourceFolder, args.DestFolder); err != nil {
		return nil, err
	}
	config.ForgetFolderEmails(args.SourceFolder, args.AccountID, args.UIDs)
	return true, nil
}

func (d *Daemon) handleMarkRead(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.MarkReadParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, httpclient.MailActionTimeout)
	defer cancel()

	if args.Read {
		err = p.MarkAsRead(ctx, args.Folder, args.UIDs)
	} else {
		err = p.MarkAsUnread(ctx, args.Folder, args.UIDs)
	}
	if err != nil {
		log.Printf("daemon: mark read=%v %v failed: %v", args.Read, args.UIDs, err)
		return nil, err
	}
	return true, nil
}

func (d *Daemon) handleFetchFolders(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.FetchFoldersParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	p, err := d.getProvider(args.AccountID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	folders, err := p.FetchFolders(ctx)
	if err != nil {
		return nil, err
	}
	return folders, nil
}

func (d *Daemon) handleRefreshFolder(ctx context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.RefreshFolderParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	// Async: fetch in background, push events when done. The server-scoped ctx
	// outlives the request and is canceled on daemon shutdown.
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("daemon: refresh panic for account = %s folder = %s: %v", args.AccountID, args.Folder, r)
				d.broadcastToSubscribers(args.AccountID, args.Folder, daemonrpc.EventSyncError, daemonrpc.SyncErrorEvent{
					AccountID: args.AccountID,
					Folder:    args.Folder,
					Error:     fmt.Sprintf("panic: %v", r),
				})
			}
		}()

		p, err := d.getProvider(args.AccountID)
		if err != nil {
			log.Printf("daemon: refresh provider error: %v", err)
			return
		}

		d.broadcastToSubscribers(args.AccountID, args.Folder, daemonrpc.EventSyncStarted, daemonrpc.SyncStartedEvent(args))

		fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()

		emails, err := p.FetchEmails(fetchCtx, args.Folder, 0, 0)
		if err != nil {
			d.broadcastToSubscribers(args.AccountID, args.Folder, daemonrpc.EventSyncError, daemonrpc.SyncErrorEvent{
				AccountID: args.AccountID,
				Folder:    args.Folder,
				Error:     err.Error(),
			})
			return
		}

		d.broadcastToSubscribers(args.AccountID, args.Folder, daemonrpc.EventSyncComplete, daemonrpc.SyncCompleteEvent{
			AccountID:  args.AccountID,
			Folder:     args.Folder,
			EmailCount: len(emails),
		})
	}()

	return true, nil
}

func (d *Daemon) handleSubscribe(_ context.Context, conn *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.SubscribeParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	key := subscriptionKey(args.AccountID, args.Folder)

	d.subMu.Lock()
	if d.subscriptions[conn] == nil {
		d.subscriptions[conn] = make(map[string]struct{})
	}
	d.subscriptions[conn][key] = struct{}{}
	if !slices.Contains(d.server.Clients(), conn) {
		// It disconnected meanwhile, so nothing else would clean this up.
		delete(d.subscriptions, conn)
	}
	d.openFoldersChanged()
	d.subMu.Unlock()

	log.Printf("daemon: client subscribed to %s", key)
	return true, nil
}

func (d *Daemon) handleUnsubscribe(_ context.Context, conn *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.UnsubscribeParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	key := subscriptionKey(args.AccountID, args.Folder)

	d.subMu.Lock()
	if subs, ok := d.subscriptions[conn]; ok {
		delete(subs, key)
	}
	d.openFoldersChanged()
	d.subMu.Unlock()

	return true, nil
}

func (d *Daemon) handleQueueEmail(_ context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.QueueEmailParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	id := uuid.New().String()
	if args.JobID != "" {
		// It names the outbox file, so it must be nothing but an ID.
		job, err := uuid.Parse(args.JobID)
		if err != nil {
			return nil, &daemonrpc.Error{Code: daemonrpc.ErrCodeInvalidParams, Message: "job ID: " + err.Error()}
		}
		id = job.String()
	}
	if _, known := d.jobs.LoadOrStore(id, nil); known {
		log.Printf("daemon: email %s was queued before", id)
		return daemonrpc.QueueEmailResult{JobID: id}, nil
	}

	entry := &OutboxEntry{
		ID:     id,
		Params: args.Email,
		SendAt: time.Now().Add(time.Duration(args.DelaySeconds) * time.Second),
	}

	if err := saveOutboxEntry(entry); err != nil {
		// Still sent from memory, but lost if the daemon exits first.
		log.Printf("daemon: could not persist queued email %s: %v", id, err)
	}

	d.outboxMu.Lock()
	d.outbox[id] = entry
	d.outboxMu.Unlock()

	log.Printf("daemon: queued email %s, sending in %ds", id, args.DelaySeconds)

	return daemonrpc.QueueEmailResult{JobID: id}, nil
}

func (d *Daemon) handleCancelEmail(_ context.Context, _ *daemonrpc.Conn, params json.RawMessage) (any, error) {
	args, err := decodeParams[daemonrpc.CancelEmailParams](params)
	if err != nil {
		return nil, parseError(err)
	}

	d.outboxMu.Lock()
	_, exists := d.outbox[args.JobID]
	if exists {
		delete(d.outbox, args.JobID)
	}
	d.outboxMu.Unlock()

	if !exists {
		return nil, fmt.Errorf("job %s not found", args.JobID)
	}
	removeOutboxEntry(args.JobID)

	log.Printf("daemon: cancelled email %s", args.JobID)
	return true, nil
}
