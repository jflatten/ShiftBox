package app

import (
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

// TestMFAActivationRevokesPasswordOnlyAccess checks durable grants, live connections and the guest tunnel during activation.
func TestMFAActivationRevokesPasswordOnlyAccess(t *testing.T) {
	db, admin, member, external, sessions, _, now := localAccessFixture(t)
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, "UPDATE sessions SET local_totp_verified=1 WHERE user_id=$1", admin); err != nil {
		t.Fatal(err)
	}
	closed := map[string]bool{}
	registry := &proxy.Registry{}
	for _, user := range []string{admin, member, external} {
		session := sessions[user].ID
		if _, err := db.ExecContext(ctx, `INSERT INTO origin_grants(id,token_digest,user_id,session_id,workspace_id,generation,service_key,origin,permission_basis,expires_at)
            VALUES($1,$2,$3,$1,'workspace',1,'ide','https://workspace.ide.test','workspace.connect_owner',$4)`, session, auth.TokenDigest(session), user, now.Add(time.Hour).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		if _, err := registry.Register(proxy.Scope{UserID: user, SessionID: session}, func() error { return nil }, func() error { closed[user] = true; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := registry.Register(proxy.Scope{UserID: member, WorkspaceID: "workspace"}, func() error { return nil }, func() error { closed["guest"] = true; return nil }); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		ids, err = revokePasswordOnlyLocalSessions(ctx, tx, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{sessions[member].ID}) {
		t.Fatalf("revoked sessions = %v, want only password-only member", ids)
	}
	if err := closeRevokedLocalSessions(ctx, registry, ids); err != nil {
		t.Fatal(err)
	}
	if !closed[member] || len(closed) != 1 {
		t.Errorf("closed connections = %v, want only password-only member", closed)
	}
	for user, s := range sessions {
		var revoked, grantRevoked bool
		if err := db.QueryRowContext(ctx, "SELECT s.revoked_at IS NOT NULL,g.revoked_at IS NOT NULL FROM sessions s JOIN origin_grants g ON g.session_id=s.id WHERE s.id=$1", s.ID).Scan(&revoked, &grantRevoked); err != nil {
			t.Fatal(err)
		}
		if revoked != (user == member) || revoked != grantRevoked {
			t.Errorf("revoked session/grant for %s = %t/%t, want %t", user, revoked, grantRevoked, user == member)
		}
	}
}
