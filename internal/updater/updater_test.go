package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestIsRC(t *testing.T) {
	cases := []struct {
		v    string
		want bool
	}{
		{"v1.0.0-rc1", true},
		{"1.0.0-rc2", true},
		{"v1.0.0", false},
		{"v0.9.0-rc1", false},
		{"v1.0.0-rc1-foo", true},
		{"dev", false},
	}
	for _, tc := range cases {
		if got := isRC(tc.v); got != tc.want {
			t.Errorf("isRC(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

func TestRCNumber(t *testing.T) {
	cases := []struct {
		v    string
		want int
	}{
		{"v1.0.0-rc1", 1},
		{"1.0.0-rc12", 12},
		{"v1.0.0-rc0", 0},
		{"v1.0.0-rcfoo", 0},
		{"v1.0.0", 0},
	}
	for _, tc := range cases {
		if got := rcNumber(tc.v); got != tc.want {
			t.Errorf("rcNumber(%q) = %d, want %d", tc.v, got, tc.want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, installed string
		want              bool
	}{
		{"v1.0.0-rc2", "v1.0.0-rc1", true},
		{"v1.0.0-rc1", "v1.0.0-rc2", false},
		{"v1.0.0-rc1", "v1.0.0-rc1", false},
		{"1.0.0-rc1", "1.0.0-rc2", false},
		{"1.0.0-rc2", "1.0.0-rc1", true},
		{"v1.0.0", "v1.0.0-rc3", true},
		{"v1.0.0-rc3", "v1.0.0", false},
		{"v1.0.1", "v1.0.0", true},
		{"v1.0.0", "v1.0.1", false},
		{"v2.0.0", "v1.0.0-rc3", true},
		{"dev", "v1.0.0-rc3", false},
	}
	for _, tc := range cases {
		if got := isNewer(tc.latest, tc.installed); got != tc.want {
			t.Errorf("isNewer(%q, %q) = %v, want %v", tc.latest, tc.installed, got, tc.want)
		}
	}
}

func TestSemverLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.0.0-rc1", "1.0.0", true},
		{"1.0.0", "1.0.0-rc1", false},
		{"1.0.0", "1.0.1", true},
		{"1.0.1", "1.0.0", false},
		{"1.0.0-rc1", "1.0.0-rc2", true},
		{"1.0.0-rc2", "1.0.0-rc1", false},
		{"1.0.0", "1.0.0", false},
		{"2.0.0", "10.0.0", true},
	}
	for _, tc := range cases {
		if got := semverLess(tc.a, tc.b); got != tc.want {
			t.Errorf("semverLess(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSplitPre(t *testing.T) {
	cases := []struct {
		v, core, pre string
	}{
		{"1.0.0-rc1", "1.0.0", "1"},
		{"1.0.0", "1.0.0", ""},
		{"1.0.0-alpha.2", "1.0.0", ".2"},
	}
	for _, tc := range cases {
		core, pre := splitPre(tc.v)
		if core != tc.core || pre != tc.pre {
			t.Errorf("splitPre(%q) = (%q, %q), want (%q, %q)", tc.v, core, pre, tc.core, tc.pre)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// answerRequests answers every request of the updater with status and body.
func answerRequests(t *testing.T, status int, body []byte) {
	t.Helper()
	old := httpClient
	t.Cleanup(func() { httpClient = old })
	httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
			Body:       io.NopCloser(bytes.NewReader(body)),
		}, nil
	})}
}

func TestRunUpdateCLIReportsRefusedRequest(t *testing.T) {
	answerRequests(t, http.StatusForbidden, []byte(`{"message":"API rate limit exceeded"}`))
	if err := RunUpdateCLI(); err == nil {
		t.Error("RunUpdateCLI() = nil although GitHub refused to answer, want an error")
	}
}

// releaseArchive returns the archive of a release and its digest on GitHub.
func releaseArchive(t *testing.T, program string) (archive []byte, digest string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "matcha", Mode: 0o755, Size: int64(len(program))}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, program); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), "sha256:" + hex.EncodeToString(sum[:])
}

func releaseWith(t *testing.T, asset, digest string) (rel githubRelease) {
	t.Helper()
	answer := fmt.Sprintf(`{"assets":[{"name":%q,"browser_download_url":"https://example.invalid","digest":%q}]}`, asset, digest)
	if err := json.Unmarshal([]byte(answer), &rel); err != nil {
		t.Fatal(err)
	}
	return rel
}

func TestManualUpdateInstallsOnlyTheRightDownload(t *testing.T) {
	const oldProgram, newProgram = "old program", "new program"
	archive, digest := releaseArchive(t, newProgram)
	asset := "matcha_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH

	cases := []struct {
		name, asset, digest string
		status              int
		download            []byte
		want                string
	}{
		{"complete download", asset + ".tar.gz", digest, http.StatusOK, archive, newProgram},
		{"incomplete download", asset + ".tar.gz", digest, http.StatusOK, archive[:len(archive)-1], oldProgram},
		{"failed download", asset + ".tar.gz", digest, http.StatusNotFound, archive, oldProgram},
		{"no checksum", asset + ".tar.gz", "", http.StatusOK, archive, oldProgram},
		{"other system", "matcha_9.9.9_plan9_" + runtime.GOARCH + ".tar.gz", digest, http.StatusOK, archive, oldProgram},
		// A 32-bit arm machine cannot run the arm64 program.
		{"longer architecture name", asset + "64.tar.gz", digest, http.StatusOK, archive, oldProgram},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "matcha")
			if err := os.WriteFile(exe, []byte(oldProgram), 0o755); err != nil {
				t.Fatal(err)
			}
			answerRequests(t, tc.status, tc.download)

			err := runUpdateCLIManual(exe, "9.9.9", releaseWith(t, tc.asset, tc.digest))
			updated := tc.want == newProgram
			if (err == nil) != updated {
				t.Errorf("runUpdateCLIManual() = %v, want an error: %t", err, !updated)
			}
			if got, err := os.ReadFile(exe); err != nil || string(got) != tc.want {
				t.Errorf("the program is %q (%v), want %q", got, err, tc.want)
			}

			wantFiles := []string{"matcha"}
			if updated && runtime.GOOS == goosWindows {
				wantFiles = append(wantFiles, "matcha.old")
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			files := make([]string, 0, len(entries))
			for _, e := range entries {
				files = append(files, e.Name())
			}
			if !slices.Equal(files, wantFiles) {
				t.Errorf("the program's directory holds %q, want %q", files, wantFiles)
			}
		})
	}
}

func TestManualUpdateKeepsLinks(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("creating links needs a privilege on Windows")
	}
	dir := t.TempDir()
	exe, link := filepath.Join(dir, "installed"), filepath.Join(dir, "matcha")
	if err := os.WriteFile(exe, []byte("old program"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	archive, digest := releaseArchive(t, "new program")
	answerRequests(t, http.StatusOK, archive)

	asset := "matcha_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	if err := runUpdateCLIManual(link, "9.9.9", releaseWith(t, asset, digest)); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(link); err != nil || target != exe {
		t.Errorf("the link points to %q (%v), want %q", target, err, exe)
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != "new program" {
		t.Errorf("the program is %q (%v), want the new one", got, err)
	}
}

func TestSwapExecutableKeepsOldProgramOnFailure(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "matcha")
	if err := os.WriteFile(exe, []byte("old program"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapExecutable(filepath.Join(dir, "missing"), exe); err == nil {
		t.Error("swapExecutable() = nil without a new program, want an error")
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != "old program" {
		t.Errorf("the program is %q (%v), want the old one", got, err)
	}
}

func TestPackageManagersUpdateOnlyMatcha(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("the fake package managers are shell scripts")
	}
	cases := []struct {
		program, version string
		update           func() bool
		installed        bool
		want             string
	}{
		{"snap", "1.8.1", trySnapRefresh, true, "list matcha\nrefresh matcha\n"},
		{"yay", "1.8.1", tryAURUpdate, true, "-Q matcha-client-bin\n-S --needed --noconfirm matcha-client-bin\n"},
		{"nix", "1.8.1", tryNixUpdate, true, "profile list\nprofile upgrade matcha\n"},
		{"scoop", "1.8.1", tryScoopUpdate, true, "prefix matcha\nupdate matcha\n"},
		{"brew", "1.8.1", tryHomebrewUpgrade, true, "list --cask matcha\nupdate\nupgrade --cask floatpane/matcha/matcha\n"},
		{"brew", "1.0.0-rc2", tryHomebrewUpgrade, true, "list --cask matcha@v1\nupdate\nupgrade --cask floatpane/matcha/matcha@v1\n"},
		{"brew", "1.8.1", tryHomebrewUpgrade, false, "list --cask matcha\n"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s %s installed=%t", tc.program, tc.version, tc.installed), func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "log")
			script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >>'%s'\necho matcha\n%t\n", log, tc.installed)
			if err := os.WriteFile(filepath.Join(bin, tc.program), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			old := version
			t.Cleanup(func() { SetVersion(old) })
			SetVersion(tc.version)

			if got := tc.update(); got != tc.installed {
				t.Errorf("updated = %t, want %t", got, tc.installed)
			}
			if got, err := os.ReadFile(log); err != nil || string(got) != tc.want {
				t.Errorf("%s ran with %q (%v), want %q", tc.program, got, err, tc.want)
			}
		})
	}
}
