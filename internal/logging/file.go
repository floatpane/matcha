package logging

import (
	"os"
	"path/filepath"

	"github.com/floatpane/matcha/config"
)

// maxFileSize is the size at which OpenFile rotates a log file.
const maxFileSize = 5 << 20

// FilePath returns where the log file with the given name is written.
func FilePath(name string) string {
	dir, err := config.GetCacheDir()
	if err != nil {
		return name
	}
	return filepath.Join(dir, name)
}

// OpenFile opens (creating and rotating as needed) the log file with the
// given name in the cache directory. It returns nil when the file cannot be
// opened.
func OpenFile(name string) *os.File {
	dir, err := config.GetCacheDir()
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil
	}
	path := FilePath(name)
	if info, err := os.Stat(path); err == nil && info.Size() > maxFileSize {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil
	}
	return f
}
