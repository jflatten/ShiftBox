// Package linkedsession supplies two browser sessions belonging to one linked local administrator.
package linkedsession

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

type Fixture struct {
	DB                          *sql.DB
	User, Installation, Binding string
	Local, External             auth.Session
	LocalToken, ExternalToken   string
	Now, Authorized             time.Time
}

func New(t *testing.T) Fixture {
	t.Helper()
	ctx := t.Context()
	f := Fixture{User: testsupport.ID(2), Binding: testsupport.ID(3), Now: time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)}
	f.Authorized = f.Now.Add(-3*time.Hour - 55*time.Minute)
	db, installation, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "linked.db"), database.BootstrapSeed{
		ID: testsupport.ID(1), Organization: "ShiftBox", Origin: "https://management.test", IDEPattern: "{workspace}.ide.test",
		PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: f.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.DB, f.Installation = db, installation
	t.Cleanup(func() { db.Close() })
	f.Local, f.LocalToken, err = auth.NewSession(testsupport.ID(4), f.User, "normal", f.Now, 8*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.External, f.ExternalToken, err = auth.NewSession(testsupport.ID(5), f.User, "normal", f.Now, 8*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.External.AuthMethod, f.External.BindingID = "external", f.Binding
	f.External.ExternalAuthorizedAt = &f.Authorized
	store := auth.NewStore(db)
	err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE installations SET state='active',external_auth_interval_seconds=14400 WHERE id=$1", installation); err != nil {
			return err
		}
		user := auth.User{ID: f.User, PrimaryEmail: "linked@example.test", Role: "administrator", MembershipState: "active", CredentialMode: "local"}
		if _, err := store.CreateUser(ctx, tx, user, "test", f.Now); err != nil {
			return err
		}
		if err := store.BindIdentity(ctx, tx, auth.IdentityBinding{ID: f.Binding, UserID: f.User, Issuer: "https://issuer.test", Subject: "subject", ConnectorID: "company", EmailAtLink: user.PrimaryEmail, LinkedBy: f.User, LinkedAt: f.Now}); err != nil {
			return err
		}
		for _, s := range []auth.Session{f.Local, f.External} {
			if err := store.SaveSession(ctx, tx, s); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed linked local and external sessions: %v", err)
	}
	return f
}
