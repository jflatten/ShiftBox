package contract_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

// TestSecurityAgentTimeline keeps consent separate from execution, even when a
// runtime detection arrives at the same instant and agent coverage later lapses.
func TestSecurityAgentTimeline(t *testing.T) {
	d := newSecurityDashboard(t)
	session := testsupport.ID(500)
	request := security.Event{
		SourceEventID: testsupport.ID(501), ObservedAt: d.Now(), Revision: 1,
		Source: security.Prempti, RuleID: "workflow-edit", Kind: security.Request,
		Decision: security.Unknown, Phase: security.Interactive, ReasonCode: "protected_edit",
		ResourceClass: "workflow", SessionRef: session,
	}
	prediction, consent := request, request
	prediction.SourceEventID, prediction.Kind, prediction.Decision = testsupport.ID(502), security.PolicyDecision, security.WouldBlock
	consent.SourceEventID, consent.Kind, consent.Decision = testsupport.ID(503), security.Outcome, security.Approved
	runtime := security.Event{
		SourceEventID: testsupport.ID(504), ObservedAt: d.Now(), Revision: 1,
		Source: security.Falco, RuleID: "credential-read", Kind: security.Runtime,
		Decision: security.Detected, Phase: security.Interactive, ReasonCode: "credential_read", ResourceClass: "credential",
	}
	events := []security.Event{request, prediction, consent, runtime}
	if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, events, d.Now()); err != nil {
		t.Fatal(err)
	}
	d.exec(t, `INSERT INTO security_coverage(workspace_id,generation,source,revision,status,last_received_at,last_probe_at)
 VALUES($1,$2,'falco',2,'healthy',$3,$3),($1,$2,'prempti',2,'unavailable',$4,$4)`, d.Workspace, d.Generation, d.Now().Format(time.RFC3339Nano), d.Now().Add(-2*time.Minute).Format(time.RFC3339Nano))
	var timeline struct {
		Coverage    security.WorkspaceHealth
		Occurrences []security.Evidence
	}
	raw := d.send(t, d.Owner, "GET", "/api/v1/workspaces/"+d.Workspace+"/security", "", 200)
	if err := json.Unmarshal(raw, &timeline); err != nil {
		t.Fatal(err)
	}
	if timeline.Coverage.Agent != "unavailable" || timeline.Coverage.Runtime != "healthy" {
		t.Fatalf("coverage = %+v", timeline.Coverage)
	}
	want := make(map[security.Kind]security.Event)
	for _, event := range events {
		want[event.Kind] = event
	}
	for _, row := range timeline.Occurrences {
		event, ok := want[row.Kind]
		if !ok || row.Source != event.Source || row.Decision != event.Decision || row.Session != event.SessionRef {
			t.Fatalf("unexpected timeline evidence: %+v", row)
		}
		delete(want, row.Kind)
	}
	if len(want) != 0 {
		t.Fatalf("missing timeline evidence: %+v", want)
	}
	var finding string
	if err := d.db.QueryRow("SELECT id FROM security_findings WHERE source='prempti'").Scan(&finding); err != nil {
		t.Fatal(err)
	}
	var detail struct{ Occurrences []security.Evidence }
	if err := json.Unmarshal(d.send(t, d.Admin, "GET", dashboardPath+"/findings/"+finding, "", 200), &detail); err != nil || len(detail.Occurrences) != 3 {
		t.Fatal("finding must show only explicitly related agent context")
	}
	if overview := d.get(t, "/overview", 2, 2); overview.BlockedCount == nil || *overview.BlockedCount != 0 {
		t.Fatal("prediction counted as a block")
	}
}

// TestSecurityAgentAttribution rejects a runtime event claiming an agent
// session, even when the supplied reference is a well-formed opaque identifier.
func TestSecurityAgentAttribution(t *testing.T) {
	d := newSecurityDashboard(t)
	event := security.Event{
		SourceEventID: testsupport.ID(505), ObservedAt: d.Now(), Revision: 1,
		Source: security.Falco, RuleID: "credential-read", Kind: security.Runtime,
		Decision: security.Detected, Phase: security.Interactive, ReasonCode: "credential_read",
		ResourceClass: "credential", SessionRef: testsupport.ID(500),
	}
	if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, []security.Event{event}, d.Now()); err == nil {
		t.Fatal("accepted runtime attribution to an agent session")
	}
}

// A later version of the same rule must never replace a prior event's target.
// Only the administrator can see the owner account and matched policy path.
func TestSecurityAnalystEvidence(t *testing.T) {
	d := newSecurityDashboard(t)
	e := security.Event{SourceEventID: testsupport.ID(901), ObservedAt: d.Now().Add(-123456789 * time.Nanosecond),
		Revision: 1, Source: security.Prempti, RuleID: "workflow-edit", Kind: security.PolicyDecision,
		Decision: security.WouldBlock, Phase: security.Interactive, ReasonCode: "protected_edit", ResourceClass: "workflow"}
	if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, []security.Event{e}, d.Now()); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := d.db.QueryRow("SELECT id FROM security_findings WHERE source='prempti'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	var detail struct {
		OwnerEmail      string
		MetadataCatalog security.MetadataCatalog
		Occurrences     []struct {
			PolicyPath, Tool, PolicyAction, ObservedAt, PlanID string
			Metadata                                           []security.MetadataValue
		}
	}
	raw := d.send(t, d.Admin, "GET", dashboardPath+"/findings/"+id, "", 200)
	if err := json.Unmarshal(raw, &detail); err != nil || len(detail.Occurrences) != 1 {
		t.Fatalf("missing evidence: %v", err)
	}
	event := detail.Occurrences[0]
	if len(detail.MetadataCatalog.Plans) != 1 || detail.MetadataCatalog.Plans[0].ID != event.PlanID || event.PlanID == "" || len(event.Metadata) == 0 {
		t.Fatal("missing historical plan")
	}
	list := d.send(t, d.Admin, "GET", dashboardPath+"/findings", "", 200)
	for _, key := range []string{`"metadataCatalog"`, `"metadata"`, `"planId"`} {
		if bytes.Contains(list, []byte(key)) {
			t.Errorf("unexpected detail in list %s", key)
		}
	}
	if detail.OwnerEmail != "actor2@example.test" || event.PolicyPath != ".github/workflows/demo.yml" || event.Tool != "Edit" || event.PolicyAction != "deny" || event.ObservedAt != e.ObservedAt.UTC().Format("2006-01-02T15:04:05.000000000Z") {
		t.Errorf("wrong owner, policy or event time: %+v", detail)
	}
	owner := d.send(t, d.Owner, "GET", "/api/v1/workspaces/"+d.Workspace+"/security", "", 200)
	for _, field := range []string{"ownerEmail", "policyPath", "demo.yml", "metadataCatalog", "planId", `"metadata"`} {
		if bytes.Contains(owner, []byte(field)) {
			t.Errorf("owner response exposed %s", field)
		}
	}
}
