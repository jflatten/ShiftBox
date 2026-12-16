package security

import (
	"encoding/pem"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the packaged Git protocol against an authenticated, test-only TLS
// remote. The production resolver must never admit this loopback destination.
func TestRulesRepositoryHTTPS(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "rules")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, append([]string{"-c", "user.name=Trial", "-c", "user.email=trial@example.test", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %s = %v, want test repository", args[0], err)
		}
		return strings.TrimSpace(string(raw))
	}
	run("init", "--initial-branch=main")
	write := func(text string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "shiftbox-security.json"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		run("add", "shiftbox-security.json")
		run("commit", "-m", "trial")
		run("tag", "-fa", "candidate", "-m", "review")
		return run("rev-parse", "HEAD")
	}
	// Only regular YAML files from this exact commit can form a pair.
	for name, content := range map[string]string{
		"runtime.yaml": "- rule: Open file\n  desc: Open\n  condition: evt.type=open\n  priority: WARNING\n  output: opened\n",
		"agent.yml":    "- rule: Update file\n  source: coding_agent\n  desc: Edit\n  condition: tool.name=Edit\n  priority: ERROR\n  output: edited\n  tags: [coding_agent_ask]\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("runtime.yaml", filepath.Join(dir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "other"} {
		if err := os.WriteFile(filepath.Join(dir, "nested", name+".yaml"), []byte("- list: "+name+"\n  items: [hello]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "nested", "runtime.yaml", "agent.yml", "link.yaml")
	first := write("original")
	backend := cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_HTTP_EXPORT_ALL=1", "GIT_PROJECT_ROOT=" + root}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "x-access-token" || pass != "fixture-token" {
			w.WriteHeader(401)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/redirect/") {
			http.Redirect(w, r, strings.Replace(r.URL.String(), "/redirect/", "/rules/", 1), 302)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer server.Close()
	ca := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	remote := gitRemote{repository: Repository{URL: strings.Replace(server.URL, "127.0.0.1", "example.com", 1) + "/rules", Token: "fixture-token"}, resolve: "example.com:" + strings.Split(server.Listener.Addr().String(), ":")[1] + ":127.0.0.1", ca: ca}
	refs, err := remote.list(t.Context())
	if err != nil || len(refs) != 2 {
		t.Fatalf("list(HTTPS) = %v, %v, want branch and tag", refs, err)
	}
	var selected Selection
	for _, r := range refs {
		if strings.HasSuffix(r.Label, "candidate") {
			selected = r
		}
	}
	if selected.Commit != first {
		t.Fatalf("list(annotated tag) = %v, want peeled %s", selected, first)
	}
	write("replacement")
	got, err := remote.read(t.Context(), selected)
	if err != nil || string(got) != "original" {
		t.Fatalf("read(moved tag) = %q, %v, want original", got, err)
	}
	files, err := remote.files(t.Context(), first)
	if err != nil || strings.Join(files, ",") != "agent.yml,nested/other.yaml,nested/shared.yaml,runtime.yaml" {
		t.Fatalf("YAML files: %v, %v", files, err)
	}
	selected.FalcoPaths = []string{"nested/shared.yaml", "runtime.yaml"}
	selected.PremptiPaths = []string{"agent.yml", "nested/other.yaml"}
	pair, err := remote.read(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := ParseManifest("100644", pair); err != nil || m.Falco[0].Name != "Open file" || m.Falco[0].Native.Additional[0].Path != "runtime.yaml" || m.Prempti[0].Native.Additional[0].Path != "nested/other.yaml" {
		t.Fatalf("pair: %v", err)
	}
	for _, bad := range []string{"link.yaml", "agent.yml", "../runtime.yaml", "missing.yaml"} {
		selected.FalcoPaths = []string{bad}
		if _, err := remote.read(t.Context(), selected); err == nil {
			t.Errorf("unexpected acceptance of %s", bad)
		}
	}
	remote.repository.URL = strings.Replace(remote.repository.URL, "/rules", "/redirect", 1)
	if _, err := remote.list(t.Context()); err == nil {
		t.Error("list(redirect) succeeded, want rejection")
	}
}

// Private and metadata destinations must fail before Git starts.
func TestRulesRepositoryRestrictions(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "::1", "fc00::100", "100.64.0.1", "192.168.1.1"} {
		if err := ValidateRepository("https://" + net.JoinHostPort(ip, "443") + "/rules"); err == nil {
			t.Errorf("ValidateRepository(%s) succeeded, want restricted destination", ip)
		}
	}
}
