package web_test

import (
	"context"
	"database/sql"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// An initial launch has no VM or guest probe yet. Its owner can request a
// service while both views show the same pending state, without granting entry.
func TestPrimaryServicesDuringProvision(t *testing.T) {
	db := keepAliveDatabase(t)
	_, request := lifecycleReads(t, db)
	// The lifecycle read fixture is signed in at midnight. Admit the launch at
	// that clock time so this exercises provisioning before its startup deadline.
	executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='running',observed_state='provisioning',provider_instance_id=NULL;
 INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
 VALUES('launch',$1,'provision',1,'user','launch','pending','2026-11-14T00:00:00Z',1,'workspace.launch');
 INSERT INTO operation_steps(operation_id,step_index,step_key,label,status) VALUES('launch',0,'provision','Create VM','pending')`, lifecycleWorkspaceID)
	type item struct {
		ServiceStates map[string]string
		CanOpenIDE    bool
	}
	var detail item
	var list struct{ Items []item }
	decodeLifecycleRead(t, request("/"+lifecycleWorkspaceID), &detail)
	decodeLifecycleRead(t, request(""), &list)
	want := map[string]string{"code-server": "starting", "ssh": "starting"}
	if len(list.Items) != 1 || !maps.Equal(list.Items[0].ServiceStates, want) || !maps.Equal(detail.ServiceStates, want) || detail.CanOpenIDE {
		t.Fatalf("unexpected startup projections: list=%+v detail=%+v", list, detail)
	}
}

func serviceViewerSession(t *testing.T, db *sql.DB, user string, now time.Time) string {
	t.Helper()
	session, token, err := auth.NewSession("session-"+user, user, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		return auth.NewStore(db).SaveSession(t.Context(), tx, session)
	}); err != nil {
		t.Fatal(err)
	}
	return token
}

// Both authorized viewers see the same held browser and completed SSH proof.
// A lifecycle administrator sees no launch data after their grant is revoked.
func TestTwoViewersSeeCurrentServiceEvidence(t *testing.T) {
	db := keepAliveDatabase(t)
	now := time.Now().UTC()
	executeLifecycleFixture(t, db, `UPDATE workspaces SET observed_state='running',desired_state='running',provider_instance_id='vm';
 INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
 VALUES('fresh-launch',$1,'provision',1,'user','launch','running',$2,1,'workspace.launch');
 INSERT INTO guest_registrations(workspace_id,generation,state,certificate_not_after) VALUES($1,1,'active',$3);
 INSERT INTO guest_dispatches(operation_id,dispatch_version,status,container_id) VALUES('fresh-launch',1,'running','private-container-id');
 INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
 VALUES('admin','admin@example.test','administrator','active','local','setup','now','now',1);
 INSERT INTO resource_grants(id,subject_user_id,resource_type,resource_id,action,granted_by,granted_at)
 VALUES('access','admin','workspace',$1,'workspace.connect_admin','user',$2)`, lifecycleWorkspaceID, now.Format(time.RFC3339Nano), now.Add(time.Hour).Format(time.RFC3339Nano))
	owner := serviceViewerSession(t, db, "user", now)
	admin := serviceViewerSession(t, db, "admin", now)
	monitor := workspace.NewServiceMonitor(func(ctx context.Context, _ workspace.ServiceBinding, id string) workspace.ServiceProof {
		if id == "ssh" {
			return workspace.ServiceProof{Available: true}
		}
		<-ctx.Done()
		return workspace.ServiceProof{}
	})
	defer monitor.Close()
	start, err := workspace.ReadServiceStartup(t.Context(), db, lifecycleWorkspaceID, now)
	if err != nil || !start.Probeable {
		t.Fatalf("read startup = %+v %v", start, err)
	}
	start.TunnelID = 15
	monitor.Update(start)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if got, err := monitor.Wait(ctx, start.ServiceBinding, "ssh"); err != nil || got.State != "available" {
		t.Fatalf("SSH proof = %+v %v", got, err)
	}
	list, detail := web.WorkspaceReadHandlers(db, "https://management.test", func() time.Time { return now }, nil, monitor)
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/workspaces", &list)
	mux.Handle("GET /api/v1/workspaces/{workspaceId}", &detail)
	type projection struct {
		ServiceStates, ServiceReasons map[string]string
		RequestableServices           []string
		CanOpenIDE                    bool
	}
	check := func(token string, states map[string]string, actions []string, reason string) {
		t.Helper()
		for _, path := range []string{"", "/" + lifecycleWorkspaceID} {
			r := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/workspaces"+path, nil)
			r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			var v projection
			if path == "" {
				var l struct{ Items []projection }
				decodeLifecycleRead(t, w, &l)
				if len(l.Items) != 1 {
					t.Fatalf("list = %+v", l)
				}
				v = l.Items[0]
			} else {
				decodeLifecycleRead(t, w, &v)
			}
			if v.CanOpenIDE || !maps.Equal(v.ServiceStates, states) || !slices.Equal(v.RequestableServices, actions) || strings.Contains(w.Body.String(), "private-container-id") {
				t.Fatalf("view %s = %+v want %v, %v without private primary", path, v, states, actions)
			}
			if reason != "" && (v.ServiceReasons["ssh"] != reason || v.ServiceReasons["code-server"] != reason) {
				t.Errorf("reasons = %+v want shared cause", v.ServiceReasons)
			}
		}
	}
	states := map[string]string{"code-server": "starting", "ssh": "available"}
	check(owner, states, []string{"code-server", "ssh"}, "")
	check(admin, states, []string{"code-server", "ssh"}, "")
	executeLifecycleFixture(t, db, `UPDATE resource_grants SET revoked_at=$1 WHERE id='access'`, now.Format(time.RFC3339Nano))
	check(admin, map[string]string{}, nil, "")
	start.GateFailure = "Required project setup failed."
	monitor.Update(start)
	check(owner, map[string]string{"code-server": "failed", "ssh": "failed"}, nil, start.GateFailure)
	var grants, operations int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM origin_grants),(SELECT count(*) FROM operations)").Scan(&grants, &operations); err != nil || grants != 0 || operations != 1 {
		t.Errorf("passive reads created grants/operations = %d/%d %v", grants, operations, err)
	}
}

// A pre-existing running workspace can lack an attributable startup receipt.
// Its owner still sees the services, with no entry until current proof exists.
func TestSettledPrimaryWithoutCurrentProof(t *testing.T) {
	db := keepAliveDatabase(t)
	_, request := lifecycleReads(t, db)
	executeLifecycleFixture(t, db, "UPDATE workspaces SET desired_state='running',observed_state='running',provider_instance_id='vm'")
	var view struct {
		ServiceStates       map[string]string
		RequestableServices []string
	}
	decodeLifecycleRead(t, request("/"+lifecycleWorkspaceID), &view)
	if !maps.Equal(view.ServiceStates, map[string]string{"code-server": "unknown", "ssh": "unknown"}) || len(view.RequestableServices) != 0 {
		t.Fatalf("settled workspace without receipt = %+v, want unknown services and no entry", view)
	}
}
