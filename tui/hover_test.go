package tui

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestPointerPosReportsChanges(t *testing.T) {
	var p pointerPos
	if p.clear() {
		t.Fatal("clearing an unknown pointer reported a change")
	}
	if !p.set(3, 4) || !p.inside || p.x != 3 || p.y != 4 {
		t.Fatalf("set(3, 4) = %+v", p)
	}
	if p.set(3, 4) {
		t.Fatal("setting the same position reported a change")
	}
	if !p.set(5, 4) {
		t.Fatal("moving the pointer did not report a change")
	}
	if !p.set(-1, -1) || p.inside {
		t.Fatal("(-1, -1) should forget the pointer")
	}
	if p.set(-1, -1) {
		t.Fatal("leaving twice reported a change")
	}
	if !p.set(0, 0) {
		t.Fatal("the top-left cell is a valid position")
	}
}

func TestClickTrackerDetectsDoubleClicks(t *testing.T) {
	var c clickTracker
	start := time.Now()
	if c.Double(2, start) {
		t.Fatal("a first click is not a double click")
	}
	if !c.Double(2, start.Add(200*time.Millisecond)) {
		t.Fatal("a second click on the same row within the window is a double click")
	}
	if c.Double(2, start.Add(300*time.Millisecond)) {
		t.Fatal("a third click should start a new pair")
	}
	if c.Double(3, start.Add(400*time.Millisecond)) {
		t.Fatal("clicks on different rows are not a double click")
	}
	if c.Double(3, start.Add(400*time.Millisecond+doubleClickWindow)) {
		t.Fatal("clicks further apart than the window are not a double click")
	}
	var zero clickTracker
	if zero.Double(0, time.Time{}.Add(time.Millisecond)) {
		t.Fatal("an empty tracker matched row 0")
	}
}

// rawOutput runs cmd and returns what it writes to the terminal.
func rawOutput(cmd tea.Cmd) string {
	if cmd == nil {
		return ""
	}
	if raw, ok := cmd().(tea.RawMsg); ok {
		return fmt.Sprint(raw.Msg)
	}
	return ""
}

func TestPointerShapesWriteOnlyChanges(t *testing.T) {
	var s PointerShapes
	if s.Show("") != nil || s.Reset() != nil {
		t.Fatal("the default pointer is already shown")
	}
	if got := rawOutput(s.Show("pointer")); got != ansi.SetPointerShape("pointer") {
		t.Fatalf("Show(pointer) wrote %q", got)
	}
	if s.Show("pointer") != nil {
		t.Fatal("showing the same shape again wrote it again")
	}
	if got := rawOutput(s.Reset()); got != ansi.SetPointerShape("default") {
		t.Fatalf("Reset wrote %q, want the default shape", got)
	}
	if s.Show("default") != nil {
		t.Fatal("\"default\" and \"\" are the same shape")
	}
}

// TestPointerShapesConvergeWhenWritesLandOutOfOrder replays two writes in
// the order a terminal may receive them: Bubble Tea runs every command in
// its own goroutine, so a later shape can land before an earlier one.
func TestPointerShapesConvergeWhenWritesLandOutOfOrder(t *testing.T) {
	var s PointerShapes
	toPointer, toDefault := s.Show("pointer"), s.Show("")
	if cmd, ok := s.Written(toDefault()); !ok || cmd != nil {
		t.Fatalf("with a write still in flight: handled %v, rewrite %q; want handled, no rewrite", ok, rawOutput(cmd))
	}
	rewrite, ok := s.Written(toPointer()) // the stale shape landed last
	if !ok || rawOutput(rewrite) != ansi.SetPointerShape("default") {
		t.Fatalf("the terminal was left on the stale shape: handled %v, rewrite %q", ok, rawOutput(rewrite))
	}
	if cmd, ok := s.Written(rewrite()); !ok || cmd != nil {
		t.Fatalf("the rewrite settled nothing: handled %v, rewrite %q", ok, rawOutput(cmd))
	}
	if s.Show("") != nil {
		t.Fatal("the default shape is shown, but Show wrote it again")
	}
}

// TestPointerShapesInOrderWritesNeedNoRewrite checks that writes landing in
// order cost no extra write.
func TestPointerShapesInOrderWritesNeedNoRewrite(t *testing.T) {
	var s PointerShapes
	toPointer, toDefault := s.Show("pointer"), s.Show("")
	for _, msg := range []tea.Msg{toPointer(), toDefault()} {
		if cmd, ok := s.Written(msg); !ok || cmd != nil {
			t.Fatalf("in-order write: handled %v, rewrite %q; want handled, no rewrite", ok, rawOutput(cmd))
		}
	}
}

// TestPointerShapesIgnoreOtherMessages checks that Written claims only its
// own writes, so other raw output and messages go on to the views.
func TestPointerShapesIgnoreOtherMessages(t *testing.T) {
	var s PointerShapes
	s.Show("pointer")
	for _, msg := range []tea.Msg{tea.KeyPressMsg{Code: 'a'}, tea.RawMsg{Msg: "other output"}, nil} {
		if cmd, ok := s.Written(msg); ok || cmd != nil {
			t.Errorf("Written(%#v) = %v, %v; want it left alone", msg, cmd != nil, ok)
		}
	}
}
