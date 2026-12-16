//go:build linux && security_trial

package guest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// TestPremptiLinux exercises the real source plugin in a disposable guest.
// These synthetic requests do not count as native Desktop observations.
func TestPremptiLinux(t *testing.T) {
	if _, err := os.Stat("/usr/local/lib/shiftbox/security/falco"); err != nil {
		t.Fatal("qualified worker required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	a := agentMonitor{rules: []security.AgentRule{
		{Rule: security.Rule{ID: "workflow-edit"}, Tool: "Edit", Path: ".github/workflows/demo.yml", Action: security.Deny},
		{Rule: security.Rule{ID: "review-write"}, Tool: "Write", Path: "review.txt", Action: security.Ask},
	}}
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = a.worker(ctx) }()
	defer func() { cancel(); <-stopped }()
	var address string
	for {
		select {
		case <-ctx.Done():
			t.Fatal("broker startup timed out")
		case <-stopped:
			t.Fatal("worker exited before readiness")
		case <-time.After(250 * time.Millisecond):
		}
		a.mu.Lock()
		address = a.socket
		a.mu.Unlock()
		if address != "" {
			if _, err := os.Stat(address); err == nil {
				break
			}
		}
	}
	for _, tc := range []struct {
		tool, path string
		want       security.Decision
	}{
		{"Edit", "ordinary.txt", security.Defer},
		{"Edit", ".github/workflows/demo.yml", security.Deny},
		{"Write", "review.txt", security.Ask},
	} {
		got, err := brokerRequest(ctx, address, hookRequest{Tool: tc.tool, Target: targetKey(tc.path)})
		if err != nil || got != tc.want {
			t.Fatalf("expected %s, got %s (%v)", tc.want, got, err)
		}
		b, record, bad := hookVerdict(security.Monitor, got, nil)
		if bad || len(b) != 0 {
			t.Fatal("non-neutral Monitor response")
		}
		t.Logf("Monitor %s, neutral", record)
	}
}

// TestPremptiCommandLinux requires an isolated, unpaired test VM with the
// candidate command pre-mounted. No live workspace settings are modified.
func TestPremptiCommandLinux(t *testing.T) {
	if os.Getenv("SHIFTBOX_DISPOSABLE_HOOK_TRIAL") != "1" {
		t.Skip("private guest only")
	}
	if _, err := os.Lstat(hookSocket); !os.IsNotExist(err) {
		t.Fatal("expected unused broker path")
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	run := func(input string, command ...string) bool {
		cmd := exec.CommandContext(t.Context(), command[0], command[1:]...)
		cmd.Dir = root
		cmd.Env = []string{"CLAUDE_PROJECT_DIR=" + root, "PATH=/bin:/usr/bin"}
		cmd.Stdin = strings.NewReader(input)
		output, err := cmd.CombinedOutput()
		return err == nil && len(output) == 0
	}
	install := func() {
		t.Helper()
		if !run("", workspaceSSHBinary, "security-install") {
			t.Fatal("registration failed")
		}
	}
	install()
	install()
	events := make(chan security.Event, 16)
	a := agentMonitor{primary: "first", revision: 1, check: func(context.Context) bool { return run("", workspaceSSHBinary, "security-check") }, emit: func(e security.Event) { events <- e },
		rules: []security.AgentRule{
			{Rule: security.Rule{ID: "workflow-edit"}, Tool: "Edit", Path: ".github/workflows/demo.yml", Action: security.Deny},
			{Rule: security.Rule{ID: "review-write"}, Tool: "Write", Path: "review.txt", Action: security.Ask},
		}}
	call := func(tool, path string) {
		t.Helper()
		payload := fmt.Sprintf(`{"hook_event_name":"PreToolUse","session_id":"private-canary","tool_name":%q,"cwd":%q,"tool_input":{"file_path":%q,"content":"private-canary"}}`, tool, root, path)
		if !run(payload, hookCommand) {
			t.Fatal("command changed permissions or produced diagnostics")
		}
	}
	call("Edit", "ordinary.txt")
	stopped := make(chan struct{})
	go a.serve(ctx, stopped)
	defer func() { cancel(); <-stopped }()
	for {
		if ready, _, _, installed := a.probe(ctx); installed {
			if ready || len(events) != 0 {
				t.Fatal("synthetic startup counted as invocation")
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("broker startup deadline")
		case <-stopped:
			t.Fatal("listener exited")
		case <-time.After(300 * time.Millisecond):
		}
	}
	check := func(kind security.Kind, decision security.Decision) {
		t.Helper()
		select {
		case e := <-events:
			b, _ := json.Marshal(e)
			if _, err := security.ParseEvent(b); err != nil || e.Kind != kind || e.Decision != decision || bytes.Contains(b, []byte("canary")) || bytes.Contains(b, []byte(root)) {
				t.Fatal("invalid or unsafe occurrence")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing occurrence")
		}
	}
	for _, tc := range []struct {
		tool, path string
		decision   security.Decision
	}{
		{"Edit", "ordinary.txt", security.Defer}, {"Edit", filepath.Join(root, ".github/workflows/demo.yml"), security.WouldBlock}, {"Write", "review.txt", security.WouldAsk},
	} {
		call(tc.tool, tc.path)
		check(security.Request, security.Unknown)
		check(security.PolicyDecision, tc.decision)
		if ready, _, _, _ := a.probe(ctx); !ready || len(events) != 0 {
			t.Fatal("missing invocation proof or duplicate report")
		}
	}
	if err := os.Remove(filepath.Join(root, ".claude/settings.local.json")); err != nil {
		t.Fatal("fixture removal failed")
	}
	if ready, missing, _, _ := a.probe(ctx); ready || !missing {
		t.Fatal("missing hook not detected")
	}
	install()
	a.bind("replacement")
	if ready, _, _, installed := a.probe(ctx); ready || !installed {
		t.Fatal("reused stale evidence")
	}
	a.mu.Lock()
	old := a.socket
	a.socket = ""
	a.mu.Unlock()
	call("Edit", "ordinary.txt")
	check(security.Request, security.Unknown)
	if ready, _, degraded, _ := a.probe(ctx); ready || !degraded {
		t.Fatal("broker outage hidden")
	}
	a.mu.Lock()
	a.socket = old
	a.mu.Unlock()
	call("Edit", "ordinary.txt")
	check(security.Request, security.Unknown)
	check(security.PolicyDecision, security.Defer)
	if ready, _, _, _ := a.probe(ctx); !ready || len(events) != 0 {
		t.Fatal("recovery or duplicate evidence")
	}
	cancel()
	<-stopped
	call("Write", "review.txt")
	if len(events) != 0 {
		t.Fatal("Off collected activity")
	}
}
