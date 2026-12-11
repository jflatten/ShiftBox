package web_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

// TestWorkspaceSSHReadiness reads the shared proof without opening a stream
// or admitting power. Loss of the registration immediately removes eligibility.
func TestWorkspaceSSHReadiness(t *testing.T) {
	db, now := readySSHWorkspace(t)
	owner := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	admin := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
	monitor, refresh := sshMonitorFixture(t, db, nil, now, nil)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, func(context.Context, string, int64, string) (net.Conn, string, error) {
		t.Error("readiness opened a new stream")
		return nil, "", proxy.ErrTunnelServiceUnavailable
	}, func() time.Time { return now }, "https://management.test", nil, monitor)
	check := func(token string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/ssh/workspaces/"+lifecycleWorkspaceID+"/readiness", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("readiness = %d %s, want %d", w.Code, w.Body, want)
		}
	}
	check("invalid", 401)
	check(admin, 403)
	check(owner, 503)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	awaitFixtureService(t, monitor, lifecycleWorkspaceID, workspace.ServiceSSH)
	check(owner, 204)
	monitor.Remove(lifecycleWorkspaceID)
	check(owner, 503)
}

// TestWorkspaceSSHDiscoveryUsesConnectionAuthority checks that an administrator needs
// a grant for the exact workspace and that a stale alias cannot bypass denial.
func TestWorkspaceSSHDiscoveryUsesConnectionAuthority(t *testing.T) {
	db, now := readySSHWorkspace(t)
	setSSHFixtureGate(t, db, lifecycleWorkspaceID, now)
	owner := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	admin := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, nil, func() time.Time { return now }, "https://management.test", nil)

	request := func(path, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://management.test"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Sec-WebSocket-Protocol", workspacessh.Subprotocol)
		response := httptest.NewRecorder()
		api.ServeHTTP(response, req)
		return response
	}
	checkList := func(token string, want int) {
		t.Helper()
		res := request("/api/v1/ssh/workspaces", token)
		var page struct{ Items []struct{ ID, Name string } }
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil || res.Code != http.StatusOK || len(page.Items) != want {
			t.Fatalf("workspace discovery = HTTP %d with %d items (%v), want %d", res.Code, len(page.Items), err, want)
		}
		if want == 1 && (page.Items[0].ID != lifecycleWorkspaceID || page.Items[0].Name != "SSH proof") {
			t.Errorf("workspace discovery item = %+v, want named permitted workspace", page.Items[0])
		}
	}
	checkList(owner, 1)
	// A helper can advertise named Claude connections only while the installation permits it.
	for _, enabled := range []bool{false, true} {
		executeLifecycleFixture(t, db, "UPDATE installations SET claude_code_enabled=$1", enabled)
		res := request("/api/v1/ssh/workspaces", owner)
		var page struct{ ClaudeEnabled *bool }
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil || page.ClaudeEnabled == nil || *page.ClaudeEnabled != enabled {
			t.Fatalf("discovery with Claude enabled=%v returned %s, want matching flag", enabled, res.Body)
		}
	}
	executeLifecycleFixture(t, db, `INSERT INTO resource_grants(id,subject_user_id,resource_type,resource_id,action,granted_by,granted_at)
		VALUES('wrong','ssh-admin','workspace','another-workspace','workspace.connect_admin','ssh-admin','2026-11-13T23:00:00Z')`)
	checkList(admin, 0)
	if response := request(workspacessh.ConnectPath(lifecycleWorkspaceID), admin); response.Code != http.StatusForbidden {
		t.Errorf("workspace SSH without exact grant = HTTP %d, want 403", response.Code)
	}
	grantWorkspaceSSHFixture(t, db)
	checkList(admin, 1)
	expired := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, nil, func() time.Time { return now.Add(time.Hour) }, "https://management.test", nil)
	req := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/ssh/workspaces", nil)
	req.Header.Set("Authorization", "Bearer "+owner)
	response := httptest.NewRecorder()
	expired.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("workspace discovery after expiry = HTTP %d, want 401", response.Code)
	}
}

// TestWorkspaceSSHGrantRevocationClosesRelay verifies an admitted admin grant
// is audited and the registry's exact-grant closure disconnects both relay ends.
func TestWorkspaceSSHGrantRevocationClosesRelay(t *testing.T) {
	db, now := readySSHWorkspace(t)
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
	grantWorkspaceSSHFixture(t, db)
	registry := &proxy.Registry{}
	peer := make(chan net.Conn, 1)
	monitor, refresh := sshMonitorFixture(t, db, nil, now, nil)
	publishSSHFixture(t, db, lifecycleWorkspaceID, now, refresh)
	awaitFixtureService(t, monitor, lifecycleWorkspaceID, workspace.ServiceSSH)
	api := web.NewWorkspaceSSHAPI(db, registry, nil, func(_ context.Context, id string, generation int64, _ string) (net.Conn, string, error) {
		if id != lifecycleWorkspaceID || generation != 1 {
			t.Errorf("SSH tunnel opened for %q generation %d, want the authorized generation", id, generation)
		}
		controller, guest := net.Pipe()
		peer <- guest
		return controller, "fixture-key", nil
	}, func() time.Time { return now }, "https://management.test", nil, monitor)
	server := httptest.NewTLSServer(api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(ctx, server.URL+workspacessh.ConnectPath(lifecycleWorkspaceID), &websocket.DialOptions{
		HTTPClient: server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
		Subprotocols: []string{workspacessh.Subprotocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	var control workspacessh.Control
	if err := wsjson.Read(ctx, socket, &control); err != nil || control.Type != workspacessh.Ready ||
		control.WorkspaceID != lifecycleWorkspaceID || control.HostPublicKey != "fixture-key" {
		t.Fatalf("SSH readiness = %+v, %v, want exact workspace and tunnel key", control, err)
	}
	guest := <-peer
	defer guest.Close()
	if err := guest.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	clientBytes := []byte("client SSH bytes")
	if err := socket.Write(ctx, websocket.MessageBinary, clientBytes); err != nil {
		t.Fatal(err)
	}
	received := make([]byte, len(clientBytes))
	if _, err := io.ReadFull(guest, received); err != nil || string(received) != string(clientBytes) {
		t.Errorf("guest received %q, %v, want %q", received, err, clientBytes)
	}
	if _, err := io.WriteString(guest, "guest handshake"); err != nil {
		t.Fatal(err)
	}
	if kind, data, err := socket.Read(ctx); err != nil || kind != websocket.MessageBinary || string(data) != "guest handshake" {
		t.Errorf("SSH client received %q (%v), %v, want binary guest handshake", data, kind, err)
	}
	if err := guest.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	var auditCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events
		WHERE actor_id='ssh-admin' AND action='workspace.connect_admin' AND resource_id=$1 AND metadata_json LIKE '%ssh-grant%'`,
		lifecycleWorkspaceID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("connection audit = %d, %v, want one exact-grant admission", auditCount, err)
	}
	executeLifecycleFixture(t, db, `UPDATE resource_grants SET revoked_at='2026-11-13T23:59:59Z' WHERE id='ssh-grant'`)
	if err := registry.CloseMatching(func(scope proxy.Scope) bool {
		return scope.GrantID == "ssh-grant" && scope.WorkspaceID == lifecycleWorkspaceID
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := socket.Read(ctx); err == nil || ctx.Err() != nil {
		t.Errorf("SSH client read after revoke = %v, context %v, want immediate disconnect", err, ctx.Err())
	}
	if err := guest.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		if errors.Is(err, io.ErrClosedPipe) {
			return
		}
		t.Fatal(err)
	}
	if _, err := guest.Read(make([]byte, 1)); err == nil {
		t.Error("guest relay stayed open after grant revocation")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Error("guest relay did not close on grant revocation")
	}
}

// TestWorkspaceSSHConcurrentStarts verifies stopped discovery and two authorized
// attempts share the ordinary start operation and ready primary container.
func TestWorkspaceSSHConcurrentStarts(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	owner := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	admin := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
	peers := make(chan net.Conn, 2)
	probed := make(chan struct{}, 1)
	released := make(chan struct{})
	monitor, refresh := sshMonitorFixture(t, db, journal, now, func(ctx context.Context, _ workspace.ServiceBinding, service string) workspace.ServiceProof {
		if service != "ssh" {
			return workspace.ServiceProof{Available: true}
		}
		select {
		case probed <- struct{}{}:
		default:
		}
		select {
		case <-released:
			return workspace.ServiceProof{Available: true}
		case <-ctx.Done():
			return workspace.ServiceProof{}
		}
	})
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, func(_ context.Context, id string, generation int64, _ string) (net.Conn, string, error) {
		if id != lifecycleWorkspaceID || generation != 1 {
			t.Errorf("SSH opened workspace %q generation %d, want the admitted generation", id, generation)
		}
		relay, peer := net.Pipe()
		peers <- peer
		return relay, "fixture-key", nil
	}, func() time.Time { return now }, "https://management.test", nil, monitor)

	checkStoppedSSHDiscovery(t, api, owner, 1)
	checkStoppedSSHDiscovery(t, api, admin, 0)
	server := httptest.NewTLSServer(api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if socket, res, err := dialWorkspaceSSHFixture(ctx, server, admin); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		if socket != nil {
			_ = socket.CloseNow()
		}
		t.Fatalf("ungranted administrator dial = %v, %v, want HTTP 403", res, err)
	}
	assertSSHStartCount(t, db, 0)

	type result struct {
		socket *websocket.Conn
		err    error
	}
	dials := make(chan result, 2)
	for range 2 {
		go func() {
			socket, _, err := dialWorkspaceSSHFixture(ctx, server, owner)
			dials <- result{socket, err}
		}()
	}
	var sockets []*websocket.Conn
	for range 2 {
		dial := <-dials
		if dial.err != nil {
			t.Fatal(dial.err)
		}
		defer dial.socket.CloseNow()
		expectSSHControl(t, ctx, dial.socket, workspacessh.Progress)
		sockets = append(sockets, dial.socket)
	}
	assertSSHStartCount(t, db, 1)
	checkStoppedSSHDiscovery(t, api, owner, 1)
	executeLifecycleFixture(t, db, `UPDATE workspaces SET observed_state='running';
		UPDATE operation_steps SET status='succeeded' WHERE step_key='verify_ide';
		UPDATE operations SET status='running'`)
	setSSHFixtureGate(t, db, lifecycleWorkspaceID, now)
	if err := refresh(ctx, lifecycleWorkspaceID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-probed:
		close(released)
	case <-ctx.Done():
		t.Fatal("SSH waiter did not check for the guest after workspace readiness")
	}
	for _, socket := range sockets {
		control := expectSSHControl(t, ctx, socket, workspacessh.Ready)
		if control.WorkspaceID != lifecycleWorkspaceID || control.HostPublicKey != "fixture-key" {
			t.Errorf("SSH readiness = %+v, want the exact admitted workspace and key", control)
		}
	}
	for range 2 {
		select {
		case peer := <-peers:
			_ = peer.Close()
		case <-ctx.Done():
			t.Fatal("authorized wait did not open its own guest stream")
		}
	}
}

// TestWorkspaceSSHStartFailureAndAuthorityChange verifies waits never expose
// SSH before readiness or after revocation, and failed starts guide normal retry.
func TestWorkspaceSSHStartFailureAndAuthorityChange(t *testing.T) {
	for _, tc := range []struct {
		name, change, message string
	}{
		{"failed start", `UPDATE operations SET status='failed'; UPDATE operation_steps SET status='failed' WHERE step_key='configure'`, "retry"},
		{"cancelled start", `UPDATE operations SET status='cancelled'`, "not permitted"},
		{"changed grant", `UPDATE workspaces SET observed_state='running'; UPDATE operation_steps SET status='succeeded' WHERE step_key='verify_ide';
			UPDATE resource_grants SET revoked_at='2026-11-13T23:59:59Z' WHERE id='ssh-grant'`, "not permitted"},
		{"failed start and revoked grant", `UPDATE operations SET status='failed';
			UPDATE resource_grants SET revoked_at='2026-11-13T23:59:59Z' WHERE id='ssh-grant'`, "not permitted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, now, journal := stoppedSSHWorkspace(t)
			token := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
			grantWorkspaceSSHFixture(t, db)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			clock := func() time.Time { return now }
			monitor, refresh := sshMonitorFixture(t, db, journal, now, nil)
			api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, func(_ context.Context, _ string, _ int64, _ string) (net.Conn, string, error) {
				t.Error("SSH tried to open a guest stream after the start failed or authority changed")
				return nil, "", proxy.ErrTunnelServiceUnavailable
			}, clock, "https://management.test", nil, monitor)
			server := httptest.NewTLSServer(api)
			defer server.Close()
			socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
			if err != nil {
				t.Fatal(err)
			}
			defer socket.CloseNow()
			expectSSHControl(t, ctx, socket, workspacessh.Progress)
			executeLifecycleFixture(t, db, tc.change)
			if tc.name == "changed grant" {
				setSSHFixtureGate(t, db, lifecycleWorkspaceID, now)
			}
			if err := refresh(ctx, lifecycleWorkspaceID); err != nil {
				t.Fatal(err)
			}
			control := expectSSHControl(t, ctx, socket, workspacessh.Error)
			if !strings.Contains(control.Message, tc.message) {
				t.Errorf("SSH control = %+v, want guidance containing %q", control, tc.message)
			}
			checkStoppedSSHDiscovery(t, api, token, 0)
			assertSSHStartCount(t, db, 1)
			var audits int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action='workspace.connect_admin'`).Scan(&audits); err != nil || audits != 0 {
				t.Errorf("audit count = %d, %v, want no SSH forwarding audit", audits, err)
			}
		})
	}
}

// TestWorkspaceSSHDisconnectedWaitKeepsStart verifies the socket reader notices
// a client that leaves before readiness without cancelling the journaled start.
func TestWorkspaceSSHDisconnectedWaitKeepsStart(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	finished := make(chan struct{})
	monitor, _ := sshMonitorFixture(t, db, journal, now, nil)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, func(_ context.Context, _ string, _ int64, _ string) (net.Conn, string, error) {
		t.Error("SSH tried to open a guest stream before the workspace was ready")
		return nil, "", proxy.ErrTunnelServiceUnavailable
	}, func() time.Time { return now }, "https://management.test", nil, monitor)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		api.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	expectSSHControl(t, ctx, socket, workspacessh.Progress)
	if err := socket.CloseNow(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("SSH waiter did not release its handler after the peer disconnected")
	}
	var status string
	if err := db.QueryRowContext(ctx, `SELECT status FROM operations WHERE originating_action='workspace.start'`).Scan(&status); err != nil || status != "pending" {
		t.Errorf("ordinary start after disconnect = %q, %v, want pending", status, err)
	}
}

// TestManualStopDuringSSHUpgrade ensures a stop between the first admission
// and registry reauthorization reaches even an installed helper that only
// displays WebSocket control messages.
func TestManualStopDuringSSHUpgrade(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	db.SetMaxOpenConns(2)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	clock := func() time.Time { return now }
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, nil, clock, "https://management.test", nil)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.ServeHTTP(beforeSSHHijack{w, func() {
			_, err := db.ExecContext(ctx, `UPDATE workspaces SET automatic_start_blocked=1,last_manual_stop_version=version+1,version=version+1`)
			if err != nil {
				t.Error(err)
			}
		}}, r)
	}))
	defer server.Close()
	socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	msg := expectSSHControl(t, ctx, socket, workspacessh.Error).Message
	if !strings.Contains(msg, "ShiftBox") {
		t.Errorf("SSH(upgrade racing stop) = %q, want ShiftBox restart guidance", msg)
	}
	assertSSHStartCount(t, db, 0)
}

// TestManualStopFencesSSH verifies that an accepted stop defeats an in-flight
// start and subsequent saved-alias retries across controller reconstruction.
// A fresh ShiftBox Claude launch can admit a start after either stop reason.
func TestManualStopFencesSSH(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	token := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	executeLifecycleFixture(t, db, "UPDATE installations SET claude_code_enabled=1")
	clock := func() time.Time { return now }
	var refresh func(context.Context, string) error
	serve := func() (*httptest.Server, http.Handler) {
		currentJournal := operation.NewJournal(db, clock, uuid.NewString)
		monitor, changed := sshMonitorFixture(t, db, currentJournal, now, nil)
		refresh = changed
		api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, currentJournal,
			func(context.Context, string, int64, string) (net.Conn, string, error) {
				return nil, "", proxy.ErrTunnelServiceUnavailable
			}, clock, "https://management.test", nil, monitor)
		server := httptest.NewTLSServer(api)
		t.Cleanup(server.Close)
		return server, api
	}
	dial := func(server *httptest.Server) *websocket.Conn {
		t.Helper()
		socket, _, err := dialWorkspaceSSHFixture(ctx, server, token)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = socket.CloseNow() })
		return socket
	}
	server, _ := serve()
	waiter := dial(server)
	expectSSHControl(t, ctx, waiter, workspacessh.Progress)
	var stop operation.Operation
	err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		var version int64
		if err := tx.QueryRowContext(ctx, "SELECT version FROM workspaces WHERE id=$1", lifecycleWorkspaceID).Scan(&version); err != nil {
			return err
		}
		var err error
		stop, err = workspace.AdmitPower(ctx, tx, journal, workspace.PowerIntent{
			WorkspaceID: lifecycleWorkspaceID, ActorID: "user", RequestKey: uuid.NewString(), Action: "stop", Version: version,
		}, now)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	guidance := func(conn *websocket.Conn) {
		t.Helper()
		message := expectSSHControl(t, ctx, conn, workspacessh.Error).Message
		if !strings.Contains(message, "ShiftBox") {
			t.Errorf("SSH(manually stopped) = %q, want ShiftBox restart guidance", message)
		}
	}
	if err := refresh(ctx, lifecycleWorkspaceID); err != nil {
		t.Fatal(err)
	}
	guidance(waiter)
	// A new native reconnect during provider shutdown gets the same guidance.
	guidance(dial(server))
	// Simulate provider-confirmed stop, then reconstruct the controller.
	executeLifecycleFixture(t, db, `UPDATE operations SET status='succeeded' WHERE id=$1;
		UPDATE workspaces SET observed_state='stopped';
		UPDATE reservations SET cpu_memory_state='released',cpu_memory_released_at='now'`, stop.ID)
	server, api := serve()
	checkStoppedSSHDiscovery(t, api, token, 1)
	for range 2 {
		guidance(dial(server))
	}
	assertSSHStartCount(t, db, 1)
	launchCtx, cancelLaunch := context.WithCancel(ctx)
	defer cancelLaunch()
	reply := startClaudeRequest(launchCtx, api, token)
	awaitClaudeStart(t, ctx, db, reply, 2)
	cancelLaunch()
	<-reply
	// Complete the deliberate start, let the real inactivity scheduler accept
	// a stop, and then simulate its provider confirmation.
	executeLifecycleFixture(t, db, `UPDATE operations SET status='succeeded' WHERE status='pending';
		UPDATE workspaces SET observed_state='running',keep_alive_minutes=5`)
	idleTime := now.Add(time.Hour)
	idleJournal := operation.NewJournal(db, func() time.Time { return idleTime }, uuid.NewString)
	idle, err := workspace.NewStore(db).CommitInactivityStop(ctx, idleJournal, lifecycleWorkspaceID, idleTime)
	if err != nil {
		t.Fatal(err)
	}
	executeLifecycleFixture(t, db, `UPDATE operations SET status='succeeded' WHERE id=$1;
		UPDATE workspaces SET observed_state='stopped';
		UPDATE reservations SET cpu_memory_state='released',cpu_memory_released_at='now'`, idle.ID)
	server, api = serve()
	for range 2 {
		guidance(dial(server))
	}
	assertSSHStartCount(t, db, 2)
	// An idle stop recorded by an older controller has no persisted block.
	executeLifecycleFixture(t, db, "UPDATE workspaces SET automatic_start_blocked=0")
	guidance(dial(server))
	assertSSHStartCount(t, db, 2)
	// Opening Claude deliberately through ShiftBox admits exactly one new start.
	reopenCtx, cancelReopen := context.WithCancel(ctx)
	defer cancelReopen()
	reopen := startClaudeRequest(reopenCtx, api, token)
	awaitClaudeStart(t, ctx, db, reopen, 3)
	cancelReopen()
	<-reopen
}

func stoppedSSHWorkspace(t *testing.T) (*sql.DB, time.Time, *operation.Journal) {
	t.Helper()
	db, now := readySSHWorkspace(t)
	executeLifecycleFixture(t, db, `DELETE FROM operation_steps; DELETE FROM operations;
		UPDATE workspaces SET desired_state='stopped',observed_state='stopped',provider_instance_id='retained-proof';
		INSERT INTO capacity_budgets(installation_id,cpu_limit,memory_mib_limit,disk_mib_limit,updated_by,updated_at,version)
		SELECT id,2,1024,40,'user','now',1 FROM installations;
		INSERT INTO reservations(workspace_id,cpu_count,memory_mib,disk_mib,cpu_memory_state,disk_state,reserved_at,cpu_memory_released_at)
		SELECT id,cpu_count,memory_mib,disk_mib,'released','reserved','now','now' FROM workspaces`)
	return db, now, operation.NewJournal(db, func() time.Time { return now }, uuid.NewString)
}

func checkStoppedSSHDiscovery(t *testing.T, api http.Handler, token string, want int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/ssh/workspaces", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	var page struct{ Items []struct{ ID string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK || len(page.Items) != want {
		t.Fatalf("stopped SSH discovery = HTTP %d, %d items, %v, want %d items", rec.Code, len(page.Items), err, want)
	}
}

func dialWorkspaceSSHFixture(ctx context.Context, server *httptest.Server, token string) (*websocket.Conn, *http.Response, error) {
	return websocket.Dial(ctx, server.URL+workspacessh.ConnectPath(lifecycleWorkspaceID), &websocket.DialOptions{
		HTTPClient: server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
		Subprotocols: []string{workspacessh.Subprotocol},
	})
}

func expectSSHControl(t *testing.T, ctx context.Context, socket *websocket.Conn, kind string) workspacessh.Control {
	t.Helper()
	for {
		var control workspacessh.Control
		if err := wsjson.Read(ctx, socket, &control); err != nil {
			t.Fatalf("SSH control waiting for %q = %v", kind, err)
		}
		if control.Type == kind {
			return control
		}
		if control.Type != workspacessh.Progress {
			t.Fatalf("SSH control = %+v, want %s", control, kind)
		}
	}
}

func assertSSHStartCount(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM operations WHERE originating_action='workspace.start'`).Scan(&count); err != nil || count != want {
		t.Fatalf("workspace start count = %d, %v, want %d", count, err, want)
	}
}

func readySSHWorkspace(t *testing.T) (*sql.DB, time.Time) {
	t.Helper()
	db := keepAliveDatabase(t)
	executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='running',observed_state='running',name='SSH proof';
		INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
		VALUES('ssh-start',$1,'start',1,'user','ssh-start','succeeded','2026-11-13T23:00:00Z',1,'workspace.start');
		INSERT INTO operation_steps(operation_id,step_index,step_key,label,status)
		VALUES('ssh-start',0,'verify_ide','Verify IDE','succeeded');
		INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
		VALUES('ssh-admin','ssh-admin@example.test','administrator','active','local','setup','now','now',1)`, lifecycleWorkspaceID)
	return db, time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
}

func issueWorkspaceSSHFixtureCredential(t *testing.T, db *sql.DB, now time.Time, user, id string) string {
	t.Helper()
	ctx := t.Context()
	store := auth.NewStore(db)
	session, _, err := auth.NewSession(id, user, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var token string
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := store.SaveSession(ctx, tx, session); err != nil {
			return err
		}
		var err error
		token, _, err = store.IssueHelperCredential(ctx, tx, session.ID, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return token
}

func grantWorkspaceSSHFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	executeLifecycleFixture(t, db, `INSERT INTO resource_grants(id,subject_user_id,resource_type,resource_id,action,granted_by,granted_at)
		VALUES('ssh-grant','ssh-admin','workspace',$1,'workspace.connect_admin','ssh-admin','2026-11-13T23:00:00Z')`, lifecycleWorkspaceID)
}

// An explicit service request can join first provisioning before EC2 has an instance ID.
func TestServiceWaiterJoinsFreshWorkspaceLaunch(t *testing.T) {
	db, now, _ := stoppedSSHWorkspace(t)
	executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='running',observed_state='unknown',provider_instance_id=NULL;
		INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
		VALUES('first-launch',$1,'provision',1,'user','first-launch','pending','now',1,'workspace.launch')`, lifecycleWorkspaceID)
	err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		start, err := workspace.ReadSSHStart(t.Context(), tx, lifecycleWorkspaceID, 1, "", now)
		if err == nil && (start.OperationID != "first-launch" || start.CanStart) {
			t.Errorf("ReadSSHStart on a fresh launch = %+v, want existing operation first-launch", start)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A click from either tab can join the same stopped-row start. Cancelling
// the callers leaves that operation admitted; a stale attempt cannot join it.
func TestServiceOpenAdmissionFences(t *testing.T) {
	db, _, _ := stoppedSSHWorkspace(t)
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	journal := operation.NewJournal(db, clock, uuid.NewString)
	registry := &proxy.Registry{}
	monitor := workspace.NewServiceMonitor(func(ctx context.Context, _ workspace.ServiceBinding, _ string) workspace.ServiceProof {
		<-ctx.Done()
		return workspace.ServiceProof{}
	})
	t.Cleanup(monitor.Close)
	admitted := make(chan struct{}, 2)
	journal.WorkspaceChanged = func(ctx context.Context, id string) error {
		s, err := workspace.ReadServiceStartup(ctx, db, id, now)
		if err != nil {
			return err
		}
		monitor.Update(s)
		select {
		case admitted <- struct{}{}:
		default:
		}
		return nil
	}
	open := web.WorkspaceServiceOpenHandler(db, "https://management.test", clock, journal, registry, nil, monitor)
	owner := connectionGrantSession(t, db, now, "user", "browser")
	admin := connectionGrantSession(t, db, now, "ssh-admin", "admin")
	call := func(ctx context.Context, token, key, body, version string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "https://management.test/api/v1/workspaces/"+lifecycleWorkspaceID+"/service-opens", strings.NewReader(body))
		r.SetPathValue("workspaceId", lifecycleWorkspaceID)
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Origin", "https://management.test")
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", version)
		r.Header.Set("Idempotency-Key", "admission-fixture-"+key)
		w := httptest.NewRecorder()
		open.ServeHTTP(w, r)
		return w
	}
	const body = `{"service":"ssh"}`
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if w := call(ctx, admin, "admin-click", body, `"1"`); w.Code != 403 {
		t.Fatalf("ungranted admin start = %d %s, want 403", w.Code, w.Body)
	}
	if _, err := db.ExecContext(ctx, "UPDATE capacity_budgets SET cpu_limit=1"); err != nil {
		t.Fatal(err)
	}
	if w := call(ctx, owner, "capacity-click", body, `"1"`); w.Code != 409 || !strings.Contains(w.Body.String(), "capacity") {
		t.Fatalf("capacity refusal = %d %s, want capacity conflict", w.Code, w.Body)
	}
	if _, err := db.ExecContext(ctx, "UPDATE capacity_budgets SET cpu_limit=2"); err != nil {
		t.Fatal(err)
	}
	clicks, abandon := context.WithCancel(ctx)
	defer abandon()
	done := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"first-click", "second-click"} {
		go func() { done <- call(clicks, owner, key, body, `"1"`) }()
	}
	for range 2 {
		select {
		case <-admitted:
		case w := <-done:
			t.Fatalf("click returned before cancellation: %d %s", w.Code, w.Body)
		case <-ctx.Done():
			t.Fatal("both clicks did not join")
		}
	}
	assertSSHStartCount(t, db, 1)
	if w := call(ctx, owner, "stale-click", `{"service":"ssh","operationId":"00000000-0000-4000-8000-000000000099"}`, `"2"`); w.Code != 409 {
		t.Fatalf("mismatched startup = %d %s, want conflict", w.Code, w.Body)
	}
	abandon()
	for range 2 {
		select {
		case w := <-done:
			if w.Code == 204 {
				t.Error("cancelled click returned SSH handoff")
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	assertSSHStartCount(t, db, 1)
	// A stop followed by another authorized start can reuse the container and
	// generation. A stale stopped-row version must still be rejected.
	executeLifecycleFixture(t, db, "UPDATE workspaces SET last_manual_stop_version=3,version=4")
	if w := call(ctx, owner, "old-stopped-row", body, `"1"`); w.Code != 409 && w.Code != 412 {
		t.Errorf("open from before manual stop = %d %s, want obsolete attempt", w.Code, w.Body)
	}
}

// Fixtures publish the provider state, authenticated guest and gate separately
// from route success, just as the live runtime refreshes its shared monitor.
func sshMonitorFixture(t *testing.T, db *sql.DB, journal *operation.Journal, now time.Time, check func(context.Context, workspace.ServiceBinding, string) workspace.ServiceProof) (*workspace.ServiceMonitor, func(context.Context, string) error) {
	t.Helper()
	if check == nil {
		check = func(context.Context, workspace.ServiceBinding, string) workspace.ServiceProof {
			return workspace.ServiceProof{Available: true, ProjectFolder: claudeFixtureFolder}
		}
	}
	m := workspace.NewServiceMonitor(check)
	t.Cleanup(m.Close)
	refresh := func(ctx context.Context, id string) error {
		s, err := workspace.ReadServiceStartup(ctx, db, id, now)
		if err != nil {
			return err
		}
		if s.WorkspaceID == "" {
			m.Remove(id)
			return nil
		}
		s.TunnelID = 1
		s.AdmittedAt = time.Now().Add(s.AdmittedAt.Sub(now))
		m.Update(s)
		return nil
	}
	if journal != nil {
		journal.WorkspaceChanged = refresh
	}
	return m, refresh
}
func setSSHFixtureGate(t *testing.T, db *sql.DB, id string, now time.Time) {
	t.Helper()
	executeLifecycleFixture(t, db, `UPDATE workspaces SET provider_instance_id='fixture',observed_state='running' WHERE id=$1;
	INSERT INTO guest_registrations(workspace_id,generation,state,certificate_not_after)
	SELECT id,generation,'active',$2 FROM workspaces WHERE id=$1 ON CONFLICT DO NOTHING;
	INSERT INTO guest_dispatches(operation_id,dispatch_version,status,container_id)
	SELECT id,1,'running',$3 FROM operations WHERE workspace_id=$1 AND type IN ('start','provision') ORDER BY created_at DESC,id DESC LIMIT 1 ON CONFLICT DO NOTHING`, id, now.Add(time.Hour).Format(time.RFC3339Nano), strings.Repeat("e", 64))
}
func publishSSHFixture(t *testing.T, db *sql.DB, id string, now time.Time, refresh func(context.Context, string) error) {
	t.Helper()
	setSSHFixtureGate(t, db, id, now)
	if err := refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}

// A pre-existing running workspace starts unknown until its first route proof arrives.
func awaitFixtureService(t *testing.T, monitor *workspace.ServiceMonitor, id, service string) {
	t.Helper()
	changes := make(chan struct{}, 1)
	unsubscribe := monitor.Subscribe(func(string) {
		select {
		case changes <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()
	deadline := time.After(3 * time.Second)
	for monitor.Snapshot(id)[service].State != workspace.ServiceAvailable {
		select {
		case <-changes:
		case <-deadline:
			t.Fatalf("%s never became available for %s", service, id)
		}
	}
}

// beforeSSHHijack injects a committed stop after initial authorization and just
// before the upgraded stream registers its authority for the first time.
type beforeSSHHijack struct {
	http.ResponseWriter
	before func()
}

func (w beforeSSHHijack) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.before()
	return http.NewResponseController(w.ResponseWriter).Hijack()
}
