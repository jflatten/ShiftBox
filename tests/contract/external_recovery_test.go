package contract_test

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/app"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/oauth2"
)

const identityOrigin = "https://management.test"

type recoveryContract struct {
	db       *sql.DB
	token    string
	handlers map[string]web.AuthorizedHandler
}

func newRecoveryContract(t *testing.T) recoveryContract {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "state.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("A", 43)
	seedWorkspaceLaunch(t, db, uuid.NewString(), token, now)
	const installation = "00000000-0000-4000-8000-000000000001"
	settings := config.InstallationSettings{BrowserCertificateID: "fixture", OrganizationName: "Example", DataProfile: "sqlite", ManagementOrigin: identityOrigin,
		IDEHostPattern: "{workspace}.ide.test", PreviewHostPattern: "{service}--{workspace}.preview.test", ExternalAuthIntervalSeconds: 14400}
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := config.RecordInstallationSettings(ctx, tx, config.Activation{InstallationID: installation, ActorID: "owner", ActivatedAt: now}, settings); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://fixture.test','org','live')", installation)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	registry := &proxy.Registry{}
	login := &app.SetupLogin{Provider: &identity.OIDC{}, Config: oauth2.Config{RedirectURL: identityOrigin + "/auth/callback", Endpoint: oauth2.Endpoint{AuthURL: identityOrigin + "/dex/auth"}}}
	_, _, err = app.NewActiveIdentityHandlers(db, installation, login, registry, func(ctx context.Context) (identity.ConnectorIdentity, error) {
		return app.CurrentExternalConnector(ctx, db)
	}, func() time.Time { return now }, uuid.NewString)
	if err != nil {
		t.Fatal(err)
	}
	services := app.ManagementServices{Handlers: map[string]web.AuthorizedHandler{}}
	state := &app.ControllerState{DB: db, Installation: app.ActiveInstallation{InstallationID: installation, Settings: settings}}
	services.RegisterExternalIdentity(ctx, state, login, registry, identity.ExternalConnectorAdmin{})
	return recoveryContract{db, token, services.Handlers}
}

func (f recoveryContract) mutate(t *testing.T, op, userID, body string, version int) int {
	t.Helper()
	h, ok := f.handlers[op]
	if !ok {
		t.Fatalf("registered identity handlers missing %s", op)
	}
	req := httptest.NewRequest(h.Route.Method, identityOrigin+"/api/v1"+strings.ReplaceAll(h.Route.Path, "{userId}", userID), strings.NewReader(body))
	if userID != "" {
		req.SetPathValue("userId", userID)
	}
	req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: f.token})
	req.Header.Set("Origin", identityOrigin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", auth.CSRFToken(f.token))
	req.Header.Set("If-Match", strconv.Quote(strconv.Itoa(version)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// TestExternalRecoveryPreconditions verifies both replacement and disablement remain
// inaccessible to members and reject stale configurations or unverified local actions.
func TestExternalRecoveryPreconditions(t *testing.T) {
	f := newRecoveryContract(t)
	const body = `{"revision":1,"changeId":"unverified"}`
	for _, op := range []string{"activateExternalIdentity", "disableExternalIdentity"} {
		if got := f.mutate(t, op, "", body, 1); got != 403 {
			t.Errorf("%s as member=%d, want 403", op, got)
		}
	}
	if _, err := f.db.Exec("UPDATE users SET role='administrator' WHERE id='member'"); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"activateExternalIdentity", "disableExternalIdentity"} {
		if got := f.mutate(t, op, "", body, 0); got != 412 {
			t.Errorf("%s at stale generation=%d, want 412", op, got)
		}
		if got := f.mutate(t, op, "", body, 1); got < 400 || got >= 500 {
			t.Errorf("%s without verification=%d, want client rejection", op, got)
		}
	}
	if got := f.mutate(t, "configureExternalIdentity", "", `{"enabled":false,"authorizationIntervalSeconds":60}`, 1); got != 409 {
		t.Errorf("legacy disable=%d, want 409", got)
	}
	var active string
	if err := f.db.QueryRow("SELECT dex_id FROM external_connector").Scan(&active); err != nil || active != "live" {
		t.Fatalf("active connector=%q, %v; want original provider", active, err)
	}
}

// TestConcurrentRecoveryAdministratorChanges ensures simultaneous demotions cannot
// eliminate the last usable local administrator when external sign-in is active.
func TestConcurrentRecoveryAdministratorChanges(t *testing.T) {
	f := newRecoveryContract(t)
	first, second := uuid.NewString(), uuid.NewString()
	if _, err := f.db.Exec("UPDATE users SET role='member'"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, second} {
		if _, err := f.db.Exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
			VALUES($1,$2,'administrator','active','local','setup','now','now',1)`, id, id+"@example.test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec("UPDATE sessions SET user_id=$1 WHERE id='launch-session'", first); err != nil {
		t.Fatal(err)
	}
	f.handlers["updateMembership"] = web.UpdateMembershipHandler(f.db, identityOrigin, time.Now, &proxy.Registry{}, nil)
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, userID := range []string{first, second} {
		// Exercise the same committed-session check for both requests.
		go func() { <-start; results <- f.mutate(t, "updateMembership", userID, `{"role":"member"}`, 1) }()
	}
	close(start)
	success := 0
	for range 2 {
		switch code := <-results; code {
		case http.StatusOK:
			success++
		case http.StatusConflict, http.StatusForbidden:
		default:
			t.Errorf("concurrent demotion status=%d, want success or authority denial", code)
		}
	}
	var remain int
	err := f.db.QueryRow("SELECT count(*) FROM users WHERE credential_mode='local' AND role='administrator' AND membership_state='active'").Scan(&remain)
	if err != nil || success != 1 || remain != 1 {
		t.Errorf("simultaneous demotions committed %d and left %d administrators, %v; want one each", success, remain, err)
	}
}
