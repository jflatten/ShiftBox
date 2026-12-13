package guest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestGuestPollPreparesRepository verifies the production poll path runs
// repository preparation before any Dev Container automation.
func TestGuestPollPreparesRepository(t *testing.T) {
	state := t.TempDir()
	project := filepath.Join(state, "project")
	journal, err := loadLocalJournal(filepath.Join(state, "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	var gitCalls int
	var log strings.Builder
	runtime := devContainer{
		logOutput: func(text string) { log.WriteString(text) },
		workspace: project,
		repository: &repositoryPreparation{
			project: project,
			token:   func(context.Context, string) (string, error) { return "fixture-owner-token", nil },
			run: func(_ context.Context, dir, _ string, args ...string) ([]byte, error) {
				gitCalls++
				switch args[0] {
				case "clone":
					return nil, os.Mkdir(filepath.Join(dir, ".git"), 0700)
				case "reset":
					return nil, nil
				case "rev-parse":
					return []byte(strings.Repeat("b", 40)), nil
				default:
					t.Fatalf("unexpected Git command %q", args)
					return nil, nil
				}
			},
		},
		run: func(_ context.Context, executable string, _ ...string) ([]byte, error) {
			if _, err := os.Stat(repositoryReceipt(project)); err != nil {
				t.Fatalf("Dev Container setup started before repository receipt was committed: %v", err)
			}
			if executable == "/usr/bin/docker" {
				return []byte(strconv.Itoa(os.Getuid()) + " " + strconv.Itoa(os.Getgid())), nil
			}
			return []byte(`{"outcome":"success","containerId":"` + strings.Repeat("1", 64) + `","mergedConfiguration":{}}`), nil
		},
	}
	const dispatch = `{"id":"0555292b-088e-4f5b-8ac6-8be6045ae630","version":7,"type":"provision",
		"command":"ensure-development-container","arguments":{"repositoryUrl":"https://github.com/example/repo.git",
		"devcontainerPath":"devcontainer.json","retainedMounts":[]}}`
	if err := applyGuestPoll(t.Context(), journal, runtime, 4, "running", json.RawMessage(dispatch)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"git clone", "git reset", "repository preparation succeeded", "required hooks succeeded"} {
		if !strings.Contains(log.String(), want) || strings.Contains(log.String(), "fixture-owner-token") {
			t.Errorf("applyGuestPoll(checkout) = %q, want %q without credentials", log.String(), want)
		}
	}
	if report := journal.report(); gitCalls != 3 || !report.Evidence.WaitForReached {
		t.Errorf("repository Git calls = %d, report = %+v, want 3 Git calls followed by waitFor", gitCalls, report)
	}
}

// TestGuestPollStopsAtRepositoryFailure preserves a bounded report and never
// executes project automation when Git authorization or checkout fails.
func TestGuestPollStopsAtRepositoryFailure(t *testing.T) {
	state := t.TempDir()
	journal, err := loadLocalJournal(filepath.Join(state, "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ensureDispatch()
	dispatch.Repository = "https://github.com/example/repo.git"
	dispatch.Config = "devcontainer.json"
	var log strings.Builder
	runtime := devContainer{
		logOutput: func(text string) { log.WriteString(text) },
		repository: &repositoryPreparation{
			project: filepath.Join(state, "project"),
			token: func(context.Context, string) (string, error) {
				return "", errors.New("credential provider printed fixture-secret-value")
			},
		},
		run: func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("failed repository preparation started project automation")
			return nil, nil
		},
	}
	report, err := journal.ensureDevelopment(t.Context(), dispatch, runtime)
	if !strings.Contains(log.String(), "repository preparation failed") || strings.Contains(log.String(), "fixture-secret-value") {
		t.Errorf("ensureDevelopment(authorization failure) = %q, want classified failure", log.String())
	}
	if err != nil || report.Status != "failed" || report.Problem != "guest.repository_preparation_failed" ||
		report.Evidence.WaitForReached || !validConfigurationReport(report) {
		t.Errorf("ensureDevelopment(repository failure) = (%+v, %v), want a bounded repository failure", report, err)
	}
}

// TestGuestGitAccessToken reads an owner token over the controller HTTPS
// client and rejects responses containing additional credentials.
func TestGuestGitAccessToken(t *testing.T) {
	path := "/internal/v1/guest/git/github:access-token"
	responses := make(chan string, 2)
	responses <- `{"accessToken":"fixture-owner-token"}`
	responses <- `{"accessToken":"fixture-owner-token","refreshToken":"fixture-refresh-token"}`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get(GitRepositoryHeader) != "https://bitbucket.org/team/tool.git" {
			t.Error("unexpected Git access token request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(<-responses))
	}))
	defer server.Close()
	endpoint := server.URL + pollPath
	if got, err := requestGitToken(t.Context(), server.Client(), endpoint, "https://bitbucket.org/team/tool.git"); err != nil || got != "fixture-owner-token" {
		t.Errorf("guestGitAccessToken(valid response) = (%q, %v), want the current owner token", got, err)
	}
	if got, err := requestGitToken(t.Context(), server.Client(), endpoint, "https://bitbucket.org/team/tool.git"); err == nil || got != "" {
		t.Errorf("guestGitAccessToken(refresh token present) = (%q, %v), want denial with no token", got, err)
	}
}

// TestPrepareRepository checks out real Git branches, tags, and commits and
// verifies that redelivery preserves subsequent developer changes.
func TestPrepareRepository(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	gitAt := func(t *testing.T, dir string, args ...string) string {
		t.Helper()
		result, err := exec.CommandContext(t.Context(), git, append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v = %q, %v, want success", args, result, err)
		}
		return strings.TrimSpace(string(result))
	}
	gitAt(t, source, "init", "--initial-branch=main")
	gitAt(t, source, "config", "user.email", "fixture@example.test")
	gitAt(t, source, "config", "user.name", "ShiftBox fixture")
	writeFile := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(source, "devcontainer.json"), "{}")
	writeFile(t, filepath.Join(source, "project.txt"), "initial")
	gitAt(t, source, "add", ".")
	gitAt(t, source, "-c", "commit.gpgsign=false", "commit", "-m", "initial")
	initial := gitAt(t, source, "rev-parse", "HEAD")
	gitAt(t, source, "-c", "tag.gpgSign=false", "tag", "v1")
	gitAt(t, source, "switch", "-c", "feature/nested")
	writeFile(t, filepath.Join(source, "project.txt"), "feature")
	gitAt(t, source, "-c", "commit.gpgsign=false", "commit", "-am", "feature")
	feature := gitAt(t, source, "rev-parse", "HEAD")
	gitAt(t, source, "switch", "main")

	for _, test := range []struct{ name, ref, commit, branch string }{
		{"default branch", "", initial, "main"},
		{"named branch", "feature/nested", feature, "feature/nested"},
		{"explicit branch", "refs/heads/feature/nested", feature, "feature/nested"},
		{"tag", "v1", initial, "HEAD"},
		{"explicit tag", "refs/tags/v1", initial, "HEAD"},
		{"commit", initial, initial, "HEAD"},
	} {
		t.Run(test.name, func(t *testing.T) {
			project := filepath.Join(t.TempDir(), "project")
			var tokenCalls int
			repo := repositoryPreparation{
				project: project,
				token: func(context.Context, string) (string, error) {
					tokenCalls++
					return "fixture-access-token", nil
				},
				run: func(ctx context.Context, dir, token string, args ...string) ([]byte, error) {
					if len(args) > 0 && args[0] == "clone" {
						if token != "fixture-access-token" || args[len(args)-2] != "https://github.com/example/repo.git" {
							t.Fatal("clone did not use the approved repository and current owner token")
						}
						args[len(args)-2] = source
					}
					return exec.CommandContext(ctx, git, append([]string{"-C", dir}, args...)...).Output()
				},
			}
			input := repositorySource{URL: "https://github.com/example/repo.git", Ref: test.ref, Config: "devcontainer.json"}
			evidence, err := repo.prepare(t.Context(), input)
			if err != nil || evidence.Commit != test.commit || evidence.Path != project {
				t.Fatalf("prepare(%q) = (%+v, %v), want commit %s in %s", test.ref, evidence, err, test.commit, project)
			}
			if branch := gitAt(t, project, "rev-parse", "--abbrev-ref", "HEAD"); branch != test.branch {
				t.Errorf("checkout(%q) on %q, want %q", test.ref, branch, test.branch)
			}
			writeFile(t, filepath.Join(project, "project.txt"), "uncommitted work")
			replayed, err := repo.prepare(t.Context(), input)
			if err != nil || replayed != evidence || tokenCalls != 1 {
				t.Errorf("prepare(replay) = (%+v, %v), token calls %d, want (%+v, nil) and 1 call", replayed, err, tokenCalls, evidence)
			}
			content, err := os.ReadFile(filepath.Join(project, "project.txt"))
			if err != nil || string(content) != "uncommitted work" {
				t.Errorf("project.txt after replay = %q, %v, want uncommitted work", content, err)
			}
		})
	}
}

// TestPrepareRepositoryRejectsUnknownTree verifies a retained project cannot
// be silently replaced and Git failures do not publish a partial worktree.
func TestPrepareRepositoryRejectsUnknownTree(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "project")
	repo := repositoryPreparation{
		project: project,
		token:   func(context.Context, string) (string, error) { return "fixture-secret-value", nil },
		run: func(context.Context, string, string, ...string) ([]byte, error) {
			return nil, errors.New("git emitted fixture-secret-value")
		},
	}
	input := repositorySource{URL: "https://github.com/example/repo.git", Ref: "main", Config: "devcontainer.json"}
	if _, err := repo.prepare(t.Context(), input); err == nil || strings.Contains(err.Error(), "fixture-secret-value") {
		t.Errorf("prepare(failed clone) = %v, want a redacted error", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("failed clone left %v, %v, want empty staging directory", entries, err)
	}
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	repo.token = func(context.Context, string) (string, error) {
		t.Fatal("prepare attempted authentication before reconciling the retained tree")
		return "", nil
	}
	if _, err := repo.prepare(t.Context(), input); err == nil {
		t.Error("prepare(unknown retained tree) = nil, want refusal")
	}
}

// TestBitbucketCheckoutIdentity distinguishes same-named repositories on different
// hosts and requires an owner credential before a new Bitbucket checkout.
func TestBitbucketCheckoutIdentity(t *testing.T) {
	const repo = "https://bitbucket.org/example/repo.git"
	if !SameGitRepository(repo, "https://bitbucket.org/Example/Repo") || SameGitRepository(repo, "https://github.com/example/repo.git") {
		t.Fatal("SameGitRepository did not bind the Bitbucket repository to its host and owner")
	}
	called := false
	prep := repositoryPreparation{project: filepath.Join(t.TempDir(), "project"), token: func(context.Context, string) (string, error) {
		called = true
		return "", ErrGitReconnect
	}}
	_, err := prep.prepare(t.Context(), repositorySource{URL: repo, Config: ".devcontainer/devcontainer.json"})
	if !called || err == nil {
		t.Errorf("prepare(Bitbucket without owner token) = %v, token called %t, want credential check and failed checkout", err, called)
	}
}

// TestBitbucketBootstrapHeader checks the nonpersistent HTTP header Git applies
// to clone and fetch and ensures the other provider cannot receive that header.
func TestBitbucketBootstrapHeader(t *testing.T) {
	const repo = "https://bitbucket.org/team/tool.git"
	dir := t.TempDir()
	check := func(repository, wantUser, other string) {
		t.Helper()
		args := []string{"config", "--get-urlmatch", "http.extraheader", repository}
		got, err := runRepositoryGit(t.Context(), dir, repository, "fixture-token", nil, args...)
		want := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":fixture-token"))
		if err != nil || strings.TrimSpace(string(got)) != want {
			t.Errorf("bootstrap header for %s = %q, %v, want %q", repository, got, err, want)
		}
		args[len(args)-1] = other
		got, err = runRepositoryGit(t.Context(), dir, repository, "fixture-token", nil, args...)
		if err == nil || len(got) != 0 {
			t.Errorf("bootstrap header for %s when cloning %s = %q, %v, want absent", other, repository, got, err)
		}
	}
	check(repo, "x-token-auth", "https://github.com/team/tool.git")
	check("https://github.com/team/tool.git", "x-access-token", repo)
}

// TestInstalledGitHelper uses an actual checkout and Git credential
// lookup to verify IDE and terminal clients inherit the repo path and helper.
func TestInstalledGitHelper(t *testing.T) {
	t.Run("GitHub", func(t *testing.T) {
		const repo = "https://github.com/team/tool.git"
		testInstalledGitHelper(t, repo, repo, "github.com", "x-access-token")
	})
	t.Run("Bitbucket", func(t *testing.T) {
		testInstalledGitHelper(t, "https://bitbucket.org/team/tool.git", "https://BITBUCKET.org/Team/Tool/", "bitbucket.org", "x-token-auth")
	})
}

func testInstalledGitHelper(t *testing.T, repo, projectURL, host, username string) {
	t.Helper()
	source := t.TempDir()
	git := func(dir string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		return cmd
	}
	if err := git(source, "init", "--bare", "--initial-branch=main").Run(); err != nil {
		t.Fatal(err)
	}
	prep := repositoryPreparation{
		project: filepath.Join(t.TempDir(), "checkout"),
		token: func(_ context.Context, expected string) (string, error) {
			if expected != projectURL {
				t.Fatalf("bootstrap requested %q, want %q", expected, projectURL)
			}
			return "bootstrap-fixture", nil
		},
		run: func(_ context.Context, dir, token string, args ...string) ([]byte, error) {
			switch args[0] {
			case "clone":
				if args[len(args)-2] != repo {
					t.Fatalf("checkout URL = %q, want %q", args[len(args)-2], repo)
				}
				for i, arg := range args {
					if arg == repo {
						args[i] = source
					}
				}
			case "reset": // The bare fixture has no commits.
				return nil, nil
			case "rev-parse":
				return []byte(strings.Repeat("1", 40)), nil
			}
			return git(dir, args...).Output()
		},
	}
	input := repositorySource{URL: projectURL, Config: "devcontainer.json"}
	evidence, err := prep.prepare(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(evidence.Path, ".git", "config"))
	if err != nil || strings.Contains(string(config), "bootstrap-fixture") || strings.Contains(strings.ToLower(string(config)), "extraheader") {
		t.Fatalf("%s .git/config: read error %v, expected no stored bootstrap credential", host, err)
	}

	bin := t.TempDir()
	const launcher = `#!/bin/sh
[ "$*" = 'git credential get' ] || exit 1
cat > "$GIT_REQUEST"
if [ -z "$CURRENT_CREDENTIAL" ]; then
	printf 'quit=true\n\n'
	exit 4
fi
printf 'username=%s\npassword=%s\n\n' "$CREDENTIAL_USER" "$CURRENT_CREDENTIAL"
`
	if err := os.WriteFile(filepath.Join(bin, "shiftbox"), []byte(launcher), 0700); err != nil {
		t.Fatal(err)
	}
	request := filepath.Join(bin, "request")
	fill := func(token string) ([]byte, error) {
		cmd := git(evidence.Path, "credential", "fill")
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "GIT_TERMINAL_PROMPT=0",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_REQUEST="+request,
			"CREDENTIAL_USER="+username, "CURRENT_CREDENTIAL="+token)
		cmd.Stdin = strings.NewReader("url=" + repo + "\n\n")
		return cmd.CombinedOutput()
	}
	result, err := fill("helper-fixture")
	if err != nil || !strings.Contains(string(result), "username="+username+"\npassword=helper-fixture\n") {
		t.Fatalf("git credential fill in new checkout = %q, %v, want installed helper to return the current credential", result, err)
	}
	edit := filepath.Join(evidence.Path, "unpublished.txt")
	if err := os.WriteFile(edit, []byte("unpublished"), 0600); err != nil {
		t.Fatal(err)
	}
	if result, err := fill(""); err == nil || strings.Contains(string(result), "password=") {
		t.Errorf("git credential fill after disconnect = %q, %v, want failure with no password", result, err)
	}
	if replayed, err := prep.prepare(t.Context(), input); err != nil || replayed != evidence {
		t.Errorf("prepare(existing checkout) = %+v, %v, want original checkout receipt", replayed, err)
	}
	if result, err := fill("replacement"); err != nil || !strings.Contains(string(result), "password=replacement") {
		t.Errorf("git credential fill after reconnect = %q, %v, want replacement credential", result, err)
	}
	if got, err := os.ReadFile(edit); err != nil || string(got) != "unpublished" {
		t.Errorf("unpublished edit after reconnect = %q, %v, want original contents", got, err)
	}
	raw, err := os.ReadFile(request)
	if err != nil || !strings.Contains(string(raw), "path=team/tool.git\n") || !strings.Contains(string(raw), "host="+host+"\n") {
		t.Errorf("helper request = %q, %v, want repository path and host %s", raw, err, host)
	}
}
