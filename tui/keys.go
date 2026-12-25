package tui

import "unicode/utf8"

// IsTypeableKey reports whether k is a key that types text: a single
// character or "space". Names like "esc" and modified or function keys
// ("ctrl+q", "f10") are not typeable.
func IsTypeableKey(k string) bool {
	return k == keySpaceBar || utf8.RuneCountInString(k) == 1
}

// TextTaker is a view that tells whether what is typed now goes into one of
// its inputs. The root's own letter keys act only while it does not, and never
// in a view that does not tell: there a missing shortcut would be noticed,
// while one that acts on typed text undoes a delete or a send.
type TextTaker interface {
	TakesText() bool
}
