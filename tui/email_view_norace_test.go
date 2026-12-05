//go:build !race

package tui

// raceEnabled is set when the tests run under the race detector, which
// allocates on its own: the allocation checks are skipped then.
const raceEnabled = false
