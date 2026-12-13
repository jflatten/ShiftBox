package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/identity"
	"golang.org/x/oauth2"
)

// TestActiveLoginKeepsAttemptsIndependent checks that two tabs can keep their
// sign-in forms open for more than five minutes without sharing a verifier.
func TestActiveLoginKeepsAttemptsIndependent(t *testing.T) {
	login := &SetupLogin{
		Provider: &identity.OIDC{},
		Config: oauth2.Config{
			RedirectURL: "https://manage.test/auth/callback",
			Endpoint:    oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"},
		},
	}
	db, installation := localMFATestDB(t)
	handler, err := NewActiveLoginHandler(db, installation, login, time.Now, func() string { return "session" })
	if err != nil {
		t.Fatal(err)
	}
	start := func(query string) (*http.Cookie, string) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://manage.test/auth/login"+query, nil))
		response := w.Result()
		defer response.Body.Close()
		cookies := response.Cookies()
		if response.StatusCode != http.StatusSeeOther || len(cookies) != 1 {
			t.Fatalf("login start returned status %d and %d cookies, want 303 and one cookie", response.StatusCode, len(cookies))
		}
		location, err := response.Location()
		if err != nil {
			t.Fatal(err)
		}
		return cookies[0], location.Query().Get("state")
	}
	first, firstState := start("?return=helper")
	second, secondState := start("?return=https://untrusted.test")
	if first.Name == second.Name || firstState == secondState {
		t.Error("two local sign-in attempts share a browser cookie or state")
	}
	// Each attempt owns a fixed destination; a free-form address is ignored.
	for state, want := range map[string]string{firstState: "/account/helper/?resume=1", secondState: "/templates/"} {
		attempt, ok := login.localMFA.attempt(state)
		if !ok || attempt.normalRedirect != want {
			t.Errorf("local login attempt destination = %q (found %v), want %q", attempt.normalRedirect, ok, want)
		}
	}
	if first.MaxAge != int((24*time.Hour)/time.Second) {
		t.Errorf("login cookie lifetime = %d seconds, want the 24-hour Dex authorization window", first.MaxAge)
	}
	if !first.Secure || !first.HttpOnly || first.SameSite != http.SameSiteLaxMode || first.Domain != "" || first.Path != "/" {
		t.Error("login cookie lacks host-only HTTPS protections")
	}

	callback := &url.URL{Scheme: "https", Host: "manage.test", Path: "/auth/callback"}
	callback.RawQuery = url.Values{"code": {"fixture"}, "state": {firstState}}.Encode()
	r := httptest.NewRequest(http.MethodGet, callback.String(), nil)
	r.AddCookie(second)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/auth/login#sign-in-retry" {
		t.Errorf("callback with a missing attempt cookie returned %d with location %q, want 303 to a fresh login", w.Code, w.Header().Get("Location"))
	}
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) != 0 {
		t.Errorf("callback with a missing attempt cookie set %d cookies, want zero", len(cookies))
	}
}

// TestHelperReturnRespectsSessionMode keeps restricted users in the mandatory
// password change or recovery flow even when this login started at the helper.
func TestHelperReturnRespectsSessionMode(t *testing.T) {
	flow := loginFlow{normalRedirect: "/account/helper/?resume=1", redirect: "/"}
	for mode, want := range map[string]string{"normal": "/account/helper/?resume=1", "password_change": "/", "recovery_review": "/recovery/"} {
		if got := flow.destination(mode); got != want {
			t.Errorf("login destination for mode %q = %q, want %q", mode, got, want)
		}
	}
}

// TestRequiredLoginBindsNativeEnrollment checks a real browser attempt through
// the proxy gate, including a form opened before a factor reset.
func TestRequiredLoginBindsNativeEnrollment(t *testing.T) {
	db, install := localMFATestDB(t)
	start := time.Now().UTC()
	login := &SetupLogin{Provider: &identity.OIDC{}, Config: oauth2.Config{ClientID: "ordinary", RedirectURL: "https://manage.test/auth/callback", Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}
	required := *login
	required.Config.ClientID = "required"
	login.TOTP = &required
	handler, err := NewActiveLoginHandler(db, install, login, func() time.Time { return start }, func() string { return "session" })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE installations SET local_mfa_mode='required'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version) VALUES('member','member@example.test','member','active','local','setup','now','now',1)"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "https://manage.test/auth/login", nil))
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil || u.Query().Get("client_id") != "required" {
		t.Fatalf("required client was not selected: status %d", w.Code)
	}
	req := httptest.NewRequest("GET", u.String(), nil)
	cookie := w.Result().Cookies()[0]
	if login.BindMFARequest(req, "native") {
		t.Fatal("accepted unbound browser")
	}
	req.AddCookie(cookie)
	if !login.BindMFARequest(req, "native") {
		t.Fatal("valid native redirect denied")
	}
	password := httptest.NewRequest("POST", "https://manage.test/dex/auth/local/login", strings.NewReader(""))
	password.AddCookie(cookie)
	if !login.MFAAccess(password, "native", "member@example.test") {
		t.Fatal("password step denied")
	}
	factor := httptest.NewRequest("GET", "https://manage.test/dex/mfa/totp", nil)
	factor.AddCookie(cookie)
	if !login.MFAAccess(factor, "native", "") {
		t.Fatal("valid enrollment denied")
	}
	if _, err := db.Exec("UPDATE users SET mfa_reset_at=$1 WHERE id='member'", start.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if login.MFAAccess(factor, "native", "") {
		t.Fatal("old enrollment form still usable after reset")
	}
}

// TestSessionExitOffersActiveProvider keeps the local URL explicit and lets
// users choose their method again when they have signed out.
func TestSessionExitOffersActiveProvider(t *testing.T) {
	db, installation := localMFATestDB(t)
	login := &SetupLogin{Provider: &identity.OIDC{}, Config: oauth2.Config{RedirectURL: "https://manage.test/auth/callback", Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}
	external := &externalLogin{connector: func(ctx context.Context) (identity.ConnectorIdentity, error) {
		return CurrentExternalConnector(ctx, db)
	}}
	h, err := activeLoginHandler(db, installation, login, external, time.Now, uuid.NewString)
	if err != nil {
		t.Fatal(err)
	}
	location := func(query string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://manage.test/auth/login"+query, nil))
		return w.Header().Get("Location")
	}
	if !strings.HasPrefix(location("?choose=1"), "https://manage.test/dex/auth") {
		t.Fatal("missing local fallback")
	}
	if _, err = db.Exec("INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://issuer.test','org','broker')", installation); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(location("?choose=1"), "https://manage.test/dex/auth") || !strings.HasPrefix(location(""), "https://manage.test/dex/auth") {
		t.Fatal("both entry points must open the combined Dex form")
	}
}
