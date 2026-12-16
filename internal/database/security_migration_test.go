package database

import (
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

// TestSecurityMigration exercises both empty installs and a v52 installation
// with a workspace, a dismissed notice and an independent audit record.
func TestSecurityMigration(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		for _, scenario := range []string{"fresh", "upgrade"} {
			t.Run(profile+"/"+scenario, func(t *testing.T) {
				checkSecurityMigration(t, profile, scenario)
			})
		}
	}
}

func checkSecurityMigration(t *testing.T, profile, scenario string) {
	t.Helper()
	ctx := t.Context()
	db := claudeMigrationDB(t, profile)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("execute %s: %v", query, err)
		}
	}
	reject := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err == nil {
			t.Errorf("database accepted invalid statement %s, args %v", query, args)
		}
	}
	count := func(query string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+query).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", query, err)
		}
		if got != want {
			t.Errorf("count %s = %d, want %d", query, got, want)
		}
	}
	if scenario == "upgrade" {
		provider, err := migrationProvider(db, profile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(ctx, 52); err != nil {
			t.Fatal(err)
		}
		seedLegacySecurity(t, profile, exec)
	}
	if err := Migrate(ctx, db, profile); err != nil {
		t.Fatal(err)
	}
	if scenario == "fresh" {
		seedLegacySecurity(t, profile, exec)
	}

	count("security_settings WHERE singleton=1 AND revision=1 AND default_mode='off' AND snapshot_id IS NULL AND history_days=30 AND critical_notices=0", 1)
	count("security_export_settings WHERE singleton=1 AND enabled=0 AND membership_revision=1", 1)
	count("security_project_policies", 0)
	count("security_notice_intents", 0)
	count("security_pending_deliveries", 0)
	count(`notices n JOIN notice_receipts r ON r.notice_id=n.id WHERE n.id='legacy' AND n.audience='general'
		AND n.origin='manual' AND n.created_by='owner' AND r.user_id='owner' AND r.read_at='read' AND r.dismissed_at='dismissed'`, 1)
	reject("UPDATE security_settings SET default_mode='monitor'")
	reject("UPDATE security_settings SET history_days=0")
	reject("UPDATE security_export_settings SET max_count=0")
	reject("UPDATE security_export_settings SET enabled=1")
	reject("UPDATE security_export_settings SET max_age_seconds=2592001")
	exec("UPDATE security_export_settings SET max_age_seconds=172800")
	reject("UPDATE security_settings SET history_days=1")
	reject("INSERT INTO security_project_policies(project_id,mode) VALUES('missing','off')")
	reject("UPDATE notices SET created_by=NULL")
	reject("UPDATE notices SET audience='invalid'")
	reject("UPDATE notices SET origin='system',created_by=NULL,severity='critical'")
	reject("UPDATE notice_receipts SET notice_id='missing'")
	reject("UPDATE notice_receipts SET user_id='missing'")
	reject("INSERT INTO notice_receipts(notice_id,user_id,read_at) VALUES('legacy','owner','again')")
	reject("DELETE FROM notices WHERE id='legacy'")

	commit := strings.Repeat("a", 40)
	digest := strings.Repeat("b", 64)
	const snapshot = `INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at)
		VALUES($1,'https://github.com/example/rules',$2,'main',1,'[]','[]',$3,'1','now')`
	exec(snapshot, "rules", commit, digest)
	reject(snapshot, "again", commit, digest)
	reject("UPDATE security_snapshots SET runtime_json='[{}]'")
	exec(`INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
		VALUES('workspace',1,1,'monitor','rules','current','now',1,'now')`)
	reject("UPDATE security_deployments SET confirmed_revision=NULL")
	reject("UPDATE security_deployments SET mode='enforce'")
	exec(`INSERT INTO security_coverage(workspace_id,generation,source,status) VALUES('workspace',1,'falco','unverified')`)
	reject("UPDATE security_coverage SET dropped_count=-1")
	exec(`INSERT INTO security_coverage_gaps(id,workspace_id,generation,source,started_at,reason_code)
		VALUES('gap','workspace',1,'falco','now','probe_missing')`)
	reject("UPDATE security_coverage_gaps SET generation=2")
	reject("DELETE FROM security_snapshots WHERE id='rules'")
	const finding = `INSERT INTO security_findings(id,workspace_id,source,rule_id,decision,first_received_at,last_received_at,peak_severity,first_critical_at)
		VALUES($1,'workspace','falco','read','detected','now','now','critical','now')`
	exec(finding, "first")
	reject(finding, "duplicate")
	exec("UPDATE security_findings SET state='under_review' WHERE id='first'")
	reject(finding, "duplicate")
	exec("UPDATE security_findings SET state='resolved' WHERE id='first'")
	exec(finding, "second")
	exec("UPDATE security_findings SET predecessor_id='first' WHERE id='second'")
	exec(`INSERT INTO security_reviews(id,finding_id,actor_id,created_at,change_type,note) VALUES('review','first','owner','now','note','investigated')`)
	const occurrence = `INSERT INTO security_occurrences(id,received_at,observed_at,workspace_id,owner_id,project_id,generation,source,
		source_event_id,rule_id,severity,decision,kind,revision,mode,commit_id,phase,reason_code,resource_class,finding_id,safe_digest)
		VALUES($1,'now','then','workspace','owner','template',1,'falco','event','read','critical','detected','runtime',1,'monitor',$2,
		'running','credential_read','credential','first',$3)`
	exec(occurrence, "one", commit, digest)
	reject(occurrence, "replay", commit, digest)
	exec("UPDATE security_occurrences SET phase='rebuild'")
	exec("UPDATE security_occurrences SET phase='interactive'")
	reject("UPDATE security_occurrences SET phase='other'")
	reject("UPDATE security_occurrences SET safe_digest='bad'")
	reject("UPDATE security_occurrences SET revision=2")
	reject("UPDATE security_occurrences SET project_id='other'")
	reject("UPDATE security_reviews SET note='replaced'")
	reject(`INSERT INTO security_reviews(id,finding_id,actor_id,created_at,change_type,old_state,new_state)
		VALUES('no-reason','first','owner','now','state','open','resolved')`)
	const pending = `INSERT INTO security_pending_deliveries(occurrence_id,payload_json,endpoint_version,created_at,next_attempt_at)
		VALUES('one','{}',1,'now','now')`
	exec(pending)
	reject(pending)
	reject("UPDATE security_pending_deliveries SET payload_json='{\"altered\":true}'")
	exec("UPDATE security_pending_deliveries SET endpoint_version=2,attempt_count=1")
	reject("UPDATE security_pending_deliveries SET attempt_count=-1")
	exec("DELETE FROM security_pending_deliveries WHERE occurrence_id='one'")
	reject("UPDATE security_occurrences SET finding_id='missing'")
	exec("INSERT INTO security_notice_intents(finding_id,created_at) VALUES('first','now')")
	reject("INSERT INTO security_notice_intents(finding_id,created_at) VALUES('first','later')")
	const notice = `INSERT INTO notices(id,severity,title,body,effective_at,created_at,origin,audience,finding_id)
		VALUES($1,'critical','Security','Review','now','now','system',$2,'first')`
	reject(notice, "public", "general")
	exec(notice, "alert", "admin")
	reject(notice, "duplicate", "admin")

	// Soft deletion must leave the evidence available through retention.
	exec("UPDATE workspaces SET desired_state='deleted',observed_state='deleted',deletion_commit_at='now' WHERE id='workspace'")
	count("security_occurrences WHERE id='one' AND workspace_id='workspace'", 1)
	count("security_reviews WHERE finding_id='first'", 1)

	// Retention removes dependent reviews and stale links only.
	exec("DELETE FROM security_occurrences WHERE id='one'")
	exec("DELETE FROM security_findings WHERE id='first'")
	count("security_reviews", 0)
	count("security_notice_intents", 0)
	count("security_findings WHERE id='second' AND predecessor_id IS NULL", 1)
	count("notices WHERE id='alert' AND finding_id IS NULL AND audience='admin'", 1)
	count("notice_receipts WHERE notice_id='legacy'", 1)
	count("workspaces WHERE id='workspace'", 1)
	count("audit_events WHERE resource_id='workspace'", 1)
	count("security_deployments WHERE workspace_id='workspace'", 1)
	count("security_snapshots WHERE id='rules'", 1)
}

func seedLegacySecurity(t *testing.T, profile string, exec func(string, ...any)) {
	t.Helper()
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
	exec(`INSERT INTO notices(id,severity,title,body,effective_at,created_by,created_at)
			VALUES('legacy','info','Update','Details','start','owner','now')`)
	exec(`INSERT INTO notice_receipts(notice_id,user_id,read_at,dismissed_at) VALUES('legacy','owner','read','dismissed')`)
	exec(`INSERT INTO audit_events(occurred_at,actor_type,actor_id,action,resource_type,resource_id,outcome,reason_code,metadata_json)
			VALUES('now','user','owner','read','workspace','workspace','ok','allowed','{}')`)
}

// TestSecurityHistoryFixture verifies the dashboard fixture on both schemas
// without changing production settings or manufacturing notification side effects.
func TestSecurityHistoryFixture(t *testing.T) {
	raw, err := os.ReadFile("../../tests/contract/testdata/security/manifest-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshots struct{ Snapshots map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &snapshots); err != nil {
		t.Fatal(err)
	}
	manifest := snapshots.Snapshots["A"]
	if _, err := security.ParseManifest("100644", manifest); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			ctx := t.Context()
			db := claudeMigrationDB(t, profile)
			if err := Migrate(ctx, db, profile); err != nil {
				t.Fatal(err)
			}
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, q, args...); err != nil {
					t.Fatal(err)
				}
			}
			seedLegacySecurity(t, profile, exec)
			f := testsupport.NewSecurityInputs(t)
			f.Workspace, f.Owner, f.Project = "workspace", "owner", "template"
			exec("UPDATE workspaces SET generation=$1 WHERE id='workspace'", f.Generation)
			exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
				VALUES($1,'reviewer@example.test','administrator','active','local','setup','now','now',1)`, f.Reviewer)
			err := Transaction(ctx, db, func(tx *sql.Tx) error {
				f.SeedSecurityHistory(t, tx, manifest)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, state := range []string{"open", "under_review", "resolved"} {
				var n int
				err := db.QueryRowContext(ctx, `SELECT count(*) FROM security_findings f
					JOIN security_occurrences o ON f.id=o.finding_id
					JOIN security_deployments d ON (o.workspace_id,o.generation,o.revision)=(d.workspace_id,d.generation,d.revision)
					JOIN security_snapshots s ON s.id=d.snapshot_id AND s.commit_id=o.commit_id
					WHERE f.state=$1 AND o.generation=$2 AND d.mode='monitor' AND d.status='current'`, state, f.Generation).Scan(&n)
				if err != nil || n != 1 {
					t.Errorf("fixture %s evidence = %d, %v, want 1", state, n, err)
				}
			}
			for q, want := range map[string]int{
				"security_reviews WHERE new_state='resolved' AND resolution_code='expected_development_activity'": 1,
				"security_reviews WHERE new_state='under_review'":                                                 1,
				"security_settings WHERE default_mode='off'":                                                      1,
				"security_notice_intents":                                                                         0,
				"security_pending_deliveries":                                                                     0,
			} {
				var n int
				if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+q).Scan(&n); err != nil || n != want {
					t.Errorf("fixture %s count = %d, %v, want %d", q, n, err, want)
				}
			}
		})
	}
}
