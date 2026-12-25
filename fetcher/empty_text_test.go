package fetcher

import (
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.mozilla.org/pkcs7"
)

// TestFetchEmailBodyTellsNoTextFromAMissingOne: an email without a text opens
// at once, but a text that the server lists and does not send is asked for
// again, and never taken for an empty one.
func TestFetchEmailBodyTellsNoTextFromAMissingOne(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    int      // of the text as listed
		texts   []string // what the fetches of the text get, the last one from then on
		want    string
		err     error
		fetches int
	}{
		{name: "empty", texts: []string{`BODY[1] ""`}, fetches: 1},
		{name: "empty, sent as NIL", texts: []string{"BODY[1] NIL"}, fetches: 2},
		{name: "sent when asked again", size: 5, texts: []string{"BODY[1] NIL", `BODY[1] "hello"`}, want: "hello", fetches: 2},
		{name: "never sent", size: 5, texts: []string{`BODY[1] ""`}, err: errTextNotSent, fetches: 3},
		{name: "message gone", size: 5, texts: []string{""}, err: errTextNotSent, fetches: 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fetches := 0
			account := startMoveIMAPServer(t, &moveServer{fetch: func(cmd string) []string {
				if strings.Contains(cmd, "BODYSTRUCTURE") {
					return []string{fmt.Sprintf(`* 3 FETCH (UID 7 BODYSTRUCTURE ("TEXT" "PLAIN" ("CHARSET" "utf-8") NIL NIL "7BIT" %d 1))`, tc.size)} //nolint:dupword
				}
				text := tc.texts[min(fetches, len(tc.texts)-1)]
				fetches++
				if text == "" {
					return []string{}
				}
				return []string{fmt.Sprintf("* 3 FETCH (UID 7 %s)", text)}
			}})
			body, _, _, err := FetchEmailBodyFromMailbox(account, "INBOX", 7)
			if body != tc.want || !errors.Is(err, tc.err) {
				t.Errorf("got %q, %v; want %q, %v", body, err, tc.want, tc.err)
			}
			if fetches != tc.fetches {
				t.Errorf("asked for the text %d times, want %d", fetches, tc.fetches)
			}
		})
	}
}

// TestFetchSignedEmailWithoutText opens an S/MIME message that carries an
// empty text inside the signature.
func TestFetchSignedEmailWithoutText(t *testing.T) {
	signed, err := pkcs7.NewSignedData([]byte("Content-Type: text/plain\r\n\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	cert := newTestTLSCertificate(t)
	signer, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := signed.AddSigner(signer, cert.PrivateKey, pkcs7.SignerInfoConfig{}); err != nil {
		t.Fatal(err)
	}
	der, err := signed.Finish()
	if err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(der)
	account := startMoveIMAPServer(t, &moveServer{fetch: func(cmd string) []string {
		switch {
		case strings.Contains(cmd, "BODYSTRUCTURE"):
			return []string{fmt.Sprintf(`* 3 FETCH (UID 7 BODYSTRUCTURE ("APPLICATION" "PKCS7-MIME" ("NAME" "smime.p7m") NIL NIL "BASE64" %d))`, len(data))} //nolint:dupword
		case !strings.Contains(cmd, "[1]"):
			t.Errorf("asked for a part the message does not have: %s", cmd)
		}
		return []string{fmt.Sprintf("* 3 FETCH (UID 7 BODY[1] {%d}\r\n%s)", len(data), data)}
	}})
	body, _, atts, err := FetchEmailBodyFromMailbox(account, "INBOX", 7)
	if err != nil || body != "" || len(atts) != 1 || !atts[0].IsSMIMESignature {
		t.Errorf("got %q, %+v, %v; want no text and the signature", body, atts, err)
	}
}
