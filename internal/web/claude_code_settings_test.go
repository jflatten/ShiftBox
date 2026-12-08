package web_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

const claudeInstallation = "00000000-0000-4000-8000-000000000001"

// TestClaudeCodeSettings exercises conditional administrator changes through the session and CSRF boundary.
func TestClaudeCodeSettings(t *testing.T) {
	db := keepAliveDatabase(t)
	session, principal, token := sessionHandlerFixture(t)
	principal.InstallationID = claudeInstallation
	read, update := web.ClaudeCodeSettingsHandlers(db, session.Origin, session.Now)
	lookup := func(context.Context, *sql.Tx, string) (auth.Principal, error) { return *principal, nil }
	read.Lookup, update.Lookup = lookup, lookup
	request := func(h web.AuthorizedHandler, body, version, origin string, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(h.Route.Method, session.Origin+"/api/v1/admin/settings/claude-code", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Origin", origin)
		r.Header.Set("If-Match", version)
		if csrf {
			r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("HTTP %d %s, want %d", w.Code, w.Body, want)
		}
	}
	reload := func(enabled bool, version int) {
		t.Helper()
		w := request(read, "", "", session.Origin, false)
		check(w, 200)
		var setting struct {
			Enabled *bool
			Version int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &setting); err != nil || setting.Enabled == nil || *setting.Enabled != enabled || setting.Version != version {
			t.Fatalf("setting %s, %v, want enabled=%t version=%d", w.Body, err, enabled, version)
		}
	}
	const on = `{"enabled":true}`
	const off = `{"enabled":false}`
	check(request(read, "", "", session.Origin, false), 403)
	check(request(update, on, `"1"`, session.Origin, true), 403)
	principal.User.Role = "administrator"
	reload(false, 1)
	check(request(update, on, `"1"`, session.Origin, false), 403)
	check(request(update, on, `"1"`, "https://other.test", true), 403)
	for _, invalid := range []string{`{}`, `{"enabled":null}`, `{"enabled":1}`, `{"Enabled":true}`, `{"enabled":false,"enabled":true}`, `{"enabled":"true"}`, `{"enabled":true,"workspace":"id"}`} {
		check(request(update, invalid, `"1"`, session.Origin, true), 400)
	}
	principal.InstallationID = "another-installation"
	check(request(update, on, `"1"`, session.Origin, true), 412)
	principal.InstallationID = claudeInstallation
	reload(false, 1)
	check(request(update, on, `"1"`, session.Origin, true), 204)
	check(request(update, off, `"1"`, session.Origin, true), 412)
	reload(true, 2)
	executeLifecycleFixture(t, db, `CREATE TRIGGER reject_setting_audit BEFORE INSERT ON audit_events WHEN NEW.action='settings.claude_code.update' BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`)
	check(request(update, off, `"2"`, session.Origin, true), 500)
	reload(true, 2)
	executeLifecycleFixture(t, db, `DROP TRIGGER reject_setting_audit`)
	check(request(update, off, `"2"`, session.Origin, true), 204)
	reload(false, 3)
	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_events WHERE action='settings.claude_code.update' AND actor_id='user' AND resource_id=$1`, claudeInstallation).Scan(&count); err != nil || count != 2 {
		t.Fatalf("successful setting audits = %d, %v, want two", count, err)
	}
}

// TestClaudeCodeDiscovery lists each workspace under its current connection and start authority without dispatching probes or power operations.
func TestClaudeCodeDiscovery(t *testing.T) {
	db, now := readySSHWorkspace(t)
	monitor, refresh := sshMonitorFixture(t, db, nil, now, nil)
	principal, request := lifecycleReads(t, db, monitor)
	principal.InstallationID = claudeInstallation
	check := func(name string, want bool) {
		t.Helper()
		var page struct{ Items []struct{ Services []string } }
		decodeLifecycleRead(t, request(""), &page)
		if len(page.Items) != 1 || slices.Contains(page.Items[0].Services, "claude-code") != want {
			t.Fatalf("%s services = %+v, want visible=%t", name, page.Items, want)
		}
	}
	check("default off", false)
	executeLifecycleFixture(t, db, `UPDATE installations SET claude_code_enabled=1`)
	check("enabled before route proof", false)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	awaitFixtureService(t, monitor, lifecycleWorkspaceID, workspace.ServiceClaude)
	check("running owner", true)
	principal.User.ID, principal.Session.UserID, principal.User.Role = "ssh-admin", "ssh-admin", "administrator"
	check("ungranted administrator", false)
	grantWorkspaceSSHFixture(t, db)
	check("granted administrator", true)
	executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='stopped', observed_state='stopped',provider_instance_id='retained'`)
	check("granted administrator, authorized start", true)
	executeLifecycleFixture(t, db, `UPDATE resource_grants SET revoked_at='2026-11-13T23:59:59Z' WHERE id='ssh-grant'`)
	check("revoked administrator, stopped", false)
	principal.User.ID, principal.Session.UserID, principal.User.Role = "user", "user", "member"
	check("stopped owner", true)
	executeLifecycleFixture(t, db, `UPDATE workspaces SET provider_instance_id=NULL`)
	check("ineligible start", false)
	assertSSHStartCount(t, db, 1) // Only the historical start installed by readySSHWorkspace.
	var desired string
	if err := db.QueryRowContext(t.Context(), `SELECT desired_state FROM workspaces WHERE id=$1`, lifecycleWorkspaceID).Scan(&desired); err != nil || desired != "stopped" {
		t.Fatalf("listed workspace desired state = %q, %v, want stopped", desired, err)
	}
}
