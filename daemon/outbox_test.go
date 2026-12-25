package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/internal/testhome"
)

const outboxAccountID = "acc1"

func newOutboxDaemon(t *testing.T) *Daemon {
	t.Helper()
	return New(&config.Config{Accounts: []config.Account{{
		ID:              outboxAccountID,
		Email:           "user@example.com",
		ServiceProvider: "gmail",
	}}})
}

func isolateOutbox(t *testing.T) string {
	t.Helper()
	testhome.Use(t, t.TempDir())
	dir, err := config.GetCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "outbox")
}

func stubDelivery(t *testing.T, fn func(daemonrpc.SendEmailParams) error) {
	t.Helper()
	orig := deliverEmail
	t.Cleanup(func() { deliverEmail = orig })
	deliverEmail = func(_ *config.Account, p daemonrpc.SendEmailParams) ([]byte, error) {
		return []byte("raw"), fn(p)
	}
}

func queueEmail(t *testing.T, d *Daemon, delaySeconds int, draftID string) string {
	t.Helper()
	raw, err := json.Marshal(daemonrpc.QueueEmailParams{
		Email: daemonrpc.SendEmailParams{
			AccountID: outboxAccountID,
			To:        []string{"to@example.com"},
			Subject:   "Hello",
			Body:      "body",
			DraftID:   draftID,
		},
		DelaySeconds: delaySeconds,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.handleQueueEmail(context.Background(), nil, raw)
	if err != nil {
		t.Fatalf("handleQueueEmail: %v", err)
	}
	return res.(daemonrpc.QueueEmailResult).JobID
}

func outboxEntry(d *Daemon, id string) *OutboxEntry {
	d.outboxMu.Lock()
	defer d.outboxMu.Unlock()
	return d.outbox[id]
}

func TestOutbox_SurvivesRestart(t *testing.T) {
	dir := isolateOutbox(t)
	id := queueEmail(t, newOutboxDaemon(t), 3600, "draft-1")

	d := newOutboxDaemon(t)
	d.loadOutbox()
	entry := outboxEntry(d, id)
	if entry == nil {
		t.Fatal("queued email was not restored after the daemon restarted")
	}
	if entry.Params.Subject != "Hello" || entry.Params.DraftID != "draft-1" || len(entry.Params.To) != 1 {
		t.Errorf("restored params = %+v", entry.Params)
	}
	if time.Until(entry.SendAt) < 50*time.Minute {
		t.Errorf("restored SendAt = %v, want about an hour from now", entry.SendAt)
	}

	if _, err := d.handleCancelEmail(context.Background(), nil, json.RawMessage(`{"job_id":"`+id+`"}`)); err != nil {
		t.Fatalf("handleCancelEmail: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("outbox file after cancel: err = %v, want it removed", err)
	}
	d = newOutboxDaemon(t)
	d.loadOutbox()
	if outboxEntry(d, id) != nil {
		t.Error("cancelled email came back after a restart")
	}
}

// TestOutbox_SameJobIsQueuedOnce: a client that lost the connection asks
// again with the same job ID.
func TestOutbox_SameJobIsQueuedOnce(t *testing.T) {
	isolateOutbox(t)
	sending, release := make(chan struct{}), make(chan struct{})
	stubDelivery(t, func(daemonrpc.SendEmailParams) error {
		sending <- struct{}{}
		<-release
		return nil
	})
	const job = "7f1c2b7e-4b0e-4c43-9a52-6f0c1f3f7a10"
	ask := func(d *Daemon) {
		t.Helper()
		params := json.RawMessage(`{"email":{"account_id":"` + outboxAccountID + `"},"job_id":"` + job + `"}`)
		res, err := d.handleQueueEmail(context.Background(), nil, params)
		if err != nil || res.(daemonrpc.QueueEmailResult).JobID != job {
			t.Fatalf("handleQueueEmail = %v, %v; want job %s", res, err, job)
		}
	}

	ask(newOutboxDaemon(t)) // which crashes before it answers

	d := newOutboxDaemon(t)
	d.loadOutbox()
	queued := outboxEntry(d, job)
	ask(d)
	if outboxEntry(d, job) != queued {
		t.Fatal("an email that is still queued was queued again")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.processOutbox(ctx)
	<-sending
	ask(d)
	if outboxEntry(d, job) != nil {
		t.Fatal("an email that is being sent was queued again")
	}
	release <- struct{}{}
	if !d.finishWork() {
		t.Fatal("the send never ended")
	}
	ask(d)
	if outboxEntry(d, job) != nil {
		t.Fatal("an email that was sent was queued again")
	}
}

// TestOutbox_JobIDIsNoPath: the job ID names a file.
func TestOutbox_JobIDIsNoPath(t *testing.T) {
	isolateOutbox(t)
	d := newOutboxDaemon(t)
	if _, err := d.handleQueueEmail(context.Background(), nil, json.RawMessage(`{"job_id":"../../config"}`)); err == nil {
		t.Error("a path was accepted as a job ID")
	}
	if len(d.outbox) != 0 {
		t.Error("an email with a bad job ID was queued")
	}
}

func TestOutbox_FilesArePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	dir := isolateOutbox(t)
	id := queueEmail(t, newOutboxDaemon(t), 3600, "")

	info, err := os.Stat(filepath.Join(dir, id+".json"))
	if err != nil {
		t.Fatalf("outbox file not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("outbox file mode = %v, want 0600", info.Mode().Perm())
	}
	info, err = os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("outbox dir mode = %v, want 0700", info.Mode().Perm())
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".*"))
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestOutbox_SkipsUnreadableFiles(t *testing.T) {
	dir := isolateOutbox(t)
	id := queueEmail(t, newOutboxDaemon(t), 3600, "")
	for name, content := range map[string]string{
		"corrupt.json":   "{not json",
		"empty.json":     "",
		"mismatch.json":  `{"ID":"other","Params":{},"SendAt":"2030-01-01T00:00:00Z"}`,
		"unrelated.txt":  "x",
		".stale.tmp-123": "{}",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o700); err != nil {
		t.Fatal(err)
	}

	d := newOutboxDaemon(t)
	d.loadOutbox()
	if outboxEntry(d, id) == nil || len(d.outbox) != 1 {
		t.Errorf("outbox after load has %d entries, want only %s", len(d.outbox), id)
	}
}

func TestOutbox_MissingDirectoryIsEmpty(t *testing.T) {
	isolateOutbox(t)
	d := newOutboxDaemon(t)
	d.loadOutbox()
	if len(d.outbox) != 0 {
		t.Errorf("outbox = %v, want empty", d.outbox)
	}
}

func TestOutbox_RestoredDueEntryIsSent(t *testing.T) {
	dir := isolateOutbox(t)
	id := queueEmail(t, newOutboxDaemon(t), 0, "")

	sent := make(chan string, 1)
	stubDelivery(t, func(p daemonrpc.SendEmailParams) error {
		sent <- p.Subject
		return nil
	})
	d := newOutboxDaemon(t)
	d.loadOutbox()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.processOutbox(ctx)

	select {
	case subject := <-sent:
		if subject != "Hello" {
			t.Errorf("sent subject = %q", subject)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restored email was never sent")
	}
	waitForRemoval(t, filepath.Join(dir, id+".json"))
}

func waitForRemoval(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%s still exists after the send finished", path)
}

func saveTestDraft(t *testing.T, id string) {
	t.Helper()
	if err := config.SaveDraft(config.Draft{ID: id, Subject: "Hello"}); err != nil {
		t.Fatal(err)
	}
}

func TestOutbox_DraftDeletedOnlyAfterSuccessfulSend(t *testing.T) {
	for name, tc := range map[string]struct {
		deliverErr error
		wantDraft  bool
	}{
		"sent":   {nil, false},
		"failed": {errors.New("550 rejected"), true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := isolateOutbox(t)
			saveTestDraft(t, "draft-1")
			saveTestDraft(t, "other")
			d := newOutboxDaemon(t)
			id := queueEmail(t, d, 0, "draft-1")
			stubDelivery(t, func(daemonrpc.SendEmailParams) error { return tc.deliverErr })

			d.sendOutboxEntry(outboxEntry(d, id))

			if got := config.GetDraft("draft-1") != nil; got != tc.wantDraft {
				t.Errorf("draft kept = %v, want %v", got, tc.wantDraft)
			}
			if config.GetDraft("other") == nil {
				t.Error("an unrelated draft was deleted")
			}
			if _, err := os.Stat(filepath.Join(dir, id+".json")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("outbox file after the send settled: err = %v, want it removed", err)
			}
		})
	}
}

func TestOutbox_SentWithMissingDraftIsFine(t *testing.T) {
	isolateOutbox(t)
	d := newOutboxDaemon(t)
	id := queueEmail(t, d, 0, "gone")
	var delivered bool
	stubDelivery(t, func(daemonrpc.SendEmailParams) error { delivered = true; return nil })

	d.sendOutboxEntry(outboxEntry(d, id))
	if !delivered {
		t.Fatal("email was not delivered")
	}
}

// TestOutbox_FileGoesRightAfterDelivery: a stop while the sent email is
// still being copied to the Sent folder must not send it again on restart,
// nor leave it in Drafts.
func TestOutbox_FileGoesRightAfterDelivery(t *testing.T) {
	dir := isolateOutbox(t)
	saveTestDraft(t, "draft-1")
	d := New(&config.Config{Accounts: []config.Account{{ID: outboxAccountID, Email: "user@example.com"}}})
	id := queueEmail(t, d, 0, "draft-1")
	stubDelivery(t, func(daemonrpc.SendEmailParams) error { return nil })
	orig := appendToSent
	t.Cleanup(func() { appendToSent = orig })
	appendToSent = func(*config.Account, []byte) error {
		if _, err := os.Stat(filepath.Join(dir, id+".json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("outbox file while copying to Sent: err = %v, want it gone", err)
		}
		if config.GetDraft("draft-1") != nil {
			t.Error("the draft is still there while copying to Sent, want it gone")
		}
		return nil
	}

	d.sendOutboxEntry(outboxEntry(d, id))
}

// TestOutbox_FailedSendNotifies: with no app open to show the error, the
// user hears of it on the desktop, as far as the settings allow.
func TestOutbox_FailedSendNotifies(t *testing.T) {
	const text = `Email "Hello" was not sent and was kept in Drafts: 550 rejected`
	for name, tc := range map[string]struct {
		disabled, silent, appOpen bool
		want                      string
	}{
		"no app":   {want: text + ", sound true"},
		"silent":   {silent: true, want: text + ", sound false"},
		"disabled": {disabled: true},
		"app open": {appOpen: true},
	} {
		t.Run(name, func(t *testing.T) {
			isolateOutbox(t)
			stubDelivery(t, func(daemonrpc.SendEmailParams) error { return errors.New("550 rejected") })
			var got string
			orig := notifyDesktop
			t.Cleanup(func() { notifyDesktop = orig })
			notifyDesktop = func(_, body string, sound bool) error {
				got += fmt.Sprintf("%s, sound %v", body, sound)
				return nil
			}
			d := newOutboxDaemon(t)
			d.config.DisableNotifications, d.config.SilentNotifications = tc.disabled, tc.silent
			if tc.appOpen {
				// The reply shows that the daemon knows the client.
				roundTrip(t, serveDaemon(t, d), &daemonrpc.Request{ID: 1, Method: daemonrpc.MethodPing})
			}
			id := queueEmail(t, d, 0, "draft-1")
			d.sendOutboxEntry(outboxEntry(d, id))
			if got != tc.want {
				t.Errorf("notification = %q, want %q", got, tc.want)
			}
		})
	}
}
