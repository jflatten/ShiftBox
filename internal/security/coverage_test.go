package security_test

import (
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// TestSecurityCoverage separates lifecycle state, fresh per-source proof and
// explicit losses from the mere existence of a confirmed policy.
func TestSecurityCoverage(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	fresh := security.Coverage{
		Mode: security.Monitor, Running: true, Source: security.Falco,
		Generation: 2, Revision: 7, ReportGeneration: 2, ReportRevision: 7,
		LastReceived: now, LastProbe: now,
	}
	for _, tc := range []struct {
		name   string
		change func(*security.Coverage)
		want   string
	}{
		{"healthy", func(*security.Coverage) {}, "healthy"},
		{"off", func(c *security.Coverage) { c.Mode = security.Off }, "disabled"},
		{"stopped", func(c *security.Coverage) { c.Running = false; c.LastReceived = now.Add(-time.Hour) }, "inactive"},
		{"cold start", func(c *security.Coverage) { c.LastReceived = time.Time{}; c.LastProbe = time.Time{} }, "unverified"},
		{"restart", func(c *security.Coverage) { c.Generation++ }, "unverified"},
		{"policy changed", func(c *security.Coverage) { c.Revision++ }, "unverified"},
		{"normal heartbeat", func(c *security.Coverage) { c.LastReceived = now.Add(-30 * time.Second); c.LastProbe = c.LastReceived }, "healthy"},
		{"just fresh", func(c *security.Coverage) {
			c.LastReceived = now.Add(-90*time.Second + time.Nanosecond)
			c.LastProbe = c.LastReceived
		}, "healthy"},
		{"expired", func(c *security.Coverage) { c.LastReceived = now.Add(-90 * time.Second); c.LastProbe = c.LastReceived }, "unavailable"},
		{"no proof", func(c *security.Coverage) { c.LastProbe = time.Time{} }, "unverified"},
		{"kernel drops", func(c *security.Coverage) { c.Dropped = 4 }, "degraded"},
		{"unsafe output", func(c *security.Coverage) { c.Rejected = 1 }, "degraded"},
		{"native not ready", func(c *security.Coverage) { c.Source = security.Prempti; c.LastProbe = time.Time{} }, "unverified"},
		{"missing hook", func(c *security.Coverage) {
			c.Mode = security.Enforce
			c.Source = security.Prempti
			c.MissingHook = true
		}, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fresh
			tc.change(&c)
			if got := c.Status(now); got != tc.want {
				t.Errorf("Coverage.Status(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

// TestCoverageGap verifies that a missed heartbeat survives reconnection in history.
func TestCoverageGap(t *testing.T) {
	f := newFindingFixture(t, "sqlite")
	now := f.Now()
	send := func(at time.Time) {
		tx, err := f.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = security.RecordHealth(t.Context(), tx, f.Workspace, f.Generation, security.HealthReport{Revision: 2, Mode: security.Monitor, RuntimeReady: true}, at); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	send(now)
	if err := security.ExpireCoverage(t.Context(), f.db, now.Add(90*time.Second)); err != nil {
		t.Fatal(err)
	}
	f.count(t, 2, "security_coverage WHERE status='unavailable'")
	send(now.Add(2 * time.Minute))
	f.count(t, 2, "security_coverage_gaps WHERE ended_at IS NOT NULL AND reason_code='unavailable'")
	f.count(t, 1, "security_coverage_gaps WHERE ended_at IS NULL AND source='prempti'")
}

// TestSecurityHealthAndOverview verifies the health projection and notice
// publication transaction on each supported SQL dialect.
func TestSecurityHealthAndOverview(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			f := newFindingFixture(t, profile)
			ctx := t.Context()
			now := f.Now()
			f.ingest(t, now, f.read(400, 2))
			if err := security.PublishPendingNotices(ctx, f.db, now); err != nil {
				t.Fatal(err)
			}
			f.count(t, 1, "notices WHERE audience='admin'")
			tx, err := f.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := security.RecordHealth(ctx, tx, f.Workspace, f.Generation, security.HealthReport{Revision: 2, Mode: security.Monitor, RuntimeReady: true}, now); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := security.ExpireCoverage(ctx, f.db, now.Add(90*time.Second)); err != nil {
				t.Fatal(err)
			}
			tx, err = f.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			filter, err := security.ParseFilter(nil)
			if err != nil {
				t.Fatal(err)
			}
			page, err := security.ReadPage(ctx, tx, filter, true, now.Add(90*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Items) != 1 || page.Items[0].RuleName != "Credential read" || len(page.Workspaces) != 1 || page.Workspaces[0].Runtime != "unavailable" {
				t.Fatal("missing finding or gap")
			}
		})
	}
}

// Native input limitations remain independent of probe results. A fresh
// agent must not open a sensor failure gap just because its scope is partial.
func TestNativeMonitorCoverage(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		for _, mode := range []security.Mode{security.Monitor, security.Enforce} {
			t.Run(profile+string(mode), func(t *testing.T) { checkNativeMonitorCoverage(t, profile, mode) })
		}
	}
}

func checkNativeMonitorCoverage(t *testing.T, profile string, mode security.Mode) {
	t.Helper()
	f := newFindingFixture(t, profile)
	// A read-only ruleset tests the distinction between legacy and expanded adapters.
	m, err := security.NativeManifest("falco.yaml", "agent.yaml", []byte(`- rule: Runtime
  desc: Runtime
  condition: evt.type=open
  output: Runtime
  priority: INFO
`), []byte(`- rule: Read test
  source: coding_agent
  desc: Read
  condition: tool.name = "Read"
  output: Read
  priority: INFO
`))
	if err != nil {
		t.Fatal(err)
	}
	agent, err := json.Marshal(m.Prempti)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at,falco_path,prempti_path)
 SELECT 'native',repository,commit_id,label,manifest_version,runtime_json,$1,digest,validator_version,validated_at,'falco.yaml','agent.yaml' FROM security_snapshots WHERE label='B'`, string(agent))
	f.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at)
 SELECT workspace_id,generation,3,$1,'native','updating',issued_at FROM security_deployments WHERE revision=2`, mode)
	var digest string
	if err := f.db.QueryRow("SELECT digest FROM security_snapshots WHERE id='native'").Scan(&digest); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	now := f.Now()
	// A pending native selection has no effect on the applied rule scope.
	pending, err := security.ReadHealth(ctx, tx, security.Filter{}, now)
	if err != nil || len(pending) != 1 || pending[0].AgentRulesPartial {
		t.Fatalf("ReadHealth(pending)=%+v, %v, want no applied scope", pending, err)
	}
	// A fresh installation probe must not generate a gap or claim an observed tool request.
	h := security.HealthReport{Revision: 3, Mode: mode, RuntimeReady: true, AgentInstalled: true, Digest: digest}
	if err := security.RecordHealth(ctx, tx, f.Workspace, f.Generation, h, now); err != nil {
		t.Fatal(err)
	}
	filter, err := security.ParseFilter(map[string][]string{"coverage": {"ready"}})
	if err != nil {
		t.Fatal(err)
	}
	ready, err := security.ReadHealth(ctx, tx, filter, now)
	if err != nil || len(ready) != 1 || ready[0].Agent != "ready" || ready[0].Runtime != "healthy" || len(ready[0].Gaps) != 0 {
		t.Fatalf("installed: %+v %v", ready, err)
	}
	// Losing the heartbeat before first use must still surface a failure.
	stale, err := security.ReadHealth(ctx, tx, security.Filter{}, now.Add(90*time.Second))
	if err != nil || len(stale) != 1 || stale[0].Agent != "unavailable" {
		t.Fatalf("stale: %+v %v", stale, err)
	}
	h.AgentReady = true
	if err := security.RecordHealth(ctx, tx, f.Workspace, f.Generation, h, now); err != nil {
		t.Fatal(err)
	}
	states, err := security.ReadHealth(ctx, tx, security.Filter{}, now)
	if err != nil || len(states) != 1 || states[0].Agent != "healthy" || !states[0].AgentRulesPartial || len(states[0].Gaps) != 0 || states[0].Runtime != "healthy" || states[0].Rollout != "current" {
		t.Fatalf("ReadHealth(native)=%+v, %v, want partial agent coverage after successful installation", states, err)
	}
	expired, err := security.ReadHealth(ctx, tx, security.Filter{}, now.Add(2*time.Minute))
	if err != nil || len(expired) != 1 || expired[0].Agent != "unavailable" || !expired[0].AgentRulesPartial {
		t.Fatalf("ReadHealth(expired)=%+v, %v, want unavailable", expired, err)
	}

	// The same applied policy should lose the warning when its only rule
	// becomes supported. Do not infer capabilities from a healthy heartbeat.
	h.ExpandedInputs = true
	if err := security.RecordHealth(ctx, tx, f.Workspace, f.Generation, h, now); err != nil {
		t.Fatal(err)
	}
	states, err = security.ReadHealth(ctx, tx, security.Filter{}, now)
	if err != nil || len(states) != 1 || states[0].AgentRulesPartial || len(states[0].AgentRuleScope) != 1 || states[0].AgentRuleScope[0].Status != "supported" {
		t.Fatalf("expanded: %+v %v", states, err)
	}
	h.ExpandedInputs = false
	// An actual broker failure and rejected runtime data must remain visible.
	h.AgentReady = false
	h.AgentInstalled = false
	h.AgentDegraded = true
	h.Rejected = 1
	if err := security.RecordHealth(ctx, tx, f.Workspace, f.Generation, h, now); err != nil {
		t.Fatal(err)
	}
	states, err = security.ReadHealth(ctx, tx, security.Filter{}, now)
	if err != nil || len(states) != 1 || states[0].Agent != "degraded" || !states[0].AgentRulesPartial || states[0].Runtime != "degraded" || len(states[0].Gaps) != 2 {
		t.Fatalf("ReadHealth(failure)=%+v, %v, want both genuine gaps alongside partial rules", states, err)
	}
}
