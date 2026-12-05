package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// A second enter while the password is being verified must not start
// another verification.
func TestPasswordPromptIgnoresInputWhileVerifying(t *testing.T) {
	p := NewPasswordPrompt()
	for _, r := range "pw" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if _, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
		t.Fatal("expected the first enter to start verification")
	}
	if _, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("second enter started another verification")
	}
}

// sizedPrompt returns a password prompt drawn at w x h.
func sizedPrompt(w, h int) *PasswordPrompt {
	p := NewPasswordPrompt()
	p.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return p
}

// The prompt fills the window exactly at every size, its card centred on the
// screen and its block (logo, card, error row) centred above the footer.
func TestPasswordPromptCentredExactSize(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}, {44, 12}, {30, 6}, {20, 3}, {6, 2}} {
		w, h := sz[0], sz[1]
		p := sizedPrompt(w, h)
		p.err = "Incorrect password"
		name := fmt.Sprintf("prompt @%dx%d", w, h)
		assertFillsScreen(t, name, p.View().Content, w, h)

		l := p.layout()
		if want := max(0, (w-l.screen.cardW)/2); l.screen.cardX != want {
			t.Errorf("%s: card at column %d, want %d", name, l.screen.cardX, want)
		}
		top := l.screen.cardY
		if len(l.logo.lines) > 0 {
			top = l.logoY
		}
		bottom := l.screen.cardY + l.screen.cardH
		if l.underY >= 0 {
			bottom = l.underY + 1
		}
		rows := formCardRows(h)
		if gap := (rows - bottom) - top; gap < 0 || gap > 1 {
			t.Errorf("%s: %d rows above the block and %d under it", name, top, rows-bottom)
		}
	}
}

// The logo, the error in its row and the footer are drawn on a roomy screen.
func TestPasswordPromptDrawsLogoErrorAndFooter(t *testing.T) {
	p := sizedPrompt(80, 24)
	p.err = "Incorrect password"
	l := p.layout()
	if len(l.logo.lines) == 0 {
		t.Fatal("the logo should fit 80x24")
	}
	rows := strippedRows(p.View().Content)
	if !strings.Contains(rows[l.underY], "✗ Incorrect password") {
		t.Fatalf("error row %d = %q", l.underY, rows[l.underY])
	}
	if !strings.Contains(rows[23], "unlock") {
		t.Fatalf("footer = %q, want the key hints", rows[23])
	}
	if !strings.Contains(rows[l.screen.cardY], overriddenT("password_prompt.title")) {
		t.Fatalf("card top = %q, want the title", rows[l.screen.cardY])
	}
}

// A wrong or empty password is told however short the screen: from two rows
// on, the card gives up its border before the error's row.
func TestPasswordPromptErrorOnShortScreens(t *testing.T) {
	for h := 2; h <= 8; h++ {
		name := fmt.Sprintf("prompt @40x%d", h)
		p := sizedPrompt(40, h)
		p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		empty := "✗ " + overriddenT("password_prompt.error_empty")
		if view := ansi.Strip(p.View().Content); !strings.Contains(view, empty) {
			t.Errorf("%s: empty password not told:\n%s", name, view)
		}

		p.input.SetValue("pw")
		p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		p.Update(PasswordVerifiedMsg{Err: errors.New("Incorrect password")})
		view := p.View().Content
		assertFillsScreen(t, name, view, 40, h)
		if !strings.Contains(ansi.Strip(view), "✗ Incorrect password") {
			t.Errorf("%s: wrong password not told:\n%s", name, ansi.Strip(view))
		}
	}
}

// While the password is checked the card shows the spinner and says so.
func TestPasswordPromptShowsVerifying(t *testing.T) {
	p := sizedPrompt(80, 24)
	p.input.SetValue("pw")
	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := ansi.Strip(p.View().Content); !strings.Contains(view, overriddenT("password_prompt.verifying")) {
		t.Fatalf("verifying not shown:\n%s", view)
	}
}

// The footer hints are clickable and light up under the pointer.
func TestPasswordPromptFooterHints(t *testing.T) {
	p := sizedPrompt(80, 24)
	l := p.layout()
	x := l.screen.footerX + l.screen.hits[0].X0
	y := l.screen.footerY
	if !p.Hover(x, y) {
		t.Fatal("hovering a hint should light it")
	}
	if p.Hover(x, y) {
		t.Fatal("hovering the same hint again should not redraw")
	}
	if p.PointerShape() != pointerShapeHand {
		t.Fatal("pointer over a hint should be a hand")
	}
	_, cmd := p.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	if cmd == nil {
		t.Fatal("clicking the enter hint should press enter")
	}
	if key, ok := cmd().(tea.KeyPressMsg); !ok || key.String() != keyEnter {
		t.Fatalf("click pressed %v, want enter", cmd())
	}
	if !p.Hover(-1, -1) {
		t.Fatal("the pointer leaving should redraw")
	}
}
