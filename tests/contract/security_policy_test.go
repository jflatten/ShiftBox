package contract_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

// Both workspaces predate the current template revision. Only one is running.
func policyDashboard(t *testing.T) securityDashboard {
	t.Helper()
	d := newSecurityDashboard(t)
	d.exec(t, "INSERT INTO resource_profiles(id,name,cpu_count,memory_mib,disk_mib,enabled,version) VALUES('profile','Small',2,4096,32768,1,1)")
	ctx := t.Context()
	err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		for _, id := range []string{d.Project, d.OtherProject} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO project_templates(id,owner_user_id,name,state,current_revision,created_at,updated_at,version)
    VALUES($1,$2,$1,'active',2,'now','now',2)`, id, d.Owner); err != nil {
				return err
			}
			for rev := 1; rev <= 2; rev++ {
				if _, err := tx.ExecContext(ctx, `INSERT INTO template_revisions(template_id,revision,repository_url,devcontainer_path,resource_profile_id,platform_artifact_id,secret_names_json,created_by,created_at)
    VALUES($1,$2,'https://github.com/example/repo','devcontainer.json','profile',$3,'[]',$4,'now')`, id, rev, testsupport.ID(11), d.Owner); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	d.exec(t, `INSERT INTO workspaces(id,installation_id,owner_user_id,template_id,template_revision,platform_artifact_id,
 repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,network_policy_snapshot_json,
 desired_state,observed_state,generation,ownership_marker,created_at,updated_at,version,name)
 SELECT $1,installation_id,$2,$3,template_revision,platform_artifact_id,repository_url,devcontainer_path,cpu_count,memory_mib,disk_mib,
 network_policy_snapshot_json,'stopped','stopped',generation,'offline',created_at,updated_at,version,'Stopped project' FROM workspaces WHERE id=$4`, d.OtherWorkspace, d.OtherOwner, d.OtherProject, d.Workspace)
	return d
}

func (d securityDashboard) policy(t *testing.T, user, scope string, edit *security.PolicyEdit, want int) security.Policy {
	t.Helper()
	path := dashboardPath + "/policy/" + scope
	method, body := "GET", ""
	if edit != nil {
		raw, err := json.Marshal(edit)
		if err != nil {
			t.Fatal(err)
		}
		method, body = "PUT", string(raw)
	}
	raw := d.send(t, user, method, path, body, want)
	var p security.Policy
	if want == 200 {
		if err := json.Unmarshal(raw, &p); err != nil || p.Revision < 1 {
			t.Fatalf("%s %s = %+v, %v, want policy and positive revision", method, path, p, err)
		}
	}
	return p
}

// TestSecurityPolicyInheritance checks persistent selection and authority via
// the actual API, including stale edits after an override is removed.
func TestSecurityPolicyInheritance(t *testing.T) {
	d := policyDashboard(t)
	first, second := "projects/"+d.Project, "projects/"+d.OtherProject
	a, b := testsupport.ID(20), testsupport.ID(21)
	off, enforce := security.Off, security.Enforce
	initial := d.policy(t, d.Admin, first, nil, 200)
	change := security.PolicyEdit{Revision: initial.Revision, Mode: &off}
	d.policy(t, d.Owner, first, &change, 403)
	d.policy(t, d.Admin, first, &change, 200)
	d.policy(t, d.Reviewer, second, &security.PolicyEdit{Revision: initial.Revision, SnapshotID: &b}, 409)
	p := d.policy(t, d.Admin, second, nil, 200)
	p = d.policy(t, d.Admin, second, &security.PolicyEdit{Revision: p.Revision, SnapshotID: &b}, 200)
	d.policy(t, d.Admin, "global", &security.PolicyEdit{Revision: p.Revision, Mode: &enforce, SnapshotID: &a}, 200)
	one := d.policy(t, d.Admin, first, nil, 200)
	two := d.policy(t, d.Admin, second, nil, 200)
	if one.EffectiveMode != off || one.EffectiveSnapshotID != a || one.ModeSource != "project" || one.SnapshotSource != "global" || one.SnapshotID != nil {
		t.Errorf("GET first project = %+v, want explicit Off and inherited A", one)
	}
	if two.EffectiveMode != enforce || two.EffectiveSnapshotID != b || two.ModeSource != "global" || two.SnapshotSource != "project" || two.Mode != nil {
		t.Errorf("GET second project = %+v, want inherited Enforce and retained B", two)
	}
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND status='offline' AND mode='enforce' AND snapshot_id=$2", 1, d.OtherWorkspace, b)
	d.policy(t, d.Admin, first, &security.PolicyEdit{Revision: one.Revision}, 200)
	d.policy(t, d.Admin, first, &change, 409)
	cleared := d.policy(t, d.Admin, first, nil, 200)
	if cleared.EffectiveMode != enforce || cleared.EffectiveSnapshotID != a || cleared.ModeSource != "global" || cleared.SnapshotSource != "global" {
		t.Errorf("GET cleared project = %+v, want inherited Enforce and A", cleared)
	}
	d.exportCount(t, "security_project_policies WHERE project_id=$1", 0, d.Project)
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND revision=5 AND mode='enforce' AND snapshot_id=$2 AND confirmed_revision=2", 1, d.Workspace, a)
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND revision=2 AND snapshot_id=$2 AND status='current'", 1, d.Workspace, b)
}

// TestSecurityPolicyAcknowledgement proves a mode-only change is a distinct
// deployment even with the same pin. A lost response may safely be replayed.
func TestSecurityPolicyAcknowledgement(t *testing.T) {
	d := policyDashboard(t)
	ctx := t.Context()
	b := testsupport.ID(21)
	var digest string
	if err := d.db.QueryRowContext(ctx, "SELECT digest FROM security_snapshots WHERE id=$1", b).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	save := func(mode security.Mode) {
		t.Helper()
		if err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
			p, err := security.ReadPolicy(ctx, tx, "")
			if err != nil {
				return err
			}
			_, err = security.SavePolicy(ctx, tx, d.Admin, "", security.PolicyEdit{Revision: p.Revision, Mode: &mode, SnapshotID: &b}, d.Now())
			return err
		}); err != nil {
			t.Fatalf("SavePolicy(%s) = %v, want success", mode, err)
		}
	}
	report := func(gen int64, h security.HealthReport, want error) {
		t.Helper()
		err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error { return security.RecordHealth(ctx, tx, d.Workspace, gen, h, d.Now()) })
		if !errors.Is(err, want) {
			t.Errorf("RecordHealth(%d,%+v) = %v, want %v", gen, h, err, want)
		}
	}
	save(security.Enforce)
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND revision=3 AND mode='enforce' AND snapshot_id=$2 AND confirmed_revision=2 AND status='updating'", 1, d.Workspace, b)
	match := security.HealthReport{Revision: 3, Mode: security.Enforce, Digest: digest, AgentInstalled: true, RuntimeReady: true}
	report(d.Generation-1, match, security.ErrConflict)
	for _, bad := range []security.HealthReport{
		{Revision: 2, Mode: security.Monitor, Digest: digest, RuntimeReady: true, AgentReady: true},
		{Revision: 3, Mode: security.Monitor, Digest: digest, RuntimeReady: true, AgentReady: true},
		{Revision: 3, Mode: security.Enforce, Digest: strings.Repeat("0", 64), RuntimeReady: true, AgentReady: true},
	} {
		report(d.Generation, bad, security.ErrConflict)
	}
	failed := security.HealthReport{Revision: 3, Mode: security.Enforce, Digest: digest, FailureCode: "staging_failed"}
	report(d.Generation, failed, nil)
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND revision=3 AND status='failed' AND error_code='staging_failed' AND confirmed_revision=2", 1, d.Workspace)
	report(d.Generation, match, nil)
	report(d.Generation, match, nil)
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND revision=3 AND status='current' AND confirmed_revision=3 AND error_code IS NULL", 1, d.Workspace)
	save(security.Off)
	report(d.Generation, match, security.ErrConflict)
	report(d.Generation, security.HealthReport{Revision: 4, Mode: security.Off, Digest: digest, RuntimeReady: true}, security.ErrConflict)
	report(d.Generation, security.HealthReport{Revision: 4, Mode: security.Off, Digest: digest}, nil)
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND revision=4 AND status='current' AND snapshot_id=$2 AND mode='off'", 1, d.Workspace, b)
}

// TestSecurityPolicySaveFence checks both rejection before mutation and
// transaction rollback when the caller fails after saving the policy.
func TestSecurityPolicySaveFence(t *testing.T) {
	d := policyDashboard(t)
	ctx := t.Context()
	enforce, b, missing := security.Enforce, testsupport.ID(21), testsupport.ID(50)
	rollback := errors.New("abort after save")
	for _, tc := range []struct {
		actor    string
		revision int64
		pin      *string
		want     error
	}{
		{d.Owner, 2, &b, security.ErrPolicyForbidden},
		{d.Admin, 1, &b, security.ErrConflict},
		{d.Admin, 2, &missing, security.ErrInvalidPolicy},
		{d.Admin, 2, nil, security.ErrInvalidPolicy},
		{d.Admin, 2, &b, rollback},
	} {
		err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
			_, err := security.SavePolicy(ctx, tx, tc.actor, "", security.PolicyEdit{Revision: tc.revision, Mode: &enforce, SnapshotID: tc.pin}, d.Now())
			if err != nil {
				return err
			}
			return rollback
		})
		if !errors.Is(err, tc.want) {
			t.Errorf("SavePolicy(actor=%s revision=%d) = %v, want %v", tc.actor, tc.revision, err, tc.want)
		}
	}
	d.exportCount(t, "security_settings WHERE revision=2 AND default_mode='monitor'", 1)
	d.exportCount(t, "security_deployments", 2)
	d.exportCount(t, "audit_events WHERE resource_type='security_policy'", 0)
}

// TestSecurityPolicyReplay verifies a repeated poll and a change in source
// without a change in value do not invent additional rollout revisions.
func TestSecurityPolicyReplay(t *testing.T) {
	d := policyDashboard(t)
	ctx := t.Context()
	mode := security.Monitor
	if err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		_, err := security.SavePolicy(ctx, tx, d.Admin, d.Project, security.PolicyEdit{Revision: 2, Mode: &mode}, d.Now())
		if err != nil {
			return err
		}
		return security.EnsureDeployment(ctx, tx, d.Workspace, d.Generation, d.Now())
	}); err != nil {
		t.Fatal(err)
	}
	d.exportCount(t, "security_deployments", 2)
	d.exportCount(t, "audit_events WHERE resource_type='security_policy' AND actor_id=$1 AND resource_id LIKE '%global%project%'", 1, d.Admin)
}

// TestSecurityPolicyInheritedPin keeps an enabled project from silently
// losing its inherited snapshot, even if the global mode is being disabled.
func TestSecurityPolicyInheritedPin(t *testing.T) {
	d := policyDashboard(t)
	ctx := t.Context()
	monitor, off := security.Monitor, security.Off
	err := database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		p, err := security.SavePolicy(ctx, tx, d.Admin, d.OtherProject, security.PolicyEdit{Revision: 2, Mode: &monitor}, d.Now())
		if err != nil {
			return err
		}
		if p.Pending != 1 {
			t.Errorf("pending = %d, want one stopped workspace", p.Pending)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = database.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		_, err := security.SavePolicy(ctx, tx, d.Admin, "", security.PolicyEdit{Revision: 3, Mode: &off}, d.Now())
		return err
	})
	if !errors.Is(err, security.ErrInvalidPolicy) {
		t.Fatalf("SavePolicy = %v, want invalid policy", err)
	}
	d.exportCount(t, "security_deployments WHERE workspace_id=$1 AND status='offline' AND mode='monitor' AND snapshot_id=$2", 1, d.OtherWorkspace, testsupport.ID(21))
}

// TestSecurityNegotiatedDigest blocks a monitor status from omitting its
// validated digest once this generation advertises the paired catalog.
func TestSecurityNegotiatedDigest(t *testing.T) {
	d := policyDashboard(t)
	d.exec(t, `INSERT INTO security_coverage(workspace_id,generation,source,status,engine_version,catalog_version)
 VALUES($1,$2,'falco','unverified','0.45.2','1')`, d.Workspace, d.Generation)
	err := database.Transaction(t.Context(), d.db, func(tx *sql.Tx) error {
		return security.RecordHealth(t.Context(), tx, d.Workspace, d.Generation, security.HealthReport{Revision: 2, Mode: security.Monitor, RuntimeReady: true, AgentReady: true}, d.Now())
	})
	if !errors.Is(err, security.ErrConflict) {
		t.Fatalf("RecordHealth without digest = %v, want conflict", err)
	}
}
