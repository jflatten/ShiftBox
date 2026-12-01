package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestClaudeCodeMigration checks initial settings on fresh and upgraded installations
// and verifies both database engines enforce the setting's allowed values.
func TestClaudeCodeMigration(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		for _, scenario := range []string{"fresh", "upgrade"} {
			t.Run(profile+"/"+scenario, func(t *testing.T) {
				ctx := t.Context()
				db := claudeMigrationDB(t, profile)
				seed := func() {
					t.Helper()
					_, err := db.ExecContext(ctx, `INSERT INTO installations
						(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,
						 active_release,min_guest_release,created_at,updated_at,version)
						VALUES('00000000-0000-4000-8000-000000000047','active','Example org',$1,'https://management.test',
						 '{workspace}.ide.test','{service}--{workspace}.preview.test','rc7','rc7','now','now',12)`, profile)
					if err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "upgrade" {
					provider, err := migrationProvider(db, profile)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := provider.UpTo(ctx, 46); err != nil {
						t.Fatal(err)
					}
					seed()
				}
				if err := Migrate(ctx, db, profile); err != nil {
					t.Fatal(err)
				}
				if scenario == "fresh" {
					seed()
				}

				var organization string
				var installationVersion, enabled, revision int64
				err := db.QueryRowContext(ctx, `SELECT organization_name,version,claude_code_enabled,claude_code_version
					FROM installations WHERE singleton=1`).Scan(&organization, &installationVersion, &enabled, &revision)
				if err != nil {
					t.Fatal(err)
				}
				if organization != "Example org" || installationVersion != 12 || enabled != 0 || revision != 1 {
					t.Fatalf("installation = %q version %d, Claude enabled %d revision %d", organization, installationVersion, enabled, revision)
				}
				if _, err := db.ExecContext(ctx, "UPDATE installations SET claude_code_enabled=1, claude_code_version=2"); err != nil {
					t.Fatalf("enable Claude Code: %v", err)
				}
				for _, invalid := range []string{"claude_code_enabled=-1", "claude_code_enabled=2", "claude_code_enabled=NULL",
					"claude_code_version=-1", "claude_code_version=0", "claude_code_version=NULL", "claude_code_version='broken'"} {
					if _, err := db.ExecContext(ctx, "UPDATE installations SET "+invalid); err == nil {
						t.Errorf("accepted invalid setting %s", invalid)
					}
				}
			})
		}
	}
}

func claudeMigrationDB(t *testing.T, profile string) *sql.DB {
	t.Helper()
	cfg := Config{Profile: profile, SQLitePath: filepath.Join(t.TempDir(), "claude.db")}
	if profile == "postgres" {
		cfg.PostgresURI = os.Getenv("SHIFTBOX_TEST_POSTGRES_URI")
		if cfg.PostgresURI == "" {
			t.Skip("requires disposable PostgreSQL fixture")
		}
		admin, err := sql.Open("pgx", cfg.PostgresURI)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Close() })
		cfg.Schema = "shiftbox_test_claude_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+cfg.Schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP SCHEMA " + cfg.Schema + " CASCADE"); err != nil {
				t.Errorf("remove migration fixture: %v", err)
			}
		})
	}
	db, err := Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
