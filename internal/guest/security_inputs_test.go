package guest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/security"
)

// A retained checkout upgrades only the managed matcher. A second installation
// is a no-op, and a group containing a developer hook cannot be widened.
func TestNativeHookUpgrade(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".claude")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "settings.local.json")
	for _, other := range []string{"", `,{"type":"command","command":"other"}`} {
		before := []byte(`{"env":{"OTHER":"keep"},"hooks":{"PreToolUse":[{"matcher":"^(Edit|Write)$","hooks":[{"type":"command","command":"` + hookCommand + `","timeout":10}` + other + `]}]}}`)
		if err := os.WriteFile(file, before, 0600); err != nil {
			t.Fatal(err)
		}
		if registration(root, false) == nil {
			t.Fatal("old matcher marked current")
		}
		err := InstallSecurityHook(root)
		after, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if other != "" {
			if err == nil || !bytes.Equal(before, after) {
				t.Fatal("modified shared hook group")
			}
			continue
		}
		if err != nil || registration(root, false) != nil || InstallSecurityHook(root) != nil {
			t.Fatalf("upgrade failed: %v", err)
		}
		again, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(after, again) || bytes.Count(after, []byte(hookCommand)) != 1 || !bytes.Contains(after, []byte("^(Edit|Write|Read|Glob|Grep|WebFetch|Bash)$")) || !bytes.Contains(after, []byte("keep")) {
			t.Fatal("managed matcher did not upgrade cleanly")
		}
	}
}

// Only tool-specific fields may reach the private plugin. Unrelated options,
// prompts, descriptions and full URLs must stay out of both broker messages.
func TestNativeHookInputs(t *testing.T) {
	root := t.TempDir()
	for _, test := range []struct{ tool, input, key, target string }{
		{"Bash", `{"command":"printf example","description":"CANARY"}`, "command", "printf example"},
		{"Read", `{"file_path":"fixtures/.env","content":"CANARY"}`, "file_path", root + "/fixtures/.env"},
		{"Glob", `{"path":"fixtures/.aws/","description":"CANARY"}`, "path", root + "/fixtures/.aws"},
		{"Grep", `{"description":"CANARY"}`, "path", root},
		{"WebFetch", `{"url":"https://user:CANARY@EXAMPLE.org:8080/CANARY?token=CANARY#CANARY","prompt":"CANARY"}`, "url", "https://example.org"},
		{"WebFetch", `{"url":"http://[::1]:8080/foo"}`, "url", "http://[::1]"},
	} {
		raw := []byte(fmt.Sprintf(`{"hook_event_name":"PreToolUse","tool_name":%q,"tool_input":%s,"cwd":%q,"session_id":"CANARY"}`, test.tool, test.input, root))
		r, err := nativeHook(root, raw)
		if err != nil || !r.validFor(true) || r.valid() || r.Target != test.target || r.Tool != test.tool {
			t.Fatalf("%s invalid native projection: %v", test.tool, err)
		}
		if _, err := cleanHook(root, raw); err == nil {
			t.Errorf("legacy accepted %s", test.tool)
		}
		encoded, err := json.Marshal(r)
		if err != nil || bytes.Contains(encoded, []byte("CANARY")) {
			t.Fatal("sensitive broker request")
		}
		addr := filepath.Join(enforceDirectory(t, security.Monitor), "plugin.sock")
		var got struct {
			ID    string
			Event struct {
				Input map[string]string `json:"tool_input"`
			} `json:"event"`
		}
		done := serveEnforceOnce(t, addr, func(c net.Conn) {
			if json.NewDecoder(c).Decode(&got) == nil {
				fmt.Fprintf(c, `{"id":%q,"decision":"defer"}`, got.ID)
			}
		})
		d, err := brokerRequest(t.Context(), addr, r)
		<-done
		if err != nil || d != security.Defer || len(got.Event.Input) != 1 || got.Event.Input[test.key] != test.target {
			t.Fatalf("%s private plugin got wrong field", test.tool)
		}
	}
}

// Reject unsupported schemes and out-of-project reads. Check the private
// socket independently so callers cannot bypass stripping URL components.
func TestNativeInputBoundary(t *testing.T) {
	root := t.TempDir()
	for _, item := range []struct{ tool, input string }{
		{"WebFetch", `{"url":"file:///tmp/demo"}`},
		{"WebFetch", `{"url":"https:///no-host"}`},
		{"Grep", `{"path":"../private"}`},
		{"Glob", `{"path":"/outside"}`},
		{"Read", `{"file_path":"../private"}`},
		{"Bash", `{"command":""}`},
		{"Bash", `{"command":"a\u0000b"}`},
		{"Bash", `{"command":"` + strings.Repeat("x", 4097) + `"}`},
	} {
		raw := fmt.Sprintf(`{"hook_event_name":"PreToolUse","tool_name":%q,"tool_input":%s,"cwd":%q}`, item.tool, item.input, root)
		if _, err := nativeHook(root, []byte(raw)); err == nil {
			t.Errorf("accepted invalid %s", item.tool)
		}
	}
	for _, url := range []string{"https://name:secret@example.org", "https://example.org?token=value", "https://example.org/path", "https://example.org#fragment", "https://[::1%25local]", "https://" + strings.Repeat("x", 4100)} {
		if (hookRequest{Tool: "WebFetch", Cwd: root, Target: url}).validFor(true) {
			t.Error("unsafe URL reached private socket")
		}
	}
}

// After rollback to Enforce, native-only tools must not be denied, classified,
// or counted as interception evidence, even when the legacy listener is down.
func TestNativeOnlyToolsAfterRollback(t *testing.T) {
	for _, online := range []bool{false, true} {
		dir := enforceDirectory(t, security.Enforce)
		a := &agentMonitor{mode: security.Enforce}
		var done <-chan struct{}
		if online {
			done = serveEnforceOnce(t, filepath.Join(dir, "security.sock"), func(c net.Conn) { a.handle(t.Context(), c) })
		}
		got := enforceResponse(t, dir, t.TempDir(), "Read", "test.txt")
		if online {
			<-done
		}
		if got != security.Defer || a.failed || a.observed {
			t.Errorf("legacy listener online=%t, got %s failed=%t observed=%t", online, got, a.failed, a.observed)
		}
	}
}

// A native Monitor request traverses both Unix sockets. Only the approved
// fields for that tool may reach the worker, including empty text and false.
func TestPrivateMonitorOptions(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	file := filepath.Join(root, "fixture")
	// HTML-sensitive characters expand sixfold on the JSON socket.
	large := strings.Repeat("&", 100<<10)
	for _, tc := range []struct {
		tool        string
		input, want map[string]any
	}{
		{"Edit", map[string]any{"file_path": "fixture", "old_string": "OLD", "new_string": "", "replace_all": false, "content": "UNRELATED"}, map[string]any{"file_path": file, "old_string": "OLD", "new_string": "", "replace_all": false}},
		{"Write", map[string]any{"file_path": "fixture", "content": large, "pattern": "UNRELATED"}, map[string]any{"file_path": file, "content": large}},
		{"Bash", map[string]any{"command": "echo fixture", "dangerouslyDisableSandbox": true, "content": "UNRELATED"}, map[string]any{"command": "echo fixture", "dangerouslyDisableSandbox": true}},
		{"Glob", map[string]any{"pattern": "**/example", "url": "UNRELATED"}, map[string]any{"pattern": "**/example", "path": root}},
		{"Grep", map[string]any{"pattern": "needle", "path": "fixture", "command": "UNRELATED"}, map[string]any{"pattern": "needle", "path": file}},
		{"Read", map[string]any{"file_path": "fixture", "content": "UNRELATED"}, map[string]any{"file_path": file}},
		{"WebFetch", map[string]any{"url": "https://example.org/UNRELATED", "prompt": "UNRELATED"}, map[string]any{"url": "https://example.org"}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			dir := enforceDirectory(t, security.Monitor)
			a := &agentMonitor{mode: security.Monitor, rules: []security.AgentRule{{Native: &security.NativeFile{}}}, socket: filepath.Join(dir, "worker.sock")}
			var got struct {
				ID    string
				Event struct {
					Input map[string]any `json:"tool_input"`
				} `json:"event"`
			}
			worker := serveEnforceOnce(t, a.socket, func(c net.Conn) {
				if json.NewDecoder(c).Decode(&got) == nil {
					fmt.Fprintf(c, `{"id":%q,"decision":"defer"}`, got.ID)
				}
			})
			broker := serveEnforceOnce(t, filepath.Join(dir, "security.sock"), func(c net.Conn) { a.handle(t.Context(), c) })
			tc.input["env"] = map[string]string{"TOKEN": "UNRELATED"}
			raw, err := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tc.tool, "tool_input": tc.input, "cwd": root})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			runSecurityHookAt(bytes.NewReader(raw), &out, dir)
			<-broker
			if a.failed || !a.observed || out.Len() != 0 {
				t.Fatal("native monitor did not defer")
			}
			<-worker
			if !reflect.DeepEqual(got.Event.Input, tc.want) {
				t.Fatal("unexpected private worker projection")
			}
			if tc.tool == "Write" || tc.tool == "Edit" {
				legacy, err := cleanHook(root, raw)
				if err != nil || legacy != (hookRequest{Tool: tc.tool, Target: targetKey("fixture")}) {
					t.Fatal("private fields reached legacy request")
				}
			}
		})
	}
}

// Oversized edits must not be partially evaluated. Neither field alone
// exceeds the budget, but together they must be rejected.
func TestPrivateMonitorLimits(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		tool  string
		input map[string]any
	}{
		{"Edit", map[string]any{"file_path": "test", "old_string": strings.Repeat("x", 128<<10), "new_string": strings.Repeat("y", (128<<10)+1)}},
		{"Write", map[string]any{"file_path": "test", "content": strings.Repeat("x", (256<<10)+1)}},
		{"Grep", map[string]any{"pattern": strings.Repeat("x", 4097)}},
		{"Bash", map[string]any{"command": "pwd", "dangerouslyDisableSandbox": "true"}},
	} {
		raw, err := json.Marshal(map[string]any{"tool_name": tc.tool, "hook_event_name": "PreToolUse", "cwd": root, "tool_input": tc.input})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := nativeHook(root, raw); err == nil {
			t.Errorf("%s accepted invalid private input", tc.tool)
		}
	}
}

// The broker accepts only fields belonging to the requested tool, even
// when a caller sends a handcrafted request directly to its Unix socket.
func TestPrivateMonitorSocketBoundary(t *testing.T) {
	root := t.TempDir()
	text := "canary"
	tooLarge := strings.Repeat("x", (256<<10)+1)
	for _, tc := range []struct {
		tool    string
		options privateToolOptions
	}{
		{"Read", privateToolOptions{Content: &text}},
		{"Grep", privateToolOptions{NewString: &text}},
		{"Edit", privateToolOptions{Content: &text}},
		{"Write", privateToolOptions{Content: &tooLarge}},
	} {
		if (hookRequest{Tool: tc.tool, Cwd: root, Target: root + "/file", privateToolOptions: tc.options}).validFor(true) {
			t.Errorf("private socket accepted out-of-scope %s fields", tc.tool)
		}
	}
	if (hookRequest{Tool: "Write", Target: targetKey("file"), privateToolOptions: privateToolOptions{Content: &text}}).valid() {
		t.Fatal("legacy socket accepted native fields")
	}
}

// One worker request can match both action tags. Only the strongest verified
// decision reaches Claude and the reviewer, even if the broker disagrees.
func TestNativeEnforceActions(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	for _, tc := range []struct {
		matches     []string
		reply, want string
		bad         bool
	}{
		{nil, "defer", "", false}, {[]string{"observe"}, "defer", "", false},
		{[]string{"prompt"}, "ask", "ask", false}, {[]string{"prompt", "block"}, "deny", "deny", false},
		{[]string{"block", "prompt"}, "deny", "deny", false}, {[]string{"block"}, "ask", "deny", true},
		{[]string{"unknown"}, "defer", "deny", true},
	} {
		dir := enforceDirectory(t, nativeEnforce)
		var events []security.Event
		a := &agentMonitor{mode: security.Enforce, socket: filepath.Join(dir, "worker.sock"), emit: func(e security.Event) { events = append(events, e) }}
		for name, action := range map[string]security.Decision{"observe": security.Defer, "prompt": security.Ask, "block": security.Deny} {
			a.rules = append(a.rules, security.AgentRule{Rule: security.Rule{ID: name, Name: name}, Action: action, Native: &security.NativeFile{}})
		}
		worker := serveEnforceOnce(t, a.socket, func(c net.Conn) {
			var got struct {
				ID    string
				Event struct {
					UseID string `json:"tool_use_id"`
				}
			}
			if json.NewDecoder(c).Decode(&got) != nil {
				return
			}
			for _, name := range append(tc.matches, "shiftbox-seen") {
				a.nativeAlert([]byte(fmt.Sprintf(`{"time":"2026-12-16T00:00:00Z","source":"coding_agent","rule":%q,"output_fields":{"tool.use_id":%q}}`, name, got.Event.UseID)))
			}
			fmt.Fprintf(c, `{"id":%q,"decision":%q}`, got.ID, tc.reply)
		})
		broker := serveEnforceOnce(t, filepath.Join(dir, "security.sock"), func(c net.Conn) { a.handle(t.Context(), c) })
		var out bytes.Buffer
		runSecurityHookAt(strings.NewReader(fmt.Sprintf(`{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":%q,"tool_input":{"command":"echo PRIVATE"}}`, root)), &out, dir)
		<-broker
		<-worker
		if a.failed != tc.bad || (tc.want == "" && out.Len() != 0) || tc.want != "" && !strings.Contains(out.String(), `"permissionDecision":"`+tc.want+`"`) || strings.Contains(out.String(), "PRIVATE") {
			t.Fatalf("%v got %s failed %t", tc, out.String(), a.failed)
		}
		if tc.bad || len(tc.matches) == 0 {
			if len(events) != 0 {
				t.Fatal(events)
			}
		} else if len(events) != 1 || string(events[0].Decision) != tc.reply || events[0].SessionRef != "" {
			t.Fatal(events)
		}
	}
}

// Native-only tools still need a decision during a broker restart.
func TestNativeEnforceDisconnected(t *testing.T) {
	dir := enforceDirectory(t, nativeEnforce)
	var out bytes.Buffer
	runSecurityHookAt(strings.NewReader(`{"hook_event_name":"PreToolUse","tool_name":"Glob"}`), &out, dir)
	if !strings.Contains(out.String(), `"deny"`) {
		t.Fatal("missing fallback denial")
	}
}
