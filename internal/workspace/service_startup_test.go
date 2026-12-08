package workspace

import (
	"strings"
	"testing"
	"time"
)

// A retained VM may still have the previous launch's successful receipt while a
// new start is being admitted. Only a receipt for the latest attempt opens its gate.
func TestReadServiceStartupBindsCurrentAttempt(t *testing.T) {
	db := openWorkspaceDatabase(t, "sqlite")
	seedReservationWorkspaces(t, db, "retained")
	t.Cleanup(func() {
		for _, q := range []string{"DELETE FROM guest_dispatches", "DELETE FROM operations", "DELETE FROM guest_registrations"} {
			if _, err := db.Exec(q); err != nil {
				t.Error(err)
			}
		}
	})
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	primary := strings.Repeat("b", 64)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE workspaces SET observed_state='running'")
	exec("INSERT INTO guest_registrations(workspace_id,generation,state,certificate_not_after) VALUES('retained',1,'active',$1)", now.Add(time.Hour).Format(time.RFC3339))
	insert := func(id, status string, stamp time.Time) {
		exec(`INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
		VALUES($1,'retained','start',1,'reservation-owner',$1,$2,$3,1,'workspace.start')`, id, status, stamp.Format(time.RFC3339))
	}
	read := func() ServiceStartup {
		t.Helper()
		state, err := ReadServiceStartup(t.Context(), db, "retained", now)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	insert("old", "succeeded", now.Add(-time.Hour))
	exec("INSERT INTO guest_dispatches(operation_id,dispatch_version,status,container_id) VALUES('old',2,'succeeded',$1)", primary)
	if s := read(); !s.Probeable || s.PrimaryID != primary || s.Starting {
		t.Fatalf("settled startup = %+v, want previous gate eligible for fresh checks", s)
	}
	insert("resume", "pending", now)
	if s := read(); s.Probeable || !s.Starting || s.OperationID != "resume" || !s.AdmittedAt.Equal(now) {
		t.Fatalf("new resume = %+v, want a new startup waiting for its own receipt", s)
	}
	exec("INSERT INTO guest_dispatches(operation_id,dispatch_version,status,problem) VALUES('resume',3,'failed','guest.required_setup_failed')")
	if s := read(); s.Probeable || s.GateFailure == "" {
		t.Fatalf("failed hook = %+v, want shared gate failure", s)
	}
	exec("UPDATE guest_dispatches SET status='running', container_id=$1,problem='' WHERE operation_id='resume'", primary)
	if s := read(); !s.Probeable || s.PrimaryID != primary || s.DispatchVersion != 3 {
		t.Fatalf("reached gate = %+v, want current resume receipt", s)
	}
	exec("UPDATE guest_registrations SET state='revoked'")
	if s := read(); s.Probeable {
		t.Fatalf("revoked guest = %+v, want probes disabled", s)
	}
	// Stop and deliberate resume can share a timestamp on a coarse clock.
	// The active admitted start must supersede the settled stop regardless of UUID order.
	exec("UPDATE operations SET status='succeeded' WHERE id='resume'")
	exec(`INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
		VALUES('zz-stop','retained','stop',1,'reservation-owner','zz-stop','succeeded',$1,1,'workspace.stop')`, now.Format(time.RFC3339))
	insert("aa-next-start", "pending", now)
	if s := read(); s.OperationID != "aa-next-start" || !s.Starting {
		t.Fatalf("same-time admitted start = %+v, want aa-next-start", s)
	}
	exec("UPDATE workspaces SET desired_state='stopped'")
	if s := read(); s.WorkspaceID != "" {
		t.Fatalf("stopped intent = %+v, want no primary startup", s)
	}
}
