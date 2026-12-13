package contract_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// TestExternalIdentityLinkContract checks that review consumes exactly one pending
// identity and that role changes and administrator targets require a fresh decision.
func TestExternalIdentityLinkContract(t *testing.T) {
	f := newRecoveryContract(t)
	pending, member, admin := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, user := range []struct{ id, role, state, mode string }{
		{pending, "member", "pending", "external"}, {member, "member", "active", "local"}, {admin, "administrator", "active", "local"},
	} {
		if _, err := f.db.Exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
			VALUES($1,'shared@example.test',$2,$3,$4,'owner','now','now',1)`, user.id, user.role, user.state, user.mode); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO identity_bindings(id,user_id,issuer,subject,connector_id,linked_by,linked_at)
		VALUES('incoming',$1,'https://fixture.test','same-subject','org','owner','now')`, pending); err != nil {
		t.Fatal(err)
	}
	link := func(target string, pendingVersion, targetVersion int, proof string, want int) {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"targetId": target, "targetVersion": targetVersion, "changeId": proof})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.mutate(t, "linkExternalIdentity", pending, string(payload), pendingVersion); got != want {
			t.Errorf("link to %s at versions %d/%d with proof=%t returned %d, want %d", target, pendingVersion, targetVersion, proof != "", got, want)
		}
	}
	link(member, 1, 1, "", 403)
	if _, err := f.db.Exec("UPDATE users SET role='administrator' WHERE id='member'"); err != nil {
		t.Fatal(err)
	}
	link(member, 2, 1, "", 412)
	link(member, 1, 2, "", 412)
	link(admin, 1, 1, "", 409)
	link(admin, 1, 1, "expired-or-replayed", 409)
	if _, err := f.db.Exec("UPDATE users SET membership_state='disabled' WHERE id=$1", member); err != nil {
		t.Fatal(err)
	}
	link(member, 1, 1, "", 409)
	if _, err := f.db.Exec("UPDATE users SET membership_state='active' WHERE id=$1", member); err != nil {
		t.Fatal(err)
	}
	link(member, 1, 1, "", 204)
	payload, err := json.Marshal(map[string]any{"targetId": admin, "targetVersion": 1, "changeId": "replayed"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.mutate(t, "linkExternalIdentity", pending, string(payload), 1); got != 409 && got != 412 {
		t.Errorf("resolved request returned %d, want conflict", got)
	}
	var owner string
	if err := f.db.QueryRow("SELECT user_id FROM identity_bindings WHERE id='incoming'").Scan(&owner); err != nil || owner != member {
		t.Errorf("linked account=%q,%v; want selected member", owner, err)
	}
}
