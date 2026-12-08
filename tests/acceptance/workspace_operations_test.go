package acceptance_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/provider/fake"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// TestWorkspaceOperationsAcceptance exercises admission and authority across
// the same retained workspace, checking the journal and reservations after
// rejected requests and after authorized maintenance and deletion.
func TestWorkspaceOperationsAcceptance(t *testing.T) {
	const origin = "https://management.test"
	ctx, now := t.Context(), time.Now().UTC()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "operations.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	ref := provider.WorkspaceRef{InstallationID: uuid.NewString(), WorkspaceID: uuid.NewString(), Generation: 1,
		OwnershipMarker: "fixture-owner"}
	machines := fake.New()
	vm, err := machines.Create(ctx, provider.CreateRequest{Ref: ref, OperationID: "fixture-create", NetworkMode: "nat",
		ArtifactID: "fixture-image", Release: "fixture", Resources: provider.Resources{CPU: 2, MemoryBytes: 1024 << 20, DiskBytes: 40 << 20}})
	if err != nil {
		t.Fatal(err)
	}
	ref = vm.Ref
	admin, owner := uuid.NewString(), uuid.NewString()
	seedRecoveryRestart(t, db, ref, owner, now)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
		VALUES($1,'admin@example.test','administrator','active','local','setup',$2,$2,1)`, admin, now.Format(time.RFC3339Nano))
	exec(`UPDATE users SET role='member' WHERE id=$1`, owner)
	exec(`UPDATE workspaces SET observed_state='stopped' WHERE id=$1`, ref.WorkspaceID)
	exec(`INSERT INTO reservations(workspace_id,cpu_count,memory_mib,disk_mib,cpu_memory_state,disk_state,reserved_at,cpu_memory_released_at)
		VALUES($1,2,1024,40,'released','reserved',$2,$2)`, ref.WorkspaceID, now.Format(time.RFC3339Nano))
	if err := workspace.NewStore(db).SetCapacityBudget(ctx, ref.InstallationID, workspace.Allocation{CPU: 1, MemoryMiB: 2048, DiskMiB: 80}, 0, admin, now); err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewStore(db)
	login := func(user string) (auth.Session, string) {
		t.Helper()
		session, token, err := auth.NewSession(uuid.NewString(), user, "normal", now, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
			return sessions.SaveSession(ctx, tx, session)
		}); err != nil {
			t.Fatal(err)
		}
		return session, token
	}
	_, adminToken := login(admin)
	ownerSession, ownerToken := login(owner)
	clock := time.Now
	journal, registry := operation.NewJournal(db, clock, uuid.NewString), &proxy.Registry{}
	power := web.WorkspacePowerHandler(db, origin, clock, journal, registry)
	_, maintenance := web.MaintenanceHandlers(db, origin, clock, journal)
	mux := http.NewServeMux()
	for _, handler := range []*web.AuthorizedHandler{&power, &maintenance} {
		mux.Handle(handler.Route.Method+" /api/v1"+handler.Route.Path, handler)
	}
	post := func(token, path, body, key, version string, wantStatus int, wantCode string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, origin+"/api/v1"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("If-Match", version)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var problem web.Problem
		if w.Code != wantStatus || wantCode != "" && (json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Code != wantCode) {
			t.Fatalf("POST %s = %d %s, want %d %s", path, w.Code, w.Body.String(), wantStatus, wantCode)
		}
		return w
	}
	actions := "/workspaces/" + ref.WorkspaceID + "/actions/"
	const initialVersion = `"1"`
	refusal := post(ownerToken, actions+"start", "{}", "acceptance-refused-start", initialVersion, 409, "workspace.capacity_exceeded")
	var problem web.Problem
	if err := json.Unmarshal(refusal.Body.Bytes(), &problem); err != nil || problem.Fields["resource"] != "cpu" {
		t.Errorf("capacity refusal points to %q (%v), want cpu", problem.Fields["resource"], err)
	}
	post(ownerToken, actions+"delete", "{}", "acceptance-denied-delete", initialVersion, 400, "workspace.confirm_data_loss")
	campaign := fmt.Sprintf(`{"releaseId":"fixture","deadline":%q}`, now.Add(time.Hour).Format(time.RFC3339Nano))
	post(ownerToken, "/admin/maintenance", campaign, "acceptance-denied-maintenance", "", 403, "")
	assertRecoveryEvidence(t, db, "refusal neither queued work nor spent capacity", `SELECT NOT EXISTS(SELECT 1 FROM operations)
		AND EXISTS(SELECT 1 FROM reservations WHERE workspace_id=$1 AND cpu_memory_state='released' AND disk_state='reserved')`, ref.WorkspaceID)

	closed := false
	unregister, err := registry.Register(proxy.Scope{UserID: owner, SessionID: ownerSession.ID, WorkspaceID: ref.WorkspaceID, Service: "ide"},
		func() error { return nil }, func() error { closed = true; return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unregister)
	if err := sessions.RevokeAndClose(ctx, ownerSession.ID, now, "logout", registry); err != nil || !closed {
		t.Fatalf("revoke and close returned %v and close callback=%t, want synchronous closure", err, closed)
	}
	post(ownerToken, actions+"start", "{}", "acceptance-revoked-start", initialVersion, 401, "auth.required")
	post(adminToken, "/admin/maintenance", campaign, "acceptance-admin-maintenance", "", 202, "")
	assertRecoveryEvidence(t, db, "administrator scheduled maintenance for the same generation", `SELECT EXISTS(
		SELECT 1 FROM maintenance_campaigns c JOIN maintenance_targets t ON t.campaign_id=c.operation_id
		WHERE c.created_by=$1 AND c.state='scheduled' AND t.workspace_id=$2 AND t.generation=1 AND t.operation_id IS NULL)`, admin, ref.WorkspaceID)
	exec(`UPDATE capacity_budgets SET cpu_limit=2`)
	exec(`INSERT INTO guest_registrations(workspace_id,generation,state) VALUES($1,1,'revoked')`, ref.WorkspaceID)
	started := post(adminToken, actions+"start", "{}", "acceptance-recovery-attempt", initialVersion, 202, "")
	var recovery operation.Operation
	if err := json.Unmarshal(started.Body.Bytes(), &recovery); err != nil || recovery.ID == "" {
		t.Fatalf("read admitted start = %+v (%v), want start operation", recovery, err)
	}
	worker := workspace.NewWorker(journal, nil, workspace.NewPowerExecutor(workspace.NewStore(db), machines, clock, nil))
	if err := worker.RunOnce(ctx, recovery.ID); err != nil {
		t.Fatal(err)
	}
	assertRecoveryEvidence(t, db, "revoked guest recovery failed without issuing a grant", `SELECT EXISTS(
		SELECT 1 FROM operations WHERE id=$1 AND status='failed') AND NOT EXISTS(SELECT 1 FROM enrollment_grants WHERE workspace_id=$2)`, recovery.ID, ref.WorkspaceID)
	if retained, err := machines.Inspect(ctx, ref); err != nil || retained.Power != provider.Stopped || retained.Ref != ref {
		t.Fatalf("provider after revoked recovery = %s/%+v (%v), want stopped/%+v", retained.Power, retained.Ref, err, ref)
	}
	post(adminToken, actions+"delete", `{"confirmDataLoss":true}`, "acceptance-confirmed-delete", `"2"`, 202, "")
	assertRecoveryEvidence(t, db, "confirmed deletion records authority and retains disk until cleanup", `SELECT EXISTS(
		SELECT 1 FROM workspaces w JOIN reservations r ON r.workspace_id=w.id JOIN audit_events a ON a.resource_id=w.id
		WHERE w.id=$1 AND w.desired_state='deleted' AND w.observed_state='stopped' AND w.deletion_commit_at IS NOT NULL
		AND r.disk_state='reserved' AND a.actor_id=$2 AND a.action='workspace.delete' AND a.reason_code='confirmed_data_loss')`, ref.WorkspaceID, admin)
}

// The helper can follow a provision or deliberately resume a retained workspace
// with one click. The SSH project folder arrives while the browser probe is held.
// A required-hook failure instead returns the shared cause without a handoff.
func TestClaudeOpenWhileBrowserStarts(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fresh, fail bool
	}{{"fresh", true, false}, {"resume", false, false}, {"failed hook", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			now := time.Now().UTC()
			db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "startup.db")})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			if err := database.Migrate(ctx, db, "sqlite"); err != nil {
				t.Fatal(err)
			}
			ref := provider.WorkspaceRef{InstallationID: uuid.NewString(), WorkspaceID: uuid.NewString(), Generation: 1, OwnershipMarker: "retained-owner", InstanceID: "retained"}
			owner := uuid.NewString()
			seedRecoveryRestart(t, db, ref, owner, now)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec("UPDATE installations SET claude_code_enabled=1")
			exec("UPDATE workspaces SET observed_state='stopped'")
			exec(`INSERT INTO reservations(workspace_id,cpu_count,memory_mib,disk_mib,cpu_memory_state,disk_state,reserved_at,cpu_memory_released_at) VALUES($1,2,1024,40,'released','reserved',$2,$2)`, ref.WorkspaceID, now.Format(time.RFC3339Nano))
			if err := workspace.NewStore(db).SetCapacityBudget(ctx, ref.InstallationID, workspace.Allocation{CPU: 2, MemoryMiB: 2048, DiskMiB: 80}, 0, owner, now); err != nil {
				t.Fatal(err)
			}
			if tc.fresh {
				exec("UPDATE workspaces SET desired_state='running',observed_state='provisioning',provider_instance_id=NULL")
				exec(`INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
					VALUES($1,$2,'provision',1,$3,'fresh','running',$4,1,'workspace.launch')`, uuid.NewString(), ref.WorkspaceID, owner, now.Format(time.RFC3339Nano))
			}
			var token string
			if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
				var err error
				token, _, err = auth.NewStore(db).IssueHelperCredential(ctx, tx, "old-session", now)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			folder := t.TempDir()
			if err := os.WriteFile(filepath.Join(folder, "edited"), []byte("uncommitted"), 0600); err != nil {
				t.Fatal(err)
			}
			monitor := workspace.NewServiceMonitor(func(ctx context.Context, _ workspace.ServiceBinding, service string) workspace.ServiceProof {
				if service == workspace.ProbeCodeServer {
					<-ctx.Done()
					return workspace.ServiceProof{}
				}
				if service == workspace.ServiceClaude {
					return workspace.ServiceProof{Available: true, ProjectFolder: folder}
				}
				return workspace.ServiceProof{Available: true}
			})
			t.Cleanup(monitor.Close)
			journal := operation.NewJournal(db, time.Now, uuid.NewString)
			admission := make(chan string, 1)
			journal.WorkspaceChanged = func(ctx context.Context, id string) error {
				start, err := workspace.ReadServiceStartup(ctx, db, id, now)
				if err != nil {
					return err
				}
				start.TunnelID = 1
				monitor.Update(start)
				select {
				case admission <- start.OperationID:
				default:
				}
				return nil
			}
			api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, nil, time.Now, "https://management.test", nil, monitor)
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "https://management.test/api/v1/ssh/workspaces/"+ref.WorkspaceID+"/claude-launch", nil)
				r.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				api.ServeHTTP(w, r)
				result <- w
			}()
			var attempt string
			select {
			case attempt = <-admission:
			case w := <-result:
				t.Fatalf("premature handoff: %d %s", w.Code, w.Body)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			exec("UPDATE workspaces SET provider_instance_id='fixture',observed_state='running'")
			exec("INSERT INTO guest_registrations(workspace_id,generation,state,certificate_not_after) VALUES($1,1,'active',$2)", ref.WorkspaceID, now.Add(time.Hour).Format(time.RFC3339Nano))
			if tc.fail {
				exec("INSERT INTO guest_dispatches(operation_id,dispatch_version,status,problem) VALUES($1,1,'failed','guest.required_setup_failed')", attempt)
			} else {
				exec("INSERT INTO guest_dispatches(operation_id,dispatch_version,status,container_id) VALUES($1,1,'running',$2)", attempt, strings.Repeat("a", 64))
			}
			if err := journal.WorkspaceChanged(ctx, ref.WorkspaceID); err != nil {
				t.Fatal(err)
			}
			select {
			case w := <-result:
				if tc.fail {
					if w.Code != 503 || !strings.Contains(w.Body.String(), "Required workspace setup failed") {
						t.Fatalf("failed required hook = %d %s, want 503 with shared reason", w.Code, w.Body)
					}
				} else {
					var target struct{ ProjectFolder string }
					if err := json.Unmarshal(w.Body.Bytes(), &target); w.Code != 200 || err != nil || target.ProjectFolder != folder {
						t.Fatalf("Claude handoff = %d %s %v, want retained folder", w.Code, w.Body, err)
					}
					bytes, err := os.ReadFile(filepath.Join(target.ProjectFolder, "edited"))
					if err != nil || string(bytes) != "uncommitted" {
						t.Fatalf("retained edit = %q, %v", bytes, err)
					}
					if got := monitor.Snapshot(ref.WorkspaceID)[workspace.ProbeCodeServer].State; got != workspace.ServiceStarting {
						t.Fatalf("browser = %s, want starting", got)
					}
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var count int
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM operations WHERE workspace_id=$1", ref.WorkspaceID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("admitted operations = %d, %v, want one", count, err)
			}
		})
	}
}
