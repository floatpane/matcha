package fetcher

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
)

func waitForCommand(t *testing.T, srv *moveServer, verb string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for srv.count(verb) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("server never received %s", verb)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestWriteActionsOfOneAccountRunOneAtATime: parallel actions must not open
// parallel connections, or they eat into the server's per-account limit.
func TestWriteActionsOfOneAccountRunOneAtATime(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS", selectDelay: 150 * time.Millisecond}
	account := startMoveIMAPServer(t, srv)

	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for _, call := range []func() error{
		func() error { return DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{5}) },
		func() error { return ArchiveEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{6}) },
		func() error { return MarkEmailsAsReadInMailbox(context.Background(), account, "INBOX", []uint32{7}) },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- call()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("action: %v", err)
		}
	}

	srv.commands(t)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.maxBusy != 1 {
		t.Errorf("%d connections ran at the same time, want 1", srv.maxBusy)
	}
}

// TestWriteActionsOfDifferentAccountsRunInParallel: the limit is per account.
func TestWriteActionsOfDifferentAccountsRunInParallel(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS", selectDelay: 300 * time.Millisecond}
	first := startMoveIMAPServer(t, srv)
	second := *first
	second.ID = "other-account"
	second.Email = "other@example.com"

	var wg sync.WaitGroup
	for _, account := range []*config.Account{first, &second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{5}); err != nil {
				t.Errorf("delete: %v", err)
			}
		}()
	}
	wg.Wait()

	srv.commands(t)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.maxBusy != 2 {
		t.Errorf("%d connections ran at the same time, want 2", srv.maxBusy)
	}
}

// TestWaitingActionReturnsWhenItsContextExpires: a stalled action holding the
// account makes the next one time out instead of hanging behind it.
func TestWaitingActionReturnsWhenItsContextExpires(t *testing.T) {
	srv := &moveServer{caps: "MOVE UIDPLUS", hang: true}
	account := startMoveIMAPServer(t, srv)

	holderCtx, stopHolder := context.WithCancel(context.Background())
	defer stopHolder()
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- DeleteEmailsFromMailbox(holderCtx, account, "INBOX", []uint32{5})
	}()
	waitForCommand(t, srv, "UID MOVE")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := DeleteEmailsFromMailbox(ctx, account, "INBOX", []uint32{6})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("returned after %s, want ~200ms", elapsed)
	}
	if n := srv.count("LOGIN"); n != 1 {
		t.Errorf("%d logins, want 1: the waiting action must not open a connection", n)
	}

	stopHolder()
	if err := <-holderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("holder err = %v, want context.Canceled", err)
	}
	srv.commands(t)

	select {
	case poolOf(account).actions <- struct{}{}:
		<-poolOf(account).actions
	default:
		t.Fatal("lock not released after the holder returned")
	}
}

// TestQuickActionsDoNotTimeOutWaitingForEachOther: the last of many deletes
// in a row used to fail while the ones before it still ran, and its email
// came back.
func TestQuickActionsDoNotTimeOutWaitingForEachOther(t *testing.T) {
	previous := actionTimeout
	actionTimeout = 600 * time.Millisecond
	t.Cleanup(func() { actionTimeout = previous })
	srv := &moveServer{caps: "MOVE UIDPLUS", selectDelay: 150 * time.Millisecond}
	account := startMoveIMAPServer(t, srv)

	var wg sync.WaitGroup
	start := time.Now()
	for uid := range uint32(8) {
		wg.Go(func() {
			if err := DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{uid + 1}); err != nil {
				t.Errorf("delete after %s: %v", time.Since(start), err)
			}
		})
	}
	wg.Wait()
	if took := time.Since(start); took < actionTimeout {
		t.Fatalf("all deletes took %s, too fast for one to wait longer than %s", took, actionTimeout)
	}
	srv.commands(t)
}

// TestStalledActionEndsByItself: with no deadline from the caller, a server
// that stops answering must not block the actions behind it for good.
func TestStalledActionEndsByItself(t *testing.T) {
	previous := actionTimeout
	actionTimeout = 200 * time.Millisecond
	t.Cleanup(func() { actionTimeout = previous })
	srv := &moveServer{caps: "MOVE UIDPLUS", hang: true}
	account := startMoveIMAPServer(t, srv)
	if err := DeleteEmailsFromMailbox(context.Background(), account, "INBOX", []uint32{5}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	srv.commands(t)
}

// TestSpecialFolderIsListedOncePerAccount: finding the Trash or Archive folder
// costs a full LIST, so it is remembered.
func TestSpecialFolderIsListedOncePerAccount(t *testing.T) {
	cases := map[string]struct {
		list      []string
		listFails bool
		call      func(*config.Account) error
		wantLists int
	}{
		"trash attribute found": {
			list: []string{`(\HasNoChildren \Trash) "/" "Bin"`},
			call: func(a *config.Account) error {
				return DeleteEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5})
			},
			wantLists: 1,
		},
		"trash attribute missing": {
			list: []string{`(\HasNoChildren) "/" "INBOX"`},
			call: func(a *config.Account) error {
				return DeleteEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5})
			},
			wantLists: 1,
		},
		"archive attribute found": {
			list: []string{`(\HasNoChildren \Archive) "/" "Archives"`},
			call: func(a *config.Account) error {
				return ArchiveEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5})
			},
			wantLists: 1,
		},
		"failed lookups are retried": {
			listFails: true,
			call: func(a *config.Account) error {
				return DeleteEmailsFromMailbox(context.Background(), a, "INBOX", []uint32{5})
			},
			wantLists: 2,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := &moveServer{caps: "MOVE UIDPLUS", list: tc.list, listFails: tc.listFails}
			account := startMoveIMAPServer(t, srv)

			for range 2 {
				if err := tc.call(account); err != nil {
					t.Fatalf("action: %v", err)
				}
			}
			srv.commands(t)
			if n := srv.count("LIST"); n != tc.wantLists {
				t.Errorf("%d LIST commands for two actions, want %d", n, tc.wantLists)
			}
		})
	}
}
