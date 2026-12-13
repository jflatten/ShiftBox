package web_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testutil/linkedsession"
	"github.com/jflatten/ShiftBox/internal/web"
	_ "modernc.org/sqlite"
)

// TestSessionOrganizationScope returns the active organization scope to
// administrators and keeps it out of member session navigation metadata.
func TestSessionOrganizationScope(t *testing.T) {
	handler, principal, token := sessionHandlerFixture(t)
	const installation = "00000000-0000-4000-8000-000000000001"
	principal.InstallationID = installation
	for _, role := range []string{"member", "administrator"} {
		principal.User.Role = role
		req := httptest.NewRequest(http.MethodGet, handler.Origin+"/api/v1/session", nil)
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		body := response.Body.String()
		scope := strings.Contains(body, `"organizationSecretScopeId":"`+installation+`"`)
		permission := strings.Contains(body, `"secret.manage_organization"`)
		want := role == "administrator"
		if response.Code != 200 || scope != want || permission != want {
			t.Errorf("organization secret scope on %s session = %t, permission = %t (status %d), want both %t", role, scope, permission, response.Code, want)
		}
	}
}

// TestLogoutPersistsRevocationBeforeConnectionClose proves the endpoint invalidates stored authority before closing live access.
func TestLogoutPersistsRevocationBeforeConnectionClose(t *testing.T) {
	handler, principal, token := sessionHandlerFixture(t)
	ctx := context.Background()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "session.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db)
	principal.User.PrimaryEmail = "member@example.test"
	if _, err := db.ExecContext(ctx, `INSERT INTO installations(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,active_release,min_guest_release,created_at,updated_at,version) VALUES('00000000-0000-4000-8000-000000000001','active','ShiftBox','sqlite','https://management.test','{workspace}.ide.test','{workspace}-{service}.preview.test','release','release','2026-11-14T00:00:00Z','2026-11-14T00:00:00Z',1)`); err != nil {
		t.Fatal(err)
	}
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := store.CreateUser(ctx, tx, principal.User, "setup", handler.Now()); err != nil {
			return err
		}
		return store.SaveSession(ctx, tx, principal.Session)
	}); err != nil {
		t.Fatal(err)
	}
	var registry proxy.Registry
	handler = web.NewSessionHandler(db, "https://management.test", &registry, handler.Now)
	closed := false
	unregister, err := registry.Register(proxy.Scope{SessionID: principal.Session.ID}, func() error { return nil }, func() error {
		current, err := handler.Lookup(ctx, token)
		if err != nil {
			return err
		}
		if current.Session.RevokedAt == nil {
			return errors.New("connection closed before durable revocation")
		}
		closed = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unregister)
	request := httptest.NewRequest(http.MethodDelete, "https://management.test/api/v1/session", nil)
	request.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	request.Header.Set("Origin", "https://management.test")
	request.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 204 || !closed {
		t.Fatalf("DELETE stored session status/closed = %d/%t, want 204/true", response.Code, closed)
	}
	request.Method = http.MethodGet
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 401 {
		t.Errorf("GET revoked stored session = %d, want 401", response.Code)
	}
}

// TestSessionReadUsesCurrentAuthority exposes current gates and CSRF without leaking the cookie or stored digests.
func TestSessionReadUsesCurrentAuthority(t *testing.T) {
	handler, principal, token := sessionHandlerFixture(t)
	request := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/session", nil)
	request.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET session status/cache = %d/%q, want 200/no-store", response.Code, response.Header().Get("Cache-Control"))
	}
	var view struct {
		User        auth.User `json:"user"`
		CSRFToken   string    `json:"csrfToken"`
		Permissions []string  `json:"permissions"`
		Mode        string    `json:"mode"`
		ExpiresAt   time.Time `json:"expiresAt"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.User.ID != principal.User.ID || view.CSRFToken != auth.CSRFToken(token) || view.Mode != "normal" || !slices.Contains(view.Permissions, "workspace.list") {
		t.Error("GET session did not return current principal, mode, workspace listing permission and bound CSRF")
	}
	if !view.ExpiresAt.Equal(principal.Session.ExpiresAt) {
		t.Errorf("GET session expiry = %v, want %v", view.ExpiresAt, principal.Session.ExpiresAt)
	}
	for _, secret := range []string{token, principal.Session.TokenDigest, principal.Session.CSRFDigest} {
		if strings.Contains(response.Body.String(), secret) {
			t.Error("GET session leaked stored credential material")
		}
	}
	principal.User.MembershipState = "disabled"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 401 {
		t.Errorf("GET disabled session = %d, want 401", response.Code)
	}
}

// TestLogoutRequiresOriginAndCSRF prevents a sibling preview from revoking a management session.
func TestLogoutRequiresOriginAndCSRF(t *testing.T) {
	for _, origin := range []string{"", "https://preview.management.test", "https://management.test"} {
		handler, _, token := sessionHandlerFixture(t)
		called := false
		handler.Revoke = func(context.Context, string) error { called = true; return nil }
		request := httptest.NewRequest(http.MethodDelete, "https://management.test/api/v1/session", nil)
		request.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		request.Header.Set("Origin", origin)
		request.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		// The correct origin must also supply the session's CSRF token.
		if origin == "https://management.test" {
			request.Header.Set("X-CSRF-Token", "wrong")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 403 || called {
			t.Errorf("DELETE session origin %q = %d, revoke=%t, want 403/false", origin, response.Code, called)
		}
	}
}

// TestSessionLookupFailure distinguishes an unknown cookie from unavailable storage without leaking details.
func TestSessionLookupFailure(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{sql.ErrNoRows, 401}, {errors.New("private database location"), 500}} {
		handler, _, token := sessionHandlerFixture(t)
		handler.Lookup = func(context.Context, string) (auth.Principal, error) { return auth.Principal{}, tc.err }
		request := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/session", nil)
		request.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tc.status || strings.Contains(response.Body.String(), "private database") {
			t.Errorf("GET session lookup error status = %d, want %d with redacted error", response.Code, tc.status)
		}
	}
}

// TestSessionReadRestrictedPermissions retains the password gate and excludes resource-specific administrator access.
func TestSessionReadRestrictedPermissions(t *testing.T) {
	handler, principal, token := sessionHandlerFixture(t)
	principal.User.Role = "administrator"
	principal.User.MustChangePassword = true
	principal.Session.Mode = "password_change"
	request := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/session", nil)
	request.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var view struct {
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if strings.Join(view.Permissions, ",") != "session.view,session.logout,session.change_password" {
		t.Errorf("GET password-change permissions = %v, want session view/logout/change_password only", view.Permissions)
	}
}

// TestLogoutWaitsForRevocationAndClosure refuses success if durable revocation or connection closure fails.
func TestLogoutWaitsForRevocationAndClosure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		handler, principal, token := sessionHandlerFixture(t)
		called := false
		handler.Revoke = func(_ context.Context, id string) error {
			called = true
			if id != principal.Session.ID {
				t.Errorf("Revoke session ID = %q, want %q", id, principal.Session.ID)
			}
			if fail {
				return errors.New("private storage failure")
			}
			return nil
		}
		request := httptest.NewRequest(http.MethodDelete, "https://management.test/api/v1/session", nil)
		request.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		request.Header.Set("Origin", "https://management.test")
		request.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		want := 204
		if fail {
			want = 500
		}
		if response.Code != want || !called {
			t.Errorf("DELETE session failure=%t status/call = %d/%t, want %d/true", fail, response.Code, called, want)
		}
		if strings.Contains(response.Body.String(), "private storage") {
			t.Error("DELETE session leaked backend error")
		}
		if !fail && response.Result().Cookies()[0].MaxAge != -1 {
			t.Error("DELETE session did not clear cookie after revocation")
		}
	}
}

func sessionHandlerFixture(t *testing.T) (*web.SessionHandler, *auth.Principal, string) {
	t.Helper()
	now := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	session, token, err := auth.NewSession("session", "user", "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	principal := &auth.Principal{User: auth.User{ID: "user", Role: "member", MembershipState: "active", CredentialMode: "local"}, Session: session, InstallationState: "active"}
	handler := &web.SessionHandler{Origin: "https://management.test", Now: func() time.Time { return now }, Lookup: func(_ context.Context, got string) (auth.Principal, error) {
		if got != token {
			return auth.Principal{}, errors.New("unknown cookie")
		}
		return *principal, nil
	}}
	return handler, principal, token
}

// TestManagementCookieBoundary keeps management credentials host-only and inaccessible to scripts.
func TestManagementCookieBoundary(t *testing.T) {
	now := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	session, token, err := auth.NewSession("session", "user", "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	if err := web.SetSessionCookie(response, token, session.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("SetSessionCookie cookie count = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != "__Host-shiftbox_session" || cookie.Value != token || cookie.Domain != "" || cookie.Path != "/" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || !cookie.Expires.Equal(session.ExpiresAt) {
		t.Error("SetSessionCookie did not preserve the management cookie boundary")
	}
	request := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/session", nil)
	request.AddCookie(cookie)
	got, err := web.SessionToken(request)
	if err != nil || got != token {
		t.Errorf("SessionToken(issued cookie) matched = %t, error = %v, want true, nil", got == token, err)
	}
}

// TestSessionCookieRejectsAmbiguity prevents missing, malformed, or duplicate credentials from selecting authority.
func TestSessionCookieRejectsAmbiguity(t *testing.T) {
	valid := strings.Repeat("A", 43)
	for _, header := range []string{"", "shiftbox_session=" + valid, "__Host-shiftbox_session=", "__Host-shiftbox_session=short", "__Host-shiftbox_session=" + valid + "; __Host-shiftbox_session=" + valid} {
		request := httptest.NewRequest(http.MethodGet, "https://management.test/api/v1/session", nil)
		request.Header.Set("Cookie", header)
		if token, err := web.SessionToken(request); err == nil || token != "" {
			t.Error("SessionToken(invalid or ambiguous cookie) returned authority, want rejection")
		}
	}
}

// TestSessionCookieClearMatchesScope removes the original cookie without creating a parent-domain credential.
func TestSessionCookieClearMatchesScope(t *testing.T) {
	response := httptest.NewRecorder()
	web.ClearSessionCookie(response)
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("ClearSessionCookie count = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != "__Host-shiftbox_session" || cookie.Value != "" || cookie.Domain != "" || cookie.Path != "/" || cookie.MaxAge != -1 || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Error("ClearSessionCookie did not delete the exact management cookie scope")
	}
}

// TestSessionCookieRejectsInvalidOutput prevents net/http from silently sanitizing a broken credential.
func TestSessionCookieRejectsInvalidOutput(t *testing.T) {
	for _, token := range []string{"", "short", strings.Repeat("A", 42) + "B", strings.Repeat("A", 43) + "\r\n"} {
		response := httptest.NewRecorder()
		if err := web.SetSessionCookie(response, token, time.Now().Add(time.Hour)); err == nil || response.Header().Get("Set-Cookie") != "" {
			t.Error("SetSessionCookie(invalid token) emitted a credential, want error and no header")
		}
	}
}

// TestLinkedSessionView projects the actual sign-in method, renewal deadline, and corresponding local-only actions.
func TestLinkedSessionView(t *testing.T) {
	f := linkedsession.New(t)
	h := web.NewSessionHandler(f.DB, "https://management.test", &proxy.Registry{}, func() time.Time { return f.Now })
	for _, tc := range []struct{ token, method string }{{f.LocalToken, "local"}, {f.ExternalToken, "external"}} {
		req := httptest.NewRequest(http.MethodGet, h.Origin+"/api/v1/session", nil)
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: tc.token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var view struct {
			AuthMethod                 string
			ExternalAuthorizationDueAt *time.Time
			Permissions                []string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || view.AuthMethod != tc.method || slices.Contains(view.Permissions, "session.change_password") != (tc.method == "local") {
			t.Errorf("GET session (%s) status/method/change password = %d/%q/%t", tc.method, w.Code, view.AuthMethod, slices.Contains(view.Permissions, "session.change_password"))
		}
		if tc.method == "external" {
			if view.ExternalAuthorizationDueAt == nil || !view.ExternalAuthorizationDueAt.Equal(f.External.ExpiresAt) {
				t.Errorf("GET external session deadline = %v, want %v", view.ExternalAuthorizationDueAt, f.External.ExpiresAt)
			}
		} else if view.ExternalAuthorizationDueAt != nil {
			t.Errorf("GET local session deadline = %v, want nil", view.ExternalAuthorizationDueAt)
		}
	}
}
