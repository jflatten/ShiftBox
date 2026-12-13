package guest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Dev Container CLI 0.90.0 exec sends child output to its logger in JSON mode.
// The guest must receive the installer's classified result on the raw stdout pipe.
func TestDotfilesExecReturnsInstallerResult(t *testing.T) {
	d := devContainer{workspace: filepath.Join(t.TempDir(), "project")}
	if err := os.MkdirAll(d.retainedHomeData(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.retainedHomeRoot(), "target"), []byte("/home/vscode"), 0600); err != nil {
		t.Fatal(err)
	}
	d.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		format := slices.Index(args, "--log-format")
		if format >= 0 && format+1 < len(args) && args[format+1] == "text" {
			return []byte("installed\n"), nil
		}
		return nil, nil
	}
	got := d.runDotfiles(t.Context(), strings.Repeat("a", 64), "https://github.com/ada/dotfiles", time.Now().Add(time.Minute))
	if got != "installed" {
		t.Fatalf("runDotfiles(successful installer) = %q, want installed", got)
	}
}

// Exercise all root installer names using Git's actual clone and checkout configuration.
// A synthetic Git executable substitutes only the fixture repository's transport.
func TestDotfilesInstallers(t *testing.T) {
	names := []string{"install.sh", "install", "bootstrap.sh", "bootstrap", "setup.sh", "setup"}
	for idx, name := range append(append([]string{}, names...), "no installer") {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			source := t.TempDir()
			for _, file := range names[idx:] {
				script := "#!/bin/sh\n[ ! -t 0 ] && [ ! -t 1 ] && [ ! -t 2 ] && ! read ignored && [ \"$PWD\" = \"$HOME/dotfiles\" ] || exit 1\nprintf '%s' " + file + " >> \"$HOME/result\"\n"
				if err := os.WriteFile(filepath.Join(source, file), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			dotfilesGitFixture(t, source, "")
			repo := "https://github.com/ada/dotfiles.git"
			if idx%2 == 1 {
				repo = "https://bitbucket.org/grace/dotfiles.git"
			}
			calls := 0
			result := installWorkspaceDotfiles(t.Context(), home, repo, io.Discard, func(ctx context.Context, url string) error {
				calls++
				if url != repo {
					t.Errorf("authorization for %q, want %q", url, repo)
				}
				return nil
			})
			want := "installed"
			if idx == len(names) {
				want = "cloned"
			}
			if result != want || calls != 1 {
				t.Fatalf("install(%q) = %q with %d source checks, want %q and 1", name, result, calls, want)
			}
			out, err := os.ReadFile(filepath.Join(home, "result"))
			if want == "installed" && (err != nil || string(out) != name) || want == "cloned" && !os.IsNotExist(err) {
				t.Fatalf("result = %q, %v", out, err)
			}
			host := "github.com"
			if strings.Contains(repo, "bitbucket.org") {
				host = "bitbucket.org"
			}
			for key, want := range map[string]string{"helper": "!" + credentialDirectory + "/shiftbox git credential", "useHttpPath": "true"} {
				cmd := exec.Command("git", "-C", filepath.Join(home, "dotfiles"), "config", "--local", "--get", "credential.https://"+host+"."+key)
				v, err := cmd.Output()
				if err != nil || strings.TrimSpace(string(v)) != want {
					t.Fatalf("saved %s = %q, %v, want %q", key, v, err, want)
				}
			}
		})
	}
}

// A target can predate setup, be a dangling link or appear during the clone.
// Neither the path nor its contents may be overwritten, followed or executed.
func TestDotfilesPreserveTarget(t *testing.T) {
	for _, tc := range []string{"file", "directory", "symlink", "concurrent directory"} {
		t.Run(tc, func(t *testing.T) {
			home := t.TempDir()
			target := filepath.Join(home, "dotfiles")
			create := func() error {
				switch tc {
				case "file":
					return os.WriteFile(target, []byte("personal"), 0600)
				case "symlink":
					return os.Symlink("missing", target)
				default:
					return os.Mkdir(target, 0700)
				}
			}
			repo := t.TempDir()
			if err := os.WriteFile(filepath.Join(repo, "install"), []byte("#!/bin/sh\ntouch \"$HOME/unwanted\"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			dotfilesGitFixture(t, repo, "")
			if tc != "concurrent directory" {
				if err := create(); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			result := installWorkspaceDotfiles(t.Context(), home, "https://github.com/ada/dotfiles.git", io.Discard, func(context.Context, string) error { calls++; return create() })
			expected := 0
			if tc == "concurrent directory" {
				expected = 1
			}
			if result != "skipped" || calls != expected {
				t.Fatalf("existing %s = %q (%d authorizations), want skipped (%d)", tc, result, calls, expected)
			}
			if _, err := os.Lstat(target); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(home, "unwanted")); !os.IsNotExist(err) {
				t.Fatal("existing target installed or replaced")
			}
			if _, err := os.Stat(filepath.Join(target, ".git")); err == nil {
				t.Fatal("existing target was populated")
			}
		})
	}
}

// An anonymously readable transport cannot bypass the owner's failed provider check;
// a clone failure leaves no partial target and an unexecutable first match cannot fall through.
func TestDotfilesFailures(t *testing.T) {
	for _, tc := range []string{"access_failed", "clone_failed", "install_failed"} {
		t.Run(tc, func(t *testing.T) {
			home, source := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(source, "install.sh"), []byte("exit 0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "setup"), []byte("#!/bin/sh\ntouch \"$HOME/unwanted\"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			before := ""
			if tc == "clone_failed" {
				before = "exit 1"
			}
			if tc == "access_failed" {
				before = "touch \"$HOME/unwanted\""
			}
			dotfilesGitFixture(t, source, before)
			result := installWorkspaceDotfiles(t.Context(), home, "https://github.com/ada/dotfiles.git", io.Discard, func(context.Context, string) error {
				if tc == "access_failed" {
					return errors.New("disconnected")
				}
				return nil
			})
			if result != tc {
				t.Fatalf("install = %q, want %q", result, tc)
			}
			if _, err := os.Stat(filepath.Join(home, "unwanted")); !os.IsNotExist(err) {
				t.Fatal("unauthorized fetch or fallback installer ran")
			}
			stages, err := filepath.Glob(filepath.Join(home, ".shiftbox-dotfiles-*"))
			if err != nil || len(stages) != 0 {
				t.Fatalf("left staging paths %q, %v", stages, err)
			}
			if tc != "install_failed" {
				if _, err := os.Stat(filepath.Join(home, "dotfiles")); !os.IsNotExist(err) {
					t.Fatal("failed clone published a target")
				}
			}
		})
	}
}

func dotfilesGitFixture(t *testing.T, source, beforeClone string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.test", "commit", "-q", "--allow-empty", "-m", "fixture"}} {
		cmd := exec.Command(git, args...)
		cmd.Dir = source
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture git %v = %q, %v", args, out, err)
		}
	}
	bin := t.TempDir()
	// Keep all clone options, including the repo-local credential helper. The final two
	// arguments are the remote URL and staging directory. The fixture transport stays local.
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
*" clone "*)
unset GIT_ALLOW_PROTOCOL
%s
exec "%s" -c "url.file://%s.insteadOf=https://github.com/ada/dotfiles.git" -c "url.file://%s.insteadOf=https://bitbucket.org/grace/dotfiles.git" -c protocol.file.allow=always "$@"
;;
*) exec "%s" "$@" ;;
esac
`, beforeClone, git, source, source, git)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

// The same deadline covers a long-running installer and a child which would otherwise write after the timeout.
func TestDotfilesInstallDeadline(t *testing.T) {
	source, home := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\ntouch \"$HOME/started\"\n(sleep 2 && touch \"$HOME/late\") &\nwait\n"
	if err := os.WriteFile(filepath.Join(source, "install"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	dotfilesGitFixture(t, source, "")
	ctx, cancel := context.WithTimeout(t.Context(), 1250*time.Millisecond)
	defer cancel()
	result := installWorkspaceDotfiles(ctx, home, "https://github.com/ada/dotfiles.git", io.Discard, func(context.Context, string) error { return nil })
	if result != "timed_out" {
		t.Fatalf("blocked installer = %q, want timed_out", result)
	}
	if _, err := os.Stat(filepath.Join(home, "started")); err != nil {
		t.Fatalf("installer never started: %v", err)
	}
	time.Sleep(time.Second)
	if _, err := os.Stat(filepath.Join(home, "late")); !os.IsNotExist(err) {
		t.Fatal("installer child survived the terminal outcome")
	}
}

// A failing installer can write diagnostics on both descriptors, including
// a line resembling a success result. None may replace the actual outcome.
func TestDotfilesInstallerStreamsOutput(t *testing.T) {
	source, home := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "install.sh"), []byte("#!/bin/sh\necho installed\necho broken >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	dotfilesGitFixture(t, source, "echo cloning >&2")
	var output strings.Builder
	got := installWorkspaceDotfiles(t.Context(), home, "https://github.com/ada/dotfiles.git", &output, func(context.Context, string) error { return nil })
	if got != "install_failed" || !strings.Contains(output.String(), "cloning") || !strings.Contains(output.String(), "installed\nbroken") {
		t.Errorf("installWorkspaceDotfiles(failing installer) = %q, %q, want install_failed and clone plus installer output", got, output.String())
	}
}
