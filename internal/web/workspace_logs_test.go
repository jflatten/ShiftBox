package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

// Even an administrator with workspace metadata access cannot read another
// owner's project output. An owner can resume and receive new logs after an idle
// HTTP/2 connection has outlived the budget for an individual write.
func TestWorkspaceLogStreamOwnerAndResume(t *testing.T) {
	db := keepAliveDatabase(t)
	session, principal, ownerToken := sessionHandlerFixture(t)
	executeLifecycleFixture(t, db, `INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
		VALUES('another-user','admin@example.test','administrator','active','local','setup','now','now',1)`)
	admin, adminToken, err := auth.NewSession("admin-session", "another-user", "normal", session.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, login := range []auth.Session{principal.Session, admin} {
		executeLifecycleFixture(t, db, `INSERT INTO sessions
			(id,token_digest,user_id,mode,csrf_digest,authenticated_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			login.ID, login.TokenDigest, login.UserID, login.Mode, login.CSRFDigest,
			login.AuthenticatedAt.Format(time.RFC3339Nano), login.ExpiresAt.Format(time.RFC3339Nano))
	}
	var store workspacelog.Store
	store.Append(lifecycleWorkspaceID, "first", "building image")
	cursor := strconv.FormatInt(store.After(lifecycleWorkspaceID, 0)[0].ID, 10)
	handler := web.WorkspaceLogsHandler(db, session.Origin, session.Now, &proxy.Registry{}, &store)
	mux := http.NewServeMux()
	mux.Handle("GET /workspaces/{workspaceId}/logs", &handler)
	server := httptest.NewUnstartedServer(mux)
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()

	request := func(token string) *http.Response {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		t.Cleanup(cancel)
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/workspaces/"+lifecycleWorkspaceID+"/logs", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Last-Event-ID", cursor)
		response, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	// Each diagnostic consists solely of classified guidance. In particular a
	// private repository name cannot appear even when a clone or installer fails.
	for code, phrase := range map[string]string{
		"installed": "Dotfiles installed.", "cloned": "No installer was found", "skipped": "already exists",
		"access_failed": "repository access failed", "clone_failed": "clone failed", "install_failed": "installer failed",
		"timed_out": "timed out after five minutes", "interrupted": "was interrupted", "unsupported": "does not support automatic dotfiles",
	} {
		t.Run(code, func(t *testing.T) {
			executeLifecycleFixture(t, db, `UPDATE workspaces SET dotfiles_repository_url='https://github.com/owner/private-name-fixture',dotfiles_outcome=$1 WHERE id=$2`, code, lifecycleWorkspaceID)
			resp := request(ownerToken)
			defer resp.Body.Close()
			lines := bufio.NewScanner(resp.Body)
			for lines.Scan() {
				if lines.Text() != "event: workspace.dotfiles" {
					continue
				}
				if !lines.Scan() {
					t.Fatal("dotfiles event missing its payload")
				}
				line := lines.Text()
				wire, ok := strings.CutPrefix(line, "data: ")
				var data map[string]string
				if !ok || json.Unmarshal([]byte(wire), &data) != nil || len(data) != 1 || !strings.Contains(data["text"], phrase) || strings.Contains(line, "private-name-fixture") {
					t.Fatalf("classified %s payload = %q", code, line)
				}
				return
			}
			t.Fatalf("stream ended before %s result: %v", code, lines.Err())
		})
	}
	// The setup result survives a controller restart even when its console buffer
	// no longer contains that attempt. Only the owner can read the diagnosis.
	executeLifecycleFixture(t, db, `UPDATE workspaces SET dotfiles_outcome='timed_out' WHERE id=$1`, lifecycleWorkspaceID)
	denied := request(adminToken)
	denied.Body.Close()
	if denied.StatusCode != http.StatusNotFound {
		t.Fatalf("another owner received status %d", denied.StatusCode)
	}

	owner := request(ownerToken)
	defer owner.Body.Close()
	if owner.StatusCode != http.StatusOK || owner.ProtoMajor != 2 || owner.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("owner received %s status %d and content type %q", owner.Proto, owner.StatusCode, owner.Header.Get("Content-Type"))
	}
	// A live stream can have no guest output before its next heartbeat.
	time.Sleep(5500 * time.Millisecond)
	store.Append(lifecycleWorkspaceID, "second", "image ready")
	lines := bufio.NewScanner(owner.Body)
	receivedDotfiles := false
	for lines.Scan() {
		if line := lines.Text(); strings.HasPrefix(line, "data: ") {
			if strings.Contains(line, "Dotfiles installation timed out") {
				if receivedDotfiles {
					t.Fatal("workspace Logs replayed the same terminal outcome twice")
				}
				receivedDotfiles = true
				continue
			}
			if !receivedDotfiles || line != `data: {"text":"image ready"}` {
				t.Fatalf("resumed stream received %q", line)
			}
			return
		}
	}
	t.Fatalf("stream ended before receiving live output: %v", lines.Err())
}
