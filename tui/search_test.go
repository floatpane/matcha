package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/testhome"
)

func searchType(o *SearchOverlay, text string) {
	for _, r := range text {
		o.Update(tea.KeyPressMsg{Code: r, Text: string(r)}, MailboxInbox, "acct")
	}
}

func searchEnter(o *SearchOverlay) tea.Msg {
	cmd := o.Update(tea.KeyPressMsg{Code: tea.KeyEnter}, MailboxInbox, "acct")
	if cmd == nil {
		return nil
	}
	return cmd()
}

// TestSearchOverlayEditingQueryDiscardsOldResults: once results arrived,
// changing the query and pressing enter must run a new search instead of
// applying the results of the old query.
func TestSearchOverlayEditingQueryDiscardsOldResults(t *testing.T) {
	o := NewSearchOverlay(80, 24)
	searchType(o, "alice")
	req, ok := searchEnter(o).(SearchRequestedMsg)
	if !ok {
		t.Fatal("enter should request a search")
	}
	o.Update(SearchResultsMsg{Query: req.Query, Emails: []fetcher.Email{{Subject: "old"}}}, MailboxInbox, "acct")

	searchType(o, "x")
	got := searchEnter(o)
	if _, applied := got.(ApplySearchResultsMsg); applied {
		t.Fatal("enter after editing the query applied the old results")
	}
	next, ok := got.(SearchRequestedMsg)
	if !ok || next.Query.Raw != "alicex" {
		t.Fatalf("enter after editing should search for the new query, got %#v", got)
	}
}

// TestSearchOverlayDropsStaleResults ignores results of a search whose query
// was edited while it ran.
func TestSearchOverlayDropsStaleResults(t *testing.T) {
	o := NewSearchOverlay(80, 24)
	searchType(o, "a")
	req := searchEnter(o).(SearchRequestedMsg)
	searchType(o, "b")
	o.Update(SearchResultsMsg{Query: req.Query, Emails: []fetcher.Email{{Subject: "stale"}}}, MailboxInbox, "acct")
	if o.done {
		t.Fatal("results for an edited query must be dropped")
	}
}

// TestSearchOverlayTellsWhatItCouldNotSearch: results of the other accounts are
// still listed, but none at all must not read as "0 results".
func TestSearchOverlayTellsWhatItCouldNotSearch(t *testing.T) {
	failure := errors.New("could not search down@example.com: connection reset")
	for _, found := range []int{0, 2} {
		o := NewSearchOverlay(80, 24)
		searchType(o, "alice")
		req := searchEnter(o).(SearchRequestedMsg)
		cmd := o.Update(SearchResultsMsg{Query: req.Query, Emails: searchResultEmails(found), Err: failure}, MailboxInbox, "")
		if cmd == nil {
			t.Fatal("the failure is not told")
		}
		if note, ok := cmd().(NotifyMsg); !ok || note.Message != failure.Error() {
			t.Errorf("told %#v, want %q", note, failure)
		}
		box := ansi.Strip(o.View())
		if strings.Contains(box, "Finder 1") != (found > 0) || strings.Contains(box, "results") != (found > 0) {
			t.Errorf("box with %d results:\n%s", found, box)
		}
	}
}

// TestSearchOverlayFitsArea keeps the box inside the given width and height,
// with every result on a single truncated line.
func TestSearchOverlayFitsArea(t *testing.T) {
	const width, height = 50, 14
	o := NewSearchOverlay(width, height)
	searchType(o, "invoice")
	req := searchEnter(o).(SearchRequestedMsg)
	emails := make([]fetcher.Email, 15)
	for i := range emails {
		emails[i] = fetcher.Email{From: "Sender <s@example.com>", Subject: strings.Repeat("a very long subject ", 5)}
	}
	o.Update(SearchResultsMsg{Query: req.Query, Emails: emails}, MailboxInbox, "acct")

	lines := strings.Split(ansi.Strip(o.View()), "\n")
	if len(lines) > height {
		t.Fatalf("box is %d rows tall, area is %d", len(lines), height)
	}
	for i, line := range lines {
		if w := ansi.StringWidth(line); w > width {
			t.Fatalf("row %d is %d wide, area is %d", i, w, width)
		}
	}
	listed := false
	for _, line := range lines {
		sender, subject := strings.Index(line, "Sender"), strings.Index(line, "a very long")
		listed = listed || (sender >= 0 && subject > sender)
	}
	if !listed {
		t.Fatal("results should be listed")
	}

	// Resizing narrows the box with the area.
	o.Update(tea.WindowSizeMsg{Width: 40, Height: 10}, MailboxInbox, "acct")
	for i, line := range strings.Split(ansi.Strip(o.View()), "\n") {
		if w := ansi.StringWidth(line); w > 40 {
			t.Fatalf("after resize row %d is %d wide", i, w)
		}
	}
	if h := len(strings.Split(o.View(), "\n")); h > 10 {
		t.Fatalf("after resize the box is %d rows tall", h)
	}
}

// searchResultEmails returns n search hits of account a1, "Finder 0" on.
func searchResultEmails(n int) []fetcher.Email {
	emails := make([]fetcher.Email, n)
	for i := range emails {
		emails[i] = fetcher.Email{
			UID:       uint32(900 + i),
			AccountID: "a1",
			From:      fmt.Sprintf("Finder %d <f%d@example.com>", i, i),
			Subject:   fmt.Sprintf("Found %d", i),
			Date:      time.Now(),
		}
	}
	return emails
}

// openSearchWithResults opens the search box of an inbox, searches for query
// and delivers results for it, the way the app does.
func openSearchWithResults(t *testing.T, inbox *Inbox, query string, results []fetcher.Email) *SearchOverlay {
	t.Helper()
	inbox.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	if inbox.searchOverlay == nil {
		t.Fatal("/ did not open the search box")
	}
	for _, r := range query {
		inbox.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	_, cmd := inbox.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter did not start a search")
	}
	msg := cmd()
	req, ok := msg.(SearchRequestedMsg)
	if !ok {
		t.Fatalf("Enter produced %#v, want SearchRequestedMsg", msg)
	}
	inbox.Update(SearchResultsMsg{Query: req.Query, Emails: results})
	return inbox.searchOverlay
}

// TestSearchOverlayClickResultListsResults: a click on a result lists the
// results as Enter does, with the cursor on the clicked email; the result
// under the pointer lights up first.
func TestSearchOverlayClickResultListsResults(t *testing.T) {
	inbox := newScrollInbox(t, 30)
	o := openSearchWithResults(t, inbox, "found", searchResultEmails(4))
	content := inbox.View().Content
	row := rowOf(content, "Finder 2 ")
	if row < 0 {
		t.Fatalf("result not drawn:\n%s", ansi.Strip(content))
	}
	head, _, _ := strings.Cut(strings.Split(ansi.Strip(content), "\n")[row], "Finder 2 ")
	x := ansi.StringWidth(head)

	if !inbox.Hover(x, row) || o.hovered().result != 2 || inbox.PointerShape() != inboxHandPointer {
		t.Fatalf("hover over the result: %+v pointer %q", o.hovered(), inbox.PointerShape())
	}
	if _, cmd := inbox.Update(tea.MouseClickMsg{X: x, Y: row, Button: tea.MouseLeft}); cmd != nil {
		t.Fatal("click on a result returned a command")
	}
	if inbox.searchOverlay != nil || !inbox.searchActive || len(inbox.list.VisibleItems()) != 4 {
		t.Fatalf("click on a result: box open %v, search listed %v with %d rows",
			inbox.searchOverlay != nil, inbox.searchActive, len(inbox.list.VisibleItems()))
	}
	if selected, ok := inbox.list.SelectedItem().(item); !ok || selected.uid != 902 {
		t.Fatalf("cursor on %+v, want the clicked result 902", inbox.list.SelectedItem())
	}
}

// clickSearchResult clicks the search result drawn with text and returns
// the email the cursor is on afterwards.
func clickSearchResult(t *testing.T, inbox *Inbox, text string) item {
	t.Helper()
	content := inbox.View().Content
	row := rowOf(content, text)
	if row < 0 {
		t.Fatalf("result %q not drawn:\n%s", text, ansi.Strip(content))
	}
	head, _, _ := strings.Cut(strings.Split(ansi.Strip(content), "\n")[row], text)
	inbox.Update(tea.MouseClickMsg{X: ansi.StringWidth(head), Y: row, Button: tea.MouseLeft})
	if inbox.searchOverlay != nil || !inbox.searchActive {
		t.Fatal("the click on a result did not list the results")
	}
	selected, _ := inbox.list.SelectedItem().(item)
	return selected
}

// TestSearchOverlayClickResultInThreadOpensIt clicks a reply among the
// results of a threaded folder, which the listed results fold into its
// thread: the thread opens and the cursor lands on the reply, not on the
// row the folder's cursor left behind.
func TestSearchOverlayClickResultInThreadOpensIt(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	inbox := newScrollInbox(t, 12)
	inbox.SetDefaultThreaded(true)
	inbox.updateList()
	inbox.list.Select(6)
	base := time.Now()
	results := []fetcher.Email{
		{UID: 2, AccountID: "a1", From: "Reply Writer <r@example.com>", Subject: "Re: Topic", Date: base, MessageID: "<r2@example.com>", InReplyTo: "<t3@example.com>"},
		{UID: 3, AccountID: "a1", From: "Topic Starter <t@example.com>", Subject: "Topic", Date: base.Add(-time.Hour), MessageID: "<t3@example.com>"},
		{UID: 5, AccountID: "a1", From: "Fifth Sender <f@example.com>", Subject: "Fifth", Date: base.Add(-2 * time.Hour), MessageID: "<f5@example.com>"},
		{UID: 8, AccountID: "a1", From: "Eighth Sender <e@example.com>", Subject: "Eighth", Date: base.Add(-3 * time.Hour), MessageID: "<e8@example.com>"},
	}
	openSearchWithResults(t, inbox, "topic", results)
	if got := clickSearchResult(t, inbox, "Reply Writer"); got.uid != 2 {
		t.Fatalf("cursor on %+v, want the clicked reply 2", got)
	}
}

// TestSearchOverlayClickResultShownAsAnotherCopy clicks a result that
// another account holds too: the listed results show one copy of it (see
// dedupeEmailsForAccounts), and the cursor lands on that copy.
func TestSearchOverlayClickResultShownAsAnotherCopy(t *testing.T) {
	testhome.Use(t, t.TempDir()) // the folder's threading preference
	accounts := []config.Account{{ID: "a1", Email: "me@example.com"}, {ID: "a2", Email: "you@example.com"}}
	inbox := NewInbox(append(layoutTestEmails(6, "a1"), layoutTestEmails(6, "a2")...), accounts)
	inbox.SetSize(80, 20)
	inbox.list.Select(5)
	base := time.Now()
	shared := fetcher.Email{From: "Shared Sender <s@example.com>", Subject: "Shared", To: []string{"you@example.com"}, Date: base, MessageID: "<shared@example.com>"}
	mine, yours := shared, shared
	mine.UID, mine.AccountID = 40, "a1"
	yours.UID, yours.AccountID = 41, "a2"
	other := fetcher.Email{UID: 42, AccountID: "a1", From: "Someone Else <o@example.com>", Subject: "Other", To: []string{"me@example.com"}, Date: base.Add(-time.Hour), MessageID: "<other@example.com>"}
	openSearchWithResults(t, inbox, "shared", []fetcher.Email{mine, yours, other})
	if got := clickSearchResult(t, inbox, "Shared Sender"); got.uid != 41 || got.accountID != "a2" {
		t.Fatalf("cursor on %+v, want the copy shown, 41 of a2", got)
	}
}

// TestSearchOverlayClickOutsideDismisses: a click beside the box closes it
// and leaves the list as it was.
func TestSearchOverlayClickOutsideDismisses(t *testing.T) {
	inbox := newScrollInbox(t, 30)
	o := openSearchWithResults(t, inbox, "found", searchResultEmails(4))
	if o.contains(0, 0) {
		t.Fatal("the box covers the top-left cell")
	}
	inbox.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if inbox.searchOverlay != nil || inbox.searchActive || len(inbox.list.VisibleItems()) != 30 {
		t.Fatalf("click outside: box open %v, search listed %v", inbox.searchOverlay != nil, inbox.searchActive)
	}
}

// TestSearchOverlayScrollsResults: the wheel and the scrollbar scroll the
// results that do not fit, never the list behind the box.
func TestSearchOverlayScrollsResults(t *testing.T) {
	inbox := newScrollInbox(t, 30)
	o := openSearchWithResults(t, inbox, "found", searchResultEmails(30))
	box := o.layout()
	if box.shown == 0 || box.shown >= 30 {
		t.Fatalf("the box shows %d of 30 results", box.shown)
	}
	maxOffset := 30 - box.shown

	wheel := tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelDown}
	inbox.Update(wheel)
	if o.offset != inboxWheelRows {
		t.Fatalf("one notch scrolled the results to %d", o.offset)
	}
	content := ansi.Strip(inbox.View().Content)
	if strings.Contains(content, "Finder 0 ") || !strings.Contains(content, "Finder 3 ") {
		t.Fatalf("results after a notch:\n%s", content)
	}
	for range 20 {
		inbox.Update(wheel)
	}
	if o.offset != maxOffset || inbox.offset != 0 || inbox.list.Index() != 0 {
		t.Fatalf("results at %d (want %d), list at %d cursor %d", o.offset, maxOffset, inbox.offset, inbox.list.Index())
	}

	top, height := box.panel.ScrollTrack()
	x := box.x + box.panel.ScrollbarColumn()
	inbox.Update(tea.MouseClickMsg{X: x, Y: box.y + top, Button: tea.MouseLeft})
	if o.offset != 0 || !o.scroll.Dragging() {
		t.Fatalf("press at the top of the track: offset %d dragging %v", o.offset, o.scroll.Dragging())
	}
	inbox.Update(tea.MouseMotionMsg{X: x + 20, Y: box.y + top + height - 1, Button: tea.MouseLeft})
	if o.offset != maxOffset {
		t.Fatalf("drag to the bottom of the track scrolled the results to %d, want %d", o.offset, maxOffset)
	}
	inbox.Update(tea.MouseReleaseMsg{X: x + 20, Y: box.y + top + height - 1, Button: tea.MouseLeft})
	if o.scroll.Dragging() || inbox.searchOverlay == nil {
		t.Fatal("the release did not end the drag, or closed the box")
	}
}

// TestSearchOverlayReusesItsLayout: the search box is laid out once for all
// the frames and pointer moves between two changes, which still draw what
// is typed, and laid out again after each change it depends on: a resize,
// a search starting or ending, a different number of results, scrolling.
func TestSearchOverlayReusesItsLayout(t *testing.T) {
	inbox := newScrollInbox(t, 30)
	o := openSearchWithResults(t, inbox, "found", searchResultEmails(4))
	content := inbox.View().Content
	laid := o.laid
	row := rowOf(content, "Finder 2 ")
	if laid == nil || row < 0 {
		t.Fatalf("no layout, or result not drawn:\n%s", ansi.Strip(content))
	}
	inbox.Hover(30, row)
	inbox.View()
	inbox.Hover(31, row+1)
	inbox.View()
	if o.laid != laid {
		t.Fatal("pointer moves or frames laid the unchanged box out again")
	}

	// A narrower area, then a shorter one, each lay the box out again.
	inbox.SetSize(60, 20)
	o.View()
	if o.laid == laid || o.laid.panel.Width != 60 {
		t.Fatalf("after a resize to 60 columns the box is %d wide", o.laid.panel.Width)
	}
	laid = o.laid
	inbox.SetSize(60, 16)
	box := ansi.Strip(o.View())
	if o.laid == laid {
		t.Fatal("a resize to 16 rows kept the layout made for 20")
	}
	assertFits(t, "search box after a resize", box, 60, 16)

	// Typing drops the results, then redraws the input in a layout that
	// does not change.
	inbox.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	o.View()
	laid = o.laid
	inbox.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if box := ansi.Strip(o.View()); !strings.Contains(box, "foundqr") || o.laid != laid {
		t.Fatalf("typing relaid the box (%v) or is not drawn:\n%s", o.laid != laid, box)
	}

	// start presses Enter, which starts a search, and answer ends it with n
	// results; neither draws a frame.
	start := func() SearchRequestedMsg {
		t.Helper()
		_, cmd := inbox.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		req, ok := cmd().(SearchRequestedMsg)
		if !ok {
			t.Fatal("enter did not search again")
		}
		return req
	}
	answer := func(req SearchRequestedMsg, n int) {
		inbox.Update(SearchResultsMsg{Query: req.Query, Emails: searchResultEmails(n)})
	}
	// relaid draws the box and fails unless change laid it out again and
	// it shows want.
	relaid := func(change, want string) {
		t.Helper()
		box := ansi.Strip(o.View())
		if o.laid == laid || !strings.Contains(box, want) {
			t.Fatalf("%s did not lay the box out again (%v) or %q is not drawn:\n%s", change, o.laid == laid, want, box)
		}
		laid = o.laid
	}

	// A search starts and ends between two frames: only being done differs
	// from the last frame, and then, after typing, only being done again.
	answer(start(), 0)
	relaid("a search that found nothing", "0 results")
	inbox.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	relaid("typing", "foundqrs")
	// Only loading differs.
	req := start()
	relaid("starting a search", "Searching")
	answer(req, 4)
	relaid("its results", "Finder 3 ")
	// A new search ends between two frames: only the number of results
	// differs.
	inbox.Update(tea.KeyPressMsg{Code: 't', Text: "t"})
	answer(start(), 12)
	relaid("a search with more results", "Finder 7 ")
	if o.laid.shown <= 4 {
		t.Fatalf("12 results are shown in %d rows", o.laid.shown)
	}

	laid = o.laid
	o.scrollBy(2)
	if o.View(); o.laid == laid || o.laid.offset != 2 {
		t.Fatalf("scrolling left the layout at offset %d", o.laid.offset)
	}
}

// TestSearchOverlayColumnsStayWhileScrolling: the results' date column is
// as wide as the widest date of all the results, so scrolling a wider one
// into the box cuts no subject at another cell.
func TestSearchOverlayColumnsStayWhileScrolling(t *testing.T) {
	inbox := newScrollInbox(t, 5)
	inbox.SetDateFormat("January 2")
	inbox.SetDetailedDates(true)
	results := searchResultEmails(searchMaxResults + 5)
	for i := range results {
		results[i].Subject = fmt.Sprintf("Found %d %s", i, strings.Repeat("x", 80))
		results[i].Date = time.Date(2025, time.May, 15, 12, 0, 0, 0, time.UTC)
	}
	results[len(results)-1].Date = time.Date(2025, time.September, 15, 12, 0, 0, 0, time.UTC)
	o := openSearchWithResults(t, inbox, "found", results)

	// cut returns the cell where the subject of the row of subject is cut
	// (its ellipsis), in the box drawn now.
	cut := func(subject string) int {
		t.Helper()
		for line := range strings.SplitSeq(ansi.Strip(o.View()), "\n") {
			if strings.Contains(line, subject) {
				head, _, cut := strings.Cut(line, "…")
				if !cut {
					t.Fatalf("the row of %q is not cut:\n%s", subject, line)
				}
				return ansi.StringWidth(head)
			}
		}
		t.Fatalf("%q is not in the box", subject)
		return 0
	}
	before := cut("Found 5 ")
	o.scrollBy(5)
	if after := cut("Found 5 "); after != before {
		t.Fatalf("scrolling the later date into the box moved the cut from %d to %d", before, after)
	}
}
