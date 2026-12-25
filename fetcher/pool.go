package fetcher

import (
	"context"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/config"
)

const (
	// maxReads is how many operations of an account may read mail, or save a
	// sent one, at a time, next to the action that changes it. Each has a
	// connection, and servers allow 10 to 15, which the app, the daemon and
	// IDLE share.
	// ponytail: opening an email waits while three long downloads run; keep a
	// place free for it if that is ever noticed.
	maxReads = 3
	// maxKept is how many connections an account keeps for its next
	// operations: one for a read, and one for an action next to it.
	maxKept = 2
)

// checkTimeout limits the first command on a kept connection. One that died
// unnoticed, as after a change of network, costs this much, once.
// ponytail: a slower SELECT costs it every time; go by how long the last one
// took if a server is that slow.
var checkTimeout = 5 * time.Second

// connPool has the connections of the accounts with the same accountKey,
// except for those of IDLE.
type connPool struct {
	// An operation holds a place in one of these while it uses a connection.
	// It must not wait for a second one, or operations could block each other
	// for good. Channels rather than mutexes so waiting can be cut short by ctx.
	actions, reads chan struct{}

	login login // of the operation that started last
	kept  []keptConn
}

// login is what an account logs in with. Together with the accountKey it
// decides who is logged in and where.
type login struct {
	password, passCmd string
	oauth2, insecure  bool
}

type keptConn struct {
	*imapclient.Client
	since time.Time // by the wall clock, as that of timers stops while a laptop sleeps
}

// pools guards the logins and kept connections in the pools, too.
var pools = struct {
	sync.Mutex
	byAccount map[string]*connPool
}{byAccount: map[string]*connPool{}}

func poolOf(account *config.Account) *connPool {
	key := accountKey(account)
	pools.Lock()
	defer pools.Unlock()
	p, ok := pools.byAccount[key]
	if !ok {
		p = &connPool{actions: make(chan struct{}, 1), reads: make(chan struct{}, maxReads)}
		pools.byAccount[key] = p
	}
	return p
}

// take returns the kept connection that was used last, or nil if none can be
// used. Those of another login are closed.
func (p *connPool) take(l login) *imapclient.Client {
	pools.Lock()
	defer pools.Unlock()
	if p.login != l {
		p.closeKept()
		p.login = l
	}
	for len(p.kept) > 0 {
		last := p.kept[len(p.kept)-1]
		p.kept = p.kept[:len(p.kept)-1]
		// An idle connection closes by itself when its read deadline passes,
		// which is also after replyTimeout but does not count sleep.
		if last.State() != imap.ConnStateLogout && time.Since(last.since) < replyTimeout {
			return last.Client
		}
		last.Close() //nolint:errcheck,gosec
	}
	return nil
}

func (p *connPool) closeKept() {
	for _, c := range p.kept {
		c.Close() //nolint:errcheck,gosec
	}
	p.kept = nil
}

// CloseConnections closes the connections that are kept for later. Call it
// before the program exits and when the settings of accounts have changed.
func CloseConnections() {
	pools.Lock()
	defer pools.Unlock()
	for _, p := range pools.byAccount {
		p.closeKept()
		p.login = login{} // so that those in use now are not kept either
	}
}

// imapConn is a connection in use by one operation.
type imapConn struct {
	*imapclient.Client
	account *config.Account
	pool    *connPool
	login   login
	place   chan struct{} // nil once given up
}

// newIMAPConn returns an imapConn that has no place and no connection yet. It
// copies the account, which the UI may edit in the meantime: the connection
// must not end up in the pool of another one.
func newIMAPConn(account *config.Account) *imapConn {
	a := *account
	return &imapConn{
		account: &a,
		pool:    poolOf(&a),
		login:   login{a.Password, a.PassCmd, a.IsOAuth2(), a.Insecure},
	}
}

// openMailbox returns a connection with mailbox selected, or none selected if
// it is "", for any operation but an action (see withIMAP). It waits while
// maxReads others are running.
func openMailbox(account *config.Account, mailbox string, opts *imap.SelectOptions) (*imapConn, *imap.SelectData, error) {
	c := newIMAPConn(account)
	c.place = c.pool.reads
	c.place <- struct{}{}
	sel, err := c.open(context.Background(), mailbox, opts)
	if err != nil {
		c.Close() //nolint:errcheck,gosec
		return nil, nil, err
	}
	return c, sel, nil
}

// open takes a kept connection, or logs in on a new one, and selects mailbox.
// That SELECT is also the check that a kept connection still works, and the
// only command that is ever sent again, on a new one. If it fails, the
// operation must end: the server may still have the mailbox before it
// selected.
func (c *imapConn) open(ctx context.Context, mailbox string, opts *imap.SelectOptions) (*imap.SelectData, error) {
	if c.Client = c.pool.take(c.login); c.Client != nil {
		check, cancel := context.WithTimeout(ctx, checkTimeout)
		sel, err := c.selectMailbox(check, mailbox, opts)
		cancel()
		if err == nil {
			return sel, nil
		}
		c.Client.Close() //nolint:errcheck,gosec
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	var err error
	if c.Client, err = connectContext(ctx, c.account, nil); err != nil || mailbox == "" {
		return nil, err
	}
	return c.selectMailbox(ctx, mailbox, opts)
}

// selectMailbox closes the connection if ctx is done before the reply. If
// mailbox is "", it asks for a sign of life only.
func (c *imapConn) selectMailbox(ctx context.Context, mailbox string, opts *imap.SelectOptions) (*imap.SelectData, error) {
	client := c.Client
	stop := context.AfterFunc(ctx, func() { client.Close() }) //nolint:errcheck,gosec
	var sel *imap.SelectData
	var err error
	if mailbox == "" {
		err = c.Noop().Wait()
	} else {
		if opts != nil && opts.CondStore && !c.Caps().Has(imap.CapCondStore) {
			opts = nil
		}
		sel, err = c.Select(mailbox, opts).Wait()
	}
	if !stop() {
		return nil, ctx.Err()
	}
	return sel, err
}

// keep leaves the connection to the next operation. Call it once all commands
// have succeeded; c has no connection after that.
func (c *imapConn) keep() {
	pools.Lock()
	if p := c.pool; p.login == c.login && len(p.kept) < maxKept && c.State() != imap.ConnStateLogout {
		p.kept = append(p.kept, keptConn{c.Client, time.Now().Round(0)})
		c.Client = nil
	}
	pools.Unlock()
	c.Close() //nolint:errcheck,gosec
}

// Close closes the connection, unless it was kept, and gives up the place of
// the operation.
func (c *imapConn) Close() error {
	var err error
	if c.Client != nil {
		err = c.Client.Close()
		c.Client = nil
	}
	if c.place != nil {
		<-c.place
		c.place = nil
	}
	return err
}
