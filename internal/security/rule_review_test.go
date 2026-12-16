package security

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

// A helper-only first file must not shift rule attribution or expose the original YAML.
func TestRuleDescriptions(t *testing.T) {
	m, err := NativeFiles([]NativeFile{{Path: "helpers.yaml", YAML: "- list: things\n  items: [one]"}, {Path: "runtime.yaml", YAML: "- rule: Alert\n  desc: File access\n  condition: privatePredicate\n  output: privateTemplate\n  tags: [files, host]\n  priority: WARNING"}}, []NativeFile{{Path: "agent.yaml", YAML: "- rule: Alert\n  desc: Tool use\n  source: coding_agent\n  condition: privatePredicate\n  output: privateTemplate\n  priority: NOTICE"}})
	if err != nil {
		t.Fatal(err)
	}
	details := RuleDescriptions(m)
	f := details[m.Falco[0].ID]
	if len(details) != 2 || f.File != "runtime.yaml" || f.Description != "File access" || f.Priority != "WARNING" || strings.Join(f.Tags, ",") != "files,host" || details[m.Prempti[0].ID].File != "agent.yaml" {
		t.Fatal(details)
	}
	b, err := json.Marshal(details)
	if err != nil || strings.Contains(string(b), "private") {
		t.Fatal("review leaked engine inputs")
	}
}

// Source inspection must preserve folded text, templates and optional fields even
// before the administrator fixes a missing condition. Adjacent helpers stay out.
func TestInspectRuleSource(t *testing.T) {
	rule := "- rule: Directory traversal monitored file read\n  desc: >\n    First line\n    second line\n  enabled: false\n  output: 'file=%fd.name'\n  priority: WARNING\n  tags: [host, files]\n"
	doc := "- list: private_helper\n  items: [a]\n" + rule + "# adjacent comment\n- macro: other\n  condition: something\n- rule: Second\n  desc: Another\n  condition: ok\n"
	rows, err := InspectFiles([]NativeFile{{Path: "a.yaml", YAML: doc}}, nil)
	if err != nil || len(rows) != 2 || rows[0].YAML != rule || rows[0].Description != "First line second line" || rows[0].Enabled || !rows[1].Enabled || rows[0].Priority != "WARNING" {
		t.Fatalf("%+v %v", rows, err)
	}
}

// Do not label a malformed flag as enabled or silently omit a second document.
func TestInspectAmbiguousSource(t *testing.T) {
	for _, src := range []string{"- rule: One\n  enabled: invalid\n", "- rule: One\n---\n- rule: Two\n"} {
		if _, err := InspectFiles([]NativeFile{{Path: "test.yaml", YAML: src}}, nil); err == nil {
			t.Error("accepted ambiguous source")
		}
	}
}
