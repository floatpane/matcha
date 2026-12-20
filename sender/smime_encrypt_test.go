package sender

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"math/big"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/floatpane/matcha/config"
	"go.mozilla.org/pkcs7"
)

const smimeTestEmail = "me@example.com"

func newSMIMETestAccount(t *testing.T) (*config.Account, *x509.Certificate, *rsa.PrivateKey) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:   big.NewInt(1),
		Subject:        pkix.Name{CommonName: "Test"},
		EmailAddresses: []string{smimeTestEmail},
		NotBefore:      time.Now().Add(-time.Hour),
		NotAfter:       time.Now().Add(time.Hour),
		KeyUsage:       x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}

	return &config.Account{Email: smimeTestEmail, SMIMECert: certPath, SMIMEKey: keyPath}, cert, key
}

func decryptSMIMEMessage(t *testing.T, raw []byte, cert *x509.Certificate, key *rsa.PrivateKey) string {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	if ct := m.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/pkcs7-mime") {
		t.Fatalf("unexpected Content-Type %q", ct)
	}
	b64, err := io.ReadAll(m.Body)
	if err != nil {
		t.Fatal(err)
	}
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(b64)), ""))
	if err != nil {
		t.Fatalf("decode smime.p7m: %v", err)
	}
	p7, err := pkcs7.Parse(der)
	if err != nil {
		t.Fatalf("parse pkcs7: %v", err)
	}
	plain, err := p7.Decrypt(cert, key)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	return string(plain)
}

func TestBuildEmail_SMIMEEncryptOnlyMultipart(t *testing.T) {
	acct, cert, key := newSMIMETestAccount(t)

	raw, err := BuildEmail(acct, []string{smimeTestEmail}, nil, nil, "subj",
		"**bold** text", "<p><strong>bold</strong> text</p>", nil,
		map[string][]byte{"report.txt": []byte("attachment data")}, "", nil,
		false, true, false, false)
	if err != nil {
		t.Fatal(err)
	}

	got := decryptSMIMEMessage(t, raw, cert, key)
	for _, want := range []string{"multipart/mixed", "bold", `filename="report.txt"`} {
		if !strings.Contains(got, want) {
			t.Errorf("decrypted entity missing %q:\n%s", want, got)
		}
	}
}

func TestBuildEmail_SMIMEEncryptOnlyPlaintext(t *testing.T) {
	acct, cert, key := newSMIMETestAccount(t)

	raw, err := BuildEmail(acct, []string{smimeTestEmail}, nil, nil, "subj",
		"just plain words", "", nil, nil, "", nil, false, true, false, false)
	if err != nil {
		t.Fatal(err)
	}

	got := decryptSMIMEMessage(t, raw, cert, key)
	if !strings.Contains(got, "text/plain") || !strings.Contains(got, "just plain words") {
		t.Errorf("decrypted plaintext entity unexpected:\n%s", got)
	}
}

func TestBuildEmail_SMIMESignEncryptMultipart(t *testing.T) {
	acct, cert, key := newSMIMETestAccount(t)

	raw, err := BuildEmail(acct, []string{smimeTestEmail}, nil, nil, "subj",
		"**bold** text", "<p><strong>bold</strong> text</p>", nil,
		map[string][]byte{"report.txt": []byte("attachment data")}, "", nil,
		true, true, false, false)
	if err != nil {
		t.Fatal(err)
	}

	got := decryptSMIMEMessage(t, raw, cert, key)
	for _, want := range []string{"multipart/signed", "bold", `filename="report.txt"`} {
		if !strings.Contains(got, want) {
			t.Errorf("decrypted entity missing %q:\n%s", want, got)
		}
	}
}

// TestBuildEmail_SMIMEEncryptWithPGPSignStaysEncrypted: PGP-signing an
// S/MIME-encrypted email must sign the encrypted message, never the
// plaintext it was built from.
func TestBuildEmail_SMIMEEncryptWithPGPSignStaysEncrypted(t *testing.T) {
	acct, _, _ := newSMIMETestAccount(t)
	entity, err := openpgp.NewEntity("Test", "", smimeTestEmail, nil)
	if err != nil {
		t.Fatal(err)
	}
	var key bytes.Buffer
	w, err := armor.Encode(&key, openpgp.PrivateKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := entity.SerializePrivate(w, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	acct.PGPPrivateKey = filepath.Join(t.TempDir(), "key.asc")
	if err := os.WriteFile(acct.PGPPrivateKey, key.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string]string{"multipart": "**secret** words", "plaintext": "secret words"} {
		raw, err := BuildEmail(acct, []string{smimeTestEmail}, nil, nil, "subj", body, "", nil, nil, "", nil, false, true, true, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(string(raw), "secret") {
			t.Errorf("%s: the body was sent in clear:\n%s", name, raw)
		}
		if !strings.Contains(string(raw), "application/pkcs7-mime") || !strings.Contains(string(raw), "Subject: subj") {
			t.Errorf("%s: the S/MIME envelope or the headers are missing:\n%s", name, raw)
		}
	}
}
