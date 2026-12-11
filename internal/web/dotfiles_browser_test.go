package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

const (
	browserOwnerRepo = "https://github.com/fixture/owner.git"
	browserOtherRepo = "https://bitbucket.org/fixture/other.git"
)

// The provider fixture grants each test owner access only to their assigned repository.
type browserDotfilesAccess struct{}

func (browserDotfilesAccess) AuthorizeProjectSource(_ context.Context, owner, repository string) (int64, error) {
	if owner == "owner" && repository == browserOwnerRepo || owner == "other" && repository == browserOtherRepo {
		return 1, nil
	}
	return 0, identity.ErrGitHubRepositoryDenied
}

func (browserDotfilesAccess) AuthorizationViewInTx(context.Context, *sql.Tx, string) (identity.GitHubAuthorizationView, error) {
	return identity.GitHubAuthorizationView{State: "connected", Version: 1}, nil
}

// TestDotfilesPreferenceBrowser exercises the built account page, session authority,
// preference routes and database with deterministic upstream repository access.
func TestDotfilesPreferenceBrowser(t *testing.T) {
	if os.Getenv("SHIFTBOX_DOTFILES_BROWSER") != "1" {
		t.Skip("build ui and set SHIFTBOX_DOTFILES_BROWSER=1 to run the signed-in browser scenario")
	}
	uiDir := filepath.Join("..", "..", "ui")
	assets, err := NewStaticHandler(os.DirFS(filepath.Join(uiDir, "out")))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	defer server.Close()
	origin := "https://" + server.Listener.Addr().String()
	db, now, owner, other := dotfilesFixture(t, origin)
	clock := func() time.Time { return now }
	mux.Handle("/api/v1/session", NewSessionHandler(db, origin, &proxy.Registry{}, clock))
	read, update := dotfilesPreferenceHandlers(db, origin, clock, func(bool) dotfilesRepositoryAccess {
		return browserDotfilesAccess{}
	})
	for _, h := range []AuthorizedHandler{read, update} {
		mux.Handle(h.Route.Method+" /api/v1"+h.Route.Path, &h)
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
		"dotfiles.spec.ts", "--grep=personal dotfiles persist", "--project=chromium", "--output="+filepath.Join(dir, "results"))
	cmd.Dir = uiDir
	cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_URL="+origin,
		"SHIFTBOX_DOTFILES_OWNER_STATE="+stateFile("owner", owner), "SHIFTBOX_DOTFILES_SECOND_STATE="+stateFile("other", other),
		"SHIFTBOX_DOTFILES_OWNER_REPO="+browserOwnerRepo, "SHIFTBOX_DOTFILES_SECOND_REPO="+browserOtherRepo,
		"SHIFTBOX_DOTFILES_DENIED_REPO=https://github.com/fixture/denied.git")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dotfiles preferences browser: %v\n%s", err, output)
	}
}
