package guest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Each project sees its own retained home and personal installer even when the final image comes from cache.
// A receipt for that primary must wait for the slower of project readiness and the first dotfiles attempt.
func TestDotfilesStartupGate(t *testing.T) {
	for _, tc := range []struct {
		name, repository, outcome string
		projectFirst, hookFails   bool
	}{
		{"project first", "https://github.com/ada/dotfiles.git", "installed", true, false},
		{"installer first", "https://bitbucket.org/grace/dotfiles.git", "installed", false, false},
		{"failed install", "https://github.com/ada/dotfiles.git", "install_failed", true, false},
		{"project failure", "https://github.com/ada/dotfiles.git", "installed", false, true},
		{"no selection", "", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			started, release := make(chan struct{}), make(chan struct{})
			hookStarted, releaseHook := make(chan struct{}), make(chan struct{})
			runtime, dispatch, journal := startupDotfilesFixture(t, func() error {
				close(hookStarted)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-releaseHook:
				}
				if tc.hookFails {
					return errors.New("required hook failed")
				}
				return nil
			})
			dispatch.DotfilesRepository = tc.repository
			var count atomic.Int32
			runtime.installDotfiles = func(workerCtx context.Context, id, repo string, deadline time.Time) string {
				count.Add(1)
				if repo != tc.repository || id != strings.Repeat("4", 64) || deadline.Before(time.Now().Add(4*time.Minute)) || deadline.After(time.Now().Add(5*time.Minute)) {
					t.Errorf("installer(%q, %q, %v), want final primary, launch repo and five-minute deadline", id, repo, deadline)
				}
				close(started)
				select {
				case <-workerCtx.Done():
					return "interrupted"
				case <-release:
					return tc.outcome
				}
			}
			done := make(chan OperationReport, 1)
			go func() {
				report, err := journal.ensureDevelopment(ctx, dispatch, runtime)
				if err != nil {
					t.Errorf("ensureDevelopment(%s): %v", tc.name, err)
				}
				done <- report
			}()
			select {
			case <-hookStarted:
			case <-ctx.Done():
				t.Fatal("project did not reach its required hook")
			}
			if tc.repository != "" {
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("dotfiles did not overlap required project setup")
				}
				if tc.projectFirst {
					close(releaseHook)
					// Observe the durable checkpoint written by the worker, without racing its in-memory journal.
					for {
						saved, err := loadLocalJournal(journal.path)
						if err != nil {
							t.Fatal(err)
						}
						if op := saved.state.Operation; op != nil && op.Phase == localDotfilesWait {
							if op.Connection.ID == "" || saved.report().Evidence.WaitForReached || saved.report().Evidence.ContainerID != "" || saved.state.BrowserPrimary != "blocked" {
								t.Fatalf("saved project-first state leaked a receipt or lost the project milestone: %+v", saved.state)
							}
							break
						}
						select {
						case <-ctx.Done():
							t.Fatal("project milestone not saved independently")
						case <-time.After(time.Millisecond):
						}
					}
					close(release)
				} else {
					close(release)
					saved, err := loadLocalJournal(journal.path)
					if err != nil || saved.report().Evidence.WaitForReached {
						t.Fatalf("installer-first premature project receipt: %v", err)
					}
					close(releaseHook)
				}
			} else {
				close(releaseHook)
			}
			var report OperationReport
			select {
			case report = <-done:
			case <-ctx.Done():
				t.Fatal("setup failed to return after both branches finished")
			}
			if report.Evidence.WaitForReached == tc.hookFails || report.Problem != "" && !tc.hookFails || report.DotfilesOutcome != tc.outcome && !tc.hookFails {
				t.Fatalf("report(%s) = %+v, want project readiness %t with personal outcome %q", tc.name, report, !tc.hookFails, tc.outcome)
			}
			if count.Load() != 0 && tc.repository == "" || count.Load() != 1 && tc.repository != "" {
				t.Fatalf("unexpected installer count %d", count.Load())
			}
		})
	}
}

func startupDotfilesFixture(t *testing.T, hook func() error) (devContainer, guestDispatch, *localJournal) {
	t.Helper()
	project, digest := builtImageWorkspaceFixture(t, "devcontainer.json")
	home := filepath.Join(filepath.Dir(project), "retained-home", "data")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Getuid(), os.Getgid()
	for name, text := range map[string]string{"target": "/home/developer", "owner": homeOwner(uid, gid)} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(home), name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dispatch := ensureDispatch()
	dispatch.Repository = "https://github.com/org/project.git"
	dispatch.Config = "devcontainer.json"
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	evidence := repositoryEvidence{repositorySource: repositorySource{URL: dispatch.Repository, Config: dispatch.Config}, Path: project, Commit: strings.Repeat("a", 40)}
	stamp, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repositoryReceipt(project), stamp, 0600); err != nil {
		t.Fatal(err)
	}
	journal, err := loadLocalJournal(filepath.Join(filepath.Dir(project), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("4", 64)
	runtime := devContainer{workspace: project, retainHome: true, earlyReceipt: true, credentials: true, repository: &repositoryPreparation{project: project},
		setProjectOwner: func(context.Context, string, int, int) error { return nil }}
	runtime.run = func(_ context.Context, program string, args ...string) ([]byte, error) {
		switch {
		case program == devContainerCLI && args[0] == "up":
			return builtImageUpFixture(id, digest, strings.Repeat("b", 64), true), nil
		case program == devContainerCLI && args[0] == "run-user-commands":
			if slices.Contains(args, "--skip-non-blocking-commands") {
				if err := hook(); err != nil {
					return nil, err
				}
			}
			return []byte(`{"outcome":"success"}`), nil
		case program == devContainerCLI && args[0] == "exec":
			return nil, nil
		case program == "/usr/bin/docker" && args[1] == "exec":
			out := fmt.Sprintf("%d %d\n", uid, gid)
			if strings.Contains(args[len(args)-1], "getent") {
				out += "/home/developer\n"
			}
			return []byte(out), nil
		case program == "/usr/bin/docker" && slices.Contains(args, "{{json .HostConfig.Mounts}}"):
			return []byte("[]"), nil
		case program == "/usr/bin/docker" && args[1] == "inspect":
			return json.Marshal([]dockerMount{{Type: "bind", Source: home, Destination: "/home/developer", RW: true}, {Type: "bind", Source: project, Destination: "/workspaces/project", RW: true}})
		}
		return nil, fmt.Errorf("unexpected %s %v", program, args)
	}
	return runtime, dispatch, journal
}

// The production installer must use the same selected Dev Container file and
// remote user as project setup, including projects without the default file.
func TestDotfilesDispatchUsesProjectConfiguration(t *testing.T) {
	runtime, dispatch, journal := startupDotfilesFixture(t, func() error { return nil })
	run := runtime.run
	runtime.run = func(ctx context.Context, program string, args ...string) ([]byte, error) {
		if program == devContainerCLI && slices.Contains(args, "dotfiles-install") {
			pos := slices.Index(args, "--config")
			if pos < 0 || pos+1 >= len(args) || args[pos+1] != filepath.Join(runtime.workspace, dispatch.Config) {
				t.Errorf("dotfiles exec did not use admitted project configuration: %v", args)
			}
			return []byte("installed\n"), nil
		}
		return run(ctx, program, args...)
	}
	raw := fmt.Sprintf(`{"id":%q,"type":"provision","command":%q,"version":1,"arguments":{"repositoryUrl":%q,"devcontainerPath":%q,"dotfilesRepository":"https://github.com/ada/personal.git"}}`,
		dispatch.ID, dispatch.Command, dispatch.Repository, dispatch.Config)
	if err := applyGuestPoll(t.Context(), journal, runtime, dispatch.Generation, "running", []byte(raw)); err != nil {
		t.Fatal(err)
	}
	if got := journal.report().DotfilesOutcome; got != "installed" {
		t.Fatalf("selected configuration install = %q", got)
	}
}

// Two launches select the same immutable image. Each gets a distinct retained
// home and writes only its owner's setup. Redelivery and a pending optional
// hook retain the admitted connection without another automatic install.
func TestDotfilesCachedImagePerOwner(t *testing.T) {
	image := "sha256:" + strings.Repeat("c", 64)
	homes := map[string]string{}
	for _, owner := range []string{"ada", "grace"} {
		runtime, dispatch, journal := startupDotfilesFixture(t, func() error { return nil })
		runtime.config = dispatch.Config
		dispatch.DotfilesRepository = "https://github.com/" + owner + "/dotfiles.git"
		runtime.builtImage = &builtImageGuest{lookup: func(context.Context, string) (string, error) { return image, nil }, publish: func(context.Context, devContainerBuiltImage) error {
			t.Error("cache hit attempted publication")
			return nil
		}}
		run := runtime.run
		started := make(chan struct{})
		runtime.run = func(ctx context.Context, program string, args ...string) ([]byte, error) {
			if program == devContainerCLI && args[0] == "up" {
				if got, _ := builtImageSelectionFromContext(ctx); got != image {
					t.Errorf("%s selected %q, want shared image", owner, got)
				}
			}
			if program == devContainerCLI && args[0] == "run-user-commands" && !slices.Contains(args, "--skip-non-blocking-commands") {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return run(ctx, program, args...)
		}
		home := runtime.retainedHomeData()
		homes[owner] = home
		calls := 0
		runtime.installDotfiles = func(_ context.Context, _ string, repository string, _ time.Time) string {
			calls++
			if repository != dispatch.DotfilesRepository {
				t.Errorf("owner %s received %q", owner, repository)
			}
			if err := os.WriteFile(filepath.Join(home, owner), []byte(repository), 0600); err != nil {
				t.Error(err)
			}
			return "installed"
		}
		for range 2 {
			got, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
			if err != nil || !got.Evidence.WaitForReached || got.DotfilesOutcome != "installed" || calls != 1 {
				t.Fatalf("%s admission %+v err=%v installs=%d", owner, got, err, calls)
			}
		}
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			journal.stopPostGateWork()
			t.Fatal("optional hook never began")
		}
		if report := journal.report(); !report.Evidence.WaitForReached || report.Status != "running" {
			t.Errorf("held optional hook changed admission: %+v", report)
		}
		journal.stopPostGateWork()
	}
	for owner, home := range homes {
		for other := range homes {
			data, err := os.ReadFile(filepath.Join(home, other))
			if owner == other && (err != nil || string(data) != "https://github.com/"+owner+"/dotfiles.git") || owner != other && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("home %s marker %s = %q, %v", owner, other, data, err)
			}
		}
	}
}
