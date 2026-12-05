package app

import (
	"errors"
	"fmt"
	"image/color"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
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
}

func newHoverView() *hoverView { return &hoverView{row: -1} }

func (v *hoverView) Init() tea.Cmd { return nil }

func (v *hoverView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		v.log = append(v.log, "key "+msg.String())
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
		if i := strings.Index(line, needle); i >= 0 {
			return ansi.StringWidth(line[:i]), y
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
		if i := strings.Index(line, "▌"); i >= 0 {
			return ansi.StringWidth(line[:i]), y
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
