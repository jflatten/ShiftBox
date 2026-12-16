package contract_test

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/app"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/secret"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"github.com/jflatten/ShiftBox/internal/web"
	_ "modernc.org/sqlite"
)

const dashboardOrigin = "https://management.test"
const dashboardPath = "/api/v1/admin/security"

type securityDashboard struct {
	testsupport.SecurityInputs
	db       *sql.DB
	mux      *http.ServeMux
	registry *proxy.Registry
	tokens   map[string]string
}

func newSecurityDashboard(t *testing.T) securityDashboard {
	t.Helper()
	return securityDashboardAt(t, dashboardOrigin)
}

func securityDashboardAt(t *testing.T, origin string) securityDashboard {
	t.Helper()
	ctx := t.Context()
	d := securityDashboard{SecurityInputs: testsupport.NewSecurityInputs(t), mux: http.NewServeMux(), registry: &proxy.Registry{}, tokens: make(map[string]string)}
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: d.SQLitePath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	d.db = db
	d.SeedSecurityWorkspace(t, db, "sqlite")
	for _, id := range []string{d.Admin, d.Reviewer, d.Owner, d.OtherOwner} {
		session, token, err := auth.NewSession(uuid.NewString(), id, "normal", d.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Transaction(ctx, db, func(tx *sql.Tx) error { return auth.NewStore(db).SaveSession(ctx, tx, session) }); err != nil {
			t.Fatal(err)
		}
		d.tokens[id] = token
	}
	cipher, err := cryptostore.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	settings := config.InstallationSettings{ManagementOrigin: origin, IDEHostPattern: "{workspace}.ide.test", PreviewHostPattern: "{service}--{workspace}.preview.test"}
	state := &app.ControllerState{DB: db, SecurityExport: security.NewExporter(db, cipher, testsupport.ID(10), origin, d.Now), Installation: app.ActiveInstallation{InstallationID: testsupport.ID(10), Settings: settings}, Secrets: secret.NewService(cipher)}
	services, err := app.NewManagementServices(state, operation.NewJournal(db, d.Now, uuid.NewString), d.registry, web.WorkspaceLaunchPolicy{}, nil, identity.PasswordAdmin{}, d.Now)
	if err != nil {
		t.Fatal(err)
	}
	d.mux.Handle("/api/v1/session", services.Session)
	for _, h := range services.Handlers {
		d.mux.Handle(h.Route.Method+" /api/v1"+h.Route.Path, &h)
	}
	d.send(t, d.Owner, "GET", "/api/v1/session", "", 200)
	return d
}

func (d securityDashboard) send(t *testing.T, user, method, path, body string, want int) []byte {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, dashboardOrigin+path, strings.NewReader(body))
	token := d.tokens[user]
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	r.Header.Set("Origin", dashboardOrigin)
	r.Header.Set("Content-Type", "application/json")
	if method == "PUT" || method == "POST" {
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	}
	w := httptest.NewRecorder()
	d.mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s by %s = %d, want %d", method, path, user, w.Code, want)
	}
	return w.Body.Bytes()
}

func (d securityDashboard) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := d.db.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// Keep receipt times equal to require a cursor tie-break. The second revision
// raises credential-read from High to Critical without changing the rule key.
func (d securityDashboard) add(t *testing.T, id, group uint32, revision int, rule, severity string) {
	t.Helper()
	stamp := d.Now().Add(-time.Minute).Format(time.RFC3339Nano)
	finding := testsupport.ID(group)
	d.exec(t, `INSERT INTO security_findings(id,workspace_id,source,rule_id,decision,first_received_at,last_received_at,peak_severity,assignee_id)
 VALUES($1,$2,'falco',$3,'detected',$4,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET peak_severity=excluded.peak_severity`, finding, d.Workspace, rule, stamp, severity, d.Reviewer)
	reason, resource := "credential_read", "credential"
	if rule == "engine-access" {
		reason, resource = "container_control", "container_manager"
	}
	if rule == "security-change" {
		reason, resource = "security_write", "security_setting"
	}
	d.exec(t, `INSERT INTO security_occurrences(id,received_at,observed_at,workspace_id,owner_id,project_id,generation,source,source_event_id,
 rule_id,severity,decision,kind,revision,mode,commit_id,phase,reason_code,resource_class,finding_id,safe_digest)
 SELECT $1,$2,$2,$3,$4,$5,$6,'falco',$7,$8,$9,'detected','runtime',$10,'monitor',commit_id,'interactive',$11,$12,$13,$14
 FROM security_snapshots WHERE id=$15`, testsupport.ID(id), stamp, d.Workspace, d.Owner, d.Project, d.Generation, testsupport.ID(id+500), rule, severity, revision, reason, resource, finding, strings.Repeat("a", 64), testsupport.ID(19+uint32(revision)))
}

// TestSecurityDashboardAuthority checks that the member timeline cannot leak
// investigation metadata and that each direct administrative read reauthorizes.
func TestSecurityDashboardAuthority(t *testing.T) {
	d := newSecurityDashboard(t)
	d.add(t, 100, 50, 1, "credential-read", "high")
	d.exec(t, `INSERT INTO security_reviews(id,finding_id,actor_id,created_at,change_type,note)
 VALUES($1,$2,$3,$4,'note','PRIVATE_REVIEW')`, testsupport.ID(400), testsupport.ID(50), d.Admin, d.Now().Format(time.RFC3339Nano))
	path := "/api/v1/workspaces/" + d.Workspace + "/security"
	body := d.send(t, d.Owner, "GET", path, "", 200)
	for _, forbidden := range []string{"PRIVATE_REVIEW", d.Reviewer, "assignee", "repository", "example.test/rules", "export", "reviewRevision"} {
		if bytes.Contains(body, []byte(forbidden)) {
			t.Errorf("owner timeline exposed %s", forbidden)
		}
	}
	if !bytes.Contains(body, []byte("credential-read")) || !bytes.Contains(body, []byte("monitor")) {
		t.Error("owner timeline missing alert or effective mode")
	}
	for _, other := range []string{d.OtherOwner, d.Admin} {
		d.send(t, other, "GET", path, "", 403)
	}
	for _, suffix := range []string{"/overview", "/findings", "/findings/" + testsupport.ID(50), "/workspaces", "/settings"} {
		d.send(t, d.Admin, "GET", dashboardPath+suffix, "", 200)
		d.send(t, d.Owner, "GET", dashboardPath+suffix, "", 403)
	}
	d.exec(t, "UPDATE users SET role='member' WHERE id=$1", d.Admin)
	d.send(t, d.Admin, "GET", dashboardPath+"/findings/"+testsupport.ID(50), "", 403)
}

type dashboardResult struct {
	FindingCount, OccurrenceCount int
	BlockedCount                  *int
	NextCursor                    string
	Items                         []struct {
		ID, RuleID, Severity string
		OccurrenceCount      int
	}
}

func (d securityDashboard) get(t *testing.T, suffix string, findings, occurrences int) dashboardResult {
	t.Helper()
	var result dashboardResult
	raw := d.send(t, d.Admin, "GET", dashboardPath+suffix, "", 200)
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.FindingCount != findings || result.OccurrenceCount != occurrences {
		t.Fatalf("GET %s totals = %d findings, %d occurrences, want %d, %d", suffix, result.FindingCount, result.OccurrenceCount, findings, occurrences)
	}
	return result
}

// TestSecurityDashboardFilters checks matching counts before grouping, a
// frozen page boundary despite a new arrival, and a fresh snapshot on reload.
func TestSecurityDashboardFilters(t *testing.T) {
	d := newSecurityDashboard(t)
	d.add(t, 100, 50, 1, "credential-read", "high")
	d.add(t, 101, 50, 2, "credential-read", "critical")
	d.add(t, 102, 51, 2, "engine-access", "high")
	q := "?severity=high&source=falco&kind=runtime&decision=detected&state=open&workspaceId=" + d.Workspace + "&projectId=" + d.Project + "&from=2026-12-14T11:58:00Z&to=2026-12-14T12:00:00Z"
	overview := d.get(t, "/overview"+q, 2, 2)
	if overview.BlockedCount == nil || *overview.BlockedCount != 0 {
		t.Error("GET overview must report zero actual blocks for detections")
	}
	d.get(t, "/overview?projectId="+d.OtherProject, 0, 0)
	d.get(t, "/overview?from=2026-12-14T11:59:30Z", 0, 0)
	full := d.get(t, "/findings"+q, 2, 2)
	if len(full.Items) != 2 {
		t.Fatalf("filtered findings = %d rows, want 2", len(full.Items))
	}
	for _, row := range full.Items {
		if row.OccurrenceCount != 1 || row.Severity != "high" {
			t.Errorf("filtered row = %+v, want one High match", row)
		}
	}
	var detail struct{ Occurrences []struct{ Severity string } }
	raw := d.send(t, d.Admin, "GET", dashboardPath+"/findings/"+testsupport.ID(50)+q, "", 200)
	if err := json.Unmarshal(raw, &detail); err != nil || len(detail.Occurrences) != 1 || detail.Occurrences[0].Severity != "high" {
		t.Fatalf("filtered detail = %+v, %v, want one High match", detail, err)
	}
	page := d.get(t, "/findings?limit=1", 2, 3)
	if len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatal("first page must contain one finding and a cursor")
	}
	d.add(t, 103, 52, 2, "security-change", "critical")
	next := d.get(t, "/findings?limit=1&cursor="+url.QueryEscape(page.NextCursor), 2, 3)
	if len(next.Items) != 1 || next.Items[0].ID == page.Items[0].ID || next.Items[0].ID == testsupport.ID(52) || next.NextCursor != "" {
		t.Errorf("second page = %+v, want remaining original finding", next)
	}
	d.get(t, "/overview", 3, 4)
	for _, invalid := range []string{"cursor=bad", "severity=invalid", "from=bad", "limit=-1"} {
		d.send(t, d.Admin, "GET", dashboardPath+"/findings?"+invalid, "", 400)
	}
}

// TestSecurityDashboardSettings verifies CSRF, validation and optimistic
// concurrency without relying on client-side disabled controls.
func TestSecurityDashboardSettings(t *testing.T) {
	d := newSecurityDashboard(t)
	path := dashboardPath + "/settings"
	const input = `{"revision":2,"historyDays":15,"criticalNotices":false}`
	r := httptest.NewRequestWithContext(t.Context(), "PUT", dashboardOrigin+path, strings.NewReader(input))
	r.Header.Set("Origin", dashboardOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: d.tokens[d.Admin]})
	w := httptest.NewRecorder()
	d.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("PUT settings without CSRF = %d, want 403", w.Code)
	}
	d.send(t, d.Owner, "PUT", path, input, 403)
	d.send(t, d.Admin, "PUT", path, strings.Replace(input, "15", "0", 1), 400)
	d.send(t, d.Admin, "PUT", path, input, 200)
	d.send(t, d.Admin, "PUT", path, strings.Replace(input, "15", "10", 1), 409)
	var saved struct {
		Revision, HistoryDays int
		CriticalNotices       *bool
	}
	raw := d.send(t, d.Admin, "GET", path, "", 200)
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Revision != 3 || saved.HistoryDays != 15 || saved.CriticalNotices == nil || *saved.CriticalNotices {
		t.Errorf("reloaded settings = %+v, %v, want revision 3, 15 days and notices off", saved, err)
	}
}

// TestSecurityDashboardReconnect starts an authorized stream, reconnects after
// new evidence, and checks that demotion closes the stream and denies re-entry.
func TestSecurityDashboardReconnect(t *testing.T) {
	d := newSecurityDashboard(t)
	d.add(t, 100, 50, 1, "credential-read", "high")
	path := dashboardPath + "/events"
	srv := httptest.NewServer(d.mux)
	defer srv.Close()
	subscribe := func(after string) (io.ReadCloser, *bufio.Scanner, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "GET", srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", dashboardOrigin)
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: d.tokens[d.Admin]})
		if after != "" {
			req.Header.Set("Last-Event-ID", after)
		}
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
			resp.Body.Close()
			t.Fatalf("GET events = %d %s, want 200 SSE", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		scanner := bufio.NewScanner(resp.Body)
		cursor := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "credential-read") || strings.Contains(line, d.Workspace) {
				resp.Body.Close()
				t.Fatal("stream leaked finding details")
			}
			if strings.HasPrefix(line, "id:") {
				cursor = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			}
			if line == "" && cursor != "" {
				return resp.Body, scanner, cursor
			}
		}
		resp.Body.Close()
		t.Fatalf("stream ended without change cursor: %v", scanner.Err())
		return nil, nil, ""
	}
	first, _, cursor := subscribe("")
	first.Close()
	d.add(t, 101, 50, 2, "credential-read", "critical")
	body, scanner, next := subscribe(cursor)
	defer body.Close()
	if next == cursor {
		t.Error("reconnect returned stale change cursor")
	}
	d.get(t, "/overview", 1, 2)
	d.exec(t, "UPDATE users SET role='member' WHERE id=$1", d.Admin)
	if err := d.registry.CloseMatching(func(s proxy.Scope) bool { return s.UserID == d.Admin }); err != nil {
		t.Fatal(err)
	}
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "data:") {
			t.Error("revoked stream emitted data")
			break
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("revoked stream did not close cleanly: %v", err)
	}
	d.send(t, d.Admin, "GET", path, "", 403)
}

// TestSecurityDashboardQuietProject exercises both event sources and a second
// project that has no findings but still needs attention on the overview.
func TestSecurityDashboardQuietProject(t *testing.T) {
	d := newSecurityDashboard(t)
	d.exec(t, `INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
 repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
 desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version,name)
 SELECT $1,installation_id,$2,$3,template_revision,platform_artifact_id,repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,
 network_policy_snapshot_json,desired_state,observed_state,generation,'quiet',created_at,updated_at,version,'Quiet project' FROM workspaces WHERE id=$4`, d.OtherWorkspace, d.OtherOwner, d.OtherProject, d.Workspace)
	d.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
 SELECT $1,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at FROM security_deployments WHERE workspace_id=$2 AND revision=1`, d.OtherWorkspace, d.Workspace)
	d.exec(t, `INSERT INTO security_coverage(workspace_id,generation,source,revision,status,last_received_at,last_probe_at)
 VALUES($1,$2,'falco',1,'healthy',$3,$3)`, d.OtherWorkspace, d.Generation, d.Now().Add(-91*time.Second).Format(time.RFC3339Nano))
	if err := security.ExpireCoverage(t.Context(), d.db, d.Now()); err != nil {
		t.Fatal(err)
	}
	d.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
 VALUES($1,$2,3,'enforce',$3,'current',$4,3,$4)`, d.Workspace, d.Generation, testsupport.ID(20), d.Now().Format(time.RFC3339Nano))
	d.add(t, 100, 50, 1, "credential-read", "high")
	for i, decision := range []security.Decision{security.WouldBlock, security.Deny} {
		event := security.Event{SourceEventID: testsupport.ID(uint32(i + 200)), ObservedAt: d.Now(), Source: security.Prempti, Revision: int64(1 + 2*i), RuleID: "workflow-edit", Kind: security.PolicyDecision, Decision: decision, Phase: security.Interactive, ReasonCode: "protected_edit", ResourceClass: "workflow"}
		if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, []security.Event{event}, d.Now()); err != nil {
			t.Fatal(err)
		}
	}
	full := d.get(t, "/overview", 3, 3)
	if full.BlockedCount == nil || *full.BlockedCount != 1 {
		t.Fatal("prediction counted as a block")
	}
	d.get(t, "/findings?decision=deny", 1, 1)
	d.get(t, "/findings?source=prempti", 2, 2)
	d.get(t, "/overview?projectId="+d.OtherProject, 0, 0)
	var quiet struct{ Items []security.WorkspaceHealth }
	raw := d.send(t, d.Admin, "GET", dashboardPath+"/workspaces?coverage=unavailable", "", 200)
	if json.Unmarshal(raw, &quiet) != nil || len(quiet.Items) != 1 || quiet.Items[0].ID != d.OtherWorkspace || len(quiet.Items[0].Gaps) != 1 {
		t.Fatal("quiet workspace lost its monitoring gap")
	}
}
