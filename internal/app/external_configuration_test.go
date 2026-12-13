package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

type dexConnectorFixture struct {
	stageErr error
	staged   string
	deleted  []string
}

func (f *dexConnectorFixture) Create(_ context.Context, id, _ string, _ identity.ExternalConnectorConfig) error {
	if f.stageErr != nil {
		return f.stageErr
	}
	f.staged = id
	return nil
}

func (f *dexConnectorFixture) Delete(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

// TestExternalConfiguration prevents old clients from skipping the real
// provider test and the administrator verification step.
func TestExternalConfiguration(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	const origin = "https://management.test"
	db, installation, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "state.db"), database.BootstrapSeed{
		ID: uuid.NewString(), Organization: "ShiftBox", Origin: origin, IDEPattern: "{workspace}.ide.test",
		PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := auth.NewStore(db)
	admin := uuid.NewString()
	external := uuid.NewString()
	session, token, err := auth.NewSession(uuid.NewString(), admin, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	outside, _, err := auth.NewSession(uuid.NewString(), external, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := store.CreateUser(ctx, tx, auth.User{ID: admin, PrimaryEmail: "admin@example.test", Role: "administrator",
			MembershipState: "active", CredentialMode: "local"}, "fixture", now); err != nil {
			return err
		}
		if _, err := store.CreateUser(ctx, tx, auth.User{ID: external, PrimaryEmail: "outside@example.test", Role: "member",
			MembershipState: "active", CredentialMode: "external"}, "fixture", now); err != nil {
			return err
		}
		if err := store.SaveSession(ctx, tx, session); err != nil {
			return err
		}
		outside.AuthMethod, outside.BindingID, outside.ExternalAuthorizedAt = "external", uuid.NewString(), &now
		if err := store.SaveSession(ctx, tx, outside); err != nil {
			return err
		}
		_, err := config.RecordInstallationSettings(ctx, tx, config.Activation{InstallationID: installation, ActorID: admin, ActivatedAt: now}, config.InstallationSettings{
			BrowserCertificateID: "browser", OrganizationName: "ShiftBox", DataProfile: "sqlite", ManagementOrigin: origin,
			IDEHostPattern: "{workspace}.ide.test", PreviewHostPattern: "{service}--{workspace}.preview.test", ExternalAuthIntervalSeconds: 14400,
		})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE installations SET state='active' WHERE id=$1", installation)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	registry := &proxy.Registry{}
	closed := false
	if _, err := registry.Register(proxy.Scope{UserID: external, SessionID: outside.ID}, func() error { return nil }, func() error {
		closed = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	dex := &dexConnectorFixture{stageErr: errors.New("private-fixture-secret")}
	service := externalConfiguration{db: db, origin: origin, registry: registry, dex: dex,
		discover: func(context.Context, identity.ExternalConnectorConfig) error { return nil }, now: func() time.Time { return now }}
	handler := service.handler()
	send := func(version, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, origin+"/api/v1/admin/identity/external", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", version)
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want || strings.Contains(w.Body.String(), "private-fixture-secret") {
			t.Fatalf("configuration response = %d, want %d and no credential display", w.Code, want)
		}
	}
	const enable = `{"enabled":true,"issuer":"https://upstream.test","connectorId":"company","clientId":"fixture","clientSecret":"private-fixture-secret","authorizationIntervalSeconds":3600}`
	send(`"1"`, enable, 409)
	send(`"1"`, `{"enabled":false,"authorizationIntervalSeconds":14400}`, 409)
	if _, err := CurrentExternalConnector(ctx, db); !errors.Is(err, sql.ErrNoRows) || closed || dex.staged != "" {
		t.Fatal("legacy PUT changed the active connector or session")
	}

	// Only an exact passed revision plus proof from this browser can go live.
	service.installation = installation
	service.cipher, err = cryptostore.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	service.login = &SetupLogin{}
	m := newLocalMFA(db, installation, service.login, service.now, uuid.NewString)
	service.login.localMFA = m
	routes := service.handlers()
	request := func(op, version, body string, want int) {
		t.Helper()
		h := routes[op]
		r := httptest.NewRequest(h.Route.Method, origin+"/api/v1"+h.Route.Path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("If-Match", version)
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s returned %d want %d: %s", op, w.Code, want, w.Body.String())
		}
	}
	request("saveExternalDraft", `"0"`, `{"kind":"oidc","issuer":"https://issuer.test","label":"Example","clientId":"example","clientSecret":"secret","authorizationIntervalSeconds":3600}`, 204)
	const activate = `{"revision":1,"changeId":"proof"}`
	request("activateExternalIdentity", `"1"`, activate, 409)
	if _, err := db.Exec("UPDATE external_draft SET test_status='passed',dex_id='shiftbox-external-tested',test_id='verified'"); err != nil {
		t.Fatal(err)
	}
	request("activateExternalIdentity", `"1"`, activate, 409)
	var version int64
	if err := db.QueryRow("SELECT local_mfa_version FROM installations").Scan(&version); err != nil {
		t.Fatal(err)
	}
	m.remember(localMFAAttempt{state: "proof", actor: admin, session: session.ID, tokenDigest: session.TokenDigest, target: "external-action", version: version, started: now, expires: now.Add(time.Minute), verified: true, action: localAction{Operation: "activate", Generation: 1, Revision: 1}})
	request("activateExternalIdentity", `"1"`, activate, 204)
	got, err := CurrentExternalConnector(ctx, db)
	if err != nil || got.DexID != "shiftbox-external-tested" {
		t.Fatalf("activation = %+v err=%v", got, err)
	}
	request("activateExternalIdentity", `"1"`, activate, 412)
	// Rotating credentials preserves the binding namespace and closes only external access.
	if _, err := db.Exec("UPDATE external_draft SET revision=2,test_status='passed',dex_id='shiftbox-external-next',test_id='another'"); err != nil {
		t.Fatal(err)
	}
	m.remember(localMFAAttempt{state: "rotate", actor: admin, session: session.ID, tokenDigest: session.TokenDigest, target: "external-action", version: version, started: now, expires: now.Add(time.Minute), verified: true, action: localAction{Operation: "activate", Generation: 2, Revision: 2}})
	request("activateExternalIdentity", `"2"`, `{"revision":2,"changeId":"rotate"}`, 204)
	rotated, err := CurrentExternalConnector(ctx, db)
	if err != nil || rotated.ID != got.ID || rotated.DexID == got.DexID || !closed {
		t.Fatalf("rotation failed %v, closed=%t", err, closed)
	}
	request("getExternalIdentity", `"3"`, "", 200)

}

// TestExternalVerificationCancel sends an interrupted link back to its review.
func TestExternalVerificationCancel(t *testing.T) {
	m := newLocalMFA(nil, "installation", &SetupLogin{}, time.Now, uuid.NewString)
	m.remember(localMFAAttempt{state: "proof", target: "external-action", started: time.Now(), expires: time.Now().Add(time.Minute), action: localAction{Operation: "link"}})
	w := httptest.NewRecorder()
	m.finishChange(w, httptest.NewRequest("GET", "/auth/callback?state=proof&error=access_denied", nil))
	if got := w.Header().Get("Location"); got != "/users/?review=link" {
		t.Fatalf("redirect = %s", got)
	}
}

// TestRetirementChecksDurableReference simulates a lost response after a successful switch.
func TestRetirementChecksDurableReference(t *testing.T) {
	ctx := t.Context()
	db, installation, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "recovery.db"), database.BootstrapSeed{ID: uuid.NewString(), Organization: "Recovery", Origin: "https://management.test", IDEPattern: "{workspace}.ide.test", PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const id = "shiftbox-external-current"
	if _, err = db.Exec("INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://issuer.test','current',$2)", installation, id); err != nil {
		t.Fatal(err)
	}
	dex := &dexConnectorFixture{}
	s := externalConfiguration{db: db, installation: installation, dex: dex}
	s.retireConnector(ctx, id)
	if len(dex.deleted) != 0 {
		t.Fatal("retired current connector")
	}
}
