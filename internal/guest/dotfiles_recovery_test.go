package guest

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A real container process owns the original deadline and process group. The
// control command can recover it after its VM caller disappears, or arrive
// before a delayed install. Partial home changes survive every terminal result.
func TestDotfilesContainerRecovery(t *testing.T) {
	requireDotfilesContainer(t)
	for _, tc := range []struct {
		name, script, result string
		cancel, expire       bool
	}{
		{name: "nonzero", script: "touch \"$HOME/partial\"; exit 17", result: "install_failed"},
		{name: "clone fails", result: "clone_failed"},
		{name: "shared deadline exhausted", result: "timed_out", expire: true},
		{name: "agent restart after project readiness", script: "touch \"$HOME/partial\"; (sleep 1 && touch \"$HOME/late\") & wait", result: "interrupted", cancel: true},
		{name: "blocked with descendant", script: "touch \"$HOME/partial\"; setsid sh -c 'sleep 2 && touch \"$HOME/late\"' & wait", result: "timed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const repository = "https://github.com/ada/dotfiles.git"
			subscribeDotfilesCredentials(t, repository, "fixture-token")
			source, home := t.TempDir(), t.TempDir()
			if tc.script != "" {
				if err := os.WriteFile(filepath.Join(source, "install"), []byte("#!/bin/sh\n"+tc.script+"\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			before := ""
			if tc.result == "clone_failed" {
				before = "exit 1"
			}
			dotfilesGitFixture(t, source, before)
			deadline := time.Now().Add(10 * time.Second)
			if tc.expire {
				deadline = time.Now().Add(-time.Second)
			} else if tc.result == "timed_out" {
				deadline = time.Now().Add(1200 * time.Millisecond)
			}
			id := strconv.FormatInt(deadline.UnixNano(), 10)
			cmd := exec.CommandContext(t.Context(), dotfilesExecutable, "dotfiles-install", id, home, repository)
			type result struct {
				out []byte
				err error
			}
			done := make(chan result, 1)
			go func() { out, err := cmd.CombinedOutput(); done <- result{out, err} }()
			if tc.cancel {
				for {
					if _, err := os.Stat(filepath.Join(home, "partial")); err == nil {
						break
					}
					select {
					case r := <-done:
						t.Fatalf("worker ended before writing partial state: %q, %v", r.out, r.err)
					case <-time.After(5 * time.Millisecond):
						if !time.Now().Before(deadline) {
							t.Fatal("worker never wrote partial state")
						}
					}
				}
				stop := exec.CommandContext(t.Context(), dotfilesExecutable, "dotfiles-stop", id)
				// A partially installed shell profile can change TMPDIR before re-entry.
				stop.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
				if out, err := stop.CombinedOutput(); err != nil {
					t.Fatalf("reconcile worker = %q, %v", out, err)
				}
				// Even a delayed original exec cannot start side effects after the stop returned.
				second := exec.CommandContext(t.Context(), dotfilesExecutable, "dotfiles-install", id, t.TempDir(), repository)
				if out, err := second.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "interrupted" {
					t.Fatalf("late start = %q, %v", out, err)
				}
			}
			got := <-done
			if got.err != nil || strings.TrimSpace(string(got.out)) != tc.result {
				t.Fatalf("worker = %q, %v, want %s", got.out, got.err, tc.result)
			}
			if tc.script != "" {
				if _, err := os.Stat(filepath.Join(home, "partial")); err != nil {
					t.Fatal("lost partial home state", err)
				}
				if _, err := os.Stat(filepath.Join(home, "dotfiles", ".git")); err != nil {
					t.Fatal("lost published checkout", err)
				}
			}
			if tc.cancel || tc.name == "blocked with descendant" {
				time.Sleep(1200 * time.Millisecond)
				if _, err := os.Stat(filepath.Join(home, "late")); !os.IsNotExist(err) {
					t.Fatal("child wrote after terminal outcome")
				}
			}
		})
	}
}

func requireDotfilesContainer(t *testing.T) {
	t.Helper()
	if os.Getenv("SHIFTBOX_DOTFILES_CONTAINER_TEST") != "1" {
		t.Skip("requires the mounted Linux workspace command and credentials directory")
	}
	if os.Getuid() == 0 {
		t.Fatal("container qualification must run as the configured developer")
	}
}

func subscribeDotfilesCredentials(t *testing.T, repository, token string) *atomic.Int32 {
	t.Helper()
	listener, err := net.Listen("unix", SecretSocketPath)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/git" || !SameGitRepository(r.Header.Get(GitRepositoryHeader), repository) {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		calls.Add(1)
		fmt.Fprintf(w, `{"name":"git","value":%q}`, token)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return &calls
}

// Exercise Git's real HTTP challenge, mounted helper and owner-scoped socket
// for clone and a subsequent ordinary pull. All network traffic stays on
// loopback. The fake repository requires the correct provider username.
func TestDotfilesContainerPrivateCheckout(t *testing.T) {
	requireDotfilesContainer(t)
	for _, host := range []string{"github.com", "bitbucket.org"} {
		t.Run(host, func(t *testing.T) {
			const token = "fixture-repository-credential"
			repo := "https://" + host + "/ada/dotfiles.git"
			calls := subscribeDotfilesCredentials(t, repo, token)
			source, home := t.TempDir(), t.TempDir()
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			runGit := func(args ...string) {
				t.Helper()
				cmd := exec.Command(realGit, args...)
				cmd.Dir = source
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("fixture git %s: %q, %v", args[0], out, err)
				}
			}
			runGit("init", "-q", "-b", "main")
			runGit("-c", "user.name=Fixture", "-c", "user.email=test@example.test", "commit", "-q", "--allow-empty", "-m", "first")
			runGit("update-server-info")
			content := http.StripPrefix("/ada/dotfiles.git", http.FileServer(http.Dir(filepath.Join(source, ".git"))))
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				username := "x-access-token"
				if host == "bitbucket.org" {
					username = "x-token-auth"
				}
				user, password, ok := r.BasicAuth()
				if !ok || user != username || password != token {
					w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				content.ServeHTTP(w, r)
			}))
			defer server.Close()
			// CONNECT preserves Git's canonical remote host and credential path while
			// directing its TLS session into the fixture, including for the later pull.
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodConnect || r.Host != host+":443" {
					http.Error(w, "forbidden", 403)
					return
				}
				backend, err := net.Dial("tcp", server.Listener.Addr().String())
				if err != nil {
					t.Error(err)
					return
				}
				defer backend.Close()
				conn, buf, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				fmt.Fprint(buf, "HTTP/1.1 200 OK\r\n\r\n")
				buf.Flush()
				go io.Copy(backend, conn)
				io.Copy(conn, backend)
			}))
			defer proxy.Close()
			bin := t.TempDir()
			program := fmt.Sprintf("#!/bin/sh\nexec %q -c http.proxy=%q -c http.sslVerify=false \"$@\"\n", realGit, proxy.URL)
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(program), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			cmd := exec.CommandContext(t.Context(), dotfilesExecutable, "dotfiles-install", strconv.FormatInt(time.Now().Add(time.Minute).UnixNano(), 10), home, repo)
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != "cloned\n" || calls.Load() < 2 {
				t.Fatalf("private clone = %q, %v, %d credential checks", out, err, calls.Load())
			}
			before := calls.Load()
			if err := os.WriteFile(filepath.Join(source, "pulled-marker"), []byte("updated"), 0600); err != nil {
				t.Fatal(err)
			}
			runGit("add", "pulled-marker")
			runGit("-c", "user.name=Fixture", "-c", "user.email=test@example.test", "commit", "-q", "-m", "second")
			runGit("update-server-info")
			pull := exec.CommandContext(t.Context(), "git", "-C", filepath.Join(home, "dotfiles"), "pull", "--ff-only")
			if out, err := pull.CombinedOutput(); err != nil {
				t.Fatalf("git pull failed: %q %v", out, err)
			}
			data, err := os.ReadFile(filepath.Join(home, "dotfiles", "pulled-marker"))
			if err != nil || string(data) != "updated" || calls.Load() <= before {
				t.Fatalf("ordinary pull = %q, %v (credential checks %d -> %d)", data, err, before, calls.Load())
			}
			config, err := os.ReadFile(filepath.Join(home, "dotfiles", ".git", "config"))
			if err != nil || strings.Contains(string(config), token) {
				t.Fatal("private credential was persisted or checkout missing")
			}
		})
	}
}

// Recovery must still reach the worker after an installer breaks the shell
// profile or the project configuration changes. Docker exec can use the saved
// numeric developer identity without invoking the user's shell a second time.
func TestDotfilesRecoveryUsesRetainedIdentity(t *testing.T) {
	d, _, _ := startupDotfilesFixture(t, func() error { return nil })
	id := strings.Repeat("a", 64)
	deadline := time.Now().UTC()
	d.run = func(_ context.Context, program string, args ...string) ([]byte, error) {
		want := []string{"container", "exec", "--user", homeOwner(os.Getuid(), os.Getgid()), "--", id, dotfilesExecutable, "dotfiles-stop", strconv.FormatInt(deadline.UnixNano(), 10)}
		if program != "/usr/bin/docker" || !slices.Equal(args, want) {
			t.Errorf("cleanup invoked %q %q, want direct exec %q", program, args, want)
		}
		return nil, nil
	}
	if err := d.stopDotfiles(t.Context(), id, deadline); err != nil {
		t.Fatal(err)
	}
}
