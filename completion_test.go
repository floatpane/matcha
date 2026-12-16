package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestFishCompletionCoversEverySubcommand keeps completions/matcha.fish in
// step with the dispatch switch in main.go: a command added there without a
// completion entry fails here.
func TestFishCompletionCoversEverySubcommand(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	// Only the top-level dispatch function matters here; nested switches
	// (contacts export/sync, dict, ...) complete from their own entries.
	start := strings.Index(string(src), "func runSubcommand(")
	end := strings.Index(string(src), "func runMailSubcommand(")
	if start < 0 || end < start {
		t.Fatal("cannot locate runSubcommand in main.go")
	}
	dispatch := string(src)[start:end]

	want := map[string]bool{}
	for _, m := range regexp.MustCompile(`case ((?:"[^"]*"(?:, )?)+):`).FindAllStringSubmatch(dispatch, -1) {
		for _, name := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
			if name[1] == "" || name[1][0] == '-' {
				continue
			}
			want[name[1]] = true
		}
	}
	// The mail commands are dispatched by the handlers map, not the switch.
	for _, m := range regexp.MustCompile(`(?m)^\s+"([a-z-]+)":\s+(?:matchaCli\.Run\w+|runManage),`).FindAllStringSubmatch(string(src), -1) {
		want[m[1]] = true
	}
	if len(want) == 0 {
		t.Fatal("parsed no subcommands from main.go")
	}

	script, err := os.ReadFile("completions/matcha.fish")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, m := range regexp.MustCompile(`-n '__fish_use_subcommand' -a (\S+)`).FindAllStringSubmatch(string(script), -1) {
		have[m[1]] = true
	}

	for name := range want {
		if !have[name] {
			t.Errorf("matcha.fish has no completion for %q", name)
		}
	}
	for name := range have {
		if !want[name] {
			t.Errorf("matcha.fish completes %q, which main.go does not dispatch", name)
		}
	}
}
