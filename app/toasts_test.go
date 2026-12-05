package app

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/internal/emailstore"
	"github.com/floatpane/matcha/internal/palette"
	"github.com/floatpane/matcha/theme"
	"github.com/floatpane/matcha/tui"
	"github.com/floatpane/matcha/view"
)

// toastFrame renders m and returns the rows of the screen, styling
// stripped.
func toastFrame(m *Model) []string {
	return strings.Split(ansi.Strip(m.View().Content), "\n")
}

// cellsAt returns the n cells of row y of frame from column x, or "" when
// they are not all drawn. The frames of these tests hold only characters
// one cell wide.
func cellsAt(frame []string, x, y, n int) string {
	if y < 0 || y >= len(frame) {
		return ""
	}
	cells := []rune(frame[y])
	if x < 0 || x+n > len(cells) {
		return ""
	}
	return string(cells[x : x+n])
}

// assertBoxAt fails unless frame draws a closed box exactly over rect
// (row, column, rows, columns).
func assertBoxAt(t *testing.T, frame []string, rect [4]int) {
	t.Helper()
	row, col, rows, cols := rect[0], rect[1], rect[2], rect[3]
	if got, want := cellsAt(frame, col, row, cols), "╭"+strings.Repeat("─", cols-2)+"╮"; got != want {
		t.Errorf("rect %v: top row drawn as %q, want %q", rect, got, want)
	}
	if got, want := cellsAt(frame, col, row+rows-1, cols), "╰"+strings.Repeat("─", cols-2)+"╯"; got != want {
		t.Errorf("rect %v: bottom row drawn as %q, want %q", rect, got, want)
	}
	for y := row + 1; y < row+rows-1; y++ {
		if cellsAt(frame, col, y, 1) != "│" || cellsAt(frame, col+cols-1, y, 1) != "│" {
			t.Errorf("rect %v: row %d is not between the box's sides: %q", rect, y, frame[y])
		}
	}
}

// newToastModel is a configured model with a folder list (which delete,
// archive and move need) showing a hoverView, at 100x30.
func newToastModel(t *testing.T) (*Model, *hoverView) {
	t.Helper()
	m := newConfiguredModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.folderInbox = tui.NewFolderInbox([]string{emailstore.FolderInbox}, m.config.Accounts)
	m.updateSubordinates()
	v := newHoverView()
	m.current = v
	return m, v
}

// showEveryToast shows the four toasts at once: an error, the send notice
// of an email in its undo window, the notice of a delete in its grace
// period and a plugin's warning.
func showEveryToast(m *Model) {
	m.showErrorCmd("Could not refresh INBOX for 1 account(s); showing cached mail")
	m.sendNotice = "Message sent (u to undo)"
	m.pendingJobID = "job-1"
	m.actionManager.StartActionGracePeriod(&emailstore.PendingAction{JobID: "a", FolderName: "INBOX", AccountID: "acct"}, "Email deleted (u to undo)")
	m.Update(tui.PluginNotifyMsg{Kind: "warning", Title: "Storage Alert", Message: "Disk almost full", Duration: 5, Closable: true})
}

// viewGotClick reports whether the hoverView received a mouse click.
func viewGotClick(v *hoverView) bool {
	return slices.Contains(v.log, "tea.MouseClickMsg")
}

func TestToastsStackTopDownWithoutOverlapping(t *testing.T) {
	m, _ := newHoverModel(t)
	m.showErrorCmd("Could not refresh INBOX for 1 account(s); showing cached mail")
	m.sendNotice = "Sending email..."
	frame := toastFrame(m)
	rects := m.notificationRects()
	if len(rects) != 2 {
		t.Fatalf("%d toasts laid out for an error and a send notice, want 2", len(rects))
	}
	first, second := rects[0], rects[1]
	if first[0] != toastMarginTop || first[1]+first[3] != m.width-toastMarginX {
		t.Errorf("the first toast %v is not in the top-right corner, %d rows from the top and %d cells from the right edge", first, toastMarginTop, toastMarginX)
	}
	if second[0] != first[0]+first[2] || second[1] != first[1] || second[3] != first[3] {
		t.Errorf("the send notice %v is not stacked right under the error %v", second, first)
	}
	for _, r := range rects {
		assertBoxAt(t, frame, r)
	}
	if x, y := cellOf(t, strings.Join(frame, "\n"), "Sending email..."); y <= first[0]+first[2] || x < second[1] {
		t.Errorf("the send notice's text is drawn at (%d, %d), outside its box %v", x, y, second)
	}
}

// TestToastsKeepARowFromTheTopWhenTheyFit: the first toast starts
// toastMarginTop rows down, so over a panel that fills the screen a blank
// row of the panel shows between the two top borders; on a screen too
// short for the toasts to fit whole under that gap they start a row higher
// instead of being cut shorter for it.
func TestToastsKeepARowFromTheTopWhenTheyFit(t *testing.T) {
	m, _ := newToastModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.showErrorCmd("Could not refresh INBOX")
	rects := m.notificationRects()
	if len(rects) != 1 || rects[0][0] != toastMarginTop {
		t.Fatalf("toasts at %v on a 100x30 screen, want one starting at row %d", rects, toastMarginTop)
	}

	long := strings.Repeat("the server said something rather long ", 8)
	m, _ = newToastModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 11})
	m.showErrorCmd(long)
	m.sendNotice = "Message sent (u to undo)"
	m.pendingJobID = "job-1"
	rects = m.notificationRects()
	if len(rects) == 0 || rects[0][0] != toastMarginTop-1 {
		t.Fatalf("toasts at %v on a 100x11 screen, want the first one at row %d", rects, toastMarginTop-1)
	}
}

// TestNotificationRectsAreTheDrawnToasts checks that the areas kept free of
// images are exactly the boxes drawn, on wide, narrow and tiny screens.
func TestNotificationRectsAreTheDrawnToasts(t *testing.T) {
	for _, size := range [][2]int{{120, 36}, {80, 24}, {40, 20}, {40, 16}, {30, 20}, {14, 12}} {
		m, _ := newToastModel(t)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		showEveryToast(m)
		frame := toastFrame(m)
		rects := m.notificationRects()
		if len(rects) == 0 {
			t.Fatalf("%v: no toast laid out", size)
		}
		corners := 0
		for _, row := range frame {
			corners += strings.Count(row, "╭")
		}
		if corners != len(rects) {
			t.Errorf("%v: %d boxes drawn, %d rects", size, corners, len(rects))
		}
		for i, r := range rects {
			assertBoxAt(t, frame, r)
			if r[1] < 0 || r[1]+r[3] > size[0] || r[0]+r[2] > m.contentHeight()-toastMarginBottom {
				t.Errorf("%v: toast %v does not fit inside the margins", size, r)
			}
			if i > 0 && r[0] != rects[i-1][0]+rects[i-1][2] {
				t.Errorf("%v: toast %v is not right under %v", size, r, rects[i-1])
			}
		}
	}
}

// TestToastsAreCutToFitAShortScreen checks that toasts too tall for the
// screen are cut short rather than left out: on a short terminal a long
// error is still drawn, with the send notice under it, and with the log
// panel up a long error leaves room for the notice the undo key undoes.
func TestToastsAreCutToFitAShortScreen(t *testing.T) {
	long := strings.Repeat("the server said something rather long ", 8)

	m, _ := newToastModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 11})
	m.showErrorCmd(long)
	m.sendNotice = "Message sent (u to undo)"
	m.pendingJobID = "job-1"
	frame := toastFrame(m)
	rects := m.notificationRects()
	if len(rects) != 2 {
		t.Fatalf("%d toasts laid out on a 100x11 screen, want the error and the send notice:\n%s", len(rects), strings.Join(frame, "\n"))
	}
	for _, r := range rects {
		assertBoxAt(t, frame, r)
		if r[0]+r[2] > m.contentHeight()-toastMarginBottom {
			t.Errorf("toast %v reaches into the bottom margin", r)
		}
	}
	text := strings.Join(frame, "\n")
	if !strings.Contains(text, "the server said") || !strings.Contains(text, "…") || !strings.Contains(text, "u: undo") {
		t.Fatalf("the error should be cut short with an ellipsis above the send notice and its undo:\n%s", text)
	}

	m, _ = newToastModel(t)
	m.showLogPanel = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	showEveryToast(m)
	m.showErrorCmd(long)
	if text := strings.Join(toastFrame(m), "\n"); !strings.Contains(text, "Email deleted") || !strings.Contains(text, "u: undo") {
		t.Fatalf("a long error pushed the delete notice and its undo off an 80x24 screen with the log panel:\n%s", text)
	}

	for _, height := range []int{1, 2, 4} {
		m.Update(tea.WindowSizeMsg{Width: 100, Height: height})
		if rects := m.notificationRects(); len(rects) != 0 {
			t.Errorf("at 100x%d toasts %v are laid out with no room for them", height, rects)
		}
	}
}

// TestImagesUnderAToastAreHidden checks that the image clipping follows the
// toasts as drawn: an image under one is hidden until the toast goes.
func TestImagesUnderAToastAreHidden(t *testing.T) {
	m := newTestModel(t)
	m.showErrorCmd("boom")
	rect := m.notificationRects()[0]
	under := tui.ScreenImage{ID: 1, Placement: 1, Protocol: view.ImageProtocolKitty, Row: rect[0] + 1, Col: rect[1] + rect[3] - 2, Rows: 1, Cols: 1}
	beside := tui.ScreenImage{ID: 2, Placement: 1, Protocol: view.ImageProtocolKitty, Row: rect[0] + 1, Col: rect[1] - 3, Rows: 1, Cols: 2}
	m.current = &imageView{images: []tui.ScreenImage{under, beside}}
	if got := m.visibleImages(); len(got) != 1 || got[0].ID != beside.ID {
		t.Fatalf("visible images with the toast up: %+v, want only the one beside it", got)
	}
	m.Update(clearErrorNotifMsg{gen: m.errorNotifGen})
	if got := m.visibleImages(); len(got) != 2 {
		t.Fatalf("visible images once the toast went: %+v, want both", got)
	}
}

func TestClickOnAToastCloseHintDismissesIt(t *testing.T) {
	m, v := newHoverModel(t)
	m.showErrorCmd("boom")
	m.Update(tui.PluginNotifyMsg{Kind: "warning", Title: "Storage Alert", Message: "Disk almost full", Duration: 5, Closable: true})

	x, y := cellOf(t, m.View().Content, "x: close") // the error's, at the top
	m.Update(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
	if m.showErrorNotif || !m.showPluginNotif {
		t.Fatalf("clicking the error's close hint: error shown %v, plugin shown %v; want only the error gone", m.showErrorNotif, m.showPluginNotif)
	}
	x, y = cellOf(t, m.View().Content, "x: close") // the plugin's, moved up
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.showPluginNotif {
		t.Fatal("clicking the plugin toast's close hint did not dismiss it")
	}
	if viewGotClick(v) {
		t.Fatal("a click on a toast reached the view under it")
	}
}

func TestClickOnAToastBodyStaysOnTheToast(t *testing.T) {
	m, v := newHoverModel(t)
	m.showErrorCmd("boom")
	frame := m.View().Content
	bx, by := cellOf(t, frame, "boom")
	cx, cy := cellOf(t, frame, "x: close")
	m.Update(tea.MouseClickMsg{X: bx, Y: by, Button: tea.MouseLeft})
	m.Update(tea.MouseClickMsg{X: cx, Y: cy, Button: tea.MouseRight})
	if !m.showErrorNotif {
		t.Fatal("a click on the toast's text or a right click on its close hint dismissed it")
	}
	if viewGotClick(v) {
		t.Fatal("a click on the toast reached the view under it")
	}

	m.Update(tea.MouseWheelMsg{X: bx, Y: by, Button: tea.MouseWheelDown})
	if !slices.Contains(v.log, "tea.MouseWheelMsg") {
		t.Error("the wheel over a toast should still scroll the view under it")
	}
	m.Update(tea.MouseClickMsg{X: 0, Y: by, Button: tea.MouseLeft})
	if !viewGotClick(v) {
		t.Error("a click beside the toast did not reach the view")
	}
}

// paintedView fills a width x height screen with M's in one color.
type paintedView struct {
	color         color.Color
	width, height int
}

func (v paintedView) Init() tea.Cmd                       { return nil }
func (v paintedView) Update(tea.Msg) (tea.Model, tea.Cmd) { return v, nil }
func (v paintedView) View() tea.View {
	row := lipgloss.NewStyle().Foreground(v.color).Render(strings.Repeat("M", v.width))
	return tea.NewView(strings.TrimSuffix(strings.Repeat(row+"\n", v.height), "\n"))
}

// fgParams returns the SGR parameters that draw text in c, such as
// "38;5;42": they find c in a frame whatever else the same sequence sets.
func fgParams(c color.Color) string {
	return strings.TrimSuffix(strings.TrimPrefix(ansi.Style{}.ForegroundColor(c).String(), "\x1b["), "m")
}

// TestPaletteDimsTheScreenButNotTheToasts opens the command palette over a
// screen drawn in the accent: what shows of the screen loses its color
// while the palette is open, but a toast, drawn above the palette, keeps
// its own. Closing the palette gives the screen its color back.
func TestPaletteDimsTheScreenButNotTheToasts(t *testing.T) {
	m := newTestModel(t)
	m.current = paintedView{color: theme.ActiveTheme.Accent, width: m.width, height: m.height}
	m.showErrorCmd("boom")
	accent, danger := fgParams(theme.ActiveTheme.Accent), fgParams(theme.ActiveTheme.Danger)
	toast := m.notificationRects()[0]
	m.palette.Open(palette.BuildCommands(m.current, nil, nil), m.width, m.contentHeight())

	rows := strings.Split(m.View().Content, "\n")
	for _, y := range []int{0, len(rows) - 1} { // above the toast, below the palette
		if strings.Contains(rows[y], accent) || ansi.Strip(rows[y]) != strings.Repeat("M", m.width) {
			t.Errorf("row %d of the screen behind the palette keeps its color: %q", y, rows[y])
		}
	}
	if !strings.Contains(rows[toast[0]], danger) {
		t.Errorf("the error toast over the palette lost its color: %q", rows[toast[0]])
	}

	m.palette.Close()
	if rows := strings.Split(m.View().Content, "\n"); !strings.Contains(rows[0], accent) {
		t.Errorf("the screen stays dim after the palette closed: %q", rows[0])
	}
}

// TestToastsKeepAGapFromTheEdge shows a toast over a screen whose panel
// fills it: a blank cell parts the toast's right border from the panel's,
// and the box is drawn exactly where notificationRects says.
func TestToastsKeepAGapFromTheEdge(t *testing.T) {
	m := newConfiguredModel(t)
	m.current = tui.NewDrafts(nil)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.showErrorCmd("Could not refresh INBOX for 1 account(s); showing cached mail")
	frame := toastFrame(m)
	rects := m.notificationRects()
	if len(rects) != 1 {
		t.Fatalf("%d toasts laid out for one error", len(rects))
	}
	r := rects[0]
	assertBoxAt(t, frame, r)
	for y := r[0]; y < r[0]+r[2]; y++ {
		if got := cellsAt(frame, r[1]+r[3], y, 2); got != " │" {
			t.Errorf("row %d: %q right of the toast, want a blank cell and the panel's border", y, got)
		}
	}
}

// TestToastsAreAboveThePalette checks that toasts, drawn over the open
// palette, take the clicks on them: closing a toast leaves the palette
// open.
func TestToastsAreAboveThePalette(t *testing.T) {
	m, _ := newHoverModel(t)
	m.showErrorCmd("boom")
	m.palette.Open(palette.BuildCommands(m.current, nil, nil), m.width, m.contentHeight())
	x, y := cellOf(t, m.View().Content, "x: close")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.showErrorNotif || !m.palette.IsOpen() {
		t.Fatalf("after clicking the toast's close hint over the palette: toast shown %v, palette open %v", m.showErrorNotif, m.palette.IsOpen())
	}
}

func TestHoverLightsTheToastCloseHint(t *testing.T) {
	m, v := newHoverModel(t)
	m.showErrorCmd("boom")
	plain := m.View().Content
	x, y := cellOf(t, plain, "x: close")

	if raw, _ := rawAndQuit(move(m, x+2, y)); raw != ansi.SetPointerShape("pointer") {
		t.Fatalf("the pointer over the close hint wrote %q, want the hand pointer", raw)
	}
	lit := m.View().Content
	if lit == plain || ansi.Strip(lit) != ansi.Strip(plain) {
		t.Fatal("hovering the close hint should restyle it and change nothing else")
	}
	if got := v.hovers(); len(got) == 0 || got[len(got)-1] != "hover -1,-1" {
		t.Fatalf("view hovers %q; the view under a toast must not be hovered", got)
	}

	renders := v.renders
	move(m, x+3, y) // still on the hint
	if again := m.View().Content; again != lit || v.renders != renders {
		t.Fatal("a move along the hovered hint rendered the screen again")
	}

	bx, by := cellOf(t, plain, "boom")
	if raw, _ := rawAndQuit(move(m, bx, by)); raw != ansi.SetPointerShape("default") {
		t.Fatalf("the pointer over the toast's text wrote %q, want the default pointer", raw)
	}
	if got := m.View().Content; got != plain {
		t.Fatal("the close hint stayed lit after the pointer left it")
	}

	move(m, 2, 2) // off the toast, onto the view
	if got := v.hovers(); got[len(got)-1] != "hover 2,2" {
		t.Fatalf("view hovers %q; off the toast the view gets the pointer back", got)
	}
}

// TestToastOverTheRestingPointerTakesTheHover shows and hides a toast under
// a pointer that does not move: the view drops its hover while the toast
// covers the pointer and gets it back when the toast goes.
func TestToastOverTheRestingPointerTakesTheHover(t *testing.T) {
	m, v := newHoverModel(t)
	x, y := m.width-toastMarginX-2, toastMarginTop+1
	move(m, x, y)
	m.Update(tui.NotifyMsg{Message: "boom"})
	if got := v.hovers(); got[len(got)-1] != "hover -1,-1" {
		t.Fatalf("view hovers %q; a toast that appears under the pointer covers the view there", got)
	}
	m.Update(clearErrorNotifMsg{gen: m.errorNotifGen})
	if got, want := v.hovers(), fmt.Sprintf("hover %d,%d", x, y); got[len(got)-1] != want {
		t.Fatalf("view hovers %q; once the toast went the view must get %q", got, want)
	}
}

// TestToastUnderAHeldButtonLeavesTheViewAlone shows and hides a toast
// under the pointer while a button pressed on the view is held: hovering
// the view would end its drag, so it is not hovered until the button is up.
func TestToastUnderAHeldButtonLeavesTheViewAlone(t *testing.T) {
	m, v := newHoverModel(t)
	x, y := m.width-toastMarginX-2, toastMarginTop+1 // where the toast comes
	m.Update(tea.MouseClickMsg{X: x, Y: y + 10, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tui.NotifyMsg{Message: "boom"})
	m.Update(clearErrorNotifMsg{gen: m.errorNotifGen})
	if got := v.hovers(); len(got) != 0 {
		t.Fatalf("view hovers %q while a button pressed on it was held", got)
	}
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tui.NotifyMsg{Message: "boom"})
	if got := v.hovers(); !slices.Equal(got, []string{"hover -1,-1"}) {
		t.Fatalf("view hovers %q; with the button up, a toast that comes under the pointer covers the view there", got)
	}
}

// TestClosingAToastHoversTheViewUnderThePointer clicks a toast's close
// hint: the press is the toast's, so once the toast is gone the view under
// the pointer is hovered there at once.
func TestClosingAToastHoversTheViewUnderThePointer(t *testing.T) {
	m, v := newHoverModel(t)
	m.showErrorCmd("boom")
	x, y := cellOf(t, m.View().Content, "x: close")
	move(m, x, y)
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if got, want := v.hovers(), fmt.Sprintf("hover %d,%d", x, y); m.showErrorNotif || got[len(got)-1] != want {
		t.Fatalf("after a click on the close hint: toast shown %v, view hovers %q; want it hovered at %q", m.showErrorNotif, got, want)
	}
}

// cancelingService is a mail service that records the emails it is asked
// to cancel.
type cancelingService struct {
	daemonclient.Service
	canceled []string
}

func (s *cancelingService) CancelEmail(jobID string) error {
	s.canceled = append(s.canceled, jobID)
	return nil
}

// TestUndoHintIsOnTheNoticeTheUndoKeyUndoes checks, with an email in its
// undo window and a delete in its grace period, that only the delete
// notice offers the undo, above the send notice: the undo key restores the
// delete first. Once it has, the send notice offers its own.
func TestUndoHintIsOnTheNoticeTheUndoKeyUndoes(t *testing.T) {
	m, _ := newToastModel(t)
	svc := &cancelingService{}
	m.service = svc
	showEveryToast(m)
	frame := ansi.Strip(m.View().Content)
	if strings.Contains(frame, "to undo") || strings.Count(frame, "u: undo") != 1 {
		t.Fatalf("only the notice the undo key undoes should offer it, as a hint:\n%s", frame)
	}
	_, deleted := cellOf(t, frame, "Email deleted")
	_, sent := cellOf(t, frame, "Message sent")
	if _, hint := cellOf(t, frame, "u: undo"); hint <= deleted || hint >= sent {
		t.Fatalf("the undo hint on row %d is not the delete notice's (row %d), drawn above the send notice (row %d):\n%s", hint, deleted, sent, frame)
	}

	m.Update(tea.KeyPressMsg{Code: 'u', Text: config.Keybinds.Composer.UndoSend})
	if m.actionManager.IsPending() || len(svc.canceled) != 0 {
		t.Fatalf("the undo key left the delete pending (%v) or canceled the email %v", m.actionManager.IsPending(), svc.canceled)
	}
	frame = ansi.Strip(m.View().Content)
	_, sent = cellOf(t, frame, "Message sent")
	if _, hint := cellOf(t, frame, "u: undo"); hint != sent+1 || strings.Count(frame, "u: undo") != 1 {
		t.Fatalf("the send notice should offer the undo once the delete is undone:\n%s", frame)
	}
}

// TestUndoHintsUndoTheirOwnToast clicks the undo hint of the delete notice,
// then the one the send notice offers next: each undoes what its toast
// reports, like the undo key, and the click goes no further.
func TestUndoHintsUndoTheirOwnToast(t *testing.T) {
	m, v := newToastModel(t)
	svc := &cancelingService{}
	m.service = svc
	showEveryToast(m)

	x, y := cellOf(t, m.View().Content, "u: undo") // the delete notice's
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.actionManager.IsPending() || m.actionManager.ActionNotice != "" || len(svc.canceled) != 0 {
		t.Fatalf("clicking the delete notice's undo: delete pending %v, emails canceled %v; want the delete undone, the email left", m.actionManager.IsPending(), svc.canceled)
	}

	x, y = cellOf(t, m.View().Content, "u: undo") // the send notice's
	msgs := runBatch(updateCmd(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}))
	if !slices.Equal(svc.canceled, []string{"job-1"}) || !slices.Contains(msgs, tea.Msg(tui.UndoSendMsg{JobID: "job-1"})) {
		t.Fatalf("clicking the send notice's undo canceled %v and answered %v", svc.canceled, msgs)
	}
	if frame := ansi.Strip(m.View().Content); strings.Contains(frame, "u: undo") {
		t.Fatalf("an email whose undo is under way still offers it:\n%s", frame)
	}
	if viewGotClick(v) {
		t.Fatal("a click on an undo hint reached the view")
	}
}

// TestUndoKeyCancelsTheQueuedEmail checks the undo key itself, which shares
// the cancel with the send notice's hint.
func TestUndoKeyCancelsTheQueuedEmail(t *testing.T) {
	m, _ := newToastModel(t)
	svc := &cancelingService{}
	m.service = svc
	m.sendNotice = "Message sent (u to undo)"
	m.pendingJobID = "job-1"
	msgs := runBatch(updateCmd(m, tea.KeyPressMsg{Code: 'u', Text: config.Keybinds.Composer.UndoSend}))
	if !slices.Equal(svc.canceled, []string{"job-1"}) || !slices.Contains(msgs, tea.Msg(tui.UndoSendMsg{JobID: "job-1"})) {
		t.Fatalf("the undo key canceled %v and answered %v", svc.canceled, msgs)
	}
	if m.pendingJobID != "" {
		t.Fatal("the undo key left the email in its undo window")
	}
}

// TestNoticesOfferNoUndoWhileTyping checks that a notice does not offer
// its undo while the undo key would type text instead.
func TestNoticesOfferNoUndoWhileTyping(t *testing.T) {
	m := newConfiguredModel(t)
	m.current = tui.NewComposerWithAccounts(m.config.Accounts, "acct", "you@example.com", "Hi", "Body", true)
	m.updateCurrentWindowSize()
	m.sendNotice = "Message sent (u to undo)"
	m.pendingJobID = "job-1"
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "Message sent") || strings.Contains(frame, "undo") {
		t.Fatalf("while typing the send notice should read just \"Message sent\":\n%s", frame)
	}
}

// TestPluginToastKeepsItsTitleAndKind checks that a plugin's notification
// keeps the title and kind it asked for, offers the close hint only when
// it is closable, and still goes with its timer or the dismiss key.
func TestPluginToastKeepsItsTitleAndKind(t *testing.T) {
	m, _ := newHoverModel(t)
	m.Update(tui.PluginNotifyMsg{Kind: "warning", Title: "Storage Alert", Message: "Disk almost full", Duration: 5})
	if m.pluginToast.Kind != tui.ToastWarning || m.pluginToast.Title != "Storage Alert" || m.pluginToast.CloseKey != "" {
		t.Fatalf("plugin toast %+v, want a warning titled \"Storage Alert\" without a close key", m.pluginToast)
	}
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "Storage Alert") || !strings.Contains(frame, "Disk almost full") || strings.Contains(frame, "close") {
		t.Fatalf("plugin toast drawn as:\n%s", frame)
	}
	m.Update(clearPluginNotifMsg{gen: m.pluginNotifGen})
	if m.showPluginNotif {
		t.Fatal("the plugin toast's timer did not hide it")
	}

	m.Update(tui.PluginNotifyMsg{Kind: "error", Message: "Plugin crashed", Closable: true})
	frame = ansi.Strip(m.View().Content)
	if m.pluginToast.Kind != tui.ToastError || !strings.Contains(frame, "Error") || !strings.Contains(frame, "x: close") {
		t.Fatalf("closable error from a plugin drawn as:\n%s", frame)
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.showPluginNotif {
		t.Fatal("the dismiss key did not close the plugin toast")
	}
}
