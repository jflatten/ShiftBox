package auth_test

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"github.com/jflatten/ShiftBox/internal/testutil/linkedsession"
)

type deviceFixture struct {
	db            *sql.DB
	store         *auth.Store
	at            time.Time
	user, session string
	tokens        auth.HelperTokens
}

func pairedDevice(t *testing.T) deviceFixture {
	t.Helper()
	db, store, grants := grantFixture(t)
	f := deviceFixture{db: db, store: store, at: grants[0].GrantedAt, user: grants[0].SubjectUserID, session: testsupport.ID(50)}
	return f.pair(t, "sqlite")
}

func (f deviceFixture) pair(t *testing.T, profile string) deviceFixture {
	t.Helper()
	f.tx(t, func(tx *sql.Tx) error {
		ctx := t.Context()
		_, err := tx.ExecContext(ctx, `INSERT INTO installations(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,active_release,min_guest_release,created_at,updated_at,version) VALUES($1,'active','ShiftBox',$3,'https://management.test','{workspace}.ide.test','{workspace}-{service}.preview.test','release','release',$2,$2,1) ON CONFLICT(id) DO NOTHING`, testsupport.ID(1), f.at.Format(time.RFC3339Nano), profile)
		if err != nil {
			return err
		}
		s, _, err := auth.NewSession(f.session, f.user, "normal", f.at, time.Minute)
		if err != nil {
			return err
		}
		if err = f.store.SaveSession(ctx, tx, s); err != nil {
			return err
		}
		f.tokens, err = f.store.IssueHelperDevice(ctx, tx, s.ID, "My Mac", f.at)
		return err
	})
	return f
}

func (f deviceFixture) tx(t *testing.T, fn func(*sql.Tx) error) {
	t.Helper()
	if err := database.Transaction(t.Context(), f.db, fn); err != nil {
		t.Fatal(err)
	}
}

func nextToken(b byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

// Closing the browser and expiring the access token leave device refresh authority intact.
func TestHelperDeviceRotatesAfterLogout(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	now := f.at.Add(time.Hour)
	next := nextToken(1)
	f.tx(t, func(tx *sql.Tx) error {
		if err := f.store.RevokeSession(ctx, tx, f.session, f.at, "logout"); err != nil {
			return err
		}
		if _, _, err := f.store.HelperPrincipal(ctx, tx, f.tokens.Credential, now); !errors.Is(err, auth.ErrHelperCredential) {
			t.Fatal("expired helper token accepted", err)
		}
		a, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, now)
		if err != nil {
			return err
		}
		retry, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, now.Add(time.Second))
		if err != nil {
			return err
		}
		if a.Credential != retry.Credential || retry.RefreshToken != next || !retry.ExpiresAt.Equal(a.ExpiresAt) {
			t.Error("retry of lost rotation response changed credential or deadline")
		}
		for _, token := range []string{a.Credential, next} {
			if _, err := f.store.Principal(ctx, tx, token); !errors.Is(err, sql.ErrNoRows) {
				t.Error("helper secret resolved as browser cookie", err)
			}
		}
		p, deadline, err := f.store.HelperPrincipal(ctx, tx, a.Credential, now)
		if err != nil || p.Session.ID != f.tokens.DeviceID || !deadline.After(a.ExpiresAt) {
			t.Error("durable device relay principal or deadline invalid", err)
		}
		if _, _, err := f.store.HelperPrincipal(ctx, tx, next, now); !errors.Is(err, auth.ErrHelperCredential) {
			t.Error("refresh token accepted for workspace access", err)
		}
		return nil
	})
}

// Replaying a spent token with a different successor revokes the entire family across transactions.
func TestHelperDeviceReplayRevokesFamily(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	var latest auth.HelperTokens
	f.tx(t, func(tx *sql.Tx) error {
		var err error
		latest, err = f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, nextToken(1), f.at)
		return err
	})
	f.tx(t, func(tx *sql.Tx) error {
		r, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, nextToken(2), f.at)
		if !errors.Is(err, auth.ErrHelperReplay) || r.DeviceID != f.tokens.DeviceID {
			t.Error("replay did not identify revoked family", err)
		}
		return nil // The endpoint commits replay revocation before returning denial.
	})
	f.tx(t, func(tx *sql.Tx) error {
		if _, _, err := f.store.HelperPrincipal(ctx, tx, latest.Credential, f.at); !errors.Is(err, auth.ErrHelperCredential) {
			t.Error("replay did not invalidate access", err)
		}
		if _, err := f.store.RefreshHelperDevice(ctx, tx, latest.RefreshToken, nextToken(3), f.at); !errors.Is(err, auth.ErrHelperCredential) {
			t.Error("revoked family was renewed", err)
		}
		return nil
	})
}

// User-wide offboarding is permanent even after membership restoration; individual grants are owner scoped.
func TestHelperDeviceOffboardingAndScope(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	f.tx(t, func(tx *sql.Tx) error {
		items, err := f.store.ListHelperDevices(ctx, tx, f.user, f.at)
		if err != nil {
			return err
		}
		if len(items) != 1 || items[0].ID != f.tokens.DeviceID || items[0].Label != "My Mac" {
			t.Fatal("paired device missing from own list")
		}
		if err := f.store.RevokeHelperDevice(ctx, tx, testsupport.ID(2), f.tokens.DeviceID, f.at); !errors.Is(err, auth.ErrHelperCredential) {
			t.Error("cross-account revoke did not fail", err)
		}
		return f.store.RevokeUserSessions(ctx, tx, f.user, f.at, "membership_disabled")
	})
	f.tx(t, func(tx *sql.Tx) error {
		if _, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, nextToken(1), f.at); !errors.Is(err, auth.ErrHelperCredential) {
			t.Error("offboarded helper renewed", err)
		}
		if _, _, err := f.store.HelperPrincipal(ctx, tx, f.tokens.Credential, f.at); !errors.Is(err, auth.ErrHelperCredential) {
			t.Error("offboarded bearer authorized", err)
		}
		return nil
	})
}

// Upstream expiry pauses an existing device until a real upstream authorization updates its binding clock.
func TestHelperDeviceUpstreamDeadline(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	now := f.at.Add(5 * time.Hour)
	f.tx(t, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET auth_method='external',binding_id='external-binding',external_authorized_at=$1 WHERE id=$2`, f.at.Format(time.RFC3339Nano), f.tokens.DeviceID); err != nil {
			return err
		}
		if _, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, nextToken(1), now); !errors.Is(err, auth.ErrHelperReauthorization) {
			t.Error("stale upstream authorization renewed", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET external_authorized_at=$1 WHERE id=$2`, now.Format(time.RFC3339Nano), f.tokens.DeviceID); err != nil {
			return err
		}
		_, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, nextToken(1), now)
		return err
	})
}

// A Mac returning at or after seven days can neither renew nor use its old
// access token. Its expired grant disappears from the list of paired helpers.
func TestHelperDeviceSevenDayExpiry(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	for _, now := range []time.Time{f.at.Add(7 * 24 * time.Hour), f.at.AddDate(1, 0, 0)} {
		f.tx(t, func(tx *sql.Tx) error {
			devices, err := f.store.ListHelperDevices(ctx, tx, f.user, now)
			if err != nil || len(devices) != 0 {
				t.Fatalf("list at expiry = %d devices, %v; want empty", len(devices), err)
			}
			if _, _, err := f.store.HelperPrincipal(ctx, tx, f.tokens.Credential, now); !errors.Is(err, auth.ErrHelperCredential) {
				t.Fatalf("access at expiry = %v, want denied", err)
			}
			if _, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, nextToken(1), now); !errors.Is(err, auth.ErrHelperExpired) {
				t.Fatalf("refresh at expiry = %v, want fresh pairing required", err)
			}
			return nil
		})
	}
}

// Rotation near expiry issues a new seven-day credential. Retrying a lost
// response can recover access but cannot extend that credential's deadline.
func TestHelperDeviceRetryCannotExtendSevenDays(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	next := nextToken(17)
	rotated := f.at.Add(7*24*time.Hour - time.Second)
	expires := rotated.Add(7 * 24 * time.Hour)
	f.tx(t, func(tx *sql.Tx) error {
		first, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, rotated)
		if err != nil || !first.ExpiresAt.Equal(rotated.Add(15*time.Minute)) {
			t.Fatalf("near-deadline rotation expiry = %v, %v; want full 15 minutes", first.ExpiresAt, err)
		}
		return nil
	})
	f.tx(t, func(tx *sql.Tx) error {
		recovered, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, expires.Add(-time.Second))
		if err != nil || !recovered.ExpiresAt.Equal(expires) {
			t.Fatalf("lost response expiry = %v, %v; want device deadline %v", recovered.ExpiresAt, err, expires)
		}
		if _, _, err := f.store.HelperPrincipal(ctx, tx, recovered.Credential, expires); !errors.Is(err, auth.ErrHelperCredential) {
			t.Fatalf("recovered access after deadline = %v, want denied", err)
		}
		return nil
	})
	f.tx(t, func(tx *sql.Tx) error {
		for _, pair := range [][2]string{{f.tokens.RefreshToken, next}, {next, nextToken(18)}} {
			if _, err := f.store.RefreshHelperDevice(ctx, tx, pair[0], pair[1], expires); !errors.Is(err, auth.ErrHelperExpired) {
				t.Fatalf("repeat or rotation at original seven-day deadline = %v, want expired", err)
			}
		}
		return nil
	})
}

// A request already in flight when another process renews can finish using its own access token.
func TestHelperDeviceConcurrentAccessExpiry(t *testing.T) {
	f := pairedDevice(t)
	now := f.at.Add(time.Minute)
	f.tx(t, func(tx *sql.Tx) error {
		_, err := f.store.RefreshHelperDevice(t.Context(), tx, f.tokens.RefreshToken, nextToken(9), now)
		if err != nil {
			return err
		}
		if _, _, err = f.store.HelperPrincipal(t.Context(), tx, f.tokens.Credential, now); err != nil {
			t.Errorf("in-flight access after rotation = %v, want authorized", err)
		}
		if _, _, err = f.store.HelperPrincipal(t.Context(), tx, f.tokens.Credential, f.tokens.ExpiresAt); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("old access at original deadline = %v, want denied", err)
		}
		return nil
	})
}

// A crash can hide the result of a rotation for longer than the lifetime of the returned access token.
func TestHelperDeviceLostResponseAfterSleep(t *testing.T) {
	f := pairedDevice(t)
	ctx := t.Context()
	next := nextToken(1)
	now := f.at.Add(6 * 24 * time.Hour)
	f.tx(t, func(tx *sql.Tx) error {
		_, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, f.at)
		return err
	})
	f.tx(t, func(tx *sql.Tx) error {
		retry, err := f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, now)
		if err != nil {
			return err
		}
		if retry.RefreshToken != next || !retry.ExpiresAt.After(now) {
			t.Fatal("late retry did not recover a usable token")
		}
		_, _, err = f.store.HelperPrincipal(ctx, tx, retry.Credential, now)
		return err
	})
}

// Independent PostgreSQL connections processing the same retry must converge on one committed rotation.
func TestHelperDevicePostgresRotation(t *testing.T) {
	uri := os.Getenv("SHIFTBOX_TEST_HELPER_POSTGRES_URI")
	if uri == "" {
		t.Skip("requires verified PostgreSQL and a disposable helper_device_test schema")
	}
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Profile: "postgres", PostgresURI: uri, Schema: "helper_device_test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = database.Migrate(ctx, db, "postgres"); err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(4)
	f := deviceFixture{db: db, store: auth.NewStore(db), at: time.Now().UTC(), user: uuid.NewString(), session: uuid.NewString()}
	f.tx(t, func(tx *sql.Tx) error {
		_, err := f.store.CreateUser(ctx, tx, auth.User{ID: f.user, PrimaryEmail: f.user + "@example.test", Role: "member", CredentialMode: "local", MembershipState: "active"}, "fixture", f.at)
		return err
	})
	f = f.pair(t, "postgres")
	// Choose a fresh successor per run, as spent digests are retained across sessions.
	_, next, err := auth.NewSession(uuid.NewString(), f.user, "normal", f.at, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var results [2]auth.HelperTokens
	var errs [2]error
	var group sync.WaitGroup
	for i := range 2 {
		group.Go(func() {
			errs[i] = database.Transaction(ctx, db, func(tx *sql.Tx) error {
				var err error
				results[i], err = f.store.RefreshHelperDevice(ctx, tx, f.tokens.RefreshToken, next, f.at.Add(time.Minute))
				return err
			})
		})
	}
	group.Wait()
	if errs[0] != nil || errs[1] != nil || results[0].Credential != results[1].Credential {
		t.Fatalf("concurrent rotation = %v, want matching successful responses", errs)
	}
	f.tx(t, func(tx *sql.Tx) error {
		if _, _, err := f.store.HelperPrincipal(ctx, tx, results[0].Credential, f.at.Add(2*time.Minute)); err != nil {
			return err
		}
		return f.store.RevokeHelperDevice(ctx, tx, f.user, f.tokens.DeviceID, f.at.Add(3*time.Minute))
	})
	f.tx(t, func(tx *sql.Tx) error {
		if _, _, err := f.store.HelperPrincipal(ctx, tx, results[0].Credential, f.at.Add(4*time.Minute)); !errors.Is(err, auth.ErrHelperCredential) {
			t.Fatal("revoked postgres access resolved", err)
		}
		return nil
	})
}

// TestLinkedDeviceProvenance prevents a new login by another identity on the same user from refreshing the device.
func TestLinkedDeviceProvenance(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	store := auth.NewStore(f.DB)
	err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		local, err := store.IssueHelperDevice(ctx, tx, f.Local.ID, "Local Mac", f.Now)
		if err != nil {
			return err
		}
		external, err := store.IssueHelperDevice(ctx, tx, f.External.ID, "External Mac", f.Now)
		if err != nil {
			return err
		}
		var method, binding string
		if err := tx.QueryRowContext(ctx, "SELECT auth_method,binding_id FROM sessions WHERE id=$1", external.DeviceID).Scan(&method, &binding); err != nil {
			return err
		}
		if method != "external" || binding != f.Binding {
			t.Errorf("IssueHelperDevice(external) provenance = %q/%q, want external/%s", method, binding, f.Binding)
		}
		at := f.Authorized.Add(8 * time.Hour)
		if _, err := tx.ExecContext(ctx, "UPDATE users SET external_authorized_at=$1 WHERE id=$2", at.Format(time.RFC3339Nano), f.User); err != nil {
			return err
		}
		if _, err := store.RefreshHelperDevice(ctx, tx, external.RefreshToken, nextToken(9), at); !errors.Is(err, auth.ErrHelperReauthorization) {
			t.Errorf("RefreshHelperDevice(expired binding, fresh user clock) = %v, want reauthorization", err)
		}
		if _, err := store.RefreshHelperDevice(ctx, tx, local.RefreshToken, nextToken(10), at); err != nil {
			t.Errorf("RefreshHelperDevice(local) = %v, want success", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
