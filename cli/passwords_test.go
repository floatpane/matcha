package cli

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/internal/testhome"
)

// serveSMTP refuses every login and sends its password to logins.
func serveSMTP(ln net.Listener, logins chan<- string) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		fmt.Fprint(conn, "220 test\r\n")
		for lines := bufio.NewScanner(conn); lines.Scan(); {
			login, ok := strings.CutPrefix(lines.Text(), "AUTH PLAIN ")
			if !ok {
				fmt.Fprint(conn, "250-test\r\n250 AUTH PLAIN\r\n")
				continue
			}
			plain, _ := base64.StdEncoding.DecodeString(login)
			logins <- string(plain[bytes.LastIndexByte(plain, 0)+1:])
			fmt.Fprint(conn, "535 wrong password\r\n")
		}
		conn.Close()
	}
}

// commandsLoadConfig is what the commands use, whatever other tests have put
// in its place since.
var commandsLoadConfig = configLoadConfig

// Every command used to look up the passwords of all accounts, which could
// take a second each or ask for a passphrase.
func TestCommandsLookUpOnlyThePasswordsTheyNeed(t *testing.T) {
	testhome.Use(t, t.TempDir())
	keyring.MockInit()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "file"), []byte("text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"add", "."},
		{"-c", "user.name=Me", "-c", "user.email=me@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "test"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Chdir(t.TempDir()) // each pass_cmd adds its account to the file "ran" here

	logins := make(chan string, 8)
	smtp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer smtp.Close()
	go serveSMTP(smtp, logins)
	jmap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logins <- strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer jmap.Close()

	if err := config.SaveConfig(&config.Config{DisableDaemon: true, Accounts: []config.Account{
		{ID: "first", Email: "first@example.com", PassCmd: "echo first >> ran; echo wrong"},
		{ID: "jmap", Email: "jmap@example.com", Protocol: "jmap", JMAPEndpoint: jmap.URL, PassCmd: "echo jmap >> ran; echo token"},
		{ID: "smtp", Email: "smtp@example.com", ServiceProvider: "custom", SMTPServer: "127.0.0.1",
			SMTPPort: smtp.Addr().(*net.TCPAddr).Port, Password: "wrong", SMTPPassword: "right"},
	}}); err != nil {
		t.Fatal(err)
	}

	direct, out := NewServiceFunc, Out
	t.Cleanup(func() { NewServiceFunc, Out = direct, out })
	configLoadConfig, Out = commandsLoadConfig, io.Discard

	for _, tc := range []struct {
		name  string
		run   func(t *testing.T)
		login string // the password the server got
		ran   string
	}{
		{"list", func(*testing.T) { _ = RunList([]string{"--from", "jmap@example.com"}) }, "token", "jmap\n"},
		{"list through the daemon", func(t *testing.T) {
			NewServiceFunc = func(*config.Config, bool) daemonclient.Service { return &mockListService{} }
			defer func() { NewServiceFunc = direct }()
			if err := RunList([]string{"--from", "jmap@example.com"}); err != nil {
				t.Fatal(err)
			}
		}, "", ""},
		{"send", func(*testing.T) {
			send.RunSendCLI([]string{"--from", "smtp@example.com", "--to", "you@example.com", "--subject", "Hi"}, func(int) {})
		}, "right", ""},
		{"send-patch", func(*testing.T) {
			_ = RunSendPatch([]string{"--from", "smtp@example.com", "--to", "you@example.com", "--repo", repo, "--range", "HEAD"})
		}, "right", ""},
		{"a service that sends", func(t *testing.T) {
			cfg, err := config.LoadConfigWithoutPasswords()
			if err != nil {
				t.Fatal(err)
			}
			svc := daemonclient.NewCLIClient(cfg, false)
			defer svc.Close()
			_, _ = svc.QueueEmail("smtp", []string{"you@example.com"}, nil, nil, "Hi", "", "", nil, nil, "", nil, false, false, false, false, 0, nil, "")
		}, "right", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
			login := ""
			select {
			case login = <-logins:
			default:
			}
			if login != tc.login {
				t.Errorf("logged in with password %q, want %q", login, tc.login)
			}
			ran, err := os.ReadFile("ran")
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			if string(ran) != tc.ran {
				t.Errorf("ran pass_cmd of %q, want %q", ran, tc.ran)
			}
			_ = os.Remove("ran")
		})
	}
}
