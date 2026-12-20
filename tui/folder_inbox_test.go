package tui

import (
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

func TestFolderPaginationFailureClearsOnlyActiveFolder(t *testing.T) {
	const folder = "UnreadTestFolder"
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com"}}
	fi := NewFolderInbox([]string{folder, "ZOtherTestFolder"}, accounts)
	fi.SetEmails([]fetcher.Email{{UID: 1, AccountID: "a", IsRead: true}}, accounts)
	fi.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	if !fi.inbox.isFetching {
		t.Fatal("unread pagination should be marked as loading")
	}
	fi.Update(FolderEmailsPageFailedMsg{FolderName: "ZOtherTestFolder", Err: errors.New("old request")})
	if !fi.inbox.isFetching {
		t.Fatal("stale folder error cleared the current loading state")
	}
	fi.Update(FolderEmailsPageFailedMsg{FolderName: folder, Err: errors.New("network down")})
	if fi.inbox.isFetching {
		t.Fatal("failed request left the unread list loading")
	}
	fi.Update(FetchingMoreEmailsMsg{FolderName: "ZOtherTestFolder"})
	if fi.inbox.isFetching {
		t.Fatal("stale loading event restarted loading in the current folder")
	}
	if cmd := fi.ContinueUnreadFetch(); cmd == nil {
		t.Fatal("unread pagination cannot retry after a failed request")
	}
}

func TestFolderInboxUnreadOnlyFetchesCurrentFolder(t *testing.T) {
	const folder = "UnreadTestFolder"
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com"}, {ID: "b", FetchEmail: "b@example.com"}}
	fi := NewFolderInbox([]string{folder}, accounts)
	fi.SetEmails([]fetcher.Email{{UID: 1, AccountID: "a", IsRead: true}}, accounts)
	_, cmd := fi.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	if cmd == nil {
		t.Fatal("unread-only filter should request another page")
	}
	got := make([]string, 0, len(accounts))
	for _, msg := range collectMsgs(cmd) {
		fetch, ok := msg.(FetchFolderMoreEmailsMsg)
		if !ok || fetch.FolderName != folder {
			t.Fatalf("request = %#v, want current folder", msg)
		}
		got = append(got, fetch.AccountID)
	}
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("requested accounts %v, want a and b at once", got)
	}
	fi.Update(FolderEmailsAppendedMsg{FolderName: folder, AccountID: "a"})
	if !fi.inbox.isFetching {
		t.Fatal("view stopped loading while account b was still being fetched")
	}
	if _, cmd = fi.Update(FolderEmailsAppendedMsg{FolderName: folder, AccountID: "b"}); cmd != nil {
		t.Fatalf("both accounts are exhausted but another page was requested: %#v", cmd())
	}
	if fi.inbox.isFetching {
		t.Fatal("view still loading after every account answered")
	}
}

func TestFolderInboxReadingMessageRefillsUnreadView(t *testing.T) {
	const folder = "UnreadTestFolder"
	accounts := []config.Account{{ID: "a", FetchEmail: "a@example.com"}}
	fi := NewFolderInbox([]string{folder}, accounts)
	fi.SetEmails([]fetcher.Email{{UID: 7, AccountID: "a", Subject: "unread"}}, accounts)
	fi.inbox.unreadOnly = true
	fi.inbox.updateList()

	cmd := fi.MarkEmailAsRead(7, "a")
	if got := len(fi.inbox.list.Items()); got != 0 {
		t.Fatalf("read message remains in unread view: %d items", got)
	}
	if cmd == nil {
		t.Fatal("reading the last visible message should fetch the next page")
	}
	fetch, ok := cmd().(FetchFolderMoreEmailsMsg)
	if !ok || fetch.FolderName != folder || fetch.AccountID != "a" {
		t.Fatalf("read-triggered fetch = %#v, want current folder and account", fetch)
	}
}

func TestFolderInboxWrapsBatchedCommandsWithOriginalFolder(t *testing.T) {
	const folder = "UnreadTestFolder"
	fi := NewFolderInbox([]string{folder, "OtherTestFolder"}, nil)
	fi.currentFolder = folder
	cmd := fi.wrapInboxCmd(tea.Batch(
		func() tea.Msg { return FetchMoreEmailsMsg{AccountID: "a", Offset: 20, Limit: 20} },
		func() tea.Msg { return RequestRefreshMsg{} },
	))
	fi.currentFolder = "OtherTestFolder"
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("wrapped command = %#v, want two batched commands", cmd())
	}
	fetch, ok := batch[0]().(FetchFolderMoreEmailsMsg)
	if !ok || fetch.FolderName != folder || fetch.AccountID != "a" || fetch.Offset != 20 {
		t.Fatalf("batched fetch = %#v, want original folder request", fetch)
	}
	refresh, ok := batch[1]().(RequestRefreshMsg)
	if !ok || refresh.FolderName != folder {
		t.Fatalf("batched refresh = %#v, want original folder request", refresh)
	}
}

// TestFolderInboxSplitPreviewRendersSearchHit covers the case Lea reported on
// PR #1186: opening a search result in split-pane mode used to silently drop
// the keypress because the email was not in m.inbox.allEmails. After the fix
// OpenSplitPreview accepts the resolved email and findEmailByUID falls back
// to it, so PreviewBodyFetchedMsg can build the preview pane.
func TestFolderInboxSplitPreviewRendersSearchHit(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "host.example.com", FetchEmail: "first@example.com"},
	}
	fi := NewFolderInbox([]string{keyINBOX, "Archive"}, accounts)
	// Force a non-zero canvas so calculate*Width does not panic on Update.
	model, _ := fi.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	fi = model.(*FolderInbox)

	// Search hit lives in a different folder; allEmails is empty.
	hit := &fetcher.Email{
		UID:       4242,
		AccountID: "account-1",
		MessageID: "<search-hit@example.com>",
		From:      "sender@example.com",
		To:        []string{"first@example.com"},
		Subject:   "Search hit",
	}

	fi.OpenSplitPreview(hit.UID, hit.AccountID, hit)

	if fi.previewSearchEmail == nil {
		t.Fatal("OpenSplitPreview should retain the search hit email")
	}
	if got := fi.findEmailByUID(hit.UID, hit.AccountID); got == nil {
		t.Fatal("findEmailByUID should fall back to the search hit email")
	}

	// Simulate the body arriving and verify the preview pane is built.
	model, _ = fi.Update(PreviewBodyFetchedMsg{
		UID:       hit.UID,
		AccountID: hit.AccountID,
		Body:      "hello body",
	})
	fi = model.(*FolderInbox)

	if fi.previewPane == nil {
		t.Fatal("expected previewPane to be built from the search hit fallback")
	}

	// closeSplitPreview must clear the cached search hit so a later open with
	// no email cannot accidentally reuse the stale reference.
	fi.closeSplitPreview()
	if fi.previewSearchEmail != nil {
		t.Fatal("closeSplitPreview should clear previewSearchEmail")
	}
}

// TestFolderInboxSplitPreviewPrefersAllEmails verifies that when the email is
// already known in allEmails, findEmailByUID returns the live entry (so reads
// like IsRead stay current) instead of the snapshot passed via OpenSplitPreview.
func TestFolderInboxSplitPreviewPrefersAllEmails(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "host.example.com", FetchEmail: "first@example.com"},
	}
	fi := NewFolderInbox([]string{keyINBOX}, accounts)
	model, _ := fi.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	fi = model.(*FolderInbox)

	live := fetcher.Email{UID: 7, AccountID: "account-1", Subject: "live", IsRead: true}
	fi.SetEmails([]fetcher.Email{live}, accounts)

	stale := &fetcher.Email{UID: 7, AccountID: "account-1", Subject: "stale", IsRead: false}
	fi.OpenSplitPreview(live.UID, live.AccountID, stale)

	got := fi.findEmailByUID(live.UID, live.AccountID)
	if got == nil {
		t.Fatal("findEmailByUID should resolve the email")
	}
	if got.Subject != "live" || !got.IsRead {
		t.Fatalf("expected the live allEmails entry, got %+v", got)
	}
}

// TestSearchOverlayKeysNotIntercepted covers issue #1199: pressing keys that
// match folder-level bindings (e.g. "m" for move) while the search overlay is
// active used to trigger the move flow instead of entering text into the
// search input. FolderInbox.Update now passes through to the inner inbox
// while m.inbox.searchOverlay != nil so the overlay receives raw keystrokes.
func TestSearchOverlayKeysNotIntercepted(t *testing.T) {
	accounts := []config.Account{
		{ID: "account-1", Email: "host.example.com", FetchEmail: "first@example.com"},
	}
	fi := NewFolderInbox([]string{keyINBOX, "Archive"}, accounts)
	model, _ := fi.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	fi = model.(*FolderInbox)

	// Selection must exist so the bug's "m" -> Move handler would actually fire.
	fi.SetEmails([]fetcher.Email{
		{UID: 1, AccountID: "account-1", Subject: "first"},
	}, accounts)

	// Open the search overlay (the same state pressing "/" produces in inbox.go).
	fi.inbox.searchOverlay = NewSearchOverlay(fi.width, fi.height)

	// Press "m" -- with the bug this would set movingEmail = true.
	model, _ = fi.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	fi = model.(*FolderInbox)

	if fi.movingEmail {
		t.Fatal("pressing 'm' while search overlay is active must not start the move flow")
	}
	if fi.inbox.searchOverlay == nil {
		t.Fatal("search overlay must remain open after typing into it")
	}
	if got := fi.inbox.searchOverlay.input.Value(); got != "m" {
		t.Fatalf("search input should contain typed character, got %q", got)
	}
}

// numberedFolders returns n folder names, "Folder 00" on.
func numberedFolders(n int) []string {
	folders := make([]string, n)
	for i := range folders {
		folders[i] = fmt.Sprintf("Folder %02d", i)
	}
	return folders
}

// TestFolderInboxHoverSetsHoverOnly: the pointer over a folder or an email
// row lights it up without switching folders, moving the cursor or
// returning a command; Hover reports only changes, and leaving clears it.
func TestFolderInboxHoverSetsHoverOnly(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com", Name: "Me"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive", "Sent"}, one, layoutTestEmails(20, "a1"), 120, 30)
	content := fi.View().Content
	folderRow := rowOf(content, "Archive")
	if folderRow < 0 {
		t.Fatalf("folder not rendered:\n%s", ansi.Strip(content))
	}

	if !fi.Hover(3, folderRow) {
		t.Fatal("hover over a folder reported no change")
	}
	if got := fi.hoverTarget(); got.kind != folderTargetFolder || got.index != 1 {
		t.Fatalf("hover target %+v, want folder 1", got)
	}
	if fi.Hover(5, folderRow) {
		t.Fatal("moving along the same folder reported a change")
	}
	if fi.GetCurrentFolder() != "INBOX" || fi.PointerShape() != inboxHandPointer {
		t.Fatalf("hover switched to %q or kept pointer %q", fi.GetCurrentFolder(), fi.PointerShape())
	}

	row := rowOf(content, "Sender 4 ")
	if _, cmd := fi.Update(tea.MouseMotionMsg{X: sidebarWidth + 10, Y: row}); cmd != nil {
		t.Fatal("hover motion over the list returned a command")
	}
	if got := fi.inbox.hoverTarget(); got.kind != inboxTargetRow || got.index != 3 {
		t.Fatalf("inbox hover target %+v, want row 3", got)
	}
	if fi.hoverTarget().kind != folderTargetNone || fi.inbox.list.Index() != 0 {
		t.Fatalf("sidebar hover %+v kept, or the cursor moved to %d", fi.hoverTarget(), fi.inbox.list.Index())
	}
	if ansi.Strip(fi.View().Content) != ansi.Strip(content) {
		t.Fatal("hover changed the text of the screen")
	}

	if !fi.Hover(-1, -1) || fi.inbox.hoverTarget().kind != inboxTargetNone {
		t.Fatalf("leaving the screen left inbox hover %+v", fi.inbox.hoverTarget())
	}
	if fi.Hover(-1, -1) {
		t.Fatal("staying away reported a change")
	}
}

// TestFolderInboxSidebarWheelScrollsWithoutSwitching: the wheel over the
// sidebar scrolls the folders without switching folders or asking for
// mail, and the next frame does not scroll the sidebar back.
func TestFolderInboxSidebarWheelScrollsWithoutSwitching(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, numberedFolders(60), one, layoutTestEmails(5, "a1"), 100, 20)
	fi.View()
	if _, cmd := fi.Update(tea.MouseWheelMsg{X: 3, Y: 5, Button: tea.MouseWheelDown}); cmd != nil {
		t.Fatal("the sidebar wheel returned a command")
	}
	if fi.sidebarOffset != inboxWheelRows || fi.activeFolderIdx != 0 {
		t.Fatalf("sidebar offset %d active folder %d, want %d and 0", fi.sidebarOffset, fi.activeFolderIdx, inboxWheelRows)
	}
	content := ansi.Strip(fi.View().Content)
	first := ansi.Cut(strings.Split(content, "\n")[1], 0, sidebarWidth)
	if fi.sidebarOffset != inboxWheelRows || !strings.Contains(first, "Folder 03") {
		t.Fatalf("the frame scrolled the sidebar back to %d:\n%s", fi.sidebarOffset, content)
	}
	fi.Update(tea.MouseWheelMsg{X: 3, Y: 5, Button: tea.MouseWheelUp})
	if fi.sidebarOffset != 0 {
		t.Fatalf("wheel up left the sidebar at %d", fi.sidebarOffset)
	}
}

// TestFolderInboxSidebarScrollSurvivesRelayout scrolls the sidebar away
// from the active folder with the wheel, then lays the panes out again
// without changing the sidebar's rows: opening an email in the split
// preview, a resize to the same size (the app sends one when the folder
// screen comes back from a full-screen email) and closing the preview leave
// the sidebar where the wheel put it. A resize that changes its rows shows
// the active folder again.
func TestFolderInboxSidebarScrollSurvivesRelayout(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(5, "a1")
	fi := newLayoutFolderInbox(t, numberedFolders(40), one, emails, 120, 24)
	fi.View()
	for range 5 {
		fi.Update(tea.MouseWheelMsg{X: 3, Y: 5, Button: tea.MouseWheelDown})
	}
	scrolled := fi.sidebarOffset
	if scrolled == 0 || fi.activeFolderIdx != 0 {
		t.Fatalf("setup: the wheel left the sidebar at %d with folder %d active", scrolled, fi.activeFolderIdx)
	}
	steps := []struct {
		name string
		do   func()
	}{
		{"opening the split preview", func() { fi.OpenSplitPreview(emails[0].UID, emails[0].AccountID, nil) }},
		{"a resize to the same size", func() { fi.Update(tea.WindowSizeMsg{Width: 120, Height: 24}) }},
		{"closing the preview", fi.CloseSplitPreview},
	}
	for _, step := range steps {
		step.do()
		fi.View()
		if fi.sidebarOffset != scrolled {
			t.Fatalf("%s scrolled the sidebar from %d to %d", step.name, scrolled, fi.sidebarOffset)
		}
	}
	fi.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	fi.View()
	if fi.sidebarOffset != 0 {
		t.Fatalf("a resize that changed the sidebar's rows left it at %d, want the active folder shown", fi.sidebarOffset)
	}
}

// TestFolderInboxSidebarScrollbarDrag: dragging the sidebar's scrollbar
// scrolls the folders even when the pointer leaves the sidebar, and the
// release ends the drag wherever it happens.
func TestFolderInboxSidebarScrollbarDrag(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	folders := numberedFolders(60)
	fi := newLayoutFolderInbox(t, folders, one, nil, 100, 20)
	fi.View()
	p := fi.sidebarPanel()
	x := p.ScrollbarColumn()
	top, height := p.ScrollTrack()

	if _, cmd := fi.Update(tea.MouseClickMsg{X: x, Y: top, Button: tea.MouseLeft}); cmd != nil {
		t.Fatal("a press on the sidebar scrollbar returned a command")
	}
	if !fi.sidebarScroll.Dragging() || fi.sidebarOffset != 0 {
		t.Fatalf("press on the thumb: dragging %v offset %d", fi.sidebarScroll.Dragging(), fi.sidebarOffset)
	}
	fi.Update(tea.MouseMotionMsg{X: 80, Y: top + height - 1, Button: tea.MouseLeft})
	if want := len(folders) - fi.sidebarFolderRows(); fi.sidebarOffset != want {
		t.Fatalf("drag to the bottom over the list scrolled the sidebar to %d, want %d", fi.sidebarOffset, want)
	}
	if fi.activeFolderIdx != 0 || fi.inbox.list.Index() != 0 {
		t.Fatalf("the drag switched to folder %d or moved the cursor to %d", fi.activeFolderIdx, fi.inbox.list.Index())
	}
	fi.Update(tea.MouseReleaseMsg{X: 80, Y: top + height - 1, Button: tea.MouseLeft})
	if fi.sidebarScroll.Dragging() || fi.drag != folderDragNone {
		t.Fatal("the release over the list did not end the sidebar drag")
	}
}

// TestFolderInboxListScrollbarDragLeavesPane: a drag of the email list's
// scrollbar keeps scrolling the list while the pointer is over the sidebar,
// and a release there ends it without switching folders.
func TestFolderInboxListScrollbarDragLeavesPane(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, layoutTestEmails(100, "a1"), 120, 30)
	fi.View()
	in := fi.inboxPaneRect()
	p := fi.inbox.listPanel()
	top, height := p.ScrollTrack()
	x, y := in.x+p.ScrollbarColumn(), in.y+fi.inbox.tabRows()+top

	fi.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if !fi.inbox.scroll.Dragging() || fi.drag != folderDragInbox {
		t.Fatalf("press on the list's thumb: dragging %v drag target %d", fi.inbox.scroll.Dragging(), fi.drag)
	}
	_, cmd := fi.Update(tea.MouseMotionMsg{X: 2, Y: y + height - 1, Button: tea.MouseLeft})
	runAll(t, cmd)
	if want := 100 - fi.inbox.visibleRows(); fi.inbox.offset != want {
		t.Fatalf("drag over the sidebar scrolled the list to %d, want %d", fi.inbox.offset, want)
	}
	_, cmd = fi.Update(tea.MouseReleaseMsg{X: 2, Y: y + height - 1, Button: tea.MouseLeft})
	runAll(t, cmd)
	if fi.inbox.scroll.Dragging() || fi.drag != folderDragNone {
		t.Fatal("the release over the sidebar did not end the list's drag")
	}
	if fi.GetCurrentFolder() != "INBOX" {
		t.Fatalf("the drag switched to %q", fi.GetCurrentFolder())
	}
}

// TestFolderInboxPreviewOffsetsInsideBorder: the split preview's email view
// is placed and sized inside the preview panel's border and padding, so
// its images and clicks map to the cells it is drawn in, in both split
// orientations and after a resize.
func TestFolderInboxPreviewOffsetsInsideBorder(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	for _, orientation := range []string{config.SplitPaneHorizontal, config.SplitPaneVertical} {
		t.Run(orientation, func(t *testing.T) {
			emails := layoutTestEmails(10, "a1")
			fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 140, 40)
			fi.SetSplitOrientation(orientation)
			fi.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
			openLayoutPreview(fi, emails[0], "Preview body text")
			for _, size := range [][2]int{{140, 40}, {100, 30}} {
				fi.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				pane, inner := fi.previewPaneRect(), fi.previewContentRect()
				// One border cell and one cell of padding on each side, one
				// border row above and below.
				want := paneRect{x: pane.x + 2, y: pane.y + 1, w: pane.w - 4, h: pane.h - 2}
				if inner != want {
					t.Fatalf("%v: content rect %+v, want %+v inside pane %+v", size, inner, want, pane)
				}
				view := fi.previewPane
				if view.columnOffset != inner.x || view.rowOffset != inner.y || view.width != inner.w || view.height != inner.h {
					t.Fatalf("%v: email view at %d,%d size %dx%d, want %+v", size, view.columnOffset, view.rowOffset, view.width, view.height, inner)
				}
				lines := strings.Split(ansi.Strip(fi.View().Content), "\n")
				if corner := ansi.Cut(lines[pane.y], pane.x, pane.x+1); corner != "╭" {
					t.Fatalf("%v: preview panel corner %q at %d,%d", size, corner, pane.x, pane.y)
				}
			}
		})
	}
}

// TestFolderInboxJumpFilterWithoutMatch: a jump filter that matches no
// folder lists none and says so; Enter then switches nowhere.
func TestFolderInboxJumpFilterWithoutMatch(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive", "Sent"}, one, layoutTestEmails(5, "a1"), 100, 24)
	fi.Update(JumpToFolderMsg{})
	fi.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	for _, r := range "zzz" {
		fi.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if got := fi.getJumpList(); len(got) != 0 {
		t.Fatalf("filter zzz lists folders %v", got)
	}
	if content := ansi.Strip(fi.View().Content); !strings.Contains(content, "No matching folders") {
		t.Fatalf("no-match note missing:\n%s", content)
	}
	fi.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // leaves the filter input
	_, cmd := fi.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || fi.GetCurrentFolder() != "INBOX" || !fi.jumpingToFolder {
		t.Fatalf("Enter with no folder listed switched to %q (overlay open %v)", fi.GetCurrentFolder(), fi.jumpingToFolder)
	}
}

// TestFolderInboxLoadingState: after a folder switch the empty list says the
// emails are loading instead of flashing the empty state, until they arrive.
func TestFolderInboxLoadingState(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, nil, 100, 24)
	if content := ansi.Strip(fi.View().Content); !strings.Contains(content, "No emails") {
		t.Fatalf("empty folder does not say so:\n%s", content)
	}
	fi.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	content := ansi.Strip(fi.View().Content)
	if fi.GetCurrentFolder() != "Archive" || !strings.Contains(content, "Loading") || strings.Contains(content, "No emails") {
		t.Fatalf("folder switch to %q does not show the loading state:\n%s", fi.GetCurrentFolder(), content)
	}
	fi.Update(FolderEmailsFetchedMsg{FolderName: "Archive", Emails: layoutTestEmails(2, "a1")})
	content = ansi.Strip(fi.View().Content)
	if strings.Contains(content, "Loading") || !strings.Contains(content, "Subject number 2") {
		t.Fatalf("emails arrived but the screen shows:\n%s", content)
	}
}

// BenchmarkFolderInboxView measures a frame of the mail screen with 500
// emails at 140x40, with the pointer over a row as while the mouse moves.
func BenchmarkFolderInboxView(b *testing.B) {
	RebuildStyles()
	accounts := []config.Account{{ID: "a1", Email: "me@example.com", Name: "Me"}}
	emails := make([]fetcher.Email, 500)
	for i := range emails {
		emails[i] = fetcher.Email{
			UID:       uint32(i + 1),
			AccountID: "a1",
			From:      fmt.Sprintf("Sender %d <sender%d@example.com>", i, i),
			Subject:   fmt.Sprintf("Subject line %d %s", i, strings.Repeat("y", 30)),
			Date:      time.Now().Add(-time.Duration(i) * time.Hour),
			IsRead:    i%3 == 0,
		}
	}
	fi := NewFolderInbox([]string{"INBOX", "Sent", "Drafts", "Trash", "Archive"}, accounts)
	fi.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	fi.SetEmails(emails, accounts)
	fi.Hover(sidebarWidth+20, 10)
	b.ReportAllocs()
	for b.Loop() {
		_ = fi.View()
	}
}

// TestFolderInboxFollowsPluginVisibility: a plugin showing or hiding the
// status bar or the sidebar while the mail screen is up lays the panes out
// again on the next frame: the list panel ends on the last row of its pane
// and the preview's email view is sized and placed inside its panel. The
// preview's reload of its remote images at the new size, which View cannot
// send, goes out with the next Update.
func TestFolderInboxFollowsPluginVisibility(t *testing.T) {
	old := uiProvider
	stub := &stubUIProvider{visibility: map[string]bool{}}
	uiProvider = stub
	t.Cleanup(func() { uiProvider = old })

	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(40, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, one, emails, 120, 36)
	openLayoutPreview(fi, emails[0], "Preview body text")
	for _, hidden := range [][]string{{"status_bar"}, nil, {"sidebar"}, {"sidebar", "status_bar"}, nil} {
		stub.visibility = map[string]bool{}
		for _, name := range hidden {
			stub.visibility[name] = false
		}
		content := fi.View().Content
		assertFits(t, fmt.Sprintf("hidden %v", hidden), content, 120, 36)
		lines := strings.Split(ansi.Strip(content), "\n")
		in := fi.inboxPaneRect()
		if corner := ansi.Cut(lines[in.y+in.h-1], in.x, in.x+1); corner != "╰" {
			t.Fatalf("hidden %v: the list panel does not end on row %d:\n%s", hidden, in.y+in.h-1, strings.Join(lines, "\n"))
		}
		r, v := fi.previewContentRect(), fi.previewPane
		if v.columnOffset != r.x || v.rowOffset != r.y || v.width != r.w || v.height != r.h {
			t.Fatalf("hidden %v: email view at %d,%d size %dx%d, want %+v", hidden, v.columnOffset, v.rowOffset, v.width, v.height, r)
		}
	}

	fi.previewPane.showRemoteImages = true
	stub.visibility = map[string]bool{"status_bar": false}
	fi.View()
	_, cmd := fi.Update(tea.MouseMotionMsg{X: -1, Y: -1})
	reloaded := false
	for _, msg := range runAll(t, cmd) {
		if _, ok := msg.(remoteImagesLoadedMsg); ok {
			reloaded = true
		}
	}
	if !reloaded {
		t.Fatal("the preview's remote images were not reloaded at its new size")
	}
}

// openMoveOverlay opens the move overlay over a mail screen of the given
// folders at 100x30 and draws it, which records where its folders and
// hints are.
func openMoveOverlay(t *testing.T, folders []string) *FolderInbox {
	t.Helper()
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, folders, one, layoutTestEmails(5, "a1"), 100, 30)
	fi.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !fi.movingEmail {
		t.Fatal("m did not open the move overlay")
	}
	fi.View()
	return fi
}

// TestFolderInboxOverlayHover: the pointer over a folder or a help hint of
// the move overlay lights it up and asks for the hand pointer without
// selecting anything, but for the navigation hint, which a click cannot
// press; Hover reports only changes of what is under the pointer, and the
// pointer leaving clears the hover.
func TestFolderInboxOverlayHover(t *testing.T) {
	fi := openMoveOverlay(t, []string{"INBOX", "Archive", "Projects", "Receipts"})
	before := fi.View().Content
	h := fi.overlayHit

	if !fi.Hover(h.left+3, h.top+1) {
		t.Fatal("hover over a folder reported no change")
	}
	if got := fi.hoverTarget(); got.kind != folderTargetOverlayItem || got.index != 1 {
		t.Fatalf("hover target %+v, want overlay folder 1", got)
	}
	if fi.Hover(h.left+8, h.top+1) {
		t.Fatal("moving along the same folder reported a change")
	}
	if fi.moveTargetIdx != 0 || fi.PointerShape() != inboxHandPointer {
		t.Fatalf("hover selected folder %d or kept pointer %q", fi.moveTargetIdx, fi.PointerShape())
	}
	if after := fi.View().Content; ansi.Strip(after) != ansi.Strip(before) || after == before {
		t.Fatal("hover changed the overlay's text, or did not restyle the folder")
	}

	fi.Hover(h.hintsX+h.hints[0].X0, h.hintsY)
	if got := fi.hoverTarget(); got.kind != folderTargetNone || fi.PointerShape() != "" {
		t.Fatalf("hover target %+v pointer %q over the navigation hint, want none", got, fi.PointerShape())
	}
	if !fi.Hover(h.hintsX+h.hints[1].X0, h.hintsY) {
		t.Fatal("hover over a hint reported no change")
	}
	if got := fi.hoverTarget(); got.kind != folderTargetOverlayHint || got.index != 1 || fi.PointerShape() != inboxHandPointer {
		t.Fatalf("hover target %+v pointer %q, want overlay hint 1", got, fi.PointerShape())
	}

	if !fi.Hover(-1, -1) || fi.hoverTarget().kind != folderTargetNone {
		t.Fatalf("the pointer leaving left hover %+v", fi.hoverTarget())
	}
	if fi.Hover(-1, -1) {
		t.Fatal("the pointer staying away reported a change")
	}
	if fi.View().Content != before {
		t.Fatal("the frame after the pointer left differs from the first one")
	}
}

// TestFolderInboxOverlayHintClickPressesKey: a click on a hint of a folder
// overlay's help row presses its key, the way the keyboard would: the move
// overlay's cancel hint closes it, the jump overlay's filter hint starts
// its filter.
func TestFolderInboxOverlayHintClickPressesKey(t *testing.T) {
	// click clicks both ends of the hint drawn as label, which both press
	// its key, and returns the key pressed.
	click := func(fi *FolderInbox, label string) tea.KeyPressMsg {
		t.Helper()
		row := fi.overlayHit.hintsY
		line := strings.Split(ansi.Strip(fi.View().Content), "\n")[row]
		col := strings.Index(line, label)
		if col < 0 {
			t.Fatalf("hint %q not on the help row %q", label, line)
		}
		first := ansi.StringWidth(line[:col])
		var press tea.KeyPressMsg
		for _, x := range []int{first, first + ansi.StringWidth(label) - 1} {
			_, cmd := fi.Update(tea.MouseClickMsg{X: x, Y: row, Button: tea.MouseLeft})
			press = hintKey(t, cmd)
		}
		return press
	}

	fi := openMoveOverlay(t, []string{"INBOX", "Archive", "Projects"})
	nav := navArrowsLabel() + ": "
	line := strings.Split(ansi.Strip(fi.View().Content), "\n")[fi.overlayHit.hintsY]
	if before, _, ok := strings.Cut(line, nav); !ok {
		t.Fatalf("no %q hint on the help row %q", nav, line)
	} else if _, cmd := fi.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: fi.overlayHit.hintsY, Button: tea.MouseLeft}); cmd != nil || fi.moveTargetIdx != 0 {
		t.Fatalf("a click on the navigation hint moved to folder %d or pressed %#v", fi.moveTargetIdx, cmd)
	}
	press := click(fi, "esc: cancel")
	if press.String() != "esc" || !fi.movingEmail {
		t.Fatalf("the cancel hint pressed %q (overlay open %v), want esc with the overlay still open", press.String(), fi.movingEmail)
	}
	fi.Update(press)
	if fi.movingEmail {
		t.Fatal("the cancel hint's key did not close the move overlay")
	}

	fi.Update(JumpToFolderMsg{})
	fi.View()
	press = click(fi, "f: filter folders")
	if press.String() != "f" {
		t.Fatalf("the filter hint pressed %q, want f", press.String())
	}
	fi.Update(press)
	if !fi.IsJumpFilterActive() {
		t.Fatal("the filter hint's key did not start the jump filter")
	}
}

// TestFolderInboxSwitchPaneHintPressesItsKey: with the split preview open
// the footer offers the one key that moves the focus to the other pane,
// "[" from the preview and "]" from the list, so a click on the hint
// presses it under the hand pointer and the focus moves, as does a click
// on "esc: close preview" next to it.
func TestFolderInboxSwitchPaneHintPressesItsKey(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(5, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 200, 30)
	openLayoutPreview(fi, emails[0], "Preview body text")
	for _, tc := range []struct {
		label, press string
		pane         PaneType
	}{
		{"[: switch pane", "[", FocusInbox},
		{"]: switch pane", "]", FocusPreview},
		{"esc: close preview", "esc", -1},
	} {
		lines := strings.Split(ansi.Strip(fi.View().Content), "\n")
		y := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, tc.label) })
		if y < 0 {
			t.Fatalf("%q not on screen:\n%s", tc.label, strings.Join(lines, "\n"))
		}
		before, _, _ := strings.Cut(lines[y], tc.label)
		x := ansi.StringWidth(before) + 1
		fi.Hover(x, y)
		if fi.PointerShape() != inboxHandPointer {
			t.Errorf("%q: pointer %q, want the hand", tc.label, fi.PointerShape())
		}
		_, cmd := fi.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		press := hintKey(t, cmd)
		if press.String() != tc.press {
			t.Fatalf("%q: a click pressed %q, want %q", tc.label, press.String(), tc.press)
		}
		if tc.pane < 0 {
			continue
		}
		fi.Update(press)
		if fi.focusedPane != tc.pane {
			t.Fatalf("%q: pressing %q left the focus on pane %v, want %v", tc.label, tc.press, fi.focusedPane, tc.pane)
		}
	}
}

// TestFolderInboxOverlayBarsSpanTheBox: the move overlay's selection and
// hover bars cover every cell between the box's side borders, like the
// list's rows, and leave the borders alone.
func TestFolderInboxOverlayBarsSpanTheBox(t *testing.T) {
	fi := openMoveOverlay(t, []string{"INBOX", "Archive", "Projects", "Receipts"})
	h := fi.overlayHit
	fi.Hover(h.left+3, h.top+1)
	lines := strings.Split(fi.View().Content, "\n")
	for i, bg := range []color.Color{ui.SelectionBg, ui.HoverBg} {
		cells := cellsOnBackground(lines[h.top+i], bg)
		for x := h.left; x < h.left+h.width; x++ {
			if inside := x > h.left && x < h.left+h.width-1; cells[x] != inside {
				t.Fatalf("row %d column %d painted %v, want %v: %q", h.top+i, x, cells[x], inside, ansi.Strip(lines[h.top+i]))
			}
		}
	}
}

// TestFolderInboxPreviewTitleIsMuted: the preview panel's title, the
// email's subject, is drawn plain in the muted color, not bold and not in
// the accent, even while the preview has the focus.
func TestFolderInboxPreviewTitleIsMuted(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(5, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 120, 30)
	openLayoutPreview(fi, emails[0], "Preview body text")
	if fi.focusedPane != FocusPreview {
		t.Fatal("the preview does not have the focus")
	}
	top, _, _ := strings.Cut(fi.View().Content, "\n")
	if want := lipgloss.NewStyle().Foreground(ui.FgMuted).Render(emails[0].Subject); !strings.Contains(top, want) {
		t.Fatalf("the preview title is not drawn plain in FgMuted: %q", top)
	}
}

// TestFolderInboxOverlayHitsOnlyDrawnRows: on a screen too short for the
// move overlay, the box is cut from the bottom, and its bottom border, where
// the cut help row's hints would be, takes no clicks; the folder row that is
// drawn still does.
func TestFolderInboxOverlayHitsOnlyDrawnRows(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive", "Sent"}, one, layoutTestEmails(3, "a1"), 80, 4)
	fi.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	content := fi.View().Content
	assertFits(t, "cut move overlay", content, 80, 4)
	h := fi.overlayHit
	bottom := h.boxTop + h.boxHeight - 1
	if line := strings.Split(ansi.Strip(content), "\n")[bottom]; !strings.Contains(line, "╰") {
		t.Fatalf("row %d is not the box's bottom border: %q", bottom, line)
	}
	for x := h.left; x < h.left+h.width; x++ {
		if _, cmd := fi.Update(tea.MouseClickMsg{X: x, Y: bottom, Button: tea.MouseLeft}); cmd != nil || !fi.movingEmail {
			t.Fatalf("a click on the bottom border at column %d acted (overlay open %v)", x, fi.movingEmail)
		}
	}

	row := rowOf(content, "Archive")
	if row != h.top {
		t.Fatalf("Archive drawn on row %d, its hit row is %d", row, h.top)
	}
	_, cmd := fi.Update(tea.MouseClickMsg{X: h.left + 3, Y: row, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("a click on the selected folder did not move the email")
	}
	if move, ok := cmd().(MoveEmailToFolderMsg); !ok || move.DestFolder != "Archive" {
		t.Fatalf("got %#v, want a move to Archive", cmd())
	}
}

// TestFolderInboxSidebarListsSelectedAccountFolders covers issue #1801: the
// ALL tab lists every account's folders, but an account tab lists only its
// own, and leaving a folder the account lacks opens its INBOX instead.
func TestFolderInboxSidebarListsSelectedAccountFolders(t *testing.T) {
	accounts := []config.Account{
		{ID: "a", Email: "a@example.com"},
		{ID: "b", Email: "b@example.com"},
	}
	all := []string{keyINBOX, "Folder A", "Folder B"}
	fi := NewFolderInbox(all, accounts)
	fi.SetAccountFolders("a", all)
	fi.SetAccountFolders("b", []string{keyINBOX})
	fi.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	fi.activeFolderIdx = 1
	fi.switchFolder()
	right := tea.KeyPressMsg{Code: tea.KeyRight}

	if got := fi.GetFolders(); !slices.Equal(got, all) {
		t.Fatalf("ALL tab folders = %v, want %v", got, all)
	}

	fi.Update(right)
	if got := fi.GetFolders(); !slices.Equal(got, all) {
		t.Fatalf("account a folders = %v, want %v", got, all)
	}

	_, cmd := fi.Update(right)
	if got, want := fi.GetFolders(), []string{keyINBOX}; !slices.Equal(got, want) {
		t.Fatalf("account b folders = %v, want %v", got, want)
	}
	if fi.GetCurrentFolder() != keyINBOX {
		t.Fatalf("current folder = %q, want %q", fi.GetCurrentFolder(), keyINBOX)
	}
	if cmd == nil {
		t.Fatal("leaving a folder account b lacks should open its INBOX")
	}
	if msg, ok := cmd().(SwitchFolderMsg); !ok || msg.FolderName != keyINBOX || msg.PreviousFolder != "Folder A" {
		t.Fatalf("switch command sent %#v, want INBOX from Folder A", msg)
	}

	fi.Update(right)
	if got := fi.GetFolders(); !slices.Equal(got, all) {
		t.Fatalf("ALL tab folders after switching back = %v, want %v", got, all)
	}
}

// TestInboxKeyVisualModeKeepsListFocus starts visual mode from the command
// palette while the split preview has focus: the keys that follow must move
// the selection in the list, not scroll the preview. A one-off command hands
// focus back to the preview.
func TestInboxKeyVisualModeKeepsListFocus(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(5, "a1")
	fi := newLayoutFolderInbox(t, []string{"INBOX"}, one, emails, 100, 30)
	openLayoutPreview(fi, emails[0], "body")
	kb := config.Keybinds

	fi.Update(InboxKeyMsg{Key: settingsKey(kb.Inbox.ToggleThreaded)})
	if fi.focusedPane != FocusPreview {
		t.Fatal("a one-off palette command should give focus back to the preview")
	}

	fi.Update(InboxKeyMsg{Key: settingsKey(kb.Inbox.VisualMode)})
	fi.Update(settingsKey(kb.Global.NavDown))
	if n := len(fi.inbox.selectedUIDs); n != 2 {
		t.Fatalf("after visual mode from the palette and %q, %d emails are selected, want 2", kb.Global.NavDown, n)
	}
}

// sidebarRow returns the sidebar cells of the screen row that shows folder.
func sidebarRow(t *testing.T, fi *FolderInbox, folder string) string {
	t.Helper()
	content := ansi.Strip(fi.View().Content)
	for _, line := range strings.Split(content, "\n") {
		if cells := ansi.Truncate(line, fi.effectiveSidebarWidth(), ""); strings.Contains(cells, folder) {
			return cells
		}
	}
	t.Fatalf("folder %q not in the sidebar:\n%s", folder, content)
	return ""
}

// TestFolderSidebarHidesTotalsByDefault: with show_folder_totals off, the
// default, the sidebar shows only unread counts, as before totals were
// fetched, even once the folder totals are known.
func TestFolderSidebarHidesTotalsByDefault(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com", Name: "Me"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive", "Work"}, one, nil, 120, 30)
	fi.SetUnreadCounts(map[string]int{"INBOX": 3, "Work": 2})
	fi.SetTotalCounts(map[string]int{"INBOX": 120, "Archive": 45, "Work": 9})

	if got := sidebarRow(t, fi, "Archive"); strings.ContainsAny(got, "0123456789") {
		t.Errorf("Archive row %q, want no count", got)
	}
	if got := sidebarRow(t, fi, folderDisplayName("INBOX")); !strings.HasSuffix(strings.TrimRight(got, " │"), " 3") || strings.Contains(got, "/") {
		t.Errorf("INBOX row %q, want only its unread count 3", got)
	}
	if got := sidebarRow(t, fi, "Work"); !strings.HasSuffix(strings.TrimRight(got, " │"), " 2") || strings.Contains(got, "/") {
		t.Errorf("Work row %q, want only its unread count 2", got)
	}
}

// TestFolderSidebarShowsTotalAndUnreadCounts: with show_folder_totals on, a
// folder with unread mail shows unread/total, one with none shows its total,
// and a folder whose total is not known yet (the cached list at startup)
// keeps the bare unread count.
func TestFolderSidebarShowsTotalAndUnreadCounts(t *testing.T) {
	one := []config.Account{{ID: "a1", Email: "me@example.com", Name: "Me"}}
	fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive", "Sent", "Work"}, one, nil, 120, 30)
	fi.SetShowFolderTotals(true)
	fi.SetUnreadCounts(map[string]int{"INBOX": 3, "Work": 2})
	fi.SetTotalCounts(map[string]int{"INBOX": 120, "Archive": 45})

	if got := sidebarRow(t, fi, "Archive"); !strings.HasSuffix(strings.TrimRight(got, " │"), " 45") {
		t.Errorf("Archive row %q, want its total 45", got)
	}
	inbox := sidebarRow(t, fi, folderDisplayName("INBOX"))
	if !strings.Contains(inbox, " 3/120") {
		t.Errorf("INBOX row %q, want 3/120", inbox)
	}
	if got := sidebarRow(t, fi, "Work"); !strings.HasSuffix(strings.TrimRight(got, " │"), " 2") || strings.Contains(got, "/") {
		t.Errorf("Work row %q, want only its unread count 2", got)
	}
	if got := sidebarRow(t, fi, "Sent"); strings.ContainsAny(got, "0123456789") {
		t.Errorf("Sent row %q, want no count", got)
	}
}

// moveDestinations opens the move overlay on the email of the account and
// returns the folders it offers, in order, by choosing each in turn.
func moveDestinations(t *testing.T, fi *FolderInbox, accountID string) []string {
	t.Helper()
	var dests []string
	for i := range 20 {
		fi.closeMoveOverlay()
		selected := false
		for idx, it := range fi.inbox.list.VisibleItems() {
			if e, ok := it.(item); ok && e.accountID == accountID {
				fi.inbox.list.Select(idx)
				selected = true
				break
			}
		}
		if !selected {
			t.Fatalf("no email of account %q in the list", accountID)
		}
		fi.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
		if !fi.movingEmail {
			return nil
		}
		for range i {
			fi.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		_, cmd := fi.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		move, ok := runAll(t, cmd)[0].(MoveEmailToFolderMsg)
		if !ok || move.AccountID != accountID {
			t.Fatalf("choosing folder %d gave %#v, want a move of account %q", i, move, accountID)
		}
		if slices.Contains(dests, move.DestFolder) {
			return dests
		}
		dests = append(dests, move.DestFolder)
	}
	t.Fatal("the move overlay offers more than 20 folders")
	return nil
}

// TestMoveOverlayListsAccountFolders: on the ALL tab the move overlay offers
// the folders of the email's own account, not those of every account, and
// does not open for an account with no other folder.
func TestMoveOverlayListsAccountFolders(t *testing.T) {
	accounts := []config.Account{
		{ID: "a", Email: "a@example.com"},
		{ID: "b", Email: "b@example.com"},
		{ID: "c", Email: "c@example.com"},
	}
	emails := []fetcher.Email{
		{UID: 1, AccountID: "a", Subject: "from a", Date: time.Now()},
		{UID: 2, AccountID: "b", Subject: "from b", Date: time.Now().Add(-time.Hour)},
		{UID: 3, AccountID: "c", Subject: "from c", Date: time.Now().Add(-2 * time.Hour)},
	}
	all := []string{"INBOX", "Archive", "Projects", "Sent", "Trash"}
	fi := newLayoutFolderInbox(t, all, accounts, emails, 100, 30)
	fi.SetAccountFolders("a", []string{"Projects", "INBOX", "Archive"})
	fi.SetAccountFolders("b", []string{"INBOX", "Trash", "Sent"})
	fi.SetAccountFolders("c", []string{"INBOX"})
	if fi.inbox.currentAccountID != "" {
		t.Fatalf("not on the ALL tab: %q", fi.inbox.currentAccountID)
	}

	if got, want := moveDestinations(t, fi, "a"), []string{"Archive", "Projects"}; !slices.Equal(got, want) {
		t.Errorf("account a offers %v, want %v", got, want)
	}
	if got, want := moveDestinations(t, fi, "b"), []string{"Sent", "Trash"}; !slices.Equal(got, want) {
		t.Errorf("account b offers %v, want %v", got, want)
	}
	if got := moveDestinations(t, fi, "c"); got != nil {
		t.Errorf("account c, with no other folder, offers %v", got)
	}
}

func pressKey(t *testing.T, key string) tea.KeyPressMsg {
	t.Helper()
	press, ok := keyPressFromString(key)
	if !ok {
		t.Fatalf("%q is not a key", key)
	}
	return press
}

// switchToFolder moves the folder screen to folder the way a tab key does,
// without running the fetch it asks for.
func switchToFolder(t *testing.T, fi *FolderInbox, folder string) {
	t.Helper()
	idx := slices.Index(fi.folders, folder)
	if idx < 0 {
		t.Fatalf("folder %q is not listed in %v", folder, fi.folders)
	}
	fi.activeFolderIdx = idx
	fi.switchFolder()
}

// TestFolderInboxActionsKeepTheFolderTheyWereIssuedIn: UIDs are only unique
// per folder, and the commands run on another goroutine, so a folder switch
// that lands before one runs must not move the action to the new folder.
func TestFolderInboxActionsKeepTheFolderTheyWereIssuedIn(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	kb := config.Keybinds
	tests := []struct {
		name string
		keys []string
		want func(tea.Msg) (string, bool)
	}{
		{"delete", []string{kb.Inbox.Delete}, func(m tea.Msg) (string, bool) {
			d, ok := m.(DeleteEmailMsg)
			return d.Folder, ok
		}},
		{"archive", []string{kb.Inbox.Archive}, func(m tea.Msg) (string, bool) {
			a, ok := m.(ArchiveEmailMsg)
			return a.Folder, ok
		}},
		{"batch delete", []string{kb.Inbox.VisualMode, kb.Inbox.Delete}, func(m tea.Msg) (string, bool) {
			d, ok := m.(BatchDeleteEmailsMsg)
			return d.Folder, ok
		}},
		{"batch archive", []string{kb.Inbox.VisualMode, kb.Inbox.Archive}, func(m tea.Msg) (string, bool) {
			a, ok := m.(BatchArchiveEmailsMsg)
			return a.Folder, ok
		}},
		{"view", []string{keyEnter}, func(m tea.Msg) (string, bool) {
			v, ok := m.(ViewEmailMsg)
			return v.Folder, ok
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fi := newLayoutFolderInbox(t, []string{"INBOX", "Trash"}, accounts, layoutTestEmails(3, "a1"), 160, 30)
			var cmd tea.Cmd
			for _, key := range tt.keys {
				_, cmd = fi.Update(pressKey(t, key))
			}
			if cmd == nil {
				t.Fatalf("keys %v issued no command", tt.keys)
			}
			switchToFolder(t, fi, "Trash")
			var folder string
			var found bool
			for _, msg := range collectMsgs(cmd) {
				if f, ok := tt.want(msg); ok {
					folder, found = f, true
				}
			}
			if !found {
				t.Fatalf("keys %v did not issue the %s message", tt.keys, tt.name)
			}
			if folder != "INBOX" {
				t.Fatalf("%s carries folder %q, want INBOX, the folder it was issued in", tt.name, folder)
			}
		})
	}
}

// TestFolderInboxMoveOverlayCapturesItsSource: the move command runs on
// another goroutine, by when a later move may have overwritten the overlay
// state, so it must not read that state lazily.
func TestFolderInboxMoveOverlayCapturesItsSource(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	for _, batch := range []bool{false, true} {
		fi := newLayoutFolderInbox(t, []string{"INBOX", "Archive"}, accounts, layoutTestEmails(3, "a1"), 160, 30)
		fi.movingEmail = true
		fi.moveAccountID = "a1"
		fi.moveSourceFolder = "INBOX"
		fi.moveUID = 2
		if batch {
			fi.moveUIDs = []uint32{1, 2}
		}
		_, cmd := fi.updateMoveOverlay(tea.KeyPressMsg{Code: tea.KeyEnter})
		fi.moveAccountID, fi.moveSourceFolder, fi.moveUID = "", "", 0
		switch msg := cmd().(type) {
		case MoveEmailToFolderMsg:
			if batch || msg.UID != 2 || msg.AccountID != "a1" || msg.SourceFolder != "INBOX" {
				t.Fatalf("move = %+v, want UID 2 of a1 from INBOX", msg)
			}
		case BatchMoveEmailsMsg:
			if !batch || len(msg.UIDs) != 2 || msg.AccountID != "a1" || msg.SourceFolder != "INBOX" {
				t.Fatalf("batch move = %+v, want UIDs 1, 2 of a1 from INBOX", msg)
			}
		default:
			t.Fatalf("overlay issued %T", msg)
		}
	}
}

// TestFolderInboxPreviewActionsCarryTheirFolder: a preview left open across
// a folder switch still belongs to the folder its email came from.
func TestFolderInboxPreviewActionsCarryTheirFolder(t *testing.T) {
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}}
	emails := layoutTestEmails(3, "a1")
	for name, key := range map[string]string{"delete": config.Keybinds.Email.Delete, "archive": config.Keybinds.Email.Archive} {
		fi := newLayoutFolderInbox(t, []string{"INBOX", "Trash"}, accounts, emails, 160, 30)
		fi.OpenSplitPreview(emails[0].UID, emails[0].AccountID, nil)
		fi.Update(PreviewBodyFetchedMsg{UID: emails[0].UID, AccountID: "a1", Body: "body", BodyMIMEType: "text/plain", Folder: "INBOX"})
		if fi.previewPane == nil {
			t.Fatal("the preview did not open")
		}
		switchToFolder(t, fi, "Trash")
		_, cmd := fi.Update(pressKey(t, key))
		if cmd == nil {
			t.Fatalf("%s key in the preview issued no command", name)
		}
		var folder string
		switch msg := cmd().(type) {
		case DeleteEmailMsg:
			folder = msg.Folder
		case ArchiveEmailMsg:
			folder = msg.Folder
		default:
			t.Fatalf("%s key in the preview issued %T", name, msg)
		}
		if folder != "INBOX" {
			t.Fatalf("%s from the preview carries folder %q, want INBOX", name, folder)
		}
	}
}
