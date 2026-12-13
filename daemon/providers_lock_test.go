package daemon

import (
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
)

const gatedProtocol = "test-gated"

// gate lets a test hold a gatedProvider constructor until it releases it.
type gate struct {
	started chan struct{}
	release chan struct{}
	built   atomic.Int32
	closed  atomic.Int32
}

func newGate() *gate {
	return &gate{started: make(chan struct{}, 8), release: make(chan struct{})}
}

var gates sync.Map // account ID -> *gate

type gatedProvider struct {
	backend.Provider
	g *gate
}

func (p *gatedProvider) Close() error {
	p.g.closed.Add(1)
	return nil
}

func init() {
	backend.RegisterBackend(gatedProtocol, func(acct *config.Account) (backend.Provider, error) {
		v, ok := gates.Load(acct.ID)
		if !ok {
			return &gatedProvider{g: &gate{}}, nil
		}
		g := v.(*gate)
		g.built.Add(1)
		g.started <- struct{}{}
		<-g.release
		return &gatedProvider{g: g}, nil
	})
}

func gatedAccount(id string) config.Account {
	return config.Account{ID: id, Email: id + "@example.com", Protocol: gatedProtocol}
}

func slowGate(t *testing.T, id string) *gate {
	t.Helper()
	g := newGate()
	gates.Store(id, g)
	t.Cleanup(func() { gates.Delete(id) })
	return g
}

func waitStarted(t *testing.T, g *gate) {
	t.Helper()
	select {
	case <-g.started:
	case <-time.After(5 * time.Second):
		t.Fatal("slow provider constructor never started")
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("provider build did not finish after release")
	}
}

// requireNotBlocked fails if fn does not return promptly, which is what
// happens when a slow backend constructor runs under d.mu.
func requireNotBlocked(t *testing.T, g *gate, fn func()) {
	t.Helper()
	returned := make(chan struct{})
	go func() {
		fn()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		close(g.release)
		t.Fatal("daemon call blocked while another account's provider was being built")
	}
}

func TestInitProviders_SlowConstructorDoesNotBlockOtherAccounts(t *testing.T) {
	slow := slowGate(t, "slow")
	cfg := &config.Config{Accounts: []config.Account{gatedAccount("slow"), gatedAccount("fast")}}
	d := New(cfg)

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.initProviders()
	}()
	waitStarted(t, slow)

	requireNotBlocked(t, slow, func() {
		if d.getAccount("fast") == nil {
			t.Error("getAccount(fast) = nil")
		}
	})
	requireNotBlocked(t, slow, func() {
		if _, err := d.createProvider("fast"); err != nil {
			t.Errorf("createProvider(fast): %v", err)
		}
	})

	close(slow.release)
	waitDone(t, done)

	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.providers) != 2 {
		t.Fatalf("providers = %d, want 2", len(d.providers))
	}
	if d.providers["slow"] == nil {
		t.Error("slow provider missing")
	}
	if got := slow.built.Load(); got != 1 {
		t.Errorf("slow built %d times, want 1", got)
	}
	if got := slow.closed.Load(); got != 0 {
		t.Errorf("slow provider closed %d times, want 0", got)
	}
}

func TestCreateProvider_SlowConstructorDoesNotBlockOtherAccounts(t *testing.T) {
	slow := slowGate(t, "slow")
	cfg := &config.Config{Accounts: []config.Account{gatedAccount("slow"), gatedAccount("fast")}}
	d := New(cfg)

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := d.createProvider("slow"); err != nil {
			t.Errorf("createProvider(slow): %v", err)
		}
	}()
	waitStarted(t, slow)

	requireNotBlocked(t, slow, func() {
		if _, err := d.getProvider("fast"); err != nil {
			t.Errorf("getProvider(fast): %v", err)
		}
	})

	close(slow.release)
	waitDone(t, done)

	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.providers) != 2 || d.providers["slow"] == nil {
		t.Fatalf("providers = %v, want slow and fast", d.providers)
	}
	if got := slow.closed.Load(); got != 0 {
		t.Errorf("slow provider closed %d times, want 0", got)
	}
}

func TestCreateProvider_ConcurrentCallersShareOneProvider(t *testing.T) {
	slow := slowGate(t, "slow")
	cfg := &config.Config{Accounts: []config.Account{gatedAccount("slow")}}
	d := New(cfg)

	got := make([]backend.Provider, 2)
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := d.createProvider("slow")
			if err != nil {
				t.Errorf("createProvider: %v", err)
			}
			got[i] = p
		}()
	}
	waitStarted(t, slow)
	waitStarted(t, slow)
	close(slow.release)
	wg.Wait()

	if got[0] == nil || got[0] != got[1] {
		t.Fatalf("callers got different providers: %v vs %v", got[0], got[1])
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.providers) != 1 || d.providers["slow"] != got[0] {
		t.Errorf("providers = %v, want only %v", d.providers, got[0])
	}
	if n := slow.closed.Load(); n != 1 {
		t.Errorf("discarded provider closed %d times, want 1", n)
	}
}

// swapConfig mimics ReloadConfig: a new config and an empty provider map.
func swapConfig(t *testing.T, d *Daemon, g *gate, cfg *config.Config) {
	t.Helper()
	requireNotBlocked(t, g, func() {
		d.mu.Lock()
		d.config = cfg
		d.providers = make(map[string]backend.Provider)
		d.mu.Unlock()
	})
}

func TestInitProviders_ConfigReplacedWhileBuildingDiscardsProvider(t *testing.T) {
	slow := slowGate(t, "slow")
	d := New(&config.Config{Accounts: []config.Account{gatedAccount("slow")}})

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.initProviders()
	}()
	waitStarted(t, slow)

	swapConfig(t, d, slow, &config.Config{Accounts: []config.Account{gatedAccount("slow")}})
	close(slow.release)
	waitDone(t, done)

	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.providers) != 0 {
		t.Errorf("provider built from a replaced config was inserted: %v", d.providers)
	}
	if got := slow.closed.Load(); got != 1 {
		t.Errorf("stale provider closed %d times, want 1", got)
	}
}

func TestCreateProvider_ConfigReplacedWhileBuildingRebuildsFromNewConfig(t *testing.T) {
	slow := slowGate(t, "slow")
	d := New(&config.Config{Accounts: []config.Account{gatedAccount("slow")}})

	type result struct {
		p   backend.Provider
		err error
	}
	res := make(chan result, 1)
	go func() {
		p, err := d.createProvider("slow")
		res <- result{p, err}
	}()
	waitStarted(t, slow)

	newCfg := &config.Config{Accounts: []config.Account{gatedAccount("slow")}}
	newCfg.Accounts[0].Name = "renamed"
	swapConfig(t, d, slow, newCfg)
	close(slow.release)

	r := <-res
	if r.err != nil {
		t.Fatalf("createProvider: %v", r.err)
	}
	if got := slow.closed.Load(); got != 1 {
		t.Errorf("stale provider closed %d times, want 1", got)
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.providers) != 1 || d.providers["slow"] != r.p {
		t.Errorf("providers = %v, want only the rebuilt %v", d.providers, r.p)
	}
}

func TestCreateProvider_AccountRemovedWhileBuilding(t *testing.T) {
	slow := slowGate(t, "slow")
	d := New(&config.Config{Accounts: []config.Account{gatedAccount("slow")}})

	errc := make(chan error, 1)
	go func() {
		_, err := d.createProvider("slow")
		errc <- err
	}()
	waitStarted(t, slow)

	swapConfig(t, d, slow, &config.Config{})
	close(slow.release)

	if err := <-errc; err == nil {
		t.Error("createProvider succeeded for an account removed from the config")
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.providers) != 0 {
		t.Errorf("providers = %v, want none", d.providers)
	}
	if got := slow.closed.Load(); got != 1 {
		t.Errorf("stale provider closed %d times, want 1", got)
	}
}

// TestRun_AnswersWhileProvidersAreBuilt: a slow account must not keep the
// daemon from answering once it is listening.
func TestRun_AnswersWhileProvidersAreBuilt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the socket path under a temporary home is too long elsewhere")
	}
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("HOME", dir)
	slow := slowGate(t, "slow")
	d := New(&config.Config{Accounts: []config.Account{gatedAccount("slow")}})
	ran := make(chan error, 1)
	go func() { ran <- d.Run() }()
	t.Cleanup(func() {
		d.Shutdown()
		<-ran
	})
	waitStarted(t, slow)

	requireNotBlocked(t, slow, func() {
		var c net.Conn
		var err error
		for range 100 {
			if c, err = net.Dial("unix", daemonrpc.SocketPath()); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil {
			t.Errorf("dial: %v", err)
			return
		}
		conn := daemonrpc.NewConn(c)
		defer conn.Close()
		if err := conn.Send(&daemonrpc.Request{ID: 1, Method: daemonrpc.MethodPing}); err != nil {
			t.Errorf("send: %v", err)
			return
		}
		if msg, err := conn.ReceiveMessage(); err != nil || msg.Response == nil || msg.Response.Error != nil {
			t.Errorf("ping = %+v, %v", msg, err)
		}
	})
	close(slow.release)
}
