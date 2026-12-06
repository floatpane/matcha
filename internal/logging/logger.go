package logging

import (
	"io"
	"time"
)

const DefaultMaxEntries = 10

type Entry struct {
	Text      string
	Timestamp time.Time
}

// DisplayText prefixes the entry with its local timestamp. Entries created
// without a timestamp keep their original text for callers and test fixtures.
func (e Entry) DisplayText() string {
	if e.Timestamp.IsZero() {
		return e.Text
	}
	return e.Timestamp.Format("15:04:05") + " " + e.Text
}

type Logger interface {
	io.Writer
	MaxEntries() int
	Tail(n int) []Entry
	Subscribe() <-chan Entry
}
