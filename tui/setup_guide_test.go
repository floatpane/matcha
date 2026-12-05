package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}

// Regression: Bubble Tea v2 reports the space bar as "space", so every
// "space" hint of the setup guide did nothing.
func TestSetupGuideSpaceKey(t *testing.T) {
	m := NewSetupGuide(false, false, nil, nil)
	m.Update(spaceKey)
	if m.step != setupStepFeatures {
		t.Fatalf("space on welcome: step = %d, want %d", m.step, setupStepFeatures)
	}

	m.step = setupStepShowcase
	m.showcaseTourStep = 1
	m.Update(spaceKey) // tooltip: "space next"
	if m.showcaseTourStep != 2 {
		t.Fatalf("tour step = %d, want 2", m.showcaseTourStep)
	}
	m.Update(spaceKey) // tooltip: "space skip"
	if m.showcaseTourStep != 4 {
		t.Fatalf("tour step = %d, want 4", m.showcaseTourStep)
	}
}

// No step may render other than exactly the window, and the tour's inbox
// rows (drawn in a panel) all span the pane, selected or not.
func TestSetupGuideFitsWindow(t *testing.T) {
	for _, sz := range [][2]int{{200, 60}, {120, 40}, {80, 24}, {60, 20}, {40, 12}} {
		w, h := sz[0], sz[1]
		for step := setupStepWelcome; step <= setupStepDone; step++ {
			for _, mode := range []int{0, 1} {
				m := NewSetupGuide(true, false, nil, nil)
				m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				m.step = step
				m.showcaseMode = mode
				assertFillsScreen(t, fmt.Sprintf("step %d mode %d @%dx%d", step, mode, w, h), m.View().Content, w, h)
			}
		}
	}

	m := NewSetupGuide(false, false, nil, nil)
	pane := m.viewTourInboxPane(55, 24)
	assertFillsScreen(t, "tour inbox pane", pane, 55, 24)
	rows := strippedRows(pane)
	for i, e := range demoEmails {
		row := rows[1+i]
		if !strings.Contains(row, e.from) || !strings.Contains(row, e.date) {
			t.Errorf("inbox row %d = %q, want %s's email dated %s", i, row, e.from, e.date)
		}
		if strings.Contains(row, fmt.Sprintf("%d.", i+1)) {
			t.Errorf("inbox row %d = %q still numbered", i, row)
		}
	}
	// Dates line up in one column.
	dateEnd := func(row, date string) int {
		return ansi.StringWidth(row[:strings.LastIndex(row, date)+len(date)])
	}
	end := dateEnd(rows[1], demoEmails[0].date)
	for i, e := range demoEmails {
		if got := dateEnd(rows[1+i], e.date); got != end {
			t.Errorf("row %d: date ends at column %d, want %d", i, got, end)
		}
	}
}

// sizedGuide returns a setup guide for macOS drawn at w x h on step.
func sizedGuide(w, h, step int) *SetupGuide {
	m := NewSetupGuide(true, false, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.step = step
	return m
}

// pressSetupHint runs a click's command and feeds the key it presses back.
func pressSetupHint(t *testing.T, m tea.Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("the click pressed nothing")
	}
	m.Update(cmd())
}

// Clicking an option chooses it as enter on it does.
func TestSetupGuideOptionClick(t *testing.T) {
	m := sizedGuide(80, 24, setupStepHelper)
	l := m.layout()
	if len(l.options) != 2 {
		t.Fatalf("options = %v, want install and skip", l.options)
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.optionX + 3, Y: l.optionY + 1})
	if m.helperStatus != setupStatusSkipped || m.step != setupStepMailto {
		t.Fatalf("status %d step %d, want the helper skipped and the mailto step", m.helperStatus, m.step)
	}

	m = sizedGuide(80, 24, setupStepMouse)
	l = m.layout()
	_, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.optionX, Y: l.optionY + 1})
	if chosen, ok := cmd().(MouseSupportChosenMsg); !ok || chosen.Enabled {
		t.Fatalf("clicking keyboard only sent %v", cmd())
	}
	if m.step != setupStepDone {
		t.Fatalf("step = %d, want done", m.step)
	}
}

// The footer's hints move on and back.
func TestSetupGuideFooterClicks(t *testing.T) {
	m := sizedGuide(80, 24, setupStepFeatures)
	l := m.layout()
	hint := func(press string) (int, int) {
		for _, h := range l.screen.hits {
			if h.Press == press {
				return l.screen.footerX + h.X0, l.screen.footerY
			}
		}
		t.Fatalf("no %q hint in %+v", press, l.screen.hints)
		return -1, -1
	}
	x, y := hint(keyLeft)
	_, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	pressSetupHint(t, m, cmd)
	if m.step != setupStepWelcome {
		t.Fatalf("after back: step %d, want welcome", m.step)
	}
	l = m.layout()
	x, y = hint(keyEnter)
	_, cmd = m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	pressSetupHint(t, m, cmd)
	if m.step != setupStepFeatures {
		t.Fatalf("after next: step %d, want features", m.step)
	}
}

// Back returns to the previous step this platform shows; the first step,
// the tour and a running install have no way back.
func TestSetupGuideBack(t *testing.T) {
	left := tea.KeyPressMsg{Code: tea.KeyLeft}
	m := NewSetupGuide(false, true, nil, nil) // Linux: no helper step
	m.step = setupStepMailto
	m.Update(left)
	if m.step != setupStepFeatures {
		t.Fatalf("back from mailto on Linux: step %d, want features", m.step)
	}
	m.Update(left)
	m.Update(left)
	if m.step != setupStepWelcome {
		t.Fatalf("back from welcome: step %d, want welcome", m.step)
	}

	m.step, m.showcaseTourStep = setupStepMouse, 4
	m.Update(left)
	if m.step != setupStepShowcase || m.showcaseTourStep != 0 {
		t.Fatalf("back from mouse: step %d tour %d, want the tour from its start", m.step, m.showcaseTourStep)
	}
	m.Update(left)
	if m.step != setupStepShowcase {
		t.Fatal("left must not leave the tour")
	}

	m.step, m.mailtoStatus = setupStepMailto, setupStatusRunning
	m.Update(left)
	if m.step != setupStepMailto {
		t.Fatal("left must not leave a running install")
	}
}

// The mouse step's cursor picks the answer enter gives.
func TestSetupGuideMouseCursor(t *testing.T) {
	m := sizedGuide(80, 24, setupStepMouse)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if chosen, ok := cmd().(MouseSupportChosenMsg); !ok || chosen.Enabled {
		t.Fatalf("enter on keyboard only sent %v", cmd())
	}
}

// batchMsgs runs cmd and the commands of a batch it returns, and lists the
// messages they produce.
func batchMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	msgs := make([]tea.Msg, 0, len(batch))
	for _, c := range batch {
		msgs = append(msgs, batchMsgs(c)...)
	}
	return msgs
}

// The spinner turns only while an install runs: an idle guide starts no
// ticks and lets a stray one drop, an install starts them, and they stop
// once it is over.
func TestSetupGuideSpinsOnlyWhileInstalling(t *testing.T) {
	m := sizedGuide(80, 24, setupStepHelper)
	m.doInstallHelper = func() error { return nil }
	if m.Init() != nil {
		t.Fatal("an idle guide should not start the spinner")
	}
	if _, cmd := m.Update(m.spin.Tick()); cmd != nil {
		t.Fatal("a tick while idle should not schedule another")
	}

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.helperStatus != setupStatusRunning {
		t.Fatalf("helper status = %d, want running", m.helperStatus)
	}
	var tick, done tea.Msg
	for _, msg := range batchMsgs(cmd) {
		switch msg.(type) {
		case spinner.TickMsg:
			tick = msg
		case setupGuideHelperDoneMsg:
			done = msg
		}
	}
	if tick == nil || done == nil {
		t.Fatalf("starting the install should run it and start the spinner, got %v", batchMsgs(cmd))
	}
	if _, next := m.Update(tick); next == nil {
		t.Fatal("the spinner should keep turning while the install runs")
	}
	m.Update(done)
	if _, next := m.Update(m.spin.Tick()); next != nil {
		t.Fatal("the spinner should stop once the install is over")
	}
}

// The tooltip's hints press their keys.
func TestSetupGuideTourHintClick(t *testing.T) {
	m := sizedGuide(80, 24, setupStepShowcase)
	m.showcaseTourStep = 1
	l := m.tourLayout()
	if l.hintY < 0 || len(l.hits) == 0 {
		t.Fatal("the tooltip's hints are not drawn")
	}
	_, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.hintX + l.hits[0].X0, Y: l.hintY})
	pressSetupHint(t, m, cmd)
	if m.showcaseTourStep != 2 {
		t.Fatalf("tour step = %d, want 2", m.showcaseTourStep)
	}
}

// Hover lights options and hints only; the cursor's option looks the same
// hovered or not.
func TestSetupGuideHover(t *testing.T) {
	m := sizedGuide(80, 24, setupStepHelper)
	l := m.layout()
	before := m.View().Content
	if m.Hover(l.optionX+2, l.optionY) {
		t.Fatal("hovering the cursor's option should not redraw")
	}
	if !m.Hover(l.optionX+2, l.optionY+1) {
		t.Fatal("hovering the other option should light it")
	}
	if m.Hover(l.optionX+5, l.optionY+1) {
		t.Fatal("moving along the same option should not redraw")
	}
	if m.PointerShape() != pointerShapeHand {
		t.Fatal("pointer over an option should be a hand")
	}
	hovered := m.View().Content
	if hovered == before || ansi.Strip(hovered) != ansi.Strip(before) {
		t.Fatal("hover should restyle the option, nothing else")
	}
	if !m.Hover(-1, -1) || m.View().Content != before {
		t.Fatal("the pointer leaving should restore the view")
	}

	m.step, m.showcaseTourStep = setupStepShowcase, 0
	tl := m.tourLayout()
	if !m.Hover(tl.hintX+tl.hits[0].X0, tl.hintY) {
		t.Fatal("hovering the tooltip's hint should light it")
	}
}

// The tour's inbox rows keep a blank cell between their last column and the
// panel's right border, as the real inbox does: the date never touches it.
func TestSetupTourRowsKeepTrail(t *testing.T) {
	m := sizedGuide(120, 36, setupStepDone)
	h := len(demoEmails) + 2
	for _, w := range []int{120, 80, 55, 40, 30} {
		rows := strings.Split(ansi.Strip(m.viewTourInboxPane(w, h)), "\n")
		if len(rows) != h {
			t.Fatalf("@%d: the pane has %d rows, want %d", w, len(rows), h)
		}
		cols := tourColumns(w - 2)
		for i, e := range demoEmails {
			row := rows[i+1]
			if got := ansi.StringWidth(row); got != w {
				t.Errorf("@%d row %d is %d cells wide: %q", w, i, got, row)
			}
			end := " │"
			if cols.date > 0 {
				end = e.date + end
			}
			if !strings.HasSuffix(row, end) {
				t.Errorf("@%d row %d should end with %q: %q", w, i, end, row)
			}
		}
	}
}
