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

// TestLastLocalAdminConcurrentChanges makes two independent protected changes
// compete for the same recovery administrator while an external admin exists.
func TestLastLocalAdminConcurrentChanges(t *testing.T) {
	for _, change := range []struct{ name, update string }{
		{"demotion", "role='member'"},
		{"disablement", "membership_state='disabled'"},
		{"password reset", "must_change_password=1"},
		{"authenticator reset", "mfa_reset_pending=1"},
	} {
		t.Run(change.name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC()
			db, _, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "local-admin.db"), database.BootstrapSeed{
				ID: uuid.NewString(), Organization: "Recovery", Origin: "https://management.test", IDEPattern: "{workspace}.ide.test", PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: now,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			local := []string{uuid.NewString(), uuid.NewString()}
			err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, "UPDATE installations SET state='active',local_mfa_mode='off'"); err != nil {
					return err
				}
				for _, id := range append(local, uuid.NewString()) {
					mode := "local"
					if id != local[0] && id != local[1] {
						mode = "external"
					}
					if _, err := auth.NewStore(db).CreateUser(ctx, tx, auth.User{ID: id, PrimaryEmail: id + "@example.org", CredentialMode: mode, MembershipState: "active", Role: "administrator"}, "setup", now); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			type result struct {
				changed bool
				err     error
			}
			results := make(chan result, 2)
			start := make(chan struct{})
			for _, id := range local {
				go func() {
					<-start
					changed := false
					err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
						if _, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE singleton=1"); err != nil {
							return err
						}
						ok, err := auth.HasLocalAdministrator(ctx, tx, id)
						if err != nil || !ok {
							return err
						}
						_, err = tx.ExecContext(ctx, "UPDATE users SET "+change.update+" WHERE id=$1", id)
						changed = err == nil
						return err
					})
					results <- result{changed, err}
				}()
			}
			close(start)
			count := 0
			for range local {
				res := <-results
				if res.err != nil {
					t.Fatal(res.err)
				}
				if res.changed {
					count++
				}
			}
			if count != 1 {
				t.Errorf("concurrent %s changed %d local administrators, want exactly one", change.name, count)
			}
		})
	}
}
