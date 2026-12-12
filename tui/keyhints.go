package tui

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
)

// keyHint is one "icon key: desc" fragment of a key-hint footer. Hints are
// clickable: a click presses the hint's key. A hint without a Key is plain
// text (such as composer.help's "Markdown/HTML") and draws as just its Desc.
type keyHint struct {
	Icon, Key, Desc string
	// Press is the key a click dispatches, in the form keyPressFromString
	// reads; empty when the label names no single key to press (no key at
	// all, a range, or moving about: see navigationHint), which makes the
	// hint unclickable: views ignore clicks on it and do not highlight it.
	Press string
}

// hintHit is the span of a drawn hint, in cells from the start of its line
// (X1 exclusive), and the key a click on it presses ("" for an unclickable
// hint: the click does nothing).
type hintHit struct {
	X0, X1 int
	Press  string
}

// HintPressMsg is a key pressed with the mouse: a click on a key hint, or
// on a control that stands for a key, such as a command palette entry that
// replays a key. Views hand it to the root (see hintPressCmd) rather than
// the bare key press so that the root can tell it from typing: the root
// handles Key exactly as the typed key (its own keys such as the command
// palette and quitting, plugin key bindings, then the current view, which
// passes it on to the views inside it), but keeps the pointer and the
// hover, which typing hides.
type HintPressMsg struct {
	Key tea.KeyPressMsg
}

// hintPressCmd returns the command a click on a hint pressing press runs:
// it hands the root a HintPressMsg for that key, as if it was typed. It
// returns nil when press names no key, as an unclickable hint's empty
// Press does: the click does nothing.
func hintPressCmd(press string) tea.Cmd {
	k, ok := keyPressFromString(press)
	if !ok {
		return nil
	}
	return func() tea.Msg { return HintPressMsg{Key: k} }
}

// hintEllipsis marks hints dropped for lack of width.
const hintEllipsis = "…"

// hintsFromEntries turns help bar entries into clickable hints.
func hintsFromEntries(entries []helpEntry) []keyHint {
	hints := make([]keyHint, 0, len(entries))
	for _, e := range entries {
		hints = append(hints, keyHint{Icon: e.icon, Key: e.key, Desc: e.desc, Press: hintPress(e.key, e.desc)})
	}
	return hints
}

// hintsFromBindings turns bubbles key bindings into clickable hints, skipping
// disabled ones the way the bubbles help view does.
func hintsFromBindings(bindings []key.Binding) []keyHint {
	hints := make([]keyHint, 0, len(bindings))
	for _, b := range bindings {
		if !b.Enabled() {
			continue
		}
		h := b.Help()
		hints = append(hints, keyHint{Key: h.Key, Desc: h.Desc, Press: bindingPress(b)})
	}
	return hints
}

// bindingPress returns the key a click on the hint of binding b presses:
// the binding's first key, which is what the view matches, or else the key
// its label names; "" when the hint offers moving about (see
// navigationHint), such as a list's "↑/k: up".
func bindingPress(b key.Binding) string {
	h := b.Help()
	keys := labelKeys(h.Key)
	if navigationHint(keys, h.Desc) {
		return ""
	}
	if bound := b.Keys(); len(bound) > 0 {
		if _, ok := keyPressFromString(bound[0]); ok {
			return bound[0]
		}
	}
	return firstKey(keys)
}

// overlaySeparator joins the fragments of the folder overlays' help lines
// (folder_inbox.help), which use two spaces instead of helpSeparator.
const overlaySeparator = "  "

// hintsFromHelp turns a rendered help line into hints, so views whose help
// is a single translated template (keybindHelp("composer.help"),
// "marketplace.help", the folder overlays' "folder_inbox.help") get
// clickable hints without a key per hint in every locale. The line is split
// at helpSeparator, or at the overlays' double space when it has no
// separator, and each fragment at its first ": " into key and description.
// A fragment without one ("Markdown/HTML") becomes an unclickable hint
// drawn as it is, as does one whose key label names no key (a translated
// "entrée") and one that offers moving about ("↑/↓: navigate"). Help that
// reads as a sentence (choice.help) cannot be split: such views build
// their hints in code with the shared key_hints.* descriptions (navigate,
// select, jump, commands, quit).
func hintsFromHelp(text string) []keyHint {
	separator := helpSeparator
	if !strings.Contains(text, helpSeparator) && strings.Contains(text, overlaySeparator) {
		separator = overlaySeparator
	}
	var hints []keyHint
	for fragment := range strings.SplitSeq(text, separator) {
		fragment = strings.TrimSpace(fragment)
		if fragment == "" {
			continue
		}
		label, desc, ok := strings.Cut(fragment, ": ")
		if !ok {
			hints = append(hints, keyHint{Desc: fragment})
			continue
		}
		hints = append(hints, keyHint{Key: label, Desc: desc, Press: hintPress(label, desc)})
	}
	return hints
}

// keyLabelAliases maps the glyphs help labels show for keys to the key
// names a press needs.
var keyLabelAliases = map[string]string{"↑": "up", "↓": "down", "←": "left", "→": "right"}

// hintPress returns the key a click on the hint "label: desc" presses, as
// pressForLabel does, or "" when the hint offers moving about (see
// navigationHint).
func hintPress(label, desc string) string {
	keys := labelKeys(label)
	if navigationHint(keys, desc) {
		return ""
	}
	return firstKey(keys)
}

// pressForLabel returns the key a click on a hint labelled label presses:
// the label itself when it names a key, else the first key of a
// slash-joined label such as "ctrl+j/ctrl+k" or "enter/space" (skipping
// parts that name no key, such as a translated "rechts" in
// "rechts/enter"). It returns "" when the label names no key, a range
// ("1-4": a click could not tell which) included, and when its keys move
// about (see movesAbout).
func pressForLabel(label string) string {
	keys := labelKeys(label)
	if movesAbout(keys) {
		return ""
	}
	return firstKey(keys)
}

// firstKey returns the first of keys that names a key, or "" when none
// does.
func firstKey(keys []string) string {
	for _, k := range keys {
		if _, ok := keyPressFromString(k); ok {
			return k
		}
	}
	return ""
}

// labelKeys returns the keys a slash-joined key label names, with the
// arrow glyphs turned into the key names a press needs ("↑/k" gives "up"
// and "k").
func labelKeys(label string) []string {
	keys := keysOfLabel(label)
	for i, k := range keys {
		if alias, ok := keyLabelAliases[k]; ok {
			keys[i] = alias
		}
	}
	return keys
}

// navigationHint reports whether a hint naming keys, described as desc,
// offers moving about a list or between fields rather than one action: its
// keys move about (see movesAbout), or it names several keys and is
// described with the shared navigation text (key_hints.navigate), such as
// the composer's remapped field keys "ctrl+n/ctrl+p: navigate". Such hints
// are not clickable. A single key stays clickable, whatever it is
// described with.
func navigationHint(keys []string, desc string) bool {
	return movesAbout(keys) || (len(keys) > 1 && desc == t("key_hints.navigate"))
}

// movesAbout reports whether keys, the keys one hint names, move a cursor
// or the focus about rather than do one thing: keys that move different
// ways ("↑/↓", "j/k", "↑/↓/p/n", "tab/shift+tab", "]/[" between the
// split's panes), or two or more keys that all step a list's cursor the
// same way up or down ("↑/k: up"). A click could only press one of them,
// a step one way, which is not what the hint offers: "↑/↓: navigate" on
// the home screen jumped from its first entry to its last. A single key,
// a key that moves among keys that act ("right/enter: select") and keys
// that all move the same way sideways, which switch to the next or the
// previous tab ("→/l: next tab"), are not moving about: a click presses
// them.
func movesAbout(keys []string) bool {
	moving, way := 0, wayNone
	for _, k := range keys {
		w := wayOf(k)
		if w == wayNone {
			continue
		}
		if way != wayNone && w != way {
			return true
		}
		way = w
		moving++
	}
	stepsList := way == wayUp || way == wayDown
	return stepsList && moving > 1 && moving == len(keys)
}

// keyWay is the way a key moves a cursor or the focus.
type keyWay int

const (
	wayNone keyWay = iota
	wayUp
	wayDown
	wayLeft
	wayRight
)

// keyWays maps the keys that move a cursor or the focus, by the names a
// press needs, to the way they move it: the arrows, the page keys, tab and
// shift+tab, and vim's h/j/k/l.
var keyWays = map[string]keyWay{
	"up": wayUp, "k": wayUp, "pgup": wayUp, keyShiftTab: wayUp,
	keyDown: wayDown, "j": wayDown, "pgdown": wayDown, "tab": wayDown,
	keyLeft: wayLeft, "h": wayLeft,
	keyRight: wayRight, "l": wayRight,
}

// wayOf returns the way key moves a cursor or the focus, wayNone when it
// moves nothing. The keys the user bound to moving up and down, to the
// inbox's tabs and to focusing either pane of the split preview ("]" the
// preview, "[" the inbox: opposite ways, like the tabs) move too.
func wayOf(key string) keyWay {
	if way, ok := keyWays[key]; ok {
		return way
	}
	kb := config.Keybinds
	switch key {
	case "": // matches no unbound key
	case kb.Global.NavUp:
		return wayUp
	case kb.Global.NavDown:
		return wayDown
	case kb.Inbox.PrevTab, kb.Folder.FocusInbox:
		return wayLeft
	case kb.Inbox.NextTab, kb.Folder.FocusPreview:
		return wayRight
	}
	return wayNone
}

// keysOfLabel splits a slash-joined key label into its parts. A slash that
// is itself a key ("/", "ctrl+/", the first part of "//k") is not a
// separator: one that starts a part or follows a "+" belongs to the key.
func keysOfLabel(label string) []string {
	var parts []string
	start := 0
	for i := 1; i < len(label); i++ {
		if label[i] == '/' && i > start && label[i-1] != '+' {
			parts = append(parts, label[start:i])
			start = i + 1
		}
	}
	return append(parts, label[start:])
}

// renderHints draws hints as one footer line and returns the span of every
// drawn hint: hits[i] belongs to hints[i], and hintAt finds the clickable
// ones. The plain text is exactly what joinHelp writes for the same
// entries, so help wording stays unchanged. Keys are bold, descriptions
// and separators faint, and the hovered hint (an index into hints, -1 for
// none) is drawn in the accent when it can be clicked.
// When the line is wider than width, whole hints are dropped from the end
// and an ellipsis marks the cut; a width of 0 or less means unlimited.
func renderHints(hints []keyHint, width, hovered int) (string, []hintHit) {
	hits, _ := layoutHints(hints, width)
	separator := lipgloss.NewStyle().Foreground(ui.Border).Render(helpSeparator)
	var b strings.Builder
	for i, h := range hints[:len(hits)] {
		if i > 0 {
			b.WriteString(separator)
		}
		b.WriteString(styleHint(h, i == hovered))
	}
	if len(hits) < len(hints) {
		b.WriteString(lipgloss.NewStyle().Foreground(ui.FgFaint).Render(hintTail(len(hits))))
	}
	return b.String(), hits
}

// layoutHints places hints on a line of width cells exactly as renderHints
// draws them, without styling anything: the span of every hint drawn and the
// width of the whole line, ellipsis included. Views that hit-test a footer
// on every pointer move use it instead of rendering the footer each time.
func layoutHints(hints []keyHint, width int) (hits []hintHit, lineWidth int) {
	texts := make([]string, len(hints))
	for i, h := range hints {
		texts[i] = hintText(h)
	}
	visible := len(hints)
	if width > 0 {
		visible = fittingHints(texts, width)
	}
	separatorWidth := ansi.StringWidth(helpSeparator)
	hits = make([]hintHit, 0, visible)
	x := 0
	for i := range visible {
		if i > 0 {
			x += separatorWidth
		}
		w := ansi.StringWidth(texts[i])
		hits = append(hits, hintHit{X0: x, X1: x + w, Press: hints[i].Press})
		x += w
	}
	if visible < len(hints) {
		x += ansi.StringWidth(hintTail(visible))
	}
	return hits, x
}

// hintTail is the ellipsis that ends a line after its first visible hints
// when the others were dropped, a space apart from the last hint drawn.
func hintTail(visible int) string {
	if visible > 0 {
		return " " + hintEllipsis
	}
	return hintEllipsis
}

// hintText is the plain text of a hint, worded exactly like helpEntry; a
// hint without a key is just its description.
func hintText(h keyHint) string {
	if h.Key == "" {
		return h.Desc
	}
	return helpItem(h.Icon, h.Key, h.Desc).String()
}

// fittingHints returns how many leading hints fit in width cells, leaving
// room for the trailing ellipsis whenever some hints are dropped.
func fittingHints(texts []string, width int) int {
	separatorWidth := ansi.StringWidth(helpSeparator)
	total := 0
	for i, text := range texts {
		if i > 0 {
			total += separatorWidth
		}
		total += ansi.StringWidth(text)
	}
	if total <= width {
		return len(texts)
	}
	used := 0
	for i, text := range texts {
		next := used + ansi.StringWidth(text)
		if i > 0 {
			next += separatorWidth
		}
		if next+1+ansi.StringWidth(hintEllipsis) > width {
			return i
		}
		used = next
	}
	return len(texts)
}

// styleHint draws one hint: the key bold, the description faint, everything
// in the accent while the pointer is over it. A hint that cannot be clicked
// (no Press) is never highlighted, and one without a key shows only its
// description.
func styleHint(h keyHint, hovered bool) string {
	iconStyle := lipgloss.NewStyle().Foreground(ui.FgMuted)
	keyStyle := lipgloss.NewStyle().Foreground(ui.FgMuted).Bold(true)
	descStyle := lipgloss.NewStyle().Foreground(ui.FgFaint)
	if hovered && h.Press != "" {
		iconStyle = iconStyle.Foreground(ui.AccentStrong)
		keyStyle = keyStyle.Foreground(ui.AccentStrong)
		descStyle = descStyle.Foreground(ui.AccentStrong)
	}
	if h.Key == "" {
		return descStyle.Render(h.Desc)
	}
	var b strings.Builder
	if h.Icon != "" {
		b.WriteString(iconStyle.Render(h.Icon))
		b.WriteString(" ")
	}
	b.WriteString(keyStyle.Render(h.Key))
	b.WriteString(descStyle.Render(": " + h.Desc))
	return b.String()
}

// hintAt returns the index of the clickable hint drawn at column x of the
// footer line (relative to its start), or -1 when x is not on one. An
// unclickable hint is never hit, so it gets no hover, no hand pointer and
// no click.
func hintAt(hits []hintHit, x int) int {
	for i, hit := range hits {
		if x >= hit.X0 && x < hit.X1 && hit.Press != "" {
			return i
		}
	}
	return -1
}

// namedKeys maps the key names Bubble Tea prints (tea.Key.String) to their
// key codes.
var namedKeys = map[string]rune{
	"enter":     tea.KeyEnter,
	"return":    tea.KeyEnter,
	"tab":       tea.KeyTab,
	"esc":       tea.KeyEscape,
	"escape":    tea.KeyEscape,
	keySpaceBar: tea.KeySpace,
	"backspace": tea.KeyBackspace,
	"delete":    tea.KeyDelete,
	"insert":    tea.KeyInsert,
	"up":        tea.KeyUp,
	"down":      tea.KeyDown,
	"left":      tea.KeyLeft,
	"right":     tea.KeyRight,
	"home":      tea.KeyHome,
	"end":       tea.KeyEnd,
	"pgup":      tea.KeyPgUp,
	"pgdown":    tea.KeyPgDown,
}

// keyModifiers maps the modifier names of key strings to their flags.
var keyModifiers = map[string]tea.KeyMod{
	"ctrl":  tea.ModCtrl,
	"alt":   tea.ModAlt,
	"shift": tea.ModShift,
	"meta":  tea.ModMeta,
	"hyper": tea.ModHyper,
	"super": tea.ModSuper,
}

// keyPressFromString builds the key press a terminal would send for a key
// string such as "ctrl+k", "shift+tab", "f5" or "?", so that its String()
// gives the same string back and every view matches it exactly like the
// real key. It reports false when s names no key.
func keyPressFromString(s string) (tea.KeyPressMsg, bool) {
	mods, name := splitModifiers(s)
	var mod tea.KeyMod
	for _, m := range mods {
		flag, ok := keyModifiers[m]
		if !ok {
			return tea.KeyPressMsg{}, false
		}
		mod |= flag
	}
	if code, ok := namedKeys[name]; ok {
		k := tea.KeyPressMsg{Code: code, Mod: mod}
		if code == tea.KeySpace && mod == 0 {
			k.Text = " "
		}
		return k, true
	}
	if code, ok := functionKey(name); ok {
		return tea.KeyPressMsg{Code: code, Mod: mod}, true
	}
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 || size != len(name) || !unicode.IsPrint(r) || r == utf8.RuneError {
		return tea.KeyPressMsg{}, false
	}
	if mod != 0 {
		return tea.KeyPressMsg{Code: r, Mod: mod}, true
	}
	if r < utf8.RuneSelf && unicode.IsUpper(r) {
		// Terminals report an upper-case letter as shift plus the letter.
		return tea.KeyPressMsg{Code: unicode.ToLower(r), ShiftedCode: r, Text: name, Mod: tea.ModShift}, true
	}
	return tea.KeyPressMsg{Code: r, Text: name}, true
}

// splitModifiers splits "ctrl+shift+x" into its modifiers and key. A "+" that
// is the key itself ("+", "ctrl++") stays the key.
func splitModifiers(s string) (mods []string, name string) {
	if strings.HasSuffix(s, "++") || s == "+" {
		name = "+"
		s = strings.TrimSuffix(s[:len(s)-1], "+")
	} else {
		i := strings.LastIndex(s, "+")
		name = s[i+1:]
		s = s[:max(0, i)]
	}
	if s != "" {
		mods = strings.Split(s, "+")
	}
	return mods, name
}

// functionKey returns the key code of "f1" to "f63".
func functionKey(name string) (rune, bool) {
	if len(name) < 2 || name[0] != 'f' {
		return 0, false
	}
	n, err := strconv.Atoi(name[1:])
	if err != nil || n < 1 || n > 63 || name[1] == '0' || name[1] == '+' {
		return 0, false
	}
	return tea.KeyF1 + rune(n-1), true
}

// themedHelpView renders a bubbles help model's short help styled like the
// key-hint footer. It restyles the model on every call because the tokens
// change after views are built (the terminal reports its background after
// the first screen, the user switches themes): styles stored in a
// constructor would keep the old colors. Views render their help.Model
// through it instead of setting Styles themselves.
func themedHelpView(h help.Model, keys help.KeyMap) string {
	h.Styles = themedHelpStyles()
	return h.View(keys)
}

// themedHelpStyles styles a bubbles help model like the key-hint footer:
// keys bold, descriptions faint, separators in the border color. The
// separator text itself (help.Model.ShortSeparator) is left as it is. Build
// them when rendering (see themedHelpView), never in a constructor.
func themedHelpStyles() help.Styles {
	keyStyle := lipgloss.NewStyle().Foreground(ui.FgMuted).Bold(true)
	descStyle := lipgloss.NewStyle().Foreground(ui.FgFaint)
	separator := lipgloss.NewStyle().Foreground(ui.Border)
	return help.Styles{
		Ellipsis:       lipgloss.NewStyle().Foreground(ui.FgFaint),
		ShortKey:       keyStyle,
		ShortDesc:      descStyle,
		ShortSeparator: separator,
		FullKey:        keyStyle,
		FullDesc:       descStyle,
		FullSeparator:  separator,
	}
}
