package daemon

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/notify"
)

const (
	outboxDirName = "outbox"
	outboxFileExt = ".json"
	outboxTmpMark = ".tmp-"
)

// notifyDesktop shows a desktop notification; tests replace it.
var notifyDesktop = notify.Send

// outboxDir returns the directory holding one file per queued email, so a
// queued email outlives the daemon. It sits with the drafts in the cache
// directory, not with the settings, which people often keep in git.
func outboxDir() (string, error) {
	dir, err := config.GetCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, outboxDirName), nil
}

func outboxPath(dir, id string) string {
	return filepath.Join(dir, id+outboxFileExt)
}

// saveOutboxEntry writes entry to its own file, atomically: a crash leaves
// either no file or the whole one, never a partial email.
func saveOutboxEntry(entry *OutboxEntry) (err error) {
	dir, err := outboxDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+entry.ID+outboxTmpMark+"*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), outboxPath(dir, entry.ID))
}

// removeOutboxEntry deletes the file of the email id once it was cancelled,
// sent, or failed for good.
func removeOutboxEntry(id string) {
	dir, err := outboxDir()
	if err != nil {
		log.Printf("daemon: outbox dir: %v", err)
		return
	}
	if err := os.Remove(outboxPath(dir, id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("daemon: remove outbox file for %s: %v", id, err)
	}
}

// loadOutbox puts the emails queued before the daemon last stopped back in
// the outbox; those whose send time has passed go out on the next tick.
// Files that cannot be read are logged and left alone.
func (d *Daemon) loadOutbox() {
	dir, err := outboxDir()
	if err != nil {
		log.Printf("daemon: outbox dir: %v", err)
		return
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("daemon: read outbox: %v", err)
		}
		return
	}

	d.outboxMu.Lock()
	defer d.outboxMu.Unlock()
	for _, f := range files {
		name := f.Name()
		path := filepath.Join(dir, name)
		if strings.HasPrefix(name, ".") && strings.Contains(name, outboxTmpMark) {
			_ = os.Remove(path) // a write the daemon did not live to finish
			continue
		}
		id, ok := strings.CutSuffix(name, outboxFileExt)
		if !ok || f.IsDir() {
			continue
		}
		entry, err := readOutboxEntry(path)
		if err != nil {
			log.Printf("daemon: skipping outbox file %s: %v", path, err)
			continue
		}
		if entry.ID != id {
			log.Printf("daemon: skipping outbox file %s: it holds email %q", path, entry.ID)
			continue
		}
		d.outbox[id] = entry
		d.jobs.Store(id, nil)
		log.Printf("daemon: restored queued email %s", id)
	}
}

func readOutboxEntry(path string) (*OutboxEntry, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- inside the outbox directory
	if err != nil {
		return nil, err
	}
	var entry OutboxEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, err
	}
	return &entry, nil
}
