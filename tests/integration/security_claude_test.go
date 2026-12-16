//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"github.com/jflatten/ShiftBox/internal/guest"
)

const securityCommand = "/usr/local/bin/shiftbox-security-hook"

func writeClaudeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func readClaudeFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func requireOneSecurityHook(t *testing.T, path string) {
	t.Helper()
	var settings struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(readClaudeFixture(t, path), &settings); err != nil {
		t.Fatal(err)
	}
	count := 0
	for event, entries := range settings.Hooks {
		for _, entry := range entries {
			for _, hook := range entry.Hooks {
				if hook.Command != securityCommand {
					continue
				}
				count++
				matcher, err := regexp.Compile(entry.Matcher)
				if event != "PreToolUse" || hook.Type != "command" || err != nil {
					t.Fatal("invalid ShiftBox PreToolUse registration")
				}
				// A restart must preserve all monitored tools without matching lookalikes.
				for _, tool := range []string{"Edit", "Write", "Read", "Glob", "Grep", "WebFetch", "Bash"} {
					if !matcher.MatchString(tool) {
						t.Errorf("missing PreToolUse registration for %s", tool)
					}
				}
				if matcher.MatchString("MultiEdit") || matcher.MatchString("ReadOther") {
					t.Error("unexpected match for unsupported tool")
				}
			}
		}
	}
	if count != 1 {
		t.Errorf("ShiftBox registrations = %d, want exactly one", count)
	}
}

// TestClaudeHookColdStartAndRebuild simulates a new container receiving the
// persisted checkout, including its existing project-local hook registration.
func TestClaudeHookColdStartAndRebuild(t *testing.T) {
	const filename = ".claude/settings.local.json"
	root := t.TempDir()
	if err := guest.InstallSecurityHook(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, filename)
	requireOneSecurityHook(t, path)
	rebuilt := t.TempDir()
	writeClaudeFixture(t, filepath.Join(rebuilt, filename), readClaudeFixture(t, path))
	for range 2 {
		if err := guest.InstallSecurityHook(rebuilt); err != nil {
			t.Fatal(err)
		}
		requireOneSecurityHook(t, filepath.Join(rebuilt, filename))
	}
}

// TestClaudeHookPreservesSettings checks existing permission choices, both
// unrelated hook phases, developer authentication and shared project settings.
func TestClaudeHookPreservesSettings(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	credentials := filepath.Join(home, ".claude", ".credentials.json")
	shared := filepath.Join(root, ".claude", "settings.json")
	local := filepath.Join(root, ".claude", "settings.local.json")
	writeClaudeFixture(t, credentials, []byte("synthetic-seat-marker"))
	writeClaudeFixture(t, shared, []byte(`{"theme":"dark"}`))
	original := []byte(`{"permissions":{"allow":["Read"],"ask":["Write"]},"env":{"EXAMPLE":"keep"},
 "hooks":{"PreToolUse":[{"matcher":"^Edit$","hooks":[{"type":"command","command":"existing-edit-review"}]}],
 "PostToolUse":[{"matcher":"^Write$","hooks":[{"type":"command","command":"existing-write-check"}]}]}}`)
	writeClaudeFixture(t, local, original)
	for range 2 {
		if err := guest.InstallSecurityHook(root); err != nil {
			t.Fatal(err)
		}
	}
	requireOneSecurityHook(t, local)
	var before, after map[string]any
	if err := json.Unmarshal(original, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(readClaudeFixture(t, local), &after); err != nil {
		t.Fatal(err)
	}
	hooks := after["hooks"].(map[string]any)
	entries := hooks["PreToolUse"].([]any)
	if len(entries) != 2 {
		t.Fatalf("PreToolUse count = %d, want existing and managed entries", len(entries))
	}
	for i, entry := range entries {
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(securityCommand)) {
			hooks["PreToolUse"] = []any{entries[1-i]}
			break
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Error("developer settings changed during registration")
	}
	if string(readClaudeFixture(t, credentials)) != "synthetic-seat-marker" || string(readClaudeFixture(t, shared)) != `{"theme":"dark"}` {
		t.Error("seat or shared project settings changed")
	}
}

// TestClaudeHookUnsafeSettings prevents replacing malformed settings or writing
// to a developer-selected symlink outside the disposable checkout.
func TestClaudeHookUnsafeSettings(t *testing.T) {
	for _, kind := range []string{"directory", "file", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, ".claude")
			target := filepath.Join(t.TempDir(), "settings.local.json")
			original := []byte(`{"existing":true}`)
			if kind == "malformed" {
				target = filepath.Join(directory, "settings.local.json")
				original = []byte(`{"hooks":`)
			}
			writeClaudeFixture(t, target, original)
			if kind == "directory" {
				if err := os.Symlink(filepath.Dir(target), directory); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "file" {
				if err := os.Mkdir(directory, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(directory, "settings.local.json")); err != nil {
					t.Fatal(err)
				}
			}
			if err := guest.InstallSecurityHook(root); err == nil {
				t.Error("unsafe settings location or contents accepted")
			}
			if !bytes.Equal(readClaudeFixture(t, target), original) {
				t.Error("existing settings modified on failure")
			}
		})
	}
}

// TestClaudeSecurityTarget uses the remote tool's cwd for relative paths and
// checks existing edits and new writes before and after symlink resolution.
func TestClaudeSecurityTarget(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "project")
	nested := filepath.Join(root, "src")
	file := filepath.Join(nested, "ordinary.txt")
	outside := filepath.Join(parent, "project-other", "ordinary.txt")
	writeClaudeFixture(t, file, []byte("fixture"))
	writeClaudeFixture(t, outside, []byte("outside"))
	for name, target := range map[string]string{"review.txt": outside, ".github": filepath.Dir(outside)} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, cwd, path, want string }{
		{"relative edit", nested, "ordinary.txt", "src/ordinary.txt"},
		{"absolute edit", nested, file, "src/ordinary.txt"},
		{"relative write", nested, "new.txt", "src/new.txt"},
		{"absolute write", root, filepath.Join(nested, "new.txt"), "src/new.txt"},
		{"dot prefix", root, "./src/ordinary.txt", "src/ordinary.txt"},
		{"parent escape", root, "../project-other/ordinary.txt", ""},
		{"lexical traversal", root, "src/../src/ordinary.txt", ""},
		{"prefix collision", root, outside, ""},
		{"outside cwd", filepath.Dir(outside), "ordinary.txt", ""},
		{"linked file", root, "review.txt", ""},
		{"linked parent", root, ".github/new.yml", ""},
		{"empty target", root, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := guest.SecurityTarget(root, tc.cwd, tc.path)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Errorf("SecurityTarget(%s) = %q, %v, want %q, reject=%t", tc.name, got, err, tc.want, tc.want == "")
			}
		})
	}
}
