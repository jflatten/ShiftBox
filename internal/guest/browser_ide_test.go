package guest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
)

// TestBrowserIDEAppliesDevContainerCustomizations checks that project settings
// and extensions reach code-server with the CLI's merged image and Feature data.
func TestBrowserIDEAppliesDevContainerCustomizations(t *testing.T) {
	const response = `{
		"outcome":"success",
		"containerId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"mergedConfiguration":{"customizations":{"vscode":[
			{"extensions":["disabled.extension","yzhang.markdown-all-in-one"],"settings":{"editor.tabSize":2,"terminal.integrated.defaultProfile.linux":"bash"}},
			{"extensions":["openai.chatgpt","-disabled.extension","YZHANG.markdown-all-in-one@3.6.2"],"settings":{"terminal.integrated.defaultProfile.linux":"zsh","[markdown]":{"editor.wordWrap":"on"}}}
		]}}
	}`
	var steps []string
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "project"), ide: true,
		run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
			switch args[0] {
			case "up":
				return []byte(response), nil
			case "container":
				return []byte(`[{"Type":"bind","Source":"` + codeServerPackage + `","Destination":"` + codeServerDir + `","RW":false}]`), nil
			case "exec":
				lastArg := args[len(args)-1]
				switch {
				case lastArg == startCodeServer:
					steps = append(steps, "start")
				case strings.HasPrefix(lastArg, "{"):
					steps = append(steps, "settings")
					var settings map[string]json.RawMessage
					if err := json.Unmarshal([]byte(lastArg), &settings); err != nil {
						t.Fatalf("ensure(customizations) settings: %v", err)
					}
					for key, want := range map[string]string{
						"editor.tabSize": "2", "terminal.integrated.defaultProfile.linux": `"zsh"`,
						"[markdown]": `{"editor.wordWrap":"on"}`,
					} {
						if got := string(settings[key]); got != want {
							t.Errorf("ensure(customizations) setting %q = %s, want %s", key, got, want)
						}
					}
				default:
					steps = append(steps, "extensions")
					var extensions []string
					for _, arg := range args {
						if extension, ok := strings.CutPrefix(arg, "--install-extension="); ok {
							extensions = append(extensions, extension)
						}
					}
					want := []string{"openai.chatgpt", "yzhang.markdown-all-in-one@3.6.2"}
					if slices.Sort(extensions); !slices.Equal(extensions, want) {
						t.Errorf("ensure(customizations) extension requests = %v, want %v", extensions, want)
					}
				}
				return nil, nil
			default:
				t.Fatalf("ensure(customizations) unexpected command: %s %q", executable, args[0])
				return nil, nil
			}
		},
	}
	if _, err := runtime.ensure(t.Context()); err != nil {
		t.Fatalf("ensure(customizations) = %v, want success", err)
	}
	if want := []string{"settings", "extensions", "start"}; !slices.Equal(steps, want) {
		t.Errorf("ensure(customizations) steps = %v, want %v", steps, want)
	}
}

// TestBrowserIDEStartsWhenExtensionInstallFails keeps the editor accessible
// when an extension is unavailable or the registry cannot be reached.
func TestBrowserIDEStartsWhenExtensionInstallFails(t *testing.T) {
	const response = `{
		"outcome":"success",
		"containerId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"mergedConfiguration":{"customizations":{"vscode":[{"extensions":["missing.extension"]}]}}
	}`
	var attemptedInstall, started bool
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "project"), ide: true,
		run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
			switch args[0] {
			case "up":
				return []byte(response), nil
			case "container":
				return []byte(`[{"Type":"bind","Source":"` + codeServerPackage + `","Destination":"` + codeServerDir + `","RW":false}]`), nil
			case "exec":
				if slices.Contains(args, "--install-extension=missing.extension") {
					attemptedInstall = true
					return nil, errors.New("registry did not find the extension")
				}
				started = args[len(args)-1] == startCodeServer
			default:
				t.Fatalf("ensure(missing extension) unexpected command: %s %q", executable, args[0])
			}
			return nil, nil
		},
	}
	if _, err := runtime.ensure(t.Context()); err != nil || !attemptedInstall || !started {
		t.Errorf("ensure(missing extension) = %v, attempted install = %t, started = %t, want success after attempted install", err, attemptedInstall, started)
	}
}

// TestBrowserIDERestart reuses a completed install in the same container and
// installs again when a rebuild creates a replacement container.
func TestBrowserIDERestart(t *testing.T) {
	id := strings.Repeat("a", 64)
	replacement := strings.Repeat("b", 64)
	var copies, starts int
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "project"), codeServerSource: testCodeServerPackage(t), run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
		switch args[0] {
		case "container":
			return []byte("[]"), nil
		case "cp":
			copies++
		case "exec":
			starts++
		default:
			t.Fatalf("unexpected IDE command: %s %q", executable, args)
		}
		return nil, nil
	}}
	for _, container := range []string{id, id, replacement} {
		if err := runtime.startIDE(t.Context(), container, nil); err != nil {
			t.Fatalf("startIDE(%s) = %v, want success", container, err)
		}
	}
	if copies != 2 || starts != 3 {
		t.Errorf("startIDE(original, original, replacement) copied %d times and started %d times, want 2 copies and 3 starts", copies, starts)
	}
}

// TestBrowserIDERetriesInterruptedCopy ensures a partial upload is never
// reused and that installing and starting the IDE have independent deadlines.
func TestBrowserIDERetriesInterruptedCopy(t *testing.T) {
	id := strings.Repeat("a", 64)
	var copies, starts int
	var copyDeadline time.Time
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "project"), codeServerSource: testCodeServerPackage(t), run: func(ctx context.Context, executable string, args ...string) ([]byte, error) {
		if args[0] == "container" {
			return []byte("[]"), nil
		}
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Errorf("IDE command %s %q has no deadline", executable, args[0])
		}
		switch args[0] {
		case "cp":
			copies++
			copyDeadline = deadline
			if time.Until(deadline) <= 2*time.Minute {
				t.Error("IDE copy budget cannot accommodate an upload longer than two minutes")
			}
			if copies == 1 {
				return nil, context.DeadlineExceeded
			}
		case "exec":
			starts++
			if !deadline.Before(copyDeadline) || time.Until(deadline) < time.Minute {
				t.Error("IDE startup did not receive a fresh, separate startup budget")
			}
		default:
			t.Fatalf("unexpected IDE command: %s %q", executable, args)
		}
		return nil, nil
	}}
	if err := runtime.startIDE(t.Context(), id, nil); !errors.Is(err, errBrowserIDE) || starts != 0 {
		t.Fatalf("startIDE(interrupted copy) = %v, starts %d, want IDE failure and zero starts", err, starts)
	}
	for range 2 {
		if err := runtime.startIDE(t.Context(), id, nil); err != nil {
			t.Fatalf("startIDE(retry after interrupted copy) = %v, want success", err)
		}
	}
	if copies != 2 || starts != 2 {
		t.Errorf("startIDE(interrupted copy, retry, restart) copied %d times and started %d times, want 2 copies and 2 starts", copies, starts)
	}
}

// TestBrowserIDEPackageChange forces a reinstall for new package metadata and
// checks that an interrupted update invalidates the previous install's receipt.
func TestBrowserIDEPackageChange(t *testing.T) {
	id := strings.Repeat("a", 64)
	source := testCodeServerPackage(t)
	var copies int
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "project"), codeServerSource: source,
		run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "container" {
				return []byte("[]"), nil
			}
			if args[0] == "cp" {
				copies++
				if copies == 2 {
					return nil, context.DeadlineExceeded
				}
			}
			return nil, nil
		},
	}
	if err := runtime.startIDE(t.Context(), id, nil); err != nil {
		t.Fatalf("startIDE(initial package) = %v, want success", err)
	}
	path := filepath.Join(source, "package.json")
	if err := os.WriteFile(path, []byte(`{"version":"2.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runtime.startIDE(t.Context(), id, nil); !errors.Is(err, errBrowserIDE) || copies != 2 {
		t.Fatalf("startIDE(updated package) = %v with %d copies, want failed second copy", err, copies)
	}
	if err := os.WriteFile(path, []byte(`{"version":"1.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runtime.startIDE(t.Context(), id, nil); err != nil || copies != 3 {
		t.Errorf("startIDE(rolled back package) = %v with %d copies, want successful third copy", err, copies)
	}
}

// TestBrowserIDEMountedBundle checks that a read-only bind starts the IDE
// directly, while a conflicting mount fails before the IDE can start.
func TestBrowserIDEMountedBundle(t *testing.T) {
	source := testCodeServerPackage(t)
	for _, tc := range []struct {
		name   string
		mount  dockerMount
		starts bool
	}{
		{name: "read only", mount: dockerMount{Type: "bind", Source: source, Destination: codeServerDir}, starts: true},
		{name: "writable", mount: dockerMount{Type: "bind", Source: source, Destination: codeServerDir, RW: true}},
		{name: "different source", mount: dockerMount{Type: "bind", Source: "/tmp/unrelated", Destination: codeServerDir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			mounts, err := json.Marshal([]dockerMount{tc.mount})
			if err != nil {
				t.Fatal(err)
			}
			var started bool
			var phases []string
			runtime := devContainer{
				workspace: filepath.Join(state, "project"), codeServerSource: source,
				timing: func(phase string, _ time.Duration, _ string) { phases = append(phases, phase) },
				run: func(_ context.Context, executable string, args ...string) ([]byte, error) {
					switch args[0] {
					case "container":
						return mounts, nil
					case "exec":
						started = true
						return nil, nil
					default:
						t.Fatalf("startIDE(%s) invoked %s %q, want mount inspection and IDE startup only", tc.name, executable, args)
						return nil, nil
					}
				},
			}
			err = runtime.startIDE(t.Context(), strings.Repeat("a", 64), nil)
			if started != tc.starts || (err == nil) != tc.starts {
				t.Errorf("startIDE(%s) started=%t, err=%v, want started=%t and success=%t", tc.name, started, err, tc.starts, tc.starts)
			}
			if _, err := os.Stat(filepath.Join(state, "code-server-install")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("startIDE(%s) legacy receipt stat error = %v, want os.ErrNotExist", tc.name, err)
			}
			if len(phases) == 0 || phases[0] != "ide_mount" {
				t.Errorf("startIDE(%s) phases = %v, want ide_mount first", tc.name, phases)
			}
		})
	}
}

// TestCodeServerDockerLauncher executes the generated shell logic and checks
// that only the development container receives a read-only bundle mount.
func TestCodeServerDockerLauncher(t *testing.T) {
	state := t.TempDir()
	source := filepath.Join(state, "developer's tools")
	runtime := devContainer{workspace: filepath.Join(state, "project"), codeServerSource: source}
	path, err := runtime.codeServerDocker()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(content), `exec /usr/bin/docker "$@"`, `printf '%s\n' "$@"`, 1)
	mount := "type=bind,source=" + source + ",target=" + codeServerDir + ",readonly"
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{
			args: []string{"run", "-l", developmentLabel, "workspace:latest"},
			want: []string{"run", "--mount", mount, "-l", developmentLabel, "workspace:latest"},
		},
		{
			args: []string{"run", "-l", "role=helper", "helper:latest"},
			want: []string{"run", "-l", "role=helper", "helper:latest"},
		},
		{
			args: []string{"buildx", "build", "--label", developmentLabel, "."},
			want: []string{"buildx", "build", "--label", developmentLabel, "."},
		},
	} {
		out, err := exec.CommandContext(t.Context(), "/bin/sh", append([]string{"-c", script, path}, tc.args...)...).Output()
		if err != nil {
			t.Fatalf("Docker launcher %q failed: %v", tc.args, err)
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, tc.want) {
			t.Errorf("Docker launcher %q forwarded %q, want %q", tc.args, got, tc.want)
		}
	}
}

func testCodeServerPackage(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "package.json"), []byte(`{"version":"1.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	return source
}

// TestIDEProbeSkipsAbsentSocket runs the startup probe with a missing socket
// and checks that it avoids spawning the bundled Node runtime.
func TestIDEProbeSkipsAbsentSocket(t *testing.T) {
	probe, _, ok := strings.Cut(startCodeServer, "\nif socket_ready; then")
	if !ok {
		t.Fatal("missing startup probe")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "node"), []byte("#!/bin/sh\ntouch \"$marker\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", probe+`
server=$1; socket=$1/missing; marker=$1/spawned; export marker; ! socket_ready`, "probe", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("absent socket probe: %s: %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "spawned")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("absent socket: Node marker stat = %v, want absent", err)
	}
}

// TestNegotiatedBrowserPreparation holds each prerequisite to make sure the
// current primary cannot serve stale settings or wait for optional extensions.
func TestNegotiatedBrowserPreparation(t *testing.T) {
	id := strings.Repeat("e", 64)
	c := []vsCodeCustomization{{Settings: map[string]json.RawMessage{"editor.tabSize": json.RawMessage("2")}, Extensions: []string{"demo.extension"}}}
	for _, failure := range []string{"", "settings", "bundle", "start", "legacy copy"} {
		t.Run("failure="+failure, func(t *testing.T) {
			var steps []string
			d := devContainer{earlyReceipt: true, workspace: t.TempDir(), codeServerSource: testCodeServerPackage(t)}
			d.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
				var step string
				switch {
				case args[0] == "container":
					if failure == "legacy copy" {
						return []byte("[]"), nil
					}
					if failure != "bundle" {
						return []byte(`[{"Type":"bind","Source":"` + d.codeServerSource + `","Destination":"` + codeServerDir + `","RW":false}]`), nil
					}
					step = "bundle"
				case args[0] == "cp":
					step = "legacy copy"
				case slices.Contains(args, applyCodeServerSettings):
					step = "settings"
				case slices.Contains(args, "--install-extension=demo.extension"):
					step = "extension"
				default:
					step = "start"
					if !strings.Contains(strings.Join(args, " "), ideDirectory+"/"+id+".sock") {
						t.Error("startup could reuse a socket served by a different retained primary")
					}
				}
				steps = append(steps, step)
				if failure == step {
					return nil, errors.New("injected failure")
				}
				return nil, nil
			}
			err := d.startIDE(t.Context(), id, c)
			if (err != nil) != (failure != "") || slices.Contains(steps, "extension") {
				t.Fatalf("startIDE() = %v; steps = %v", err, steps)
			}
			if failure == "" && !slices.Equal(steps, []string{"settings", "start"}) || failure == "settings" && slices.Contains(steps, "start") {
				t.Fatalf("preparation order = %v", steps)
			}
		})
	}
}

// TestVerifiedBrowserExtensions holds Machine settings over a retained backend,
// then verifies one optional install on authoritative acknowledgement. Replacing
// the primary cancels a running install without advertising the old socket.
func TestVerifiedBrowserExtensions(t *testing.T) {
	for _, outcome := range []string{"installed", "failure", "replaced"} {
		t.Run(outcome, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer journal.stopPostGateWork()
			dispatch := ensureDispatch()
			id := strings.Repeat("a", 64)
			op := localOperation{guestDispatch: dispatch, Attempt: 1, Phase: localWaitReached, IndependentStartup: true,
				Connection: containerConnection{ID: id, WaitFor: "updateContentCommand"},
				EditorSettings: []vsCodeCustomization{{Settings: map[string]json.RawMessage{"editor.tabSize": json.RawMessage("2")},
					Extensions: []string{"demo.extension@1.2", "skip.this", "-skip.this"}}}}
			if err := journal.saveOperation(op); err != nil {
				t.Fatal(err)
			}
			setting := make(chan struct{})
			releaseSettings := make(chan struct{})
			installs := make(chan struct{}, 2)
			finishInstall := make(chan struct{})
			cancelled := make(chan struct{})
			runtime := devContainer{workspace: t.TempDir(), ide: true, earlyReceipt: true, run: func(ctx context.Context, _ string, args ...string) ([]byte, error) {
				switch {
				case args[0] == "container":
					return []byte(`[{"Type":"bind","Source":"` + codeServerPackage + `","Destination":"` + codeServerDir + `","RW":false}]`), nil
				case args[0] == "run-user-commands":
					return []byte(`{"outcome":"success"}`), nil
				case slices.Contains(args, applyCodeServerSettings):
					close(setting)
					select {
					case <-releaseSettings:
						return nil, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				case slices.Contains(args, "--install-extension=demo.extension@1.2"):
					if slices.Contains(args, "--install-extension=skip.this") {
						t.Error("excluded extension installed")
					}
					installs <- struct{}{}
					select {
					case <-finishInstall:
						if outcome == "failure" {
							return nil, errors.New("registry failed")
						}
						return nil, nil
					case <-ctx.Done():
						close(cancelled)
						return nil, ctx.Err()
					}
				}
				return nil, nil
			}}
			if _, err := journal.ensureDevelopment(ctx, dispatch, runtime); err != nil {
				t.Fatal(err)
			}
			select {
			case <-setting:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if target := journal.browserTarget(); target != "" {
				t.Fatalf("IDE while settings held = %q", target)
			}
			close(releaseSettings)
			for journal.browserTarget() == "" {
				select {
				case <-journal.postGateWake():
					if err := journal.collectPostGateResults(); err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			wantSocket := filepath.Join(ideDirectory, id+".sock")
			if journal.browserTarget() != wantSocket {
				t.Fatalf("prepared socket = %q", journal.browserTarget())
			}
			if err := journal.startVerifiedExtensions(ctx, runtime, BrowserVerification(dispatch.ID, dispatch.Version+1, dispatch.Generation, id)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-installs:
				t.Fatal("extensions started without current controller verification")
			default:
			}
			ack := BrowserVerification(dispatch.ID, dispatch.Version, dispatch.Generation, id)
			for range 2 {
				if err := journal.startVerifiedExtensions(ctx, runtime, ack); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-installs:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if journal.browserTarget() != wantSocket {
				t.Fatal("ongoing installation disabled prepared browser")
			}
			if outcome == "replaced" {
				stop := dispatch
				stop.ID = "00000000-0000-4000-8000-000000000002"
				stop.Command = "shutdown-for-stop"
				if err := journal.accept(stop); err != nil {
					t.Fatal(err)
				}
				select {
				case <-cancelled:
				default:
					t.Fatal("obsolete installation still running")
				}
				if journal.browserTarget() != "" {
					t.Fatal("stale primary is still selectable")
				}
				return
			}
			close(finishInstall)
			for journal.setup != nil {
				select {
				case <-journal.postGateWake():
					if err := journal.collectPostGateResults(); err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			got := journal.report()
			if !got.Evidence.WaitForReached || got.Evidence.ContainerID != id || journal.browserTarget() != wantSocket ||
				(outcome == "failure") != (got.Problem == problemRemaining) || (outcome == "installed") != (got.Status == "succeeded") {
				t.Fatalf("optional outcome: %+v", got)
			}
			restarted, err := loadLocalJournal(journal.path)
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.stopPostGateWork()
			if err := restarted.startVerifiedExtensions(ctx, runtime, ack); err != nil {
				t.Fatal(err)
			}
			if restarted.setup != nil || restarted.browserTarget() != wantSocket {
				t.Fatal("restart replayed completed install or lost prepared socket")
			}
		})
	}
}

// TestPreparedBrowserForwarding sends successive real streams over the same
// registration while a retained Unix listener is held back, enabled and revoked.
func TestPreparedBrowserForwarding(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sb-browser-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	socket := filepath.Join(dir, "primary.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	served := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_, err = conn.Write([]byte("prepared"))
			conn.Close()
		}
		served <- err
	}()
	allowlist, err := proxy.NewServiceAllowlist("local", 1, []proxy.Service{{Key: "ide", Protocols: []string{"http"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"", socket, ""} {
		client, guest := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			serveTunnelStream(t.Context(), guest, 1, allowlist, map[string]string{"ide": proxy.IDESocket}, nil, func() string { return target })
		}()
		client.SetDeadline(time.Now().Add(2 * time.Second))
		err := proxy.WriteTunnelFrame(client, proxy.StreamHeader{ServiceKey: "ide", RequestID: "browser-test", Protocol: "http"})
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(client)
		client.Close()
		<-done
		if err != nil || (target == socket) != (string(data) == "prepared") {
			t.Fatalf("forwarding %q = %q, %v", target, data, err)
		}
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

// TestMissingBrowserBundleLeavesSharedGateUsable exercises the Docker wrapper
// with a missing guest package. Docker rejects a bind from a nonexistent source.
func TestMissingBrowserBundleLeavesSharedGateUsable(t *testing.T) {
	state := t.TempDir()
	runtime := devContainer{earlyReceipt: true, workspace: filepath.Join(state, "project"), codeServerSource: filepath.Join(state, "missing")}
	wrapper, err := runtime.codeServerDocker()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(content), `exec /usr/bin/docker "$@"`, `printf '%s\n' "$@"`, 1)
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script, wrapper, "run", "-l", developmentLabel, "image")
	out, err := cmd.Output()
	if err != nil || strings.Contains(string(out), "--mount") {
		t.Fatalf("shared Docker run with missing browser package = %q, %v", out, err)
	}
}
