package jmap

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	jmapclient "git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/sender"
)

// submissionServer is a JMAP server that takes emails to send.
type submissionServer struct {
	url    string
	refuse bool

	uploaded   []byte
	imported   email.Import
	submission emailsubmission.Set
	change     email.Set
}

func newSubmissionServer(t *testing.T) *submissionServer {
	t.Helper()
	s := &submissionServer{}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *submissionServer) account() *config.Account {
	return &config.Account{Protocol: "jmap", Email: "me@example.com", Password: "token", JMAPEndpoint: s.url + "/session"}
}

func (s *submissionServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/session":
		fmt.Fprintf(w, `{"capabilities": {"urn:ietf:params:jmap:core": {}, "urn:ietf:params:jmap:mail": {}, "urn:ietf:params:jmap:submission": {}},
			"primaryAccounts": {"urn:ietf:params:jmap:mail": "a"}, "apiUrl": "%s/api", "uploadUrl": "%s/upload/{accountId}"}`, s.url, s.url)
	case "/upload/a":
		s.uploaded, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated) // as Cyrus answers
		fmt.Fprint(w, `{"accountId": "a", "blobId": "blob"}`)
	case "/api":
		var req struct{ MethodCalls [][3]json.RawMessage }
		_ = json.NewDecoder(r.Body).Decode(&req)
		answers := make([]string, len(req.MethodCalls))
		for i, call := range req.MethodCalls {
			name, args := s.answer(strings.Trim(string(call[0]), `"`), call[1])
			answers[i] = fmt.Sprintf(`["%s", %s, %s]`, name, args, call[2])
		}
		fmt.Fprintf(w, `{"methodResponses": [%s], "sessionState": "s"}`, strings.Join(answers, ","))
	default:
		http.NotFound(w, r)
	}
}

func (s *submissionServer) answer(method string, args json.RawMessage) (name, answer string) {
	switch method {
	case "Mailbox/get":
		answer = `{"list": [{"id": "inbox", "name": "Inbox", "role": "inbox"}, {"id": "drafts", "name": "Drafts", "role": "drafts"}, {"id": "sent", "name": "Sent", "role": "sent"}]}`
	case "Identity/get":
		answer = `{"list": [{"id": "all", "email": "*@mine.example"}, {"id": "me", "email": "Me@example.com"}]}`
	case "Email/import":
		_ = json.Unmarshal(args, &s.imported)
		answer = `{"created": {"email": {"id": "e1"}}}`
	case "EmailSubmission/set":
		_ = json.Unmarshal(args, &s.submission)
		answer = `{"created": {"submission": {"id": "s1"}}}`
		if s.refuse {
			answer = `{"notCreated": {"submission": {"type": "forbiddenFrom", "description": "not your address"}}}`
		}
	case "Email/set":
		_ = json.Unmarshal(args, &s.change)
		answer = `{"destroyed": ["e1"]}`
	default:
		return "error", `{"type": "unknownMethod"}`
	}
	return method, answer
}

func send(account *config.Account) ([]byte, error) {
	return sender.SendEmail(account, []string{"Bob <bob@example.com>"}, []string{"carol@example.com"}, []string{"secret@example.com"},
		"Hi", "Hello", "", nil, map[string][]byte{"report.pdf": []byte("data")}, "", nil, false, false, false, false)
}

func TestSendEmailSubmitsThroughJMAP(t *testing.T) {
	srv := newSubmissionServer(t)
	raw, err := send(srv.account())
	if err != nil {
		t.Fatal(err)
	}
	if string(srv.uploaded) != string(raw) || !strings.Contains(string(raw), "report.pdf") {
		t.Errorf("the server got a different message than was built:\n%s", srv.uploaded)
	}
	if strings.Contains(string(raw), "secret@") {
		t.Error("the message names the Bcc recipient")
	}

	if got := srv.imported.Emails["email"]; got == nil || got.BlobID != "blob" || !got.MailboxIDs["drafts"] || !got.Keywords["$draft"] {
		t.Errorf("imported %+v, want the uploaded blob as a draft", got)
	}
	want := &emailsubmission.EmailSubmission{
		IdentityID: "me",
		EmailID:    "#email",
		Envelope: &emailsubmission.Envelope{
			MailFrom: &emailsubmission.Address{Email: "me@example.com"},
			RcptTo:   []*emailsubmission.Address{{Email: "bob@example.com"}, {Email: "carol@example.com"}, {Email: "secret@example.com"}},
		},
	}
	if got := srv.submission.Create["submission"]; !reflect.DeepEqual(got, want) {
		t.Errorf("submitted %+v, want %+v", got, want)
	}
	filed := jmapclient.Patch{"mailboxIds": map[string]any{"sent": true}, "keywords/$draft": nil}
	if got := srv.submission.OnSuccessUpdateEmail["#submission"]; !reflect.DeepEqual(got, filed) {
		t.Errorf("once sent, the email is changed by %v, want %v", got, filed)
	}
}

func TestSendEmailReportsWhatTheJMAPServerRefuses(t *testing.T) {
	srv := newSubmissionServer(t)
	srv.refuse = true
	if _, err := send(srv.account()); err == nil || !strings.Contains(err.Error(), "forbiddenFrom: not your address") {
		t.Errorf("err = %v, want the server's reason", err)
	}
	if !slices.Equal(srv.change.Destroy, []jmapclient.ID{"e1"}) {
		t.Errorf("destroyed %v; the unsent copy must not stay in Drafts", srv.change.Destroy)
	}
}

func TestSendEmailPicksTheJMAPIdentityOfTheSender(t *testing.T) {
	srv := newSubmissionServer(t)
	account := srv.account()
	account.SendAsEmail = "Shop <shop@mine.example>"
	if _, err := send(account); err != nil {
		t.Fatal(err)
	}
	if got := srv.submission.Create["submission"]; got.IdentityID != "all" || got.Envelope.MailFrom.Email != "shop@mine.example" {
		t.Errorf("sent as %s from %s, want the identity of the domain", got.IdentityID, got.Envelope.MailFrom.Email)
	}

	account.SendAsEmail = "someone@else.example"
	srv.uploaded = nil
	if _, err := send(account); err == nil || !strings.Contains(err.Error(), "someone@else.example") {
		t.Errorf("err = %v, want one naming the address", err)
	}
	if srv.uploaded != nil {
		t.Error("the email was uploaded all the same")
	}
}
