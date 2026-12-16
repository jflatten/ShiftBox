package security_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestSyntheticHandoff checks the harness plumbing only. It cannot qualify a guest or seat.
func TestSyntheticHandoff(t *testing.T) {
	runHandoff(t, "self-test")
}

// TestLiveHandoff requires a staffed disposable guest with actual kernel and worker evidence.
func TestLiveHandoff(t *testing.T) {
	if os.Getenv("SHIFTBOX_SECURITY_LIVE") != "1" {
		t.Skip("live qualification requires SHIFTBOX_SECURITY_LIVE=1 on the disposable guest")
	}
	runHandoff(t, "qualify")
}

// TestRejectUnsafeEvidence ensures missing counters, mixed revisions and raw output fail closed.
func TestRejectUnsafeEvidence(t *testing.T) {
	const good = `{"kernel":["credential_read","security_write","container_control"],"monitor":"defer","staged":"A","failed":"A","active":"B","rss_kib":1,"cpu_ms":0,"drops":0,"raw":0}`
	if err := checkEvidence([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"missing predicate", "container_control", "security_write"},
		{"override", "defer", "allow"},
		{"early switch", `"staged":"A"`, `"staged":"B"`},
		{"no compensation", `"failed":"A"`, `"failed":"B"`},
		{"no activation", `"active":"B"`, `"active":"A"`},
		{"no memory", `"rss_kib":1`, `"rss_kib":0`},
		{"missing CPU", `"cpu_ms":0,`, ""},
		{"kernel drops", `"drops":0`, `"drops":1`},
		{"missing drops", `"drops":0,`, ""},
		{"raw records", `"raw":0`, `"raw":1`},
		{"null counter", `"raw":0`, `"raw":null`},
		{"duplicate", `"raw":0`, `"raw":1,"raw":0`},
		{"extra field", "}", `,"prompt":"canary"}`},
		{"extra output", "}", "} canary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if checkEvidence([]byte(strings.Replace(good, tc.from, tc.to, 1))) == nil {
				t.Error("accepted unsafe or incomplete evidence")
			}
		})
	}
}

func runHandoff(t *testing.T, mode string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", "handoff.sh", mode)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	// Never include worker diagnostics or rejected evidence in test reports.
	if err != nil {
		t.Fatalf("handoff %s failed (%v)", mode, err)
	}
	if stderr.Len() != 0 {
		t.Fatal("unexpected diagnostics from handoff")
	}
	if err := checkEvidence(output); err != nil {
		t.Fatal(err)
	}
}

func checkEvidence(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	invalid := errors.New("expected one sanitized evidence object with unique keys")
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return invalid
		}
		seen[key] = true
		switch key {
		case "kernel":
			var got []string
			if d.Decode(&got) != nil {
				return invalid
			}
			slices.Sort(got)
			if !slices.Equal(got, []string{"container_control", "credential_read", "security_write"}) {
				return errors.New("missing or unexpected kernel matches")
			}
		case "monitor", "staged", "failed", "active":
			want := map[string]string{"monitor": "defer", "staged": "A", "failed": "A", "active": "B"}
			var got string
			if d.Decode(&got) != nil || got != want[key] {
				return errors.New("unexpected handoff result for " + key)
			}
		case "rss_kib", "cpu_ms", "drops", "raw":
			var n *int64
			if d.Decode(&n) != nil || n == nil || *n < 0 || key == "rss_kib" && *n == 0 || (key == "drops" || key == "raw") && *n != 0 {
				return errors.New("invalid qualification counter for " + key)
			}
		default:
			return invalid
		}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || len(seen) != 9 {
		return invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return invalid
	}
	return nil
}

// TestHookOutage verifies the actual remote command preserves native prompts during broker loss.
func TestHookOutage(t *testing.T) {
	root := t.TempDir()
	for _, mode := range []string{"off", "monitor", "enforce"} {
		if err := os.WriteFile(root+"/.selection", []byte(mode+" down"), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "sh", "handoff.sh", "hook")
		cmd.Env = append(os.Environ(), "SHIFTBOX_TRIAL="+root)
		cmd.Stdin = strings.NewReader(`{"tool_name":"Edit","tool_input":{"file_path":"ordinary.txt","content":"private-canary"}}`)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s hook failed: %v", mode, err)
		}
		want := ""
		if mode == "enforce" {
			want = `{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny"}}`
		}
		if strings.TrimSpace(string(out)) != want {
			t.Errorf("%s produced unexpected hook output", mode)
		}
	}
}

// TestUnsafeWorkerOutput prevents a valid rule ID from disguising free text in local evidence.
func TestUnsafeWorkerOutput(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", `
import handoff, io
p = handoff.Pair(handoff.Path("/trial"), "A", True)
p.read(io.BytesIO(b'{"rule":"credential_read","priority":"Error","output":"untrusted text"}\n'), "runtime")
assert p.raw == 1 and not p.events
`)
	if err := cmd.Run(); err != nil {
		t.Fatal("unsafe worker output was not rejected")
	}
}

// TestBrokerAllowDefers keeps Prempti 0.2.1's no-match verdict from bypassing native prompts.
func TestBrokerAllowDefers(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", `
import handoff as h
root = h.Path.cwd()
h.request = lambda address, msg: {"id": msg["id"], "decision": "allow"}
event = {"tool_name": "Edit", "tool_input": {"file_path": "ordinary.txt"}}
for mode in ("monitor","enforce"):
    assert h.dispatch(root, mode, None, event) == "defer"
`)
	if err := cmd.Run(); err != nil {
		t.Fatal("no-match verdict changed native permissions")
	}
}

// TestSensorMetadata accepts Falco's clock field while rejecting payloads hidden in metadata.
func TestSensorMetadata(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", `
import handoff as h, io, json
p = h.Pair(h.Path("/trial"), "A", True)
def check(fields):
    event = dict(rule="credential_read", priority="Error", message="credential_read", output_fields=fields)
    p.read(io.BytesIO(json.dumps(event).encode()), "runtime")
check({"evt.time": 123456})
assert p.raw == 0 and len(p.events) == 1
check({"evt.time": "private"})
check({"correlation.id": "private"})
check({"tool.input": "private"})
assert p.events == [("credential_read","Error")] and p.raw == 3
`)
	if err := cmd.Run(); err != nil {
		t.Fatal("expected only the numeric clock field to pass")
	}
}

// TestShutdownCounters distinguishes fixed Falco totals from untrusted diagnostics and rule names.
func TestShutdownCounters(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", `
import handoff as h, io
p = h.Pair(h.Path("/trial"), "A", True)
p.read(io.BytesIO(b'Events detected: 10\nRule counts by severity:\nNOTICE: 10\nTriggered rules by rule name:\nfixture-Edit: 2\n'), "agent")
assert p.raw == 0
p.read(io.BytesIO(b'Events detected: 2 canary\nprivate: 10\nfixture-Edit: canary\n'), "agent")
assert p.raw == 3
`)
	if err := cmd.Run(); err != nil {
		t.Fatal("unexpected shutdown counter classification")
	}
}
