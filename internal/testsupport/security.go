package testsupport

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// SecurityInputs separates stable test actors from per-run database locations.
type SecurityInputs struct {
	Admin, Reviewer, Owner, OtherOwner               string
	Project, OtherProject, Workspace, OtherWorkspace string
	Generation                                       int64
	Now                                              func() time.Time
	SQLitePath, PostgresSchema                       string
}

// NewSecurityInputs reserves names only. Migration tests own schema creation and cleanup.
func NewSecurityInputs(t testing.TB) SecurityInputs {
	t.Helper()
	var suffix [12]byte
	rand.Read(suffix[:])
	return SecurityInputs{
		Admin: ID(1), Reviewer: ID(2), Owner: ID(3), OtherOwner: ID(4),
		Project: ID(5), OtherProject: ID(6), Workspace: ID(7), OtherWorkspace: ID(8),
		Generation:     2,
		Now:            FixedClock(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)),
		SQLitePath:     filepath.Join(t.TempDir(), "security.db"),
		PostgresSchema: "shiftbox_test_security_" + hex.EncodeToString(suffix[:]),
	}
}

// SeedSecurityHistory issues fixture A for an existing workspace and reviewer
// in a disposable transaction. No product route or policy activation is involved.
func (f SecurityInputs) SeedSecurityHistory(t testing.TB, tx *sql.Tx, manifest []byte) {
	t.Helper()
	var sections struct{ Falco, Prempti json.RawMessage }
	if err := json.Unmarshal(manifest, &sections); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	digest := fixtureDigest(t, manifest)
	// A synthetic commit is stable across runs and never fetched from a repository.
	commit := fmt.Sprintf("%x", sha256.Sum256(manifest))[:40]
	stamp := func(offset time.Duration) string { return f.Now().Add(offset).UTC().Format(time.RFC3339Nano) }
	issued := stamp(-time.Hour)
	exec(`INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at)
		VALUES($1,'https://example.test/rules',$2,'A',1,$3,$4,$5,'v1',$6)`,
		ID(20), commit, string(sections.Falco), string(sections.Prempti), digest, issued)
	exec(`INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
		VALUES($1,$2,1,'monitor',$3,'current',$4,1,$4)`, f.Workspace, f.Generation, ID(20), issued)

	for i, r := range []struct{ rule, reason, resource, severity, state string }{
		{"credential-read", "credential_read", "credential", "high", "open"},
		{"security-change", "security_write", "security_setting", "critical", "under_review"},
		{"engine-access", "container_control", "container_manager", "high", "resolved"},
	} {
		n := uint32(i)
		finding := ID(30 + n)
		received := stamp(time.Duration(i-4) * time.Minute)
		var critical, resolution any
		revision := 1
		if r.severity == "critical" {
			critical = received
		}
		if r.state == "resolved" {
			resolution = "expected_development_activity"
		}
		if r.state != "open" {
			revision++
		}
		exec(`INSERT INTO security_findings(id,workspace_id,source,rule_id,decision,first_received_at,last_received_at,peak_severity,state,first_critical_at,review_revision)
			VALUES($1,$2,'falco',$3,'detected',$4,$4,$5,$6,$7,$8)`, finding, f.Workspace, r.rule, received, r.severity, r.state, critical, revision)
		event := ID(40 + n)
		safe := sha256.Sum256([]byte(event + "|" + received + "|" + r.rule + "|" + r.reason + "|" + r.resource))
		exec(`INSERT INTO security_occurrences(id,received_at,observed_at,workspace_id,owner_id,project_id,generation,source,
			source_event_id,rule_id,severity,decision,kind,revision,mode,commit_id,phase,reason_code,resource_class,finding_id,safe_digest)
			VALUES($1,$2,$2,$3,$4,$5,$6,'falco',$7,$8,$9,'detected','runtime',1,'monitor',$10,'interactive',$11,$12,$13,$14)`,
			ID(50+n), received, f.Workspace, f.Owner, f.Project, f.Generation, event, r.rule, r.severity, commit, r.reason, r.resource, finding, hex.EncodeToString(safe[:]))
		if r.state != "open" {
			exec(`INSERT INTO security_reviews(id,finding_id,actor_id,created_at,change_type,old_state,new_state,resolution_code)
				VALUES($1,$2,$3,$4,'state','open',$5,$6)`, ID(60+n), finding, f.Reviewer, stamp(-time.Minute), r.state, resolution)
		}
	}
}

// SeedSecurityWorkspace prepares an empty migrated database for reporting
// tests. Revision A remains issued after revision B raises credential reads
// to Critical. No findings or notices exist until the first real ingestion.
func (f SecurityInputs) SeedSecurityWorkspace(t testing.TB, db *sql.DB, profile string) {
	t.Helper()
	raw, err := os.ReadFile("../../tests/contract/testdata/security/manifest-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Snapshots map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("seed security workspace %s: %v", q, err)
		}
	}
	installed := f.Now().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	exec(`INSERT INTO installations(id,state,organization_name,data_profile,management_origin,ide_host_pattern,preview_host_pattern,
  active_release,min_guest_release,created_at,updated_at,version)
  VALUES($1,'active','Example',$2,'https://management.test','{workspace}.ide.test','{service}--{workspace}.preview.test','release','release',$3,$3,1)`, ID(10), profile, installed)
	for i, id := range []string{f.Admin, f.Reviewer, f.Owner, f.OtherOwner} {
		role := "member"
		if id == f.Admin || id == f.Reviewer {
			role = "administrator"
		}
		exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
   VALUES($1,$2,$3,'active','local','setup',$4,$4,1)`, id, fmt.Sprintf("actor%d@example.test", i), role, installed)
	}
	exec(`INSERT INTO platform_artifacts(id,release_id,architecture,platform_version,guest_release,protocol_version,
  owned_resources_json,digests_json,provenance_json,manifest_json,manifest_sha256,bundle_name,imported_by,imported_at,state)
  VALUES($1,'release','amd64','test','release','1','[]','{}','{}','{}',
  'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','fixture',$2,$3,'available')`, ID(11), f.Admin, installed)
	exec(`INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
  repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
  desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version)
  VALUES($1,$2,$3,$4,1,$5,'https://example.test/project','devcontainer.json',2,4096,32768,'{}','running','running',$6,'fixture',$7,$7,1)`,
		f.Workspace, ID(10), f.Owner, f.Project, ID(11), f.Generation, installed)
	for i, key := range []string{"A", "B"} {
		manifest := fixture.Snapshots[key]
		var sections struct{ Falco, Prempti json.RawMessage }
		if err := json.Unmarshal(manifest, &sections); err != nil {
			t.Fatal(err)
		}
		digest := fixtureDigest(t, manifest)
		issued := f.Now().Add(time.Duration(i-2) * time.Hour).Format(time.RFC3339Nano)
		id := ID(uint32(20 + i))
		exec(`INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at)
   VALUES($1,'https://example.test/rules',$2,$3,1,$4,$5,$6,'v1',$7)`, id, fmt.Sprintf("%x", sha256.Sum256(manifest))[:40], key, string(sections.Falco), string(sections.Prempti), digest, issued)
		exec(`INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
   VALUES($1,$2,$3,'monitor',$4,'current',$5,$3,$5)`, f.Workspace, f.Generation, i+1, id, issued)
	}
	exec(`UPDATE security_settings SET revision=2,repository='https://example.test/rules',default_mode='monitor',snapshot_id=$1,critical_notices=1`, ID(21))
}

func fixtureDigest(t testing.TB, raw []byte) string {
	t.Helper()
	m, err := security.ParseManifest("100644", raw)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := security.ManifestDigest(m)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}
