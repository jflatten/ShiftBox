//go:build !windows

// This fixture embeds a Unix controller and guest in the helper test process.
package main

import (
	"context"
	"crypto/tls"
	"database/sql"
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
		{"near four minutes", 4*time.Minute - time.Second, false, false},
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
				api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, time.Now, f.handler.origin, nil)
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
					_, err := db.ExecContext(t.Context(), `UPDATE workspaces SET observed_state='running';
						UPDATE operation_steps SET status='succeeded' WHERE step_key='verify_ide'`)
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
	mux.Handle("/", web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, time.Now, controller.URL, nil))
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
					_, err = db.ExecContext(ctx, `UPDATE operation_steps SET status='succeeded' WHERE step_key='verify_ide'`)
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
