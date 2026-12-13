package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"golang.org/x/oauth2"
)

const draftTestOrigin = "https://management.test"

type externalDraftFixture struct {
	service *externalConfiguration
	token   string
	admin   string
	dex     *dexConnectorFixture
}

func newExternalDraftFixture(t *testing.T) externalDraftFixture {
	t.Helper()
	now := time.Now().UTC()
	ctx := t.Context()
	db, installation, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "state.db"), database.BootstrapSeed{
		ID: uuid.NewString(), Organization: "Example", Origin: draftTestOrigin, IDEPattern: "{workspace}.ide.test",
		PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	admin := uuid.NewString()
	session, token, err := auth.NewSession(uuid.NewString(), admin, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db)
	err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := store.CreateUser(ctx, tx, auth.User{ID: admin, PrimaryEmail: "admin@example.test", Role: "administrator", MembershipState: "active", CredentialMode: "local"}, "setup", now); err != nil {
			return err
		}
		if err := store.SaveSession(ctx, tx, session); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE installations SET state='active'"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id)
			VALUES($1,'https://active.example.test','old-namespace','old-active')`, installation)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := cryptostore.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	login := &SetupLogin{Config: oauth2.Config{ClientID: "shiftbox", RedirectURL: draftTestOrigin + "/auth/callback", Endpoint: oauth2.Endpoint{AuthURL: draftTestOrigin + "/dex/auth"}}}
	clock := func() time.Time { return now }
	login.localMFA = newLocalMFA(db, installation, login, clock, uuid.NewString)
	login.external = &externalLogin{db: db, installation: installation, login: login, now: clock, newID: uuid.NewString}
	dex := &dexConnectorFixture{}
	service := &externalConfiguration{db: db, installation: installation, origin: draftTestOrigin, registry: &proxy.Registry{}, dex: dex, cipher: cipher, login: login, now: clock,
		discover: func(context.Context, identity.ExternalConnectorConfig) error { return nil }}
	return externalDraftFixture{service, token, admin, dex}
}

func (f externalDraftFixture) send(t *testing.T, id string, revision int, body string) *httptest.ResponseRecorder {
	t.Helper()
	h, ok := f.service.handlers()[id]
	if !ok {
		t.Fatalf("handlers missing %s", id)
	}
	req := httptest.NewRequest(h.Route.Method, draftTestOrigin+"/api/v1"+h.Route.Path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", draftTestOrigin)
	if revision >= 0 {
		req.Header.Set("If-Match", strconv.Quote(strconv.Itoa(revision)))
	}
	req.Header.Set("X-CSRF-Token", auth.CSRFToken(f.token))
	req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: f.token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if strings.Contains(w.Body.String(), "private-fixture-secret") {
		t.Fatalf("%s exposed test credential", id)
	}
	return w
}

const genericDraftJSON = `{"kind":"oidc","issuer":"https://other.example.test","clientId":"client","clientSecret":"private-fixture-secret","retainSecret":false,"label":"Company SSO","domain":"","tenantId":""}`

// TestExternalDraftEdit exercises save, staging and replacement while another
// provider is live. Changing a saved draft always invalidates its earlier result.
func TestExternalDraftEdit(t *testing.T) {
	f := newExternalDraftFixture(t)
	save := f.send(t, "saveExternalDraft", 0, genericDraftJSON)
	if save.Code != http.StatusNoContent {
		t.Fatalf("save draft = %d %s, want 204", save.Code, save.Body)
	}
	db := f.service.db
	var encrypted string
	if err := db.QueryRow("SELECT p.value_json FROM external_draft d JOIN protected_values p ON p.id=d.secret_id").Scan(&encrypted); err != nil || encrypted == "" || strings.Contains(encrypted, "private-fixture-secret") {
		t.Fatalf("protected draft credential was absent or unprotected: %v", err)
	}
	stale := f.send(t, "saveExternalDraft", 0, genericDraftJSON)
	if stale.Code != http.StatusPreconditionFailed && stale.Code != http.StatusConflict {
		t.Fatalf("concurrent stale save = %d, want conflict", stale.Code)
	}
	start := f.send(t, "beginExternalTest", 1, "{}")
	var location struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(start.Body.Bytes(), &location); err != nil || start.Code != http.StatusOK || location.AuthorizationURL == "" {
		t.Fatalf("begin test = %d %s, want authorization location", start.Code, start.Body)
	}
	var rev int
	var status, concrete, attempt string
	if err := db.QueryRow("SELECT revision,test_status,dex_id,test_id FROM external_draft").Scan(&rev, &status, &concrete, &attempt); err != nil || rev != 1 || status != "testing" || concrete == "" || concrete == "old-active" || concrete != f.dex.staged || attempt == "" {
		t.Fatalf("staged draft = %d/%q/%q/%q, %v; want current attempt", rev, status, concrete, attempt, err)
	}
	retest := f.send(t, "beginExternalTest", 1, "{}")
	if retest.Code != http.StatusOK {
		t.Fatalf("repeat test = %d %s, want authorization for latest attempt", retest.Code, retest.Body)
	}
	var latest string
	if err := db.QueryRow("SELECT test_id FROM external_draft").Scan(&latest); err != nil || latest == attempt || latest == "" {
		t.Fatalf("latest attempt = %q, %v; want new attempt replacing %q", latest, err, attempt)
	}
	// The signed callback contract has its own test. Here, seed a previously passed result.
	if _, err := db.Exec("UPDATE external_draft SET test_status='passed',test_account='Previous account',tested_at='2026-12-11T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	retain := strings.Replace(genericDraftJSON, `"clientSecret":"private-fixture-secret","retainSecret":false`, `"retainSecret":true`, 1)
	for _, invalid := range []string{
		strings.Replace(retain, "other.example.test", "new.example.test", 1),
		strings.Replace(retain, `"clientId":"client"`, `"clientId":"another"`, 1),
	} {
		rejected := f.send(t, "saveExternalDraft", 1, invalid)
		if rejected.Code < 400 || rejected.Code >= 500 {
			t.Fatalf("retention across authority or client change = %d, want validation error", rejected.Code)
		}
	}
	edit := f.send(t, "saveExternalDraft", 1, strings.Replace(retain, "Company SSO", "Updated SSO", 1))
	if edit.Code != http.StatusNoContent {
		t.Fatalf("edit draft = %d %s, want 204", edit.Code, edit.Body)
	}
	var previous string
	if err := db.QueryRow("SELECT revision,test_status,test_account FROM external_draft").Scan(&rev, &status, &previous); err != nil || rev != 2 || status != "untested" || previous != "" {
		t.Fatalf("edited draft = %d/%q/%q, %v; want untested revision 2", rev, status, previous, err)
	}
	assertDraftDidNotAdmit(t, f)
}

// TestExternalDraftFailedTest leaves active sign-in available when the staged
// connector cannot be registered and keeps provider secrets out of the response.
func TestExternalDraftFailedTest(t *testing.T) {
	f := newExternalDraftFixture(t)
	save := f.send(t, "saveExternalDraft", 0, genericDraftJSON)
	if save.Code != http.StatusNoContent {
		t.Fatalf("save draft = %d %s, want 204", save.Code, save.Body)
	}
	f.dex.stageErr = errors.New("private-fixture-secret")
	start := f.send(t, "beginExternalTest", 1, "{}")
	if start.Code < 400 {
		t.Fatalf("failed connector staging = %d, want error", start.Code)
	}
	var status string
	if err := f.service.db.QueryRow("SELECT test_status FROM external_draft").Scan(&status); err != nil || status == "passed" || status == "testing" {
		t.Fatalf("failed test state = %q, %v; want terminal ineligible state", status, err)
	}
	assertDraftDidNotAdmit(t, f)
}

func assertDraftDidNotAdmit(t *testing.T, f externalDraftFixture) {
	t.Helper()
	var active string
	var users, sessions, bindings int
	err := f.service.db.QueryRow(`SELECT dex_id,(SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM sessions WHERE revoked_at IS NULL),
		(SELECT COUNT(*) FROM identity_bindings) FROM external_connector`).Scan(&active, &users, &sessions, &bindings)
	if err != nil || active != "old-active" || users != 1 || sessions != 1 || bindings != 0 {
		t.Fatalf("after draft operations active=%q users=%d sessions=%d bindings=%d, %v; want original active connector and administrator session", active, users, sessions, bindings, err)
	}
}
