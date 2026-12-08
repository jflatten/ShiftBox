package web_test

import (
	"context"

	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testutil/claudessh"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

func postClaudeLaunch(ctx context.Context, handler http.Handler, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "https://management.test/api/v1/ssh/workspaces/"+lifecycleWorkspaceID+"/claude-launch", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

// TestClaudeLaunchDisabledStaleRow prevents an old Services button from waking an owner’s stopped workspace.
func TestClaudeLaunchDisabledStaleRow(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	handler := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, func(context.Context, string, int64, string) (net.Conn, string, error) {
		t.Error("opened a guest stream while Claude was disabled")
		return nil, "", proxy.ErrTunnelServiceUnavailable
	}, func() time.Time { return now }, "https://management.test", nil)
	w := postClaudeLaunch(t.Context(), handler, token)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "claude.disabled") || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("stale launch = %d %s %v, want no-store disabled denial", w.Code, w.Body, w.Header())
	}
	assertSSHStartCount(t, db, 0)
	checkStoppedSSHDiscovery(t, handler, token, 1)
}

const claudeFixtureFolder = "/work trees/Prøject"

func assertClaudeFolder(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var result map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK || len(result) != 1 || result["projectFolder"] != claudeFixtureFolder || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Claude handoff = %d %s %v, want just the authorized folder and no-store", w.Code, w.Body, w.Header())
	}
}

// TestClaudeLaunchPinnedTarget authorizes the exact SSH subsystem, audits administrator access and fences stale or incompatible responses.
func TestClaudeLaunchPinnedTarget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"granted administrator", 200, ""},
		{"unknown subsystem", 503, "claude.guest_incompatible"},
		{"wrong host key", 503, ""},
		{"generation replaced", 403, ""},
		{"disabled before handoff", 403, "claude.disabled"},
		{"stopped then restarted before handoff", 409, "workspace.manually_stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, now := readySSHWorkspace(t)
			executeLifecycleFixture(t, db, `UPDATE installations SET claude_code_enabled=1`)
			token := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
			grantWorkspaceSSHFixture(t, db)
			guest := claudessh.New(t, lifecycleWorkspaceID, claudeFixtureFolder)
			switch tc.name {
			case "unknown subsystem":
				guest.Subsystem = false
			case "wrong host key":
				guest.Pinned = claudessh.Signer(t).PublicKey()
			case "generation replaced", "disabled before handoff", "stopped then restarted before handoff":
				change := `UPDATE workspaces SET generation=generation+1`
				if tc.name == "disabled before handoff" {
					change = `UPDATE installations SET claude_code_enabled=0`
				} else if tc.name == "stopped then restarted before handoff" {
					// A later deliberate start clears the hold, but cannot revive an older handoff.
					change = `UPDATE workspaces SET last_manual_stop_version=version+1,version=version+2`
				}
				guest.BeforeReply = func() {
					if _, err := db.ExecContext(t.Context(), change); err != nil {
						t.Errorf("fixture transition: %v", err)
					}
				}
			}
			journal := operation.NewJournal(db, func() time.Time { return now }, uuid.NewString)
			monitor, _ := sshMonitorFixture(t, db, journal, now, func(ctx context.Context, b workspace.ServiceBinding, service string) workspace.ServiceProof {
				if service != workspace.ServiceClaude {
					return workspace.ServiceProof{Available: true}
				}
				return web.ProbeSSHRoute(ctx, guest.Open, b.WorkspaceID, b.Generation, b.PrimaryID, service, false)
			})
			setSSHFixtureGate(t, db, lifecycleWorkspaceID, now)
			executeLifecycleFixture(t, db, "UPDATE operations SET status='running',created_at=$1", now.Format(time.RFC3339Nano))
			handler := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, func() time.Time { return now }, "https://management.test", nil, monitor)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			w := postClaudeLaunch(ctx, handler, token)
			if tc.status == 200 {
				assertClaudeFolder(t, w)
				var count int
				err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_events WHERE actor_id='ssh-admin' AND action='workspace.connect_admin' AND resource_id=$1 AND metadata_json LIKE '%ssh-grant%'`, lifecycleWorkspaceID).Scan(&count)
				if err != nil || count != 1 {
					t.Errorf("administrator connection audit = %d, %v, want one exact grant", count, err)
				}
			} else if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), claudeFixtureFolder) {
				t.Errorf("%s: HTTP %d %s, want %d %s without target folder", tc.name, w.Code, w.Body, tc.status, tc.code)
			}
		})
	}
}

func startClaudeRequest(ctx context.Context, handler http.Handler, token string) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postClaudeLaunch(ctx, handler, token) }()
	return done
}

func awaitClaudeStart(t *testing.T, ctx context.Context, db *sql.DB, done <-chan *httptest.ResponseRecorder, want int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case w := <-done:
			t.Fatalf("launch finished before admitting start: %d %s", w.Code, w.Body)
		case <-ctx.Done():
			t.Fatalf("start was never admitted: %v", ctx.Err())
		case <-ticker.C:
			var count int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM operations WHERE originating_action='workspace.start'`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == want {
				return
			}
		}
	}
}

// TestClaudeLaunchStoppedAdmission forces access loss and interrupted waits after one ordinary power start is admitted.
func TestClaudeLaunchStoppedAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		status       int
	}{
		{"no grant", "", 403},
		{"grant revoked", `UPDATE resource_grants SET revoked_at='2026-11-13T23:59:59Z' WHERE id='ssh-grant'`, 403},
		{"session revoked", `UPDATE sessions SET revoked_at='2026-11-13T23:59:59Z' WHERE id='admin'`, 401},
		{"integration disabled", `UPDATE installations SET claude_code_enabled=0`, 403},
		{"cancelled", "", 0},
		{"timeout", "", 0},
		{"duplicate launches", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, now, journal := stoppedSSHWorkspace(t)
			executeLifecycleFixture(t, db, `UPDATE installations SET claude_code_enabled=1`)
			token := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
			if tc.name != "no grant" {
				grantWorkspaceSSHFixture(t, db)
			}
			guest := claudessh.New(t, lifecycleWorkspaceID, claudeFixtureFolder)
			monitor, refresh := sshMonitorFixture(t, db, journal, now, func(ctx context.Context, b workspace.ServiceBinding, service string) workspace.ServiceProof {
				if service != workspace.ServiceClaude {
					return workspace.ServiceProof{Available: true}
				}
				return web.ProbeSSHRoute(ctx, guest.Open, b.WorkspaceID, b.Generation, b.PrimaryID, service, false)
			})
			handler := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, func() time.Time { return now }, "https://management.test", nil, monitor)
			wait := 5 * time.Second
			if tc.name == "timeout" {
				wait = 300 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			defer cancel()
			first := startClaudeRequest(ctx, handler, token)
			if tc.name == "no grant" {
				w := <-first
				if w.Code != 403 || !strings.Contains(w.Body.String(), "ssh.connection_denied") {
					t.Errorf("launch without start authority = %d %s", w.Code, w.Body)
				}
				assertSSHStartCount(t, db, 0)
				return
			}
			awaitClaudeStart(t, ctx, db, first, 1)
			var second <-chan *httptest.ResponseRecorder
			switch tc.name {
			case "duplicate launches":
				second = startClaudeRequest(ctx, handler, token)
			case "cancelled":
				cancel()
			case "timeout":
			default:
				executeLifecycleFixture(t, db, tc.change)
			}
			if tc.name != "cancelled" && tc.name != "timeout" {
				publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
			}
			w := <-first
			if tc.status == 200 {
				assertClaudeFolder(t, w)
				assertClaudeFolder(t, <-second)
			} else if tc.status != 0 && w.Code != tc.status || strings.Contains(w.Body.String(), "projectFolder") {
				t.Errorf("%s launch = %d %s, want denial without a folder", tc.name, w.Code, w.Body)
			}
			assertSSHStartCount(t, db, 1)
		})
	}
}

// TestClaudeDisablePreservesExistingSSH verifies byte delivery on an open independent SSH relay after the organization disables launch.
func TestClaudeDisablePreservesExistingSSH(t *testing.T) {
	db, now := readySSHWorkspace(t)
	executeLifecycleFixture(t, db, `UPDATE installations SET claude_code_enabled=1`)
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	peers := make(chan net.Conn, 1)
	monitor, refresh := sshMonitorFixture(t, db, nil, now, nil)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	awaitFixtureService(t, monitor, lifecycleWorkspaceID, workspace.ServiceSSH)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, func(context.Context, string, int64, string) (net.Conn, string, error) {
		controller, guest := net.Pipe()
		peers <- guest
		return controller, "fixture-key", nil
	}, func() time.Time { return now }, "https://management.test", nil, monitor)
	server := httptest.NewTLSServer(api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	expectSSHControl(t, ctx, socket, workspacessh.Ready)
	guest := <-peers
	defer guest.Close()
	executeLifecycleFixture(t, db, `UPDATE installations SET claude_code_enabled=0`)
	if w := postClaudeLaunch(ctx, api, token); w.Code != 403 {
		t.Errorf("new launch while disabled = %d, want 403", w.Code)
	}
	data := []byte("existing SSH")
	if err := socket.Write(ctx, websocket.MessageBinary, data); err != nil {
		t.Fatal(err)
	}
	if err := guest.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(data))
	if _, err := io.ReadFull(guest, got); err != nil || string(got) != string(data) {
		t.Errorf("existing relay read %q %v, want %q", got, err, data)
	}
}

// TestClaudeLaunchRetryAfterDisconnect rejoins the user's existing start when the first preparation response could not reach their Mac.
func TestClaudeLaunchRetryAfterDisconnect(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	executeLifecycleFixture(t, db, `UPDATE installations SET claude_code_enabled=1`)
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	guest := claudessh.New(t, lifecycleWorkspaceID, claudeFixtureFolder)
	monitor, refresh := sshMonitorFixture(t, db, journal, now, func(ctx context.Context, b workspace.ServiceBinding, service string) workspace.ServiceProof {
		if service != workspace.ServiceClaude {
			return workspace.ServiceProof{Available: true}
		}
		return web.ProbeSSHRoute(ctx, guest.Open, b.WorkspaceID, b.Generation, b.PrimaryID, service, false)
	})
	handler := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, guest.Open, func() time.Time { return now }, "https://management.test", nil, monitor)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	lost, cancel := context.WithCancel(ctx)
	defer cancel()
	first := startClaudeRequest(lost, handler, token)
	awaitClaudeStart(t, ctx, db, first, 1)
	cancel()
	if w := <-first; strings.Contains(w.Body.String(), "projectFolder") {
		t.Fatalf("abandoned request returned folder: %s", w.Body)
	}
	retry := startClaudeRequest(ctx, handler, token)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	assertClaudeFolder(t, <-retry)
	assertSSHStartCount(t, db, 1)
}

// Desktop uses the same authorized SSH data path after prepare. Isolated
// browser failure leaves an established byte stream and new handoffs usable.
func TestBrowserFailurePreservesSSHAndClaude(t *testing.T) {
	db, now := readySSHWorkspace(t)
	executeLifecycleFixture(t, db, "UPDATE installations SET claude_code_enabled=1")
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	m, refresh := sshMonitorFixture(t, db, nil, now, nil)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	awaitFixtureService(t, m, lifecycleWorkspaceID, workspace.ServiceClaude)
	awaitFixtureService(t, m, lifecycleWorkspaceID, workspace.ServiceSSH)
	peers := make(chan net.Conn, 1)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, func(context.Context, string, int64, string) (net.Conn, string, error) {
		client, guest := net.Pipe()
		peers <- guest
		return client, "fixture-key", nil
	}, func() time.Time { return now }, "https://management.test", nil, m)
	server := httptest.NewTLSServer(api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	connect := func() (*websocket.Conn, net.Conn) {
		t.Helper()
		socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
		if err != nil {
			t.Fatal(err)
		}
		expectSSHControl(t, ctx, socket, workspacessh.Ready)
		return socket, <-peers
	}
	assertClaudeFolder(t, postClaudeLaunch(ctx, api, token))
	first, peer := connect()
	defer first.CloseNow()
	defer peer.Close()
	s, err := workspace.ReadServiceStartup(ctx, db, lifecycleWorkspaceID, now)
	if err != nil {
		t.Fatal(err)
	}
	s.TunnelID = 1
	s.BrowserFailure = "VS Code could not start."
	m.Update(s)
	assertClaudeFolder(t, postClaudeLaunch(ctx, api, token))
	second, next := connect()
	defer second.CloseNow()
	defer next.Close()
	for socket, guest := range map[*websocket.Conn]net.Conn{first: peer, second: next} {
		if err := guest.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := socket.Write(ctx, websocket.MessageBinary, []byte("edit")); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 4)
		if _, err := io.ReadFull(guest, data); err != nil || string(data) != "edit" {
			t.Fatalf("read project stream during browser failure = %q %v", data, err)
		}
	}
}
