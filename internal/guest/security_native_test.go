package guest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/security"
)

// A native rule's condition stays in the reviewed file. The final override
// controls the local engine's output without interpolating any tool contents.
func TestNativeMonitorOutput(t *testing.T) {
	s := runtimeSensor{Revision: 2, Phase: security.Interactive, ContainerID: runtimeContainer, Rules: []security.RuntimeRule{{Rule: security.Rule{ID: "native-1", Name: "Container file"}, Match: "native_runtime", Native: &security.NativeFile{YAML: "output: %fd.name"}}}}
	data, err := runtimeCatalog(s.Rules, "/tmp/test")
	if err != nil || !strings.Contains(string(data), `"override":{"output":"replace"}`) || strings.Contains(string(data), "%fd.name") {
		t.Fatalf("runtimeCatalog(native)=%s, %v, want output-only override", data, err)
	}
	line := strings.Replace(string(runtimeLine("Container file", runtimeContainer, "canary")), `"message":"Container file"`, `"message":"shiftbox_native"`, 1)
	e, ok, err := s.observe([]byte(line))
	if !ok || err != nil || e.RuleID != "native-1" || e.ReasonCode != "native_runtime" || e.Process != "unknown" {
		t.Fatalf("native observe=%+v, %t, %v, want safe named detection", e, ok, err)
	}
	if _, ok, _ := s.observe([]byte(strings.Replace(line, runtimeContainer, "bad0bad0bad0", 1))); ok {
		t.Error("native observe(other container) matched, want no event")
	}
}

// In Monitor the plugin proceeds with every request. Only an active rule's
// sanitized identifier and would-be decision can reach the occurrence queue.
func TestNativeAgentMonitor(t *testing.T) {
	var events []security.Event
	a := agentMonitor{mode: security.Monitor, revision: 3, emit: func(e security.Event) { events = append(events, e) }, rules: []security.AgentRule{
		{Rule: security.Rule{ID: "first", Name: "Private file"}, Action: security.Deny, Native: &security.NativeFile{YAML: "output: %tool.input"}},
		{Rule: security.Rule{ID: "second", Name: "Protected file"}, Action: security.Ask},
	}}
	if len(effectiveAgentRules(a.rules)) != 2 {
		t.Fatal("native rules incorrectly combined")
	}
	for _, rule := range []string{"shiftbox-seen", "Unknown", "Private file", "Protected file"} {
		line := []byte(`{"time":"2026-12-14T12:00:00Z","rule":"` + rule + `","source":"coding_agent","output_fields":{"tool.use_id":"event","tool.input":"SECRET_CANARY"}}`)
		a.nativeAlert(line)
		a.nativeAlert([]byte(strings.Replace(string(line), `"event"`, `"probe"`, 1)))
	}
	raw, _ := json.Marshal(events)
	if len(events) != 2 || events[0].Decision != security.WouldBlock || events[1].Decision != security.WouldAsk || strings.Contains(string(raw), "SECRET_CANARY") {
		t.Fatalf("nativeAlert returned %s, want two sanitized monitor events", raw)
	}
}

// Native mode keeps file context inside the isolated monitor and discards
// session strings and the hook's unrelated input.
func TestNativeHookContext(t *testing.T) {
	root := t.TempDir()
	in := []byte(`{"hook_event_name":"PreToolUse","cwd":"` + root + `","session_id":"SECRET_CANARY","tool_name":"Edit","tool_input":{"file_path":"demo.yml","old_string":"before","description":"SECRET_CANARY"}}`)
	req, err := nativeHook(root, in)
	raw, _ := json.Marshal(req)
	if err != nil || req.Target != root+"/demo.yml" || req.Cwd != root || strings.Contains(string(raw), "SECRET_CANARY") {
		t.Fatalf("nativeHook(Edit) returned %v, want a bounded file request", err)
	}
}

// Equal basenames in different directories must not collide. The supplemental
// overrides must remain the final file after every selected native document.
func TestNativeFileOrder(t *testing.T) {
	file := &security.NativeFile{Path: "a/rules.yaml", YAML: "first", Additional: []security.NativeFile{{Path: "b/rules.yaml", YAML: "second"}, {Path: "c/rules.yml", YAML: "third"}}}
	cfg := map[string]any{}
	end := filepath.Join(t.TempDir(), "overrides.yaml")
	if err := nativeRules(cfg, end, file); err != nil {
		t.Fatal(err)
	}
	paths := cfg["rules_files"].([]string)
	if len(paths) != 4 || paths[3] != end {
		t.Fatalf("rules_files=%v, want three files then output overrides", paths)
	}
	for i, want := range []string{"first", "second", "third"} {
		got, err := os.ReadFile(paths[i])
		if err != nil || string(got) != want || filepath.Ext(paths[i]) != ".yaml" {
			t.Fatalf("file %d=%q, %v, want %q in YAML", i, got, err, want)
		}
	}
}

// The watch response carries files inside the rules. Rebuild their selection
// before checking the pinned digest, including after an on-disk restart.
func TestNativeMonitorOffer(t *testing.T) {
	f := []security.NativeFile{{Path: "defs/list.yaml", YAML: "- list: tools\n  items: [git]\n"}, {Path: "runtime.yaml", YAML: "- rule: Process\n  desc: Process\n  condition: proc.name in (tools)\n  output: Process\n  priority: WARNING\n"}}
	p := []security.NativeFile{{Path: "agent.yaml", YAML: "- rule: Agent\n  source: coding_agent\n  desc: Agent\n  condition: tool.name=Edit\n  output: Agent\n  priority: WARNING\n"}}
	if dir := os.Getenv("SHIFTBOX_TEST_NATIVE_RULES"); dir != "" {
		load := func(paths ...string) []security.NativeFile {
			var files []security.NativeFile
			for _, path := range paths {
				raw, err := os.ReadFile(filepath.Join(dir, path))
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, security.NativeFile{Path: path, YAML: string(raw)})
			}
			return files
		}
		f = load("falco_rules.yaml", "falco-incubating_rules.yaml", "falco-sandbox_rules.yaml")
		p = load("coding_agents_rules.yaml")
	}
	m, err := security.NativeFiles(f, p)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := security.ManifestDigest(m)
	if err != nil {
		t.Fatal(err)
	}
	offer := RuntimeOffer{Generation: 1, Revision: 1, Repository: "https://github.com/example/rules.git", Commit: strings.Repeat("a", 40), Label: "refs/heads/main", Mode: security.Monitor, Digest: digest, Rules: m.Falco, Agent: m.Prempti}
	data, err := json.Marshal(offer)
	var received RuntimeOffer
	if err != nil || json.Unmarshal(data, &received) != nil || !validOffer(received) {
		t.Fatal("guest rejected the issued native monitor offer")
	}
	state := t.TempDir()
	probes, reports := 0, 0
	coordinator := func() *SecurityCoordinator {
		return &SecurityCoordinator{
			StateDir: state,
			Stage: func(context.Context, RuntimeOffer, func(security.Event)) (*SecurityPair, error) {
				return &SecurityPair{
					Probe: func(context.Context) error { probes++; return nil },
					Stop:  func() {},
				}, nil
			},
			Report: func(_ context.Context, o RuntimeOffer, code string) error {
				if code != "" || o.Digest != digest || o.Mode != security.Monitor {
					t.Fatalf("unexpected native receipt %q for mode %q", code, o.Mode)
				}
				reports++
				return nil
			},
		}
	}
	if err := coordinator().Apply(t.Context(), received); err != nil {
		t.Fatal(err)
	}
	restarted := coordinator()
	if err := restarted.Restore(t.Context(), offer.Generation); err != nil {
		t.Fatal(err)
	}
	if probes != 2 || reports != 2 || restarted.Current().Digest != digest {
		t.Fatalf("expected validated activation and recovery, got %d probes and %d reports", probes, reports)
	}
	// Switching modes reuses the ordered files and digest.
	received.Mode = security.Enforce
	if !validOffer(received) || received.adapterMode() != nativeEnforce {
		t.Fatal("native enforcement unavailable")
	}
	received.Rules[0].Native.Additional[0].Path = "changed.yml"
	if validOffer(received) {
		t.Fatal("accepted a modified selection")
	}
}
