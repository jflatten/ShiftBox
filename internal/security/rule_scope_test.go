package security

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An installation can load helpers before a rule file. A disabled rule or
// an unused macro must not make the active policy look incomplete.
func TestPremptiScope(t *testing.T) {
	helpers := `- macro: write
  condition: tool.name in (Write, Edit)
- macro: codex
  condition: tool.name=apply_patch and tool.patch_op=Update
- macro: writes
  condition: write or codex
- macro: hidden
  condition: agent.transcript_path contains "DO_NOT_SEND"
- list: readers
  items: [Read, Grep]
- list: outside
  items: [/etc/, /tmp/]
`
	cases := []struct{ condition, early, expanded string }{
		{"writes", "supported", "supported"},
		{"codex", "inapplicable", "inapplicable"},
		{"agent.name=codex and hidden", "inapplicable", "inapplicable"},
		{"agent.os=windows or agent.os=macos", "inapplicable", "inapplicable"},
		{"not (agent.name=codex) and write", "supported", "supported"},
		{"(agent.os=linux and write) or (agent.os=windows and hidden)", "supported", "supported"},
		{"tool.name in (Edit, Read)", "partial", "supported"},
		{"tool.name in (readers)", "unsupported", "supported"},
		{`write and tool.input contains "DO_NOT_SEND"`, "partial", "supported"},
		{`tool.name=Bash and tool.input_command contains "and agent.name=other"`, "unsupported", "supported"},
		{`tool.name=Glob and tool.input contains "/.aws/"`, "unsupported", "supported"},
		{`tool.name=WebFetch and tool.input_url contains "/private/"`, "unsupported", "partial"},
		{`write and tool.real_file_path startswith "/tmp/"`, "unsupported", "unsupported"},
		{`write and (tool.real_file_path pmatch (outside) or tool.file_name = ".env")`, "partial", "partial"},
		{`tool.name=WebFetch and tolower(tool.input_url) regex "^https://example[.]com([/?#].*)?$"`, "unsupported", "supported"},
		{`write and tool.file_path = "~/.claude/settings.json"`, "unsupported", "unsupported"},
		{`write and tool.file_path endswith "/.claude/settings.json"`, "partial", "partial"},
		{`write and tool.real_file_path = "/etc/profile"`, "unsupported", "unsupported"},
		{`write and not tool.real_file_path startswith val(agent.real_cwd_prefix)`, "partial", "partial"},
		{`write and tool.real_file_path endswith "/.github/workflows/build.yml"`, "supported", "supported"},
		{"hidden", "unsupported", "unsupported"},
		{"write or hidden", "partial", "partial"},
		{"tool.name=UnsupportedTool", "unsupported", "unsupported"},
		{"tool.name=Edit and plugin.unrecognized exists", "unsupported", "unsupported"},
	}
	for _, tc := range cases {
		t.Run(tc.condition, func(t *testing.T) {
			rules := strings.Replace(agentYAML, "tool.name=Write", tc.condition, 1)
			rules = strings.Replace(rules, "condition: tool.name=Read", "enabled: false\n  condition: hidden", 1)
			m, err := NativeFiles([]NativeFile{{Path: "f.yaml", YAML: runtimeYAML}}, []NativeFile{{Path: "helpers.yaml", YAML: helpers}, {Path: "p.yaml", YAML: rules}})
			if err != nil {
				t.Fatal(err)
			}
			for expanded, want := range map[bool]string{true: tc.expanded, false: tc.early} {
				got := AnalyzePrempti(m.Prempti, expanded)
				if len(got) != 1 || got[0].Name != "Agent write" || got[0].Status != want || got[0].Reasons == nil || (want != "supported" && len(got[0].Reasons) == 0) || strings.Contains(fmt.Sprint(got), "DO_NOT_SEND") {
					t.Errorf("expanded=%v, got %+v, want one %s rule without raw values", expanded, got, want)
				}
			}
		})
	}
}

// Cyclic or missing helpers and a damaged snapshot cannot establish coverage.
func TestPremptiScopeUnknown(t *testing.T) {
	for _, raw := range []string{"- macro: cyclic\n  condition: cyclic\n- rule: Test\n  condition: cyclic", "- rule: Test\n  condition: missing_helper", "["} {
		got := AnalyzePrempti([]AgentRule{{Rule: Rule{Name: "Test"}, Native: &NativeFile{YAML: raw}}}, true)
		if len(got) != 1 || got[0].Status == "supported" || len(got[0].Reasons) == 0 {
			t.Errorf("unresolved coverage = %+v", got)
		}
	}
}

// Exercise the pinned upstream file locally without fetching a moving ref in CI.
func TestPremptiScopeUpstream(t *testing.T) {
	d := os.Getenv("SHIFTBOX_TEST_NATIVE_RULES")
	if d == "" {
		t.Skip("optional native fixture")
	}
	raw, err := os.ReadFile(filepath.Join(d, "coding_agents_rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := NativeManifest("f.yaml", "p.yaml", []byte(runtimeYAML), raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []bool{false, true} {
		counts := map[string]int{}
		results := AnalyzePrempti(m.Prempti, v)
		for _, scope := range results {
			counts[scope.Status]++
			if v && scope.Status != "supported" {
				t.Log(scope)
			}
		}
		t.Log(v, counts)
		if len(results) != len(m.Prempti) || counts["supported"] == 0 || counts["unsupported"] == 0 {
			t.Error("expected per-rule results for the active file")
		}
	}
}
