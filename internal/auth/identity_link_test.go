package auth_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"github.com/jflatten/ShiftBox/internal/testutil/linkedsession"
)

type linkReviewFixture struct {
	linkedsession.Fixture
	review                            auth.IdentityLink
	binding, targetSession, workspace string
}

func newLinkReview(t *testing.T) linkReviewFixture {
	t.Helper()
	f := linkReviewFixture{Fixture: linkedsession.New(t), binding: testsupport.ID(10), targetSession: testsupport.ID(11), workspace: testsupport.ID(12)}
	f.review.PendingID, f.review.TargetID = testsupport.ID(6), testsupport.ID(7)
	f.review.PendingVersion, f.review.TargetVersion = 1, 1
	store := auth.NewStore(f.DB)
	ctx := t.Context()
	err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://new.test','new','broker')", f.Installation); err != nil {
			return err
		}
		for _, u := range []auth.User{
			{ID: f.review.PendingID, PrimaryEmail: "same@example.test", Role: "member", MembershipState: "pending", CredentialMode: "external"},
			{ID: f.review.TargetID, PrimaryEmail: "same@example.test", Role: "member", MembershipState: "active", CredentialMode: "local"},
		} {
			if _, err := store.CreateUser(ctx, tx, u, "fixture", f.Now); err != nil {
				return err
			}
		}
		for _, b := range []auth.IdentityBinding{
			{ID: f.binding, UserID: f.review.PendingID, Issuer: "https://new.test", ConnectorID: "new", Subject: "new-subject"},
			{ID: testsupport.ID(8), UserID: f.review.TargetID, Issuer: "https://old.test", ConnectorID: "old", Subject: "old-subject"},
		} {
			b.EmailAtLink, b.LinkedBy, b.LinkedAt = "same@example.test", f.User, f.Now
			if err := store.BindIdentity(ctx, tx, b); err != nil {
				return err
			}
		}
		s, _, err := auth.NewSession(f.targetSession, f.review.TargetID, "normal", f.Now, time.Hour)
		if err != nil {
			return err
		}
		if err := store.SaveSession(ctx, tx, s); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET local_totp_verified=1 WHERE id=$1", s.ID); err != nil {
			return err
		}
		if err := store.Grant(ctx, tx, auth.ResourceGrant{ID: testsupport.ID(9), SubjectUserID: f.review.TargetID, ResourceType: "workspace", ResourceID: f.workspace, Action: "workspace.connect_admin", GrantedBy: f.User, GrantedAt: f.Now}); err != nil {
			return err
		}
		f.review.Actor, err = store.Principal(ctx, tx, f.LocalToken)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f linkReviewFixture) link(t *testing.T, in auth.IdentityLink) error {
	t.Helper()
	return database.Transaction(t.Context(), f.DB, func(tx *sql.Tx) error { return auth.LinkPendingIdentity(t.Context(), tx, in, f.Now) })
}

// TestLinkPendingIdentityAtomicallyPreservesLocalAccount rolls back a completed transfer,
// then commits it and verifies ownership, permissions, the old binding, local MFA, and the audit.
func TestLinkPendingIdentityAtomicallyPreservesLocalAccount(t *testing.T) {
	f := newLinkReview(t)
	ctx := t.Context()
	injected := errors.New("post-link write failed")
	err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		if err := auth.LinkPendingIdentity(ctx, tx, f.review, f.Now); err != nil {
			return err
		}
		return injected
	})
	if !errors.Is(err, injected) {
		t.Fatalf("rollback after link=%v, want injected failure", err)
	}
	var owner, state string
	read := func(wantOwner, wantState string) {
		t.Helper()
		if err := f.DB.QueryRowContext(ctx, "SELECT b.user_id,u.membership_state FROM identity_bindings b JOIN users u ON u.id=$1 WHERE b.id=$2", f.review.PendingID, f.binding).Scan(&owner, &state); err != nil {
			t.Fatal(err)
		}
		if owner != wantOwner || state != wantState {
			t.Fatalf("binding owner / placeholder state=%q/%q, want %q/%q", owner, state, wantOwner, wantState)
		}
	}
	read(f.review.PendingID, "pending")
	if err := f.link(t, f.review); err != nil {
		t.Fatal(err)
	}
	read(f.review.TargetID, "disabled")
	if err := f.link(t, f.review); err == nil {
		t.Fatal("second review transferred an admitted identity")
	}
	var totp, grants, bindings, audits int
	if err := f.DB.QueryRowContext(ctx, `SELECT local_totp_verified,
		(SELECT count(*) FROM resource_grants WHERE subject_user_id=$1 AND resource_id=$2 AND revoked_at IS NULL),
		(SELECT count(*) FROM identity_bindings WHERE user_id=$1),
		(SELECT count(*) FROM audit_events WHERE actor_id=$3 AND resource_id=$1 AND action='user.link_identity')
		FROM sessions WHERE id=$4 AND auth_method='local' AND revoked_at IS NULL`, f.review.TargetID, f.workspace, f.User, f.targetSession).Scan(&totp, &grants, &bindings, &audits); err != nil {
		t.Fatal(err)
	}
	if totp != 1 || grants != 1 || bindings != 2 || audits != 1 {
		t.Errorf("TOTP/grants/bindings/link audit = %d/%d/%d/%d, want 1/1/2/1", totp, grants, bindings, audits)
	}
}

// TestLinkReviewRejectsStaleOrConflictingAuthority rechecks target role/version, reviewer,
// local proof, active provider and unique ownership before transferring the binding.
func TestLinkReviewRejectsStaleOrConflictingAuthority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, *linkReviewFixture)
		want   error
	}{
		{"stale target", func(_ *testing.T, f *linkReviewFixture) { f.review.TargetVersion++ }, auth.ErrIdentityLinkStale},
		{"stale request", func(_ *testing.T, f *linkReviewFixture) { f.review.PendingVersion++ }, auth.ErrIdentityLinkStale},
		{"provider retired", func(t *testing.T, f *linkReviewFixture) {
			if _, err := f.DB.Exec("DELETE FROM external_connector"); err != nil {
				t.Fatal(err)
			}
		}, auth.ErrIdentityLinkConflict},
		{"self placeholder", func(_ *testing.T, f *linkReviewFixture) { f.review.TargetID = f.review.PendingID }, auth.ErrIdentityLinkConflict},
		{"demoted reviewer", func(t *testing.T, f *linkReviewFixture) {
			if _, err := f.DB.Exec("UPDATE users SET role='member' WHERE id=$1", f.User); err != nil {
				t.Fatal(err)
			}
		}, auth.ErrIdentityLinkForbidden},
		{"administrator without proof", func(t *testing.T, f *linkReviewFixture) {
			if _, err := f.DB.Exec("UPDATE users SET role='administrator' WHERE id=$1", f.review.TargetID); err != nil {
				t.Fatal(err)
			}
		}, auth.ErrIdentityLinkForbidden},
		{"existing authority", func(t *testing.T, f *linkReviewFixture) {
			if _, err := f.DB.Exec("UPDATE identity_bindings SET issuer='https://new.test',connector_id='new' WHERE user_id=$1", f.review.TargetID); err != nil {
				t.Fatal(err)
			}
		}, auth.ErrIdentityLinkConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLinkReview(t)
			tc.mutate(t, &f)
			if err := f.link(t, f.review); !errors.Is(err, tc.want) {
				t.Errorf("LinkPendingIdentity(%s) = %v, want %v", tc.name, err, tc.want)
			}
		})
	}
}

// TestAdministratorTargetLinkRequiresLocalSession binds elevated review to a local
// session even when the actor also owns a valid organizational administrator session.
func TestAdministratorTargetLinkRequiresLocalSession(t *testing.T) {
	f := newLinkReview(t)
	ctx := t.Context()
	if _, err := f.DB.ExecContext(ctx, "UPDATE users SET role='administrator' WHERE id=$1", f.review.TargetID); err != nil {
		t.Fatal(err)
	}
	in := f.review
	in.LocalProof = true
	if err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		var err error
		in.Actor, err = auth.NewStore(f.DB).Principal(ctx, tx, f.ExternalToken)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.link(t, in); !errors.Is(err, auth.ErrIdentityLinkForbidden) {
		t.Fatalf("external administrator link with unrelated local proof=%v, want denied", err)
	}
	in.Actor = f.review.Actor
	if err := f.link(t, in); err != nil {
		t.Fatalf("local administrator link after proof=%v, want success", err)
	}
}
