package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestLoginProtocolControlCycles(t *testing.T) {
	m := NewLogin(true)

	// Starts focused on the protocol control with the default selection.
	if got := m.protocol(); got != "imap" {
		t.Fatalf("initial protocol = %q, want imap", got)
	}

	right := tea.KeyPressMsg{Code: tea.KeyRight}
	want := []string{"jmap", "pop3", "maildir", "imap"} // wraps around
	for _, w := range want {
		model, _ := m.Update(right)
		m = model.(*Login)
		if got := m.protocol(); got != w {
			t.Fatalf("after right, protocol = %q, want %q", got, w)
		}
	}

	// Left cycles backwards, wrapping from imap to maildir.
	model, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m = model.(*Login)
	if got := m.protocol(); got != "maildir" {
		t.Fatalf("after left, protocol = %q, want maildir", got)
	}
}

func TestLoginProtocolControlIgnoresTyping(t *testing.T) {
	m := NewLogin(true)
	// Focused on the protocol field; typed characters must not edit it.
	model, _ := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m = model.(*Login)
	if got := m.protocol(); got != "imap" {
		t.Fatalf("after typing, protocol = %q, want imap (unchanged)", got)
	}
}

func TestValidPort(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		fallback int
		want     int
	}{
		{"empty string returns fallback", "", 993, 993},
		{"valid port 993", "993", 143, 993},
		{"valid port 1 (minimum)", "1", 993, 1},
		{"valid port 65535 (maximum)", "65535", 993, 65535},
		{"valid port 587", "587", 25, 587},
		{"valid port 995", "995", 110, 995},
		{"port 0 is invalid, returns fallback", "0", 993, 993},
		{"negative port is invalid", "-1", 993, 993},
		{"port over 65535 is invalid", "70000", 993, 993},
		{"non-numeric returns fallback", "abc", 993, 993},
		{"port with spaces returns fallback", " 993 ", 993, 993},
		{"port 8080", "8080", 993, 8080},
		{"large negative number", "-99999", 993, 993},
		{"very large number", "9999999", 993, 993},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validPort(tt.input, tt.fallback)
			if got != tt.want {
				t.Errorf("validPort(%q, %d) = %d, want %d", tt.input, tt.fallback, got, tt.want)
			}
		})
	}
}

func TestValidPortDifferentFallbacks(t *testing.T) {
	if got := validPort("", 143); got != 143 {
		t.Errorf("empty with fallback 143 = %d, want 143", got)
	}
	if got := validPort("", 587); got != 587 {
		t.Errorf("empty with fallback 587 = %d, want 587", got)
	}
	if got := validPort("", 995); got != 995 {
		t.Errorf("empty with fallback 995 = %d, want 995", got)
	}
	if got := validPort("bad", 25); got != 25 {
		t.Errorf("invalid with fallback 25 = %d, want 25", got)
	}
}

func TestSubmitFormPortValidation(t *testing.T) {
	m := NewLogin(true)

	tests := []struct {
		name     string
		portVal  string
		want     int
		fallback int
	}{
		{"valid custom port 143", "143", 143, 993},
		{"invalid port 0 falls back", "0", 993, 993},
		{"invalid negative port falls back", "-1", 993, 993},
		{"invalid overflow port falls back", "70000", 993, 993},
		{"non-numeric port falls back", "abc", 993, 993},
		{"empty port uses default", "", 993, 993},
		{"boundary port 1", "1", 1, 993},
		{"boundary port 65535", "65535", 65535, 993},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m.inputs[inputIMAPPort].SetValue(tt.portVal)
			fn := m.submitForm()
			msg := fn().(Credentials)
			if msg.IMAPPort != tt.want {
				t.Errorf("IMAPPort for input %q = %d, want %d", tt.portVal, msg.IMAPPort, tt.want)
			}
		})
	}
}

// Regression: a terminal narrower than 6 columns gave the inputs a negative
// width and bubbles' textinput panicked rendering its placeholder.
func TestLoginTinyWindowNoPanic(t *testing.T) {
	for w := 0; w <= 7; w++ {
		m := NewLogin(false)
		m.Update(tea.WindowSizeMsg{Width: w, Height: 3})
		_ = m.View()
	}
}

// Regression: "oauth2" typed for Gmail kept hiding the password field (and
// was submitted) after switching the provider to a custom server.
func TestLoginStaleOAuthDoesNotHidePassword(t *testing.T) {
	m := NewLogin(true)
	m.inputs[inputProvider].SetValue("gmail")
	m.inputs[inputAuthMethod].SetValue("oauth2")
	m.updateFlags()
	if !m.useOAuth2 {
		t.Fatal("gmail + oauth2 should use OAuth2")
	}

	m.inputs[inputProvider].SetValue("custom")
	m.updateFlags()
	if m.useOAuth2 {
		t.Fatal("custom provider must not use OAuth2")
	}
	if !slices.Contains(m.visibleFields(), inputPassword) {
		t.Fatal("password field hidden for a custom provider")
	}
	if got := m.submitForm()().(Credentials).AuthMethod; got != "password" {
		t.Fatalf("AuthMethod = %q, want password", got)
	}
}

// The form scrolls to keep the focused field visible and never renders
// wider or taller than the window.
func TestLoginViewFitsWindow(t *testing.T) {
	for _, proto := range loginProtocols {
		for _, sz := range [][2]int{{80, 24}, {60, 20}, {40, 12}} {
			m := NewLogin(false)
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			m.inputs[inputProtocol].SetValue(proto)
			m.inputs[inputProvider].SetValue("custom")
			m.updateFlags()
			for _, f := range m.visibleFields() {
				m.focusIndex = f
				view := m.View().Content
				name := fmt.Sprintf("%s focus=%d @%dx%d", proto, f, sz[0], sz[1])
				assertViewFits(t, name, view, sz[0], sz[1])
				if f != inputProtocol && !strings.Contains(view, m.inputs[f].View()) {
					t.Errorf("%s: focused field scrolled out of view", name)
				}
			}
		}
	}
}

// OAuth progress (including the long authorization URL) wraps to the window
// and stays on screen while the flow runs.
func TestLoginOAuthStatusWraps(t *testing.T) {
	const url = "https://accounts.google.com/o/oauth2/auth?client_id=1234567890-abcdefghijklmnopqrstuvwxyz.apps.googleusercontent.com&redirect_uri=http%3A%2F%2Flocalhost%3A8080"
	m := NewLogin(false)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.inputs[inputProvider].SetValue("gmail")
	m.inputs[inputAuthMethod].SetValue("oauth2")
	m.updateFlags()
	m.AddOAuthStatus("If the browser doesn't open, visit this URL:")
	m.AddOAuthStatus("  " + url)
	view := m.View().Content
	assertViewFits(t, "oauth status", view, 60, 20)
	// The progress is drawn in a box inside the card: join the rows' text
	// without the borders around it.
	var flat strings.Builder
	for row := range strings.SplitSeq(ansi.Strip(view), "\n") {
		flat.WriteString(strings.Trim(row, " │┃"))
	}
	if !strings.Contains(flat.String(), url) {
		t.Fatalf("authorization URL not fully shown:\n%s", ansi.Strip(view))
	}
	if !strings.Contains(view, "\x1b]8;;"+url) {
		t.Fatal("authorization URL is not a hyperlink")
	}
}

// sizedLogin returns a login form drawn at w x h.
func sizedLogin(w, h int) *Login {
	m := NewLogin(true)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// The card is centred and the view is exactly the window, at any size.
func TestLoginFillsWindowCentred(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}, {40, 12}, {20, 5}} {
		m := sizedLogin(sz[0], sz[1])
		assertFillsScreen(t, fmt.Sprintf("login @%dx%d", sz[0], sz[1]), m.View().Content, sz[0], sz[1])
		l := m.layout()
		if want := max(0, (sz[0]-l.screen.cardW)/2); l.screen.cardX != want {
			t.Errorf("@%dx%d: card at column %d, want %d", sz[0], sz[1], l.screen.cardX, want)
		}
	}
}

// The tip under the form wraps with its rows hanging under its text rather
// than under the bulb that leads it, so the bulb stands alone in its
// column, down to narrow cards where its last row ends in an ellipsis.
func TestLoginTipHangsUnderItsText(t *testing.T) {
	lead := loginTipIcon + " "
	indent := ansi.StringWidth(lead)
	for _, w := range []int{80, 44, 36} {
		name := fmt.Sprintf("login tip @%dx24", w)
		m := NewLogin(false)
		m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
		m.focusField(inputFetchEmail)
		l := m.layout()
		if len(l.tip) != loginTipRows {
			t.Fatalf("%s: the tip took %d rows, want %d", name, len(l.tip), loginTipRows)
		}
		view := m.View().Content
		assertFillsScreen(t, name, view, w, 24)
		rows := strippedRows(view)
		y := l.innerY + l.visible + 1 // under the divider
		first := strings.TrimRight(ansi.Cut(rows[y], l.innerX, l.innerX+l.innerW), " ")
		second := strings.TrimRight(ansi.Cut(rows[y+1], l.innerX, l.innerX+l.innerW), " ")
		text, ok := strings.CutPrefix(first, lead)
		if !ok || strings.HasPrefix(text, " ") {
			t.Errorf("%s: first tip row %q should be the bulb, a space and the text", name, first)
		}
		if strings.TrimSpace(ansi.Cut(second, 0, indent)) != "" || strings.HasPrefix(ansi.Cut(second, indent, l.innerW), " ") {
			t.Errorf("%s: second tip row %q should start under the text after the bulb", name, second)
		}
		cut := strings.HasSuffix(second, "…")
		if whole := text + " " + strings.TrimSpace(second); w == 80 && whole != m.tipText() {
			t.Errorf("%s: tip drawn as %q, want %q", name, whole, m.tipText())
		} else if w < 80 && !cut {
			t.Errorf("%s: the tip cut after two rows should end in an ellipsis: %q", name, second)
		}
	}
}

func TestLoginClickFocusesField(t *testing.T) {
	m := sizedLogin(80, 24)
	l := m.layout()
	row := l.rowOf(inputName)
	if row < 0 {
		t.Fatal("display name row not drawn")
	}
	// A click on the label focuses the field as well as one on the input.
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.innerX + 2, Y: row})
	if m.focusIndex != inputName || !m.inputs[inputName].Focused() {
		t.Fatalf("focus = %d, want the display name (%d)", m.focusIndex, inputName)
	}
	if m.inputs[inputProtocol].Focused() {
		t.Fatal("the protocol field kept the focus")
	}
	l = m.layout()
	row = l.rowOf(inputPassword)
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.innerX + l.innerW - 1, Y: row})
	if m.focusIndex != inputPassword {
		t.Fatalf("focus = %d, want the password (%d)", m.focusIndex, inputPassword)
	}
}

func TestLoginSegmentClickSwitchesProtocol(t *testing.T) {
	m := sizedLogin(80, 24)
	m.focusField(inputName)
	l := m.layout()
	if len(l.segments) != len(loginProtocols) {
		t.Fatalf("%d segments, want one per protocol", len(l.segments))
	}
	pop3 := l.segments[slices.Index(loginProtocols, protocolPOP3)]
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: pop3.x0, Y: l.rowOf(inputProtocol)})
	if got := m.protocol(); got != protocolPOP3 {
		t.Fatalf("protocol = %q, want %q", got, protocolPOP3)
	}
	if m.focusIndex != inputProtocol {
		t.Fatalf("focus = %d, want the protocol field", m.focusIndex)
	}
	if !slices.Contains(m.visibleFields(), inputPOP3Server) {
		t.Fatal("the POP3 fields did not appear")
	}
}

// A click on a field of a form taller than the card focuses that field and
// moves nothing, so a second click at the same spot (a double click into a
// text field) lands on the same field; the same goes for a click on the
// protocol control. The next key makes the form follow the focus again.
func TestLoginClickMovesNothing(t *testing.T) {
	m := sizedLogin(80, 16)
	m.inputs[inputProtocol].SetValue(protocolPOP3)
	m.updateFlags()
	l := m.layout()
	if len(l.lines) <= l.visible || l.start != 0 {
		t.Fatalf("form of %d rows from row %d in %d rows; the test needs it to scroll", len(l.lines), l.start, l.visible)
	}
	// The lowest field drawn, which focusing would centre.
	y, field := -1, -1
	for i := l.visible - 1; i >= 0 && field < 0; i-- {
		if f := l.lines[l.start+i].field; f >= 0 && f != inputProtocol && f != m.focusIndex {
			y, field = l.innerY+i, f
		}
	}
	if field < 0 {
		t.Fatal("no field drawn to click")
	}
	for click := 1; click <= 2; click++ {
		m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.innerX + 2, Y: y})
		if m.focusIndex != field {
			t.Fatalf("click %d at row %d focused %d, want %d", click, y, m.focusIndex, field)
		}
		if now := m.layout(); now.start != l.start || now.rowOf(field) != y {
			t.Fatalf("click %d scrolled the form from row %d to %d", click, l.start, now.start)
		}
	}

	// Tab on until the window follows the focus away from the top, with the
	// protocol control still drawn, then click the selected protocol.
	for m.layout().start == 0 || m.layout().rowOf(inputProtocol) < 0 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		if m.focusIndex == field {
			t.Fatal("no focus scrolls the form while showing the protocol control")
		}
	}
	l = m.layout()
	protocolRow := l.rowOf(inputProtocol)
	pop3 := l.segments[slices.Index(loginProtocols, protocolPOP3)]
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: pop3.x0, Y: protocolRow})
	if m.focusIndex != inputProtocol {
		t.Fatalf("focus = %d, want the protocol control", m.focusIndex)
	}
	if now := m.layout(); now.start != l.start || now.rowOf(inputProtocol) != protocolRow {
		t.Fatalf("the protocol click scrolled the form from row %d to %d", l.start, now.start)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.layout().rowOf(m.focusIndex) < 0 {
		t.Fatal("the form should follow the focus again after a key")
	}
}

// Where the segments do not fit, the compact control's arrows step through
// the protocols.
func TestLoginCompactProtocolControl(t *testing.T) {
	m := sizedLogin(30, 20)
	l := m.layout()
	if len(l.segments) != 3 || l.segments[0].proto >= 0 {
		t.Fatalf("segments = %+v, want the compact control", l.segments)
	}
	y := l.rowOf(inputProtocol)
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.segments[2].x0, Y: y})
	if got := m.protocol(); got != loginProtocols[1] {
		t.Fatalf("after next, protocol = %q, want %q", got, loginProtocols[1])
	}
	l = m.layout() // the control around the JMAP name
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: l.segments[0].x0, Y: l.rowOf(inputProtocol)})
	if got := m.protocol(); got != loginProtocols[0] {
		t.Fatalf("after previous, protocol = %q, want %q", got, loginProtocols[0])
	}
}

// The compact control is cut where the card cuts its row: no part of it
// reaches past the row's end, where nothing of it is drawn, so a click or
// the pointer there does nothing.
func TestLoginCompactControlStaysInCard(t *testing.T) {
	for _, tc := range []struct {
		width int
		proto string
	}{{24, protocolMaildir}, {16, protocolIMAP}} {
		name := fmt.Sprintf("%s @%dx20", tc.proto, tc.width)
		m := sizedLogin(tc.width, 20)
		m.inputs[inputProtocol].SetValue(tc.proto)
		m.updateFlags()
		l := m.layout()
		end := l.innerX + l.innerW
		if len(l.segments) == 0 || l.segments[0].proto >= 0 {
			t.Fatalf("%s: segments = %+v, want the compact control", name, l.segments)
		}
		for _, s := range l.segments {
			if s.x1 > end {
				t.Errorf("%s: part %+v reaches past the row's end at %d", name, s, end)
			}
		}
		y := l.rowOf(inputProtocol)
		for x := end; x < tc.width; x++ {
			m.Hover(x, y)
			if m.PointerShape() != "" {
				t.Errorf("%s: a hand over the blank cell %d", name, x)
			}
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
			if got := m.protocol(); got != tc.proto {
				t.Fatalf("%s: a click on the blank cell %d switched the protocol to %q", name, x, got)
			}
		}
	}
}

// The card stays where it is while the form changes: tabbing through the
// fields (whose tips differ in length), typing a provider that adds fields
// and switching the protocol only grow or shrink it at its bottom, so no
// field moves under the pointer or the caret.
func TestLoginCardStaysPut(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}} {
		name := fmt.Sprintf("@%dx%d", sz[0], sz[1])
		m := NewLogin(false)
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		l := m.layout()
		if len(l.tip) == 0 {
			t.Fatalf("%s: the tip should fit", name)
		}
		top, protocolRow, cardH := l.screen.cardY, l.rowOf(inputProtocol), l.card.Height
		stays := func(what string) {
			t.Helper()
			l := m.layout()
			if l.screen.cardY != top || l.rowOf(inputProtocol) != protocolRow {
				t.Errorf("%s %s: card top %d, protocol row %d; want %d and %d",
					name, what, l.screen.cardY, l.rowOf(inputProtocol), top, protocolRow)
			}
		}

		for range m.visibleFields() {
			m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			stays(fmt.Sprintf("focus on %d", m.focusIndex))
			if h := m.layout().card.Height; h != cardH {
				t.Errorf("%s: focus on %d made the card %d rows, want %d", name, m.focusIndex, h, cardH)
			}
		}

		m.focusField(inputProvider)
		providerRow := m.layout().rowOf(inputProvider)
		for _, r := range "custom" {
			m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			if got := m.layout().rowOf(inputProvider); got != providerRow {
				t.Errorf("%s: typing %q moved the provider from row %d to %d", name, m.inputs[inputProvider].Value(), providerRow, got)
			}
		}
		if !m.showCustom {
			t.Fatalf("%s: the custom server fields did not appear", name)
		}
		stays("with a custom provider")

		m.focusField(inputProtocol)
		for range loginProtocols {
			m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			stays("on " + m.protocol())
			assertFillsScreen(t, name+" "+m.protocol(), m.View().Content, sz[0], sz[1])
		}
	}
}

// A form taller than the card scrolls with its scrollbar: a press on the
// track jumps there, dragging the thumb follows the pointer, and motion
// without the button (Hover) or a release ends the drag.
func TestLoginScrollbarDrag(t *testing.T) {
	m := sizedLogin(60, 14)
	m.inputs[inputProvider].SetValue("custom")
	m.updateFlags()
	l := m.layout()
	if len(l.lines) <= l.visible {
		t.Fatalf("form of %d rows fits %d rows; the test needs it to scroll", len(l.lines), l.visible)
	}
	top, height := l.card.ScrollTrack()
	x := l.screen.cardX + l.card.ScrollbarColumn()
	first, last := l.screen.cardY+top, l.screen.cardY+top+height-1

	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: last})
	pressed := m.layout().start
	if pressed <= l.start {
		t.Fatalf("press on the track's end: first row %d, want past %d", pressed, l.start)
	}
	if !m.scrollbar.Dragging() {
		t.Fatal("a press on the track should start a drag")
	}
	m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: x, Y: first})
	if got := m.layout().start; got >= pressed {
		t.Fatalf("drag to the track's top: first row %d, want before %d", got, pressed)
	}
	if !m.Hover(x, first) || m.scrollbar.Dragging() {
		t.Fatal("motion without the button should end the drag and redraw the thumb")
	}

	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: last})
	m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: x, Y: last})
	if m.scrollbar.Dragging() {
		t.Fatal("a release should end the drag")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.layout().rowOf(m.focusIndex) < 0 {
		t.Fatal("the form should follow the focus again after a key")
	}
}

// The footer's hints light up under the pointer and press their keys when
// clicked: tab moves on to the next field.
func TestLoginFooterHintClick(t *testing.T) {
	m := sizedLogin(80, 24)
	l := m.layout()
	i := slices.IndexFunc(l.screen.hints, func(h keyHint) bool { return h.Press == "tab" })
	if i < 0 || i >= len(l.screen.hits) {
		t.Fatalf("no tab hint drawn in %+v", l.screen.hints)
	}
	x, y := l.screen.footerX+l.screen.hits[i].X0, l.screen.footerY
	if !m.Hover(x, y) || m.PointerShape() != pointerShapeHand {
		t.Fatal("the pointer over the tab hint should light it and be a hand")
	}
	_, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	m.Update(hintKey(t, cmd))
	if m.focusIndex != inputProvider {
		t.Fatalf("focus = %d after the tab hint, want the provider (%d)", m.focusIndex, inputProvider)
	}
}

func TestLoginHover(t *testing.T) {
	m := sizedLogin(80, 24)
	l := m.layout()
	before := m.View().Content
	nameRow := l.rowOf(inputName)
	if !m.Hover(l.innerX+2, nameRow) {
		t.Fatal("hovering a field should light its label")
	}
	if m.Hover(l.innerX+3, nameRow) {
		t.Fatal("moving along the same field should not redraw")
	}
	if m.PointerShape() != pointerShapeHand {
		t.Fatal("pointer over a field should be a hand")
	}
	hovered := m.View().Content
	if hovered == before {
		t.Fatal("hover did not change the drawing")
	}
	if ansi.Strip(hovered) != ansi.Strip(before) {
		t.Fatal("hover changed the text or the layout")
	}
	// The focused field looks the same hovered or not.
	if !m.Hover(l.innerX+2, l.rowOf(inputProtocol)) {
		t.Fatal("leaving the display name should redraw")
	}
	jmap := l.segments[slices.Index(loginProtocols, protocolJMAP)]
	if !m.Hover(jmap.x0, l.rowOf(inputProtocol)) {
		t.Fatal("hovering a protocol segment should light it")
	}
	if !m.Hover(-1, -1) {
		t.Fatal("the pointer leaving should redraw")
	}
	if m.PointerShape() != "" {
		t.Fatal("pointer shape should reset once the pointer left")
	}
	if m.View().Content != before {
		t.Fatal("the view should look as before once the pointer left")
	}
}

// A form taller than the window scrolls with the wheel and follows the
// focus again on the next key.
func TestLoginWheelScrolls(t *testing.T) {
	m := sizedLogin(60, 14)
	m.inputs[inputProvider].SetValue("custom")
	m.updateFlags()
	l := m.layout()
	if len(l.lines) <= l.visible {
		t.Fatalf("form of %d rows fits %d rows; the test needs it to scroll", len(l.lines), l.visible)
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: l.innerX, Y: l.innerY})
	if got := m.layout().start; got <= l.start {
		t.Fatalf("wheel down: first row %d, want past %d", got, l.start)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.layout().rowOf(m.focusIndex) < 0 {
		t.Fatal("the focused field should be drawn again after a key")
	}
}

// The password's hint says what ctrl+v does now: show the password while it
// is hidden and hide it while it is shown. Clicking the hint toggles it.
func TestLoginPasswordHintFollowsVisibility(t *testing.T) {
	m := sizedLogin(120, 36)
	m.focusField(inputPassword)
	desc := func() string {
		s := m.layout().screen
		i := hintIndex(s, "ctrl+v")
		if i < 0 {
			t.Fatalf("no ctrl+v hint drawn in %+v", s.hints)
		}
		return s.hints[i].Desc
	}
	if got, want := desc(), overriddenT("login.show_password"); got != want {
		t.Fatalf("hidden password: hint %q, want %q", got, want)
	}
	cmd := clickHint(t, m.layout().screen, "ctrl+v", m.Update)
	m.Update(hintKey(t, cmd))
	if m.inputs[inputPassword].EchoMode != textinput.EchoNormal {
		t.Fatal("clicking the hint should show the password")
	}
	if got, want := desc(), overriddenT("login.hide_password"); got != want {
		t.Fatalf("shown password: hint %q, want %q", got, want)
	}
	m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if got, want := desc(), overriddenT("login.show_password"); m.inputs[inputPassword].EchoMode != textinput.EchoPassword || got != want {
		t.Fatalf("hidden again: hint %q, want %q", got, want)
	}
}

// The footer always says how to save: enter does on the form's last field
// (elsewhere it moves on, as tab does, and the hint names the last field),
// and a click on a hint presses the key it shows.
func TestLoginHintsMatchTheirKeys(t *testing.T) {
	m := sizedLogin(120, 36)
	m.inputs[inputProvider].SetValue("custom")
	m.inputs[inputEmail].SetValue("me@example.com")
	m.inputs[inputIMAPServer].SetValue("imap.example.com")
	m.updateFlags()
	visible := m.visibleFields()
	for i, f := range visible {
		m.focusField(f)
		name := fmt.Sprintf("focus on %d", f)
		s := m.layout().screen
		assertHintsPressTheirKeys(t, name, s, m.Update)
		last := i == len(visible)-1
		if savesOnEnter(s) != last {
			t.Errorf("%s: footer says enter saves: %v, want %v", name, savesOnEnter(s), last)
		}
		if i := hintIndex(s, keyEnter); !last && (i < 0 || s.hints[i].Desc != overriddenT("login.save_on_last_field")) {
			t.Errorf("%s: the footer does not say how to save: %+v", name, s.hints)
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if !last {
			if m.focusIndex != visible[i+1] {
				t.Errorf("%s: enter moved the focus to %d, want %d", name, m.focusIndex, visible[i+1])
			}
			continue
		}
		if cmd == nil {
			t.Fatalf("%s: enter on the last field did nothing", name)
		}
		if _, ok := cmd().(Credentials); !ok {
			t.Fatalf("%s: enter on the last field sent %v, want the account saved", name, cmd())
		}
	}
}

// The footer keeps its column while its hints change with the focused
// field, the protocol and the password's visibility: it starts where its
// widest hints are centred, and the hints that always show never move.
func TestLoginFooterStaysPut(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}, {50, 16}} {
		w, h := sz[0], sz[1]
		name := fmt.Sprintf("@%dx%d", w, h)
		m := sizedLogin(w, h)
		first := func() int {
			s := m.layout().screen
			return s.footerX + s.hits[0].X0
		}
		want := first()
		stays := func(what string) {
			t.Helper()
			if got := first(); got != want {
				t.Errorf("%s %s: footer starts at %d, want %d", name, what, got, want)
			}
		}
		for _, f := range m.visibleFields() {
			m.focusField(f)
			stays(fmt.Sprintf("focus on %d", f))
		}
		m.inputs[inputProvider].SetValue("custom") // fields follow the password
		m.updateFlags()
		m.focusField(inputPassword)
		m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
		stays("with the password shown")
		// Shown before the last field, the password has the widest hints:
		// they are centred.
		s := m.layout().screen
		if _, natural := layoutHints(s.hints, 0); natural == m.footer().width && natural <= w {
			if left, right := s.footerX, w-s.footerX-natural; left-right < -1 || left-right > 1 {
				t.Errorf("%s: the widest footer has %d cells left of it and %d right", name, left, right)
			}
		}
		m.focusField(inputProtocol)
		for range loginProtocols {
			m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			stays("on " + m.protocol())
		}
	}
}

// The SMTP username and password sit with the SMTP server where one is set,
// the password masked, and are submitted with the form; editing an account
// fills in its SMTP username.
func TestLoginSMTPCredentials(t *testing.T) {
	m := NewLogin(true)
	m.inputs[inputProvider].SetValue("gmail")
	m.updateFlags()
	if slices.Contains(m.visibleFields(), inputSMTPUsername) || slices.Contains(m.visibleFields(), inputSMTPPassword) {
		t.Fatal("SMTP credentials shown for a provider without custom servers")
	}

	m.SetEditMode("acc", protocolIMAP, "custom", "Me", "me@example.com", "", "", "imap.example.com", 993, "smtp.example.com", 587, false, "", "", 0, false, "")
	m.SetSMTPUsername("jdoe")
	m.updateFlags()
	for _, f := range []int{inputSMTPUsername, inputSMTPPassword} {
		if !slices.Contains(m.visibleFields(), f) {
			t.Fatalf("field %d hidden for a custom provider", f)
		}
	}
	if m.inputs[inputSMTPPassword].EchoMode != textinput.EchoPassword {
		t.Fatal("SMTP password is not masked")
	}
	m.inputs[inputSMTPPassword].SetValue("secret")
	msg := m.submitForm()().(Credentials)
	if msg.SMTPUsername != "jdoe" || msg.SMTPPassword != "secret" {
		t.Fatalf("submitted SMTP username %q, password %q", msg.SMTPUsername, msg.SMTPPassword)
	}

	m.inputs[inputProtocol].SetValue(protocolPOP3)
	m.updateFlags()
	if !slices.Contains(m.visibleFields(), inputSMTPUsername) {
		t.Fatal("SMTP username hidden for POP3")
	}
}

// The Maildir form had no SMTP fields, so its accounts could never send.
// The fields are drawn, filled in when editing, and submitted.
func TestLoginMaildirSMTP(t *testing.T) {
	m := sizedLogin(120, 50)
	m.SetEditMode("acc", protocolMaildir, "", "Me", "me@example.com", "", "", "", 0, "smtp.example.com", 465, true, "", "", 0, false, "/mail")
	m.SetSMTPUsername("jdoe")
	m.updateFlags()
	l := m.layout()
	for _, f := range []int{inputSMTPServer, inputSMTPPort, inputSMTPUsername, inputSMTPPassword, inputInsecure} {
		if !slices.Contains(m.visibleFields(), f) || l.rowOf(f) < 0 {
			t.Errorf("field %d hidden for Maildir", f)
		}
	}
	m.inputs[inputSMTPPassword].SetValue("secret")
	msg := m.submitForm()().(Credentials)
	if msg.SMTPServer != "smtp.example.com" || msg.SMTPPort != 465 || msg.SMTPUsername != "jdoe" || msg.SMTPPassword != "secret" || !msg.Insecure {
		t.Fatalf("submitted %+v", msg)
	}
}

// Enter used to save an account that could never work, without an address or a
// server. The form now goes to the field that is missing and says so.
func TestLoginAsksForMissingFields(t *testing.T) {
	fill := map[int]string{
		inputProvider: "custom", inputEmail: "me@example.com", inputIMAPServer: "imap.example.com",
		inputJMAPEndpoint: "https://example.com/jmap", inputPOP3Server: "pop.example.com", inputMaildirPath: "/mail",
	}
	for protocol, required := range map[string][]int{
		protocolIMAP:    {inputProvider, inputEmail, inputIMAPServer},
		protocolJMAP:    {inputEmail, inputJMAPEndpoint},
		protocolPOP3:    {inputEmail, inputPOP3Server},
		protocolMaildir: {inputMaildirPath},
	} {
		t.Run(protocol, func(t *testing.T) {
			m := sizedLogin(120, 36)
			m.inputs[inputProtocol].SetValue(protocol)
			m.inputs[inputProvider].SetValue("gmial") // no provider Matcha knows
			for _, field := range append(slices.Clone(required), -1) {
				m.updateFlags()
				visible := m.visibleFields()
				m.focusField(visible[len(visible)-1])
				_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if field == -1 {
					if _, ok := cmd().(Credentials); !ok {
						t.Fatal("the complete form was not saved")
					}
					return
				}
				told := false
				if msgs, ok := cmd().(tea.BatchMsg); ok {
					for _, c := range msgs {
						_, notice := c().(NotifyMsg)
						told = told || notice
					}
				}
				if m.focusIndex != field || !told {
					t.Fatalf("with field %d missing, the focus is on %d and the user was told: %v", field, m.focusIndex, told)
				}
				m.inputs[field].SetValue(fill[field])
			}
		})
	}
}

// editedLogin returns the form of a stored account as the root opens it,
// with the display name focused.
func editedLogin(w, h int) *Login {
	m := sizedLogin(w, h)
	m.SetEditMode("acc", "", "custom", "Me", "me@example.com", "", "", "imap.example.com", 993, "smtp.example.com", 587, false, "", "", 0, false, "")
	m.SetAuthMethod("password")
	m.SetSMTPUsername("jdoe")
	m.SetStoredPasswords(true, false)
	m.focusField(inputName)
	return m
}

// leavesLogin reports whether cmd leaves the form.
func leavesLogin(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(GoToChoiceMenuMsg)
	return ok
}

var (
	escPress       = tea.KeyPressMsg{Code: tea.KeyEscape}
	xPress         = tea.KeyPressMsg{Code: 'x', Text: "x"}
	backspacePress = tea.KeyPressMsg{Code: tea.KeyBackspace}
)

// esc used to throw away everything typed. It asks now, but only when the
// form differs from how it was opened.
func TestLoginAsksBeforeDiscarding(t *testing.T) {
	for name, open := range map[string]func() *Login{
		"add": func() *Login {
			m := sizedLogin(80, 24)
			m.focusField(inputName)
			return m
		},
		"edit": func() *Login { return editedLogin(80, 24) },
	} {
		t.Run(name, func(t *testing.T) {
			m := open()
			if _, cmd := m.Update(escPress); !leavesLogin(cmd) {
				t.Fatal("esc on the untouched form should leave")
			}
			m.Update(xPress)
			m.Update(backspacePress)
			if _, cmd := m.Update(escPress); !leavesLogin(cmd) {
				t.Fatal("esc after undoing the change should leave")
			}

			m.Update(xPress)
			want := m.values()
			for _, no := range []tea.KeyPressMsg{{Code: 'n', Text: "n"}, escPress} {
				if _, cmd := m.Update(escPress); leavesLogin(cmd) || !m.confirmingDiscard {
					t.Fatal("esc after a change should ask")
				}
				// Nothing reaches the form while the question is open.
				l := m.layout()
				for _, msg := range []tea.Msg{
					xPress, backspacePress, tea.KeyPressMsg{Code: tea.KeyTab}, tea.PasteMsg{Content: "pasted"},
					tea.MouseClickMsg{Button: tea.MouseLeft, X: l.innerX + 2, Y: l.rowOf(inputProtocol)},
					tea.MouseClickMsg{Button: tea.MouseLeft, X: l.screen.footerX, Y: l.screen.footerY},
				} {
					if _, cmd := m.Update(msg); cmd != nil || !m.confirmingDiscard {
						t.Fatalf("%#v reached past the question", msg)
					}
				}
				m.Update(no)
				if m.confirmingDiscard || m.focusIndex != inputName || !slices.Equal(m.values(), want) {
					t.Fatalf("%s should go back to the form as it was", no)
				}
			}

			m.Update(escPress)
			if _, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"}); !leavesLogin(cmd) {
				t.Fatal("y should leave")
			}

			m.MarkSaved()
			if _, cmd := m.Update(escPress); !leavesLogin(cmd) {
				t.Fatal("esc on the saved form should leave")
			}
		})
	}
}

// The question fits the screen, its buttons light up and answer it, and the
// form behind it does not react to the pointer.
func TestLoginDiscardButtons(t *testing.T) {
	for _, sz := range [][2]int{{120, 50}, {80, 24}, {40, 12}} {
		name := fmt.Sprintf("@%dx%d", sz[0], sz[1])
		m := editedLogin(sz[0], sz[1])
		m.Update(xPress)
		m.Update(hintKey(t, clickHint(t, m.layout().screen, "esc", m.Update)))
		view := m.View().Content
		assertFillsScreen(t, name, view, sz[0], sz[1])
		cellOf(t, view, i18nT("login.discard_confirm"))
		yesX, noX, y := confirmButtonCells(t, view)

		if l := m.layout(); m.Hover(l.screen.footerX, l.screen.footerY) || m.PointerShape() != "" {
			t.Errorf("%s: a footer hint behind the question lights up", name)
		}
		if !m.Hover(noX, y) || m.PointerShape() != pointerShapeHand || m.View().Content == view {
			t.Errorf("%s: No does not light up", name)
		}
		if m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: noX, Y: y}); m.confirmingDiscard {
			t.Fatalf("%s: clicking No should close the question", name)
		}
		m.Update(escPress)
		if _, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: yesX, Y: y}); !leavesLogin(cmd) {
			t.Fatalf("%s: clicking Yes should leave", name)
		}
	}
}

// Editing an account, the empty password fields say whether one is stored,
// also after updateFlags ran for another protocol.
func TestLoginSaysWhetherPasswordIsStored(t *testing.T) {
	saved, notSet := overriddenT("login.password_saved"), overriddenT("login.password_not_set")
	m := editedLogin(120, 50)
	for _, protocol := range []string{protocolIMAP, protocolJMAP, protocolPOP3} {
		m.inputs[inputProtocol].SetValue(protocol)
		m.updateFlags()
		if got := m.inputs[inputPassword].Placeholder; got != saved {
			t.Errorf("%s: password placeholder %q, want %q", protocol, got, saved)
		}
	}
	if got := m.inputs[inputSMTPPassword].Placeholder; got != notSet {
		t.Errorf("SMTP password placeholder %q, want %q", got, notSet)
	}
	if m.submitForm()().(Credentials).Password != "" {
		t.Error("the placeholder was submitted as the password")
	}
	m.SetStoredPasswords(false, true)
	if p, s := m.inputs[inputPassword].Placeholder, m.inputs[inputSMTPPassword].Placeholder; p != notSet || s != saved {
		t.Errorf("placeholders %q and %q, want %q and %q", p, s, notSet, saved)
	}
}

// Every locale translates the texts about saving and discarding.
func TestLoginSaveTextsAreTranslated(t *testing.T) {
	paths, err := filepath.Glob("../i18n/locales/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no locales found: %v", err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var l struct {
			Messages struct {
				Login map[string]any `json:"login"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, key := range []string{"save_on_last_field", "discard_confirm", "password_saved", "password_not_set"} {
			text, _ := l.Messages.Login[key].(string)
			if text == "" || (filepath.Base(path) != "en.json" && text == i18nT("login."+key)) {
				t.Errorf("%s: login.%s is not translated: %q", path, key, text)
			}
		}
	}
}
