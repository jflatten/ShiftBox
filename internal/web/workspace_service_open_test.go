package web_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

// TestServiceOpenFirstTerminal commits one stopped click, then delivers two
// monitor changes while the post-commit refresh is still on the stack. A new
// click may use recovery but the admitted click must retain its first outcome.
func TestServiceOpenFirstTerminal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"failed then recovered", 503, "workspace.service_failed"},
		{"deadline during shared gate", 504, "workspace.service_timeout"},
		{"replaced primary", 409, "workspace.service_changed"},
		{"replaced tunnel", 409, "workspace.service_changed"},
		{"controller restart", 409, "workspace.service_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, journal := stoppedSSHWorkspace(t)
			now := time.Now().UTC()
			token := connectionGrantSession(t, db, now, "user", "browser")
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			var fail atomic.Bool
			fail.Store(tc.name == "failed then recovered")
			monitor := workspace.NewServiceMonitor(func(_ context.Context, _ workspace.ServiceBinding, service string) workspace.ServiceProof {
				if service == workspace.ServiceSSH && fail.CompareAndSwap(true, false) {
					return workspace.ServiceProof{Failure: "SSH could not verify the running developer."}
				}
				return workspace.ServiceProof{Available: true}
			})
			defer monitor.Close()
			var first sync.Once
			journal.WorkspaceChanged = func(ctx context.Context, id string) error {
				first.Do(func() {
					prior, err := workspace.ReadServiceStartup(ctx, db, id, now)
					if err != nil {
						t.Fatal(err)
					}
					prior.AdmittedAt = time.Now()
					if tc.name == "deadline during shared gate" {
						prior.AdmittedAt = prior.AdmittedAt.Add(-workspace.ServiceStartupTimeout)
					}
					monitor.Update(prior)
					setSSHFixtureGate(t, db, id, now)
					live, err := workspace.ReadServiceStartup(ctx, db, id, now)
					if err != nil {
						t.Fatal(err)
					}
					live.AdmittedAt, live.TunnelID = prior.AdmittedAt, 1
					before := live
					before.Probeable = false
					switch tc.name {
					case "failed then recovered":
						monitor.Update(live)
						firstResult, err := monitor.Wait(ctx, live.ServiceBinding, workspace.ServiceSSH)
						if err != nil || firstResult.State != workspace.ServiceFailed {
							t.Fatalf("initial SSH route outcome = %+v, %v", firstResult, err)
						}
						// A tunnel reconnect triggers a fresh, independently successful check.
						live.TunnelID++
					case "replaced primary":
						before.PrimaryID = strings.Repeat("a", 64)
					case "replaced tunnel":
						before.TunnelID = 2
					}
					monitor.Update(before)
					if tc.name == "controller restart" {
						monitor.Close()
						return
					}
					available := make(chan struct{}, 1)
					stop := monitor.Subscribe(func(string) {
						select {
						case available <- struct{}{}:
						default:
						}
					})
					defer stop()
					monitor.Update(live)
					for monitor.Snapshot(id)[workspace.ServiceSSH].State != workspace.ServiceAvailable {
						select {
						case <-available:
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						}
					}
				})
				return nil
			}
			open := web.WorkspaceServiceOpenHandler(db, "https://management.test", func() time.Time { return now }, journal, &proxy.Registry{}, nil, monitor)
			call := func(key string) *httptest.ResponseRecorder { return submitSSHBrowserClick(ctx, &open, token, key) }
			if w := call("first-terminal-click"); w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
				t.Errorf("first click = %d %s, want %s", w.Code, w.Body, tc.code)
			}
			if tc.name != "controller restart" {
				if w := call("fresh-recovery-click"); w.Code != 204 {
					t.Errorf("new click after recovery = %d %s", w.Code, w.Body)
				}
			}
			assertSSHStartCount(t, db, 1)
		})
	}
}

// TestServiceOpenAuthorityLoss invalidates a waiting browser click without
// publishing another service observation. The accepted start still reconciles.
func TestServiceOpenAuthorityLoss(t *testing.T) {
	for _, reason := range []string{"session", "grant", "disconnect", "manual stop"} {
		t.Run(reason, func(t *testing.T) {
			db, _, journal := stoppedSSHWorkspace(t)
			now := time.Now().UTC()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			registry := &proxy.Registry{}
			monitor := workspace.NewServiceMonitor(nil)
			defer monitor.Close()
			actor := "user"
			if reason == "grant" {
				grantWorkspaceSSHFixture(t, db)
				actor = "ssh-admin"
				// Connection-only users may follow an already admitted start.
				executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='running',observed_state='starting';
					INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
					VALUES('existing-start',$1,'start',1,'user','started','pending',$2,1,'workspace.start')`, lifecycleWorkspaceID, now.Format(time.RFC3339Nano))
			}
			token := connectionGrantSession(t, db, now, actor, "browser")
			journal.WorkspaceChanged = func(refresh context.Context, id string) error {
				start, err := workspace.ReadServiceStartup(refresh, db, id, now)
				if err != nil {
					return err
				}
				start.AdmittedAt = time.Now()
				monitor.Update(start)
				switch reason {
				case "disconnect":
					cancel()
				case "session":
					executeLifecycleFixture(t, db, `UPDATE sessions SET revoked_at=$1 WHERE user_id=$2`, now.Format(time.RFC3339Nano), actor)
					return registry.CloseMatching(func(scope proxy.Scope) bool { return scope.UserID == actor })
				case "grant":
					executeLifecycleFixture(t, db, `UPDATE resource_grants SET revoked_at=$1 WHERE id='ssh-grant'`, now.Format(time.RFC3339Nano))
					return registry.CloseMatching(func(scope proxy.Scope) bool { return scope.GrantID == "ssh-grant" })
				case "manual stop":
					executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='stopped',automatic_start_blocked=1,last_manual_stop_version=version+1,version=version+1`)
					monitor.Remove(id)
				}
				return nil
			}
			open := web.WorkspaceServiceOpenHandler(db, "https://management.test", func() time.Time { return now }, journal, registry, nil, monitor)
			w := submitSSHBrowserClick(ctx, &open, token, "authority-loss-click")
			want := map[string]string{"manual stop": "workspace.manually_stopped", "grant": "ssh.connection_denied", "session": "ssh.connection_denied", "disconnect": "workspace.service_changed"}[reason]
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("authority loss returned %d %s, want %s", w.Code, w.Body, want)
			}
			assertSSHStartCount(t, db, 1)
		})
	}
}

// TestSSHStreamEndsOnPrimaryReplacement holds both ends of a helper stream
// open, then swaps only the primary container in the same workspace generation.
func TestSSHStreamEndsOnPrimaryReplacement(t *testing.T) {
	db, now := readySSHWorkspace(t)
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	monitor, refresh := sshMonitorFixture(t, db, nil, now, nil)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	awaitFixtureService(t, monitor, lifecycleWorkspaceID, workspace.ServiceSSH)
	peer := make(chan net.Conn, 1)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, func(context.Context, string, int64, string) (net.Conn, string, error) {
		controller, guest := net.Pipe()
		peer <- guest
		return controller, "fixture-key", nil
	}, func() time.Time { return now }, "https://management.test", nil, monitor)
	server := httptest.NewTLSServer(api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	expectSSHControl(t, ctx, socket, workspacessh.Ready)
	guest := <-peer
	defer guest.Close()
	executeLifecycleFixture(t, db, `UPDATE guest_dispatches SET container_id=$1`, strings.Repeat("a", 64))
	if err := refresh(ctx, lifecycleWorkspaceID); err != nil {
		t.Fatal(err)
	}
	guest.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, err := guest.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("obsolete primary stream still open: %v", err)
	}
}

func submitSSHBrowserClick(ctx context.Context, open http.Handler, token, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, "POST", "https://management.test/api/v1/workspaces/"+lifecycleWorkspaceID+"/service-opens", strings.NewReader(`{"service":"ssh"}`))
	r.SetPathValue("workspaceId", lifecycleWorkspaceID)
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	r.Header.Set("Origin", "https://management.test")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	r.Header.Set("If-Match", `"1"`)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	open.ServeHTTP(w, r)
	return w
}
