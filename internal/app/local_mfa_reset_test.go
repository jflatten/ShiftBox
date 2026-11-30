package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

type resetFactorFixture func(context.Context, string) error

func (f resetFactorFixture) ResetLocalAuthenticator(ctx context.Context, id string) error {
	return f(ctx, id)
}

// TestResetLocalAuthenticator exercises authorization, an interrupted native reset and a safe administrator retry.
func TestResetLocalAuthenticator(t *testing.T) {
	db, admin, member, external, sessions, tokens, now := localAccessFixture(t)
	ctx := t.Context()
	registry := &proxy.Registry{}
	closed := false
	if _, err := registry.Register(proxy.Scope{UserID: member, SessionID: sessions[member].ID}, func() error { return nil }, func() error { closed = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register(proxy.Scope{UserID: member, WorkspaceID: "workspace"}, func() error { return nil }, func() error { t.Fatal("guest tunnel disconnected"); return nil }); err != nil {
		t.Fatal(err)
	}
	calls := 0
	dex := resetFactorFixture(func(ctx context.Context, id string) error {
		calls++
		var pending, revoked bool
		if err := db.QueryRowContext(ctx, "SELECT u.mfa_reset_pending,s.revoked_at IS NOT NULL FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.id=$1", member).Scan(&pending, &revoked); err != nil {
			t.Fatal(err)
		}
		if id != member || !pending || !revoked || !closed {
			t.Fatal("native reset called before durable reset and revocation")
		}
		if calls == 1 {
			return errors.New("transient")
		}
		return nil
	})
	const origin = "https://management.test"
	handler := resetAuthenticatorHandler(db, origin, registry, dex, func() time.Time { return now }, &sync.Mutex{})
	send := func(actor, target string, version int, status int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, origin+"/api/v1/admin/users/"+target+"/authenticator-reset", nil)
		r.SetPathValue("userId", target)
		r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: tokens[actor]})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(tokens[actor]))
		r.Header.Set("If-Match", strconv.Quote(strconv.Itoa(version)))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("reset status %d: %s, want %d", w.Code, w.Body, status)
		}
	}
	send(member, admin, 1, 403)
	send(admin, admin, 1, 409)
	send(admin, external, 1, 409)
	send(admin, member, 2, 412)
	send(admin, member, 1, 503)
	send(admin, member, 1, 412)
	send(admin, member, 2, 204)
	send(admin, member, 2, 412)
	var forced, pending bool
	var cutoff string
	var started, failed, allowed int
	if err := db.QueryRowContext(ctx, `SELECT must_change_password,mfa_reset_pending,mfa_reset_at,
		(SELECT count(*) FROM audit_events WHERE action='user.reset_authenticator' AND outcome='started' AND actor_id=$2),
		(SELECT count(*) FROM audit_events WHERE action='user.reset_authenticator' AND outcome='failed' AND resource_id=$1),
		(SELECT count(*) FROM audit_events WHERE action='user.reset_authenticator' AND outcome='allowed' AND resource_id=$1) FROM users WHERE id=$1`, member, admin).Scan(&forced, &pending, &cutoff, &started, &failed, &allowed); err != nil {
		t.Fatal(err)
	}
	if forced || pending || cutoff != now.UTC().Format(time.RFC3339Nano) || started != 1 || failed != 1 || allowed != 1 || calls != 2 {
		t.Fatalf("reset state forced=%t pending=%t cutoff=%s started=%d failed=%d allowed=%d calls=%d", forced, pending, cutoff, started, failed, allowed, calls)
	}
}
