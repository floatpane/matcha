package jmap

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	jmapclient "git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
	"git.sr.ht/~rockorager/go-jmap/mail/mailbox"

	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

// fakeServer is a JMAP server that, like real ones, limits what one call
// returns.
type fakeServer struct {
	url       string
	maxGet    int
	maxQuery  int
	mailboxes []*mailbox.Mailbox
	emails    []*email.Email // newest first

	ignorePosition bool
	fail           bool   // every method fails
	refuse         string // every change is refused with this error
	sets           []email.Set
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	s := &fakeServer{
		maxGet:   500,
		maxQuery: 500,
		mailboxes: []*mailbox.Mailbox{
			{ID: "inbox", Name: "Inbox", Role: mailbox.RoleInbox, UnreadEmails: 7},
			{ID: "archive", Name: "Archive", Role: mailbox.RoleArchive},
			{ID: "trash", Name: "Trash", Role: mailbox.RoleTrash},
			{ID: "work", Name: "Work"},
			{ID: "work-archive", Name: "Archive", ParentID: "work"},
		},
	}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *fakeServer) provider(t *testing.T) *Provider {
	t.Helper()
	p, err := New(&config.Account{ID: "acct", Email: "me@example.com", Password: "token", JMAPEndpoint: s.url + "/session"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

// add stores an email in the given mailboxes; its subject is its ID.
func (s *fakeServer) add(id jmapclient.ID, mailboxes ...jmapclient.ID) *email.Email {
	eml := &email.Email{ID: id, Subject: string(id), MailboxIDs: map[jmapclient.ID]bool{}}
	for _, m := range mailboxes {
		eml.MailboxIDs[m] = true
	}
	s.emails = append(s.emails, eml)
	return eml
}

func (s *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/session" {
		fmt.Fprintf(w, `{"capabilities": {"urn:ietf:params:jmap:core": {"maxObjectsInGet": %d}, "urn:ietf:params:jmap:mail": {}},
			"primaryAccounts": {"urn:ietf:params:jmap:mail": "a"}, "apiUrl": "%s/api"}`, s.maxGet, s.url)
		return
	}

	var req struct {
		MethodCalls [][3]json.RawMessage
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp := jmapclient.Response{SessionState: "s"}
	var queried []jmapclient.ID
	for _, call := range req.MethodCalls {
		inv := &jmapclient.Invocation{}
		_ = json.Unmarshal(call[0], &inv.Name)
		_ = json.Unmarshal(call[2], &inv.CallID)
		switch {
		case s.fail:
			inv.Args = &jmapclient.MethodError{Type: "serverUnavailable"}
		case inv.Name == "Mailbox/get":
			inv.Args = &mailbox.GetResponse{List: s.mailboxes}
		case inv.Name == "Email/query":
			result := s.query(call[1])
			queried = result.IDs
			inv.Args = result
		case inv.Name == "Email/get":
			inv.Args = s.get(call[1], queried)
		case inv.Name == "Email/set":
			inv.Args = s.set(call[1])
		}
		if _, failed := inv.Args.(*jmapclient.MethodError); failed {
			inv.Name = "error"
		}
		resp.Responses = append(resp.Responses, inv)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *fakeServer) query(raw json.RawMessage) *email.QueryResponse {
	var args struct {
		Filter          struct{ InMailbox jmapclient.ID }
		Position, Limit int
	}
	_ = json.Unmarshal(raw, &args)
	if s.ignorePosition {
		args.Position = 0
	}
	result := &email.QueryResponse{Position: uint64(args.Position)}
	for _, eml := range s.emails {
		if eml.MailboxIDs[args.Filter.InMailbox] {
			result.IDs = append(result.IDs, eml.ID)
		}
	}
	if args.Limit == 0 || args.Limit > s.maxQuery {
		args.Limit = s.maxQuery
		result.Limit = uint64(s.maxQuery)
	}
	result.IDs = result.IDs[min(args.Position, len(result.IDs)):]
	result.IDs = result.IDs[:min(args.Limit, len(result.IDs))]
	return result
}

// get returns only the requested properties. Without IDs it takes those of the
// query in the same request, as a result reference asks for.
func (s *fakeServer) get(raw json.RawMessage, queried []jmapclient.ID) any {
	var args struct {
		IDs        []jmapclient.ID
		Properties []string
	}
	_ = json.Unmarshal(raw, &args)
	if args.IDs == nil {
		args.IDs = queried
	}
	if len(args.IDs) > s.maxGet {
		return &jmapclient.MethodError{Type: "requestTooLarge"}
	}
	list := []map[string]any{}
	for _, eml := range s.emails {
		if !slices.Contains(args.IDs, eml.ID) {
			continue
		}
		data, _ := json.Marshal(eml)
		var properties map[string]any
		_ = json.Unmarshal(data, &properties)
		maps.DeleteFunc(properties, func(name string, _ any) bool {
			return name != "id" && !slices.Contains(args.Properties, name)
		})
		list = append(list, properties)
	}
	return map[string]any{"list": list}
}

func (s *fakeServer) set(raw json.RawMessage) *email.SetResponse {
	var args email.Set
	_ = json.Unmarshal(raw, &args)
	s.sets = append(s.sets, args)
	result := &email.SetResponse{}
	if s.refuse != "" {
		reason := "some reason"
		refused := &jmapclient.SetError{Type: s.refuse, Description: &reason}
		result.NotUpdated = map[jmapclient.ID]*jmapclient.SetError{}
		result.NotDestroyed = map[jmapclient.ID]*jmapclient.SetError{}
		for id := range args.Update {
			result.NotUpdated[id] = refused
		}
		for _, id := range args.Destroy {
			result.NotDestroyed[id] = refused
		}
	}
	return result
}

func subjects(emails []backend.Email) []string {
	out := make([]string, 0, len(emails))
	for _, e := range emails {
		out = append(out, e.Subject)
	}
	return out
}

func TestLargeFolderIsFetchedInPages(t *testing.T) {
	s := newFakeServer(t)
	s.maxGet, s.maxQuery = 2, 3
	all := make([]string, 9)
	for i := range all {
		id := fmt.Sprintf("M%d", i)
		eml := s.add(jmapclient.ID(id), "inbox")
		eml.TextBody = []*email.BodyPart{{PartID: "1", Type: "text/plain"}}
		eml.BodyValues = map[string]*email.BodyValue{"1": {Value: "text of " + id}}
		all[i] = id
	}
	p := s.provider(t)

	for _, tt := range []struct {
		limit, offset uint32
		want          []string
	}{
		{0, 0, all},
		{5, 0, all[:5]},
		{5, 2, all[2:7]},
		{5, 7, all[7:]},
	} {
		emails, err := p.FetchEmails(context.Background(), "INBOX", tt.limit, tt.offset)
		if err != nil || !slices.Equal(subjects(emails), tt.want) {
			t.Errorf("FetchEmails(limit %d, offset %d) = %v, %v; want %v", tt.limit, tt.offset, subjects(emails), err, tt.want)
		}
	}
	found, err := p.Search(context.Background(), "INBOX", backend.SearchQuery{Limit: 4})
	if err != nil || !slices.Equal(subjects(found), all[:4]) {
		t.Errorf("Search(limit 4) = %v, %v; want %v", subjects(found), err, all[:4])
	}

	// A new provider has not listed the folder and looks the ID up.
	body, _, _, err := s.provider(t).FetchEmailBody(context.Background(), "INBOX", jmapIDToUID("M8"))
	if err != nil || body != "text of M8" {
		t.Errorf("opening the oldest email = %q, %v", body, err)
	}
}

func TestServerThatIgnoresThePositionIsNotAskedForever(t *testing.T) {
	s := newFakeServer(t)
	s.maxQuery, s.ignorePosition = 2, true
	for i := range 3 {
		s.add(jmapclient.ID(fmt.Sprintf("M%d", i)), "inbox")
	}
	if emails, err := s.provider(t).FetchEmails(context.Background(), "INBOX", 0, 0); err == nil {
		t.Errorf("FetchEmails = %v without an error", subjects(emails))
	}
}

func TestRefusedChangesAreReported(t *testing.T) {
	s := newFakeServer(t)
	s.add("M1", "inbox")
	s.add("M2", "trash")
	p := s.provider(t)
	ctx, uids := context.Background(), []uint32{jmapIDToUID("M1")}
	for name, change := range map[string]func() error{
		"MarkAsRead":      func() error { return p.MarkAsRead(ctx, "INBOX", uids) },
		"MarkAsUnread":    func() error { return p.MarkAsUnread(ctx, "INBOX", uids) },
		"DeleteEmails":    func() error { return p.DeleteEmails(ctx, "INBOX", uids) },
		"delete in Trash": func() error { return p.DeleteEmails(ctx, "Trash", []uint32{jmapIDToUID("M2")}) },
		"ArchiveEmails":   func() error { return p.ArchiveEmails(ctx, "INBOX", uids) },
		"MoveEmails":      func() error { return p.MoveEmails(ctx, uids, "INBOX", "Work") },
	} {
		s.refuse = "forbidden"
		if err := change(); err == nil || !strings.Contains(err.Error(), "server refused the change: forbidden: some reason") {
			t.Errorf("%s of a refused change = %v, want the reason", name, err)
		}
		// Another program deleted it already; the rest of a batch goes on.
		s.refuse = "notFound"
		if err := change(); err != nil {
			t.Errorf("%s of an email that is gone = %v, want no error", name, err)
		}
	}
}

func TestFailedRequestsAreReported(t *testing.T) {
	s := newFakeServer(t)
	s.add("M1", "inbox")
	p := s.provider(t)
	s.fail = true
	if emails, err := p.FetchEmails(context.Background(), "INBOX", 0, 0); err == nil {
		t.Errorf("FetchEmails = %v without an error", emails)
	}
	if folders, err := p.FetchFolders(context.Background()); err == nil {
		t.Errorf("FetchFolders = %v without an error", folders)
	}
}

func TestDeleteInTrash(t *testing.T) {
	s := newFakeServer(t)
	s.add("only-in-trash", "trash")
	s.add("also-in-work", "trash", "work")
	restored := s.add("restored", "trash")
	s.add("in-inbox", "inbox")
	p := s.provider(t)
	if _, err := p.FetchEmails(context.Background(), "Trash", 0, 0); err != nil {
		t.Fatal(err)
	}
	// Another program takes it out of the trash after it was listed.
	restored.MailboxIDs = map[jmapclient.ID]bool{"inbox": true}

	for _, tt := range []struct {
		folder string
		id     jmapclient.ID
		want   email.Set
	}{
		{"Trash", "only-in-trash", email.Set{Destroy: []jmapclient.ID{"only-in-trash"}}},
		{"Trash", "also-in-work", email.Set{Update: map[jmapclient.ID]jmapclient.Patch{"also-in-work": {"mailboxIds/trash": nil}}}},
		{"Trash", "restored", email.Set{Update: map[jmapclient.ID]jmapclient.Patch{"restored": {"mailboxIds/trash": nil}}}},
		{"INBOX", "in-inbox", email.Set{Update: map[jmapclient.ID]jmapclient.Patch{"in-inbox": {"mailboxIds": map[string]any{"trash": true}}}}},
	} {
		s.sets = nil
		if err := p.DeleteEmails(context.Background(), tt.folder, []uint32{jmapIDToUID(tt.id)}); err != nil {
			t.Fatalf("deleting %s: %v", tt.id, err)
		}
		tt.want.Account = "a"
		if len(s.sets) != 1 || !reflect.DeepEqual(s.sets[0], tt.want) {
			t.Errorf("deleting %s sent %+v, want %+v", tt.id, s.sets, tt.want)
		}
	}
}

func TestNestedFoldersHaveTheirOwnNames(t *testing.T) {
	s := newFakeServer(t)
	s.add("M1", "archive")
	s.add("M2", "work-archive")
	p := s.provider(t)

	folders, err := p.FetchFolders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []backend.Folder{
		{Name: "INBOX", Delimiter: "/", Unread: 7},
		{Name: "Archive", Delimiter: "/"},
		{Name: "Trash", Delimiter: "/"},
		{Name: "Work", Delimiter: "/"},
		{Name: "Work/Archive", Delimiter: "/"},
	}
	if !reflect.DeepEqual(folders, want) {
		t.Errorf("FetchFolders = %+v, want %+v", folders, want)
	}
	for folder, want := range map[string]string{"Archive": "M1", "Work/Archive": "M2"} {
		emails, err := p.FetchEmails(context.Background(), folder, 0, 0)
		if err != nil || !slices.Equal(subjects(emails), []string{want}) {
			t.Errorf("%s holds %v, %v; want %s", folder, subjects(emails), err, want)
		}
	}
}

func TestFetchEmailBodyReportsTheTypeOfTheText(t *testing.T) {
	s := newFakeServer(t)
	plain := &email.BodyPart{PartID: "1", Type: "text/plain"}
	html := &email.BodyPart{PartID: "2", Type: "text/html"}
	values := map[string]*email.BodyValue{"1": {Value: "Hi,\n\nline two\n"}, "2": {Value: "<p>Hi</p>"}}
	// Without an HTML version, htmlBody lists the plain text (RFC 8621, 4.1.4).
	eml := s.add("plain", "inbox")
	eml.HTMLBody, eml.TextBody, eml.BodyValues = []*email.BodyPart{plain}, []*email.BodyPart{plain}, values
	eml = s.add("html", "inbox")
	eml.HTMLBody, eml.TextBody, eml.BodyValues = []*email.BodyPart{html}, []*email.BodyPart{plain}, values
	p := s.provider(t)

	for id, want := range map[jmapclient.ID][2]string{
		"plain": {"Hi,\n\nline two\n", "text/plain"},
		"html":  {"<p>Hi</p>", "text/html"},
	} {
		body, mimeType, _, err := p.FetchEmailBody(context.Background(), "INBOX", jmapIDToUID(id))
		if err != nil || body != want[0] || mimeType != want[1] {
			t.Errorf("%s = %q as %q, %v; want %q", id, body, mimeType, err, want)
		}
	}
}

func TestRecipientsIncludeCc(t *testing.T) {
	s := newFakeServer(t)
	eml := s.add("M1", "inbox")
	eml.To = []*mail.Address{{Email: "me@example.com"}}
	eml.CC = []*mail.Address{{Name: "Colleague", Email: "colleague@example.com"}}

	emails, err := s.provider(t).FetchEmails(context.Background(), "INBOX", 0, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("FetchEmails = %+v, %v; want one email", emails, err)
	}
	if want := []string{"me@example.com", "colleague@example.com"}; !slices.Equal(emails[0].To, want) {
		t.Errorf("To = %v, want %v", emails[0].To, want)
	}
}
