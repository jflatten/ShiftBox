package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestClaudeLaunchRejectsBrowserRequests ensures a management cookie or
// browser Origin cannot turn the native helper endpoint into a browser API.
func TestClaudeLaunchRejectsBrowserRequests(t *testing.T) {
	db, now := readySSHWorkspace(t)
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, nil, func() time.Time { return now }, "https://management.test", nil)
	for _, tc := range []struct {
		origin string
		status int
	}{
		{"https://management.test", http.StatusForbidden},
		{"", http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(http.MethodPost, "https://management.test/api/v1/ssh/workspaces/"+lifecycleWorkspaceID+"/claude-launch", nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != tc.status || !strings.HasPrefix(res.Header().Get("Content-Type"), "application/problem+json") {
			t.Errorf("prepare launch with Origin %q = %d %s, want credential denial %d", tc.origin, res.Code, res.Body.String(), tc.status)
		}
	}
}

// A paired helper can discover and follow its owner's active fresh provision
// before a VM exists. The other administrator has no connection grant.
func TestClaudeDiscoveryDuringProvision(t *testing.T) {
	db, now, journal := stoppedSSHWorkspace(t)
	owner := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "owner")
	admin := issueWorkspaceSSHFixtureCredential(t, db, now, "ssh-admin", "admin")
	executeLifecycleFixture(t, db, `UPDATE workspaces SET desired_state='running',observed_state='unknown',provider_instance_id=NULL;
		INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
		VALUES('fresh',$1,'provision',1,'user','launch','pending','2026-11-14T00:00:00Z',1,'workspace.launch')`, lifecycleWorkspaceID)
	handler := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, journal, nil, func() time.Time { return now }, "https://management.test", nil)
	checkStoppedSSHDiscovery(t, handler, owner, 1)
	checkStoppedSSHDiscovery(t, handler, admin, 0)
	assertSSHStartCount(t, db, 0)
}
