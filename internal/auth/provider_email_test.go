package auth_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
)

// TestProviderEmail keeps local logins strict even when a tenant guest has no address.
func TestProviderEmail(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	db, _, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "local-admin.db"), database.BootstrapSeed{
		ID: uuid.NewString(), Organization: "Recovery", Origin: "https://management.test", IDEPattern: "{workspace}.ide.test", PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
		store := auth.NewStore(db)
		u := auth.User{ID: uuid.NewString(), Role: "member", MembershipState: "pending", CredentialMode: "local", IdentityProvider: "microsoft"}
		if _, err := store.CreateUser(ctx, tx, u, "fixture", now); err == nil {
			t.Fatal("local account without an email")
		}
		u.CredentialMode = "external"
		if _, err := store.CreateUser(ctx, tx, u, "fixture", now); err != nil {
			return err
		}
		got, err := store.User(ctx, tx, u.ID)
		if err == nil && (got.PrimaryEmail != "" || got.IdentityProvider != "microsoft") {
			t.Fatal("tenant guest profile lost")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
