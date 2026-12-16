package contract_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestSecuritySessionPermissions checks the same session before promotion,
// during administration and after demotion, without relying on cached role data.
func TestSecuritySessionPermissions(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "security.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}

	const origin = "https://management.test"
	token := strings.Repeat("A", 43)
	now := time.Now().UTC()
	seedWorkspaceLaunch(t, db, uuid.NewString(), token, now)
	handler := web.NewSessionHandler(db, origin, &proxy.Registry{}, func() time.Time { return now })
	for _, role := range []string{"member", "administrator", "member"} {
		if _, err := db.ExecContext(ctx, "UPDATE users SET role=$1 WHERE id='member'", role); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, origin+"/api/v1/session", nil)
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var view struct {
			Permissions []string `json:"permissions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("GET session as %s = status %d, decode %v, want valid 200", role, rec.Code, err)
		}
		for _, action := range []string{"security.read", "security.review", "security.configure"} {
			if got, want := slices.Contains(view.Permissions, action), role == "administrator"; got != want {
				t.Errorf("GET session as %s includes %q = %t, want %t", role, action, got, want)
			}
		}
	}
}
