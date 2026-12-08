package release_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDevContainerReleaseFixtures checks glibc amd64 builds, Feature and
// hook ordering, retry after a required hook failure, and named-volume data
// retention across a container rebuild.
func TestDevContainerReleaseFixtures(t *testing.T) {
	cli := os.Getenv("SHIFTBOX_TEST_DEVCONTAINER_CLI")
	if cli == "" {
		t.Skip("set SHIFTBOX_TEST_DEVCONTAINER_CLI to the pinned Dev Container CLI")
	}
	if !filepath.IsAbs(cli) {
		t.Fatal("Dev Container CLI path must be absolute")
	}
	run := func(t *testing.T, ctx context.Context, executable string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, executable, args...).Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				t.Logf("%s", exit.Stderr)
			}
			t.Fatalf("%s %s failed: %v", filepath.Base(executable), args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(t, t.Context(), cli, "--version"); got != "0.90.0" {
		t.Fatalf("Dev Container CLI version = %q, want 0.90.0", got)
	}

	for _, distro := range []string{"debian", "ubuntu"} {
		t.Run(distro, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			root := t.TempDir()
			copyDevContainerReleaseFixture(t, root, distro)
			configureReleaseFixtureGate(t, root, distro)
			// The volume name is shared by both builds of this disposable
			// workspace but unique across test runs.
			t.Setenv("SHIFTBOX_FIXTURE_VOLUME", "shiftbox-release-"+distro+"-"+filepath.Base(filepath.Dir(root)))
			volume := os.Getenv("SHIFTBOX_FIXTURE_VOLUME")
			label := "shiftbox.release-fixture=" + volume
			args := []string{"--workspace-folder", root, "--id-label", label}
			t.Cleanup(func() {
				cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
				defer stop()
				ids := strings.Fields(run(t, cleanup, "docker", "ps", "-aq", "--filter", "label="+label))
				if len(ids) > 0 {
					run(t, cleanup, "docker", append([]string{"rm", "--force"}, ids...)...)
				}
				if _, err := exec.CommandContext(cleanup, "docker", "volume", "inspect", volume).Output(); err == nil {
					run(t, cleanup, "docker", "volume", "rm", volume)
				}
			})
			check := func(command, want string) {
				t.Helper()
				actual := run(t, ctx, cli, append([]string{"exec"}, append(args, "sh", "-ec", command)...)...)
				if actual != want {
					t.Fatalf("%s evidence = %q, want %q", distro, actual, want)
				}
			}
			up := func(options ...string) string {
				t.Helper()
				result := run(t, ctx, cli, append([]string{"up", "--skip-post-create"}, append(args, options...)...)...)
				var response struct {
					ContainerID string `json:"containerId"`
				}
				if err := json.Unmarshal([]byte(result), &response); err != nil || response.ContainerID == "" {
					t.Fatal("Dev Container CLI did not identify its container")
				}
				return response.ContainerID
			}

			first := up()
			// Mirror the guest's checkout preparation before invoking hooks. The
			// release runner may be root while the configured developer is vscode.
			identity := run(t, ctx, cli, append([]string{"exec"}, append(args, "sh", "-ec",
				`printf '%s:%s\n%s' "$(id -u)" "$(id -g)" "$PWD"`)...)...)
			owner, workspace, ok := strings.Cut(identity, "\n")
			if !ok || !filepath.IsAbs(workspace) || workspace == "/" {
				t.Fatalf("invalid fixture developer and workspace: %q", identity)
			}
			run(t, ctx, "docker", "exec", "--user", "0", first, "chown", "-R", "--", owner, workspace)
			check("test -w . && test -x . && printf writable", "writable")
			commands := append([]string{"run-user-commands", "--skip-non-blocking-commands"}, args...)
			if err := os.WriteFile(filepath.Join(root, "fail-hook"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			// Hold the chosen required command. The CLI invocation cannot return
			// success while it is held, even when the initial container exists.
			if err := os.WriteFile(filepath.Join(root, "hold-hook"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			var out []byte
			finished := make(chan error, 1)
			go func() {
				var err error
				out, err = exec.CommandContext(ctx, cli, commands...).Output()
				finished <- err
			}()
			ticker := time.NewTicker(25 * time.Millisecond)
			defer ticker.Stop()
			for {
				if _, err := os.Stat(filepath.Join(root, "hook-entered")); err == nil {
					break
				}
				select {
				case err := <-finished:
					var exit *exec.ExitError
					if errors.As(err, &exit) {
						t.Logf("Required hook output: %s", exit.Stderr)
					}
					t.Fatalf("CLI completed before entering required hook: %s, %v", out, err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-ticker.C:
				}
			}
			check("test ! -e ready && test ! -e later && cat /etc/os-release | sed -n 's/^ID=//p'", distro)
			if err := os.Remove(filepath.Join(root, "hold-hook")); err != nil {
				t.Fatal(err)
			}
			err := <-finished
			var failed struct {
				Outcome string `json:"outcome"`
			}
			if err == nil || json.Unmarshal(out, &failed) != nil || failed.Outcome != "error" {
				t.Fatal("required hook failure did not stop the fixture before waitFor")
			}
			check("test ! -e ready && test ! -e later && uname -m", "x86_64")
			check("printf retained > /var/lib/shiftbox-fixture/value", "")
			if err := os.Remove(filepath.Join(root, "fail-hook")); err != nil {
				t.Fatal(err)
			}

			check("printf dirty > unfinished.txt", "")
			if second := up("--remove-existing-container"); first == second {
				t.Fatal("fixture retained the original container across rebuild")
			}
			run(t, ctx, cli, commands...)
			check("test -w . && test -e ready && test ! -e later && cat unfinished.txt /var/lib/shiftbox-fixture/value", "dirtyretained")
			run(t, ctx, cli, append([]string{"run-user-commands", "--skip-post-attach"}, args...)...)
			if distro == "debian" {
				check("cat later", "later")
			}
			if distro == "ubuntu" {
				// The explicit postStartCommand must gate the retained container
				// again after a real stop/start. Keep both the edit and the mount.
				check("rm ready && touch fail-hook", "")
				run(t, ctx, "docker", "stop", run(t, ctx, "docker", "ps", "-q", "--filter", "label="+label))
				up()
				if err := exec.CommandContext(ctx, cli, commands...).Run(); err == nil {
					t.Fatal("resumed container skipped a failing required postStartCommand")
				}
				check("test ! -e ready && cat unfinished.txt /var/lib/shiftbox-fixture/value", "dirtyretained")
			}
		})
	}
}

// configureReleaseFixtureGate retains the original image, local Feature and
// mount, and selects the default or explicit hook for this ordering scenario.
func configureReleaseFixtureGate(t *testing.T, root, distro string) {
	t.Helper()
	path := filepath.Join(root, ".devcontainer", "devcontainer.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	delete(config, "postCreateCommand")
	delete(config, "waitFor")
	stage := "updateContentCommand"
	if distro == "ubuntu" {
		stage = "postStartCommand"
		config["waitFor"] = stage
	}
	config[stage] = "touch hook-entered && while test -e hold-hook; do sleep 0.1; done && test ! -e fail-hook && touch ready"
	data, err = json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func copyDevContainerReleaseFixture(t *testing.T, root, distro string) {
	t.Helper()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("fixtures", distro))); err != nil {
		t.Fatal(err)
	}
}
