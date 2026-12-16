package contract_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/web"
)

const rulesOrigin = "https://example.test/rules"

func ruleFixtures(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile("testdata/security/manifest-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct{ Snapshots map[string]json.RawMessage }
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures.Snapshots
}

// A tag can move between reviews. Only a valid, repository-bound cached pair
// can be selected for rollback, even when the remote is no longer reachable.
func TestSecurityRulesRollback(t *testing.T) {
	d := newSecurityDashboard(t)
	ctx := t.Context()
	fixtures := ruleFixtures(t)
	review := func(char, key string) security.Snapshot {
		t.Helper()
		selection := security.Selection{Label: "refs/tags/stable", Commit: strings.Repeat(char, 40)}
		s, err := security.ValidateSnapshot(rulesOrigin, selection, fixtures[key])
		if err != nil {
			t.Fatalf("ValidateSnapshot(%s) = %v, want success", key, err)
		}
		return s
	}
	a, b := review("a", "A"), review("b", "B")
	err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		var err error
		if a, err = security.CacheSnapshot(ctx, tx, 2, a); err != nil {
			return err
		}
		if b, err = security.CacheSnapshot(ctx, tx, 2, b); err != nil {
			return err
		}
		if a.ID == "" || a.ID == b.ID || a.Digest == b.Digest || a.Label != b.Label || a.ValidatorVersion == "" || a.ValidatedAt.IsZero() {
			t.Error("CacheSnapshot(moved tag) did not preserve distinct validated identities")
		}
		replay, err := security.CacheSnapshot(ctx, tx, 2, a)
		if err != nil || replay.ID != a.ID {
			t.Errorf("CacheSnapshot(replay A) = %q, %v, want %q", replay.ID, err, a.ID)
		}
		damaged := a
		damaged.Digest = strings.Repeat("0", 64)
		if _, err := security.CacheSnapshot(ctx, tx, 2, damaged); err == nil {
			t.Error("CacheSnapshot(wrong digest) succeeded, want rejection even on replay")
		}
		different := b
		different.Commit = a.Commit
		if _, err := security.CacheSnapshot(ctx, tx, 2, different); err == nil {
			t.Error("CacheSnapshot(changed content at A) succeeded, want conflict")
		}
		if _, err := security.CacheSnapshot(ctx, tx, 1, a); err == nil {
			t.Error("CacheSnapshot(stale review) succeeded, want conflict")
		}
		if _, err := security.LoadSnapshot(ctx, tx, "https://example.test/other", a.ID); err == nil {
			t.Error("LoadSnapshot(other repository) rebound cached A, want rejection")
		}
		restored, err := security.LoadSnapshot(ctx, tx, rulesOrigin, a.ID)
		if err != nil {
			return err
		}
		if restored.Commit != strings.Repeat("a", 40) || restored.Digest != a.Digest || restored.Manifest.Falco[0].Severity != security.High || restored.Manifest.Prempti[0].Action != security.Deny {
			t.Error("LoadSnapshot(A) changed after tag moved, want both original sections")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// No malformed rule, unsupported capability or untrusted field can leak
// through either the error or a partially validated result.
func TestSecurityRulesRejectUnsafeArtifacts(t *testing.T) {
	f := ruleFixtures(t)
	good := string(f["A"])
	for name, raw := range map[string]string{
		"schema":       strings.Replace(good, `"version": 1`, `"version": 2`, 1),
		"runtime":      string(f["invalidFalco"]),
		"agent":        string(f["invalidPrempti"]),
		"tool":         strings.Replace(good, `"Edit"`, `"Bash"`, 1),
		"customOutput": strings.Replace(good, `"name":`, `"TEST_ONLY_RAW":"unsafe","name":`, 1),
		"duplicate":    strings.Replace(good, `"version": 1`, `"version":1,"version":1`, 1),
		"path":         strings.Replace(good, "review.txt", "../TEST_ONLY_RAW", 1),
		"oversize":     good + strings.Repeat(" ", 1<<20),
	} {
		t.Run(name, func(t *testing.T) {
			s, err := security.ValidateSnapshot(rulesOrigin, security.Selection{Label: "stable", Commit: strings.Repeat("a", 40)}, []byte(raw))
			if err == nil || strings.Contains(err.Error(), "TEST_ONLY_RAW") || s.ID != "" || len(s.Manifest.Falco)+len(s.Manifest.Prempti) != 0 {
				t.Errorf("ValidateSnapshot(%s) exposed a result, want safe rejection", name)
			}
		})
	}
	for _, commit := range []string{"main", "abc123", strings.Repeat("g", 40)} {
		if _, err := security.ValidateSnapshot(rulesOrigin, security.Selection{Label: "stable", Commit: commit}, f["A"]); err == nil {
			t.Errorf("ValidateSnapshot(%q) succeeded, want full commit", commit)
		}
	}
}

// The stub records the Git transport policy without a network request.
// A failed remote must never expose the credential or its own diagnostics.
func TestSecurityRulesRedirects(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("controller Git uses a POSIX environment")
	}
	for _, raw := range []string{"file:///tmp/rules", "http://example.test/rules", "https://localhost/rules", "https://127.0.0.1/rules", "https://169.254.169.254/rules", "https://[::1]/rules", "https://user:TEST_ONLY_RAW@example.test/rules", "https://example.test/rules?TEST_ONLY_RAW"} {
		if err := security.ValidateRepository(raw); err == nil || strings.Contains(err.Error(), "TEST_ONLY_RAW") {
			t.Error("ValidateRepository(unsafe destination) = unsafe result, want safe rejection")
		}
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "refused")
	stub := `#!/bin/sh
case "$*" in
 *TEST_ONLY_RAW*) exit 2;;
 *http.followRedirects=false*ls-remote*) test -z "$GIT_TRACE" && echo refused > "` + marker + `";;
esac
echo TEST_ONLY_RAW >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("GIT_TRACE", "TEST_ONLY_RAW")
	repo := security.Repository{URL: "https://93.184.216.34/rules", Token: "TEST_ONLY_RAW"}
	if refs, err := repo.List(t.Context()); err == nil || len(refs) != 0 || strings.Contains(err.Error(), "TEST_ONLY_RAW") {
		t.Error("List(redirect) returned data or leaked remote diagnostics, want safe rejection")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("List(redirect) = %v, want Git redirect and trace suppression", err)
	}
}

type delayedRuleRead struct {
	selection security.Selection
	read      func() []byte
}

func (r delayedRuleRead) List(context.Context) ([]security.Selection, error) {
	return []security.Selection{r.selection}, nil
}
func (r delayedRuleRead) Read(_ context.Context, s security.Selection) ([]byte, error) {
	return r.read(), nil
}

// A successful remote fetch must not publish or store validation results
// after the original administrator loses authority during I/O.
func TestSecurityRulesReauthorize(t *testing.T) {
	d := newSecurityDashboard(t)
	raw := ruleFixtures(t)["A"]
	selected := security.Selection{Label: "stable", Commit: strings.Repeat("d", 40)}
	called := false
	factory := func(repo security.Repository) web.SecurityRepository {
		if repo.URL != rulesOrigin {
			t.Fatal("SecurityRepositoryFactory received a different repository")
		}
		return delayedRuleRead{selected, func() []byte {
			called = true
			d.exec(t, "UPDATE users SET role='member' WHERE id=$1", d.Admin)
			return raw
		}}
	}
	mux := http.NewServeMux()
	for _, h := range web.SecurityHandlers(d.db, dashboardOrigin, d.Now, d.registry, nil, factory) {
		if h.Route.Path == "/admin/security/rulesets/validate" {
			mux.Handle("POST /api/v1"+h.Route.Path, &h)
		}
	}
	body := `{"revision":2,"label":"stable","commit":"` + selected.Commit + `"}`
	r := httptest.NewRequestWithContext(t.Context(), "POST", dashboardOrigin+dashboardPath+"/rulesets/validate", strings.NewReader(body))
	token := d.tokens[d.Admin]
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	r.Header.Set("Origin", dashboardOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if !called || w.Code != 403 || strings.Contains(w.Body.String(), selected.Commit) {
		t.Errorf("POST validate(revoked) = called %t, status %d, want completed read and safe 403", called, w.Code)
	}
	var count int
	if err := d.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM security_snapshots WHERE commit_id=$1", selected.Commit).Scan(&count); err != nil || count != 0 {
		t.Errorf("cached revoked review count = %d, %v, want 0, nil", count, err)
	}
}

// Changing providers must neither forward an existing password nor reuse a
// personal grant when the installation does not have a GitHub App.
func TestSecurityRepositoryCredentials(t *testing.T) {
	d := newSecurityDashboard(t)
	path := dashboardPath + "/settings"
	d.exec(t, "UPDATE security_settings SET snapshot_id=NULL,default_mode='off',repository=NULL")
	save := func(rev, extra string, want int) string {
		return string(d.send(t, d.Admin, "PUT", path, `{"revision":`+rev+`,"historyDays":30,"criticalNotices":false,"repository":"https://github.com/example/rules.git",`+extra+`}`, want))
	}
	result := save("2", `"repositoryAuth":"manual","repositoryCredential":"dummy-secret"`, 200)
	if strings.Contains(result, "dummy-secret") || !strings.Contains(result, `"credentialConfigured":true`) {
		t.Fatal("expected masked credential status")
	}
	save("3", `"repositoryAuth":"github_app","repositoryCredential":"dummy-secret"`, 400)
	save("3", `"repositoryAuth":"github_app"`, 400)
	save("3", `"repositoryAuth":"none"`, 200)
	got := string(d.send(t, d.Admin, "GET", path, "", 200))
	if !strings.Contains(got, `"credentialConfigured":false`) || strings.Contains(got, "dummy-secret") {
		t.Fatal("credential survived removal")
	}
}

type unavailableRules struct{}

func (unavailableRules) List(context.Context) ([]security.Selection, error) {
	return nil, context.DeadlineExceeded
}

func (unavailableRules) Read(context.Context, security.Selection) ([]byte, error) {
	return nil, context.DeadlineExceeded
}

// A Git outage during review must leave the active selection untouched and
// keep the previously validated snapshot usable without remote access.
func TestSecurityRulesOutage(t *testing.T) {
	d := policyDashboard(t)
	before := d.policy(t, d.Admin, "global", nil, 200)
	if before.EffectiveSnapshotID == "" {
		t.Fatal("expected an active fixture snapshot")
	}
	offline := d
	offline.mux = http.NewServeMux()
	factory := func(security.Repository) web.SecurityRepository { return unavailableRules{} }
	for _, h := range web.SecurityHandlers(d.db, dashboardOrigin, d.Now, d.registry, nil, factory) {
		if h.Route.Path == "/admin/security/rulesets/validate" {
			offline.mux.Handle("POST /api/v1"+h.Route.Path, &h)
		}
	}
	validate := func(commit string, status int) {
		t.Helper()
		body := `{"revision":2,"label":"stable","commit":"` + commit + `"}`
		offline.send(t, d.Admin, "POST", dashboardPath+"/rulesets/validate", body, status)
	}
	validate(strings.Repeat("d", 40), 503)
	var commit string
	if err := d.db.QueryRowContext(t.Context(), "SELECT commit_id FROM security_snapshots WHERE id=$1", before.EffectiveSnapshotID).Scan(&commit); err != nil {
		t.Fatal(err)
	}
	validate(commit, 200)
	after := d.policy(t, d.Admin, "global", nil, 200)
	if after.Revision != before.Revision || after.EffectiveSnapshotID != before.EffectiveSnapshotID || after.EffectiveMode != before.EffectiveMode {
		t.Error("review during Git outage changed active policy")
	}
}

type nativeRemote struct{ unavailableRules }

func (nativeRemote) Files(context.Context, string) ([]string, error) {
	return []string{"runtime.yaml", "alternate.yml", "agent.yml"}, nil
}
func (nativeRemote) Inspect(_ context.Context, s security.Selection) ([]security.InspectedRule, error) {
	return security.InspectFiles([]security.NativeFile{{Path: s.FalcoPaths[0], YAML: "- rule: Draft\n  desc: Preview\n  output: PRIVATE_OUTPUT\n"}}, nil)
}
func (nativeRemote) Read(_ context.Context, s security.Selection) ([]byte, error) {
	m, err := security.NativeManifest(s.FalcoPaths[0], s.PremptiPaths[0], []byte("- rule: Runtime open\n  desc: Open\n  condition: evt.type=open\n  output: PRIVATE_OUTPUT\n  priority: WARNING\n"), []byte("- rule: Agent request\n  desc: Edit\n  condition: tool.name=Edit\n  output: PRIVATE_OUTPUT\n  source: coding_agent\n  priority: WARNING\n"))
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

// A reviewer can compare different pairs on the same tree. Cached previews
// must keep paths distinct without sending native condition/output text.
func TestSecurityNativePaths(t *testing.T) {
	d := policyDashboard(t)
	d.mux = http.NewServeMux()
	factory := func(security.Repository) web.SecurityRepository { return nativeRemote{} }
	for _, h := range web.SecurityHandlers(d.db, dashboardOrigin, d.Now, d.registry, nil, factory) {
		if strings.HasPrefix(h.Route.Path, "/admin/security/rulesets") || strings.HasPrefix(h.Route.Path, "/admin/security/policy/") {
			d.mux.Handle(h.Route.Method+" /api/v1"+h.Route.Path, &h)
		}
	}
	path := dashboardPath + "/rulesets"
	commit := strings.Repeat("d", 40)
	d.send(t, d.Owner, "GET", path+"?commit="+commit, "", 403)
	list := d.send(t, d.Admin, "GET", path+"?commit="+commit, "", 200)
	if !strings.Contains(string(list), "runtime.yaml") {
		t.Fatal("missing tree")
	}
	// Inspecting an unvalidated draft is admin-only and cannot create a rollback pin.
	draft := `{"revision":2,"label":"main","commit":"` + commit + `","falcoPaths":["runtime.yaml"],"premptiPaths":["agent.yml"]}`
	d.send(t, d.Owner, "POST", path+"/inspect", draft, 403)
	inspected := d.send(t, d.Admin, "POST", path+"/inspect", draft, 200)
	var count int
	if !strings.Contains(string(inspected), "PRIVATE_OUTPUT") || d.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM security_snapshots WHERE commit_id=$1", commit).Scan(&count) != nil || count != 0 {
		t.Fatal("inspection did not isolate draft")
	}
	ids := map[string]string{}
	for _, name := range []string{"runtime.yaml", "alternate.yml", "runtime.yaml"} {
		body := `{"revision":2,"label":"main","commit":"` + commit + `","falcoPaths":["` + name + `"],"premptiPaths":["agent.yml"]}`
		raw := d.send(t, d.Admin, "POST", path+"/validate", body, 200)
		var result struct {
			Snapshot struct {
				ID                       string
				FalcoPaths, PremptiPaths []string
			}
		}
		if json.Unmarshal(raw, &result) != nil || strings.Join(result.Snapshot.FalcoPaths, ",") != name || strings.Join(result.Snapshot.PremptiPaths, ",") != "agent.yml" || result.Snapshot.ID == "" || strings.Contains(string(raw), "PRIVATE_OUTPUT") {
			t.Fatal("invalid preview")
		}
		// Fresh and cached selections must identify their own rule source without returning engine expressions.
		if !strings.Contains(string(raw), `"ruleDetails"`) || !strings.Contains(string(raw), `"file":"`+name+`"`) || !strings.Contains(string(raw), `"description":"Open"`) || strings.Contains(string(raw), "evt.type=open") {
			t.Fatal("missing source metadata or exposed condition")
		}
		if id := ids[name]; id != "" && id != result.Snapshot.ID {
			t.Fatal("cache miss")
		}
		ids[name] = result.Snapshot.ID
	}
	// The saved path must serve the exact pinned file rather than the remote draft.
	cached := d.send(t, d.Admin, "POST", path+"/inspect", draft, 200)
	if !strings.Contains(string(cached), "evt.type=open") || !strings.Contains(string(cached), "tool.name=Edit") {
		t.Fatal("cached YAML missing")
	}
	if ids["runtime.yaml"] == ids["alternate.yml"] {
		t.Fatal("one pin for different paths")
	}
	// Activating a validated native pin must survive a reload at either scope.
	id, mode := ids["runtime.yaml"], security.Enforce
	for _, scope := range []string{"projects/" + d.Project, "global"} {
		current := d.policy(t, d.Admin, scope, nil, 200)
		d.policy(t, d.Admin, scope, &security.PolicyEdit{Revision: current.Revision, Mode: &mode, SnapshotID: &id}, 200)
		saved := d.policy(t, d.Admin, scope, nil, 200)
		if saved.EffectiveMode != mode || saved.EffectiveSnapshotID != id {
			t.Fatal("native enforcement lost")
		}
	}
}

// A disabled Bitbucket integration must not fall back to public access.
func TestSecurityBitbucketUnavailable(t *testing.T) {
	d := newSecurityDashboard(t)
	d.exec(t, "UPDATE security_settings SET snapshot_id=NULL,default_mode='off',repository=NULL")
	d.send(t, d.Admin, "PUT", dashboardPath+"/settings", `{"revision":2,"historyDays":30,"criticalNotices":false,"repository":"https://bitbucket.org/org/project.git","repositoryAuth":"bitbucket"}`, 400)
}

// Bitbucket reads use the reviewing administrator's linked account and the
// configured Bitbucket origin, with no reusable token in the saved settings.
func TestSecurityBitbucketDiscovery(t *testing.T) {
	d := newSecurityDashboard(t)
	d.exec(t, "UPDATE security_settings SET snapshot_id=NULL,default_mode='off',repository=NULL")
	d.mux = http.NewServeMux()
	const repo = "https://bitbucket.org/example/rules.git"
	called := 0
	exp := &security.Exporter{
		BitbucketConfigured: func(context.Context, *sql.Tx) (bool, error) { return true, nil },
		BitbucketToken: func(_ context.Context, owner, url string) (string, error) {
			if owner != d.Admin || url != repo {
				t.Fatal("wrong principal or repository")
			}
			called++
			return "dummy-bitbucket", nil
		}}
	factory := func(r security.Repository) web.SecurityRepository {
		if r.Token != "dummy-bitbucket" {
			t.Fatal("missing linked credential")
		}
		return nativeRemote{}
	}
	for _, h := range web.SecurityHandlers(d.db, dashboardOrigin, d.Now, d.registry, exp, factory) {
		if h.Route.Path == "/admin/security/settings" || h.Route.Path == "/admin/security/rulesets" {
			d.mux.Handle(h.Route.Method+" /api/v1"+h.Route.Path, &h)
		}
	}
	input := `{"revision":2,"historyDays":30,"criticalNotices":false,"repository":"` + repo + `","repositoryAuth":"bitbucket"}`
	d.send(t, d.Admin, "PUT", dashboardPath+"/settings", strings.Replace(input, "bitbucket.org", "example.com", 1), 400)
	d.send(t, d.Admin, "PUT", dashboardPath+"/settings", input, 200)
	raw := d.send(t, d.Admin, "GET", dashboardPath+"/settings", "", 200)
	if !strings.Contains(string(raw), `"repositoryAuth":"bitbucket"`) || !strings.Contains(string(raw), `"bitbucketConfigured":true`) {
		t.Fatal("missing provider")
	}
	path := dashboardPath + "/rulesets?commit=" + strings.Repeat("a", 40)
	d.send(t, d.Owner, "GET", path, "", 403)
	list := string(d.send(t, d.Admin, "GET", path, "", 200))
	if called != 1 || strings.Contains(list, "dummy-bitbucket") || !strings.Contains(list, "runtime.yaml") {
		t.Fatal("incorrect Bitbucket discovery")
	}
}
