//go:build !windows

// This fixture embeds a Unix controller and guest in the helper test process.
package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testutil/claudessh"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
	_ "modernc.org/sqlite"
)

// TestClaudeHelperControllerColdStart takes real helper requests through the mounted controller, journal and pinned guest SSH subsystem under a controlled clock.
func TestClaudeHelperControllerColdStart(t *testing.T) {
	for _, tc := range []struct {
		name         string
		delay        time.Duration
		drop, cancel bool
	}{
		{"twenty seconds", 20 * time.Second, false, false},
		{"near twelve minutes", 12*time.Minute - time.Second, false, false},
		{"lost response and explicit retry", 20 * time.Second, true, false},
		{"canceled during startup", 20 * time.Second, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newClaudeHelperFixture(t)
				db, token := claudeControllerDB(t, f.handler.origin)
				err := f.handler.store.Save(f.handler.origin, helperSession{AccountID: "paired-account", Credential: token, ExpiresAt: time.Now().Add(time.Hour)})
				if err != nil {
					t.Fatal(err)
				}
				guest := claudessh.New(t, testClaudeWorkspace, testClaudeFolder)
				journal := operation.NewJournal(db, time.Now, uuid.NewString)
				monitor := helperServiceMonitor(t, db, journal, guest)
				api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, time.Now, f.handler.origin, nil, monitor)
				attempts := 0
				f.handler.client = &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
					attempts++
					// Supply the TLS state assigned by net/http at the controller's management listener.
					r = r.Clone(r.Context())
					r.TLS = &tls.ConnectionState{}
					r.Body = http.NoBody
					w := httptest.NewRecorder()
					api.ServeHTTP(w, r)
					if tc.drop && attempts == 1 {
						return nil, errors.New("response lost after preparation")
					}
					return w.Result(), nil
				})}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan *httptest.ResponseRecorder, 2)
				go func() { result <- f.launch(ctx) }()
				synctest.Wait()
				verifyOneClaudeStart(t, db)
				go func() { result <- f.launch(ctx) }()
				synctest.Wait()
				time.Sleep(tc.delay)
				if tc.cancel {
					cancel()
				} else {
					err := proveHelperPrimary(t.Context(), db, journal)
					if err != nil {
						t.Fatal(err)
					}
				}
				for range 2 {
					w := <-result
					if !tc.cancel && !tc.drop && w.Code != 204 || (tc.cancel || tc.drop) && w.Code < 400 {
						t.Errorf("first launch = %d %s", w.Code, w.Body)
					}
				}
				if attempts != 1 {
					t.Fatalf("controller preparations = %d, want 1", attempts)
				}
				if tc.drop {
					if f.opened.Load() != 0 {
						t.Fatal("opened Desktop without receiving the controller response")
					}
					w := f.launch(t.Context())
					if w.Code != 204 || attempts != 2 {
						t.Errorf("explicit retry = %d %s, controller preparations %d", w.Code, w.Body, attempts)
					}
				}
				wantOpens := int32(1)
				if tc.cancel {
					wantOpens = 0
				}
				if f.opened.Load() != wantOpens {
					t.Errorf("native handoffs = %d, want %d", f.opened.Load(), wantOpens)
				}
				verifyOneClaudeStart(t, db)
			})
		})
	}
}

// Two helpers use the same controller and workspace. An absent local pairing,
// missing managed alias or outdated Desktop affects only the requesting computer.
func TestClaudeLocalPrerequisitesLeaveRemoteProofAvailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		good := newClaudeHelperFixture(t)
		db, token := claudeControllerDB(t, good.handler.origin)
		guest := claudessh.New(t, testClaudeWorkspace, testClaudeFolder)
		journal := operation.NewJournal(db, time.Now, uuid.NewString)
		monitor := helperServiceMonitor(t, db, journal, guest)
		api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, time.Now, good.handler.origin, nil, monitor)
		if err := good.handler.store.Save(good.handler.origin, helperSession{AccountID: "paired-account", Credential: token, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		good.handler.client = &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
			r = r.Clone(r.Context())
			r.TLS = &tls.ConnectionState{}
			r.Body = http.NoBody
			response := httptest.NewRecorder()
			api.ServeHTTP(response, r)
			return response.Result(), nil
		})}
		first := make(chan *httptest.ResponseRecorder, 1)
		go func() { first <- good.launch(t.Context()) }()
		synctest.Wait()
		verifyOneClaudeStart(t, db)
		if err := proveHelperPrimary(t.Context(), db, journal); err != nil {
			t.Fatal(err)
		}
		if w := <-first; w.Code != http.StatusNoContent {
			t.Fatalf("first authorized handoff = %d %s", w.Code, w.Body)
		}
		for _, local := range []string{"unpaired", "outdated Desktop", "missing SSH alias"} {
			other := newClaudeHelperFixture(t)
			switch local {
			case "unpaired":
				if err := other.handler.store.Remove(other.handler.origin); err != nil {
					t.Fatal(err)
				}
			case "outdated Desktop":
				other.version = "2.31225.0"
			case "missing SSH alias":
				if err := reconcileSSHConfig(other.handler.paths, other.handler.origin, "paired-account", nil); err != nil {
					t.Fatal(err)
				}
			}
			if local == "missing SSH alias" {
				r := httptest.NewRequest(http.MethodGet, "http://"+helperBrowserAddress+"/v1/ssh-alias?workspace="+testClaudeWorkspace+"&account=paired-account", nil)
				r.Header.Set("Origin", other.handler.origin)
				w := httptest.NewRecorder()
				other.handler.ServeHTTP(w, r)
				if w.Code != http.StatusNotFound {
					t.Errorf("missing managed alias = %d, want 404", w.Code)
				}
			} else {
				var problem helperLaunchProblem
				w := other.launch(t.Context())
				want := "helper.pairing_required"
				if local == "outdated Desktop" {
					want = "claude.desktop_update_required"
				}
				if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || problem.Code != want || w.Code != problem.Status || problem.Title == "" {
					t.Errorf("%s guidance = %d %s %v", local, w.Code, w.Body, err)
				}
			}
			if other.prepared.Load() != 0 || other.opened.Load() != 0 {
				t.Fatalf("%s caused controller preparation or native handoff", local)
			}
			if state := monitor.Snapshot(testClaudeWorkspace)[workspace.ServiceClaude].State; state != workspace.ServiceAvailable {
				t.Fatalf("shared Claude health after %s = %s", local, state)
			}
			if w := good.launch(t.Context()); w.Code != http.StatusNoContent {
				t.Fatalf("authorized computer after %s = %d %s", local, w.Code, w.Body)
			}
		}
		verifyOneClaudeStart(t, db)
		if good.opened.Load() != 4 {
			t.Errorf("authorized handoffs = %d, want 4 explicit clicks", good.opened.Load())
		}
	})
}

// TestClaudeHelperControllerTLS opens one project across real loopback HTTP, management HTTPS and the pinned SSH target.
func TestClaudeHelperControllerTLS(t *testing.T) {
	mux := http.NewServeMux()
	controller := httptest.NewTLSServer(mux)
	defer controller.Close()
	f := claudeHelperFixtureForOrigin(t, controller.URL)
	db, token := claudeControllerDB(t, controller.URL)
	err := f.handler.store.Save(controller.URL, helperSession{AccountID: "paired-account", Credential: token, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	guest := claudessh.New(t, testClaudeWorkspace, testClaudeFolder)
	journal := operation.NewJournal(db, time.Now, uuid.NewString)
	monitor := helperServiceMonitor(t, db, journal, guest)
	mux.Handle("/", web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, time.Now, controller.URL, nil, monitor))
	f.handler.client = controller.Client()
	loopback := httptest.NewServer(f.handler)
	defer loopback.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, loopback.URL+"/v1/claude-launch", strings.NewReader(testClaudeBody))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = helperBrowserAddress
	request.Header.Set("Origin", controller.URL)
	request.Header.Set("Content-Type", "application/json")
	ready := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				ready <- ctx.Err()
				return
			case <-ticker.C:
				// Reconciliation marks the guest ready only after the controller has durably admitted a start.
				r, err := db.ExecContext(ctx, `UPDATE workspaces SET observed_state='running' WHERE desired_state='running' AND observed_state='stopped'`)
				if err != nil {
					ready <- err
					return
				}
				count, err := r.RowsAffected()
				if err != nil {
					ready <- err
					return
				}
				if count == 1 {
					err = proveHelperPrimary(ctx, db, journal)
					ready <- err
					return
				}
			}
		}
	}()
	response, err := loopback.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 204 || f.opened.Load() != 1 {
		t.Errorf("loopback -> HTTPS -> SSH returned %d, native handoffs %d", response.StatusCode, f.opened.Load())
	}
	verifyOneClaudeStart(t, db)
}

// The fixture keeps the browser held while the production SSH target reader
// verifies the workspace folder through the test guest's pinned transport.
func helperServiceMonitor(t *testing.T, db *sql.DB, journal *operation.Journal, guest claudessh.Guest) *workspace.ServiceMonitor {
	t.Helper()
	monitor := workspace.NewServiceMonitor(func(ctx context.Context, b workspace.ServiceBinding, service string) workspace.ServiceProof {
		if service == workspace.ProbeCodeServer {
			<-ctx.Done()
			return workspace.ServiceProof{}
		}
		return web.ProbeSSHRoute(ctx, guest.Open, b.WorkspaceID, b.Generation, b.PrimaryID, service, true)
	})
	t.Cleanup(monitor.Close)
	journal.WorkspaceChanged = func(ctx context.Context, id string) error {
		s, err := workspace.ReadServiceStartup(ctx, db, id, time.Now())
		if err != nil {
			return err
		}
		s.TunnelID = 1
		monitor.Update(s)
		return nil
	}
	return monitor
}

func proveHelperPrimary(ctx context.Context, db *sql.DB, journal *operation.Journal) error {
	_, err := db.ExecContext(ctx, `UPDATE workspaces SET observed_state='running';
		INSERT INTO guest_registrations(workspace_id,generation,state,certificate_not_after) VALUES($1,1,'active',$2);
		INSERT INTO guest_dispatches(operation_id,dispatch_version,status,container_id)
			SELECT id,1,'running',$3 FROM operations WHERE workspace_id=$1 AND type='start'`,
		testClaudeWorkspace, time.Now().Add(time.Hour).Format(time.RFC3339Nano), strings.Repeat("a", 64))
	if err != nil {
		return err
	}
	return journal.WorkspaceChanged(ctx, testClaudeWorkspace)
}

func verifyOneClaudeStart(t *testing.T, db *sql.DB) {
	t.Helper()
	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM operations WHERE type='start' AND workspace_id=$1`, testClaudeWorkspace).Scan(&count); err != nil || count != 1 {
		t.Fatalf("journaled starts = %d, %v, want one", count, err)
	}
}

func claudeControllerDB(t *testing.T, origin string) (*sql.DB, string) {
	t.Helper()
	const installation = "00000000-0000-4000-8000-000000000009"
	db, _, err := database.OpenBootstrap(t.Context(), filepath.Join(t.TempDir(), "controller.db"), database.BootstrapSeed{
		ID: installation, Organization: "Test", Origin: origin, IDEPattern: "{workspace}.ide.test", PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.ExecContext(t.Context(), `UPDATE installations SET state='active',claude_code_enabled=1;
		INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
		 VALUES('paired-account','owner@example.test','member','active','local','setup','now','now',1);
		INSERT INTO platform_artifacts(id,release_id,architecture,platform_version,guest_release,protocol_version,
		 owned_resources_json,digests_json,provenance_json,manifest_json,manifest_sha256,bundle_name,imported_by,imported_at,state)
		 VALUES('artifact','test','amd64','test','test','1','[]','{}','{}','{}','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','fixture','paired-account','now','available');
		INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,repository_url,devcontainer_path,
		 cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version,provider_instance_id)
		 VALUES($1,$2,'paired-account','template',1,'artifact','https://example.test/project','devcontainer.json',
		 2,1024,40,'{"mode":"shared"}','stopped','stopped',1,'owned','now','now',1,'retained-vm');
		INSERT INTO capacity_budgets(installation_id,cpu_limit,memory_mib_limit,disk_mib_limit,updated_by,updated_at,version)
		 VALUES($2,2,1024,40,'paired-account','now',1);
		INSERT INTO reservations(workspace_id,cpu_count,memory_mib,disk_mib,cpu_memory_state,disk_state,reserved_at,cpu_memory_released_at)
		 VALUES($1,2,1024,40,'released','reserved','now','now')`, testClaudeWorkspace, installation)
	if err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db)
	session, _, err := auth.NewSession("desktop-session", "paired-account", "normal", time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var token string
	err = database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		if err := store.SaveSession(t.Context(), tx, session); err != nil {
			return err
		}
		token, _, err = store.IssueHelperCredential(t.Context(), tx, session.ID, time.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, token
}

// Exercise controller deletion and launch admission, then consume each real
// discovery response as the helper would after a workspace is replaced.
func TestClaudeDiscoveryAfterDeleteAndRecreate(t *testing.T) {
	const origin = "https://management.test"
	const installation = "00000000-0000-4000-8000-000000000009"
	ctx := t.Context()
	db, token := claudeControllerDB(t, origin)
	journal := operation.NewJournal(db, time.Now, uuid.NewString)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, nil, time.Now, origin, nil)
	client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.TLS = &tls.ConnectionState{}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, r)
		return res.Result(), nil
	})}
	paths := sshConfigFixture(t)
	session := helperSession{AccountID: "paired-account", Credential: token, ExpiresAt: time.Now().Add(time.Hour)}
	check := func(id string) {
		t.Helper()
		if err := syncHelperAliases(ctx, client, paths, origin, session, time.Now); err != nil {
			t.Fatal(err)
		}
		var settings struct {
			Connections []claudeConnection `json:"sshConfigs"`
		}
		if err := json.Unmarshal([]byte(readSSHConfigFixture(t, paths.ClaudeSettingsFile)), &settings); err != nil {
			t.Fatal(err)
		}
		if id == "" {
			if len(settings.Connections) != 0 {
				t.Fatalf("discovery after deletion = %+v, want no connections", settings.Connections)
			}
			return
		}
		if len(settings.Connections) != 1 || settings.Connections[0].Name != "Payments" || settings.Connections[0].Host != id {
			t.Fatalf("discovery for %s = %+v, want Payments backed by that UUID", id, settings.Connections)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE workspaces SET name='Payments'; UPDATE capacity_budgets SET disk_mib_limit=80`); err != nil {
		t.Fatal(err)
	}
	check(testClaudeWorkspace)
	err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		_, err := workspace.AdmitPower(ctx, tx, journal, workspace.PowerIntent{WorkspaceID: testClaudeWorkspace, ActorID: session.AccountID, RequestKey: uuid.NewString(), Action: "delete", Version: 1}, time.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	check("")
	id := uuid.NewString()
	err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
		_, err := workspace.AdmitLaunch(ctx, tx, journal, workspace.LaunchIntent{
			InstallationID: installation, WorkspaceID: id, OwnerID: session.AccountID, RequestKey: uuid.NewString(), TemplateID: "template", TemplateRevision: 1, ArtifactID: "artifact",
			Name: "Payments", RepositoryURL: "https://github.com/example/payments.git", DevcontainerPath: "devcontainer.json", NetworkPolicyJSON: `{"mode":"shared"}`,
			Allocation: workspace.Allocation{CPU: 2, MemoryMiB: 1024, DiskMiB: 40}, OwnershipMarker: uuid.NewString(),
		}, time.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	check(id)
}
