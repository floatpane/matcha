package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/internal/testhome"
)

func newTestMarketplace() Marketplace {
	RebuildStyles()
	return Marketplace{
		installed: map[string]bool{},
		width:     80,
		height:    24,
		state:     marketplaceReady,
		entries:   mpEntries(20, "zero"),
	}
}

func marketplaceRowOf(t *testing.T, mp Marketplace, needle string) int {
	t.Helper()
	for i, line := range strings.Split(ansi.Strip(mp.View().Content), "\n") {
		if strings.Contains(line, needle) {
			return i
		}
	}
	t.Fatalf("%q not rendered", needle)
	return -1
}

// TestMarketplaceClickMapsRenderedRows clicks entries with the default logo
// and with a plugin banner of another height, and clicks the footer, which
// must not select (or install) entries that are not on screen.
func TestMarketplaceClickMapsRenderedRows(t *testing.T) {
	old := uiProvider
	defer func() { uiProvider = old }()
	for _, banner := range []string{"", "ONE\nTWO\nTHREE"} {
		uiProvider = nil
		if banner != "" {
			uiProvider = &stubUIProvider{banner: banner}
		}
		mp := newTestMarketplace()

		row := marketplaceRowOf(t, mp, "Plugin otherc")
		model, _ := mp.Update(tea.MouseClickMsg{X: 6, Y: row, Button: tea.MouseLeft})
		mp = model.(Marketplace)
		if mp.cursor != 2 {
			t.Fatalf("banner %q: clicking otherc selected %d", banner, mp.cursor)
		}

		footer := marketplaceRowOf(t, mp, "/20")
		for y := footer; y < mp.height; y++ {
			model, _ = mp.Update(tea.MouseClickMsg{X: 6, Y: y, Button: tea.MouseLeft})
			mp = model.(Marketplace)
			model, _ = mp.Update(tea.MouseClickMsg{X: 6, Y: y, Button: tea.MouseLeft})
			mp = model.(Marketplace)
			if mp.cursor != 2 || mp.confirmingInstall {
				t.Fatalf("banner %q: footer row %d selected %d (install prompt %v)", banner, y, mp.cursor, mp.confirmingInstall)
			}
		}
	}
}

// TestMarketplaceMouseIgnoredBehindDialog keeps the entry a prompt is about
// from changing under it.
func TestMarketplaceMouseIgnoredBehindDialog(t *testing.T) {
	mp := newTestMarketplace()
	model, _ := mp.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mp = model.(Marketplace)
	if !mp.confirmingInstall {
		t.Fatal("enter should ask to install")
	}
	model, _ = mp.Update(tea.MouseWheelMsg{X: 6, Y: 15, Button: tea.MouseWheelDown})
	mp = model.(Marketplace)
	model, _ = mp.Update(tea.MouseClickMsg{X: 6, Y: 15, Button: tea.MouseLeft})
	mp = model.(Marketplace)
	if mp.cursor != 0 || mp.installTarget.Name != "zero" {
		t.Fatalf("mouse moved the cursor behind the prompt (cursor %d, target %q)", mp.cursor, mp.installTarget.Name)
	}
}

// TestMarketplaceStatusClears drops "Installing…" on failure, expires result
// messages, and shows notifications in the status line when standalone.
func TestMarketplaceStatusClears(t *testing.T) {
	mp := newTestMarketplace()
	mp.confirmingInstall = true
	mp.installTarget = mp.entries[0]
	model, _ := mp.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	mp = model.(Marketplace)
	if mp.status == "" {
		t.Fatal("confirming should show progress")
	}

	model, _ = mp.Update(PluginInstalledMsg{Name: "zero", Err: errors.New("offline")})
	mp = model.(Marketplace)
	if mp.status != "" {
		t.Fatalf("a failed install left %q in the status line", mp.status)
	}

	model, cmd := mp.Update(PluginInstalledMsg{Name: "zero"})
	mp = model.(Marketplace)
	if mp.status == "" || cmd == nil {
		t.Fatal("success should show a message that expires")
	}
	model, _ = mp.Update(mpStatusClearMsg{seq: mp.statusSeq})
	mp = model.(Marketplace)
	if mp.status != "" {
		t.Fatal("the success message should expire")
	}

	mp.standalone = true
	model, _ = mp.Update(NotifyMsg{Message: "registry unavailable"})
	mp = model.(Marketplace)
	if mp.status != "registry unavailable" {
		t.Fatalf("standalone marketplace should show notifications, got %q", mp.status)
	}
}

// newHoverMarketplace is the test marketplace with the mouse state that
// NewMarketplace gives it.
func newHoverMarketplace() Marketplace {
	mp := newTestMarketplace()
	mp.mouse = &mpMouse{}
	return mp
}

// TestMarketplaceZeroValueMouse drives a zero Marketplace, which has no
// mouse state, with the pointer and the mouse: nothing may panic, and
// hover never reports a change.
func TestMarketplaceZeroValueMouse(t *testing.T) {
	var mp Marketplace
	if mp.Hover(6, 6) || mp.Hover(-1, -1) {
		t.Fatal("a zero marketplace has no hover to change")
	}
	if got := mp.PointerShape(); got != "" {
		t.Fatalf("pointer shape of a zero marketplace is %q", got)
	}
	_ = mp.View()
	for _, msg := range []tea.Msg{
		tea.MouseClickMsg{X: 6, Y: 6, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: 6, Y: 7, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: 6, Y: 7, Button: tea.MouseLeft},
		tea.MouseWheelMsg{X: 6, Y: 7, Button: tea.MouseWheelDown},
	} {
		model, _ := mp.Update(msg)
		mp = model.(Marketplace)
	}
	_ = mp.View()
}

// TestMarketplaceHoverHighlightsWithoutMoving hovers an entry: the hover
// restyles it but leaves the cursor, both rows of the entry are the same
// target, and the pointer leaving clears the hover. Copies of the model
// share the pointer, as the program keeps the model by value.
func TestMarketplaceHoverHighlightsWithoutMoving(t *testing.T) {
	mp := newHoverMarketplace()
	before := mp.View().Content
	row := marketplaceRowOf(t, mp, "Plugin otherc")
	if !mp.Hover(6, row) {
		t.Fatal("hovering an entry should report a change")
	}
	if mp.Hover(6, row+1) {
		t.Fatal("moving to the entry's second row should report no change")
	}
	if mp.cursor != 0 {
		t.Fatalf("hover moved the cursor to %d", mp.cursor)
	}
	if got := mp.PointerShape(); got != listScreenPointer {
		t.Fatalf("pointer over an entry is %q", got)
	}
	if mp.View().Content == before {
		t.Fatal("the hovered entry should be highlighted")
	}
	if !mp.Hover(-1, -1) {
		t.Fatal("the pointer leaving should clear the hover")
	}
	if mp.View().Content != before || mp.PointerShape() != "" {
		t.Fatal("clearing the hover should restore the view and the pointer")
	}
}

// TestMarketplaceScrollbarClickAndDrag scrolls the entries with the
// scrollbar: a press low on the track jumps down (the cursor follows into
// view), dragging the thumb to the top scrolls back, and the release ends
// the drag.
func TestMarketplaceScrollbarClickAndDrag(t *testing.T) {
	mp := newHoverMarketplace()
	f := mp.frame()
	bar := f.scrollbar(Scrollbar{}, false)
	top, height := f.scrollPanel(&bar).ScrollTrack()
	x, trackTop := f.panel.ScrollbarColumn(), f.panelY+top

	model, _ := mp.Update(tea.MouseClickMsg{X: x, Y: trackTop + height - 1, Button: tea.MouseLeft})
	mp = model.(Marketplace)
	start, end := mp.window()
	if start == 0 {
		t.Fatal("a press low on the track should scroll down")
	}
	if mp.cursor < start || mp.cursor >= end {
		t.Fatalf("the cursor %d is outside the entries shown, %d..%d", mp.cursor, start, end)
	}
	model, _ = mp.Update(tea.MouseMotionMsg{X: x, Y: trackTop, Button: tea.MouseLeft})
	mp = model.(Marketplace)
	if start, _ = mp.window(); start != 0 {
		t.Fatalf("dragging to the top left the list at entry %d", start)
	}
	model, _ = mp.Update(tea.MouseReleaseMsg{X: x, Y: trackTop, Button: tea.MouseLeft})
	if model.(Marketplace).mouse.bar.Dragging() {
		t.Fatal("the release should end the drag")
	}
}

// TestMarketplaceInstallDialogButtons answers the install confirmation
// with the mouse: No closes it, Yes starts the install.
func TestMarketplaceInstallDialogButtons(t *testing.T) {
	mp := newHoverMarketplace()
	model, _ := mp.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mp = model.(Marketplace)
	_, noX, y := confirmButtonCells(t, mp.View().Content)
	model, _ = mp.Update(tea.MouseClickMsg{X: noX, Y: y, Button: tea.MouseLeft})
	mp = model.(Marketplace)
	if mp.confirmingInstall {
		t.Fatal("clicking No should close the confirmation")
	}

	model, _ = mp.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mp = model.(Marketplace)
	yesX, _, y := confirmButtonCells(t, mp.View().Content)
	model, cmd := mp.Update(tea.MouseClickMsg{X: yesX, Y: y, Button: tea.MouseLeft})
	mp = model.(Marketplace)
	if mp.confirmingInstall || cmd == nil || mp.status == "" {
		t.Fatal("clicking Yes should start the install")
	}
}

// TestMarketplaceViewFitsScreen draws every state at several sizes:
// always exactly the screen.
func TestMarketplaceViewFitsScreen(t *testing.T) {
	for _, size := range [][2]int{{120, 36}, {80, 24}, {40, 12}} {
		w, h := size[0], size[1]
		mp := newHoverMarketplace()
		mp.width, mp.height = w, h
		assertExactSize(t, "marketplace", mp.View().Content, w, h)
		mp.confirmingDelete, mp.deleteTarget = true, "zero"
		assertExactSize(t, "marketplace delete", mp.View().Content, w, h)
		mp.confirmingDelete = false
		mp.state = marketplaceLoading
		assertExactSize(t, "marketplace loading", mp.View().Content, w, h)
		mp.state = marketplaceError
		assertExactSize(t, "marketplace error", mp.View().Content, w, h)
	}
}

// TestMarketplaceSpinnerTicksWhileLoading opens the marketplace: its
// spinner turns while the registry loads, and its ticks stop once the
// entries arrive.
func TestMarketplaceSpinnerTicksWhileLoading(t *testing.T) {
	testhome.Use(t, t.TempDir())
	model, _ := NewMarketplace(false).Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mp := model.(Marketplace)
	if mp.Init() == nil {
		t.Fatal("Init should fetch the registry and start the spinner")
	}
	before := mp.View().Content
	model, cmd := mp.Update(mp.spin.Tick())
	mp = model.(Marketplace)
	if cmd == nil {
		t.Fatal("the spinner should go on ticking while the registry loads")
	}
	if mp.View().Content == before {
		t.Fatal("a tick should turn the spinner")
	}

	model, _ = mp.Update(RegistryFetchedMsg{Entries: mpEntries(3, "zero")})
	mp = model.(Marketplace)
	if mp.state != marketplaceReady {
		t.Fatal("the entries should end the loading")
	}
	if _, cmd = mp.Update(mp.spin.Tick()); cmd != nil {
		t.Fatal("the spinner should stop ticking once the entries arrived")
	}
}

// TestMarketplaceHoverReusesLayout moves the pointer around: the screen
// is laid out once for all the moves and PointerShape reuses what Hover
// found, until Update hands back a changed marketplace.
func TestMarketplaceHoverReusesLayout(t *testing.T) {
	mp := newHoverMarketplace()
	row := marketplaceRowOf(t, mp, "Plugin otherc")
	mp.Hover(6, row)
	kept := mp.mouse.hover
	if kept == nil || mp.PointerShape() != listScreenPointer {
		t.Fatal("an entry should take the pointer hand")
	}
	mp.Hover(7, row+1)
	mp.Hover(-1, -1)
	mp.Hover(6, row)
	if mp.PointerShape(); mp.mouse.hover != kept {
		t.Fatal("pointer moves should reuse the layout")
	}

	model, _ := mp.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	mp = model.(Marketplace)
	if mp.mouse.hover != nil {
		t.Fatal("Update should drop the kept layout")
	}
	if got := mp.PointerShape(); got != listScreenPointer {
		t.Fatalf("the pointer still rests on an entry, yet asks for %q", got)
	}
}

// TestMarketplaceHoverOnSelectedEntryReportsNoChange hovers the selected
// entry, whose selection colors win over the hover: Hover reports no
// change, while the pointer hand still shows it can be clicked.
func TestMarketplaceHoverOnSelectedEntryReportsNoChange(t *testing.T) {
	mp := newHoverMarketplace()
	before := mp.View().Content
	row := marketplaceRowOf(t, mp, mp.entries[mp.cursor].Title)
	if mp.Hover(6, row) || mp.View().Content != before {
		t.Fatal("hovering the selected entry should change nothing")
	}
	if mp.PointerShape() != listScreenPointer {
		t.Fatal("the selected entry is still clickable")
	}
}
