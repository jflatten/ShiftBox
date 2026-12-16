package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// TestSecurityResponseStop follows the administrator's confirmation through
// the normal power endpoint, a lost stop reply and a controller restart.
func TestSecurityResponseStop(t *testing.T) {
	const origin = "https://management.test"
	ctx := t.Context()
	f := newCapacityFixture(t, workspace.Allocation{CPU: 2, MemoryMiB: 1024, DiskMiB: 40})
	machines := &capacityProvider{Provider: f.machines}
	workspaceID, other := f.ref.WorkspaceID, testsupport.ID(503)
	finding, second, foreign := testsupport.ID(504), testsupport.ID(505), testsupport.ID(506)
	capacityExec(t, f.db, `INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
		repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
		desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version)
		SELECT $1,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
		repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
		'stopped','stopped',1,'other',created_at,updated_at,1 FROM workspaces WHERE id=$2`, other, workspaceID)
	for id, target := range map[string]string{finding: workspaceID, second: workspaceID, foreign: other} {
		capacityExec(t, f.db, `INSERT INTO security_findings(id,workspace_id,source,rule_id,decision,first_received_at,last_received_at,peak_severity)
			VALUES($1,$2,'falco',$3,'detected','now','now','critical')`, id, target, "rule-"+id)
	}
	capacityExec(t, f.db, "UPDATE users SET role='administrator' WHERE id=$1", f.owner)
	session, token, err := auth.NewSession(uuid.NewString(), f.owner, "normal", time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return auth.NewStore(f.db).SaveSession(ctx, tx, session)
	}); err != nil {
		t.Fatal(err)
	}

	request := func(requestCtx context.Context, id string, want int) operation.Operation {
		t.Helper()
		journal := operation.NewJournal(f.db, time.Now, uuid.NewString)
		power := web.WorkspacePowerHandler(f.db, origin, time.Now, journal, &proxy.Registry{})
		mux := http.NewServeMux()
		mux.Handle("POST /api/v1"+power.Route.Path, &power)
		r := httptest.NewRequestWithContext(requestCtx, "POST", origin+"/api/v1/workspaces/"+workspaceID+"/actions/stop", strings.NewReader(`{"findingId":"`+id+`"}`))
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("If-Match", `"1"`)
		r.Header.Set("Idempotency-Key", "security-response-stop")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if requestCtx.Err() != nil {
			if w.Code == http.StatusAccepted {
				t.Fatal("POST stop(cancelled) = accepted, want no admission")
			}
			return operation.Operation{}
		}
		if w.Code != want {
			t.Fatalf("POST stop(%s) = %d %s, want %d", id, w.Code, w.Body.String(), want)
		}
		var op operation.Operation
		if want == 202 && (json.Unmarshal(w.Body.Bytes(), &op) != nil || op.ID == "") {
			t.Fatalf("POST stop(%s) = %s, want a durable operation", id, w.Body.String())
		}
		return op
	}
	before := f.snapshot(t)
	checkNoStop := func() {
		t.Helper()
		var count int
		err := f.db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM operations)+(SELECT COUNT(*) FROM security_reviews)").Scan(&count)
		if got := f.snapshot(t); err != nil || count != 0 || got != before || machines.stops != 0 {
			t.Fatalf("unconfirmed stop = %+v, %d records, %d stops, %v, want unchanged running workspace and no effects", got, count, machines.stops, err)
		}
	}
	// Simulate cancellation before the server can admit the stop. Browser
	// coverage separately verifies that cancelling the dialog sends nothing.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	request(cancelled, finding, 0)
	checkNoStop()
	// The owner retains lifecycle rights after demotion but loses review authority.
	capacityExec(t, f.db, "UPDATE users SET role='member' WHERE id=$1", f.owner)
	request(ctx, finding, 403)
	checkNoStop()
	capacityExec(t, f.db, "UPDATE users SET role='administrator' WHERE id=$1", f.owner)
	request(ctx, foreign, 400)
	checkNoStop()

	op := request(ctx, finding, 202)
	request(ctx, second, 409)
	run := func(want error) {
		t.Helper()
		journal := operation.NewJournal(f.db, time.Now, uuid.NewString)
		worker := workspace.NewWorker(journal, nil, workspace.NewPowerExecutor(workspace.NewStore(f.db), machines, time.Now, nil))
		if err := worker.RunOnce(ctx, op.ID); !errors.Is(err, want) {
			t.Fatalf("RunOnce(stop) = %v, want %v", err, want)
		}
	}
	check := func(status, observed, compute string) {
		t.Helper()
		if retry := request(ctx, finding, 202); retry.ID != op.ID || retry.Status != status {
			t.Fatalf("replayed stop = %s/%s, want %s/%s", retry.ID, retry.Status, op.ID, status)
		}
		var records, links, ops int
		err := f.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM security_reviews), COUNT(*), (SELECT COUNT(*) FROM operations)
			FROM security_reviews WHERE finding_id=$1 AND actor_id=$2 AND change_type='response' AND operation_id=$3`, finding, f.owner, op.ID).Scan(&records, &links, &ops)
		if err != nil || records != 1 || links != 1 || ops != 1 || machines.stops != 1 {
			t.Fatalf("response(%s) = %d reviews, %d links, %d operations, %d provider stops, %v, want one each", status, records, links, ops, machines.stops, err)
		}
		if got := f.snapshot(t); got.observed != observed || got.compute != compute || got.disk != "reserved" || got.desired != "stopped" {
			t.Fatalf("workspace(%s) = %+v, want %s, compute %s and retained disk", status, got, observed, compute)
		}
	}
	capacityExec(t, f.db, "INSERT INTO guest_dispatches(operation_id,dispatch_version,status) VALUES($1,1,'succeeded')", op.ID)
	run(nil)
	machines.LoseReply("stop")
	run(provider.ErrOutcomeUnknown)
	check("waiting", "running", "reserved")
	f.reopen(t)
	run(nil)
	check("succeeded", "stopped", "released")
}
