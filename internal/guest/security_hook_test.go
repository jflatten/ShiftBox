package guest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// TestSecurityHookVerdict checks the local record separately from the response
// Claude sees. In particular, a Monitor match must leave native permissions intact.
func TestSecurityHookVerdict(t *testing.T) {
	invalid := errors.New("invalid response for /workspaces/private-canary")
	for _, tc := range []struct {
		name     string
		mode     security.Mode
		verdict  security.Decision
		err      error
		record   security.Decision
		native   string
		degraded bool
	}{
		{"off", security.Off, security.Deny, nil, "", "", false},
		{"off without worker", security.Off, "", context.DeadlineExceeded, "", "", false},
		{"monitor unmatched", security.Monitor, security.Defer, nil, security.Defer, "", false},
		{"monitor deny", security.Monitor, security.Deny, nil, security.WouldBlock, "", false},
		{"monitor ask", security.Monitor, security.Ask, nil, security.WouldAsk, "", false},
		{"monitor invalid", security.Monitor, "allow", nil, security.Defer, "", true},
		{"monitor malformed", security.Monitor, "", invalid, security.Defer, "", true},
		{"monitor timeout", security.Monitor, "", context.DeadlineExceeded, security.Defer, "", true},
		{"enforce unmatched", security.Enforce, security.Defer, nil, security.Defer, "", false},
		{"enforce deny", security.Enforce, security.Deny, nil, security.Deny, "deny", false},
		{"enforce ask", security.Enforce, security.Ask, nil, security.Ask, "ask", false},
		{"enforce invalid", security.Enforce, "allow", nil, security.Deny, "deny", true},
		{"enforce malformed", security.Enforce, "", invalid, security.Deny, "deny", true},
		{"enforce timeout", security.Enforce, "", context.DeadlineExceeded, security.Deny, "deny", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, record, degraded := hookVerdict(tc.mode, tc.verdict, tc.err)
			if record != tc.record || degraded != tc.degraded {
				t.Errorf("record = %q, degraded = %t, want %q, %t", record, degraded, tc.record, tc.degraded)
			}
			out = bytes.TrimSpace(out)
			if tc.native == "" {
				if len(out) != 0 && (out[0] != '{' || json.Unmarshal(out, &struct{}{}, json.RejectUnknownMembers(true)) != nil) {
					t.Errorf("expected neutral hook output, got %q", out)
				}
				return
			}
			var reply struct {
				Hook struct {
					Event    string `json:"hookEventName"`
					Decision string `json:"permissionDecision"`
					Reason   string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(out, &reply, json.RejectUnknownMembers(true)); err != nil {
				t.Fatal(err)
			}
			if reply.Hook.Event != "PreToolUse" || reply.Hook.Decision != tc.native {
				t.Errorf("expected PreToolUse %q, got %q", tc.native, out)
			}
			if tc.degraded && (strings.TrimSpace(reply.Hook.Reason) == "" || strings.Contains(reply.Hook.Reason, "private-canary")) {
				t.Error("unavailable verdict requires a safe reason without worker diagnostics")
			}
		})
	}
}

// TestSecurityHookMissingInvocation prevents a recent successful probe from
// masking a later missing invocation when the adapter cannot make a decision.
func TestSecurityHookMissingInvocation(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	coverage := security.Coverage{
		Mode: security.Monitor, Source: security.Prempti, Running: true,
		Generation: 2, ReportGeneration: 2, Revision: 7, ReportRevision: 7,
		LastReceived: now, LastProbe: now.Add(-time.Second), MissingHook: true,
	}
	if got := coverage.Status(now); got != "unverified" && got != "unavailable" {
		t.Errorf("missing Monitor invocation = %q, want unverified or unavailable", got)
	}
	coverage.Mode = security.Enforce
	if got := coverage.Status(now); got != "unavailable" {
		t.Errorf("missing Enforce invocation = %q, want unavailable", got)
	}
}

// TestHookSanitization checks the exact data crossing the workspace boundary.
func TestHookSanitization(t *testing.T) {
	root := t.TempDir()
	raw := []byte(`{"hook_event_name":"PreToolUse","cwd":"` + root + `","session_id":"session-canary","tool_name":"Edit","tool_input":{"file_path":"target-canary","old_string":"secret-canary"}}`)
	request, err := cleanHook(root, raw)
	if err != nil || request.Tool != "Edit" || request.Target != targetKey("target-canary") || request.Session == "" {
		t.Fatal("missing safe fields")
	}
	b, _ := json.Marshal(request)
	if bytes.Contains(b, []byte("canary")) || bytes.Contains(b, []byte(root)) {
		t.Fatal("raw data crossed hook boundary")
	}
}

// TestBrokerReply verifies request binding and the absence of affirmative overrides.
func TestBrokerReply(t *testing.T) {
	for _, tc := range []struct {
		id, decision string
		want         security.Decision
	}{
		{"a", "allow", security.Defer}, {"a", "deny", security.Deny}, {"a", "ask", security.Ask}, {"a", "bad", ""}, {"b", "deny", ""},
	} {
		got, err := brokerVerdict("a", tc.id, tc.decision)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("reply %s %s = %s %v", tc.id, tc.decision, got, err)
		}
	}
}

// TestAgentReadiness requires fresh native proof after loss, repair or rebuild.
func TestAgentReadiness(t *testing.T) {
	a := &agentMonitor{primary: "first", observed: true}
	if ready, missing, _ := a.health(false, false); ready || !missing {
		t.Fatal("registration loss hidden")
	}
	if ready, _, _ := a.health(true, true); ready {
		t.Fatal("probe fabricated native invocation")
	}
	a.observed = true
	if ready, _, _ := a.health(true, true); !ready {
		t.Fatal("fresh invocation missing")
	}
	a.bind("second")
	if ready, _, _ := a.health(true, true); ready {
		t.Fatal("reused old container proof")
	}
}

// TestAgentBrokerRoundTrip exercises a real pair of local sockets, including
// a lost reply. Only a matching request can produce a Monitor prediction.
func TestAgentBrokerRoundTrip(t *testing.T) {
	for _, lost := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "p")
		l, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		go func() {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var msg struct {
				ID string `json:"id"`
			}
			raw, _ := bufio.NewReader(conn).ReadBytes(10)
			if json.Unmarshal(raw, &msg) != nil {
				return
			}
			if !lost {
				fmt.Fprintf(conn, "{\"id\":%q,\"decision\":\"deny\"}\n", msg.ID)
			}
		}()
		var events []security.Event
		a := agentMonitor{socket: path, revision: 1, primary: "a", rules: []security.AgentRule{{Rule: security.Rule{ID: "workflow-edit"}, Tool: "Edit", Action: security.Deny, Path: ".github/workflows/demo.yml"}}, emit: func(e security.Event) { events = append(events, e) }}
		server, client := net.Pipe()
		done := make(chan struct{})
		go func() { defer close(done); defer server.Close(); a.handle(t.Context(), server) }()
		reader := bufio.NewReader(client)
		if greeting, _ := reader.ReadString('\n'); greeting != "\"monitor\"\n" {
			t.Fatal("unexpected broker mode")
		}
		fmt.Fprintf(client, "{\"Tool\":\"Edit\",\"Target\":%q}\n", targetKey(".github/workflows/demo.yml"))
		reply, _ := reader.ReadString('\n')
		client.Close()
		<-done
		if len(events) == 0 || events[0].Kind != security.Request || a.failed != lost {
			t.Fatal("request or coverage lost")
		}
		if lost {
			if len(events) != 1 || reply != "" {
				t.Fatal("fabricated a decision")
			}
		} else if len(events) != 2 || events[1].Decision != security.WouldBlock || events[0].SourceEventID == events[1].SourceEventID {
			t.Fatal("missing distinct prediction")
		}
	}
}

// TestAgentSessionReset prevents a new bridge from inheriting the old session's proof.
func TestAgentSessionReset(t *testing.T) {
	r := &securityReporter{}
	a := &agentMonitor{primary: "first", observed: true}
	r.currentAgent.Store(a)
	r.newBridge()
	if ready, _, _ := a.health(true, true); ready {
		t.Fatal("new session inherited prior interception")
	}
}
