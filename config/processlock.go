package config

import (
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"time"
)

// processLockWait is how long to wait for another process that holds a lock:
// one that hangs must not block this one for good. Tests shorten it.
var processLockWait = 10 * time.Second

// lockProcesses keeps other Matcha processes (the daemon, a second app, a CLI
// command) from changing path until the returned function is called. The lock
// is on a file of its own, because every write replaces path.
//
// Where locks do not work, as on some network drives, it goes ahead without
// one: two processes rarely write at the same time, but the change at hand
// would be lost for certain.
func lockProcesses(path string) (unlock func()) {
	f, err := acquireProcessLock(path)
	if err != nil {
		log.Printf("config: writing %s without a lock: %v", path, err)
		return func() {}
	}
	return func() { _ = f.Close() }
}

func acquireProcessLock(path string) (*os.File, error) {
	dir, err := cacheDir()
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	name := fnv.New64a()
	_, _ = name.Write([]byte(path))
	f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%016x", name.Sum64())), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(processLockWait)
	for delay := time.Millisecond; ; delay = min(2*delay, 50*time.Millisecond) {
		err := tryLock(f)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, errLockHeld) || time.Now().After(deadline) {
			_ = f.Close()
			return nil, err
		}
		time.Sleep(delay)
	}
}
