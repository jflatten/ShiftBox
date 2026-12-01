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
