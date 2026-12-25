package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/internal/testhome"
	"github.com/floatpane/matcha/tui"
)

// runMatchaEnv makes the test binary run matcha instead of the tests.
const runMatchaEnv = "MATCHA_TEST_RUN_MATCHA"

// TestMain keeps the tests away from the developer's real matcha config and
// caches.
func TestMain(m *testing.M) {
	if os.Getenv(runMatchaEnv) != "" {
		main()
		return
	}
	testhome.Main(m)
}

// A mistake in config.json brought up the sign-in form without a word, and
// signing in replaced the file.
func TestBrokenConfigStopsMatcha(t *testing.T) {
	testhome.Use(t, t.TempDir())
	dir, err := config.GetConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"accounts": [],}`), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), runMatchaEnv+"=1")
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), path) {
		t.Fatalf("matcha with a broken config: %v, want exit status 1; output, which should name %s:\n%s", err, path, out)
	}
}

// plainScreen is a standalone screen without hover, like the marketplace.
// It logs the messages it receives and counts its renders.
type plainScreen struct {
	log     []string
	renders int
}

func (s *plainScreen) Init() tea.Cmd { return nil }

func (s *plainScreen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	s.log = append(s.log, fmt.Sprintf("%T", msg))
	return s, nil
}

func (s *plainScreen) View() tea.View {
	s.renders++
	return tea.NewView(fmt.Sprintf("render %d", s.renders))
}

// hoverScreen is a standalone screen with hover: it highlights the row under
// the pointer and asks for the hand pointer over row 2.
type hoverScreen struct {
	*plainScreen
	row    int
	hovers []string
}

// newHoverScreen returns a hoverScreen with nothing hovered.
func newHoverScreen() *hoverScreen {
	return &hoverScreen{plainScreen: &plainScreen{}, row: -1}
}

// Update logs msg and keeps the hoverScreen current (the embedded
// plainScreen would return itself).
func (s *hoverScreen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	s.plainScreen.Update(msg)
	return s, nil
}

// Hover changes the screen only when the pointer moves to another row.
func (s *hoverScreen) Hover(x, y int) bool {
	s.hovers = append(s.hovers, fmt.Sprintf("hover %d,%d", x, y))
	changed := y != s.row
	s.row = y
	return changed
}

// PointerShape asks for the hand pointer over row 2.
func (s *hoverScreen) PointerShape() string {
	if s.row == 2 {
		return "pointer"
	}
	return ""
}

// commandMsgs runs cmd, following batches, and returns its messages.
func commandMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var msgs []tea.Msg
		for _, c := range batch {
			msgs = append(msgs, commandMsgs(c)...)
		}
		return msgs
	}
	return []tea.Msg{msg}
}

// rawWrites returns what cmd writes to the terminal.
func rawWrites(cmd tea.Cmd) string {
	var out strings.Builder
	for _, msg := range commandMsgs(cmd) {
		if raw, ok := msg.(tea.RawMsg); ok {
			fmt.Fprint(&out, raw.Msg)
		}
	}
	return out.String()
}

// motion is a pointer move without a button.
func motion(x, y int) tea.MouseMotionMsg {
	return tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseNone}
}

// TestFullscreenReusesTheFrameForAScreenWithoutHover checks that pointer
// moves over a screen without hover, like the marketplace, skip the render.
func TestFullscreenReusesTheFrameForAScreenWithoutHover(t *testing.T) {
	screen := &plainScreen{}
	m := newFullscreenModel(screen)
	first := m.View()
	m.Update(motion(3, 4))
	if again := m.View(); screen.renders != 1 || !reflect.DeepEqual(again, first) {
		t.Fatalf("a pointer move over a screen without hover rendered it again (%d renders)", screen.renders)
	}
	if len(screen.log) != 0 {
		t.Fatalf("pointer moves without a button reached the screen: %q", screen.log)
	}
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m.View()
	if screen.renders != 2 || !reflect.DeepEqual(screen.log, []string{"tea.KeyPressMsg"}) {
		t.Fatalf("a key press should reach the screen and render it: %d renders, log %q", screen.renders, screen.log)
	}
}

// TestFullscreenHoverAndPointerShapes checks that the standalone wrapper
// follows the main application's hover rules and pointer shapes.
func TestFullscreenHoverAndPointerShapes(t *testing.T) {
	screen := newHoverScreen()
	m := newFullscreenModel(screen)
	m.View()

	_, cmd := m.Update(motion(1, 2))
	if raw := rawWrites(cmd); raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("moving onto row 2 wrote %q, want the hand pointer", raw)
	}
	m.View()
	if screen.renders != 2 {
		t.Fatalf("a hover that changed the screen was not rendered (%d renders)", screen.renders)
	}

	_, cmd = m.Update(motion(5, 2)) // the same row
	m.View()
	if raw := rawWrites(cmd); raw != "" || screen.renders != 2 {
		t.Fatalf("a move that changed nothing wrote %q and rendered %d times", raw, screen.renders)
	}

	_, cmd = m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if raw := rawWrites(cmd); raw != ansi.SetPointerShape("default") {
		t.Fatalf("typing hides the pointer, so its shape should return to the default; wrote %q", raw)
	}
	if want := []string{"hover 1,2", "hover 5,2", "hover -1,-1"}; !reflect.DeepEqual(screen.hovers, want) {
		t.Fatalf("hovers = %q, want %q", screen.hovers, want)
	}

	// Drags and releases are not hover: they reach the screen.
	m.Update(tea.MouseClickMsg{X: 1, Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 1, Y: 3, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 1, Y: 3, Button: tea.MouseLeft})
	want := []string{"tea.KeyPressMsg", "tea.MouseClickMsg", "tea.MouseMotionMsg", "tea.MouseReleaseMsg"}
	if !reflect.DeepEqual(screen.log, want) {
		t.Fatalf("the screen saw %q, want %q", screen.log, want)
	}
}

// TestFullscreenRepairsPointerShapesLandingOutOfOrder feeds the pointer
// shape writes back in the order the terminal may receive them: the
// wrapper rewrites the wanted shape when a stale one landed last, without
// rendering again.
func TestFullscreenRepairsPointerShapesLandingOutOfOrder(t *testing.T) {
	screen := newHoverScreen()
	m := newFullscreenModel(screen)
	_, toPointer := m.Update(motion(1, 2))
	_, toDefault := m.Update(motion(1, 4))
	m.View()
	renders := screen.renders

	if _, cmd := m.Update(toDefault()); rawWrites(cmd) != "" {
		t.Fatalf("a write landing with another in flight wrote %q", rawWrites(cmd))
	}
	_, cmd := m.Update(toPointer())
	if raw := rawWrites(cmd); raw != ansi.SetPointerShape("default") {
		t.Fatalf("the stale pointer shape landed last, but the wrapper wrote %q instead of the default", raw)
	}
	m.View()
	if screen.renders != renders {
		t.Fatal("a pointer shape write handed back by Bubble Tea rendered the screen again")
	}
	if len(screen.log) != 0 {
		t.Fatalf("the writes reached the screen: %q", screen.log)
	}
}

// TestFullscreenFollowsTheTerminalColors checks that the terminal's
// background and color profile restyle a standalone screen too.
func TestFullscreenFollowsTheTerminalColors(t *testing.T) {
	t.Cleanup(func() {
		tui.SetTerminalBackground(nil, true)
		tui.SetColorProfile(colorprofile.TrueColor)
		tui.RebuildStyles()
	})
	screen := &plainScreen{}
	m := newFullscreenModel(screen)
	border := func() string { return tui.Panel{Width: 10, Height: 3}.Render() }
	assumed := border()
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 0xfa, G: 0xfa, B: 0xf5, A: 0xff}})
	light := border()
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
	limited := border()
	if light == assumed {
		t.Fatal("a light terminal background did not restyle the screen")
	}
	if limited == light || !strings.Contains(limited, "38;5;") {
		t.Fatalf("a 256-color profile left the border in truecolor: %q", limited)
	}
	if len(screen.log) != 0 {
		t.Fatalf("the terminal colors reached the screen: %q", screen.log)
	}
}

// TestFullscreenInitAsksForTheBackgroundColor checks that a standalone
// screen learns the terminal background like the main application.
func TestFullscreenInitAsksForTheBackgroundColor(t *testing.T) {
	want := reflect.TypeOf(tea.RequestBackgroundColor())
	for _, msg := range commandMsgs(newFullscreenModel(&plainScreen{}).Init()) {
		if reflect.TypeOf(msg) == want {
			return
		}
	}
	t.Fatal("Init does not ask the terminal for its background color")
}

// TestFullscreenViewUsesTheAltScreenAndMouseSetting checks the screen
// settings the wrapper adds to every frame.
func TestFullscreenViewUsesTheAltScreenAndMouseSetting(t *testing.T) {
	previous := config.MouseEnabled
	t.Cleanup(func() { config.MouseEnabled = previous })
	on, off := true, false

	config.MouseEnabled = &on
	if v := newFullscreenModel(&plainScreen{}).View(); !v.AltScreen || v.MouseMode != tea.MouseModeAllMotion {
		t.Fatalf("mouse on: AltScreen %v, MouseMode %v; want the alt screen and all motion (hover needs it)", v.AltScreen, v.MouseMode)
	}
	config.MouseEnabled = &off
	if v := newFullscreenModel(&plainScreen{}).View(); !v.AltScreen || v.MouseMode != tea.MouseModeNone {
		t.Fatalf("mouse off: AltScreen %v, MouseMode %v; want the alt screen without mouse reporting", v.AltScreen, v.MouseMode)
	}
}

// TestFullscreenRestoresThePointerAfterQuitting checks that a changed
// pointer shape does not outlive the program in the shell.
func TestFullscreenRestoresThePointerAfterQuitting(t *testing.T) {
	m := newFullscreenModel(newHoverScreen())
	var out bytes.Buffer
	m.restorePointer(&out)
	if out.Len() != 0 {
		t.Fatalf("the pointer was never changed, but restoring it wrote %q", out.String())
	}
	m.Update(motion(1, 2)) // the hand pointer
	m.restorePointer(&out)
	if out.String() != ansi.SetPointerShape("default") {
		t.Fatalf("restoring the pointer wrote %q, want the default shape", out.String())
	}
}

// keyScreen is a hoverScreen that logs the keys it gets.
type keyScreen struct {
	*hoverScreen
	keys []string
}

func (s *keyScreen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		s.keys = append(s.keys, key.String())
	}
	s.hoverScreen.Update(msg)
	return s, nil
}

// TestFullscreenHintClickPressesTheKeyAndKeepsTheHover checks that a key
// hint clicked on a standalone screen, like the marketplace, reaches it as
// the typed key but is no typing: the screen is hovered again where the
// pointer rests, and the hand pointer stays.
func TestFullscreenHintClickPressesTheKeyAndKeepsTheHover(t *testing.T) {
	screen := &keyScreen{hoverScreen: newHoverScreen()}
	m := newFullscreenModel(screen)
	m.Update(motion(1, 2))
	_, cmd := m.Update(tui.HintPressMsg{Key: tea.KeyPressMsg{Code: tea.KeyEnter}})
	if !reflect.DeepEqual(screen.keys, []string{"enter"}) {
		t.Fatalf("the screen got keys %q, want the hint's enter", screen.keys)
	}
	if want := []string{"hover 1,2", "hover 1,2"}; !reflect.DeepEqual(screen.hovers, want) {
		t.Fatalf("hovers = %q, want %q: the pointer still rests on the hint", screen.hovers, want)
	}
	if raw := rawWrites(cmd); raw != "" {
		t.Fatalf("a hint click wrote %q; the hand pointer should stay", raw)
	}

	// Typing hides the pointer; a click shows where it is again.
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m.Update(tea.MouseClickMsg{X: 3, Y: 2, Button: tea.MouseLeft})
	_, cmd = m.Update(tui.HintPressMsg{Key: tea.KeyPressMsg{Code: tea.KeyEscape}})
	if want := []string{"enter", "j", "esc"}; !reflect.DeepEqual(screen.keys, want) {
		t.Fatalf("the screen got keys %q, want %q", screen.keys, want)
	}
	if want := []string{"hover 1,2", "hover 1,2", "hover -1,-1", "hover 3,2"}; !reflect.DeepEqual(screen.hovers, want) {
		t.Fatalf("hovers = %q, want %q: a hint click hovers where the click was", screen.hovers, want)
	}
	if raw := rawWrites(cmd); raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("a hint click over row 2 wrote %q, want the hand pointer back", raw)
	}
}
