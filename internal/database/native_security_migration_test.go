package database

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

// A v53 installation may already have global, project and historical references
// to one immutable pin. File selection must preserve every reference and allow
// two independent file pairs from that same commit.
func TestNativeSecurityMigration(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			ctx := t.Context()
			db := claudeMigrationDB(t, profile)
			provider, err := migrationProvider(db, profile)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = provider.UpTo(ctx, 53); err != nil {
				t.Fatal(err)
			}
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			reject := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err == nil {
					t.Errorf("expected rejection for %s", query)
				}
			}
			seedLegacySecurity(t, profile, exec)
			exec(`INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at)
   VALUES('legacy','repository',$1,'main',1,'[]','[]',$2,'v1','now')`, strings.Repeat("a", 40), strings.Repeat("b", 64))
			exec(`UPDATE security_settings SET repository='repository',repository_auth='github_app',snapshot_id='legacy',default_mode='monitor',history_days=42,revision=7`)
			exec(`BEGIN;
 INSERT INTO resource_profiles(id,name,cpu_count,memory_mib,disk_mib,enabled,version)
 VALUES('one','One',2,4096,32768,1,1);
 INSERT INTO project_templates(id,owner_user_id,name,state,current_revision,created_at,updated_at,version)
 VALUES('template','owner','Rules','active',1,'now','now',1);
 INSERT INTO template_revisions(template_id,revision,repository_url,devcontainer_path,resource_profile_id,platform_artifact_id,secret_names_json,created_by,created_at)
 VALUES('template',1,'https://github.com/example/repo','.devcontainer/devcontainer.json','one','artifact','[]','owner','now');
 COMMIT`)
			exec(`INSERT INTO security_project_policies(project_id,snapshot_id) VALUES('template','legacy')`)
			exec(`INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at) VALUES('workspace',1,7,'monitor','legacy','updating','now')`)
			if err := Migrate(ctx, db, profile); err != nil {
				t.Fatal(err)
			}
			var n int
			err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_snapshots s
  JOIN security_settings g ON g.snapshot_id=s.id
  JOIN security_export_settings e ON e.singleton=g.singleton AND e.history_days=g.history_days
  JOIN security_project_policies p ON p.snapshot_id=s.id
  JOIN security_deployments d ON d.snapshot_id=s.id
  WHERE s.id='legacy' AND s.falco_path='' AND s.prempti_path='' AND g.history_days=42 AND g.revision=7
    AND g.repository_auth='github_app' AND g.default_mode='monitor'`).Scan(&n)
			if err != nil || n != 1 {
				t.Fatalf("upgraded references = %d, %v, want 1", n, err)
			}
			const insert = `INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at,falco_path,prempti_path)
  SELECT $1,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at,$2,$3 FROM security_snapshots WHERE id='legacy'`
			exec(insert, "first", "falco.yaml", "agent.yaml")
			exec(insert, "second", "falco.yaml", "different.yaml")
			// Ordered sets can exceed a PostgreSQL index tuple even when each path is short.
			var large strings.Builder
			for i := 0; i < 250; i++ {
				fmt.Fprintf(&large, "%x.yaml\n", sha256.Sum256([]byte(fmt.Sprint(i))))
			}
			exec(insert, "large", large.String(), "agent.yaml")
			reject(insert, "duplicate-large", large.String(), "agent.yaml")
			reject(insert, "duplicate", "falco.yaml", "agent.yaml")
			reject(insert, "partial", "falco.yaml", "")
			reject(insert, "same", "falco.yaml", "falco.yaml")
			reject(`UPDATE security_snapshots SET falco_path='other.yaml' WHERE id='first'`)
			reject(`DELETE FROM security_snapshots WHERE id='legacy'`)
			reject(`UPDATE security_settings SET repository='other'`)
			reject(`UPDATE security_settings SET repository_auth='invalid'`)
			exec(`UPDATE security_settings SET repository_auth='bitbucket',history_days=45`)
			if err := db.QueryRowContext(ctx, "SELECT history_days FROM security_export_settings").Scan(&n); err != nil || n != 45 {
				t.Fatalf("cascaded retention = %d, %v, want 45", n, err)
			}
		})
	}
}
