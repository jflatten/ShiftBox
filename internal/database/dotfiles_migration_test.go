package database

import (
	"database/sql"
	"testing"
)

// TestDotfilesMigration verifies an upgrade leaves existing users and workspaces
// unconfigured, and that the database rejects unclassified installer output.
func TestDotfilesMigration(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			ctx := t.Context()
			db := claudeMigrationDB(t, profile)
			migrator, err := migrationProvider(db, profile)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := migrator.UpTo(ctx, 49); err != nil {
				t.Fatal(err)
			}
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO installations
				(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,
				active_release,min_guest_release,created_at,updated_at,version)
				VALUES('00000000-0000-4000-8000-000000000050','active','Example',$1,'https://management.test','{workspace}.ide.test',
				'{service}--{workspace}.preview.test','release','release','now','now',1)`, profile)
			exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
				VALUES('owner','owner@example.test','member','active','local','setup','now','now',1)`)
			exec(`INSERT INTO platform_artifacts(id,release_id,architecture,platform_version,guest_release,protocol_version,
				owned_resources_json,digests_json,provenance_json,manifest_json,manifest_sha256,bundle_name,imported_by,imported_at,state)
				VALUES('artifact','release','amd64','test','release','1','[]','{}','{}','{}',
				'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','fixture','owner','now','available')`)
			exec(`INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
				repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
				desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version)
				VALUES('workspace','00000000-0000-4000-8000-000000000050','owner','template',1,'artifact','https://github.com/example/project',
				'devcontainer.json',1,512,100,'{}','stopped','stopped',1,'marker','now','now',1)`)

			if err := Migrate(ctx, db, profile); err != nil {
				t.Fatal(err)
			}
			var preference, snapshot, outcome sql.NullString
			err = db.QueryRowContext(ctx, `SELECT u.dotfiles_repository_url,w.dotfiles_repository_url,w.dotfiles_outcome
				FROM workspaces w JOIN users u ON u.id=w.owner_user_id WHERE w.id='workspace'`).Scan(&preference, &snapshot, &outcome)
			if err != nil {
				t.Fatalf("read migrated dotfiles columns: %v", err)
			}
			if preference.Valid || snapshot.Valid || outcome.Valid {
				t.Fatalf("migrated dotfiles = (%v, %v, %v), want three NULLs", preference, snapshot, outcome)
			}
			for _, code := range []string{"installed", "cloned", "skipped", "access_failed", "clone_failed", "install_failed", "timed_out", "interrupted", "unsupported"} {
				exec("UPDATE workspaces SET dotfiles_outcome=$1 WHERE id='workspace'", code)
			}
			if _, err := db.ExecContext(ctx, "UPDATE workspaces SET dotfiles_outcome='installer error details' WHERE id='workspace'"); err == nil {
				t.Error("storing raw installer text succeeded, want outcome constraint violation")
			}
		})
	}
}
