package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/app"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/crypto/bcrypt"
)

// TestDexExternalRoundTrip counts actual authorization-code exchanges at a
// disposable upstream during enrollment, approved sign-in, and reauthorization.
func TestDexExternalRoundTrip(t *testing.T) {
	binary := os.Getenv("SHIFTBOX_TEST_DEX_BINARY")
	if binary == "" {
		t.Skip("set SHIFTBOX_TEST_DEX_BINARY to the pinned Dex binary")
	}
	ctx := t.Context()
	dir := t.TempDir()
	cert, err := app.EnsureBootstrapCertificate(filepath.Join(dir, "browser.pem"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	admin, _, _, closeSetup, err := startSetupDex(ctx, dir, binary, "https://127.0.0.1:9999", cert, nil)
	if err != nil {
		t.Fatal(err)
	}
	closeSetup()
	if admin.Client == nil {
		t.Fatal("setup did not initialize the retained Dex database")
	}
	db, installation, err := database.OpenBootstrap(ctx, filepath.Join(dir, "state.db"), database.BootstrapSeed{
		ID: uuid.NewString(), Organization: "ShiftBox", Origin: "https://management.test", IDEPattern: "{workspace}.ide.test",
		PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "UPDATE installations SET state='active'"); err != nil {
		t.Fatal(err)
	}
	upstream, fixture := externalOIDCFixture(t)
	caFile := filepath.Join(dir, "upstream.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	registry := &proxy.Registry{}
	var closeDex func()
	server, err := app.ListenBootstrap("127.0.0.1:0", cert, func(origin string) (http.Handler, error) {
		admin, login, dexWeb, _, cleanup, err := startControllerDex(ctx, dir, binary, origin, nil)
		if err != nil {
			return nil, err
		}
		closeDex = cleanup
		const dexID = "shiftbox-external-fixture"
		dex := identity.ExternalConnectorAdmin{Client: admin.Client.(identity.ExternalConnectorAPI)}
		cfg := identity.ExternalConnectorConfig{ID: "company", Issuer: upstream.URL, ClientID: "upstream-client",
			ClientSecret: "upstream-fixture-secret", RootCAFile: caFile}
		if err := dex.Create(ctx, dexID, origin, cfg); err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,$2,$3,$4)",
			installation, upstream.URL, cfg.ID, dexID); err != nil {
			return nil, err
		}
		signIn, renew, err := app.NewActiveIdentityHandlers(db, installation, login, registry,
			func(ctx context.Context) (identity.ConnectorIdentity, error) {
				return app.CurrentExternalConnector(ctx, db)
			}, time.Now, uuid.NewString)
		if err != nil {
			return nil, err
		}
		api := http.NewServeMux()
		api.Handle("GET /api/v1/session", web.NewSessionHandler(db, origin, registry, time.Now))
		list, _ := web.WorkspaceReadHandlers(db, origin, time.Now, nil)
		api.Handle("GET /api/v1/workspaces", &list)
		membership := web.UpdateMembershipHandler(db, origin, time.Now, registry, operation.NewJournal(db, time.Now, uuid.NewString))
		api.Handle("PATCH /api/v1/admin/users/{userId}", &membership)
		api.Handle("POST /api/v1/session/external-reauthorization", &renew)
		return app.NewManagementSite(api, signIn, dexWeb, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
	})
	if closeDex != nil {
		defer closeDex()
	}
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx) }()
	defer func() { server.Close(); <-done }()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Leaf)
	roots.AddCert(upstream.Certificate())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Jar: jar, Timeout: 10 * time.Second}
	visit := func(location string, want int, destination string) {
		t.Helper()
		res, err := client.Get(location)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if strings.HasSuffix(res.Request.URL.Path, "/approval") {
			t.Fatal("organization sign-in displayed a separate broker consent screen")
		}
		if res.StatusCode != want {
			t.Fatalf("external visit returned %d at %s, want %d", res.StatusCode, res.Request.URL.Path, want)
		}
		// Automatic renewal returns to the signed management page.
		if want == http.StatusOK && res.Request.URL.Path != destination {
			t.Fatalf("approved organization login landed at %q, want %q", res.Request.URL.Path, destination)
		}
	}
	visit(server.Origin+"/auth/external", http.StatusForbidden, "/templates/")
	if fixture.exchanges.Load() != 1 {
		t.Fatal("pending membership did not complete an upstream code exchange")
	}
	// The same installation keeps a local administrator operating through upstream expiry.
	operatorID := uuid.NewString()
	operator, operatorToken, err := auth.NewSession(uuid.NewString(), operatorID, "normal", time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(db)
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := store.CreateUser(ctx, tx, auth.User{ID: operatorID, PrimaryEmail: "operator@example.test", Role: "administrator", MembershipState: "active", CredentialMode: "local"}, "fixture", time.Now()); err != nil {
			return err
		}
		return store.SaveSession(ctx, tx, operator)
	}); err != nil {
		t.Fatal(err)
	}
	var userID string
	if err := db.QueryRowContext(ctx, "SELECT id FROM users WHERE membership_state='pending'").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	control := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	request := func(method, path, session, body string, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.Origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: session})
		if method == "PATCH" {
			var version int64
			if err := db.QueryRowContext(ctx, "SELECT version FROM users WHERE id=$1", userID).Scan(&version); err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", server.Origin)
			req.Header.Set("X-CSRF-Token", auth.CSRFToken(session))
			req.Header.Set("If-Match", fmt.Sprintf("\"%d\"", version))
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := control.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s status=%d, want %d", method, path, res.StatusCode, want)
		}
	}
	memberPath := "/api/v1/admin/users/" + userID
	request("PATCH", memberPath, operatorToken, `{"membershipState":"active","role":"member"}`, 200)

	visit(server.Origin+"/auth/external", http.StatusOK, "/templates/")
	if fixture.exchanges.Load() != 2 {
		t.Fatal("approved sign-in did not reach upstream")
	}
	originURL, err := url.Parse(server.Origin)
	if err != nil {
		t.Fatal(err)
	}
	var token string
	for _, cookie := range jar.Cookies(originURL) {
		if cookie.Name == "__Host-shiftbox_session" {
			token = cookie.Value
		}
	}
	if token == "" {
		t.Fatal("approved external sign-in did not issue a session")
	}
	request("GET", "/api/v1/workspaces", token, "", 200)
	if _, err := db.ExecContext(ctx, "UPDATE sessions SET external_authorized_at=$1 WHERE token_digest=$2", time.Now().Add(-5*time.Hour).Format(time.RFC3339Nano), auth.TokenDigest(token)); err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/v1/workspaces", token, "", 200)
	request("GET", "/api/v1/workspaces", operatorToken, "", 200)
	// Dex signs auth_time in seconds. Advance one tick before requesting renewal.
	time.Sleep(time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.Origin+"/api/v1/session/external-reauthorization", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-ShiftBox-Return-Path", "/workspaces/")
	req.Header.Set("Origin", server.Origin)
	req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var renewal struct{ AuthorizationURL string }
	err = json.NewDecoder(res.Body).Decode(&renewal)
	res.Body.Close()
	if res.StatusCode != 200 || err != nil || renewal.AuthorizationURL == "" {
		t.Fatalf("begin reauthorization status = %d, decode error %v", res.StatusCode, err)
	}
	visit(renewal.AuthorizationURL, http.StatusOK, "/workspaces/")
	if fixture.silent.Load() != 1 {
		t.Fatal("silent request did not reach upstream")
	}
	if fixture.exchanges.Load() != 3 {
		t.Fatal("renewal reused broker authority instead of exchanging a new upstream code")
	}
	var revoked bool
	if err := db.QueryRowContext(ctx, "SELECT revoked_at IS NOT NULL FROM sessions WHERE token_digest=$1", auth.TokenDigest(token)).Scan(&revoked); err != nil || !revoked {
		t.Fatal("old session remained active after upstream renewal", err)
	}
	// An expired cookie cannot authorize an API call. The browser hint
	// must still require a fresh noninteractive upstream exchange.
	expire := func() {
		t.Helper()
		for _, c := range jar.Cookies(originURL) {
			if c.Name == "__Host-shiftbox_session" {
				if _, err := db.ExecContext(ctx, "UPDATE sessions SET expires_at=$1 WHERE token_digest=$2", time.Now().UTC().Format(time.RFC3339Nano), auth.TokenDigest(c.Value)); err != nil {
					t.Fatal(err)
				}
				c.MaxAge = -1
				c.Path = "/"
				c.Secure = true
				jar.SetCookies(originURL, []*http.Cookie{c})
				return
			}
		}
		t.Fatal("no external cookie to expire")
	}
	expire()
	time.Sleep(time.Second)
	resume := server.Origin + "/auth/external?resume=1&return=%2Fworkspaces%2F"
	visit(resume, http.StatusOK, "/workspaces/")
	if fixture.silent.Load() != 2 || fixture.exchanges.Load() != 4 {
		t.Fatal("expired session did not reach upstream silently")
	}
	expire()
	// Check the redirect before Dex renders the combined login page.
	for reason, want := range map[string]string{"login_required": "organization-login", "access_denied": "organization-denied"} {
		failure := *fixture.profile.Load()
		failure.reason = reason
		fixture.profile.Store(&failure)
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if req.URL.Path == "/auth/login" {
				return http.ErrUseLastResponse
			}
			if len(via) > 10 {
				return fmt.Errorf("redirect loop")
			}
			return nil
		}
		res, err := client.Get(resume)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 303 || res.Header.Get("Location") != "/auth/login#"+want {
			t.Fatalf("incorrect fallback for %s: %d at %s", reason, res.StatusCode, res.Request.URL.Path)
		}
	}
	client.CheckRedirect = nil
	// A returning identity still has to satisfy the issuer's verified-email policy.
	profile := *fixture.profile.Load()
	profile.reason = ""
	profile.verified = false
	fixture.profile.Store(&profile)
	visit(server.Origin+"/auth/external", http.StatusUnauthorized, "/templates/")
	// A verified generic identity may omit its optional display name.
	namedByEmail := profile
	namedByEmail.verified = true
	namedByEmail.name = ""
	fixture.profile.Store(&namedByEmail)
	visit(server.Origin+"/auth/external", http.StatusOK, "/templates/")
	var latest string
	for _, c := range jar.Cookies(originURL) {
		if c.Name == "__Host-shiftbox_session" {
			latest = c.Value
		}
	}
	request("GET", "/api/v1/workspaces", latest, "", 200)
	// A membership disable must close every registered connection before the response.
	closed := map[string]bool{}
	for _, service := range []string{"ide", "preview-8080"} {
		if _, err := registry.Register(proxy.Scope{UserID: userID, Service: service}, func() error { return nil }, func() error { closed[service] = true; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	request("PATCH", memberPath, operatorToken, `{"membershipState":"disabled"}`, 200)
	if len(closed) != 2 {
		t.Fatalf("offboarding closed %v, want IDE and preview", closed)
	}
	request("GET", "/api/v1/session", latest, "", 401)
	request("GET", "/api/v1/workspaces", operatorToken, "", 200)
	visit(server.Origin+"/auth/external", http.StatusUnauthorized, "/templates/")
}

type externalFixture struct {
	silent    atomic.Int32
	exchanges atomic.Int32
	profile   atomic.Pointer[externalProfile]
}

type externalProfile struct {
	issuer, subject, name, email string
	verified                     bool
	cancel, unavailable          bool
	reason                       string
}

func externalOIDCFixture(t *testing.T) (*httptest.Server, *externalFixture) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fixture := new(externalFixture)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	issuer := "https://" + server.Listener.Addr().String()
	fixture.profile.Store(&externalProfile{issuer: issuer, subject: "upstream-user", name: "External Fixture", email: "upstream@example.test", verified: true})
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeExternalFixture(w, map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		writeExternalFixture(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "fixture", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		profile := fixture.profile.Load()
		if profile.unavailable {
			http.Error(w, "issuer unavailable", http.StatusServiceUnavailable)
			return
		}
		query := r.URL.Query()
		if query.Get("prompt") == "none" {
			fixture.silent.Add(1)
		}
		callback, err := url.Parse(query.Get("redirect_uri"))
		if err != nil || callback.Scheme != "https" || callback.Path != "/dex/callback" {
			http.Error(w, "wrong callback", 400)
			return
		}
		callback.RawQuery = url.Values{"code": {"fixture-code"}, "state": {query.Get("state")}}.Encode()
		if profile.reason != "" {
			callback.RawQuery = url.Values{"error": {profile.reason}, "state": {query.Get("state")}}.Encode()
		}
		if profile.cancel {
			callback.RawQuery = url.Values{"error": {"access_denied"}, "state": {query.Get("state")}}.Encode()
		}
		http.Redirect(w, r, callback.String(), http.StatusSeeOther)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "fixture-code" || r.FormValue("grant_type") != "authorization_code" {
			http.Error(w, "expected authorization code", 400)
			return
		}
		fixture.exchanges.Add(1)
		profile := fixture.profile.Load()
		now := time.Now()
		claims := map[string]any{"iss": profile.issuer, "sub": profile.subject, "aud": "upstream-client", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
		if profile.name != "" {
			claims["name"] = profile.name
		}
		if profile.email != "" {
			claims["email"] = profile.email
			claims["email_verified"] = profile.verified
		}
		body, _ := json.Marshal(claims)
		unsigned := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"fixture"}`)) + "." + base64.RawURLEncoding.EncodeToString(body)
		digest := sha256.Sum256([]byte(unsigned))
		signed, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			http.Error(w, "could not sign fixture", 500)
			return
		}
		writeExternalFixture(w, map[string]any{"token_type": "Bearer", "access_token": "fixture", "id_token": unsigned + "." + base64.RawURLEncoding.EncodeToString(signed)})
	})
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, fixture
}

func writeExternalFixture(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		fmt.Fprintln(w, "fixture response failed")
	}
}

// TestDexControllerRestartDuringProviderOutage starts a fresh controller/Dex pair on the
// retained identity database with its upstream offline and verifies local recovery credentials.
func TestDexControllerRestartDuringProviderOutage(t *testing.T) {
	binary := os.Getenv("SHIFTBOX_TEST_DEX_BINARY")
	if binary == "" {
		t.Skip("set SHIFTBOX_TEST_DEX_BINARY to the pinned Dex binary")
	}
	ctx := t.Context()
	dir := t.TempDir()
	cert, err := app.EnsureBootstrapCertificate(filepath.Join(dir, "test-restart.pem"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://127.0.0.1:9999"
	const email = "admin@example.test"
	const password = "fixture-local-admin-password"
	initial, _, _, closeSetup, err := startSetupDex(ctx, dir, binary, origin, cert, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err == nil {
		err = initial.Ensure(ctx, email, uuid.NewString(), hash)
	}
	closeSetup()
	if err != nil {
		t.Fatal(err)
	}
	upstream, _ := externalOIDCFixture(t)
	caFile := filepath.Join(dir, "upstream.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	admin, _, _, _, stop, err := startControllerDex(ctx, dir, binary, origin, nil)
	if err != nil {
		t.Fatal(err)
	}
	dex := identity.ExternalConnectorAdmin{Client: admin.Client.(identity.ExternalConnectorAPI)}
	const concrete = "shiftbox-external-restart"
	err = dex.Create(ctx, concrete, origin, identity.ExternalConnectorConfig{ID: "company", Issuer: upstream.URL, ClientID: "upstream-client", ClientSecret: "fixture-secret", RootCAFile: caFile})
	stop()
	if err != nil {
		t.Fatal(err)
	}
	upstream.Close()
	admin, _, _, _, stop, err = startControllerDex(ctx, dir, binary, origin, nil)
	if err != nil {
		t.Fatalf("restart with unreachable provider: %v", err)
	}
	defer stop()
	verified, err := admin.PasswordVerified(ctx, email, password)
	if err != nil || !verified {
		t.Fatalf("local verification after restart = %t, %v, want verified", verified, err)
	}
	dex = identity.ExternalConnectorAdmin{Client: admin.Client.(identity.ExternalConnectorAPI)}
	ids, err := dex.ListIDs(ctx)
	if err != nil || !slices.Contains(ids, concrete) {
		t.Fatalf("recovered broker connector IDs = %v, %v, want %s", ids, err, concrete)
	}
}
