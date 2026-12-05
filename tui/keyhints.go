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
)

// keyHint is one "icon key: desc" fragment of a key-hint footer. Hints are
// clickable: a click presses the hint's key. A hint without a Key is plain
// text (such as composer.help's "Markdown/HTML") and draws as just its Desc.
type keyHint struct {
	Icon, Key, Desc string
	// Press is the key a click dispatches, in the form keyPressFromString
	// reads; empty when the label names no key, which makes the hint
	// unclickable: views ignore clicks on it and do not highlight it.
	Press string
}

// hintHit is the span of a drawn hint, in cells from the start of its line
// (X1 exclusive), and the key a click on it presses ("" for an unclickable
// hint: the click does nothing).
type hintHit struct {
	X0, X1 int
	Press  string
}

// hintEllipsis marks hints dropped for lack of width.
const hintEllipsis = "…"

// hintsFromEntries turns help bar entries into clickable hints.
func hintsFromEntries(entries []helpEntry) []keyHint {
	hints := make([]keyHint, 0, len(entries))
	for _, e := range entries {
		hints = append(hints, keyHint{Icon: e.icon, Key: e.key, Desc: e.desc, Press: pressForLabel(e.key)})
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
		press := pressForLabel(h.Key)
		if keys := b.Keys(); len(keys) > 0 {
			if _, ok := keyPressFromString(keys[0]); ok {
				press = keys[0]
			}
		}
		hints = append(hints, keyHint{Key: h.Key, Desc: h.Desc, Press: press})
	}
	return hints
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
// "entrée"). Help that reads as a sentence (choice.help) cannot be split:
// such views build their hints in code with the shared key_hints.*
// descriptions (navigate, select, jump, commands, quit).
func hintsFromHelp(text string) []keyHint {
	separator := helpSeparator
	if !strings.Contains(text, helpSeparator) && strings.Contains(text, overlaySeparator) {
		separator = overlaySeparator
	}
	var hints []keyHint
	for _, fragment := range strings.Split(text, separator) {
		fragment = strings.TrimSpace(fragment)
		if fragment == "" {
			continue
		}
		label, desc, ok := strings.Cut(fragment, ": ")
		if !ok {
			hints = append(hints, keyHint{Desc: fragment})
			continue
		}
		hints = append(hints, keyHint{Key: label, Desc: desc, Press: pressForLabel(label)})
	}
	return hints
}

// keyLabelAliases maps the glyphs help labels show for keys to the key
// names a press needs.
var keyLabelAliases = map[string]string{"↑": "up", "↓": "down", "←": "left", "→": "right"}

// pressForLabel returns the key a click on a hint labelled label presses:
// the label itself when it names a key, else the first key of a
// slash-joined label such as "ctrl+j/ctrl+k" or "↑/↓" (skipping parts that
// name no key, such as a translated "rechts" in "rechts/enter"). It returns
// "" when the label names no key.
func pressForLabel(label string) string {
	for _, part := range keysOfLabel(label) {
		if alias, ok := keyLabelAliases[part]; ok {
			part = alias
		}
		if _, ok := keyPressFromString(part); ok {
			return part
		}
	}
	return ""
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

// renderHints draws hints as one footer line and returns the clickable span
// of every drawn hint: hits[i] belongs to hints[i]. The plain text is
// exactly what joinHelp writes for the same entries, so help wording stays
// unchanged. Keys are bold, descriptions and separators faint, and the
// hovered hint (an index into hints, -1 for none) is drawn in the accent.
// When the line is wider than width, whole hints are dropped from the end
// and an ellipsis marks the cut; a width of 0 or less means unlimited.
func renderHints(hints []keyHint, width, hovered int) (string, []hintHit) {
	hits, _ := layoutHints(hints, width)
	separator := lipgloss.NewStyle().Foreground(ui.Border).Render(helpSeparator)
	var b strings.Builder
	for i := range hits {
		if i > 0 {
			b.WriteString(separator)
		}
		b.WriteString(styleHint(hints[i], i == hovered))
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
		b.WriteString(iconStyle.Render(h.Icon) + " ")
	}
	b.WriteString(keyStyle.Render(h.Key))
	b.WriteString(descStyle.Render(": " + h.Desc))
	return b.String()
}

// hintAt returns the index of the hint drawn at column x of the footer line
// (relative to its start), or -1 when x is not on a hint.
func hintAt(hits []hintHit, x int) int {
	for i, hit := range hits {
		if x >= hit.X0 && x < hit.X1 {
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
