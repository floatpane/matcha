package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/i18n"
)

// sampleHelpEntries mixes icons, slash-joined labels and plain keys, like
// the help bars of the views.
func sampleHelpEntries() []helpEntry {
	return []helpEntry{
		helpItem("", "r", "reply"),
		helpItem("", "↑/↓", "navigate"),
		helpItem("", "ctrl+j/ctrl+k", "move"),
		helpItem("", "esc", "back to inbox"),
		helpItem("", "/", "search"),
	}
}

func TestRenderHintsMatchesJoinHelpText(t *testing.T) {
	entries := sampleHelpEntries()
	for _, hovered := range []int{-1, 0, 2, 4} {
		styled, hits := renderHints(hintsFromEntries(entries), 0, hovered)
		if got, want := ansi.Strip(styled), joinHelp(entries...); got != want {
			t.Fatalf("hovered=%d: plain text\n%q\nwant joinHelp's\n%q", hovered, got, want)
		}
		if len(hits) != len(entries) {
			t.Fatalf("hovered=%d: %d hits for %d hints", hovered, len(hits), len(entries))
		}
	}
	if styled, _ := renderHints(hintsFromEntries(entries), 0, -1); styled == ansi.Strip(styled) {
		t.Fatal("hints should be styled")
	}
}

// TestRenderHintsHitsCoverEachHint checks that every drawn hint has its
// span, and that hintAt finds the clickable ones there and never the
// navigation hint, which a click cannot press.
func TestRenderHintsHitsCoverEachHint(t *testing.T) {
	entries := sampleHelpEntries()
	styled, hits := renderHints(hintsFromEntries(entries), 0, -1)
	plain := ansi.Strip(styled)
	for i, hit := range hits {
		got := ansi.Cut(plain, hit.X0, hit.X1)
		if want := entries[i].String(); got != want {
			t.Errorf("hit %d covers %q, want %q", i, got, want)
		}
		want := i
		if hit.Press == "" {
			want = -1
		}
		for x := hit.X0; x < hit.X1; x++ {
			if hintAt(hits, x) != want {
				t.Fatalf("hintAt(%d) = %d, want %d", x, hintAt(hits, x), want)
			}
		}
	}
	if hintAt(hits, hits[0].X1) != -1 {
		t.Fatal("the separator after a hint should not be clickable")
	}
	wantPress := []string{"r", "", "ctrl+j", "esc", "/"}
	for i, hit := range hits {
		if hit.Press != wantPress[i] {
			t.Errorf("hint %d presses %q, want %q", i, hit.Press, wantPress[i])
		}
	}
}

func TestRenderHintsDropsWholeHintsWhenNarrow(t *testing.T) {
	entries := sampleHelpEntries()
	full := joinHelp(entries...)
	fullWidth := ansi.StringWidth(full)
	for width := 1; width <= fullWidth+2; width++ {
		styled, hits := renderHints(hintsFromEntries(entries), width, -1)
		plain := ansi.Strip(styled)
		if w := ansi.StringWidth(plain); w > width {
			t.Fatalf("width %d: footer is %d cells: %q", width, w, plain)
		}
		if width >= fullWidth {
			if plain != full || len(hits) != len(entries) {
				t.Fatalf("width %d: footer %q should be complete", width, plain)
			}
			continue
		}
		if !strings.HasSuffix(plain, hintEllipsis) {
			t.Fatalf("width %d: a shortened footer should end with an ellipsis: %q", width, plain)
		}
		visible := joinHelp(entries[:len(hits)]...)
		if len(hits) > 0 && plain != visible+" "+hintEllipsis {
			t.Fatalf("width %d: footer %q should be whole hints %q and an ellipsis", width, plain, visible)
		}
		if len(hits) == 0 && plain != hintEllipsis {
			t.Fatalf("width %d: with no room for a hint the footer should be the ellipsis, got %q", width, plain)
		}
	}
}

// TestLayoutHintsMatchesRenderHints checks that the unstyled layout views
// hit-test with is exactly where renderHints draws, at every width.
func TestLayoutHintsMatchesRenderHints(t *testing.T) {
	hints := hintsFromEntries(sampleHelpEntries())
	full := ansi.StringWidth(joinHelp(sampleHelpEntries()...))
	for width := 0; width <= full+2; width++ {
		line, want := renderHints(hints, width, -1)
		hits, lineWidth := layoutHints(hints, width)
		if !reflect.DeepEqual(hits, want) {
			t.Fatalf("width %d: layout hits %+v, renderHints drew %+v", width, hits, want)
		}
		if w := ansi.StringWidth(line); lineWidth != w {
			t.Fatalf("width %d: layout says the line is %d cells, renderHints drew %d", width, lineWidth, w)
		}
	}
}

func TestRenderHintsHighlightsHoveredHint(t *testing.T) {
	hints := hintsFromEntries(sampleHelpEntries())
	idle, _ := renderHints(hints, 0, -1)
	hovered, _ := renderHints(hints, 0, 2)
	if idle == hovered {
		t.Fatal("hovering a hint should change its color")
	}
	if ansi.Strip(idle) != ansi.Strip(hovered) {
		t.Fatal("hovering a hint must not change its text")
	}
	accent := ansi.Style{}.ForegroundColor(ui.AccentStrong).String()
	if strings.Contains(idle, accent) || !strings.Contains(hovered, accent) {
		t.Fatalf("only the hovered hint should use the accent text color %q", accent)
	}
}

// TestRenderHintsNeverHighlightsUnclickableHints checks that hints a click
// cannot press (no key, or a label naming no key) neither light up nor
// press anything.
func TestRenderHintsNeverHighlightsUnclickableHints(t *testing.T) {
	hints := hintsFromHelp("Markdown/HTML • entrée: ouvrir • esc: back")
	accent := ansi.Style{}.ForegroundColor(ui.AccentStrong).String()
	for i := range 2 {
		line, hits := renderHints(hints, 0, i)
		if strings.Contains(line, accent) {
			t.Errorf("unclickable hint %d is highlighted: %q", i, line)
		}
		if hits[i].Press != "" {
			t.Errorf("unclickable hint %d presses %q", i, hits[i].Press)
		}
	}
	if line, hits := renderHints(hints, 0, 2); !strings.Contains(line, accent) || hits[2].Press != "esc" {
		t.Errorf("the esc hint should light up and press esc: %q, %+v", line, hits[2])
	}
}

// TestHintsFromHelp checks how a rendered help line splits into hints and
// which of them a click can press.
func TestHintsFromHelp(t *testing.T) {
	cases := []struct {
		name, help string
		want       []keyHint
	}{
		{"separated", "r: reply • ↑/↓: navigate • esc: back", []keyHint{
			{Key: "r", Desc: "reply", Press: "r"},
			{Key: "↑/↓", Desc: "navigate"},
			{Key: "esc", Desc: "back", Press: "esc"},
		}},
		{"text without a key", "Markdown/HTML • tab/shift+tab: navigate • ctrl+e: $EDITOR", []keyHint{
			{Desc: "Markdown/HTML"},
			{Key: "tab/shift+tab", Desc: "navigate"},
			{Key: "ctrl+e", Desc: "$EDITOR", Press: "ctrl+e"},
		}},
		{"overlay", "j/k: navigate  enter: move  esc: cancel", []keyHint{
			{Key: "j/k", Desc: "navigate"},
			{Key: "enter", Desc: "move", Press: "enter"},
			{Key: "esc", Desc: "cancel", Press: "esc"},
		}},
		{"navigation keys", "right/enter: select • ctrl+n/ctrl+p: navigate • tab: navigate • 1-4: jump", []keyHint{
			{Key: "right/enter", Desc: "select", Press: "right"},
			{Key: "ctrl+n/ctrl+p", Desc: "navigate"},
			{Key: "tab", Desc: "navigate", Press: "tab"},
			{Key: "1-4", Desc: "jump"},
		}},
		{"labels naming no key", "entrée: ouvrir • enter on +: add • d: delete", []keyHint{
			{Key: "entrée", Desc: "ouvrir"},
			{Key: "enter on +", Desc: "add"},
			{Key: "d", Desc: "delete", Press: "d"},
		}},
		{"description with a colon", "s: save: draft", []keyHint{
			{Key: "s", Desc: "save: draft", Press: "s"},
		}},
		{"empty", "", nil},
	}
	for _, c := range cases {
		if got := hintsFromHelp(c.help); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: hintsFromHelp(%q) = %+v, want %+v", c.name, c.help, got, c.want)
		}
	}
}

// TestHintsFromTranslatedHelpKeepTheirText checks that views whose help is
// one translated template line draw exactly that text as hints, every
// keyed fragment clickable but the one about moving about.
func TestHintsFromTranslatedHelpKeepTheirText(t *testing.T) {
	for _, name := range []string{"composer.help", "marketplace.help", "email_view.help", "password_prompt.help"} {
		text := keybindHelp(name)
		hints := hintsFromHelp(text)
		line, hits := renderHints(hints, 0, -1)
		if got := ansi.Strip(line); got != text {
			t.Errorf("%s: hints draw %q, want %q", name, got, text)
		}
		for i, hint := range hints {
			moves := hint.Desc == i18nT("key_hints.navigate")
			if hint.Key != "" && (hits[i].Press == "") != moves {
				t.Errorf("%s: hint %q presses %q", name, hintText(hint), hits[i].Press)
			}
		}
	}
	overlay := hintsFromHelp(keybindHelp("folder_inbox.help"))
	if len(overlay) != 3 || overlay[0].Press != "" || overlay[1].Press != "enter" || overlay[2].Press != "esc" {
		t.Errorf("folder overlay help = %+v, want its enter and cancel hints clickable", overlay)
	}
}

// TestListHelpWordsNavigationWithArrows checks that the lists whose help is
// a translated template (the marketplace, the folder move overlay) say how
// to move about the way every other screen does, with the arrows, in every
// language, now that they take the arrows as well as the configured keys.
func TestListHelpWordsNavigationWithArrows(t *testing.T) {
	t.Cleanup(func() { _ = i18n.GetManager().SetLanguage("en") })
	for _, lang := range i18n.GetManager().AvailableLanguages() {
		if err := i18n.GetManager().SetLanguage(lang); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"marketplace.help", "folder_inbox.help"} {
			if hints := hintsFromHelp(keybindHelp(name)); len(hints) == 0 || hints[0].Key != navArrowsLabel() {
				t.Errorf("%s %s: help starts %+v, want the %q navigation hint", lang, name, hints, navArrowsLabel())
			}
		}
	}
}

// TestKeyHintsAreTranslatedInEveryLocale checks the shared hint
// descriptions that views with sentence-like help (choice.help) build their
// hints from, and the close hint of the palette and the toasts.
func TestKeyHintsAreTranslatedInEveryLocale(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	type locale struct {
		Language string `json:"language"`
		Messages struct {
			KeyHints map[string]string `json:"key_hints"`
		} `json:"messages"`
	}
	locales := make([]locale, 0, len(paths))
	var english map[string]string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l locale
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if l.Language == "en" {
			english = l.Messages.KeyHints
		}
		locales = append(locales, l)
	}
	keys := []string{"navigate", "select", "jump", "commands", "quit", "close"}
	for _, l := range locales {
		for _, k := range keys {
			text := strings.TrimSpace(l.Messages.KeyHints[k])
			switch {
			case text == "":
				t.Errorf("%s: key_hints.%s is missing", l.Language, k)
			case l.Language != "en" && text == english[k]:
				t.Errorf("%s: key_hints.%s is not translated", l.Language, k)
			}
		}
	}
	if got := i18nT("key_hints.navigate"); got != "navigate" {
		t.Errorf("key_hints.navigate resolves to %q", got)
	}
}

func TestPressForLabel(t *testing.T) {
	cases := map[string]string{
		"r":             "r",
		"shift+r":       "shift+r",
		"ctrl+j/ctrl+k": "ctrl+j",
		"esc/tab":       "esc",
		"right/enter":   "right",
		"left/esc":      "left",
		"/":             "/",
		"ctrl+/":        "ctrl+/",
		"//k":           "/",
		"":              "",
		"$EDITOR":       "",
		"rechts/enter":  "enter", // parts naming no key are skipped
		"entrée":        "",
		"enter/space":   "enter",
		"ctrl+//k":      "ctrl+/",
	}
	for label, want := range cases {
		if got := pressForLabel(label); got != want {
			t.Errorf("pressForLabel(%q) = %q, want %q", label, got, want)
		}
	}
}

func TestHintsFromBindings(t *testing.T) {
	disabled := key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "hidden"), key.WithDisabled())
	bindings := []key.Binding{
		key.NewBinding(key.WithKeys("ctrl+s", "ctrl+w"), key.WithHelp("ctrl+s", "save")),
		disabled,
		key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		key.NewBinding(key.WithHelp("?", "unbound")),
	}
	hints := hintsFromBindings(bindings)
	if len(hints) != 2 {
		t.Fatalf("got %d hints, want the 2 enabled bindings: %+v", len(hints), hints)
	}
	if hints[0].Key != "ctrl+s" || hints[0].Desc != "save" || hints[0].Press != "ctrl+s" {
		t.Errorf("first hint = %+v", hints[0])
	}
	if hints[1].Key != "↓/j" || hints[1].Press != "" {
		t.Errorf("second hint = %+v, want the list's navigation not clickable", hints[1])
	}
	page := hintsFromBindings([]key.Binding{key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "next page"))})
	if page[0].Press != "pgdown" {
		t.Errorf("page hint = %+v, want it to press its first key, which its label does not name", page[0])
	}
	tab := hintsFromBindings([]key.Binding{key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "next tab"))})
	if tab[0].Press != "right" {
		t.Errorf("tab hint = %+v, want it to press its first key", tab[0])
	}
}

// TestNavigationHintsAreNotClickable checks which hints a click can press:
// a single key can, and so can keys that all move the same way sideways,
// switching a tab; a label of keys that move about (opposite ways, such
// as the split's "]/[", or all of them stepping a list up or down)
// cannot, nor one naming no single key (a range), nor several keys
// described with the shared navigation text. A hint that cannot be
// clicked has no hit for hintAt and never lights up.
func TestNavigationHintsAreNotClickable(t *testing.T) {
	navigate := i18nT("key_hints.navigate")
	unclickable := []string{
		"↑/↓", "←/→", "j/k", "k/j", "up/down", "left/right", "pgup/pgdown", "h/l",
		"shift+tab/tab", "tab/shift+tab", "↑/k", "↓/j", "↑/↓/p/n", "tab/↑/↓", "1-4", "1-9",
		"]/[", "[/]",
	}
	for _, label := range unclickable {
		if got := pressForLabel(label); got != "" {
			t.Errorf("pressForLabel(%q) = %q, want no key", label, got)
		}
		hints := []keyHint{{Key: label, Desc: "move", Press: hintPress(label, "move")}}
		line, hits := renderHints(hints, 0, 0)
		if hits[0].Press != "" || hintAt(hits, 0) != -1 {
			t.Errorf("%q: the hint is hit (presses %q)", label, hits[0].Press)
		}
		if line != styleHint(hints[0], false) {
			t.Errorf("%q: the hovered hint lights up", label)
		}
	}
	for _, label := range []string{"enter", "esc", "ctrl+k", "?", "shift+tab", "tab", "up", "↓", "k"} {
		if got := hintPress(label, navigate); got == "" {
			t.Errorf("%q: a single key stays clickable, whatever it is described with", label)
		}
	}
	for _, label := range []string{"ctrl+n/ctrl+p", "n/p"} {
		if got := hintPress(label, navigate); got != "" {
			t.Errorf("%q described as %q presses %q, want no key", label, navigate, got)
		}
	}
	// The inbox's "←/h: prev tab" and "→/l: next tab" switch the tab one
	// way: a click presses the arrow.
	for label, want := range map[string]string{"←/h": "left", "→/l": "right", "left/h": "left"} {
		if got := hintPress(label, "switch tab"); got != want {
			t.Errorf("hintPress(%q) = %q, want %q", label, got, want)
		}
	}

	// The keys the user bound to moving up and down, to the tabs and to
	// the split's panes move too.
	saved := config.Keybinds
	t.Cleanup(func() { config.Keybinds = saved })
	config.Keybinds.Global.NavUp, config.Keybinds.Global.NavDown = "p", "n"
	if got := pressForLabel("↑/p"); got != "" {
		t.Errorf("pressForLabel(\"↑/p\") with p bound to up = %q, want no key", got)
	}
	config.Keybinds.Folder.FocusPreview, config.Keybinds.Folder.FocusInbox = "ctrl+l", "ctrl+h"
	if got := pressForLabel("ctrl+l/ctrl+h"); got != "" {
		t.Errorf("pressForLabel(\"ctrl+l/ctrl+h\") bound to the split's panes = %q, want no key", got)
	}
	config.Keybinds.Inbox.NextTab = "L"
	if got := pressForLabel("→/L"); got != "right" {
		t.Errorf("pressForLabel(\"→/L\") with L bound to the next tab = %q, want right", got)
	}
}

// hintKey runs cmd, what a click on a key hint returns, and returns the key
// it presses: the HintPressMsg the root handles as that key, typed.
func hintKey(t *testing.T, cmd tea.Cmd) tea.KeyPressMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("the click returned no command")
	}
	msg := cmd()
	press, ok := msg.(HintPressMsg)
	if !ok {
		t.Fatalf("the click produced %#v, want a HintPressMsg", msg)
	}
	return press.Key
}

// TestHintPressCmd checks the command every clickable hint runs: a
// HintPressMsg holding the key exactly as typed, and none for a hint that
// names no key.
func TestHintPressCmd(t *testing.T) {
	for _, press := range []string{"enter", "ctrl+k", "shift+tab", "?", "P"} {
		want, _ := keyPressFromString(press)
		if got := hintKey(t, hintPressCmd(press)); !reflect.DeepEqual(got, want) || got.String() != press {
			t.Errorf("hintPressCmd(%q) pressed %#v, want %#v", press, got, want)
		}
	}
	for _, press := range []string{"", "1-4", "entrée", "↑/↓"} {
		if cmd := hintPressCmd(press); cmd != nil {
			t.Errorf("hintPressCmd(%q) = %#v, want nil", press, cmd())
		}
	}
}

// defaultKeybindStrings returns every key string in the default keybinds.
func defaultKeybindStrings(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../config/default_keybinds.json")
	if err != nil {
		t.Fatal(err)
	}
	var groups map[string]map[string]string
	if err := json.Unmarshal(data, &groups); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, group := range groups {
		for _, k := range group {
			keys = append(keys, k)
		}
	}
	if len(keys) < 30 {
		t.Fatalf("read only %d default keybinds", len(keys))
	}
	return keys
}

// TestKeyPressFromStringRoundTrips is what makes clickable hints work: a
// built key press must print as the same string, since views match keys by
// msg.String().
func TestKeyPressFromStringRoundTrips(t *testing.T) {
	keys := append(defaultKeybindStrings(t),
		"ctrl+x", "ctrl+c", "alt+x", "alt+enter", "ctrl+shift+up", "shift+tab", "enter", "esc", "tab",
		"space", "ctrl+space", "up", "down", "left", "right", "pgup", "pgdown", "home", "end",
		"backspace", "delete", "insert",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12", "f20",
		"a", "z", "A", "Z", "T", "I", "P", "0", "9", "?", "/", "[", "]", "!", "+", "ctrl++", "~", "é",
	)
	for _, s := range keys {
		k, ok := keyPressFromString(s)
		if !ok {
			t.Errorf("keyPressFromString(%q) failed", s)
			continue
		}
		if got := k.String(); got != s {
			t.Errorf("keyPressFromString(%q).String() = %q", s, got)
		}
	}
}

// TestKeyPressFromStringLooksTyped checks the fields views read besides
// String(): text inputs insert Text, and upper-case letters arrive the way
// terminals send them.
func TestKeyPressFromStringLooksTyped(t *testing.T) {
	cases := map[string]tea.KeyPressMsg{
		"a":         {Code: 'a', Text: "a"},
		"T":         {Code: 't', ShiftedCode: 'T', Text: "T", Mod: tea.ModShift},
		"?":         {Code: '?', Text: "?"},
		"space":     {Code: tea.KeySpace, Text: " "},
		"ctrl+k":    {Code: 'k', Mod: tea.ModCtrl},
		"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
		"f5":        {Code: tea.KeyF5},
	}
	for s, want := range cases {
		if got, _ := keyPressFromString(s); got != want {
			t.Errorf("keyPressFromString(%q) = %+v, want %+v", s, got, want)
		}
	}
}

func TestKeyPressFromStringRejectsNonKeys(t *testing.T) {
	for _, s := range []string{"", "ctrl+", "j/k", "foo", "hyperx+a", "f0", "f64", "f01", "ctrl+foo", "\x01"} {
		if k, ok := keyPressFromString(s); ok {
			t.Errorf("keyPressFromString(%q) = %q, want no key", s, k.String())
		}
	}
}

// bindingKeys is a help.KeyMap of a few bindings.
type bindingKeys []key.Binding

func (k bindingKeys) ShortHelp() []key.Binding  { return k }
func (k bindingKeys) FullHelp() [][]key.Binding { return [][]key.Binding{k} }

// TestThemedHelpViewFollowsTokenChanges checks that a help model rendered
// through themedHelpView picks up tokens rebuilt after it was made (the
// terminal reports its background after the first screen is built).
func TestThemedHelpViewFollowsTokenChanges(t *testing.T) {
	keys := bindingKeys{key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit"))}
	h := help.New()
	before := themedHelpView(h, keys)
	useTerminalBackground(t, lipgloss.Color("#ffffff"), false)
	RebuildStyles()
	after := themedHelpView(h, keys)
	faint := ansi.Style{}.ForegroundColor(ui.FgFaint).String()
	if after == before || !strings.Contains(after, faint) {
		t.Fatalf("help drawn after the tokens changed = %q, want the new faint color %q", after, faint)
	}
	if ansi.Strip(after) != ansi.Strip(before) {
		t.Fatalf("restyling changed the help text: %q, want %q", ansi.Strip(after), ansi.Strip(before))
	}
}

func TestThemedHelpStylesUseTokens(t *testing.T) {
	styles := themedHelpStyles()
	if !styles.ShortKey.GetBold() || styles.ShortKey.GetForeground() != ui.FgMuted || styles.FullKey.GetForeground() != ui.FgMuted {
		t.Error("help keys should be bold in the muted foreground")
	}
	if styles.ShortDesc.GetForeground() != ui.FgFaint || styles.FullDesc.GetForeground() != ui.FgFaint {
		t.Error("help descriptions should use the faint foreground")
	}
	if styles.ShortSeparator.GetForeground() != ui.Border || styles.Ellipsis.GetForeground() != ui.FgFaint {
		t.Error("help separators and the ellipsis should be faint")
	}
}
