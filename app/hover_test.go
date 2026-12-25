package app

import (
	"errors"
	"fmt"
	"image/color"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/palette"
	"github.com/floatpane/matcha/tui"
)

// switchViewMsg makes a hoverView hand over to its next view.
type switchViewMsg struct{}

// hoverView is a view that shows hover: it draws the row under the pointer
// and asks for the hand pointer over row 2. It logs hover calls and the
// messages it receives in order, and counts its renders.
type hoverView struct {
	row     int // the hovered row, -1 for none
	log     []string
	renders int
	next    tea.Model
	// nextKey, when set, is a key that hands over to next too, the way a
	// screen's back key leaves it.
	nextKey string
}

func newHoverView() *hoverView { return &hoverView{row: -1} }

func (v *hoverView) Init() tea.Cmd   { return nil }
func (v *hoverView) TakesText() bool { return false }

func (v *hoverView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		v.log = append(v.log, "key "+msg.String())
		if v.nextKey != "" && msg.String() == v.nextKey && v.next != nil {
			return v.next, nil
		}
	case tea.MouseMsg:
		v.log = append(v.log, fmt.Sprintf("%T", msg))
	case switchViewMsg:
		if v.next != nil {
			return v.next, nil
		}
	}
	return v, nil
}

func (v *hoverView) View() tea.View {
	v.renders++
	return tea.NewView(fmt.Sprintf("hovered row %d", v.row))
}

// Hover changes the screen only when the pointer moves to another row.
func (v *hoverView) Hover(x, y int) bool {
	v.log = append(v.log, fmt.Sprintf("hover %d,%d", x, y))
	changed := y != v.row
	v.row = y
	return changed
}

func (v *hoverView) PointerShape() string {
	if v.row == 2 {
		return "pointer"
	}
	return ""
}

// hovers returns the hover calls the view logged.
func (v *hoverView) hovers() []string {
	var hovers []string
	for _, entry := range v.log {
		if strings.HasPrefix(entry, "hover ") {
			hovers = append(hovers, entry)
		}
	}
	return hovers
}

func newHoverModel(t *testing.T) (*Model, *hoverView) {
	t.Helper()
	m := newTestModel(t)
	v := newHoverView()
	m.current = v
	return m, v
}

func move(m *Model, x, y int) tea.Cmd {
	_, cmd := m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseNone})
	return cmd
}

func TestHoverThatChangesNothingReusesTheFrame(t *testing.T) {
	m, v := newHoverModel(t)
	m.View()
	move(m, 5, 3)
	first := m.View()
	if v.renders != 2 || first.Content != "hovered row 3" {
		t.Fatalf("a hover that changed the view was not rendered: %d renders, %q", v.renders, first.Content)
	}
	move(m, 9, 3) // the same row
	if again := m.View(); v.renders != 2 || !reflect.DeepEqual(again, first) {
		t.Fatalf("a hover that changed nothing rendered again (%d renders)", v.renders)
	}
	for _, entry := range v.log {
		if strings.HasPrefix(entry, "tea.MouseMotionMsg") {
			t.Fatal("pointer moves without a button should not reach the view's Update")
		}
	}
	m.View()
	if v.renders != 3 {
		t.Fatal("the saved frame should only stand in for the one render after the hover")
	}
	m.Update(switchViewMsg{})
	m.View()
	if v.renders != 4 {
		t.Fatal("an ordinary message should render again")
	}
}

func TestHoverOverTheLogPanelLeavesTheView(t *testing.T) {
	m := NewModel(nil, nil, nil, true, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.contentHeight() >= 30 {
		t.Fatalf("the log panel takes no room (content height %d)", m.contentHeight())
	}
	v := newHoverView()
	m.current = v
	move(m, 5, 3)
	move(m, 5, m.contentHeight())
	if got := v.hovers(); !reflect.DeepEqual(got, []string{"hover 5,3", "hover -1,-1"}) {
		t.Fatalf("hovers = %q; over the log panel the pointer has left the view", got)
	}
}

func TestKeyPressClearsHoverFirst(t *testing.T) {
	m, v := newHoverModel(t)
	move(m, 5, 2)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	want := []string{"hover 5,2", "hover -1,-1", "key x", "key y"}
	if !reflect.DeepEqual(v.log, want) {
		t.Fatalf("view saw %q, want %q", v.log, want)
	}
	if raw, _ := rawAndQuit(cmd); !strings.Contains(raw, ansi.SetPointerShape("default")) {
		t.Fatalf("clearing hover should restore the default pointer, wrote %q", raw)
	}
}

// TestHintClickKeepsTheHover checks that a key pressed by clicking its key
// hint is no typing: the pointer still rests on the hint, so the view keeps
// its hover, is hovered where the pointer rests again once it handled the
// key, and the hand pointer stays. A typed key still hides both.
func TestHintClickKeepsTheHover(t *testing.T) {
	m, v := newHoverModel(t)
	move(m, 5, 2)
	_, cmd := m.Update(tui.HintPressMsg{Key: tea.KeyPressMsg{Code: 'x', Text: "x"}})
	want := []string{"hover 5,2", "key x", "hover 5,2"}
	if !reflect.DeepEqual(v.log, want) {
		t.Fatalf("view saw %q, want %q", v.log, want)
	}
	if raw, _ := rawAndQuit(cmd); raw != "" {
		t.Fatalf("a hint click wrote %q; the hand pointer should stay", raw)
	}
	if got := m.pointerShape(); got != "pointer" {
		t.Fatalf("pointer shape %q after a hint click, want the hand pointer", got)
	}

	_, cmd = m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	want = []string{"hover 5,2", "key x", "hover 5,2", "hover -1,-1", "key y"}
	if !reflect.DeepEqual(v.log, want) {
		t.Fatalf("view saw %q, want %q: typing hides the pointer", v.log, want)
	}
	if raw, _ := rawAndQuit(cmd); !strings.Contains(raw, ansi.SetPointerShape("default")) {
		t.Fatalf("typing wrote %q; it should restore the default pointer", raw)
	}
}

// TestHintClickThatLeavesTheViewHoversTheNextOne clicks a hint whose key
// leaves the view, like "esc: back": the view left behind is told the
// pointer left, and the new view lights up what lies under the pointer
// without waiting for it to move.
func TestHintClickThatLeavesTheViewHoversTheNextOne(t *testing.T) {
	m, first := newHoverModel(t)
	second := newHoverView()
	first.next, first.nextKey = second, "esc"
	move(m, 4, 2)
	_, cmd := m.Update(tui.HintPressMsg{Key: tea.KeyPressMsg{Code: tea.KeyEscape}})
	if m.current != second {
		t.Fatalf("the view did not change: %T", m.current)
	}
	if got := first.hovers(); !reflect.DeepEqual(got, []string{"hover 4,2", "hover -1,-1"}) {
		t.Fatalf("the view left behind got hovers %q; it must be told the pointer left", got)
	}
	if got := second.hovers(); !reflect.DeepEqual(got, []string{"hover 4,2"}) {
		t.Fatalf("the new view got hovers %q, want the resting pointer", got)
	}
	if raw, _ := rawAndQuit(cmd); raw != "" || m.pointerShape() != "pointer" {
		t.Fatalf("after the hint click the pointer is %q (wrote %q), want the hand still", m.pointerShape(), raw)
	}
}

// hintQuits presses key by clicking its hint and reports whether that quit.
func hintQuits(m *Model, key string) bool {
	m.quitting, m.finalQuit = false, nil
	_, cmd := m.Update(tui.HintPressMsg{Key: palette.KeyMsgFromBinding(key)})
	return m.quitting || producesQuit(cmd)
}

// TestHintClickPressesTheRootKeys checks that a key pressed by clicking its
// hint reaches the root's own keys as the typed key does: the command
// palette key opens the palette, ctrl+c quits, and a configured quit key
// that can be typed quits only on the screens where typing it would.
func TestHintClickPressesTheRootKeys(t *testing.T) {
	orig := config.Keybinds
	t.Cleanup(func() { config.Keybinds = orig })

	m, v := newHoverModel(t)
	m.Update(tui.HintPressMsg{Key: palette.KeyMsgFromBinding(config.Keybinds.Global.CommandPalette)})
	if !m.palette.IsOpen() {
		t.Fatal("clicking the command palette hint did not open the palette")
	}
	for _, entry := range v.log {
		if strings.HasPrefix(entry, "key ") {
			t.Fatalf("the palette key reached the view as well: %q", v.log)
		}
	}
	m.palette.Close()
	if !hintQuits(m, "ctrl+c") {
		t.Error("clicking a ctrl+c hint did not quit")
	}

	config.Keybinds.Global.Quit = "q"
	m = NewModel(&config.Config{}, nil, nil, false, nil, nil)
	m.current = tui.NewChoice()
	if !hintQuits(m, "q") {
		t.Error("clicking the q quit hint on the home screen did not quit")
	}
	m.current = tui.NewLogin(false)
	if hintQuits(m, "q") {
		t.Error("q pressed on the login screen goes to its fields as typed; it must not quit")
	}
}

// clickHint clicks the key hint drawn as text in the current frame and
// returns what the click sends: the hint's key, pressed.
func clickHint(t *testing.T, m *Model, text string) tui.HintPressMsg {
	t.Helper()
	x, y := cellOf(t, m.View().Content, text)
	return keyPressed(t, updateCmd(m, tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft}))
}

// keyPressed runs cmd and returns the key it presses the way a click does,
// a tui.HintPressMsg, failing the test when it presses none.
func keyPressed(t *testing.T, cmd tea.Cmd) tui.HintPressMsg {
	t.Helper()
	for _, msg := range runBatch(cmd) {
		if press, ok := msg.(tui.HintPressMsg); ok {
			return press
		}
	}
	t.Fatal("no key was pressed")
	return tui.HintPressMsg{}
}

// TestPaletteKeyCommandRunWithTheMouseKeepsTheHover runs a palette command
// that replays a key (Archive, Reply, Refresh, …) with the mouse, by
// clicking its row and by clicking "enter: run": the view gets the key as
// typed, but the pointer still rests where it clicked, so the view keeps
// lighting up what lies under it instead of losing its hover as when
// typing.
func TestPaletteKeyCommandRunWithTheMouseKeepsTheHover(t *testing.T) {
	for _, target := range []string{"Archive", "enter: run"} {
		m, v := newHoverModel(t)
		m.palette.Open([]tui.PaletteCommand{{Title: "Archive", Action: palette.KeyAction("a")}}, m.width, m.contentHeight())
		x, y := cellOf(t, m.View().Content, target)
		x++
		move(m, x, y)
		cmd := updateCmd(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if target == "enter: run" {
			// The hint presses enter, which the root handles as typed: it
			// runs the selected command and closes the palette.
			cmd = updateCmd(m, keyPressed(t, cmd))
		}
		if m.palette.IsOpen() {
			t.Fatalf("%s: running the command left the palette open", target)
		}
		m.Update(keyPressed(t, cmd))
		at := fmt.Sprintf("hover %d,%d", x, y)
		if want := []string{at, "key a", at}; !reflect.DeepEqual(v.log, want) {
			t.Errorf("%s: the view saw %q, want %q: the pointer must stay", target, v.log, want)
		}
		if !m.pointerKnown {
			t.Errorf("%s: the command hid the pointer", target)
		}
	}
}

// TestHomeHintClicksReachTheRoot clicks the home screen's footer hints
// through the root, as the user does: the command palette hint opens the
// palette, the palette's close hint closes it, and the quit hint quits.
func TestHomeHintClicksReachTheRoot(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	if _, ok := m.current.(tui.Choice); !ok {
		t.Fatalf("expected the home screen, got %T", m.current)
	}
	m.Update(clickHint(t, m, "ctrl+k: commands"))
	if !m.palette.IsOpen() {
		t.Fatal("clicking the commands hint did not open the palette")
	}
	press := clickHint(t, m, "esc: close")
	if !m.palette.IsOpen() {
		t.Fatal("the palette closed before the root handled the key")
	}
	m.Update(press)
	if m.palette.IsOpen() {
		t.Fatal("clicking the close hint did not close the palette")
	}
	_, cmd := m.Update(clickHint(t, m, "ctrl+c: quit"))
	if _, quits := rawAndQuit(cmd); !quits {
		t.Fatal("clicking the quit hint did not quit")
	}
}

// TestPaletteHintClicksThroughTheRoot clicks the palette's key hints
// through the root: the pointer turns into the hand over the ones that can
// be clicked, "enter: run" runs the selected command and "esc: close"
// closes the palette, after which the view under the pointer lights up
// what lies under it.
func TestPaletteHintClicksThroughTheRoot(t *testing.T) {
	m, v := newHoverModel(t)
	open := func() string {
		m.palette.Open([]tui.PaletteCommand{{Title: "Only", Action: func() tea.Msg { return "ran" }}}, m.width, m.contentHeight())
		return m.View().Content
	}
	frame := open()
	x, y := cellOf(t, frame, "enter: run")
	if raw, _ := rawAndQuit(move(m, x+1, y)); raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("pointing at the run hint wrote %q, want the hand pointer", raw)
	}
	x, y = cellOf(t, frame, "↑/↓: navigate")
	if raw, _ := rawAndQuit(move(m, x+1, y)); raw != ansi.SetPointerShape("default") {
		t.Fatalf("pointing at the navigation hint wrote %q, want the default pointer", raw)
	}

	_, cmd := m.Update(clickHint(t, m, "enter: run"))
	if m.palette.IsOpen() {
		t.Fatal("running the command by its hint left the palette open")
	}
	ran := false
	for _, msg := range runBatch(cmd) {
		ran = ran || msg == tea.Msg("ran")
	}
	if !ran {
		t.Fatal("clicking the run hint did not run the selected command")
	}

	frame = open()
	x, y = cellOf(t, frame, "esc: close")
	m.Update(clickHint(t, m, "esc: close"))
	if m.palette.IsOpen() {
		t.Fatal("clicking the close hint did not close the palette")
	}
	if got := v.hovers(); len(got) == 0 || got[len(got)-1] != fmt.Sprintf("hover %d,%d", x+1, y) {
		t.Fatalf("view hovers %q; once the palette closes it must get the resting pointer", got)
	}
}

func TestPointerShapeIsWrittenOnlyWhenItChanges(t *testing.T) {
	m, _ := newHoverModel(t)
	steps := []struct {
		x, y int
		want string
	}{
		{1, 2, ansi.SetPointerShape("pointer")},
		{7, 2, ""},
		{7, 4, ansi.SetPointerShape("default")},
		{7, 5, ""},
		{3, 2, ansi.SetPointerShape("pointer")},
	}
	for _, step := range steps {
		if raw, _ := rawAndQuit(move(m, step.x, step.y)); raw != step.want {
			t.Fatalf("move to (%d, %d) wrote %q, want %q", step.x, step.y, raw, step.want)
		}
	}
	raw, quits := rawAndQuit(m.quitCmd())
	if !quits || raw != ansi.SetPointerShape("default") {
		t.Fatalf("quit wrote %q (quits=%v); it must restore the default pointer", raw, quits)
	}
	if raw, _ := rawAndQuit(move(m, 1, 2)); raw != "" {
		t.Fatalf("a move after quitting changed the pointer: %q", raw)
	}
}

func TestNewViewIsHoveredWhereThePointerRests(t *testing.T) {
	m, first := newHoverModel(t)
	second := newHoverView()
	first.next = second
	move(m, 4, 6)
	m.Update(switchViewMsg{})
	if m.current != second {
		t.Fatalf("the view did not change: %T", m.current)
	}
	if got := second.hovers(); !reflect.DeepEqual(got, []string{"hover 4,6"}) {
		t.Fatalf("the new view got hovers %q, want the resting pointer", got)
	}
	if got := first.hovers(); !reflect.DeepEqual(got, []string{"hover 4,6", "hover -1,-1"}) {
		t.Fatalf("the view left behind got hovers %q; it must be told the pointer left", got)
	}

	// After a key press the pointer is unknown until it moves again: a view
	// that becomes current then drops any hover it kept.
	third := newHoverView()
	second.next = third
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m.Update(switchViewMsg{})
	if got := third.hovers(); !reflect.DeepEqual(got, []string{"hover -1,-1"}) {
		t.Fatalf("the new view got hovers %q while the pointer was hidden, want only a leave", got)
	}
}

// cellOf returns the column and row where needle is first drawn in frame.
func cellOf(t *testing.T, frame, needle string) (x, y int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(frame), "\n") {
		if before, _, ok := strings.Cut(line, needle); ok {
			return ansi.StringWidth(before), y
		}
	}
	t.Fatalf("%q is not drawn", needle)
	return -1, -1
}

// TestHomeRebuiltWhileShowingKeepsTheHover rebuilds the home screen while it
// is the current view (the palette's "Main menu" over it, the result of an
// email sent from the composer arriving there): the new home screen lights
// up the entry under the resting pointer and keeps the hand pointer, like
// any view that becomes current, instead of waiting for the pointer to move.
func TestHomeRebuiltWhileShowingKeepsTheHover(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	if _, ok := m.current.(tui.Choice); !ok {
		t.Fatalf("expected the home screen, got %T", m.current)
	}
	x, y := cellOf(t, m.View().Content, "Settings")
	if raw, _ := rawAndQuit(move(m, x, y)); raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("pointing at an entry wrote %q, want the hand pointer", raw)
	}
	hovered := m.current.View().Content
	steps := []struct {
		name string
		msg  tea.Msg
	}{
		{"main menu", tui.GoToChoiceMenuMsg{}},
		{"email sent", tui.EmailResultMsg{}},
		{"email sent with a warning", tui.EmailResultMsg{Warning: "sent late"}},
		{"email failed", tui.EmailResultMsg{Err: errors.New("no route")}},
	}
	for _, step := range steps {
		m.Update(step.msg)
		if _, ok := m.current.(tui.Choice); !ok {
			t.Fatalf("%s: expected the home screen, got %T", step.name, m.current)
		}
		if got := m.current.View().Content; got != hovered {
			t.Errorf("%s: the new home screen does not light up the entry under the pointer", step.name)
		}
		if got := m.pointerShape(); got != "pointer" {
			t.Errorf("%s: pointer shape %q over an entry, want pointer", step.name, got)
		}
	}
}

// TestViewComingBackShowsNoStaleHover switches away from a hovered view,
// hides the pointer by typing and switches back: the view must not come
// back highlighting the row the pointer was over when it left.
func TestViewComingBackShowsNoStaleHover(t *testing.T) {
	m, first := newHoverModel(t)
	second := newHoverView()
	first.next, second.next = second, first
	move(m, 4, 6)
	m.Update(switchViewMsg{})
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m.Update(switchViewMsg{})
	if m.current != first {
		t.Fatalf("the first view is not back: %T", m.current)
	}
	if got := m.View().Content; got != "hovered row -1" {
		t.Fatalf("the view came back drawing %q, want no hovered row", got)
	}
}

// TestPaletteOpeningAndClosingMovesTheHover checks that the view under the
// palette drops its hover when the palette opens over it, and gets the
// pointer back where it rests when the palette closes.
func TestPaletteOpeningAndClosingMovesTheHover(t *testing.T) {
	m, v := newHoverModel(t)
	move(m, 5, 3)
	m.Update(tui.OpenPaletteMsg{Commands: palette.BuildCommands(m.current, nil, nil)})
	if !m.palette.IsOpen() {
		t.Fatal("the palette did not open")
	}
	if got := v.hovers(); !reflect.DeepEqual(got, []string{"hover 5,3", "hover -1,-1"}) {
		t.Fatalf("view hovers %q; the palette opening over it must clear them", got)
	}
	if got := m.View().Content; strings.Contains(got, "hovered row 3") {
		t.Fatalf("the view under the palette still highlights the row: %q", got)
	}

	// A click outside the palette box closes it; the pointer rests there.
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.palette.IsOpen() {
		t.Fatal("a click outside the palette did not close it")
	}
	if got := v.hovers(); !reflect.DeepEqual(got, []string{"hover 5,3", "hover -1,-1", "hover 0,0"}) {
		t.Fatalf("view hovers %q; once the palette closes the view must get the resting pointer", got)
	}
}

// TestPaletteClosedByKeyLeavesNoHover checks that closing the palette from
// the keyboard, which hides the pointer, gives the view no hover.
func TestPaletteClosedByKeyLeavesNoHover(t *testing.T) {
	m, _ := newHoverModel(t)
	move(m, 5, 3)
	m.Update(tui.OpenPaletteMsg{Commands: palette.BuildCommands(m.current, nil, nil)})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.palette.IsOpen() {
		t.Fatal("esc did not close the palette")
	}
	if got := m.View().Content; got != "hovered row -1" {
		t.Fatalf("after closing the palette by key the view draws %q, want no hovered row", got)
	}
}

// TestDragAndReleaseReachTheView checks that only pointer moves without a
// button take the hover path: a drag (motion with the left button held) and
// the release that ends it reach the view's Update, which scrollbars and
// selections need.
func TestDragAndReleaseReachTheView(t *testing.T) {
	m, v := newHoverModel(t)
	m.Update(tea.MouseClickMsg{X: 3, Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 3, Y: 4, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 3, Y: 4, Button: tea.MouseLeft})
	want := []string{"tea.MouseClickMsg", "tea.MouseMotionMsg", "tea.MouseReleaseMsg"}
	if !reflect.DeepEqual(v.log, want) {
		t.Fatalf("the view saw %q, want %q", v.log, want)
	}
}

// TestPointerShapeWritesLandingOutOfOrderAreRepaired feeds the terminal's
// pointer shape writes back in the order the terminal may receive them
// (each command runs in its own goroutine): the root rewrites the wanted
// shape when a stale one landed last, without rendering again.
func TestPointerShapeWritesLandingOutOfOrderAreRepaired(t *testing.T) {
	m, v := newHoverModel(t)
	toPointer := runBatch(move(m, 1, 2))
	toDefault := runBatch(move(m, 1, 4))
	if len(toPointer) != 1 || len(toDefault) != 1 {
		t.Fatalf("expected one write per move, got %v and %v", toPointer, toDefault)
	}
	m.View()
	renders := v.renders

	if raw, _ := rawAndQuit(updateCmd(m, toDefault[0])); raw != "" {
		t.Fatalf("a write landing with another in flight wrote %q", raw)
	}
	if raw, _ := rawAndQuit(updateCmd(m, toPointer[0])); raw != ansi.SetPointerShape("default") {
		t.Fatalf("the stale pointer shape landed last, but the root wrote %q instead of the default", raw)
	}
	m.View()
	if v.renders != renders {
		t.Fatal("a pointer shape write handed back by Bubble Tea rendered the screen again")
	}
	if len(v.log) != 2 {
		t.Fatalf("the writes reached the view: %q", v.log)
	}
}

// updateCmd sends msg to m and returns the command it answers with.
func updateCmd(m *Model, msg tea.Msg) tea.Cmd {
	_, cmd := m.Update(msg)
	return cmd
}

// TestColorProfileFitsColorsToThePalette checks that the color profile
// Bubble Tea reports at startup reaches the design tokens: on a 256-color
// terminal the derived colors become palette colors.
func TestColorProfileFitsColorsToThePalette(t *testing.T) {
	t.Cleanup(func() {
		tui.SetTerminalBackground(nil, true)
		tui.SetColorProfile(colorprofile.TrueColor)
		tui.RebuildStyles()
	})
	m, v := newHoverModel(t)
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 0xff}})
	border := func() string { return tui.Panel{Width: 10, Height: 3}.Render() }
	before := border()
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
	after := border()
	if after == before || !strings.Contains(after, "38;5;") {
		t.Fatalf("the border kept its truecolor %q after a 256-color profile, got %q", before, after)
	}
	if len(v.log) != 0 {
		t.Fatalf("the color profile reached the view: %q", v.log)
	}
}

// selectedPaletteRow returns the screen row and column of the palette's
// selection marker, or -1, -1.
func selectedPaletteRow(frame string) (x, y int) {
	for y, line := range strings.Split(ansi.Strip(frame), "\n") {
		if before, _, ok := strings.Cut(line, "▌"); ok {
			return ansi.StringWidth(before), y
		}
	}
	return -1, -1
}

func TestOpenPaletteTakesTheHover(t *testing.T) {
	m, v := newHoverModel(t)
	m.palette.Open(palette.BuildCommands(m.current, nil, nil), m.width, m.contentHeight())
	x, y := selectedPaletteRow(m.View().Content)
	if y < 0 {
		t.Fatal("the palette shows no selected command")
	}
	raw, _ := rawAndQuit(move(m, x+2, y+1))
	if _, got := selectedPaletteRow(m.View().Content); got != y+1 {
		t.Fatalf("hovering the next command left the selection on row %d, want %d", got, y+1)
	}
	if raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("a command under the pointer should show the hand pointer, wrote %q", raw)
	}
	if got := v.hovers(); len(got) != 0 {
		t.Fatalf("the view under the open palette got hovers %q", got)
	}
}

func TestInitAsksForTheBackgroundColor(t *testing.T) {
	m := newTestModel(t)
	want := reflect.TypeOf(tea.RequestBackgroundColor())
	for _, msg := range runBatch(m.Init()) {
		if reflect.TypeOf(msg) == want {
			return
		}
	}
	t.Fatal("Init does not ask the terminal for its background color")
}

func TestBackgroundColorRestylesTheScreen(t *testing.T) {
	t.Cleanup(func() {
		tui.SetTerminalBackground(nil, true)
		tui.RebuildStyles()
	})
	m, v := newHoverModel(t)
	m.palette.Open(palette.BuildCommands(m.current, nil, nil), m.width, m.contentHeight())
	before := m.View().Content
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 0xfa, G: 0xfa, B: 0xf5, A: 0xff}})
	after := m.View().Content
	if after == before {
		t.Fatal("a light terminal background did not restyle the palette")
	}
	if ansi.Strip(after) != ansi.Strip(before) {
		t.Fatal("the terminal background should change colors only")
	}
	if len(v.log) != 0 {
		t.Fatalf("the background color reached the view: %q", v.log)
	}
}

// TestTurningTheMouseOffRestoresThePointer turns mouse support off with a
// click, the way Settings' switch does: no mouse event arrives after that
// to clear what the click left, so the hover and the hand pointer go at
// once instead of staying until a key is pressed.
func TestTurningTheMouseOffRestoresThePointer(t *testing.T) {
	on := true
	setMouse(t, &on)
	m, _ := newHoverModel(t)
	if raw, _ := rawAndQuit(move(m, 5, 2)); raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("pointing at row 2 wrote %q, want the hand pointer", raw)
	}
	m.Update(tea.MouseClickMsg{X: 5, Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 5, Y: 2, Button: tea.MouseLeft})
	off := false
	config.MouseEnabled = &off // the switch turns it off as it is clicked
	_, cmd := m.Update(tui.MouseSupportChosenMsg{Enabled: false})
	if raw, _ := rawAndQuit(cmd); raw != ansi.SetPointerShape("default") {
		t.Fatalf("turning the mouse off wrote %q, want the default pointer", raw)
	}
	if got := m.View().Content; got != "hovered row -1" {
		t.Fatalf("with the mouse off the view still draws %q", got)
	}
}

// TestExternalProgramsGetTheDefaultPointer hovers the composer's "$EDITOR"
// hint, which puts up the hand pointer, then opens the editor, as a click
// on the hint does: the terminal gets the default pointer back before the
// editor takes it over, Bubble Tea knowing nothing of OSC 22. The same goes
// for git commit, run for a staged patch.
func TestExternalProgramsGetTheDefaultPointer(t *testing.T) {
	useFreshHome(t)
	t.Setenv("TMPDIR", t.TempDir()) // the editor's file
	t.Setenv("EDITOR", "true")
	for _, tc := range []struct {
		name string
		msg  tea.Msg
	}{
		{"editor", tui.OpenEditorMsg{}},
		{"git commit", tui.PatchStagedMsg{Subject: "fix"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.current = tui.NewComposer("", "", "", "", true)
			m.updateCurrentWindowSize()
			x, y := cellOf(t, m.View().Content, "$EDITOR")
			if raw, _ := rawAndQuit(move(m, x, y)); raw != ansi.SetPointerShape("pointer") {
				t.Fatalf("pointing at the hint wrote %q, want the hand pointer", raw)
			}
			_, cmd := m.Update(tc.msg)
			if !execAfterPointerReset(cmd) {
				t.Fatal("the program must start after the default pointer is written, in a sequence")
			}
			if m.pointerKnown {
				t.Fatal("the pointer should be forgotten until it moves again")
			}
		})
	}
}

// execAfterPointerReset reports whether cmd runs an external program
// (tea.ExecProcess) from a tea.Sequence after writing the default pointer
// shape. The commands of a tea.Batch run concurrently, so only a sequence
// writes the pointer before the program takes the terminal.
func execAfterPointerReset(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		return slices.ContainsFunc(batch, execAfterPointerReset)
	}
	steps, ok := nestedCmds(msg)
	if !ok {
		return false
	}
	reset := false
	for _, step := range steps {
		for _, msg := range runBatch(step) {
			if raw, ok := msg.(tea.RawMsg); ok && fmt.Sprint(raw.Msg) == ansi.SetPointerShape("default") {
				reset = true
			}
			if fmt.Sprintf("%T", msg) == "tea.execMsg" {
				return reset
			}
		}
	}
	return false
}
