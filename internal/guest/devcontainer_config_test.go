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
)

// TestWorkspaceLaunchSelectsDevcontainer checks that the guest uses the same
// config for creation, continuation after an agent restart, and SSH. The
// generated config must be an untracked file in the checkout.
func TestWorkspaceLaunchSelectsDevcontainer(t *testing.T) {
	const nested = ".devcontainer/devcontainer.json"
	const root = ".devcontainer.json"
	const custom = "tools/devcontainer.json"
	const projectConfig = `{"image":"ubuntu:24.04"}`
	const defaultConfig = `{"name":"ShiftBox Default","image":"mcr.microsoft.com/devcontainers/base:ubuntu-24.04","remoteUser":"vscode"}`
	tests := []struct {
		name, configured, selected, contents string
		files                                []string
		injected                             bool
	}{
		{name: "repository without a config", configured: nested, selected: nested, contents: defaultConfig, injected: true},
		{name: "root config", configured: nested, selected: root, contents: projectConfig, files: []string{root}},
		{name: "both standard locations", configured: nested, selected: nested, contents: projectConfig, files: []string{nested, root}},
		{name: "explicit custom config", configured: custom, selected: custom, contents: projectConfig, files: []string{nested, root, custom}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			project := filepath.Join(state, "project")
			journalPath := filepath.Join(state, "operation.json")
			journal, err := loadLocalJournal(journalPath)
			if err != nil {
				t.Fatal(err)
			}
			wantPath := filepath.Join(project, tt.selected)
			var want map[string]any
			if err := json.Unmarshal([]byte(tt.contents), &want); err != nil {
				t.Fatal(err)
			}
			id := strings.Repeat("a", 64)
			var stages []string
			runtime := devContainer{
				workspace:  project,
				imageCache: true,
				repository: &repositoryPreparation{
					project: project,
					token:   func(context.Context, string) (string, error) { return "fixture-owner-token", nil },
					run: func(_ context.Context, dir, _ string, args ...string) ([]byte, error) {
						switch args[0] {
						case "clone":
							return exec.Command("/usr/bin/git", "-C", dir, "init", "-q").CombinedOutput()
						case "reset":
							for _, path := range tt.files {
								path = filepath.Join(dir, path)
								if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
									return nil, err
								}
								if err := os.WriteFile(path, []byte(projectConfig), 0600); err != nil {
									return nil, err
								}
							}
							return exec.Command("/usr/bin/git", "-C", dir, "add", "--all").CombinedOutput()
						case "rev-parse":
							return []byte(strings.Repeat("b", 40)), nil
						default:
							return nil, fmt.Errorf("unexpected Git command %q", args)
						}
					},
				},
				run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
					if executable == "/usr/bin/docker" {
						if args[0] == "pull" {
							if args[1] != want["image"] {
								return nil, fmt.Errorf("image prefetch = %q, want %q", args[1], want["image"])
							}
							return nil, nil
						}
						switch args[1] {
						case "ls":
							return []byte(id), nil
						case "inspect":
							return []byte("bridge"), nil
						default:
							return []byte(fmt.Sprintf("%d %d", os.Getuid(), os.Getgid())), nil
						}
					}
					stages = append(stages, args[0])
					index := slices.Index(args, "--config")
					if index < 0 || index+1 == len(args) || args[index+1] != wantPath {
						return nil, fmt.Errorf("%s selected config with %q, want %q", args[0], args, wantPath)
					}
					data, err := os.ReadFile(args[index+1])
					var got map[string]any
					if err != nil || json.Unmarshal(data, &got) != nil {
						return nil, fmt.Errorf("%s could not read config %q: %v", args[0], wantPath, err)
					}
					for key, value := range want {
						if got[key] != value {
							return nil, fmt.Errorf("%s config %s = %v, want %v", args[0], key, got[key], value)
						}
					}
					if args[0] == "read-configuration" {
						return json.Marshal(map[string]any{"configuration": got})
					}
					return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
				},
			}
			dispatch := json.RawMessage(fmt.Sprintf(`{"id":"0555292b-088e-4f5b-8ac6-8be6045ae630","version":7,"type":"provision",
				"command":"ensure-development-container","arguments":{"repositoryUrl":"https://github.com/example/repo.git",
				"devcontainerPath":%q,"retainedMounts":[]}}`, tt.configured))
			for stage := range 2 {
				if err := applyGuestPoll(t.Context(), journal, runtime, 4, "running", dispatch); err != nil {
					t.Fatal(err)
				}
				if stage == 0 && tt.injected {
					// A config added during launch belongs to the next startup.
					if err := os.WriteFile(filepath.Join(project, root), []byte(projectConfig), 0600); err != nil {
						t.Fatal(err)
					}
				}
				journal, err = loadLocalJournal(journalPath)
				if err != nil {
					t.Fatal(err)
				}
			}
			if report := journal.report(); report.Status != "succeeded" {
				t.Fatalf("launch with path %q = %+v, CLI stages %v, want success using %q", tt.configured, report, stages, wantPath)
			}
			wantStages := []string{"up", "run-user-commands", "run-user-commands"}
			if !slices.Equal(stages, wantStages) {
				t.Errorf("launch CLI stages = %v, want %v", stages, wantStages)
			}
			target, err := runtime.workspaceSSHTarget(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			args := target.command(t.Context(), "", []string{"--", "true"}).Args
			index := slices.Index(args, "--config")
			if index < 0 || index+1 == len(args) || args[index+1] != wantPath {
				t.Errorf("SSH command %q, want config %q", args, wantPath)
			}
			if tt.injected {
				status, err := exec.Command("/usr/bin/git", "-C", project, "status", "--porcelain", "--untracked-files=all", "--", nested).CombinedOutput()
				if err != nil || strings.TrimSpace(string(status)) != "?? "+nested {
					t.Errorf("git status for fallback config = %q, %v, want untracked %q", status, err, nested)
				}
				customized := []byte(`{"image":"ubuntu:24.04","postCreateCommand":"echo customized"}`)
				if err := os.WriteFile(wantPath, customized, 0644); err != nil {
					t.Fatalf("edit the injected config: %v", err)
				}
				if _, err := runtime.prepareWorkspaceConfig(tt.configured); err != nil {
					t.Fatal(err)
				}
				if updated, err := os.ReadFile(wantPath); err != nil || string(updated) != string(customized) {
					t.Errorf("config after restart preparation = %q, %v, want saved customization %q", updated, err, customized)
				}
			}
		})
	}
}
