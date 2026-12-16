package contract_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/backup"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/web"
)

// TestSecuritySignedInBrowser uses three independent test sessions. Only the
// test binary can seed them, and their storage dies with the temporary server.
func TestSecuritySignedInBrowser(t *testing.T) {
	if os.Getenv("SHIFTBOX_SECURITY_BROWSER") != "1" {
		t.Skip("requires exported UI and local Playwright browsers")
	}
	for _, engine := range []string{"chromium", "firefox", "webkit"} {
		t.Run(engine, func(t *testing.T) { runSecurityBrowser(t, engine) })
	}
}

func runSecurityBrowser(t *testing.T, engine string) {
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	d := securityDashboardAt(t, "https://"+server.Listener.Addr().String())
	d.add(t, 100, 50, 1, "credential-read", "high")
	d.add(t, 101, 51, 2, "engine-access", "high")
	d.exec(t, "UPDATE workspaces SET name='API sandbox'")
	d.exec(t, "UPDATE security_findings SET state='under_review' WHERE rule_id='engine-access'")
	ui, err := web.NewStaticHandler(os.DirFS("../../ui/out"))
	if err != nil {
		t.Fatal(err)
	}
	d.mux.Handle("/", ui)
	server.Config.Handler = d.mux
	server.StartTLS()
	dir := t.TempDir()
	cert := server.Certificate()
	pin := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	ca := filepath.Join(dir, "cert.pem")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "browser.cjs")
	root, err := filepath.Abs("../../ui")
	if err != nil {
		t.Fatal(err)
	}
	js := `module.exports={testDir:` + stringJSON(root+"/tests/e2e") + `,outputDir:` + stringJSON(dir+"/results") + `,use:{baseURL:` + stringJSON(server.URL) + `,launchOptions:{args:['--ignore-certificate-errors-spki-list=` + base64.StdEncoding.EncodeToString(pin[:]) + `']}}}`
	if engine != "chromium" {
		// Firefox and WebKit lack Chromium's SPKI switch. This isolated runner
		// targets only the disposable loopback servers with httptest certificates.
		js = `module.exports={testDir:` + stringJSON(root+"/tests/e2e") + `,outputDir:` + stringJSON(dir+"/results") + `,use:{browserName:` + stringJSON(engine) + `,baseURL:` + stringJSON(server.URL) + `,ignoreHTTPSErrors:true}}`
	}
	if err = os.WriteFile(config, []byte(js), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(root, "node_modules/.bin/playwright"), "test", "--config", config, "--workers=1", "--reporter=list", "security-dashboard", "security-export", "security-policy", "security-review", "security-recovery")
	cmd.Env = append(os.Environ(), "NODE_EXTRA_CA_CERTS="+ca, "SHIFTBOX_SECURITY_WORKSPACE_ID="+d.Workspace, "SHIFTBOX_SECURITY_DISPOSABLE=1")
	recoveryURL, recoveryToken := recoveryBrowser(t, ui)
	cmd.Env = append(cmd.Env, "SHIFTBOX_SECURITY_RECOVERY_URL="+recoveryURL)
	for role, token := range map[string]string{"ADMIN": d.tokens[d.Admin], "OWNER": d.tokens[d.Owner], "OTHER": d.tokens[d.OtherOwner], "RECOVERY": recoveryToken} {
		state := filepath.Join(dir, role+".json")
		raw, err := json.Marshal(map[string]any{"origins": []string{}, "cookies": []any{map[string]any{"name": "__Host-shiftbox_session", "value": token, "domain": "127.0.0.1", "path": "/", "httpOnly": true, "secure": true, "sameSite": "Lax", "expires": -1}}})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(state, raw, 0600); err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, "SHIFTBOX_SECURITY_"+role+"_STATE="+state)
	}
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}

func stringJSON(s string) string { b, _ := json.Marshal(s); return string(b) }

// The recovery listener owns a separate restored database and has no normal
// management endpoints. Only provider inventory is simulated.
func recoveryBrowser(t *testing.T, ui http.Handler) (string, string) {
	t.Helper()
	ctx := t.Context()
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	t.Cleanup(server.Close)
	origin := "https://" + server.Listener.Addr().String()
	d := securityDashboardAt(t, origin)
	d.exec(t, "UPDATE security_export_settings SET endpoint='https://collector.example.test/v1/logs',enabled=1")
	journal := operation.NewJournal(d.db, d.Now, uuid.NewString)
	id, err := backup.EnterRecovery(ctx, d.db, journal, testsupport.ID(10), uuid.NewString(), d.Admin, d.Now())
	if err != nil {
		t.Fatal(err)
	}
	observe := func(context.Context) ([]backup.RecoveryWorkspace, error) {
		return []backup.RecoveryWorkspace{{WorkspaceID: d.Workspace, Generation: d.Generation, Version: 1, Match: "matched", Power: provider.Running}}, nil
	}
	fresh, _ := observe(ctx)
	session, token, err := auth.NewSession(uuid.NewString(), d.Admin, "recovery_review", d.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	err = database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		for _, decision := range []backup.RecoveryDecisions{
			{Version: 1, Section: "identities", UserIDs: []string{d.Admin, d.Reviewer, d.Owner, d.OtherOwner}},
			{Version: 2, Section: "provider", Workspaces: fresh},
		} {
			if _, err := backup.UpdateRecoveryReview(ctx, tx, id, d.Admin, decision, d.Now()); err != nil {
				return err
			}
		}
		return auth.NewStore(d.db).SaveSession(ctx, tx, session)
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions := web.NewSessionHandler(d.db, origin, d.registry, d.Now)
	sessions.RecoveryReviewID = id
	mux.Handle("/api/v1/session", sessions)
	for _, h := range web.RecoveryRoutes(d.db, journal, origin, id, d.Now, observe, nil) {
		mux.Handle(h.Route.Method+" /api/v1"+h.Route.Path, h)
	}
	mux.Handle("/", ui)
	server.StartTLS()
	return server.URL, token
}
