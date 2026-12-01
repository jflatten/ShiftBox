package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/secret"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestClaudeCodeBrowser opens the exported Integrations page with real local sessions
// and verifies save/reload and authorization against a disposable SQLite installation.
func TestClaudeCodeBrowser(t *testing.T) {
	if os.Getenv("SHIFTBOX_CLAUDE_BROWSER") != "1" {
		t.Skip("Build ui and set SHIFTBOX_CLAUDE_BROWSER=1 to run the local browser journey")
	}
	uiDir := filepath.Join("..", "..", "ui")
	assets, err := web.NewStaticHandler(os.DirFS(filepath.Join(uiDir, "out")))
	if err != nil {
		t.Fatal(err)
	}
	state, adminToken, memberToken, _, _ := newGitHubSetupFixture(t)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	defer server.Close()
	origin := "https://" + server.Listener.Addr().String()
	state.Installation.Settings.ManagementOrigin = origin
	state.Installation.Settings.IDEHostPattern = "{workspace}.ide.test"
	state.Installation.Settings.PreviewHostPattern = "{service}--{workspace}.preview.test"
	state.Secrets = secret.NewService(state.cipher)
	services, err := NewManagementServices(state, operation.NewJournal(state.DB, time.Now, uuid.NewString), &proxy.Registry{},
		web.WorkspaceLaunchPolicy{}, nil, identity.PasswordAdmin{}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/api/v1/session", services.Session)
	for _, handler := range services.Handlers {
		mux.Handle(handler.Route.Method+" /api/v1"+handler.Route.Path, &handler)
	}
	mux.Handle("/", assets)
	server.StartTLS()
	dir := t.TempDir()
	stateFile := func(name, token string) string {
		t.Helper()
		cookie := map[string]any{"name": "__Host-shiftbox_session", "value": token, "domain": "127.0.0.1",
			"path": "/", "expires": -1, "httpOnly": true, "secure": true, "sameSite": "Strict"}
		data, err := json.Marshal(map[string]any{"cookies": []any{cookie}, "origins": []any{}})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cmd := exec.CommandContext(t.Context(), "node", "node_modules/@playwright/test/cli.js", "test",
		"claude-code-settings.spec.ts", "--project=chromium", "--output="+filepath.Join(dir, "results"))
	cmd.Dir = uiDir
	cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_URL="+origin,
		"SHIFTBOX_CLAUDE_TEST_ADMIN_STATE="+stateFile("administrator", adminToken),
		"SHIFTBOX_CLAUDE_TEST_MEMBER_STATE="+stateFile("member", memberToken))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Claude settings browser: %v\n%s", err, output)
	}
}
