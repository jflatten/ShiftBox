package database

import "testing"

// TestManualStopMigration preserves a known manual stop, including interrupted
// deployments, while idle and unknown legacy shutdowns retain automatic start.
func TestManualStopMigration(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			ctx := t.Context()
			db := claudeMigrationDB(t, profile)
			migrator, err := migrationProvider(db, profile)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := migrator.UpTo(ctx, 47); err != nil {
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
				VALUES('00000000-0000-4000-8000-000000000035','active','ShiftBox',$1,'https://management.test','{workspace}.ide.test',
				'{service}--{workspace}.preview.test','test','test','2026-11-14T00:00:00Z','2026-11-14T00:00:00Z',9)`, profile)
			for _, seed := range []string{
				`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
				VALUES('owner','owner@example.test','member','active','local','setup','2026-11-14T00:00:00Z','2026-11-14T00:00:00Z',1)`,
				`INSERT INTO platform_artifacts(id,release_id,architecture,platform_version,guest_release,protocol_version,
				owned_resources_json,digests_json,provenance_json,manifest_json,manifest_sha256,bundle_name,imported_by,imported_at,state)
				VALUES('artifact','test','amd64','test','test','1','[]','{}','{}','{}','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','fixture','owner','2026-11-14T00:00:00Z','available')`,
			} {
				exec(seed)
			}
			for _, id := range []string{"manual", "interrupted", "idle", "unknown", "ambiguous"} {
				exec(`INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
					repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
					desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version)
					VALUES($1,'00000000-0000-4000-8000-000000000035','owner','template',1,'artifact','https://git.test/repo',
					'devcontainer.json',1,512,100,'{}','stopped','stopped',1,$1,'now','now',7)`, id)
			}
			stop := func(id, action, stamp string) {
				exec(`INSERT INTO operations(id,workspace_id,type,generation,requested_by,request_key,status,created_at,version,originating_action)
					VALUES($1,$2,'stop',1,'owner',$1,'succeeded',$3,1,$4)`, id+action, id, stamp, action)
			}
			stop("manual", "workspace.stop", "2026-01-01T00:00:00Z")
			stop("interrupted", "workspace.stop_deployment", "2026-01-01T00:00:00Z")
			stop("idle", "workspace.stop", "2026-01-01T00:00:00Z")
			stop("idle", "workspace.inactivity_stop", "2026-01-02T00:00:00Z")
			stop("ambiguous", "workspace.stop", "2026-01-02T00:00:00Z")
			stop("ambiguous", "workspace.inactivity_stop", "2026-01-02T00:00:00Z")
			if err := Migrate(ctx, db, profile); err != nil {
				t.Fatal(err)
			}
			for id, want := range map[string]bool{"manual": true, "interrupted": true, "idle": false, "unknown": false, "ambiguous": false} {
				var blocked bool
				var version int64
				if err := db.QueryRowContext(ctx, `SELECT automatic_start_blocked,last_manual_stop_version FROM workspaces WHERE id=$1`, id).Scan(&blocked, &version); err != nil {
					t.Fatal(err)
				}
				if blocked != want || (version > 0) != want {
					t.Errorf("migrated workspace %s = blocked %t, fence %d, want blocked %t and corresponding fence", id, blocked, version, want)
				}
			}
		})
	}
}
