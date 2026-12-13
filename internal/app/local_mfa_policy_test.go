package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testutil/linkedsession"
	"golang.org/x/oauth2"
)

const localMFATestOrigin = "https://management.test"

func localMFATestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	db, id, err := database.OpenBootstrap(t.Context(), filepath.Join(t.TempDir(), "mfa.db"), database.BootstrapSeed{
		ID: uuid.NewString(), Organization: "ShiftBox", Origin: localMFATestOrigin, IDEPattern: "{workspace}.ide.test", PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec("UPDATE installations SET state='active' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	return db, id
}

// TestLocalMFAPolicyChange checks same-session proof and atomic activation, then
// disables and reactivates using the existing account without resetting Dex.
func TestLocalMFAPolicyChange(t *testing.T) {
	db, id := localMFATestDB(t)
	now := time.Now().UTC()
	totp := &SetupLogin{Config: oauth2.Config{ClientID: "totp", Endpoint: oauth2.Endpoint{AuthURL: localMFATestOrigin + "/dex/auth"}}}
	service := newLocalMFA(db, id, &SetupLogin{TOTP: totp}, func() time.Time { return now }, uuid.NewString)
	user := auth.User{ID: uuid.NewString(), PrimaryEmail: "local@example.test", Role: "administrator", CredentialMode: "local", MembershipState: "active"}
	store := auth.NewStore(db)
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error { _, err := store.CreateUser(t.Context(), tx, user, "test", now); return err }); err != nil {
		t.Fatal(err)
	}
	signIn := func() string {
		t.Helper()
		s, token, err := auth.NewSession(uuid.NewString(), user.ID, "normal", now, time.Hour)
		if err == nil {
			err = database.Transaction(t.Context(), db, func(tx *sql.Tx) error { return store.SaveSession(t.Context(), tx, s) })
		}
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	first, other := signIn(), signIn()
	handlers := service.handlers(t.Context(), localMFATestOrigin, &proxy.Registry{})
	send := func(operation, token, body string, version int, want int) map[string]any {
		t.Helper()
		h := handlers[operation]
		r := httptest.NewRequest(h.Route.Method, localMFATestOrigin+"/api/v1"+h.Route.Path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		r.Header.Set("Origin", localMFATestOrigin)
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		r.Header.Set("If-Match", strconv.Quote(strconv.Itoa(version)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s status = %d, want %d: %s", operation, w.Code, want, w.Body.String())
		}
		var result map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	token := first
	for i, mode := range []string{"required", "off", "required"} {
		begin := send("beginLocalMFAChange", token, `{"mode":"`+mode+`"}`, i+1, 200)
		change := begin["changeId"].(string)
		body := `{"changeId":"` + change + `"}`
		send("confirmLocalMFAChange", token, body, i+1, 409)
		// Stand in for the completed native token exchange, retaining all the actor checks.
		if service.verifyChange(change, "someone-else", token) {
			t.Fatal("accepted wrong local subject")
		}
		if !service.verifyChange(change, user.ID, token) {
			t.Fatal("valid administrator proof refused")
		}
		if i == 0 {
			send("confirmLocalMFAChange", other, body, i+1, 409)
		}
		res := send("confirmLocalMFAChange", token, body, i+1, 200)
		if res["mode"] != mode || res["version"] != float64(i+2) {
			t.Fatalf("saved state = %v, want %s at version %d", res, mode, i+2)
		}
		if mode == "required" {
			token = signIn()
		}
		send("confirmLocalMFAChange", token, body, i+1, 412)
		// A fresh service has no pending attempts and must recover the saved policy from storage.
		service = newLocalMFA(db, id, service.login, func() time.Time { return now }, uuid.NewString)
		handlers = service.handlers(t.Context(), localMFATestOrigin, &proxy.Registry{})
		saved := send("getLocalMFAPolicy", token, "", i+2, 200)
		if saved["mode"] != mode || saved["version"] != float64(i+2) {
			t.Fatalf("saved policy after service recreation = %v", saved)
		}
		var count int
		if err := db.QueryRow("SELECT count(*) FROM audit_events WHERE action='settings.local_mfa.update' AND actor_id=$1 AND resource_id=$2 AND outcome='allowed'", user.ID, id).Scan(&count); err != nil || count != i+1 {
			t.Fatalf("audited changes %d, want %d (%v)", count, i+1, err)
		}
	}
}

// TestLocalMFASessionAdmission verifies that only the current client and an
// attempt created after a completed reset can establish ordinary local access.
func TestLocalMFASessionAdmission(t *testing.T) {
	db, id := localMFATestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	start := now.Add(-time.Minute)
	user := auth.User{ID: uuid.NewString(), PrimaryEmail: "member@example.test", Role: "member", CredentialMode: "local", MembershipState: "active"}
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error { _, err := auth.NewStore(db).CreateUser(ctx, tx, user, "test", now); return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE installations SET local_mfa_mode='required'"); err != nil {
		t.Fatal(err)
	}
	issue := func(totp bool, started time.Time) error {
		_, _, err := issueControllerSession(ctx, db, id, user.ID, now, uuid.NewString, localLoginProof{totp: totp, started: started})
		return err
	}
	if issue(false, start) == nil {
		t.Fatal("password-only callback admitted while Required")
	}
	if err := issue(true, start); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE users SET mfa_reset_pending=1 WHERE id=$1", user.ID); err != nil {
		t.Fatal(err)
	}
	if issue(true, start) == nil {
		t.Fatal("pending reset admitted callback")
	}
	cutoff := start.Add(time.Second)
	if _, err := db.ExecContext(ctx, "UPDATE users SET mfa_reset_pending=0,mfa_reset_at=$1 WHERE id=$2", cutoff.Format(time.RFC3339Nano), user.ID); err != nil {
		t.Fatal(err)
	}
	if issue(true, start) == nil {
		t.Fatal("callback predating reset admitted")
	}
	if err := issue(true, now); err != nil {
		t.Fatalf("fresh login after reset: %v", err)
	}
	var verified, total int
	if err := db.QueryRowContext(ctx, "SELECT SUM(local_totp_verified),count(*) FROM sessions WHERE user_id=$1", user.ID).Scan(&verified, &total); err != nil || verified != 2 || total != 2 {
		t.Fatalf("verified sessions %d/%d (%v), want 2/2", verified, total, err)
	}
}

// TestLinkedExternalSessionCannotChangeLocalMFA keeps policy changes tied to a local administrator sign-in.
func TestLinkedExternalSessionCannotChangeLocalMFA(t *testing.T) {
	f := linkedsession.New(t)
	service := newLocalMFA(f.DB, f.Installation, &SetupLogin{}, func() time.Time { return f.Now }, uuid.NewString)
	handlers := service.handlers(t.Context(), localMFATestOrigin, &proxy.Registry{})
	for _, tc := range []struct {
		token     string
		canChange bool
	}{{f.LocalToken, true}, {f.ExternalToken, false}} {
		h := handlers["getLocalMFAPolicy"]
		r := httptest.NewRequest(http.MethodGet, localMFATestOrigin+"/api/v1"+h.Route.Path, nil)
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: tc.token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var policy localMFAPolicy
		if err := json.Unmarshal(w.Body.Bytes(), &policy); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || policy.CanChange != tc.canChange {
			t.Errorf("getLocalMFAPolicy(local=%t) = %d/%t, want 200/%t", tc.canChange, w.Code, policy.CanChange, tc.canChange)
		}
	}
	h := handlers["beginLocalMFAChange"]
	r := httptest.NewRequest(http.MethodPost, localMFATestOrigin+"/api/v1"+h.Route.Path, strings.NewReader(`{"mode":"required"}`))
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: f.ExternalToken})
	r.Header.Set("Origin", localMFATestOrigin)
	r.Header.Set("X-CSRF-Token", auth.CSRFToken(f.ExternalToken))
	r.Header.Set("If-Match", "\"1\"")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("beginLocalMFAChange(external) = %d, want 403", w.Code)
	}
}
