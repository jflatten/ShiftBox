package app

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/identity"
	"golang.org/x/oauth2"
)

// TestExternalAuthorizationAttempt checks that the returned state and nonce
// bind to a short-lived, browser-only attempt and its original session.
func TestExternalAuthorizationAttempt(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := externalLogin{
		login: &SetupLogin{Config: oauth2.Config{ClientID: "fixture", Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}},
		now:   func() time.Time { return now }, stateKey: [32]byte{1},
	}
	connector := identity.ConnectorIdentity{ID: "company", Issuer: "https://upstream.test"}
	id := uuid.NewString()
	w := httptest.NewRecorder()
	location, expires := f.begin(w, connector, id, "")
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	params := u.Query()
	if params.Get("prompt") != "login" || params.Get("connector_id") != connector.ID || params.Get("code_challenge_method") != "S256" ||
		params.Get("scope") != "email profile" || params.Get("nonce") == "" || params.Get("state") == "" ||
		!expires.Equal(now.Add(5*time.Minute)) {
		t.Fatal("authorization URL lacks forced connector selection, PKCE or a five-minute bound")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Domain != "" {
		t.Fatal("external authorization attempt cookie lacks origin protection")
	}
	r := httptest.NewRequest("GET", "https://manage.test/auth/callback?code=fixture&state="+url.QueryEscape(params.Get("state")), nil)
	r.AddCookie(cookies[0])
	attempt, ok := f.readAttempt(r)
	if !ok || attempt.sessionID != id || attempt.connectorID != connector.ID || !attempt.startedAt.Equal(now) ||
		params.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(attempt.verifier) {
		t.Fatal("callback did not recover the exact session and PKCE binding")
	}
	forged := strings.Replace(cookies[0].Value, id, uuid.NewString(), 1)
	forgedRequest := httptest.NewRequest("GET", "https://manage.test/auth/callback?code=fixture&state="+externalStatePrefix+loginBinding("state", forged), nil)
	cookie := *cookies[0]
	cookie.Value = forged
	forgedRequest.AddCookie(&cookie)
	if _, ok := f.readAttempt(forgedRequest); ok {
		t.Fatal("a forged cookie and matching public state changed the target session")
	}
	now = expires
	if _, ok := f.readAttempt(r); ok {
		t.Fatal("expired external authorization attempt accepted")
	}
}

// TestExternalHelperReturnIsBoundToStart ensures callback query parameters
// cannot add or suppress the destination selected before organizational login.
func TestExternalHelperReturnIsBoundToStart(t *testing.T) {
	f := externalLogin{
		login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}},
		now:   time.Now, stateKey: [32]byte{1},
		connector: func(context.Context) (identity.ConnectorIdentity, error) {
			return identity.ConnectorIdentity{ID: "company", Issuer: "https://issuer.test"}, nil
		},
	}
	for _, tc := range []struct {
		start, callback string
		want            bool
	}{
		{"?return=helper", "", true},
		{"", "&return=helper", false},
		{"?return=helper&return=local-mfa", "", false},
	} {
		w := httptest.NewRecorder()
		f.start(w, httptest.NewRequest("GET", "https://manage.test/auth/external"+tc.start, nil))
		location, err := url.Parse(w.Header().Get("Location"))
		if err != nil || location.Query().Has("return") {
			t.Fatalf("external login %q forwarded a return parameter or invalid URL", tc.start)
		}
		callback := httptest.NewRequest("GET", "https://manage.test/auth/callback?code=fixture&state="+url.QueryEscape(location.Query().Get("state"))+tc.callback, nil)
		callback.AddCookie(w.Result().Cookies()[0])
		attempt, ok := f.readAttempt(callback)
		if !ok || (attempt.destination == helperResume) != tc.want {
			t.Errorf("external login %q, callback %q: helper return = %v (valid %v), want %v", tc.start, tc.callback, (attempt.destination == helperResume), ok, tc.want)
		}
	}
}

// TestDraftCallbackIsolation verifies that a cancelled provider test returns
// to Settings without a Strict cookie, issuing a session or starting admission.
func TestDraftCallbackIsolation(t *testing.T) {
	now := time.Now().UTC()
	f := externalLogin{login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}, now: func() time.Time { return now }, stateKey: [32]byte{1}}
	testID := uuid.NewString()
	c := identity.ConnectorIdentity{ID: "company", DexID: "staged", Issuer: "https://issuer.test"}
	w := httptest.NewRecorder()
	location, _ := f.begin(w, c, "test-"+testID, "")
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://manage.test/auth/callback?error=access_denied&state="+url.QueryEscape(u.Query().Get("state")), nil)
	r.AddCookie(w.Result().Cookies()[0])
	w = httptest.NewRecorder()
	f.finish(w, r)
	if w.Code != 303 || w.Header().Get("Location") != "/settings/?section=external&test=1" {
		t.Fatalf("cancel returned %d at %s", w.Code, w.Header().Get("Location"))
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-shiftbox_session" {
			t.Fatal("test changed the local session")
		}
	}
}

// TestDraftReturnRequiresSignedPurposeAndUnambiguousResponse rejects mixed success/error callbacks
// and accepts provider cancellation only for a signed, unexpired test or renewal attempt.
func TestDraftReturnRequiresSignedPurposeAndUnambiguousResponse(t *testing.T) {
	f := externalLogin{login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}, now: time.Now, stateKey: [32]byte{4}}
	c := identity.ConnectorIdentity{ID: "company", DexID: "staged", Issuer: "https://issuer.test"}
	for _, tc := range []struct {
		purpose, response string
		valid             bool
	}{
		{"test-" + uuid.NewString(), "error=access_denied", true},
		{"test-" + uuid.NewString(), "code=accepted", true},
		{"test-" + uuid.NewString(), "code=accepted&error=access_denied", false},
		{"test-" + uuid.NewString(), "error=access_denied&error=oops", false},
		{"test-" + uuid.NewString(), "error=", false},
		{"test-invalid", "code=accepted", false},
		{uuid.NewString(), "error=access_denied", true},
		{"", "error=access_denied", false},
	} {
		w := httptest.NewRecorder()
		location, _ := f.begin(w, c, tc.purpose, "")
		u, err := url.Parse(location)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "https://manage.test/auth/callback?"+tc.response+"&state="+url.QueryEscape(u.Query().Get("state")), nil)
		r.AddCookie(w.Result().Cookies()[0])
		if _, valid := f.readAttempt(r); valid != tc.valid {
			t.Errorf("readAttempt(%q,%q) valid=%t, want %t", tc.purpose, tc.response, valid, tc.valid)
		}
	}
}

// TestDraftReturnProtectsLatestResult makes cancellation harmless to a newer test,
// a provider with another issuer, and results already claimed or completed.
func TestDraftReturnProtectsLatestResult(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	id := uuid.NewString()
	connector := identity.ConnectorIdentity{Kind: "oidc", ID: "company", DexID: "shiftbox-external-first", Issuer: "https://issuer.test"}
	for _, tc := range []struct {
		name         string
		alter        func(*draftAttempt)
		wantFinished bool
	}{
		{"current", func(*draftAttempt) {}, true},
		{"new attempt", func(p *draftAttempt) { p.id = uuid.NewString() }, false},
		{"different issuer", func(p *draftAttempt) { p.connector.Issuer = "https://second.test" }, false},
		{"different concrete connector", func(p *draftAttempt) { p.connector.DexID = "shiftbox-external-second" }, false},
		{"exchange in progress", func(p *draftAttempt) { p.processing = true }, false},
		{"expired result", func(p *draftAttempt) { p.expires = now }, false},
		{"completed result", func(p *draftAttempt) { p.finished, p.passed, p.account = true, true, "Original" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &draftAttempt{id: id, revision: 2, expires: now.Add(5 * time.Minute), connector: connector}
			tc.alter(p)
			wantPass, wantAccount := p.passed, p.account
			f := externalLogin{drafts: &externalConfiguration{pending: p}, login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}, now: func() time.Time { return now }, stateKey: [32]byte{1}}
			w := httptest.NewRecorder()
			location, _ := f.begin(w, connector, "test-"+id, "")
			u, err := url.Parse(location)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "https://manage.test/auth/callback?error=access_denied&state="+url.QueryEscape(u.Query().Get("state")), nil)
			r.AddCookie(w.Result().Cookies()[0])
			for range 2 {
				w = httptest.NewRecorder()
				f.finish(w, r)
				if w.Code != 303 || w.Header().Get("Location") != "/settings/?section=external&test=1" {
					t.Fatalf("draft return status/location = %d/%q, want Settings redirect", w.Code, w.Header().Get("Location"))
				}
				if p.finished != tc.wantFinished || p.passed != wantPass || p.account != wantAccount {
					t.Fatalf("draft result finished/pass/account = %t/%t/%q, want %t/%t/%q", p.finished, p.passed, p.account, tc.wantFinished, wantPass, wantAccount)
				}
			}
		})
	}
}

// TestLateDraftReturnPreservesNewAttempt lets a second tab finish its own provider test
// even when an old callback arrives carrying the newer tab's shared browser cookie.
func TestLateDraftReturnPreservesNewAttempt(t *testing.T) {
	f := externalLogin{login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}, now: time.Now}
	c := identity.ConnectorIdentity{ID: "company", DexID: "staged", Issuer: "https://issuer.test"}
	first, second := httptest.NewRecorder(), httptest.NewRecorder()
	location, _ := f.begin(first, c, "test-"+uuid.NewString(), "")
	f.begin(second, c, "test-"+uuid.NewString(), "")
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://manage.test/auth/callback?error=access_denied&state="+url.QueryEscape(u.Query().Get("state")), nil)
	r.AddCookie(second.Result().Cookies()[0])
	w := httptest.NewRecorder()
	f.finish(w, r)
	if w.Code != 401 {
		t.Errorf("late callback status=%d, want rejection", w.Code)
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == externalAttemptCookie {
			t.Fatal("late callback overwrote the newer browser attempt cookie")
		}
	}
}

// TestRenewalReturn restricts the signed return path to known management pages.
// A callback query cannot replace it with a different destination.
func TestRenewalReturn(t *testing.T) {
	f := externalLogin{login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}, now: time.Now, stateKey: [32]byte{1}}
	for _, tc := range []struct{ path, want string }{
		{"/workspaces/", "/workspaces/"}, {"/account/", "/account/"}, {"//foreign.test/", projectsHome},
		{"/auth/external", projectsHome}, {"/users/?review=link", projectsHome}, {"", projectsHome},
	} {
		w := httptest.NewRecorder()
		id := uuid.NewString()
		location, _ := f.begin(w, identity.ConnectorIdentity{ID: "company", Issuer: "https://issuer.test"}, id, tc.path)
		u, err := url.Parse(location)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "https://manage.test/auth/callback?code=fixture&return=/users/&state="+url.QueryEscape(u.Query().Get("state")), nil)
		r.AddCookie(w.Result().Cookies()[0])
		attempt, ok := f.readAttempt(r)
		if !ok || attempt.sessionID != id || attempt.destination != tc.want {
			t.Errorf("return %q got %q, valid=%v", tc.path, attempt.destination, ok)
		}
	}
}

// Rejected silent sign-in must return to the combined form without retrying or showing provider error details.
func TestSilentSignInRequiresInteraction(t *testing.T) {
	f := externalLogin{login: &SetupLogin{Config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://manage.test/dex/auth"}}}, now: time.Now}
	w := httptest.NewRecorder()
	location, _ := f.begin(w, identity.ConnectorIdentity{ID: "company", Issuer: "https://issuer.test"}, uuid.NewString(), "")
	u, _ := url.Parse(location)
	for reason, fragment := range map[string]string{"login_required": "#organization-login", "interaction_required": "#organization-login", "access_denied": "#organization-denied"} {
		r := httptest.NewRequest("GET", "https://manage.test/auth/callback?error="+reason+"&state="+url.QueryEscape(u.Query().Get("state")), nil)
		r.AddCookie(w.Result().Cookies()[0])
		result := httptest.NewRecorder()
		f.finish(result, r)
		if result.Code != 303 || result.Header().Get("Location") != "/auth/login"+fragment {
			t.Errorf("unexpected sign-in fallback for %s: %d", reason, result.Code)
		}
	}
}
