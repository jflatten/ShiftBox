package guest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// Keep Unix addresses below the platform limit, even in long project directories.
func enforceDirectory(t *testing.T, mode security.Mode) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sb-enforce-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err = os.WriteFile(filepath.Join(dir, "security.mode"), []byte(mode), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func serveEnforceOnce(t *testing.T, address string, handle func(net.Conn)) <-chan struct{} {
	t.Helper()
	listener, err := net.Listen("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		handle(conn)
	}()
	return done
}

func enforceResponse(t *testing.T, dir, root, tool, path string) security.Decision {
	t.Helper()
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	input := fmt.Sprintf(`{"hook_event_name":"PreToolUse","cwd":%q,"tool_name":%q,"tool_input":{"file_path":%q,"content":"fixture-after"}}`, root, tool, path)
	var out bytes.Buffer
	runSecurityHookAt(strings.NewReader(input), &out, dir)
	if out.Len() == 0 {
		return security.Defer
	}
	var reply struct {
		Hook struct {
			Event    string            `json:"hookEventName"`
			Decision security.Decision `json:"permissionDecision"`
			Reason   string            `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal(out.Bytes(), &reply) != nil || reply.Hook.Event != "PreToolUse" || reply.Hook.Reason == "" || bytes.Contains(out.Bytes(), []byte("fixture-after")) || bytes.Contains(out.Bytes(), []byte(path)) || bytes.Contains(out.Bytes(), []byte("private-canary")) {
		t.Fatal("runSecurityHookAt returned invalid native response or exposed input")
	}
	return reply.Hook.Decision
}

// A missing listener or invalid mode greeting cannot silently turn an
// installed Enforce adapter into a neutral Monitor adapter.
func TestSecurityEnforceMissingVerdict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     security.Mode
		greeting string
		want     security.Decision
	}{
		{"enforce listener absent", security.Enforce, "", security.Deny},
		{"enforce greeting corrupt", security.Enforce, "private-canary", security.Deny},
		{"enforce reply dropped", security.Enforce, "enforce", security.Deny},
		{"monitor listener absent", security.Monitor, "", security.Defer},
		{"monitor greeting corrupt", security.Monitor, "private-canary", security.Defer},
		{"monitor reply dropped", security.Monitor, "monitor", security.Defer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := enforceDirectory(t, tc.mode)
			if tc.greeting != "" {
				serveEnforceOnce(t, filepath.Join(dir, "security.sock"), func(conn net.Conn) {
					_ = json.NewEncoder(conn).Encode(tc.greeting)
				})
			}
			if got := enforceResponse(t, dir, t.TempDir(), "Write", "review.txt"); got != tc.want {
				t.Errorf("runSecurityHookAt(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

// Exercise both sockets with a deterministic plugin reply. The test client
// owns writes and can only apply a requested change after native permission.
// Actual Desktop behavior still requires the separate staffed trials.
func TestSecurityEnforceNativeBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, tool, path string
		rules            []security.Decision
		broker           string
		want             security.Decision
		answer           string
		changed          bool
	}{
		{"deny after ask", "Edit", "workflow.yml", []security.Decision{security.Ask, security.Deny}, "deny", security.Deny, "approved", false},
		{"deny before ask", "Edit", "workflow.yml", []security.Decision{security.Deny, security.Ask}, "deny", security.Deny, "approved", false},
		{"weaker broker response", "Edit", "workflow.yml", []security.Decision{security.Deny}, "ask", security.Deny, "approved", false},
		{"broker unavailable", "Edit", "workflow.yml", []security.Decision{security.Ask}, "", security.Deny, "approved", false},
		{"pending", "Write", "review.txt", []security.Decision{security.Ask}, "ask", security.Ask, "", false},
		{"declined", "Write", "review.txt", []security.Decision{security.Ask}, "ask", security.Ask, "declined", false},
		{"approved once", "Write", "review.txt", []security.Decision{security.Ask}, "ask", security.Ask, "approved", true},
		{"unmatched ordinary decline", "Edit", "ordinary.txt", nil, "allow", security.Defer, "declined", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, root := enforceDirectory(t, security.Enforce), t.TempDir()
			target := filepath.Join(root, tc.path)
			if tc.tool == "Edit" {
				if err := os.WriteFile(target, []byte("fixture-before"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var events []security.Event
			a := agentMonitor{mode: security.Enforce, primary: "first", revision: 2, socket: filepath.Join(dir, "plugin.sock"), emit: func(e security.Event) { events = append(events, e) }}
			for _, action := range tc.rules {
				a.rules = append(a.rules, security.AgentRule{Rule: security.Rule{ID: string(action) + "-rule"}, Tool: tc.tool, Path: tc.path, Action: action})
			}
			if tc.broker != "" {
				serveEnforceOnce(t, a.socket, func(conn net.Conn) {
					var request struct{ ID string }
					if json.NewDecoder(conn).Decode(&request) == nil {
						fmt.Fprintf(conn, "{\"id\":%q,\"decision\":%q}\n", request.ID, tc.broker)
					}
				})
			}
			done := serveEnforceOnce(t, filepath.Join(dir, "security.sock"), func(conn net.Conn) { a.handle(t.Context(), conn) })
			decision := enforceResponse(t, dir, root, tc.tool, tc.path)
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				t.Fatal("hook did not complete")
			}
			if decision != tc.want {
				t.Fatalf("runSecurityHookAt(%s) = %q, want %q", tc.name, decision, tc.want)
			}
			if len(events) < 1 || events[0].Kind != security.Request {
				t.Fatal("missing request evidence")
			}
			if tc.broker == "" || tc.name == "weaker broker response" {
				if !a.failed {
					t.Error("broker failure did not degrade agent coverage")
				}
			} else if len(events) != 2 || events[1].Kind != security.PolicyDecision || events[1].Decision != tc.want || len(tc.rules) > 0 && events[1].RuleID != string(tc.want)+"-rule" {
				t.Errorf("agent.handle(%s) = %d events, want request and winning %s decision", tc.name, len(events), tc.want)
			}
			for _, e := range events {
				if e.Kind == security.Outcome || e.Decision == security.Approved {
					t.Error("hook fabricated native execution or approval")
				}
			}
			check := func(changed bool) {
				t.Helper()
				data, err := os.ReadFile(target)
				if !changed && tc.tool == "Write" {
					if !errors.Is(err, os.ErrNotExist) {
						t.Errorf("ReadFile(%s) = %v, want file absent", tc.name, err)
					}
					return
				}
				want := "fixture-before"
				if changed {
					want = "fixture-after"
				}
				if err != nil || string(data) != want {
					t.Errorf("ReadFile(%s) = unexpected bytes or error %v, want %s", tc.name, err, want)
				}
			}
			check(false)
			if decision != security.Deny && tc.answer == "approved" {
				if err := os.WriteFile(target, []byte("fixture-after"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			check(tc.changed)
		})
	}
}

// The plugin receives one verdict per tool and target, regardless of the
// ordering of overlapping rules or another tool acting on the same path.
func TestSecurityEnforcePluginRules(t *testing.T) {
	deny := security.AgentRule{Tool: "Edit", Path: "demo.yml", Action: security.Deny}
	ask := security.AgentRule{Tool: "Edit", Path: "demo.yml", Action: security.Ask}
	write := security.AgentRule{Tool: "Write", Path: "demo.yml", Action: security.Ask}
	for _, input := range [][]security.AgentRule{{ask, deny, write}, {deny, ask, write}} {
		rules := effectiveAgentRules(input)
		if len(rules) != 2 || rules[0] != deny || rules[1] != write {
			t.Fatal("plugin did not receive the strongest verdict per tool and path")
		}
	}
}

// A restart during an outage must keep a restored revision serving. Update
// trials still require the controller's first successful poll to confirm.
func TestSecurityEnforceOfflineRestart(t *testing.T) {
	r := securityReporter{stateDir: t.TempDir(), coordinator: &SecurityCoordinator{}}
	if r.retryOffline(errGuestPollUnavailable, true) {
		t.Fatal("a cold start treated missing policy as active")
	}
	r.coordinator.active.Store(&activeSecurity{offer: RuntimeOffer{Revision: 1, Mode: security.Enforce}})
	if !r.retryOffline(errGuestPollUnavailable, true) || r.retryOffline(ErrGuestUnauthorized, false) {
		t.Fatal("unexpected retry for controller outage or revoked identity")
	}
	if err := os.WriteFile(filepath.Join(r.stateDir, "update-trial.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if r.retryOffline(errGuestPollUnavailable, true) {
		t.Fatal("unverified trial bypassed first poll")
	}
}
