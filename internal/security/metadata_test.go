package security

import (
	"encoding/json"
	"strings"
	"testing"
)

// Two revisions can reuse a rule name. Only the matching occurrence supplies
// evidence, and repeated occurrences share their original plan.
func TestMetadataHistoricalPlan(t *testing.T) {
	a := Evidence{Source: Prempti, RuleID: "edit", Revision: 1, Commit: strings.Repeat("a", 40), Tool: "Edit", PolicyAction: "deny", PolicyPath: "old.yml", Reason: "protected_edit", Kind: PolicyDecision, Decision: WouldBlock}
	b := a
	b.Revision, b.Commit, b.PolicyPath = 2, strings.Repeat("b", 40), "new.yml"
	items := []Evidence{a, b, a}
	catalog := FindingCatalog(items)
	if len(catalog.Plans) != 2 || items[0].PlanID == items[1].PlanID || items[0].PlanID != items[2].PlanID {
		t.Fatal("wrong historical plans")
	}
	for _, event := range items {
		seen := false
		for _, value := range event.Metadata {
			if value.ID == "prempti:tool.file_path" && value.Status == "policy_derived" && value.Value == event.PolicyPath {
				seen = true
			}
		}
		if !seen {
			t.Fatal("policy target did not come from the historical snapshot")
		}
	}
}

// Safe summary labels must not launder raw process names, secrets or inferred UIDs.
func TestMetadataLegacyDisclosure(t *testing.T) {
	items := []Evidence{{Source: Falco, RuleID: "aws", Reason: "credential_read", Process: "SECRET_CANARY", Parent: "shell", PolicyPath: "SECRET_CANARY", Kind: Runtime, Decision: Detected}}
	catalog := FindingCatalog(items)
	raw, err := json.Marshal(items[0].Metadata)
	if err != nil || strings.Contains(string(raw), "SECRET_CANARY") || !strings.Contains(string(raw), ".aws/credentials") {
		t.Fatalf("unsafe or missing projection: %v", err)
	}
	want := map[string]string{"falco:user.uid": "not_collected", "falco:proc.env": "withheld", "falco:proc.name": "unavailable"}
	for _, v := range items[0].Metadata {
		if expected, ok := want[v.ID]; ok {
			if v.Status != expected || v.Value != nil {
				t.Errorf("unverified value for %s", v.ID)
			}
			delete(want, v.ID)
		}
	}
	if len(want) != 0 || len(catalog.Plans) != 1 {
		t.Fatalf("missing coverage: %v", want)
	}
}

// Identical names across sources must not overwrite each other or change the
// capture policy. A new rule ID must work without a matching UI condition.
func TestMetadataRulePreview(t *testing.T) {
	manifest := Manifest{Falco: []RuntimeRule{{Rule: Rule{ID: "different"}, Match: "credential_read"}}, Prempti: []AgentRule{{Rule: Rule{ID: "different"}, Tool: "Write", Path: "review.txt", Action: Ask}}}
	catalog := RuleCatalog(manifest, strings.Repeat("a", 40))
	if len(catalog.Plans) != 2 || catalog.Plans[0].ID == catalog.Plans[1].ID {
		t.Fatal("missing source-scoped plans")
	}
	fields := map[string]bool{}
	for _, f := range catalog.Fields {
		if fields[f.ID] {
			t.Fatalf("duplicate %s", f.ID)
		}
		fields[f.ID] = true
	}
	for _, plan := range catalog.Plans {
		for _, id := range plan.Fields {
			if !fields[id] {
				t.Errorf("missing descriptor %s", id)
			}
		}
	}
}

// A successful open implies a false failure bit. The connect predicate has
// no such guarantee and must not inherit that result from another rule.
func TestMetadataPredicatePlan(t *testing.T) {
	events := []Evidence{
		{Source: Falco, Reason: "credential_read", RuleID: "read", Commit: "abc"},
		{Source: Falco, Reason: "container_control", RuleID: "socket", Commit: "abc"},
	}
	catalog := FindingCatalog(events)
	for i, event := range events {
		var failure *MetadataValue
		for j, v := range event.Metadata {
			if v.ID == "falco:evt.failed" {
				failure = &event.Metadata[j]
			}
		}
		if i == 0 && (failure == nil || failure.Value != false || failure.Status != "policy_derived") {
			t.Fatal("missing constrained failure bit")
		}
		if i == 1 && failure != nil && failure.Value != nil {
			t.Fatal("invented a connection result")
		}
	}
	manifest := Manifest{Falco: []RuntimeRule{{Rule: Rule{ID: "read"}, Match: "credential_read"}}}
	if RuleCatalog(manifest, "abc").Plans[0].ID != catalog.Plans[0].ID {
		t.Fatal("validation and investigation disagree")
	}
}
