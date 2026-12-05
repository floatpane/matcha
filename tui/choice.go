package tui

import (
	"image/color"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/theme"
)

// Styles defined locally to avoid import issues.
var (
	docStyle          = lipgloss.NewStyle().Margin(1, 2)
	titleStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFDF5")).Background(lipgloss.Color("#25A065")).Padding(0, 1)
	listHeader        = lipgloss.NewStyle().Foreground(lipgloss.Color("241")).PaddingBottom(1)
	itemStyle         = lipgloss.NewStyle().PaddingLeft(2)
	selectedItemStyle = lipgloss.NewStyle().PaddingLeft(2).Foreground(lipgloss.Color("42"))
)

// ASCII logo for the start screen
const choiceLogo = `
███╗   ███╗ █████╗ ████████╗ ██████╗ ██╗  ██╗ █████╗
████╗ ████║██╔══██╗╚══██╔══╝██╔════╝ ██║  ██║██╔══██╗
██╔████╔██║███████║   ██║   ██║      ███████║███████║
██║╚██╔╝██║██╔══██║   ██║   ██║      ██╔══██║██╔══██║
██║ ╚═╝ ██║██║  ██║   ██║   ╚██████╗ ██║  ██║██║  ██║
╚═╝     ╚═╝╚═╝  ╚═╝   ╚═╝    ╚═════╝ ╚═╝  ╚═╝╚═╝  ╚═╝
`

// The menu card's rows are as wide as the longest of them (or the title)
// needs, within these bounds, and never wider than the screen.
const (
	homeCardMinWidth = 34
	homeCardMaxWidth = 48
)

const (
	// homeCardPadX is the blank column between the card's border and its
	// rows on either side.
	homeCardPadX = 1
	// homeCardFrame is the columns the border and its padding add to the
	// card's rows.
	homeCardFrame = 2 + 2*homeCardPadX
	// homeBorderMinWidth is the narrowest screen the card keeps its border
	// on: below it those columns go to the labels.
	homeBorderMinWidth = 20
	// homeRowLead is the cells before an entry's icon: the selection marker
	// and a space.
	homeRowLead = 2
	// homeIconGap is the blank cells between an entry's icon and its label.
	homeIconGap = 2
	// homeDigitGap is the blank cells a row would like between its label and
	// its digit.
	homeDigitGap = 2
	// homeMinLabel is the fewest label cells a row keeps before it gives up
	// showing its digit.
	homeMinLabel = 6
	// homeGap is the blank rows between the parts stacked on the home screen
	// (the logo with the subtitle right under it, the notices and the card)
	// while the screen has room for them.
	homeGap = 1
	// homeNoticeMinText is the fewest cells a notice's text keeps beside its
	// glyph; on narrower cards the whole notice wraps instead, its text
	// continuing under the glyph.
	homeNoticeMinText = 8
)

// pointerShapeHand is the pointer shape over things a click activates.
const pointerShapeHand = "pointer"

// homeEntry is one entry of the home menu: its icon, the i18n key of its
// label and the command that opens it.
type homeEntry struct {
	icon     string
	labelKey string
	open     tea.Cmd
}

// label returns the entry's translated label on one line.
func (e homeEntry) label() string {
	return labelSpaces.Replace(t(e.labelKey))
}

// homeEntries lists the home menu in its fixed order: Inbox, Compose,
// Drafts (only while there are saved drafts), Marketplace, Settings. The
// demo tapes reach entries by pressing Down a number of times, so the order
// must not change.
func homeEntries(drafts bool) []homeEntry {
	entries := []homeEntry{
		{icon: "", labelKey: "choice.inbox", open: func() tea.Msg { return GoToInboxMsg{} }},
		{icon: "", labelKey: "choice.compose", open: func() tea.Msg { return GoToSendMsg{} }},
	}
	if drafts {
		entries = append(entries, homeEntry{icon: "", labelKey: "choice.drafts", open: func() tea.Msg { return GoToDraftsMsg{} }})
	}
	return append(entries,
		homeEntry{icon: "", labelKey: "choice.marketplace", open: func() tea.Msg { return GoToMarketplaceMsg{} }},
		homeEntry{icon: "", labelKey: "choice.settings", open: func() tea.Msg { return GoToSettingsMsg{} }},
	)
}

// Choice is the home screen: the logo, who is signed in, notices and the
// menu card, centred, with clickable key hints on the last row.
//
// It is a value type: the root model and the tests copy it freely. The
// pointer state that the value-receiver Hover has to change therefore lives
// behind mouse, which every copy shares.
type Choice struct {
	cursor          int
	entries         []homeEntry
	subtitle        string
	UpdateAvailable bool
	LatestVersion   string
	CurrentVersion  string
	width           int
	height          int
	keybindWarnings []string
	mouse           *choiceMouse
}

// choiceMouse is the home screen's pointer state (see Choice). Only the
// pointer position is stored: what lies under it is resolved from the
// current layout whenever it is needed, so it is never stale.
type choiceMouse struct {
	pointer pointerPos
}

// NewChoice builds the home screen.
func NewChoice() Choice {
	return Choice{
		entries:         homeEntries(config.HasDrafts()),
		keybindWarnings: config.ValidateKeybinds(config.Keybinds),
		mouse:           &choiceMouse{},
	}
}

// SetAccounts shows who is signed in under the logo: "Name · address" for a
// single account (only the address when it has no name), the number of
// accounts when there are several, and nothing when there are none.
func (m *Choice) SetAccounts(accounts []config.Account) {
	m.subtitle = accountsSubtitle(accounts)
}

// accountsSubtitle is the line SetAccounts shows for accounts.
func accountsSubtitle(accounts []config.Account) string {
	switch len(accounts) {
	case 0:
		return ""
	case 1:
		acc := accounts[0]
		address := acc.GetFetchEmail()
		switch {
		case acc.Name == "":
			return address
		case address == "":
			return acc.Name
		default:
			return acc.Name + " · " + address
		}
	default:
		return tn("choice.account_count", len(accounts), nil)
	}
}

func (m Choice) Init() tea.Cmd {
	return nil
}

// open moves the cursor to entry i and opens it.
func (m Choice) open(i int) (tea.Model, tea.Cmd) {
	if i < 0 || i >= len(m.entries) {
		return m, nil
	}
	m.cursor = i
	return m, m.entries[i].open
}

// wrapCursor wraps the entry index i around the menu, so moving past the
// last entry selects the first and the other way round.
func (m Choice) wrapCursor(i int) int {
	n := len(m.entries)
	if n == 0 {
		return 0
	}
	return (i%n + n) % n
}

// digitEntry returns the entry a digit key opens: "1" the first one, and so
// on, as numbered at the right edge of the rows.
func (m Choice) digitEntry(key string) (int, bool) {
	if len(key) != 1 || key[0] < '1' || key[0] > '9' {
		return 0, false
	}
	i := int(key[0] - '1')
	return i, i < len(m.entries)
}

func (m Choice) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tea.MouseWheelMsg:
		return m.handleWheel(msg), nil
	case tea.MouseClickMsg:
		return m.handleClick(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m.handleUpdateNotice(msg), nil
}

// handleKey moves the cursor (wrapping around) and opens entries: enter
// opens the selected one, a digit the one it numbers. Every other key (the
// palette, quit) is left to the root.
func (m Choice) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	kb := config.Keybinds
	switch key := msg.String(); key {
	case "up", kb.Global.NavUp:
		m.cursor = m.wrapCursor(m.cursor - 1)
	case keyDown, kb.Global.NavDown:
		m.cursor = m.wrapCursor(m.cursor + 1)
	case keyEnter:
		return m.open(m.cursor)
	default:
		if i, ok := m.digitEntry(key); ok {
			return m.open(i)
		}
	}
	return m, nil
}

// handleWheel moves the cursor one entry per wheel step, wrapping around.
func (m Choice) handleWheel(msg tea.MouseWheelMsg) Choice {
	switch msg.Button {
	case tea.MouseWheelDown:
		m.cursor = m.wrapCursor(m.cursor + 1)
	case tea.MouseWheelUp:
		m.cursor = m.wrapCursor(m.cursor - 1)
	default:
	}
	return m
}

// handleClick opens the entry clicked on (a single click is enough) and
// presses the key of a clicked footer hint, as if it was typed, so the root
// handles the keys it owns (the palette, quitting) as usual.
func (m Choice) handleClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	l := m.layout()
	if i := l.entryAt(msg.X, msg.Y); i >= 0 {
		return m.open(i)
	}
	if i := l.hintAt(msg.X, msg.Y); i >= 0 {
		return m, pressKey(l.hints[i].Press)
	}
	return m, nil
}

// pressKey returns a command that presses key as if it was typed, or nil when
// key names no key (an unclickable hint).
func pressKey(key string) tea.Cmd {
	press, ok := keyPressFromString(key)
	if !ok {
		return nil
	}
	return func() tea.Msg { return press }
}

// handleUpdateNotice records an update notification from another package
// without importing its type: a struct named 'UpdateAvailableMsg' with
// 'Latest' and 'Current' string fields.
func (m Choice) handleUpdateNotice(msg tea.Msg) Choice {
	rv := reflect.ValueOf(msg)
	if !rv.IsValid() || rv.Kind() != reflect.Struct || rv.Type().Name() != "UpdateAvailableMsg" {
		return m
	}
	updated := false
	if f := rv.FieldByName("Latest"); f.IsValid() && f.Kind() == reflect.String {
		m.LatestVersion = f.String()
		updated = true
	}
	if c := rv.FieldByName("Current"); c.IsValid() && c.Kind() == reflect.String {
		m.CurrentVersion = c.String()
		updated = true
	}
	if updated {
		m.UpdateAvailable = true
	}
	return m
}

// Hover implements Hoverer: it records the pointer and reports whether that
// changes what is drawn, another entry or footer hint lighting up. It never
// moves the cursor.
func (m Choice) Hover(x, y int) bool {
	if m.mouse == nil {
		return false
	}
	l := m.layout()
	before := m.hovered(l)
	if !m.mouse.pointer.set(x, y) {
		return false
	}
	return m.hovered(l) != before
}

// PointerShape implements PointerShaper: the hand over the entries and the
// footer hints a click presses.
func (m Choice) PointerShape() string {
	if m.mouse == nil || !m.mouse.pointer.inside {
		return ""
	}
	l := m.layout()
	x, y := m.mouse.pointer.x, m.mouse.pointer.y
	if l.entryAt(x, y) >= 0 || l.clickableHintAt(x, y) >= 0 {
		return pointerShapeHand
	}
	return ""
}

// homeHover is what hover draws on the home screen: the entry row under the
// pointer, unless it is the selected one, which looks the same hovered or
// not, and the clickable footer hint under it; -1 for none.
type homeHover struct {
	entry, hint int
}

// hovered returns what hover draws with the pointer where it was last seen.
func (m Choice) hovered(l homeLayout) homeHover {
	h := homeHover{entry: -1, hint: -1}
	if m.mouse == nil || !m.mouse.pointer.inside {
		return h
	}
	x, y := m.mouse.pointer.x, m.mouse.pointer.y
	if i := l.entryAt(x, y); i != m.cursor {
		h.entry = i
	}
	h.hint = l.clickableHintAt(x, y)
	return h
}

// homeLayout is where everything on the home screen goes, in screen cells.
// Choice.layout computes it for View, clicks and hover alike, so what a click
// hits is always what is drawn there.
type homeLayout struct {
	// width x height is the area drawn: the screen, or the natural size of
	// the content while the screen size is unknown.
	width, height int

	logo         homeLogo // no lines when left out
	logoX, logoY int

	subtitle             string // cut to the width; "" when left out
	subtitleX, subtitleY int

	notices          []string // plain lines, wrapped to the card's width
	noticeX, noticeY int

	title          string
	bordered       bool // the card is a titled Panel
	titled         bool // without a border: a title line above the rows
	cardX, cardY   int
	cardW, cardH   int
	rowX, rowY     int // the first entry row drawn
	rowW, rows     int // its width and the number of rows drawn
	first          int // the entry drawn on the first row
	hitX, hitW     int // the columns a click on a row hits
	hints          []keyHint
	hits           []hintHit // relative to footerX
	footerX        int
	footerY        int // -1 without a footer
	footerWidth    int
	noticesDropped bool // some notice lines did not fit
}

// homeStack is the heights of the parts stacked in the middle of the home
// screen, top to bottom (0 = left out), and the blank rows between
// neighbouring parts, except that the subtitle sits right under the logo:
// the two belong together.
type homeStack struct {
	logo, subtitle, notices, card int
	gap                           int
}

// height returns the rows the stack takes.
func (s homeStack) height() int {
	_, bottom := s.place(0)
	return bottom
}

// fit drops decoration until the stack is no taller than rows: the logo
// first, then the subtitle, then the gaps and finally the notice lines that
// still do not fit. The card is sized to fit beforehand (see sizeCard).
func (s homeStack) fit(rows int) homeStack {
	if s.height() > rows {
		s.logo = 0
	}
	if s.height() > rows {
		s.subtitle = 0
	}
	if s.height() > rows {
		s.gap = 0
	}
	if over := s.height() - rows; over > 0 {
		s.notices = max(0, s.notices-over)
	}
	return s
}

// tops returns the first row of every part when the stack starts at row top
// (-1 for parts left out).
func (s homeStack) tops(top int) (logo, subtitle, notices, card int) {
	at, _ := s.place(top)
	return at[0], at[1], at[2], at[3]
}

// place stacks the parts from row top down and returns the first row of
// each of them, top to bottom (-1 for parts left out), and the row below the
// stack. height and tops both come from it, so they always agree.
func (s homeStack) place(top int) (tops [4]int, bottom int) {
	// The blank rows above each part when another one is drawn above it:
	// none between the logo and the subtitle.
	parts := [...]struct{ rows, gapAbove int }{
		{s.logo, 0},
		{s.subtitle, 0},
		{s.notices, s.gap},
		{s.card, s.gap},
	}
	y := top
	for i, p := range parts {
		tops[i] = -1
		if p.rows <= 0 {
			continue
		}
		if y > top {
			y += p.gapAbove
		}
		tops[i] = y
		y += p.rows
	}
	return tops, y
}

// unlimitedRows stands for the rows of a screen whose height is unknown:
// nothing is dropped for lack of room.
const unlimitedRows = math.MaxInt32

// layout places everything on the home screen for its current size, or at
// its natural size while the size is unknown. The whole block (logo,
// subtitle, notices, card) is centred in the rows above the footer, which
// sits on the last row. It measures plain text and styles nothing, so hover
// can afford it on every pointer move.
func (m Choice) layout() homeLayout {
	known := m.width > 0 && m.height > 0
	n := len(m.entries)
	l := homeLayout{width: m.width, height: m.height, title: t("choice.what_to_do"), footerY: -1}
	logo := logoFor(homeScreenLogo)
	content := m.cardContentWidth(l.title)
	if known {
		l.hints = m.footerHints(l.width)
	} else {
		l.hints = m.footerHints(0)
		l.width = m.naturalWidth(logo, content, l.hints)
	}

	rows := unlimitedRows
	footer := !known || m.height >= n+1 // every entry keeps its row first
	if known {
		rows = m.height
		if footer {
			rows--
		}
	}
	l.sizeCard(n, content, rows, m.cursor)

	l.logo = logo.fit(l.width)
	l.subtitle = fitLabel(m.subtitle, l.width)
	l.notices = m.noticeLines(max(1, l.cardW))
	stack := homeStack{
		logo:     len(l.logo.lines),
		subtitle: min(1, len(l.subtitle)),
		notices:  len(l.notices),
		card:     l.cardH,
		gap:      homeGap,
	}.fit(rows)
	if stack.notices < len(l.notices) {
		l.notices, l.noticesDropped = l.notices[:stack.notices], true
	}
	if !known {
		rows = stack.height()
		l.height = rows + 2 // a blank row, then the footer
	}

	logoY, subtitleY, noticeY, cardY := stack.tops((rows - stack.height()) / 2)
	if logoY < 0 {
		l.logo = homeLogo{}
	}
	if subtitleY < 0 {
		l.subtitle = ""
	}
	l.logoX, l.logoY = (l.width-l.logo.width)/2, logoY
	l.subtitleX, l.subtitleY = (l.width-ansi.StringWidth(l.subtitle))/2, subtitleY
	l.cardX = (l.width - l.cardW) / 2
	l.noticeX, l.noticeY = l.cardX, noticeY
	l.placeCard(cardY)
	if footer {
		l.placeFooter()
	}
	return l
}

// naturalWidth is the width the home screen takes while the screen size is
// unknown: that of its widest part.
func (m Choice) naturalWidth(logo homeLogo, content int, hints []keyHint) int {
	_, footer := layoutHints(hints, 0)
	return max(logo.width, ansi.StringWidth(m.subtitle), content+homeCardFrame, footer)
}

// sizeCard sizes the menu card for rows free rows (the footer's excluded):
// a titled panel when the screen is wide enough for its border and every
// entry fits inside it; otherwise just the entry rows, under the title while
// there is a row for it. When even the rows do not all fit, the window of
// rows drawn follows the cursor.
func (l *homeLayout) sizeCard(n, content, rows, cursor int) {
	l.bordered = l.width >= homeBorderMinWidth && rows >= n+2
	if l.bordered {
		l.cardW = min(content+homeCardFrame, l.width)
		l.rowW, l.rows, l.cardH = l.cardW-homeCardFrame, n, n+2
		return
	}
	l.cardW = max(0, min(content, l.width))
	l.rowW = l.cardW
	l.titled = rows >= n+1
	l.rows = max(0, min(n, rows))
	l.cardH = l.rows
	if l.titled {
		l.cardH++
	}
	l.first = min(max(0, cursor-l.rows+1), n-l.rows)
}

// placeCard puts the card's top-left corner on row y and the entry rows and
// their click area inside it.
func (l *homeLayout) placeCard(y int) {
	l.cardY = y
	if l.bordered {
		l.rowX, l.rowY = l.cardX+1+homeCardPadX, y+1
		l.hitX, l.hitW = l.cardX+1, l.cardW-2 // the padding beside a row hits it too
		return
	}
	l.rowX, l.rowY = l.cardX, y
	if l.titled {
		l.rowY++
	}
	l.hitX, l.hitW = l.rowX, l.rowW
}

// placeFooter centres the key hints on the last row.
func (l *homeLayout) placeFooter() {
	l.hits, l.footerWidth = layoutHints(l.hints, l.width)
	l.footerX, l.footerY = max(0, (l.width-l.footerWidth)/2), l.height-1
}

// entryAt returns the entry whose row is drawn at (x, y), or -1.
func (l homeLayout) entryAt(x, y int) int {
	if l.rows <= 0 || x < l.hitX || x >= l.hitX+l.hitW || y < l.rowY || y >= l.rowY+l.rows {
		return -1
	}
	return l.first + y - l.rowY
}

// hintAt returns the footer hint drawn at (x, y), or -1.
func (l homeLayout) hintAt(x, y int) int {
	if l.footerY < 0 || y != l.footerY {
		return -1
	}
	return hintAt(l.hits, x-l.footerX)
}

// clickableHintAt returns the footer hint drawn at (x, y) when a click on
// it presses a key, or -1.
func (l homeLayout) clickableHintAt(x, y int) int {
	if i := l.hintAt(x, y); i >= 0 && l.hints[i].Press != "" {
		return i
	}
	return -1
}

// cardContentWidth returns the width the card's rows would like: room for
// the widest row (marker, icon, label and digit) and for the title in the
// top border, within [homeCardMinWidth, homeCardMaxWidth].
func (m Choice) cardContentWidth(title string) int {
	// The top border spends six of the card's cells around the title, four
	// of which the rows' width does not include.
	widest := ansi.StringWidth(labelSpaces.Replace(title)) + 2
	for i, e := range m.entries {
		row := homeRowLead + ansi.StringWidth(e.icon) + homeIconGap + ansi.StringWidth(e.label()) +
			homeDigitGap + len(strconv.Itoa(i+1))
		widest = max(widest, row)
	}
	return min(max(widest, homeCardMinWidth), homeCardMaxWidth)
}

// footerHints returns the footer's key hints for a line width cells wide (0
// or less: unlimited), worded with the shared key_hints descriptions and the
// configured keys: navigate, select, jump (digits; not clickable, a click
// could not tell which), the command palette when it has a key, and quit.
// When they do not all fit, the jump hint goes first, as every row shows its
// digit anyway: how to quit and open the palette stays in sight on narrow
// screens and in long translations (renderHints drops more from the end
// only when even that is too wide).
func (m Choice) footerHints(width int) []keyHint {
	kb := config.Keybinds
	nav := navArrowsLabel()
	lead := []keyHint{
		{Key: nav, Desc: t("key_hints.navigate"), Press: pressForLabel(nav)},
		{Key: keyEnter, Desc: t("key_hints.select"), Press: keyEnter},
	}
	var tail []keyHint
	if palette := kb.Global.CommandPalette; palette != "" {
		tail = append(tail, keyHint{Key: palette, Desc: t("key_hints.commands"), Press: pressForLabel(palette)})
	}
	quit := kbKey(kb.Global.Quit, keyCtrlC)
	tail = append(tail, keyHint{Key: quit, Desc: t("key_hints.quit"), Press: pressForLabel(quit)})

	hints := slices.Concat(lead, m.jumpHint(), tail)
	if hits, _ := layoutHints(hints, width); len(hits) < len(hints) {
		return slices.Concat(lead, tail)
	}
	return hints
}

// jumpHint returns the hint for the digit keys that open entries ("1-5:
// jump"), or none without entries.
func (m Choice) jumpHint() []keyHint {
	keys := "1"
	switch n := len(m.entries); {
	case n == 0:
		return nil
	case n > 1:
		keys += "-" + strconv.Itoa(n)
	}
	return []keyHint{{Key: keys, Desc: t("key_hints.jump")}}
}

// homeNotice is a notice shown above the card, a callout: a glyph saying
// what kind of notice it is, then its text.
type homeNotice struct {
	glyph, text string
}

// notices returns the notices shown above the card: keybind warnings (⚠)
// and the update notice (↑).
func (m Choice) notices() []homeNotice {
	notices := make([]homeNotice, 0, len(m.keybindWarnings)+1)
	for _, w := range m.keybindWarnings {
		notices = append(notices, homeNotice{glyph: "⚠", text: "keybind " + w})
	}
	if m.UpdateAvailable {
		cur := m.CurrentVersion
		if cur == "" {
			cur = t("choice.unknown")
		}
		notices = append(notices, homeNotice{glyph: "↑", text: tpl("choice.update_available", map[string]interface{}{
			"latest":  m.LatestVersion,
			"current": cur,
		})})
	}
	return notices
}

// noticeLines wraps the notices to width cells, one string per line.
func (m Choice) noticeLines(width int) []string {
	notices := m.notices()
	lines := make([]string, 0, len(notices))
	for _, notice := range notices {
		lines = append(lines, notice.lines(width)...)
	}
	return lines
}

// lines wraps the notice to width cells, one string per line: the glyph, a
// space and the text, which continues on the next lines indented under
// itself. When that leaves the text fewer than homeNoticeMinText cells, the
// glyph and the text wrap together instead.
func (n homeNotice) lines(width int) []string {
	text := labelSpaces.Replace(n.text)
	indent := ansi.StringWidth(n.glyph) + 1
	if width-indent < homeNoticeMinText {
		return wrapLines(n.glyph+" "+text, width)
	}
	lines := wrapLines(text, width-indent)
	lines[0] = n.glyph + " " + lines[0]
	pad := strings.Repeat(" ", indent)
	for i := 1; i < len(lines); i++ {
		lines[i] = pad + lines[i]
	}
	return lines
}

// wrapLines wraps s to width cells, one string per line, none of them wider
// (a character wider than the whole width is cut).
func wrapLines(s string, width int) []string {
	lines := strings.Split(ansi.Wrap(s, width, ""), "\n")
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "")
	}
	return lines
}

// View draws the home screen from its layout, at exactly its size.
func (m Choice) View() tea.View {
	l := m.layout()
	hover := m.hovered(l)
	rows := make([]string, l.height)
	put := func(x, y int, lines ...string) {
		for i, line := range lines {
			if row := y + i; row >= 0 && row < len(rows) {
				rows[row] = strings.Repeat(" ", max(0, x)) + line
			}
		}
	}
	put(l.logoX, l.logoY, l.logo.render()...)
	if l.subtitle != "" {
		put(l.subtitleX, l.subtitleY, lipgloss.NewStyle().Foreground(ui.FgFaint).Render(l.subtitle))
	}
	put(l.noticeX, l.noticeY, l.renderNotices()...)
	put(l.cardX, l.cardY, m.renderCard(l, hover)...)
	if l.footerY >= 0 {
		footer, _ := renderHints(l.hints, l.width, hover.hint)
		put(l.footerX, l.footerY, footer)
	}
	return tea.NewView(strings.Join(fitLines(rows, l.width, l.height), "\n"))
}

// renderNotices draws the notice lines in the warning color, ending the
// last one with an ellipsis when some lines did not fit.
func (l homeLayout) renderNotices() []string {
	style := lipgloss.NewStyle().Foreground(ui.Warning)
	lines := make([]string, len(l.notices))
	for i, line := range l.notices {
		if l.noticesDropped && i == len(l.notices)-1 {
			line = ansi.Truncate(line, max(0, l.cardW-1), "") + "…"
		}
		lines[i] = style.Render(line)
	}
	return lines
}

// renderCard draws the menu card: the entry rows inside a titled panel, or
// without a border just the title (when it has a row) and the rows.
func (m Choice) renderCard(l homeLayout, hover homeHover) []string {
	rows := make([]string, 0, l.rows+1)
	if !l.bordered && l.titled {
		rows = append(rows, lipgloss.NewStyle().Bold(true).Foreground(ui.Fg).Render(fitLabel(l.title, l.cardW)))
	}
	for i := l.first; i < l.first+l.rows; i++ {
		rows = append(rows, m.entryRow(i, l.rowW, i == m.cursor, i == hover.entry))
	}
	if !l.bordered {
		return rows
	}
	panel := Panel{Title: l.title, Width: l.cardW, Height: l.cardH, PadX: homeCardPadX, Lines: rows}
	return strings.Split(panel.Render(), "\n")
}

// entryRow draws entry i as one row of exactly width cells: the selection
// marker, the icon, the label (bold when selected, cut with an ellipsis when
// the row is narrow) and, while there is room, the entry's digit at the
// right edge, painted for the row's state.
func (m Choice) entryRow(i, width int, selected, hovered bool) string {
	e := m.entries[i]
	digit := strconv.Itoa(i + 1)
	room := width - homeRowLead - ansi.StringWidth(e.icon) - homeIconGap
	withDigit := room >= homeMinLabel+homeDigitGap+len(digit)
	labelRoom := room
	if withDigit {
		labelRoom -= homeDigitGap + len(digit)
	}
	label := fitLabel(e.label(), labelRoom)
	row := selectionMarker(selected) + " " + e.icon + strings.Repeat(" ", homeIconGap) +
		lipgloss.NewStyle().Bold(selected).Render(label)
	if withDigit {
		digitStyle := lipgloss.NewStyle().Foreground(ui.FgFaint)
		if selected {
			digitStyle = digitStyle.Foreground(ui.FgMuted)
		}
		row += strings.Repeat(" ", room-ansi.StringWidth(label)-len(digit)) + digitStyle.Render(digit)
	}
	return paintRow(row, width, selected, hovered)
}

// homeLogo is a logo block: the home screen's and the loading screen's
// logo, or the banner a plugin set in its place. It holds plain text, which
// layout measures on every pointer move; render styles it only for drawing.
type homeLogo struct {
	lines []string // without the blank lines around the logo
	// width is the cells drawn: those of the widest line, or fewer when a
	// banner is cut to the screen (render cuts its lines).
	width int
	// banner marks a plugin banner, which keeps its own single color.
	banner bool
}

// The default logos never change, so they are split and measured once
// rather than on every layout.
var (
	homeScreenLogo    = plainLogo(choiceLogo)
	loadingScreenLogo = plainLogo(asciiLogo)
)

// plainLogo splits logo into the lines lipgloss renders it as (tabs spread
// to four columns, CRLF ends made plain), without the blank lines around
// it, and measures them.
func plainLogo(logo string) homeLogo {
	logo = strings.ReplaceAll(strings.ReplaceAll(logo, "\r\n", "\n"), "\t", "    ")
	lines := trimBlankLines(strings.Split(logo, "\n"))
	return homeLogo{lines: lines, width: linesWidth(lines)}
}

// logoFor returns the logo to draw: the banner a plugin set with
// matcha.ui.set_banner, else defaultLogo (homeScreenLogo or
// loadingScreenLogo).
func logoFor(defaultLogo homeLogo) homeLogo {
	if uiProvider == nil {
		return defaultLogo
	}
	if text := uiProvider.CustomBanner(); text != "" {
		return bannerLogo(text)
	}
	return defaultLogo
}

// measuredBanner is a plugin banner's text and its logo block.
type measuredBanner struct {
	text string
	logo homeLogo
}

// lastBanner is the plugin banner measured last. Plugins set a banner once,
// so remembering it spares the layout hover runs on every pointer move from
// measuring it again.
var lastBanner atomic.Pointer[measuredBanner]

// bannerLogo returns the logo block of a plugin banner's text.
func bannerLogo(text string) homeLogo {
	if last := lastBanner.Load(); last != nil && last.text == text {
		return last.logo
	}
	logo := plainLogo(text)
	logo.banner = true
	lastBanner.Store(&measuredBanner{text: text, logo: logo})
	return logo
}

// fit returns the logo as drawn on a screen width cells wide: a banner is cut
// to the width, the default logo is left out when wider (half a logo reads as
// a glitch).
func (l homeLogo) fit(width int) homeLogo {
	if l.width <= width {
		return l
	}
	if !l.banner {
		return homeLogo{}
	}
	l.width = max(0, width)
	return l
}

// render returns the logo's lines ready to draw, one per line of the block
// and cut to its width: a banner in the accent color, styled as renderLogo
// styles it, the default logo painted with the gradient.
func (l homeLogo) render() []string {
	if len(l.lines) == 0 {
		return nil
	}
	if !l.banner {
		return gradientLines(l.lines, l.width)
	}
	style := lipgloss.NewStyle().Foreground(theme.ActiveTheme.Accent)
	lines := strings.Split(style.Render(strings.Join(l.lines, "\n")), "\n")
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, l.width, "")
	}
	return lines
}

// logoGradient returns the color of each of width logo columns, blending
// from the theme's AccentDark at the left edge to its Accent at the right
// edge. A theme without one of them gets the other throughout; with neither
// it returns nil and the logo keeps the terminal's color.
func logoGradient(width int) []color.Color {
	from, to := theme.ActiveTheme.AccentDark, theme.ActiveTheme.Accent
	switch {
	case isNoColor(from) && isNoColor(to):
		return nil
	case isNoColor(from):
		from = to
	case isNoColor(to):
		to = from
	}
	return lipgloss.Blend1D(width, from, to)
}

// gradientLines paints every column of lines in its logoGradient color.
// Blanks stay unstyled, so only the drawn cells carry escape sequences.
func gradientLines(lines []string, width int) []string {
	colors := logoGradient(width)
	if len(colors) == 0 {
		return lines
	}
	sgr := make([]string, len(colors))
	for i, c := range colors {
		sgr[i] = ansi.Style{}.ForegroundColor(c).String()
	}
	reset := ansi.Style{}.ForegroundColor(nil).String()
	out := make([]string, len(lines))
	for i, line := range lines {
		var b strings.Builder
		col := 0
		for _, r := range line {
			if r != ' ' {
				b.WriteString(sgr[min(col, len(sgr)-1)])
			}
			b.WriteRune(r)
			col += max(1, ansi.StringWidth(string(r)))
		}
		b.WriteString(reset)
		out[i] = b.String()
	}
	return out
}

// trimBlankLines drops the blank lines (escape sequences aside) at both ends
// of lines.
func trimBlankLines(lines []string) []string {
	blank := func(s string) bool { return strings.TrimSpace(ansi.Strip(s)) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// linesWidth returns the cells of the widest of lines.
func linesWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		width = max(width, ansi.StringWidth(line))
	}
	return width
}
