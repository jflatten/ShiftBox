package guest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGuestShutdownReplay checks that a lost acknowledgement does not send
// another stop signal or remove the retained development container.
func TestGuestShutdownReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operation.json")
	const dispatch = `{"id":"0555292b-088e-4f5b-8ac6-8be6045ae630","version":7,"type":"stop",
		"command":"shutdown-for-stop","arguments":{}}`
	id := strings.Repeat("8", 64)
	var calls [][]string
	runtime := devContainer{run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{executable}, args...))
		if len(calls) == 1 {
			return []byte(id + "\n"), nil
		}
		return nil, nil
	}}
	for range 2 {
		journal, err := loadLocalJournal(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyGuestPoll(t.Context(), journal, runtime, 4, "stopped", json.RawMessage(dispatch)); err != nil {
			t.Fatal(err)
		}
		report := journal.report()
		if report.Status != "succeeded" || report.Step != "workload.shutdown" ||
			report.Evidence.WaitForReached || report.Problem != "" {
			t.Errorf("shutdown report = %+v, want durable workload stop evidence", report)
		}
	}
	want := [][]string{
		{"/usr/bin/docker", "container", "ls", "--quiet", "--no-trunc", "--filter", "label=shiftbox.container=development"},
		{"/usr/bin/docker", "container", "stop", "--signal", "SIGTERM", "--timeout", "-1", "--", id},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("shutdown and replay invoked %q, want %q", calls, want)
	}
}

// TestGuestShutdownReconcilesInterruptedStop confirms a restarted agent
// inspects container state before trying a stop that lost its response.
func TestGuestShutdownReconcilesInterruptedStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operation.json")
	dispatch := ensureDispatch()
	dispatch.Command = "shutdown-for-stop"
	journal, err := loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.accept(dispatch); err != nil {
		t.Fatal(err)
	}
	interrupted := *journal.state.Operation
	interrupted.Phase = localRequired
	if err := journal.saveOperation(interrupted); err != nil {
		t.Fatal(err)
	}
	journal, err = loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	runtime := devContainer{run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls++
		if args[1] != "ls" {
			t.Fatal("shutdown repeated a stop after observing no running development container")
		}
		return nil, nil
	}}
	report, err := journal.shutdown(t.Context(), dispatch, runtime)
	if err != nil || report.Status != "succeeded" || calls != 1 {
		t.Errorf("shutdown(interrupted effect) = (%+v, %v), calls %d, want success after one inspection", report, err, calls)
	}
}

// TestGuestShutdownRejectsAmbiguousInventory refuses to signal a workload
// when Docker does not identify exactly one running primary container.
func TestGuestShutdownRejectsAmbiguousInventory(t *testing.T) {
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ensureDispatch()
	dispatch.Command = "shutdown-for-stop"
	calls := 0
	runtime := devContainer{run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls++
		if args[1] != "ls" {
			t.Fatal("shutdown sent a signal despite ambiguous Docker inventory")
		}
		return []byte(strings.Repeat("1", 64) + "\n" + strings.Repeat("2", 64) + "\n"), nil
	}}
	report, err := journal.shutdown(t.Context(), dispatch, runtime)
	if err != nil || report.Status != "failed" || report.Problem != "guest.shutdown_failed" || calls != 1 {
		t.Errorf("shutdown(ambiguous inventory) = (%+v, %v), calls %d, want one inspection and a recorded failure", report, err, calls)
	}
}

// TestGuestPollSendsCommittedLifecycleEvidence tests the real HTTP exchange
// after reopening the durable journal written during an earlier poll.
func TestGuestPollSendsCommittedLifecycleEvidence(t *testing.T) {
	const response = `{"protocolVersion":"1","workspaceGeneration":4,"desiredState":"running",
		"serverTime":"2026-11-14T00:00:00Z","certificate":{"renewAfter":"2026-11-14T04:00:00Z"},
		"nextPollAfterSeconds":30,`
	const dispatch = `"operation":{"id":"0555292b-088e-4f5b-8ac6-8be6045ae630","version":7,
		"type":"provision","command":"ensure-development-container",
		"arguments":{"devcontainerPath":".devcontainer/devcontainer.json","retainedMounts":[]}}}`
	id := strings.Repeat("2", 64)
	requests := make(chan guestPollRequest, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input guestPollRequest
		if err := decodeAgentJSON(r.Body, &input); err != nil || r.URL.Path != pollPath || r.Method != http.MethodPost {
			t.Error("pollAgent() sent an unexpected HTTPS request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- input
		output := response + dispatch
		if input.Report != nil {
			output = response + `"operation":null}`
		}
		_, _ = io.WriteString(w, output)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "operation.json")
	runtime := devContainer{workspace: t.TempDir(), run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] != "up" {
			t.Errorf("pollAgent() ran %q, want up", args[0])
		}
		return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
	}}
	for i := range 2 {
		journal, err := loadLocalJournal(path)
		if err != nil {
			t.Fatal(err)
		}
		input := newGuestPollRequest("1", "test", journal)
		delay, err := pollAgent(t.Context(), server.Client(), server.URL+pollPath, input, journal, runtime, nil, nil)
		if err != nil {
			t.Fatalf("pollAgent(%+v) = %v, want success", input, err)
		}
		if i == 0 && delay != 0 {
			t.Errorf("fresh setup receipt delay = %v, want immediate report", delay)
		}
		if i == 1 && (delay < 27*time.Second || delay >= 33*time.Second) {
			t.Errorf("unchanged setup receipt delay = %v, want steady polling", delay)
		}
	}
	first, second := <-requests, <-requests
	if first.Report != nil {
		t.Errorf("first poll report = %+v, want no operation yet", first.Report)
	}
	if second.Report == nil || second.LastOperationVersion != 7 || second.LastOperationID != ensureDispatch().ID ||
		second.Report.Evidence.ContainerID != id || !second.Report.Evidence.WaitForReached {
		t.Errorf("second poll = %+v, want persisted waitFor evidence for operation version 7", second)
	}
}

// TestGuestPollPublishesConfiguredGate holds the CLI at the selected gate,
// then denies browser preparation. A failed hook must leave no primary, while
// a successful hook must produce an immediate receipt despite the browser.
func TestGuestPollPublishesConfiguredGate(t *testing.T) {
	for _, kind := range []string{"provision", "start"} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failure=%t", kind, fail), func(t *testing.T) {
				state := t.TempDir()
				path := filepath.Join(state, "operation.json")
				journal, err := loadLocalJournal(path)
				if err != nil {
					t.Fatal(err)
				}
				id := strings.Repeat("e", 64)
				waitFor := "updateContentCommand"
				merged := "{}"
				if kind == "start" {
					waitFor = "postStartCommand"
					merged = `{"waitFor":"postStartCommand"}`
				}
				reached, release := make(chan struct{}), make(chan struct{})
				runtime := devContainer{workspace: filepath.Join(state, "project"), ide: true,
					run: func(ctx context.Context, program string, args ...string) ([]byte, error) {
						if program == devContainerCLI && args[0] == "up" {
							if !slices.Contains(args, "--skip-non-blocking-commands") {
								t.Errorf("up arguments %q omitted the CLI waitFor boundary", args)
							}
							close(reached)
							select {
							case <-release:
							case <-ctx.Done():
								return nil, ctx.Err()
							}
							if fail {
								return nil, errors.New("required hook exited 1")
							}
							return fmt.Appendf(nil, `{"outcome":"success","containerId":%q,"mergedConfiguration":%s}`, id, merged), nil
						}
						return nil, errors.New("browser bundle temporarily unavailable")
					},
				}
				response := fmt.Sprintf(`{"protocolVersion":"1","workspaceGeneration":4,"desiredState":"running",
					"serverTime":"2026-11-14T00:00:00Z","certificate":{"renewAfter":"2026-11-14T04:00:00Z"},
					"operation":{"id":%q,"version":7,"type":%q,"command":"ensure-development-container",
					"arguments":{"devcontainerPath":"devcontainer.json","retainedMounts":[]}},"nextPollAfterSeconds":30}`, ensureDispatch().ID, kind)
				client := &http.Client{Transport: proofRoundTripper(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Shiftbox-Service-Startup": {"1"}},
						Body: io.NopCloser(strings.NewReader(response))}, nil
				})}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				done := make(chan error, 1)
				go func() {
					delay, err := pollAgent(ctx, client, "https://controller.test"+pollPath, newGuestPollRequest("1", "current", journal), journal, runtime, nil, nil)
					if err == nil && delay != 0 {
						err = fmt.Errorf("new gate receipt incurred %s delay", delay)
					}
					done <- err
				}()
				select {
				case <-reached:
				case err := <-done:
					t.Fatalf("poll ended before reaching CLI gate: %v", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				blocked, err := loadLocalJournal(path)
				if err != nil {
					t.Fatal(err)
				}
				if request := newGuestPollRequest("1", "current", blocked); request.Report != nil {
					t.Errorf("poll during held %s = %+v, want no receipt", waitFor, request.Report)
				}
				close(release)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				saved, err := loadLocalJournal(path)
				if err != nil {
					t.Fatal(err)
				}
				got := newGuestPollRequest("1", "current", saved).Report
				if fail {
					if got == nil || got.Problem != problemRequired || got.Evidence.WaitForReached {
						t.Errorf("poll after failed %s = %+v, want shared failure without primary", waitFor, got)
					}
				} else if got == nil || got.Status != "running" || got.Step != "devcontainer.wait_for" ||
					got.Evidence.ContainerID != id || !got.Evidence.WaitForReached || saved.state.Operation.Connection.WaitFor != waitFor {
					t.Errorf("poll after completed %s = %+v, want running receipt for %s during browser setup", waitFor, got, id)
				}
			})
		}
	}
}

// TestGuestPollCadence keeps an authenticated launch handoff near one second
// and ignores arbitrary response intervals outside the supported cadence.
func TestGuestPollCadence(t *testing.T) {
	for _, tc := range []struct {
		hint     int
		min, max time.Duration
	}{
		{hint: 1, min: time.Second, max: time.Second + 250*time.Millisecond},
		{hint: 30, min: 27 * time.Second, max: 33 * time.Second},
		{hint: -1, min: 27 * time.Second, max: 33 * time.Second},
	} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer r.Body.Close()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"protocolVersion": "1", "workspaceGeneration": 1, "desiredState": "running",
				"serverTime": time.Now(), "certificate": map[string]time.Time{"renewAfter": time.Now().Add(time.Hour)},
				"operation": nil, "nextPollAfterSeconds": tc.hint,
			})
		}))
		delay, err := pollAgent(t.Context(), server.Client(), server.URL+pollPath,
			newGuestPollRequest("1", "test", nil), nil, devContainer{}, nil, nil)
		server.Close()
		if err != nil || delay < tc.min || delay >= tc.max {
			t.Errorf("pollAgent(hint %d) = %v, %v, want [%v, %v)", tc.hint, delay, err, tc.min, tc.max)
		}
	}
}

// TestGuestPollDispatchUsesSnapshot checks that a start uses the selected config
// path on both stages and queues timings and a receipt for its own dispatch.
func TestGuestPollDispatchUsesSnapshot(t *testing.T) {
	workspace := t.TempDir()
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("1", 64)
	var calls [][]string
	timings := make(chan launchTimingReport, 128)
	runtime := devContainer{workspace: workspace, launchTiming: timings, run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, args)
		if args[0] == "up" {
			return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
		}
		return []byte(`{"outcome":"success"}`), nil
	}}
	const command = `{"id":"0555292b-088e-4f5b-8ac6-8be6045ae630","version":7,"type":"start",
		"command":"ensure-development-container","arguments":{"repositoryUrl":"https://github.com/example/repo",
		"repositoryRef":"main","devcontainerPath":".devcontainer/custom/devcontainer.json","retainedMounts":[]}}`
	for range 2 {
		if err := applyGuestPoll(t.Context(), journal, runtime, 4, "running", json.RawMessage(command)); err != nil {
			t.Fatal(err)
		}
	}
	input := newGuestPollRequest("1", "test", journal)
	if input.LastOperationID != ensureDispatch().ID || input.LastOperationVersion != 7 ||
		input.Report == nil || input.Report.Status != "succeeded" || input.Report.Evidence.ContainerID != id {
		t.Errorf("newGuestPollRequest(after setup) = %+v, want persisted success for version 7", input)
	}
	wantConfig := filepath.Join(workspace, ".devcontainer", "custom", "devcontainer.json")
	if len(calls) != 2 {
		t.Fatalf("applyGuestPoll() made %d CLI calls, want 2", len(calls))
	}
	for _, call := range calls {
		if !strings.Contains(strings.Join(call, " "), "--config "+wantConfig) {
			t.Errorf("CLI call %q, want explicit config %q", call, wantConfig)
		}
	}
	if len(timings) == 0 {
		t.Error("applyGuestPoll(start) queued no guest timings, want samples for the start")
	}
	for len(timings) > 0 {
		report := <-timings
		if report.OperationID != input.LastOperationID || report.DispatchVersion != 7 {
			t.Errorf("applyGuestPoll(start) timing scope = %q/%d, want %q/7", report.OperationID, report.DispatchVersion, input.LastOperationID)
		}
	}
}

// TestGuestPollDispatchCannotChangeConfig verifies that replayed dispatches
// cannot continue an existing container using another template configuration.
func TestGuestPollDispatchCannotChangeConfig(t *testing.T) {
	workspace := t.TempDir()
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ensureDispatch()
	dispatch.Config = ".devcontainer/one/devcontainer.json"
	if err := journal.accept(dispatch); err != nil {
		t.Fatal(err)
	}
	dispatch.Version++
	dispatch.Config = ".devcontainer/two/devcontainer.json"
	runtime := devContainer{workspace: workspace, run: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("changed dispatch started the CLI")
		return nil, nil
	}}
	if _, err := journal.ensureDevelopment(t.Context(), dispatch, runtime); !errors.Is(err, errGuestDispatchConflict) {
		t.Errorf("ensureDevelopment(changed config) = %v, want a dispatch conflict", err)
	}
}

// TestGuestJournalResumesAfterRestart proves the waitFor evidence survives a
// lost acknowledgment and prevents the required hooks from running again.
func TestGuestJournalResumesAfterRestart(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "operation.json")
	id := strings.Repeat("d", 64)
	dispatch := ensureDispatch()
	var calls []string
	runtime := devContainer{workspace: directory, run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, args[0])
		if args[0] == "up" {
			return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
		}
		return []byte(`{"outcome":"success"}`), nil
	}}

	journal, err := loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	report, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if err != nil || report.Step != "devcontainer.wait_for" || report.Status != "running" ||
		report.Evidence.ContainerID != id || !report.Evidence.WaitForReached || report.Attempt != 1 {
		t.Fatalf("ensureDevelopment(first poll) = (%+v, %v), want persisted waitFor milestone in attempt 1", report, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("operation journal mode = %o, want 600", mode)
	}

	journal, err = loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved := journal.report(); saved != report {
		t.Fatalf("report() after reopen = %+v, want %+v", saved, report)
	}
	// The controller can advance its version after observing progress.
	dispatch.Version++
	report, err = journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if err != nil || report.Status != "succeeded" || report.Step != "devcontainer.lifecycle" ||
		report.Attempt != 1 || !report.Evidence.WaitForReached {
		t.Fatalf("ensureDevelopment(resumed poll) = (%+v, %v), want setup completed in attempt 1", report, err)
	}
	replayed, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if err != nil || replayed != report {
		t.Errorf("ensureDevelopment(replayed poll) = (%+v, %v), want (%+v, nil)", replayed, err, report)
	}
	if want := []string{"up", "run-user-commands"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("CLI calls after restart and replay = %v, want %v", calls, want)
	}
}

// TestGuestJournalFencesStaleWork rejects a stale controller version and a
// delayed dispatch from an earlier workspace generation.
func TestGuestJournalFencesStaleWork(t *testing.T) {
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ensureDispatch()
	if err := journal.accept(dispatch); err != nil {
		t.Fatal(err)
	}
	stale := dispatch
	stale.Version--
	if err := journal.accept(stale); !errors.Is(err, errGuestDispatchConflict) {
		t.Errorf("accept(older version) = %v, want a dispatch conflict", err)
	}
	next := dispatch
	next.Generation++
	if err := journal.advanceGeneration(next.Generation); err != nil {
		t.Fatal(err)
	}
	if got := journal.report(); got.ID != "" {
		t.Errorf("report() after generation advance = %+v, want no operation", got)
	}
	if err := journal.accept(dispatch); !errors.Is(err, errGuestDispatchConflict) {
		t.Errorf("accept(older generation) = %v, want a dispatch conflict", err)
	}
	if err := journal.accept(next); err != nil {
		t.Errorf("accept(new generation) = %v, want success", err)
	}
}

// TestGuestJournalInterruptedHook avoids trusting upstream lifecycle markers
// after a guest crash may have interrupted a hook that already wrote its marker.
func TestGuestJournalInterruptedHook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operation.json")
	journal, err := loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ensureDispatch()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := devContainer{workspace: t.TempDir(), run: func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		cancel()
		return nil, ctx.Err()
	}}
	if _, err := journal.ensureDevelopment(ctx, dispatch, runtime); !errors.Is(err, context.Canceled) {
		t.Fatalf("ensureDevelopment(cancelled hook) = %v, want context.Canceled", err)
	}
	journal, err = loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if request := newGuestPollRequest("1", "test", journal); request.Report != nil || request.LastOperationID != "" {
		t.Errorf("poll during interrupted hook = %+v, want server to redeliver before reporting the interrupted effect", request)
	}
	runtime.run = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("ensureDevelopment resumed uncertain hook without checking its outcome")
		return nil, nil
	}
	report, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if err != nil || report.Status != "failed" || report.Problem != "guest.lifecycle_interrupted" ||
		report.Evidence.WaitForReached {
		t.Errorf("ensureDevelopment(interrupted hook) = (%+v, %v), want reported interruption and no waitFor evidence", report, err)
	}
}

// TestGuestJournalKeepsLaterHookFailure replays a redacted failure without
// changing the connection milestone the controller may already have observed.
func TestGuestJournalKeepsLaterHookFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operation.json")
	journal, err := loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ensureDispatch()
	id := strings.Repeat("e", 64)
	calls := 0
	runtime := devContainer{workspace: t.TempDir(), run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls++
		if args[0] == "up" {
			return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
		}
		return nil, errors.New("secret credential printed by a later hook")
	}}
	if _, err := journal.ensureDevelopment(t.Context(), dispatch, runtime); err != nil {
		t.Fatal(err)
	}
	report, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if err != nil || report.Status != "failed" || report.Step != "devcontainer.lifecycle" ||
		report.Problem != "guest.later_setup_failed" || !report.Evidence.WaitForReached {
		t.Fatalf("ensureDevelopment(later hook failure) = (%+v, %v), want a bounded failure with waitFor evidence", report, err)
	}
	journal, err = loadLocalJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if err != nil || replayed != report || calls != 2 {
		t.Errorf("ensureDevelopment(replayed failure) = (%+v, %v), calls %d, want (%+v, nil), calls 2", replayed, err, calls, report)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret credential") {
		t.Error("guest journal contains raw command failure, want a fixed problem code")
	}
}

func ensureDispatch() guestDispatch {
	return guestDispatch{ID: "0555292b-088e-4f5b-8ac6-8be6045ae630", Generation: 4, Version: 7, Command: "ensure-development-container"}
}

// TestDevContainerOutputLimit exercises stdout through an io.Copy fast path,
// as used by os/exec when capturing output from a child process.
func TestDevContainerOutputLimit(t *testing.T) {
	var output devContainerOutput
	source := struct{ io.Reader }{strings.NewReader(strings.Repeat("x", devContainerOutputMax+1))}
	if _, err := io.Copy(&output, source); err == nil {
		t.Error("io.Copy(CLI stdout over limit) = nil, want an output limit error")
	}
	if got := output.buffer.Len(); got > devContainerOutputMax {
		t.Errorf("CLI stdout retained %d bytes, want at most %d", got, devContainerOutputMax)
	}
}

// TestDevContainerLifecycle runs the required and remaining hooks as separate
// steps so an operation can record the connection gate before later work.
func TestDevContainerLifecycle(t *testing.T) {
	id := strings.Repeat("a", 64)
	workspace := filepath.Join(t.TempDir(), "project")
	source := testCodeServerPackage(t)
	var calls [][]string
	var dockerPath string
	runtime := devContainer{
		workspace:        workspace,
		config:           ".devcontainer/go/devcontainer.json",
		credentials:      true,
		ide:              true,
		codeServerSource: source,
		run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{executable}, args...))
			if executable == "/usr/bin/docker" {
				return json.Marshal([]dockerMount{{Type: "bind", Source: source, Destination: codeServerDir}})
			}
			if args[0] == "up" {
				dockerPath = args[slices.Index(args, "--docker-path")+1]
				content, err := os.ReadFile(dockerPath)
				if err != nil || !strings.Contains(string(content), "type=bind,source="+source+",target="+codeServerDir+",readonly") {
					t.Fatalf("development Docker launcher does not request the read-only bundle: %v", err)
				}
				return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{"waitFor":"postStartCommand"}}`), nil
			}
			if args[0] == "exec" {
				return nil, nil
			}
			return []byte(`{"outcome":"success"}`), nil
		},
	}

	evidence, err := runtime.ensure(t.Context())
	want := containerConnection{ID: id, WaitFor: "postStartCommand"}
	if err != nil || evidence != want {
		t.Fatalf("ensure() = (%+v, %v), want (%+v, nil)", evidence, err, want)
	}
	if err := runtime.finishSetup(t.Context(), evidence); err != nil {
		t.Fatalf("finishSetup(%+v) = %v, want nil", evidence, err)
	}
	wantCalls := [][]string{
		{"/usr/local/bin/devcontainer", "up", "--workspace-folder", workspace, "--docker-path", dockerPath,
			"--docker-compose-path", "/bin/false", "--log-format", "json", "--id-label", "shiftbox.container=development",
			"--mount", "type=bind,source=/run/shiftbox-ide,target=/run/shiftbox-ide",
			"--mount", "type=bind,source=/run/shiftbox-credentials,target=/run/shiftbox-credentials",
			"--mount", "type=bind,source=/run/shiftbox-credentials/shiftbox-launcher,target=/usr/local/bin/shiftbox",
			"--config", workspace + "/.devcontainer/go/devcontainer.json", "--skip-non-blocking-commands",
			"--skip-post-attach", "--include-merged-configuration", "--update-remote-user-uid-default", "off"},
		{"/usr/bin/docker", "container", "inspect", "--format", "{{json .Mounts}}", "--", id},
		{"/usr/local/bin/devcontainer", "exec", "--workspace-folder", workspace, "--docker-path", "/usr/bin/docker",
			"--docker-compose-path", "/bin/false", "--log-format", "json", "--id-label", "shiftbox.container=development",
			"--config", workspace + "/.devcontainer/go/devcontainer.json", "--container-id", id,
			"/bin/sh", "-c", startCodeServer},
		{"/usr/local/bin/devcontainer", "run-user-commands", "--workspace-folder", workspace, "--docker-path", "/usr/bin/docker",
			"--docker-compose-path", "/bin/false", "--log-format", "json", "--id-label", "shiftbox.container=development",
			"--config", workspace + "/.devcontainer/go/devcontainer.json", "--container-id", id, "--skip-post-attach"},
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("ensure() followed by finishSetup() invoked %q, want %q", calls, wantCalls)
	}
	if _, err := os.Stat(dockerPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Docker launcher remained after up: stat error = %v, want os.ErrNotExist", err)
	}
}

// TestDevContainerIDEStartFailure keeps failed launches out of the proxy gate
// and leaves the underlying command output out of the operation evidence.
func TestDevContainerIDEStartFailure(t *testing.T) {
	id := strings.Repeat("a", 64)
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "project"), ide: true, codeServerSource: testCodeServerPackage(t), run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
		if executable == "/usr/bin/docker" {
			return []byte("[]"), nil
		}
		if args[0] == "exec" {
			return nil, errors.New("fixture command contains project data")
		}
		return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
	}}
	if connection, err := runtime.ensure(t.Context()); connection != (containerConnection{}) || err == nil || strings.Contains(err.Error(), "project data") {
		t.Fatalf("ensure after IDE failure = %+v, %v, want no connection and bounded error", connection, err)
	}
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := journal.ensureDevelopment(t.Context(), ensureDispatch(), runtime)
	if err != nil || report.Status != "failed" || report.Problem != "guest.ide_start_failed" || report.Evidence.WaitForReached || !validConfigurationReport(report) {
		t.Fatalf("operation after IDE failure = %+v, %v, want a valid IDE startup failure", report, err)
	}
}

// TestDevContainerRejectsExternalConfiguration keeps controller-supplied config
// paths relative to the checked-out project.
func TestDevContainerRejectsExternalConfiguration(t *testing.T) {
	runtime := devContainer{
		workspace: t.TempDir(),
		config:    "../other/devcontainer.json",
		run: func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("ensure() invoked the CLI for an external configuration")
			return nil, nil
		},
	}
	if evidence, err := runtime.ensure(t.Context()); err == nil || evidence != (containerConnection{}) {
		t.Errorf("ensure(external config) = (%+v, %v), want zero evidence and an error", evidence, err)
	}
}

// TestDevContainerRejectsInvalidEvidence covers command and hook failures,
// malformed output, and unexpected IDs that must never be used as CLI arguments.
func TestDevContainerRejectsInvalidEvidence(t *testing.T) {
	id := strings.Repeat("b", 64)
	for _, test := range []struct {
		name   string
		output string
		err    error
	}{
		{name: "hook exit", err: errors.New("secret from command output")},
		{name: "failure result", output: `{"outcome":"error","message":"secret from command output"}`},
		{name: "external command argument", output: `{"outcome":"success","containerId":"--help","mergedConfiguration":{}}`},
		{name: "missing merged configuration", output: `{"outcome":"success","containerId":"` + id + `"}`},
		{name: "unknown wait stage", output: `{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{"waitFor":"postAttachCommand"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := devContainer{workspace: t.TempDir(), run: func(context.Context, string, ...string) ([]byte, error) {
				return []byte(test.output), test.err
			}}
			evidence, err := runtime.ensure(t.Context())
			if err == nil || evidence != (containerConnection{}) {
				t.Fatalf("ensure() = (%+v, %v), want zero evidence and an error", evidence, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("ensure() forwarded command output in error %q, want a fixed description", err)
			}
		})
	}

	runtime := devContainer{workspace: t.TempDir(), run: func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("finishSetup invoked the CLI with unverified container evidence")
		return nil, nil
	}}
	if err := runtime.finishSetup(t.Context(), containerConnection{ID: "--help"}); err == nil {
		t.Error("finishSetup(invalid container) = nil, want an error")
	}
}

// TestDevContainerLaterHookFailure keeps required hook evidence available
// while returning an independent failure from the remaining hooks.
func TestDevContainerLaterHookFailure(t *testing.T) {
	id := strings.Repeat("c", 64)
	runtime := devContainer{workspace: t.TempDir(), run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "up" {
			return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
		}
		return nil, errors.New("later hook failed")
	}}
	evidence, err := runtime.ensure(t.Context())
	want := containerConnection{ID: id, WaitFor: "updateContentCommand"}
	if err != nil || evidence != want {
		t.Fatalf("ensure() = (%+v, %v), want (%+v, nil)", evidence, err, want)
	}
	if err := runtime.finishSetup(t.Context(), evidence); err == nil {
		t.Error("finishSetup(required hooks passed, later hook failed) = nil, want an error")
	}
}

// TestGuestExecutorWithDevContainerCLI exercises a real prebuilt image and
// Dockerfile, installs a local Feature, and measures which hooks ran at waitFor.
// Run it with SHIFTBOX_TEST_DEVCONTAINER_CLI set to the pinned CLI executable
// and SHIFTBOX_TEST_DEVCONTAINER_IMAGE set to a preloaded glibc Linux image.
func TestGuestExecutorWithDevContainerCLI(t *testing.T) {
	cli := os.Getenv("SHIFTBOX_TEST_DEVCONTAINER_CLI")
	if cli == "" {
		t.Skip("set SHIFTBOX_TEST_DEVCONTAINER_CLI to enable the disposable Docker fixture")
	}
	image := os.Getenv("SHIFTBOX_TEST_DEVCONTAINER_IMAGE")
	if !filepath.IsAbs(cli) || image == "" || strings.ContainsAny(image, " \t\r\n") {
		t.Fatal("set an absolute CLI path and a preloaded Docker image")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	cliVersion, err := exec.CommandContext(t.Context(), cli, "--version").Output()
	if err != nil || strings.TrimSpace(string(cliVersion)) != "0.90.0" {
		t.Fatalf("Dev Container CLI version = %q, %v, want 0.90.0", cliVersion, err)
	}
	if err := exec.CommandContext(t.Context(), docker, "image", "inspect", "--", image).Run(); err != nil {
		t.Fatalf("inspect preloaded image %q: %v", image, err)
	}

	for _, fixture := range []struct {
		name    string
		build   bool
		badHook bool
	}{
		{name: "prebuilt-image"},
		{name: "dockerfile", build: true},
		{name: "required-hook-failure", badHook: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			state := t.TempDir()
			project := filepath.Join(state, "project")
			configDir := filepath.Join(project, ".devcontainer")
			featureDir := filepath.Join(configDir, "local-feature")
			if err := os.MkdirAll(featureDir, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(path, content string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(path, []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(featureDir, "devcontainer-feature.json"), `{"id":"local-feature","version":"1.0.0","name":"Fixture"}`, 0600)
			write(filepath.Join(featureDir, "install.sh"), "#!/bin/sh\nset -eu\ntouch /usr/local/share/shiftbox-feature-installed\n", 0700)
			checkFeature := "test -e /usr/local/share/shiftbox-feature-installed"
			config := map[string]any{
				"image": image, "features": map[string]any{"./local-feature": map[string]any{}},
				"waitFor": "postCreateCommand", "initializeCommand": "echo initialized > lifecycle",
				"updateContentCommand": "echo updated >> lifecycle",
				"postCreateCommand":    "echo required >> lifecycle", "postStartCommand": "echo later >> lifecycle",
				"postAttachCommand": "echo attached >> lifecycle",
			}
			if fixture.build {
				delete(config, "image")
				config["build"] = map[string]string{"dockerfile": "Dockerfile"}
				write(filepath.Join(configDir, "Dockerfile"), "FROM "+image+"\nRUN touch /usr/local/share/shiftbox-dockerfile\n", 0600)
				checkFeature += " && test -e /usr/local/share/shiftbox-dockerfile"
			}
			config["onCreateCommand"] = checkFeature + " && echo created >> lifecycle"
			if fixture.badHook {
				config["postCreateCommand"] = "echo required >> lifecycle && false"
			}
			encoded, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(configDir, "devcontainer.json"), string(encoded), 0600)

			// Isolate Docker objects from workspace agents and parallel test runs.
			label := "shiftbox.executor-fixture=" + filepath.Base(state) + "-" + filepath.Base(filepath.Dir(state))
			t.Cleanup(func() {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
				defer cancel()
				ids, err := exec.CommandContext(cleanupCtx, docker, "ps", "-aq", "--filter", "label="+label).Output()
				if err == nil && len(strings.Fields(string(ids))) != 0 {
					err = exec.CommandContext(cleanupCtx, docker, append([]string{"rm", "--force"}, strings.Fields(string(ids))...)...).Run()
				}
				if err != nil {
					t.Errorf("remove Docker fixture %q: %v", label, err)
				}
			})
			journalPath := filepath.Join(state, "operation.json")
			journal, err := loadLocalJournal(journalPath)
			if err != nil {
				t.Fatal(err)
			}
			dispatch := ensureDispatch()
			dispatch.Config = ".devcontainer/devcontainer.json"
			dispatch.Repository = "https://github.com/example/fixture.git"
			// Native Git checkout and authorization are covered in repository_test.go.
			// Seed the receipt so the real executor uses its production split between
			// bringing up the container and running the remote lifecycle commands.
			receipt := repositoryReceipt(project)
			if err := os.Mkdir(filepath.Dir(receipt), 0700); err != nil {
				t.Fatal(err)
			}
			prepared, err := json.Marshal(repositoryEvidence{
				repositorySource: repositorySource{URL: dispatch.Repository, Config: dispatch.Config},
				Path:             project,
				Commit:           strings.Repeat("a", 40),
			})
			if err != nil {
				t.Fatal(err)
			}
			write(receipt, string(prepared), 0600)
			runtime := devContainer{
				workspace:       project,
				config:          dispatch.Config,
				repository:      &repositoryPreparation{project: project},
				setProjectOwner: func(context.Context, string, int, int) error { return nil },
				run: func(ctx context.Context, executable string, args ...string) ([]byte, error) {
					if executable == "/usr/bin/docker" {
						return runDevContainerCLI(ctx, docker, args...)
					}
					if executable != devContainerCLI {
						t.Fatalf("executor invoked %q, want Docker or the pinned Dev Container CLI", executable)
					}
					args = slices.Clone(args)
					dockerArg, labelArg := slices.Index(args, "--docker-path"), slices.Index(args, "--id-label")
					if dockerArg < 0 || labelArg < 0 || dockerArg+1 == len(args) || labelArg+1 == len(args) {
						t.Fatalf("Dev Container CLI arguments = %q, want an explicit Docker path and workspace label", args)
					}
					args[dockerArg+1], args[labelArg+1] = docker, label
					return runDevContainerCLI(ctx, cli, args...)
				},
			}
			checkHooks := func(want string) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(project, "lifecycle"))
				if err != nil || string(got) != want {
					t.Errorf("lifecycle file = %q, %v, want %q", got, err, want)
				}
			}
			const requiredHooks = "initialized\ncreated\nupdated\nrequired\n"
			report, err := journal.ensureDevelopment(ctx, dispatch, runtime)
			if fixture.badHook {
				if err != nil || report.Status != "failed" || report.Problem != problemRequired || report.Evidence.WaitForReached {
					t.Errorf("ensureDevelopment(required hook failure) = %+v, %v, want bounded failure without waitFor", report, err)
				}
				checkHooks(requiredHooks)
				return
			}
			if err != nil || report.Status != "running" || !report.Evidence.WaitForReached || journal.state.Operation.Connection.WaitFor != "postCreateCommand" {
				t.Fatalf("ensureDevelopment(first dispatch) = %+v, %v, want waitFor evidence", report, err)
			}
			checkHooks(requiredHooks)

			journal, err = loadLocalJournal(journalPath)
			if err != nil {
				t.Fatal(err)
			}
			resumed, err := journal.ensureDevelopment(ctx, dispatch, runtime)
			if err != nil || resumed.Status != "succeeded" || resumed.Attempt != 1 || resumed.Evidence != report.Evidence {
				t.Errorf("ensureDevelopment(after restart) = %+v, %v, want success in the same attempt and container", resumed, err)
			}
			checkHooks(requiredHooks + "later\n")
		})
	}
}

// TestGuestPollContinuesDuringRemainingHooks holds a later hook on the final
// container. The poll loop must still return its accepted gate on redelivery.
func TestGuestPollContinuesDuringRemainingHooks(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("9", 64)
	entered := make(chan struct{})
	runtime := devContainer{earlyReceipt: true, workspace: t.TempDir(), run: func(ctx context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "up" {
			return fmt.Appendf(nil, `{"outcome":"success","containerId":%q,"mergedConfiguration":{}}`, id), nil
		}
		if args[0] == "run-user-commands" && slices.Contains(args, id) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("unexpected command %v", args)
	}}
	dispatch := ensureDispatch()
	if _, err := journal.ensureDevelopment(ctx, dispatch, runtime); err != nil {
		t.Fatal(err)
	}
	_, err = journal.ensureDevelopment(ctx, dispatch, runtime)
	if err != nil {
		t.Fatalf("poll loop during later hook returned %v, want a prompt gate receipt", err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := journal.ensureDevelopment(ctx, dispatch, runtime); err != nil {
		t.Fatal(err)
	}
	got := newGuestPollRequest("1", "current", journal).Report
	if got == nil || got.Status != "running" || !got.Evidence.WaitForReached || got.Evidence.ContainerID != id {
		t.Errorf("poll during later hook = %+v, want accepted final primary", got)
	}
}

// TestNegotiatedGateVerifiesRetainedPrimary rejects a usable home on the
// wrong checkout, and a correctly mounted checkout the developer cannot use.
func TestNegotiatedGateVerifiesRetainedPrimary(t *testing.T) {
	for _, problem := range []string{"wrong checkout", "missing volume", "permission denied", "healthy"} {
		t.Run(problem, func(t *testing.T) {
			project, _ := builtImageWorkspaceFixture(t, "devcontainer.json")
			state := filepath.Dir(project)
			home := filepath.Join(state, "retained-home", "data")
			if err := os.MkdirAll(home, 0700); err != nil {
				t.Fatal(err)
			}
			uid, gid := os.Getuid(), os.Getgid()
			for name, value := range map[string]string{"target": "/home/developer", "owner": homeOwner(uid, gid)} {
				if err := os.WriteFile(filepath.Join(state, "retained-home", name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			id := strings.Repeat("4", 64)
			runtime := devContainer{workspace: project, earlyReceipt: true, retainHome: true, repository: &repositoryPreparation{},
				setProjectOwner: func(context.Context, string, int, int) error { return nil }}
			runtime.run = func(_ context.Context, program string, args ...string) ([]byte, error) {
				switch {
				case program == devContainerCLI && args[0] == "up":
					return fmt.Appendf(nil, `{"outcome":"success","containerId":%q,"mergedConfiguration":{"remoteUser":"developer"}}`, id), nil
				case program == devContainerCLI && args[0] == "run-user-commands":
					return []byte(`{"outcome":"success"}`), nil
				case program == devContainerCLI && args[0] == "exec":
					if !slices.Contains(args, id) || problem == "permission denied" {
						return nil, errors.New("cannot access project")
					}
					return nil, nil
				case program == "/usr/bin/docker" && args[1] == "exec":
					identity := fmt.Sprintf("%d %d\n", uid, gid)
					if strings.Contains(args[len(args)-1], "getent") {
						identity += "/home/developer\n"
					}
					return []byte(identity), nil
				case program == "/usr/bin/docker" && slices.Contains(args, "{{json .HostConfig.Mounts}}"):
					return json.Marshal([]namedVolume{{Type: "volume", Source: "data", Target: "/data"}})
				case program == "/usr/bin/docker" && args[1] == "inspect":
					mounts := []dockerMount{{Type: "bind", Source: home, Destination: "/home/developer", RW: true}}
					if problem != "wrong checkout" {
						mounts = append(mounts, dockerMount{Type: "bind", Source: project, Destination: "/workspaces/project", RW: true})
					}
					if problem != "missing volume" {
						mounts = append(mounts, dockerMount{Type: "volume", Name: "data", Destination: "/data", RW: true})
					}
					return json.Marshal(mounts)
				}
				return nil, fmt.Errorf("unexpected command %q %q", program, args)
			}
			got, err := runtime.ensure(t.Context())
			if problem == "healthy" {
				if err != nil || got.ID != id {
					t.Fatalf("ensure(%s) = %+v, %v, want configured final primary", problem, got, err)
				}
			} else if err == nil || got.ID != "" {
				t.Fatalf("ensure(%s) = %+v, %v, want no entry receipt", problem, got, err)
			}
		})
	}
}

// A reboot may receive a newer version of the same provision or a newer
// generation without the old operation. In both cases reconcile the original
// primary and absolute deadline before releasing service or discarding the
// operation. A completed first-launch claim must survive journal replacement.
func TestDotfilesClaimSurvivesOperationReplacement(t *testing.T) {
	for _, tc := range []struct {
		name             string
		expired, replace bool
	}{
		{name: "provision redelivery"},
		{name: "reboot before deadline", replace: true},
		{name: "reboot after deadline", expired: true, replace: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, dispatch, journal := startupDotfilesFixture(t, func() error { return nil })
			dispatch.DotfilesRepository = "https://github.com/ada/dotfiles.git"
			id := strings.Repeat("4", 64)
			deadline := time.Now().Add(time.Minute).UTC()
			if tc.expired {
				deadline = time.Now().Add(-time.Minute).UTC()
			}
			if err := journal.accept(dispatch); err != nil {
				t.Fatal(err)
			}
			op := *journal.state.Operation
			op.IndependentStartup, op.Phase, op.Connection = true, localDotfilesWait, containerConnection{ID: id, WaitFor: "postCreateCommand"}
			if err := journal.saveOperation(op); err != nil {
				t.Fatal(err)
			}
			if err := journal.savePersonalClaim(dotfilesClaim{Operation: dispatch.ID, Version: dispatch.Version, Generation: dispatch.Generation, Primary: id, Deadline: deadline}); err != nil {
				t.Fatal(err)
			}
			resumed, err := loadLocalJournal(journal.path)
			if err != nil {
				t.Fatal(err)
			}
			runtime.installDotfiles = func(context.Context, string, string, time.Time) string {
				t.Error("resumed an installer that had already been claimed")
				return "installed"
			}
			stops := 0
			runtime.reconcileDotfiles = func(_ context.Context, primary string, until time.Time) error {
				stops++
				if primary != id || !deadline.Equal(until) {
					t.Errorf("reconciliation target %q %s, want original %q %s", primary, until, id, deadline)
				}
				return nil
			}
			if tc.replace {
				if err := applyGuestPoll(t.Context(), resumed, runtime, dispatch.Generation+1, "stopped", nil); err != nil {
					t.Fatal(err)
				}
			} else {
				dispatch.Version++
				report, err := resumed.ensureDevelopment(t.Context(), dispatch, runtime)
				if err != nil || !report.Evidence.WaitForReached || report.DotfilesOutcome != "interrupted" {
					t.Fatalf("resume = %+v, %v", report, err)
				}
			}
			claim, err := resumed.readPersonalClaim()
			want := "interrupted"
			if tc.expired {
				want = "timed_out"
			}
			if err != nil || claim.Outcome != want || !claim.Deadline.Equal(deadline) || stops != 1 {
				t.Fatalf("recovered claim %+v stops=%d err=%v, want original deadline and %s", claim, stops, err, want)
			}
			if err := applyGuestPoll(t.Context(), resumed, runtime, dispatch.Generation+2, "running", nil); err != nil {
				t.Fatal(err)
			}
			after, err := resumed.readPersonalClaim()
			if err != nil || after != claim || stops != 1 {
				t.Errorf("subsequent generation changed terminal claim %+v into %+v (stops=%d err=%v)", claim, after, stops, err)
			}
		})
	}
}
