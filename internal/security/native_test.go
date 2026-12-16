package security

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const runtimeYAML = `- required_engine_version: 0.57.0
- list: binaries
  items: [git]
- macro: binary
  condition: proc.name in (binaries)
- rule: Git running
  desc: Git runs
  condition: evt.type=execve and binary
  output: 'Git %proc.name'
  priority: ERROR
- rule: Disabled rule
  desc: Never enabled
  enabled: false
  condition: binary
  output: Disabled
  priority: DEBUG
`
const agentYAML = `- rule: Agent write
  source: coding_agent
  desc: File write
  condition: tool.name=Write
  priority: WARNING
  output: Alert
  tags: [coding_agent_ask]
- rule: Agent activity
  source: coding_agent
  desc: File activity
  condition: tool.name=Read
  priority: NOTICE
  output: Observed
  tags: []
`

// A native offer must retain its exact file bytes and reject a modified
// controller index even if the modified metadata is otherwise well formed.
func TestNativePolicyIndex(t *testing.T) {
	m, err := NativeManifest("nested/f.yaml", "agent.yml", []byte(runtimeYAML), []byte(agentYAML))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Falco) != 2 || len(m.Prempti) != 2 || m.Falco[0].Native.YAML != runtimeYAML || m.Prempti[0].Native.YAML != agentYAML || m.Falco[1].Native != nil || m.Prempti[1].Native != nil || !m.Falco[1].Disabled || m.Falco[0].Severity != High || m.Prempti[0].Action != Ask || m.Prempti[1].Action != Defer {
		t.Fatal("native index did not preserve enabled states, action tags or source files")
	}
	digest, err := ManifestDigest(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Falco[0].Native.YAML += "\n"
	if d, err := ManifestDigest(m); err != nil || d == digest {
		t.Errorf("ManifestDigest(changed native bytes) = %q, %v, want distinct digest", d, err)
	}
	m.Prempti[0].Action = Deny
	if _, err := ManifestDigest(m); err == nil {
		t.Error("ManifestDigest(tampered action) accepted")
	}
}

// Reject wrong source, malformed documents, duplicate names and ambiguous
// paths without ever returning parser diagnostics or the user's rule text.
func TestNativePolicyValidation(t *testing.T) {
	for _, v := range []struct{ path, source string }{
		{"../escape.yml", agentYAML}, {"f.yaml", agentYAML}, {"p.txt", agentYAML},
		{"p.yml", runtimeYAML}, {"p.yaml", agentYAML + agentYAML}, {"p.yaml", agentYAML + "---\n[]"},
		{"p.yaml", strings.Replace(agentYAML, "coding_agent_ask", "coding_agent_ask, coding_agent_deny", 1)},
		{"p.yaml", strings.Replace(agentYAML, "priority: WARNING", "priority: WARNING\n  priority: DEBUG", 1)},
		{"p.yaml", "- rule: [" + canary},
		{"p.yaml", strings.Replace(agentYAML, "Agent write", "shiftbox-seen", 1)},
		{"p.yaml", strings.Replace(agentYAML, "Agent write", "shiftbox_detection_probe", 1)},
		{"p.yaml", strings.Replace(agentYAML, "Agent write", `" Agent write "`, 1)},
	} {
		_, err := NativeManifest("f.yaml", v.path, []byte(runtimeYAML), []byte(v.source))
		var invalid *RuleError
		if !errors.As(err, &invalid) || strings.Contains(err.Error(), canary) {
			t.Errorf("NativeManifest(%q, %d bytes) = %v, want safe rule error", v.path, len(v.source), err)
		}
	}
}

// Monitor can report a matched decision without granting authority to enforce.
// Disabled rules cannot be forged by a reporting guest.
func TestNativeEventPolicy(t *testing.T) {
	m, err := NativeManifest("f.yaml", "p.yml", []byte(runtimeYAML), []byte(agentYAML))
	if err != nil {
		t.Fatal(err)
	}
	p := issuedPolicy{Mode: Monitor, Confirmed: sql.NullInt64{Valid: true}, Runtime: m.Falco, Agent: m.Prempti}
	for _, v := range []struct {
		e  Event
		ok bool
	}{
		{Event{Source: Falco, RuleID: m.Falco[0].ID, ReasonCode: "native_runtime", ResourceClass: "runtime", Kind: Runtime, Decision: Detected, Phase: Running}, true},
		{Event{Source: Falco, RuleID: m.Falco[1].ID, ReasonCode: "native_runtime", ResourceClass: "runtime", Kind: Runtime, Decision: Detected, Phase: Running}, false},
		{Event{Source: Prempti, RuleID: m.Prempti[0].ID, ReasonCode: "native_agent", ResourceClass: "tool", Kind: PolicyDecision, Decision: WouldAsk, Phase: Interactive}, true},
		{Event{Source: Prempti, RuleID: m.Prempti[1].ID, ReasonCode: "native_agent", ResourceClass: "tool", Kind: PolicyDecision, Decision: Defer, Phase: Interactive}, true},
		{Event{Source: Prempti, RuleID: m.Prempti[0].ID, ReasonCode: "native_agent", ResourceClass: "tool", Kind: PolicyDecision, Decision: Ask, Phase: Interactive}, false},
	} {
		_, alert, err := p.match(v.e)
		if (v.e.validEvidence() && err == nil && alert) != v.ok {
			t.Errorf("match(%+v) = %v, %v, want accepted %v", v.e, alert, err, v.ok)
		}
	}
}

// Run the same digest validation over an operator-supplied upstream rulesets
// without depending on network access or mutable upstream files in CI.
func TestNativeUpstreamPair(t *testing.T) {
	dir := os.Getenv("SHIFTBOX_TEST_NATIVE_RULES")
	if dir == "" {
		t.Skip("optional native policy fixtures")
	}
	const falco = "falco-sandbox_rules.yaml"
	const prempti = "coding_agents_rules.yaml"
	read := func(name string) []byte {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var files []NativeFile
	for _, path := range []string{"falco_rules.yaml", "falco-incubating_rules.yaml", falco} {
		files = append(files, NativeFile{Path: path, YAML: string(read(path))})
	}
	m, err := NativeFiles(files, []NativeFile{{Path: prempti, YAML: string(read(prempti))}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseManifest("100644", raw); err != nil {
		t.Fatal(err)
	}
	// The inspector should show each selected upstream declaration verbatim.
	inspected, err := InspectManifest(m)
	if err != nil || len(inspected) != len(m.Falco)+len(m.Prempti) {
		t.Fatal("incomplete inspection", err)
	}
	for _, rule := range inspected {
		if rule.Formatted || !strings.Contains(string(read(rule.File)), rule.YAML) || !strings.Contains(rule.YAML, rule.Name) || !strings.Contains(rule.YAML, "condition:") || !strings.Contains(rule.YAML, "output:") {
			t.Fatal("source mismatch", rule.Name)
		}
	}
	t.Logf("validated %d runtime and %d agent declarations in %d bytes", len(m.Falco), len(m.Prempti), len(raw))
}

// Arbitrary native predicates can mention multiple paths or tools. The
// detail plan must agree with the preview and never advertise fixed targets.
func TestNativeEvidencePlan(t *testing.T) {
	m, err := NativeManifest("f.yaml", "p.yml", []byte(runtimeYAML), []byte(agentYAML))
	if err != nil {
		t.Fatal(err)
	}
	events := []Evidence{
		{Source: Falco, Reason: "native_runtime", RuleID: m.Falco[0].ID, Commit: "abc"},
		{Source: Prempti, Reason: "native_agent", RuleID: m.Prempti[0].ID, Commit: "abc"},
	}
	detail := FindingCatalog(events)
	preview := RuleCatalog(m, "abc")
	for i, p := range detail.Plans {
		if p.ID != preview.Plans[i*2].ID {
			t.Errorf("native plan %d has inconsistent preview and detail", i)
		}
		for _, field := range p.Fields {
			switch field {
			case "falco:shiftbox.target", "falco:shiftbox.operation", "falco:shiftbox.location", "prempti:tool.file_path", "prempti:tool.name":
				t.Errorf("native plan contains fixed projection %q", field)
			}
		}
	}
}

// Source-local helpers may be repeated across files. All files participate
// in the digest, and a single source can independently select multiple rulesets.
func TestNativeFiles(t *testing.T) {
	f := []NativeFile{
		{Path: "helpers.yaml", YAML: "- list: binaries\n  items: [git]\n"},
		{Path: "f.yaml", YAML: runtimeYAML},
		{Path: "extra.yaml", YAML: strings.NewReplacer("Git running", "Git done", "Disabled rule", "Disabled 2").Replace(runtimeYAML)},
	}
	p := []NativeFile{{Path: "p.yml", YAML: agentYAML}, {Path: "more.yml", YAML: strings.ReplaceAll(agentYAML, "Agent", "Second")}}
	m, err := NativeFiles(f, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Falco) != 4 || len(m.Prempti) != 4 || len(m.Falco[0].Native.Additional) != 2 || m.Falco[0].Native.Additional[1].Path != "extra.yaml" || len(m.Prempti[0].Native.Additional) != 1 {
		t.Fatal("file set order lost")
	}
	d, err := ManifestDigest(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Prempti[0].Native.Additional[0].YAML += "\n"
	if d2, err := ManifestDigest(m); err != nil || d2 == d {
		t.Fatalf("additional file digest %q: %v", d2, err)
	}
	for _, files := range [][]NativeFile{
		nil, f[:1],
		{f[0], f[0], f[1]},
		{{Path: "p.yml", YAML: runtimeYAML}},
		{{Path: "other.yml", YAML: runtimeYAML, Additional: f}},
		{{Path: "other.yml", YAML: runtimeYAML}, f[1]},
	} {
		if _, err := NativeFiles(files, p); err == nil {
			t.Fatalf("unexpected acceptance of %d files", len(files))
		}
	}
}

// Enforce evidence must reach reviewers, while predictions and mismatched
// actions remain invalid for the same immutable rule.
func TestNativeEnforceEvidence(t *testing.T) {
	for _, decision := range []Decision{Ask, Deny} {
		p := issuedPolicy{Mode: Enforce, Confirmed: sql.NullInt64{Valid: true}, Agent: []AgentRule{{Rule: Rule{ID: "test"}, Action: decision}}}
		e := Event{Source: Prempti, RuleID: "test", ReasonCode: "native_agent", ResourceClass: "tool", Kind: PolicyDecision, Decision: decision, Phase: Interactive}
		if _, alert, err := p.match(e); !e.validEvidence() || err != nil || !alert {
			t.Fatalf("missing %s finding: %v", decision, err)
		}
		e.Decision = WouldAsk
		if _, _, err := p.match(e); err == nil {
			t.Fatal("accepted prediction in Enforce")
		}
	}
}
