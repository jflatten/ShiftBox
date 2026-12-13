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

// TestHelperCredentialUsesCurrentSession checks credential separation, the
// external authorization deadline, and revocation through the browser session.
func TestHelperCredentialUsesCurrentSession(t *testing.T) {
	db, store, grants := grantFixture(t)
	ctx := t.Context()
	now := grants[0].GrantedAt
	session, browserToken, err := auth.NewSession(testsupport.ID(50), grants[0].SubjectUserID, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	reauthorized := now.Add(-3*time.Hour - 30*time.Minute)
	session.AuthMethod, session.BindingID, session.ExternalAuthorizedAt = "external", testsupport.ID(51), &reauthorized
	var helperToken string
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO installations(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,active_release,min_guest_release,created_at,updated_at,version)
			VALUES($1,'active','ShiftBox','sqlite','https://management.test','{workspace}.ide.test','{workspace}-{service}.preview.test','release','release',$2,$2,1)`,
			testsupport.ID(1), now.Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET credential_mode='external' WHERE id=$1`, session.UserID); err != nil {
			return err
		}
		if err := store.SaveSession(ctx, tx, session); err != nil {
			return err
		}
		token, deadline, err := store.IssueHelperCredential(ctx, tx, session.ID, now)
		if err != nil {
			return err
		}
		helperToken = token
		if want := session.ExpiresAt; !deadline.Equal(want) {
			t.Errorf("IssueHelperCredential deadline = %v, want %v", deadline, want)
		}
		if _, err := store.Principal(ctx, tx, helperToken); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("Principal(helper credential) = %v, want no browser session", err)
		}
		if _, _, err := store.HelperPrincipal(ctx, tx, browserToken, now); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("HelperPrincipal(browser token) = %v, want helper credential denial", err)
		}
		var digest string
		if err := tx.QueryRowContext(ctx, `SELECT credential_digest FROM helper_credentials WHERE approving_session_id=$1`, session.ID).Scan(&digest); err != nil {
			return err
		}
		if digest != auth.TokenDigest(helperToken) {
			t.Error("helper credential was not stored as a verifier digest")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		principal, deadline, err := store.HelperPrincipal(ctx, tx, helperToken, now.Add(time.Minute))
		if err != nil {
			return err
		}
		if principal.Session.ID != session.ID || principal.User.ID != session.UserID || !deadline.Equal(session.ExpiresAt) {
			t.Error("helper credential was not bound to the approving session and its deadline")
		}
		if _, _, err := store.HelperPrincipal(ctx, tx, helperToken, deadline); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("HelperPrincipal(at authorization deadline) = %v, want denial", err)
		}
		return store.RevokeSession(ctx, tx, session.ID, now.Add(2*time.Minute), "logout")
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, _, err := store.HelperPrincipal(ctx, tx, helperToken, now.Add(3*time.Minute)); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("HelperPrincipal(after logout) = %v, want denial", err)
		}
		if _, _, err := store.IssueHelperCredential(ctx, tx, session.ID, now.Add(3*time.Minute)); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("IssueHelperCredential(after logout) = %v, want denial", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A long browser session cannot grant an older Mac or Windows helper more than
// seven days, including credentials issued before the limit was introduced.
func TestLegacyHelperCredentialSevenDayLimit(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	now := f.at
	store := f.store
	var credential string
	expires := now.Add(7 * 24 * time.Hour)
	f.tx(t, func(tx *sql.Tx) error {
		longSession, _, err := auth.NewSession("legacy-long-session", f.user, "normal", now, 30*24*time.Hour)
		if err != nil {
			return err
		}
		if err := store.SaveSession(ctx, tx, longSession); err != nil {
			return err
		}
		var returned time.Time
		credential, returned, err = store.IssueHelperCredential(ctx, tx, longSession.ID, now)
		if err != nil {
			return err
		}
		if !returned.Equal(expires) {
			t.Errorf("legacy credential expires at %v, want %v", returned, expires)
		}
		// Model a previously issued token with a thirty-day deadline.
		_, err = tx.ExecContext(ctx, `UPDATE helper_credentials SET expires_at=$1 WHERE credential_digest=$2`, longSession.ExpiresAt.Format(time.RFC3339Nano), auth.TokenDigest(credential))
		return err
	})
	f.tx(t, func(tx *sql.Tx) error {
		_, deadline, err := store.HelperPrincipal(ctx, tx, credential, expires.Add(-time.Second))
		if err != nil || !deadline.Equal(expires) {
			t.Errorf("legacy relay deadline = %v, %v; want %v", deadline, err, expires)
		}
		if _, _, err := store.HelperPrincipal(ctx, tx, credential, expires); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("legacy access at seven days = %v, want denied", err)
		}
		return nil
	})
}

// TestLinkedLegacyHelperDeadline keeps the approving session's session deadline even when its owner has a local password.
func TestLinkedLegacyHelperDeadline(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	store := auth.NewStore(f.DB)
	err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		for _, tc := range []struct {
			s    auth.Session
			want time.Time
		}{{f.Local, f.Local.ExpiresAt}, {f.External, f.External.ExpiresAt}} {
			token, due, err := store.IssueHelperCredential(ctx, tx, tc.s.ID, f.Now)
			if err != nil {
				return err
			}
			if !due.Equal(tc.want) {
				t.Errorf("IssueHelperCredential(%s) deadline = %v, want %v", tc.s.ID, due, tc.want)
			}
			if _, _, err := store.HelperPrincipal(ctx, tx, token, tc.want); !errors.Is(err, auth.ErrHelperCredential) {
				t.Errorf("HelperPrincipal(%s, deadline) = %v, want expired", tc.s.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
