package web_test

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

// A Mac renews after browser sign-out. A new browser session can list and revoke
// its own device, and revocation immediately denies both kinds of credentials.
func TestDurableHelperLifecycle(t *testing.T) {
	db, now := readySSHWorkspace(t)
	const origin = "https://management.test"
	registry := &proxy.Registry{}
	api := web.NewWorkspaceSSHAPI(db, registry, nil, nil, func() time.Time { return now }, origin, nil)
	browser := func(id, user string) string {
		t.Helper()
		sess, token, err := auth.NewSession(id, user, "normal", now, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error { return auth.NewStore(db).SaveSession(t.Context(), tx, sess) }); err != nil {
			t.Fatal(err)
		}
		return token
	}
	request := func(method, path, cookie, csrf, bearer string, body any, want int) []byte {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, origin+"/api/v1"+path, bytes.NewReader(data))
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: cookie})
			req.Header.Set("Origin", origin)
			req.Header.Set("X-CSRF-Token", csrf)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s = %d, want %d", method, path, rec.Code, want)
		}
		return rec.Body.Bytes()
	}
	first := browser("first-browser", "user")
	const callback = "com.shiftbox.local-helper://pairing/callback"
	const state = "012345678901234567890123456789"
	verifier := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(verifier))
	form := map[string]any{"pairingVersion": 4, "state": state, "challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "redirectUri": callback, "deviceName": "Studio Mac"}
	var approve struct{ CallbackURL string }
	if err := json.Unmarshal(request("POST", "/ssh/helper/approve", first, auth.CSRFToken(first), "", form, 200), &approve); err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(approve.CallbackURL)
	if err != nil {
		t.Fatal(err)
	}
	var issued, renewed struct{ Credential, RefreshToken, DeviceID string }
	exchange := map[string]string{"state": state, "code": redirect.Query().Get("code"), "verifier": verifier, "redirectUri": callback}
	if err := json.Unmarshal(request("POST", "/ssh/helper/exchange", "", "", "", exchange, 200), &issued); err != nil || issued.DeviceID == "" || issued.RefreshToken == "" {
		t.Fatal("durable exchange did not issue a device and refresh credential")
	}
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		return auth.NewStore(db).RevokeSession(t.Context(), tx, "first-browser", now, "logout")
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	next := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{91}, 32))
	refresh := map[string]string{"refreshToken": issued.RefreshToken, "nextRefreshToken": next}
	if err := json.Unmarshal(request("POST", "/ssh/helper/refresh", "", "", "", refresh, 200), &renewed); err != nil || renewed.DeviceID != issued.DeviceID || renewed.RefreshToken != next {
		t.Fatal("renewal did not retain the device and rotate its credential")
	}
	request("GET", "/ssh/workspaces", "", "", renewed.Credential, nil, 200)
	owner := browser("second-browser", "user")
	other := browser("other-browser", "ssh-admin")
	const list = "/account/paired-helpers"
	device := list + "/" + issued.DeviceID
	if bytes.Contains(request("GET", list, other, "", "", nil, 200), []byte("Studio Mac")) {
		t.Fatal("another account could see the device")
	}
	request("DELETE", device, other, auth.CSRFToken(other), "", nil, 404)
	if !bytes.Contains(request("GET", list, owner, "", "", nil, 200), []byte(`"name":"Studio Mac"`)) {
		t.Fatal("owner could not see the paired Mac")
	}
	request("DELETE", device, owner, "wrong", "", nil, 403)
	closed := false
	unregister, err := registry.Register(proxy.Scope{UserID: "user", SessionID: issued.DeviceID}, func() error { return nil }, func() error { closed = true; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()
	request("DELETE", device, owner, auth.CSRFToken(owner), "", nil, 204)
	if !closed {
		t.Fatal("revoking the device left its active connection open")
	}
	if bytes.Contains(request("GET", list, owner, "", "", nil, 200), []byte(issued.DeviceID)) {
		t.Fatal("revoked device reappeared after reload")
	}
	request("GET", "/ssh/workspaces", "", "", renewed.Credential, nil, 401)
	request("POST", "/ssh/helper/refresh", "", "", "", refresh, 401)
}

// At the exact seven-day boundary, waking helpers receive an actionable expiry
// response. They cannot obtain any workspace authority by retrying the refresh.
func TestHelperRefreshRequiresPairingAfterSevenDays(t *testing.T) {
	db, issuedAt := readySSHWorkspace(t)
	ctx := t.Context()
	session, _, err := auth.NewSession("approval", "user", "normal", issuedAt, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var tokens auth.HelperTokens
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		store := auth.NewStore(db)
		if err := store.SaveSession(ctx, tx, session); err != nil {
			return err
		}
		var err error
		tokens, err = store.IssueHelperDevice(ctx, tx, session.ID, "Returning Mac", issuedAt)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	const origin = "https://management.test"
	api := web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, nil, func() time.Time { return issuedAt.Add(7 * 24 * time.Hour) }, origin, nil)
	next := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{65}, 32))
	body, err := json.Marshal(map[string]string{"refreshToken": tokens.RefreshToken, "nextRefreshToken": next})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, origin+"/api/v1/ssh/helper/refresh", bytes.NewReader(body))
	res := httptest.NewRecorder()
	api.ServeHTTP(res, req)
	var problem web.Problem
	if err := json.Unmarshal(res.Body.Bytes(), &problem); err != nil || res.Code != 401 || problem.Code != "helper.pairing_expired" {
		t.Fatalf("refresh at seven days = HTTP %d, code %q, %v; want 401 helper.pairing_expired", res.Code, problem.Code, err)
	}
}
