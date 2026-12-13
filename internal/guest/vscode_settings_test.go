package guest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPersonalEditorSettings runs the actual Node merge against a retained
// home, including project conflicts, unrelated edits, and clearing overrides.
func TestPersonalEditorSettings(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for the code-server settings fixture")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Machine"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "Machine", "settings.json")
	if err := os.WriteFile(file, []byte("{ // existing\n \"editor.tabSize\":1,\"theme\":\"old\",\"keep\":true,}"), 0600); err != nil {
		t.Fatal(err)
	}
	runtime := devContainer{workspace: dir, run: func(ctx context.Context, _ string, args ...string) ([]byte, error) {
		i := slices.Index(args, applyCodeServerSettings)
		if i < 0 {
			t.Fatalf("missing settings command in %v", args)
		}
		script := strings.Replace(args[i], "require('"+codeServerDir+"/out/node/util.js')", "{paths:{data:process.cwd()}}", 1)
		cmd := exec.CommandContext(ctx, node, append([]string{"-e", script}, args[i+1:]...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("merge failed: %s", out)
		}
		return out, err
	}}
	project := []vsCodeCustomization{{Settings: map[string]json.RawMessage{"editor.tabSize": []byte("2"), "project": []byte("true")}}}
	for _, tc := range []struct{ personal, want string }{
		{`{"editor.tabSize":4,"theme":"new","manual":1,"[go]":{"editor.formatOnSave":true}}`, `{"[go]":{"editor.formatOnSave":true},"editor.tabSize":4,"keep":true,"manual":1,"project":true,"theme":"new"}`},
		{"{}", `{"editor.tabSize":2,"keep":true,"manual":42,"project":true,"theme":"old"}`},
	} {
		if tc.personal == "{}" {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			// A manual edit after the last start belongs to the developer.
			edited := strings.Replace(string(data), `"manual": 1`, `"manual": 42`, 1)
			if err := os.WriteFile(file, []byte(edited), 0600); err != nil {
				t.Fatal(err)
			}
		}
		runtime.personalSettings = tc.personal
		if err := runtime.applyEditorSettings(t.Context(), "primary", project); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(got); string(b) != tc.want {
			t.Errorf("applyEditorSettings(%s) = %s, want %s", tc.personal, b, tc.want)
		}
	}
}

// TestVSCodeSettingsDispatch checks both startup paths. Independent startup
// recovers the settings from the journal after the required hooks finish.
func TestVSCodeSettingsDispatch(t *testing.T) {
	for _, independent := range []bool{true, false} {
		t.Run(fmt.Sprintf("independent=%t", independent), func(t *testing.T) {
			runtime, dispatch, journal := startupDotfilesFixture(t, func() error { return nil })
			runtime.ide = true
			runtime.earlyReceipt = independent
			personal := `{"editor.wordWrap":"on"}`
			raw := fmt.Sprintf(`{"id":%q,"type":"provision","command":%q,"version":1,"arguments":{"repositoryUrl":%q,"devcontainerPath":%q,"vscodeSettings":%s}}`, dispatch.ID, dispatch.Command, dispatch.Repository, dispatch.Config, personal)
			applied := make(chan string, 1)
			run := runtime.run
			runtime.run = func(ctx context.Context, program string, args ...string) ([]byte, error) {
				if slices.Contains(args, applyCodeServerSettings) {
					applied <- args[len(args)-1]
					return nil, nil
				}
				if slices.Contains(args, "{{json .Mounts}}") {
					data, err := run(ctx, program, args...)
					if err != nil {
						return nil, err
					}
					var mounts []dockerMount
					if err := json.Unmarshal(data, &mounts); err != nil {
						return nil, err
					}
					return json.Marshal(append(mounts, dockerMount{Type: "bind", Source: codeServerPackage, Destination: codeServerDir}))
				}
				return run(ctx, program, args...)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			apply := func() {
				t.Helper()
				if err := applyGuestPoll(ctx, journal, runtime, dispatch.Generation, "running", []byte(raw)); err != nil {
					t.Fatal(err)
				}
			}
			apply()
			if independent {
				var err error
				journal, err = loadLocalJournal(journal.path)
				if err != nil {
					t.Fatal(err)
				}
				defer journal.stopPostGateWork()
				apply()
			}
			select {
			case got := <-applied:
				if got != personal {
					t.Errorf("applyGuestPoll settings = %s, want %s", got, personal)
				}
			case <-ctx.Done():
				t.Fatalf("applyGuestPoll did not apply settings, report = %+v", journal.report())
			}
		})
	}
}
