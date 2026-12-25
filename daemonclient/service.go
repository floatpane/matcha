package daemonclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/floatpane/matcha/backend"
	_ "github.com/floatpane/matcha/backend/imap"    // register imap backend for directService
	_ "github.com/floatpane/matcha/backend/jmap"    // register jmap backend for directService
	_ "github.com/floatpane/matcha/backend/maildir" // register maildir backend for directService
	_ "github.com/floatpane/matcha/backend/pop3"    // register pop3 backend for directService
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/httpclient"
	"github.com/floatpane/matcha/internal/loglevel"
	"github.com/floatpane/matcha/sender"
)

// Service abstracts daemon-backed vs direct email operations.
// TUI and CLI use this interface — they don't care which mode is active.
type Service interface {
	FetchEmails(accountID, folder string, limit, offset uint32) ([]backend.Email, error)
	// FetchEmailBody returns body, MIME type ("text/html"|"text/plain"|""),
	// attachments, and any error.
	FetchEmailBody(accountID, folder string, uid uint32) (string, string, []backend.Attachment, error)
	DeleteEmails(accountID, folder string, uids []uint32) error
	ArchiveEmails(accountID, folder string, uids []uint32) error
	MoveEmails(accountID string, uids []uint32, src, dst string) error
	MarkRead(accountID, folder string, uids []uint32) error
	MarkUnread(accountID, folder string, uids []uint32) error
	QueueEmail(accountID string, to, cc, bcc []string, subject, body, htmlBody string, images map[string][]byte, attachments map[string][]byte, inReplyTo string, references []string, signSMIME, encryptSMIME, signPGP, encryptPGP bool, delaySeconds int, prebuiltRaw []byte, draftID string) (string, error)
	CancelEmail(jobID string) error
	FetchFolders(accountID string) ([]backend.Folder, error)
	RefreshFolder(accountID, folder string) error
	Subscribe(accountID, folder string) error
	Unsubscribe(accountID, folder string) error
	Search(accountID, folder string, query backend.SearchQuery) ([]backend.Email, error)
	ReloadConfig() error
	Events() <-chan *daemonrpc.Event
	IsDaemon() bool
	Close() error
}

// NewService connects to the daemon, auto-starting it if needed.
// Falls back to direct mode only if daemon cannot be started, or if DisableDaemon is set.
func NewService(cfg *config.Config) Service {
	return NewCLIClient(cfg, true)
}

// NewCLIClient connects to the daemon. If autoStart is true and daemon is not
// running, it auto-starts the daemon, and it replaces one of another build. If
// autoStart is false, it falls back to direct mode immediately if no daemon of
// this build is running.
func NewCLIClient(cfg *config.Config, autoStart bool) Service {
	if cfg.DisableDaemon {
		log.Println("service: daemon disabled by config, using direct mode")
		return newDirectService(cfg)
	}
	if config.IsSecureModeEnabled() {
		log.Println("service: local data is encrypted, the daemon cannot read it; using direct mode")
		return newDirectService(cfg)
	}

	// Try connecting to existing daemon.
	client, _ := dialDaemonFunc()
	if client != nil && client.build != daemonrpc.Build {
		if autoStart {
			client = replaceDaemon(client, time.Duration(cfg.GetUndoDelaySeconds())*time.Second)
		} else {
			client.Close() //nolint:errcheck,gosec
			client = nil
		}
	}

	if client == nil && !autoStart {
		loglevel.Debugf("service: no daemon of this version running, auto-start disabled, using direct mode")
		return newDirectService(cfg)
	}

	// Daemon not running — auto-start it.
	if client == nil {
		loglevel.Debugf("service: daemon not running, auto-starting")
		var err error
		if client, err = StartDaemon(); err != nil {
			log.Printf("service: the daemon did not start, using direct mode: %v", err)
			return newDirectService(cfg)
		}
		loglevel.Debugf("service: connected to auto-started daemon")
	}
	svc := newDaemonService(cfg, client)
	svc.autoStart.Store(autoStart)
	return svc
}

// dialDaemonFunc is a seam for tests (the real socket may belong to a running
// daemon).
var dialDaemonFunc = dialDaemon

// dialDaemon connects to the daemon socket and checks it responds.
func dialDaemon() (*Client, error) {
	client, err := Dial()
	if err != nil {
		return nil, err
	}
	if err := client.Ping(); err != nil {
		client.Close() //nolint:errcheck,gosec
		return nil, err
	}
	return client, nil
}

// reconnectPause is the pause after the first failed attempt to reconnect. It
// doubles with each further one, up to 30 times as long. It is a variable so
// tests can shorten it.
var reconnectPause = time.Second

type subscription struct {
	accountID string
	folder    string
}

// daemonService routes all operations through the daemon socket.
//
// The daemon can go away at any time (a crash, an update, `daemon stop`).
// Events() is a single channel that survives that: a pump goroutine forwards
// events from the current connection, replaces the connection when it drops,
// starting the daemon again if need be, replays the folder subscriptions
// (they are per connection on the daemon side) and then emits a SyncComplete
// event per subscribed folder so the app refetches what it may have missed.
// The channel is closed only by Close. Until the daemon is back, operations
// run in this process.
type daemonService struct {
	mu     sync.Mutex // guards client, subs and closed
	client *Client    // nil while there is no daemon
	subs   map[subscription]struct{}
	closed bool

	cfgMu   sync.Mutex // guards cfg and cfgTime
	cfg     *config.Config
	cfgTime time.Time // the settingsTime of cfg

	calls     sync.WaitGroup // the calls in flight
	autoStart atomic.Bool    // whether to start the daemon again
	events    chan *daemonrpc.Event
	done      chan struct{}
}

func newDaemonService(cfg *config.Config, client *Client) *daemonService {
	s := &daemonService{
		cfg:     cfg,
		cfgTime: settingsTime(),
		client:  client,
		subs:    make(map[subscription]struct{}),
		events:  make(chan *daemonrpc.Event, 64),
		done:    make(chan struct{}),
	}
	go s.pumpEvents()
	return s
}

func (s *daemonService) currentClient() *Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// connection returns the connection to the daemon, or nil if there is no
// daemon. One that just broke gets a moment to be replaced by pumpEvents.
func (s *daemonService) connection() *Client {
	for range 20 {
		client := s.currentClient()
		if client == nil || !client.isClosed() {
			return client
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// settings returns the current settings. It reads them again only after a
// change, as that may take long: a pass_cmd may ask the user something.
func (s *daemonService) settings() *config.Config {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if changed := settingsTime(); !changed.Equal(s.cfgTime) {
		cfg, err := config.LoadConfig()
		if err != nil {
			log.Printf("service: using the settings from before the last change: %v", err)
			return s.cfg
		}
		s.cfg, s.cfgTime = cfg, changed
	}
	return s.cfg
}

// settingsTime returns when the settings on disk were last changed.
func settingsTime() time.Time {
	dir, err := config.GetConfigDir()
	if err != nil {
		return time.Time{}
	}
	info, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

var errNoDaemon = errors.New("the daemon is not running")

// call executes fn, which only a daemon can do, on the daemon connection, and
// once more on a new one if the connection breaks.
func (s *daemonService) call(fn func(*Client) error) error {
	return s.callOrDirect(fn, nil)
}

// callOrDirect is call for an operation that runs in this process, through
// direct, when there is no daemon, so that nothing the user does is lost.
func (s *daemonService) callOrDirect(fn func(*Client) error, direct func(*directService) error) error {
	s.mu.Lock()
	closed := s.closed
	if !closed {
		s.calls.Add(1)
		defer s.calls.Done()
	}
	s.mu.Unlock()

	if closed {
		// The app may still flush a pending action after closing the service
		// (an undo grace period that expires after leaving the inbox): use a
		// one-off connection instead of resurrecting the event pump.
		if client, err := dialDaemonFunc(); err == nil {
			defer client.Close() //nolint:errcheck
			if err := fn(client); !isConnError(err) {
				return err
			}
		}
	} else {
		for range 2 {
			client := s.connection()
			if client == nil {
				break
			}
			err := fn(client)
			if !isConnError(err) {
				return err
			}
			loglevel.Debugf("service: daemon connection lost: %v", err)
			client.Close() //nolint:errcheck,gosec
		}
	}

	if direct == nil {
		return errNoDaemon
	}
	d := newDirectService(s.settings())
	defer d.Close() //nolint:errcheck
	return direct(d)
}

// reconnect replaces the lost connection and replays the folder subscriptions
// on the new one. It tries until it succeeds and returns nil only when the
// service is closed.
func (s *daemonService) reconnect() *Client {
	var pause time.Duration
	for {
		select {
		case <-s.done:
			return nil
		case <-time.After(pause):
		}

		began := time.Now()
		client, err := dialDaemonFunc()
		// Let a service manager restart the daemon first, which takes it a
		// few seconds, and do not go on forever with one that cannot start.
		if err != nil && pause >= 4*reconnectPause && pause < 30*reconnectPause && s.mayStartDaemon() {
			if client, err = StartDaemon(); err != nil {
				log.Printf("service: the daemon did not start: %v", err)
			}
		}

		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			if client != nil {
				client.Close() //nolint:errcheck,gosec
			}
			return nil
		}
		s.client = client
		subs := s.subscriptionsLocked()
		s.mu.Unlock()

		if err != nil {
			// An attempt that hung, say on a password prompt, counts as
			// many quick ones.
			pause = min(max(2*pause, time.Since(began), reconnectPause), 30*reconnectPause)
			continue
		}
		// Subscriptions belong to the connection on the daemon side.
		for _, sub := range subs {
			if err := client.Call(daemonrpc.MethodSubscribe, daemonrpc.SubscribeParams{
				AccountID: sub.accountID,
				Folder:    sub.folder,
			}, nil); err != nil {
				loglevel.Debugf("service: resubscribe %s/%s failed: %v", sub.accountID, sub.folder, err)
			}
		}
		return client
	}
}

// mayStartDaemon applies the rules of NewCLIClient to the settings as they
// are now.
func (s *daemonService) mayStartDaemon() bool {
	return s.autoStart.Load() && !config.IsSecureModeEnabled() && !s.settings().DisableDaemon
}

func (s *daemonService) subscriptionsLocked() []subscription {
	subs := make([]subscription, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	return subs
}

// pumpEvents forwards events from the current connection to s.events and
// replaces the connection whenever it drops. It is the only sender on
// s.events and closes it when the service is closed.
func (s *daemonService) pumpEvents() {
	defer close(s.events)

	client := s.currentClient()
	for s.forward(client.Events()) {
		if client = s.reconnect(); client == nil {
			return
		}
		// Reconnected: events sent while we were away are lost.
		if !s.emitResync() {
			return
		}
	}
}

// forward passes events on until their connection drops. It returns false if
// the service was closed meanwhile.
func (s *daemonService) forward(events <-chan *daemonrpc.Event) bool {
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return true
			}
			select {
			case s.events <- ev:
			case <-s.done:
				return false
			}
		case <-s.done:
			return false
		}
	}
}

// emitResync emits one synthetic SyncComplete event per subscribed folder. It
// names no account, as nobody knows which ones the lost events were about.
// It returns false if the service was closed meanwhile.
func (s *daemonService) emitResync() bool {
	s.mu.Lock()
	subs := s.subscriptionsLocked()
	s.mu.Unlock()

	seen := make(map[string]bool)
	for _, sub := range subs {
		if seen[sub.folder] {
			continue
		}
		seen[sub.folder] = true
		data, err := json.Marshal(daemonrpc.SyncCompleteEvent{Folder: sub.folder})
		if err != nil {
			continue
		}
		select {
		case s.events <- &daemonrpc.Event{Type: daemonrpc.EventSyncComplete, Data: data}:
		case <-s.done:
			return false
		}
	}
	return true
}

// IsUnreachable reports whether an operation of a Service failed because the
// mail server, or the daemon, could not be reached, so that it may succeed
// later.
func IsUnreachable(err error) bool {
	var answer *daemonrpc.Error
	if errors.As(err, &answer) {
		return answer.Code == daemonrpc.ErrCodeUnreachable
	}
	return isConnError(err) || backend.IsUnreachable(err)
}

// isConnError reports whether err indicates a broken socket connection
// rather than an application-level RPC error.
func isConnError(err error) bool {
	if err == nil {
		return false
	}
	// An answer needs a working connection, whatever it says about the
	// daemon's own connection to a mail server.
	var answer *daemonrpc.Error
	if errors.As(err, &answer) {
		return false
	}
	if errors.Is(err, errNotSent) {
		return true
	}
	msg := err.Error()
	if strings.Contains(msg, "connection closed") {
		return true
	}
	if strings.Contains(msg, "use of closed network connection") {
		return true
	}
	if strings.Contains(msg, "broken pipe") {
		return true
	}
	if strings.Contains(msg, "EOF") {
		return true
	}
	if strings.Contains(msg, "connect to daemon") {
		return true
	}
	return false
}

func (s *daemonService) FetchEmails(accountID, folder string, limit, offset uint32) ([]backend.Email, error) {
	var emails []backend.Email
	err := s.callOrDirect(func(c *Client) error {
		return c.Call(daemonrpc.MethodFetchEmails, daemonrpc.FetchEmailsParams{
			AccountID: accountID,
			Folder:    folder,
			Limit:     limit,
			Offset:    offset,
		}, &emails)
	}, func(d *directService) (err error) {
		emails, err = d.FetchEmails(accountID, folder, limit, offset)
		return err
	})
	return emails, err
}

func (s *daemonService) FetchEmailBody(accountID, folder string, uid uint32) (string, string, []backend.Attachment, error) {
	var result daemonrpc.FetchEmailBodyResult
	var attachments []backend.Attachment
	err := s.callOrDirect(func(c *Client) error {
		return c.Call(daemonrpc.MethodFetchEmailBody, daemonrpc.FetchEmailBodyParams{
			AccountID: accountID,
			Folder:    folder,
			UID:       uid,
		}, &result)
	}, func(d *directService) (err error) {
		result.Body, result.BodyMIMEType, attachments, err = d.FetchEmailBody(accountID, folder, uid)
		return err
	})
	if err != nil {
		return "", "", nil, err
	}

	for _, a := range result.Attachments {
		attachments = append(attachments, backend.Attachment{
			Filename: a.Filename,
			PartID:   a.PartID,
			Encoding: a.Encoding,
			MIMEType: a.MIMEType,
		})
	}
	return result.Body, result.BodyMIMEType, attachments, nil
}

// remove runs call, which has the daemon remove emails, and notes it in this
// process too: a fetch of its own that is running must not cache them again.
func (s *daemonService) remove(accountID, folder string, uids []uint32, call func(*Client) error, direct func(*directService) error) error {
	if err := s.callOrDirect(call, direct); err != nil {
		return err
	}
	config.ForgetFolderEmails(folder, accountID, uids)
	return nil
}

func (s *daemonService) DeleteEmails(accountID, folder string, uids []uint32) error {
	return s.remove(accountID, folder, uids, func(c *Client) error {
		return c.Call(daemonrpc.MethodDeleteEmails, daemonrpc.DeleteEmailsParams{
			AccountID: accountID,
			Folder:    folder,
			UIDs:      uids,
		}, nil)
	}, func(d *directService) error {
		return d.DeleteEmails(accountID, folder, uids)
	})
}

func (s *daemonService) ArchiveEmails(accountID, folder string, uids []uint32) error {
	return s.remove(accountID, folder, uids, func(c *Client) error {
		return c.Call(daemonrpc.MethodArchiveEmails, daemonrpc.ArchiveEmailsParams{
			AccountID: accountID,
			Folder:    folder,
			UIDs:      uids,
		}, nil)
	}, func(d *directService) error {
		return d.ArchiveEmails(accountID, folder, uids)
	})
}

func (s *daemonService) MoveEmails(accountID string, uids []uint32, src, dst string) error {
	return s.remove(accountID, src, uids, func(c *Client) error {
		return c.Call(daemonrpc.MethodMoveEmails, daemonrpc.MoveEmailsParams{
			AccountID:    accountID,
			UIDs:         uids,
			SourceFolder: src,
			DestFolder:   dst,
		}, nil)
	}, func(d *directService) error {
		return d.MoveEmails(accountID, uids, src, dst)
	})
}

func (s *daemonService) MarkRead(accountID, folder string, uids []uint32) error {
	return s.callOrDirect(func(c *Client) error {
		return c.Call(daemonrpc.MethodMarkRead, daemonrpc.MarkReadParams{
			AccountID: accountID,
			Folder:    folder,
			UIDs:      uids,
			Read:      true,
		}, nil)
	}, func(d *directService) error {
		return d.MarkRead(accountID, folder, uids)
	})
}

func (s *daemonService) MarkUnread(accountID, folder string, uids []uint32) error {
	return s.callOrDirect(func(c *Client) error {
		return c.Call(daemonrpc.MethodMarkRead, daemonrpc.MarkReadParams{
			AccountID: accountID,
			Folder:    folder,
			UIDs:      uids,
			Read:      false,
		}, nil)
	}, func(d *directService) error {
		return d.MarkUnread(accountID, folder, uids)
	})
}

func (s *daemonService) QueueEmail(accountID string, to, cc, bcc []string, subject, body, htmlBody string, images map[string][]byte, attachments map[string][]byte, inReplyTo string, references []string, signSMIME, encryptSMIME, signPGP, encryptPGP bool, delaySeconds int, prebuiltRaw []byte, draftID string) (string, error) {
	params := daemonrpc.QueueEmailParams{
		JobID: uuid.New().String(),
		Email: daemonrpc.SendEmailParams{
			AccountID:    accountID,
			To:           to,
			Cc:           cc,
			Bcc:          bcc,
			Subject:      subject,
			Body:         body,
			HTMLBody:     htmlBody,
			Images:       images,
			Attachments:  attachments,
			InReplyTo:    inReplyTo,
			References:   references,
			SignSMIME:    signSMIME,
			EncryptSMIME: encryptSMIME,
			SignPGP:      signPGP,
			EncryptPGP:   encryptPGP,
			PrebuiltRaw:  prebuiltRaw,
			DraftID:      draftID,
		},
		DelaySeconds: delaySeconds,
	}
	var result daemonrpc.QueueEmailResult
	// The connection that broke after the email went out on it: the daemon
	// may have queued it, and only the job ID keeps it from doing so again.
	var asked *Client
	err := s.callOrDirect(func(c *Client) error {
		if asked != nil && (asked.build == "" || c.build == "") {
			return errMaybeQueued
		}
		err := c.Call(daemonrpc.MethodQueueEmail, params, &result)
		if !errors.Is(err, errNotSent) {
			asked = c
		}
		return err
	}, func(d *directService) (err error) {
		if asked != nil {
			return errMaybeQueued
		}
		result.JobID, err = d.QueueEmail(accountID, to, cc, bcc, subject, body, htmlBody, images, attachments, inReplyTo, references, signSMIME, encryptSMIME, signPGP, encryptPGP, delaySeconds, prebuiltRaw, draftID)
		return err
	})
	return result.JobID, err
}

// errMaybeQueued leaves it to the user to send an email again: sending it
// twice is worse than asking.
var errMaybeQueued = errors.New("lost the daemon while handing over the email, which may still be sent: look for it in the Sent folder before you send it again")

func (s *daemonService) CancelEmail(jobID string) error {
	return s.call(func(c *Client) error {
		return c.Call(daemonrpc.MethodCancelEmail, daemonrpc.CancelEmailParams{
			JobID: jobID,
		}, nil)
	})
}

func (s *daemonService) FetchFolders(accountID string) ([]backend.Folder, error) {
	var folders []backend.Folder
	err := s.callOrDirect(func(c *Client) error {
		return c.Call(daemonrpc.MethodFetchFolders, daemonrpc.FetchFoldersParams{
			AccountID: accountID,
		}, &folders)
	}, func(d *directService) (err error) {
		folders, err = d.FetchFolders(accountID)
		return err
	})
	return folders, err
}

func (s *daemonService) RefreshFolder(accountID, folder string) error {
	return s.call(func(c *Client) error {
		return c.Call(daemonrpc.MethodRefreshFolder, daemonrpc.RefreshFolderParams{
			AccountID: accountID,
			Folder:    folder,
		}, nil)
	})
}

func (s *daemonService) Subscribe(accountID, folder string) error {
	s.mu.Lock()
	s.subs[subscription{accountID, folder}] = struct{}{}
	s.mu.Unlock()
	return s.call(func(c *Client) error {
		return c.Call(daemonrpc.MethodSubscribe, daemonrpc.SubscribeParams{
			AccountID: accountID,
			Folder:    folder,
		}, nil)
	})
}

func (s *daemonService) Unsubscribe(accountID, folder string) error {
	s.mu.Lock()
	delete(s.subs, subscription{accountID, folder})
	s.mu.Unlock()
	return s.call(func(c *Client) error {
		return c.Call(daemonrpc.MethodUnsubscribe, daemonrpc.UnsubscribeParams{
			AccountID: accountID,
			Folder:    folder,
		}, nil)
	})
}

func (s *daemonService) Search(accountID, folder string, query backend.SearchQuery) ([]backend.Email, error) {
	var emails []backend.Email
	err := s.callOrDirect(func(c *Client) error {
		return c.Call(daemonrpc.MethodSearch, daemonrpc.SearchParams{
			AccountID: accountID,
			Folder:    folder,
			Query:     query.Raw, // Send the raw query string over RPC
		}, &emails)
	}, func(d *directService) (err error) {
		emails, err = d.Search(accountID, folder, query)
		return err
	})
	return emails, err
}

func (s *daemonService) ReloadConfig() error {
	err := s.call(func(c *Client) error {
		return c.Call(daemonrpc.MethodReloadConfig, nil, nil)
	})
	if errors.Is(err, errNoDaemon) {
		return nil // the next one reads them when it starts
	}
	return err
}

// Events returns a channel of daemon push events that stays valid across
// reconnects. It is closed only after Close.
func (s *daemonService) Events() <-chan *daemonrpc.Event {
	return s.events
}

func (s *daemonService) IsDaemon() bool { return true }

func (s *daemonService) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	if s.done != nil {
		close(s.done)
	}
	client := s.client
	s.mu.Unlock()
	if client != nil {
		// The daemon finishes the calls in flight anyway: dropping the
		// connection now would report them as failed. Each has a time limit.
		go func() {
			s.calls.Wait()
			client.Close() //nolint:errcheck,gosec
		}()
	}
	return nil
}

// directService runs operations in-process (no daemon).
// This is the fallback when daemon is not running.
type directService struct {
	cfg       *config.Config // private snapshot; replaced by ReloadConfig
	providers map[string]backend.Provider
	events    chan *daemonrpc.Event
	mu        sync.RWMutex
	closeOnce sync.Once
}

func newDirectService(cfg *config.Config) *directService {
	// Providers are created lazily by getProvider, which runs inside
	// commands: constructing some of them does network I/O (JMAP
	// authenticates), and NewService is called on the UI goroutine.
	return &directService{
		cfg:       snapshotConfig(cfg),
		providers: make(map[string]backend.Provider),
		events:    make(chan *daemonrpc.Event, 64),
	}
}

// snapshotConfig copies cfg and its account list. The caller (the TUI) keeps
// editing its own config in place — Config.RemoveAccount shifts the Accounts
// slice — and providers hold a pointer to their account, so sharing the slice
// once bound account B's provider to account C after deleting account A.
func snapshotConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return &config.Config{}
	}
	c := *cfg
	c.Accounts = slices.Clone(cfg.Accounts)
	return &c
}

// accountLocked returns a copy of the account with the given ID. The caller
// holds s.mu.
func (s *directService) accountLocked(accountID string) (config.Account, bool) {
	if acct := s.cfg.GetAccountByID(accountID); acct != nil {
		return *acct, true
	}
	return config.Account{}, false
}

// getProvider returns the provider for an account, creating it on demand.
// A provider missing from the map (account added after the service was built,
// or a constructor that failed once at startup) used to fail every later
// operation with "no provider for account <id>".
func (s *directService) getProvider(accountID string) (backend.Provider, error) {
	s.mu.RLock()
	p, ok := s.providers[accountID]
	acct, found := s.accountLocked(accountID)
	s.mu.RUnlock()
	if ok {
		return p, nil
	}

	if !found {
		// Config in memory may be stale — reload from disk before giving up.
		if err := s.ReloadConfig(); err != nil {
			return nil, &daemonrpc.Error{Code: daemonrpc.ErrCodeInternal, Message: "no provider for account " + accountID + ": " + err.Error()}
		}
		s.mu.RLock()
		acct, found = s.accountLocked(accountID)
		s.mu.RUnlock()
		if !found {
			return nil, &daemonrpc.Error{Code: daemonrpc.ErrCodeInternal, Message: "no provider for account " + accountID + ": account not found in config"}
		}
	}

	// Build outside the lock (may hit the network), bound to a private copy
	// of the account.
	acct.LoadPasswords()
	created, err := backend.New(&acct)
	if err != nil {
		return nil, fmt.Errorf("create provider for %s: %w", acct.Email, err)
	}

	s.mu.Lock()
	if existing, ok := s.providers[accountID]; ok {
		s.mu.Unlock()
		created.Close() //nolint:errcheck,gosec
		return existing, nil
	}
	s.providers[accountID] = created
	s.mu.Unlock()
	return created, nil
}

func (s *directService) FetchEmails(accountID, folder string, limit, offset uint32) ([]backend.Email, error) {
	p, err := s.getProvider(accountID)
	if err != nil {
		return nil, err
	}
	return p.FetchEmails(context.Background(), folder, limit, offset)
}

func (s *directService) FetchEmailBody(accountID, folder string, uid uint32) (string, string, []backend.Attachment, error) {
	p, err := s.getProvider(accountID)
	if err != nil {
		return "", "", nil, err
	}
	return p.FetchEmailBody(context.Background(), folder, uid)
}

func (s *directService) DeleteEmails(accountID, folder string, uids []uint32) error {
	p, err := s.getProvider(accountID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpclient.MailActionTimeout)
	defer cancel()
	if err := p.DeleteEmails(ctx, folder, uids); err != nil {
		return err
	}
	config.ForgetFolderEmails(folder, accountID, uids)
	return nil
}

func (s *directService) ArchiveEmails(accountID, folder string, uids []uint32) error {
	p, err := s.getProvider(accountID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpclient.MailActionTimeout)
	defer cancel()
	if err := p.ArchiveEmails(ctx, folder, uids); err != nil {
		return err
	}
	config.ForgetFolderEmails(folder, accountID, uids)
	return nil
}

func (s *directService) MoveEmails(accountID string, uids []uint32, src, dst string) error {
	p, err := s.getProvider(accountID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpclient.MailActionTimeout)
	defer cancel()
	if err := p.MoveEmails(ctx, uids, src, dst); err != nil {
		return err
	}
	config.ForgetFolderEmails(src, accountID, uids)
	return nil
}

func (s *directService) MarkRead(accountID, folder string, uids []uint32) error {
	p, err := s.getProvider(accountID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpclient.MailActionTimeout)
	defer cancel()
	return p.MarkAsRead(ctx, folder, uids)
}

func (s *directService) MarkUnread(accountID, folder string, uids []uint32) error {
	p, err := s.getProvider(accountID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpclient.MailActionTimeout)
	defer cancel()
	return p.MarkAsUnread(ctx, folder, uids)
}

func (s *directService) FetchFolders(accountID string) ([]backend.Folder, error) {
	p, err := s.getProvider(accountID)
	if err != nil {
		return nil, err
	}
	return p.FetchFolders(context.Background())
}

func (s *directService) RefreshFolder(_, _ string) error {
	// In direct mode, caller handles refresh via their own fetcher calls.
	return nil
}

func (s *directService) Subscribe(_, _ string) error {
	// No-op in direct mode — TUI manages its own IDLE.
	return nil
}

func (s *directService) Unsubscribe(_, _ string) error {
	return nil
}

func (s *directService) Search(accountID, folder string, query backend.SearchQuery) ([]backend.Email, error) {
	p, err := s.getProvider(accountID)
	if err != nil {
		return nil, err
	}
	return p.Search(context.Background(), folder, query)
}

func (s *directService) ReloadConfig() error {
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}

	// Drop the providers so the reloaded credentials (keyring / pass_cmd)
	// take effect; they are re-created on next use.
	s.mu.Lock()
	s.cfg = cfg
	old := s.providers
	s.providers = make(map[string]backend.Provider, len(cfg.Accounts))
	s.mu.Unlock()

	for _, p := range old {
		p.Close() //nolint:errcheck,gosec
	}
	return nil
}

func (s *directService) Events() <-chan *daemonrpc.Event {
	return s.events
}

func (s *directService) IsDaemon() bool { return false }

// Close releases the providers. It is idempotent; operations still work
// afterwards (providers are re-created on demand) because a pending
// grace-period action may be flushed after the app has closed the service.
func (s *directService) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		old := s.providers
		s.providers = make(map[string]backend.Provider)
		s.mu.Unlock()
		for _, p := range old {
			p.Close() //nolint:errcheck,gosec
		}
		close(s.events)
	})
	return nil
}

func (s *directService) QueueEmail(accountID string, to, cc, bcc []string, subject, body, htmlBody string, images map[string][]byte, attachments map[string][]byte, inReplyTo string, references []string, signSMIME, encryptSMIME, signPGP, encryptPGP bool, _ int, prebuiltRaw []byte, _ string) (string, error) {
	s.mu.RLock()
	acctCopy, found := s.accountLocked(accountID)
	s.mu.RUnlock()
	if !found {
		return "", fmt.Errorf("no account for %s", accountID)
	}
	acct := &acctCopy
	acct.LoadPasswords()

	var rawMsg []byte
	if len(prebuiltRaw) > 0 {
		allRecipients := append(append([]string{}, to...), append(cc, bcc...)...)
		if err := sender.DeliverRaw(acct, allRecipients, prebuiltRaw); err != nil {
			return "", err
		}
		rawMsg = prebuiltRaw
	} else {
		var err error
		rawMsg, err = sender.SendEmail(
			acct,
			to,
			cc,
			bcc,
			subject,
			body,
			htmlBody,
			images,
			attachments,
			inReplyTo,
			references,
			signSMIME,
			encryptSMIME,
			signPGP,
			encryptPGP,
		)
		if err != nil {
			return "", err
		}
	}

	if acct.ServiceProvider != "gmail" {
		if err := fetcher.AppendToSentMailbox(acct, rawMsg); err != nil {
			log.Printf("direct: append to sent failed: %v", err)
		}
	}

	return "", nil
}

func (s *directService) CancelEmail(_ string) error {
	return nil
}
