package contract_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// TestWorkspaceProbeResultsAPI verifies that workspace detail exposes only
// fresh observations from a running workspace's current registration.
func TestWorkspaceProbeResultsAPI(t *testing.T) {
	const origin = "https://management.test"
	const templateID = "00000000-0000-4000-8000-000000000003"
	const workspaceID = "00000000-0000-4000-8000-000000000004"
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "probes.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("A", 43)
	now := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	seedWorkspaceLaunch(t, db, templateID, token, now)
	seedStoppedAPIWorkspace(t, db, templateID, workspaceID)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	report := []workspace.ProbeResult{{ID: workspace.ProbeCodeServer, Status: workspace.ProbeError}}
	exec(`INSERT INTO guest_registrations (workspace_id,generation,state,probe_reported_at,probe_results_json)
		VALUES ($1,1,'active',$2,'[{"id":"code-server","status":"error"}]')`, workspaceID, now.Format("2006-01-02T15:04:05.000000000Z"))
	_, detail := web.WorkspaceReadHandlers(db, origin, func() time.Time { return now }, nil)
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/workspaces/{workspaceId}", &detail)
	check := func(want []workspace.ProbeResult) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, origin+"/api/v1/workspaces/"+workspaceID, nil)
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		var data struct {
			Probes []workspace.ProbeResult `json:"probes"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &data); response.Code != http.StatusOK ||
			err != nil || data.Probes == nil || !slices.Equal(data.Probes, want) {
			t.Fatalf("workspace detail = %d %s (%v), want probes %+v", response.Code, response.Body, err, want)
		}
	}
	check(nil)
	exec("UPDATE workspaces SET desired_state='running',observed_state='running' WHERE id=$1", workspaceID)
	check(report)
	exec("UPDATE workspaces SET generation=2 WHERE id=$1", workspaceID)
	check(nil)
	exec("UPDATE workspaces SET generation=1 WHERE id=$1", workspaceID)
	now = now.Add(91 * time.Second)
	check(nil)
}

// serviceAPIFixture keeps the real management session and journal clock in sync
// while a controllable controller probe holds any selected route.
type serviceAPIFixture struct {
	db                *sql.DB
	origin, id, token string
	now               time.Time
	monitor           *workspace.ServiceMonitor
}

func newServiceAPIFixture(t *testing.T) serviceAPIFixture {
	t.Helper()
	const template = "00000000-0000-4000-8000-000000000003"
	f := serviceAPIFixture{id: "00000000-0000-4000-8000-000000000004", origin: "https://management.test", token: strings.Repeat("A", 43), now: time.Now().UTC()}
	db, err := database.Open(t.Context(), database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "services.db")})
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(t.Context(), db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	seedWorkspaceLaunch(t, db, template, f.token, f.now)
	seedStoppedAPIWorkspace(t, db, template, f.id)
	f.monitor = workspace.NewServiceMonitor(func(ctx context.Context, _ workspace.ServiceBinding, service string) workspace.ServiceProof {
		if service == "claude-code" {
			<-ctx.Done()
			return workspace.ServiceProof{}
		}
		return workspace.ServiceProof{Available: true}
	})
	t.Cleanup(f.monitor.Close)
	return f
}

func (f serviceAPIFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f serviceAPIFixture) prepare(t *testing.T) workspace.ServiceStartup {
	t.Helper()
	f.exec(t, `UPDATE workspaces SET observed_state='running',desired_state='running';
 UPDATE reservations SET cpu_memory_state='reserved',cpu_memory_released_at=NULL;
 INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
 VALUES('00000000-0000-4000-8000-000000000075',$1,'provision',1,'member','fresh-click','running',$2,1,'workspace.launch');
 INSERT INTO guest_registrations(workspace_id,generation,state,certificate_not_after) VALUES($1,1,'active',$3);
 INSERT INTO guest_dispatches(operation_id,dispatch_version,status,container_id) VALUES('00000000-0000-4000-8000-000000000075',1,'running','final-container')`, f.id, f.now.Format(time.RFC3339Nano), f.now.Add(time.Hour).Format(time.RFC3339Nano))
	start, err := workspace.ReadServiceStartup(t.Context(), f.db, f.id, f.now)
	if err != nil || !start.Probeable {
		t.Fatalf("ReadServiceStartup(%s) = %+v %v, want probeable launch", f.id, start, err)
	}
	start.TunnelID = 11
	f.monitor.Update(start)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, service := range []string{"code-server", "ssh"} {
		o, err := f.monitor.Wait(ctx, start.ServiceBinding, service)
		if err != nil || o.State != "available" {
			t.Fatalf("Wait(%s) = %+v %v, want fresh result", service, o, err)
		}
	}
	return start
}

// Inventory and detail retain their legacy fields and agree on live status,
// including a requestable pending route and an empty settled stopped map.
func TestServiceAvailabilityReads(t *testing.T) {
	f := newServiceAPIFixture(t)
	f.exec(t, `UPDATE installations SET claude_code_enabled=1`)
	list, detail := web.WorkspaceReadHandlers(f.db, f.origin, func() time.Time { return f.now }, nil, f.monitor)
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/workspaces", &list)
	mux.Handle("GET /api/v1/workspaces/{workspaceId}", &detail)
	type view struct {
		ServiceStates       map[string]string
		RequestableServices []string
		CanOpenIDE          bool
		Services            []string
		Probes              []workspace.ProbeResult
	}
	check := func(states map[string]string, actions []string, ide bool) {
		t.Helper()
		for _, path := range []string{"", "/" + f.id} {
			r := httptest.NewRequest(http.MethodGet, f.origin+"/api/v1/workspaces"+path, nil)
			r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: f.token})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			var v view
			var page struct{ Items []view }
			if w.Code != 200 {
				t.Fatalf("GET %s = %d %s", path, w.Code, w.Body)
			}
			if path == "" {
				if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 {
					t.Fatalf("inventory = %s, %v", w.Body, err)
				}
				v = page.Items[0]
				if v.Services == nil {
					t.Fatal("inventory omitted legacy services")
				}
			} else {
				if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
					t.Fatal(err)
				}
				if v.Probes == nil {
					t.Fatal("detail omitted legacy probes")
				}
			}
			if v.ServiceStates == nil || !maps.Equal(v.ServiceStates, states) || !slices.Equal(v.RequestableServices, actions) || v.CanOpenIDE != ide {
				t.Fatalf("GET %s = %+v, want states %v, actions %v, canOpenIde=%t", path, v, states, actions, ide)
			}
		}
	}
	actions := []string{"code-server", "ssh", "claude-code"}
	check(map[string]string{}, actions, false)
	f.prepare(t)
	check(map[string]string{"code-server": "available", "ssh": "available", "claude-code": "starting"}, actions, true)
}

// Only a currently visible workspace ID may leave the management event stream.
// A policy invalidation carries no IDs even if several probe updates coalesce.
func TestWorkspaceServiceEventWire(t *testing.T) {
	f := newServiceAPIFixture(t)
	h := web.WorkspaceServiceEventsHandler(f.db, f.origin, func() time.Time { return f.now }, &proxy.Registry{}, f.monitor)
	server := httptest.NewServer(&h)
	defer server.Close()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: f.token})
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events = %d %v, want SSE", resp.StatusCode, resp.Header)
	}
	reader := bufio.NewReader(resp.Body)
	frame := func() (string, string) {
		t.Helper()
		var event, data string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, "event: ") {
				event = strings.TrimSpace(line[len("event: "):])
			}
			if strings.HasPrefix(line, "data: ") {
				data = strings.TrimSpace(line[len("data: "):])
			}
			if line == "\n" && event != "" {
				return event, data
			}
		}
	}
	const other = "00000000-0000-4000-8000-000000000009"
	f.exec(t, `INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
		repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,desired_state,observed_state,
		generation,ownership_marker,created_at,updated_at,version)
		SELECT $1,installation_id,'owner',template_id,template_revision,platform_artifact_id,repository_url,devcontainer_path,
		cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,'running','provisioning',1,$1,created_at,updated_at,1
		FROM workspaces WHERE id=$2`, other, f.id)
	f.monitor.Update(workspace.ServiceStartup{ServiceBinding: workspace.ServiceBinding{WorkspaceID: other}, Starting: true, AdmittedAt: f.now})
	f.monitor.Update(workspace.ServiceStartup{ServiceBinding: workspace.ServiceBinding{WorkspaceID: f.id}, Starting: true, AdmittedAt: f.now})
	if name, data := frame(); name != "workspace.services.changed" || data != `{"workspaceId":"`+f.id+`"}` {
		t.Fatalf("visible invalidation = %q %s, want workspace ID only", name, data)
	}
	f.monitor.Refresh()
	if name, data := frame(); name != "workspace.services.refresh" || data != "{}" {
		t.Fatalf("policy invalidation = %q %s, want empty refresh", name, data)
	}
}
