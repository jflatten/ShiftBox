package database

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// TestLocalMFAMigration preserves the existing local account and marks its pre-upgrade session as password-only.
func TestLocalMFAMigration(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "mfa.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	migrations, err := migrationProvider(db, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.UpTo(ctx, 44); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO installations(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,active_release,min_guest_release,created_at,updated_at,version) VALUES('00000000-0000-4000-8000-000000000045','active','ShiftBox','sqlite','https://management.test','{workspace}.ide.test','{service}--{workspace}.preview.test','test','test','now','now',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version) VALUES('owner','owner@example.test','administrator','active','local','setup','now','now',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sessions(id,token_digest,user_id,mode,csrf_digest,authenticated_at,expires_at) VALUES('session',$1,'owner','normal',$1,'now','later')`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	var mode string
	var version, pending, verified int
	var cutoff sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT i.local_mfa_mode,i.local_mfa_version,u.mfa_reset_pending,u.mfa_reset_at,s.local_totp_verified FROM installations i CROSS JOIN users u JOIN sessions s ON s.user_id=u.id WHERE s.id='session'`).Scan(&mode, &version, &pending, &cutoff, &verified); err != nil {
		t.Fatal(err)
	}
	if mode != "off" || version != 1 || pending != 0 || cutoff.Valid || verified != 0 {
		t.Errorf("migration defaults = %q/%d/%d/%v/%d, want off/1/0/NULL/0", mode, version, pending, cutoff, verified)
	}
}
