package guest

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/security"
)

type agentMonitor struct {
	mu       sync.Mutex
	pending  map[string]*nativeDecision
	rules    []security.AgentRule
	revision int64
	mode     security.Mode
	emit     func(security.Event)
	socket   string
	primary  string
	observed bool
	failed   bool
	epoch    uint64
	check    func(context.Context) bool
}

func brokerVerdict(expected, id, d string) (security.Decision, error) {
	if expected == "" || id != expected {
		return "", errHook
	}
	switch d {
	case "allow", "defer":
		return security.Defer, nil
	case "deny":
		return security.Deny, nil
	case "ask":
		return security.Ask, nil
	}
	return "", errHook
}

// Legacy rules compare path digests. Native Prempti evaluates structured
// tool fields in the private guest worker and only sends typed decisions
// back to the controller. Never log the input or the plugin response.
func brokerRequest(ctx context.Context, address string, r hookRequest) (security.Decision, error) {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", address)
	if err != nil {
		return "", errHook
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	id := uuid.NewString()
	cwd, useID := "/", "probe"
	if r.Cwd != "" {
		cwd = r.Cwd
		useID = "event"
		if r.Session != "" {
			useID += "/" + r.Session
		}
	}
	input := privateToolInput{privateToolOptions: r.privateToolOptions}
	switch r.Tool {
	case "Glob", "Grep":
		input.Path = r.Target
	case "WebFetch":
		input.URL = r.Target
	case "Bash":
		input.Command = r.Target
	default:
		input.FilePath = r.Target
	}
	msg := map[string]any{"version": 1, "id": id, "agent_name": "claude_code", "event": map[string]any{
		"tool_name": r.Tool, "tool_input": input, "hook_event_name": "PreToolUse", "cwd": cwd, "tool_use_id": useID}}
	if json.NewEncoder(conn).Encode(msg) != nil {
		return "", errHook
	}
	var reply struct{ ID, Decision string }
	if json.NewDecoder(io.LimitReader(conn, 8192)).Decode(&reply) != nil {
		return "", errHook
	}
	return brokerVerdict(id, reply.ID, reply.Decision)
}

// Only publish the strongest rule for each target. Plugin callback order
// must not turn an overlapping denial into a permission request.
func effectiveAgentRules(rules []security.AgentRule) []security.AgentRule {
	if len(rules) > 0 && rules[0].Native != nil {
		return rules
	}
	selected := make([]security.AgentRule, 0, len(rules))
	indexes := make(map[[2]string]int, len(rules))
	for _, r := range rules {
		key := [2]string{r.Tool, r.Path}
		if i, ok := indexes[key]; ok {
			if selected[i].Action != security.Deny {
				selected[i] = r
			}
			continue
		}
		indexes[key] = len(selected)
		selected = append(selected, r)
	}
	return selected
}

func (a *agentMonitor) worker(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "shiftbox-prempti-")
	if err != nil {
		return errHook
	}
	defer os.RemoveAll(dir)
	address := filepath.Join(dir, "worker.sock")
	rules := []map[string]any{}
	for i, r := range a.rules {
		if a.native() {
			if a.mode != security.Monitor && a.mode != security.Enforce {
				return errHook
			}
			rules = append(rules, outputOverride(r.Name, "policy %correlation.id %tool.use_id"))
			continue
		}
		if r.Tool != "Edit" && r.Tool != "Write" || r.Action != security.Deny && r.Action != security.Ask {
			return errHook
		}
		rules = append(rules, map[string]any{"rule": fmt.Sprintf("shiftbox-%d", i), "source": "coding_agent", "desc": "Workspace policy", "priority": "NOTICE", "output": "policy %correlation.id", "tags": []string{"coding_agent_" + string(r.Action)}, "condition": "tool.name=" + r.Tool + " and tool.file_path=\"" + targetKey(r.Path) + "\""})
	}
	seenOutput := "policy %correlation.id"
	if a.native() && a.mode == security.Enforce {
		seenOutput += " %tool.use_id"
	}
	rules = append(rules, map[string]any{"rule": "shiftbox-seen", "source": "coding_agent", "desc": "Policy probe", "priority": "NOTICE", "output": seenOutput, "condition": "correlation.id > 0", "tags": []string{"coding_agent_seen"}})
	file := filepath.Join(dir, "agent.yaml")
	plugin := map[string]any{"name": "coding_agent", "library_path": "/usr/local/lib/shiftbox/security/libcoding_agent.so", "init_config": map[string]any{"mode": "guardrails", "socket_path": address, "http_port": 18766}}
	config := map[string]any{"engine": map[string]string{"kind": "nodriver"}, "plugins": []any{plugin}, "load_plugins": []string{"coding_agent"}, "rule_matching": "all", "rules_files": []string{file}, "json_output": true, "buffered_outputs": false, "json_include_output_property": false, "json_include_message_property": true, "stdout_output": map[string]bool{"enabled": false}, "webserver": map[string]bool{"enabled": false}, "syslog_output": map[string]bool{"enabled": false}, "log_syslog": false, "log_stderr": false, "http_output": map[string]any{"enabled": true, "url": "http://127.0.0.1:18766"}}
	if a.native() {
		if err := nativeRules(config, file, a.rules[0].Native); err != nil {
			return errHook
		}
		init := plugin["init_config"].(map[string]any)
		init["default_action"] = "defer"
		if a.mode == security.Monitor {
			init["mode"] = "monitor"
		}
		config["stdout_output"] = map[string]bool{"enabled": true}
	}
	cfg := filepath.Join(dir, "agent.json")
	for path, obj := range map[string]any{file: rules, cfg: config} {
		b, err := json.Marshal(obj)
		if err != nil || os.WriteFile(path, b, 0600) != nil {
			return errHook
		}
	}
	// Only the source worker can reach its feedback port. Neither output
	// stream is attached to the journal or inherited by the editor.
	cmd := exec.CommandContext(ctx, "/usr/bin/unshare", "--net", "--", "/bin/sh", "-ec", `ulimit -c 0; ip link set lo up; exec /usr/local/lib/shiftbox/security/falco -c "$1" --disable-source syscall`, "shiftbox-prempti", cfg)
	var output io.ReadCloser
	if a.native() {
		output, err = cmd.StdoutPipe()
		if err != nil {
			return errHook
		}
		defer output.Close()
	}
	if err = cmd.Start(); err != nil {
		return errHook
	}
	a.mu.Lock()
	a.socket = address
	a.observed = false
	a.mu.Unlock()
	if output != nil {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			a.nativeAlert(scanner.Bytes())
		}
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	a.mu.Lock()
	a.socket = ""
	a.failed = true
	a.observed = false
	a.mu.Unlock()
	return err
}

func listenSecurityHook() (net.Listener, error) {
	if info, err := os.Lstat(hookSocket); err == nil && info.Mode()&os.ModeSocket != 0 {
		if conn, err := net.DialTimeout("unix", hookSocket, time.Second); err == nil {
			conn.Close()
			return nil, errHook
		}
		if os.Remove(hookSocket) != nil {
			return nil, errHook
		}
	}
	listener, err := net.Listen("unix", hookSocket)
	if err != nil {
		return nil, err
	}
	if os.Chmod(hookSocket, 0666) != nil {
		listener.Close()
		return nil, errHook
	}
	return listener, nil
}

func (a *agentMonitor) workers(ctx context.Context) {
	for ctx.Err() == nil {
		_ = a.worker(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (a *agentMonitor) serve(ctx context.Context, done chan struct{}) {
	defer close(done)
	l, err := listenSecurityHook()
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { a.workers(ctx) })
	serveSecurityHook(ctx, l, a.handle)
}

func serveSecurityHook(ctx context.Context, listener net.Listener, handle func(context.Context, net.Conn)) {
	var group sync.WaitGroup
	defer group.Wait()
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	slots := make(chan struct{}, 16)
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			group.Go(func() { defer func() { <-slots }(); defer conn.Close(); handle(ctx, conn) })
		default:
			conn.Close()
		}
	}
}

func (a *agentMonitor) handle(ctx context.Context, conn net.Conn) {
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	mode := a.mode
	if mode == "" {
		mode = security.Monitor
	}
	wireMode := mode
	if a.native() {
		switch mode {
		case security.Enforce:
			wireMode = nativeEnforce
		case security.Monitor:
			wireMode = nativeMonitor
		default:
			return
		}
	}
	if json.NewEncoder(conn).Encode(wireMode) != nil {
		return
	}
	var req hookRequest
	// Up to 256 KiB of proposed text plus the bounded target and cwd
	// may expand sixfold when JSON-escaped. Legacy requests carry only
	// an opaque target, session and tool. The plugin accepts 5 MiB.
	limit := int64(50 << 10)
	if a.native() {
		limit = 2 << 20
	}
	decodeErr := json.NewDecoder(io.LimitReader(conn, limit)).Decode(&req)
	if decodeErr == nil && !a.native() && req == (hookRequest{Tool: "skip"}) {
		return
	}
	if decodeErr != nil || !req.validFor(a.native()) {
		a.mu.Lock()
		a.failed = true
		a.observed = false
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	address, primary, epoch := a.socket, a.primary, a.epoch
	a.mu.Unlock()
	var event security.Event
	want := security.Defer
	if !a.native() {
		event, want = a.classify(req)
		a.emit(event)
	}
	var verdict security.Decision
	var err error
	if a.native() && mode == security.Enforce {
		verdict, err = a.enforceNative(ctx, address, req)
	} else {
		verdict, err = brokerRequest(ctx, address, req)
		if verdict != want {
			err = errHook
		}
	}
	_, record, bad := hookVerdict(mode, verdict, err)
	a.mu.Lock()
	if a.socket == address && a.primary == primary && a.epoch == epoch {
		a.failed = bad
		a.observed = !bad
	}
	a.mu.Unlock()
	if bad {
		return
	}
	if a.native() {
		_ = json.NewEncoder(conn).Encode(verdict)
		return
	}
	event.SourceEventID = uuid.NewString()
	event.Kind = security.PolicyDecision
	event.Decision = record
	a.emit(event)
	_ = json.NewEncoder(conn).Encode(verdict)
}
func (r hookRequest) valid() bool { return r.validFor(false) }
func (r hookRequest) validFor(native bool) bool {
	if r.Tool != "Edit" && r.Tool != "Write" && !(native && nativeOnly(r.Tool)) {
		return false
	}
	if native {
		validPath := func(v string) bool {
			return len(v) <= 4096 && filepath.IsAbs(v) && filepath.Clean(v) == v && !strings.ContainsAny(v, "\x00\r\n")
		}
		if !r.privateToolOptions.valid(r.Tool) || !validPath(r.Cwd) || r.Target == "" || len(r.Target) > 4096 {
			return false
		}
		switch r.Tool {
		case "WebFetch":
			if fetchDestination(r.Target) != r.Target {
				return false
			}
		case "Bash":
			if strings.ContainsRune(r.Target, 0) {
				return false
			}
		default:
			if !validPath(r.Target) {
				return false
			}
		}
	} else if _, err := hex.DecodeString(r.Target); err != nil || len(r.Target) != 64 || r.Cwd != "" || r.privateToolOptions != (privateToolOptions{}) {
		return false
	}
	if r.Session == "" {
		return true
	}
	id, err := uuid.Parse(r.Session)
	return err == nil && id != uuid.Nil && id.String() == r.Session
}

func (a *agentMonitor) classify(req hookRequest) (security.Event, security.Decision) {
	event := security.Event{SourceEventID: uuid.NewString(), ObservedAt: time.Now().UTC(), Revision: a.revision, Source: security.Prempti, RuleID: "unmatched", Kind: security.Request, Decision: security.Unknown, Phase: security.Interactive, ReasonCode: "unmatched", ResourceClass: "file", SessionRef: req.Session}
	want := security.Defer
	for _, r := range a.rules {
		if r.Tool != req.Tool || targetKey(r.Path) != req.Target || want == security.Deny {
			continue
		}
		event.RuleID = r.ID
		want = r.Action
		event.ReasonCode = "review_write"
		if r.Tool == "Edit" {
			event.ReasonCode = "protected_edit"
			if strings.HasPrefix(r.Path, ".github/workflows/") {
				event.ResourceClass = "workflow"
			}
		}
	}
	return event, want
}

func (a *agentMonitor) bind(primary string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if primary != a.primary {
		a.primary = primary
		a.observed = false
		a.failed = false
		a.epoch++
	}
}

func (a *agentMonitor) health(registered, broker bool) (ready, missing, degraded bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.primary == "" {
		return false, false, false
	}
	if !registered || !broker {
		a.observed = false
	}
	return registered && broker && a.observed, !registered, registered && (!broker || a.failed)
}

// A synthetic round trip proves broker readiness only. It never produces
// evidence or substitutes for interception in a real remote session.
func (a *agentMonitor) probe(ctx context.Context) (ready, missing, degraded, installed bool) {
	a.mu.Lock()
	address, id := a.socket, a.primary
	a.mu.Unlock()
	if id == "" {
		return false, false, false, false
	}
	registered := a.check != nil && a.check(ctx)
	ready, missing, degraded = a.health(registered, a.probeWorker(ctx, address))
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.primary != id || a.socket != address {
		return false, false, false, false
	}
	return ready, missing, degraded, registered && !degraded
}

// A broad native rule can match the synthetic Edit. Probes have no event
// identifier and cannot produce findings or authorize a real request.
func (a *agentMonitor) probeWorker(ctx context.Context, address string) bool {
	d, err := brokerRequest(ctx, address, hookRequest{Tool: "Edit", Target: targetKey(uuid.NewString())})
	return err == nil && (d == security.Defer || a.native() && a.mode == security.Enforce)
}
