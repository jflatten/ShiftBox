package guest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

const runtimeContainer = "ac01ac01ac01"

func fixtureRuntimeSensor(phase security.Phase) runtimeSensor {
	return runtimeSensor{Revision: 7, Phase: phase, ContainerID: runtimeContainer, Rules: []security.RuntimeRule{
		{Rule: security.Rule{ID: "credential-read", Name: "Credential read", Severity: security.High}, Match: "credential_read"},
		{Rule: security.Rule{ID: "security-change", Name: "Security setting changed", Severity: security.Critical}, Match: "security_write"},
		{Rule: security.Rule{ID: "engine-access", Name: "Container manager access", Severity: security.High}, Match: "container_control"},
	}}
}

// The fixed Falco rule output names the matched predicate. Process names and
// kernel container IDs are local classification inputs only.
func runtimeLine(predicate, container, process string) []byte {
	scope := "cpu=/system.slice/docker-" + container + strings.Repeat("0", 52) + ".scope"
	if container == "host" {
		scope = "cpu=/user.slice/user-1000.slice/session-1.scope"
	}
	return []byte(fmt.Sprintf(`{"hostname":"canary","time":"2026-12-14T12:00:00.123456789Z","rule":%q,"source":"syscall","priority":"Error","message":%q,"output_fields":{"evt.time":1797249600123456789,"thread.cgroups":%q,"proc.name":%q,"proc.pname":"bash"}}`, predicate, predicate, scope, process))
}

// TestRuntimeProtectedActivities requires a safe, distinct timeline entry for
// every real observation, including activity during setup.
func TestRuntimeProtectedActivities(t *testing.T) {
	for _, tc := range []struct {
		phase                                              security.Phase
		predicate, id, resource, container, process, label string
	}{
		{security.Setup, "credential_read", "credential-read", "credential", runtimeContainer, "git", "git"},
		{security.Rebuild, "security_write", "security-change", "security_setting", "host", "arbitrary-canary", "unknown"},
		{security.Interactive, "container_control", "engine-access", "container_manager", runtimeContainer, "docker", "docker"},
	} {
		t.Run(tc.predicate, func(t *testing.T) {
			s := fixtureRuntimeSensor(tc.phase)
			line := runtimeLine(tc.predicate, tc.container, tc.process)
			event, matched, err := s.observe(line)
			if err != nil || !matched {
				t.Fatalf("observe(%s) = matched %t, error %v, want match", tc.predicate, matched, err)
			}
			if event.Phase != tc.phase || event.Revision != 7 || event.Source != security.Falco || event.Kind != security.Runtime || event.Decision != security.Detected ||
				event.RuleID != tc.id || event.ReasonCode != tc.predicate || event.ResourceClass != tc.resource || event.Process != tc.label || event.Parent != "shell" ||
				event.SessionRef != "" || !event.ObservedAt.Equal(time.Date(2026, 12, 14, 12, 0, 0, 123456789, time.UTC)) {
				t.Errorf("observe(%s) = %+v, want issued %s in %s without agent attribution", tc.predicate, event, tc.id, tc.phase)
			}
			raw, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := security.ParseEvent(raw); err != nil || bytes.Contains(raw, []byte(runtimeContainer)) || bytes.Contains(raw, []byte("canary")) {
				t.Errorf("observe(%s) produced unsafe or invalid envelope, want approved fields only", tc.predicate)
			}
			again, matched, err := s.observe(line)
			if err != nil || !matched || again.SourceEventID == event.SourceEventID {
				t.Errorf("second observe(%s) = matched %t, error %v, want distinct occurrence ID", tc.predicate, matched, err)
			}
		})
	}
}

// TestRuntimeExclusions prevents a process label, staging probe or unrelated
// container from becoming evidence for the active workspace.
func TestRuntimeExclusions(t *testing.T) {
	s := fixtureRuntimeSensor(security.Interactive)
	for _, tc := range []struct{ predicate, container, process string }{
		{"shell", runtimeContainer, "bash"}, {"build", runtimeContainer, "gcc"}, {"test", runtimeContainer, "go"},
		{"probe-credential_read", runtimeContainer, "git"},
		{"credential_read", "host", "git"}, {"security_write", runtimeContainer, "sh"}, {"container_control", "host", "docker"}, {"credential_read", "bad0bad0bad0", "git"},
	} {
		if event, matched, _ := s.observe(runtimeLine(tc.predicate, tc.container, tc.process)); matched || event != (security.Event{}) {
			t.Errorf("observe(%s, %s) emitted %q, want no workspace finding", tc.predicate, tc.container, event.RuleID)
		}
	}
}

// TestRuntimeRejectsRawOutput rejects unexpected output without reflecting
// the offending payload in the error returned to the guest logger.
func TestRuntimeRejectsRawOutput(t *testing.T) {
	s := fixtureRuntimeSensor(security.Interactive)
	line := string(runtimeLine("credential_read", runtimeContainer, "git"))
	for _, tc := range []struct{ name, old, new string }{
		{"command", `"proc.name"`, `"proc.cmdline":"canary","proc.name"`},
		{"path", `"proc.name"`, `"fd.name":"/tmp/canary","proc.name"`},
		{"raw output", `"message"`, `"output":"canary","message"`},
		{"message", `"message":"credential_read"`, `"message":"canary"`},
		{"duplicate", `"rule"`, `"rule":"canary","rule"`},
		{"invalid time", "2026-12-14T12:00:00.123456789Z", "canary"},
	} {
		raw := strings.Replace(line, tc.old, tc.new, 1)
		if raw == line {
			t.Fatalf("missing mutation for %s", tc.name)
		}
		event, matched, err := s.observe([]byte(raw))
		if err == nil || strings.Contains(err.Error(), "canary") || matched || event != (security.Event{}) {
			t.Errorf("observe(%s) returned matched=%t, want sanitized rejection and zero event", tc.name, matched)
		}
	}
}

// TestRuntimeDropAccounting checks a cumulative kernel counter across
// repeated samples and a worker restart without unsigned underflow.
func TestRuntimeDropAccounting(t *testing.T) {
	s := fixtureRuntimeSensor(security.Interactive)
	for _, tc := range []struct{ sample, delta uint64 }{{0, 0}, {5, 5}, {5, 0}, {9, 4}, {2, 2}, {3, 1}} {
		if got := s.observeDrops(tc.sample); got != tc.delta {
			t.Errorf("observeDrops(%d) = %d, want %d new losses", tc.sample, got, tc.delta)
		}
	}
}

// TestRuntimeCatalog keeps Git labels and path inputs out of Falco expressions.
func TestRuntimeCatalog(t *testing.T) {
	s := fixtureRuntimeSensor(security.Setup)
	s.Rules[0].Name = "untrusted-label"
	data, err := runtimeCatalog(s.Rules, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"/.aws/credentials", "/etc/docker/daemon.json", "/run/docker.sock", "evt.is_open_read", "evt.is_open_write", "evt.type=connect"} {
		if !bytes.Contains(data, []byte(marker)) {
			t.Errorf("catalog missing %s", marker)
		}
	}
	if bytes.Contains(data, []byte("untrusted-label")) {
		t.Fatal("catalog copied a Git label")
	}
	s.Rules[0].Match = "other"
	if _, err := runtimeCatalog(s.Rules, ""); err == nil {
		t.Fatal("unsupported predicate accepted")
	}
}

// TestRuntimeLifecycle holds early container evidence until the primary ID is known
// and fences observations from the old container during replacement.
func TestRuntimeLifecycle(t *testing.T) {
	sensor := fixtureRuntimeSensor(security.Interactive)
	var events []security.Event
	m := runtimeMonitor{sensor: sensor, emit: func(e security.Event) { events = append(events, e) }}
	m.begin(true)
	m.consume(runtimeLine("credential_read", runtimeContainer, "git"))
	m.consume(runtimeLine("credential_read", "bbbbbbbbbbbb", "git"))
	if len(events) != 0 {
		t.Fatal("unverified container emitted evidence")
	}
	m.bind(strings.Repeat("b", 64))
	m.interactive(strings.Repeat("b", 64))
	m.consume(runtimeLine("container_control", "bbbbbbbbbbbb", "docker"))
	if len(events) != 2 || events[0].Phase != security.Rebuild || events[1].Phase != security.Interactive {
		t.Fatalf("wrong lifecycle evidence: %+v", events)
	}
}

// TestRuntimeMetrics accepts a fresh kernel sample only when both counters
// exist. A malformed sample cannot silently reset the loss count.
func TestRuntimeMetrics(t *testing.T) {
	m := runtimeMonitor{}
	if m.metrics([]byte(`{"output_fields":{"scap.n_evts":100}}`)) || !m.probe.IsZero() {
		t.Fatal("missing kernel loss counter accepted")
	}
	for range 2 {
		if !m.metrics([]byte(`{"output_fields":{"scap.n_evts":100,"scap.n_drops":5}}`)) {
			t.Fatal("valid kernel counters rejected")
		}
	}
	if m.dropped != 5 || m.probe.IsZero() {
		t.Fatalf("drops=%d, probe=%v", m.dropped, m.probe)
	}
}

// TestRuntimeBeforeSetup verifies the worker is ready before the first CLI
// call and that the end of setup changes the attribution phase.
func TestRuntimeBeforeSetup(t *testing.T) {
	id := strings.Repeat("a", 64)
	started := false
	m := &runtimeMonitor{sensor: fixtureRuntimeSensor(security.Setup)}
	m.worker = func(ctx context.Context, ready chan<- struct{}) error {
		started = true
		close(ready)
		<-ctx.Done()
		return ctx.Err()
	}
	defer m.stop()
	d := devContainer{monitor: m, workspace: t.TempDir(), run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if !started {
			t.Fatal("setup started without runtime worker")
		}
		return []byte(`{"outcome":"success","containerId":"` + id + `","mergedConfiguration":{}}`), nil
	}}
	c, err := d.ensure(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.finishSetup(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if m.sensor.ContainerID != id[:12] || m.sensor.Phase != security.Interactive {
		t.Fatal("setup did not confirm the primary container")
	}
}

// TestRuntimeRebuildNeedsFreshProof ensures a previous primary's successful
// kernel sample cannot stand in for a check following replacement.
func TestRuntimeRebuildNeedsFreshProof(t *testing.T) {
	m := runtimeMonitor{sensor: fixtureRuntimeSensor(security.Interactive), probe: time.Now()}
	m.begin(true)
	if !m.probe.IsZero() {
		t.Fatal("rebuild kept previous primary's proof")
	}
	if !m.metrics([]byte(`{"output_fields":{"scap.n_evts":24,"scap.n_drops":0}}`)) || m.probe.IsZero() {
		t.Fatal("fresh proof did not restore monitoring")
	}
}

// TestRuntimeWorkerRestart retries a failed process on a later compatible
// poll and keeps the previously issued revision until a coordinated handoff.
func TestRuntimeWorkerRestart(t *testing.T) {
	starts := 0
	m := &runtimeMonitor{sensor: fixtureRuntimeSensor(security.Interactive)}
	m.worker = func(ctx context.Context, ready chan<- struct{}) error {
		starts++
		if starts == 1 {
			return errSensorOutput
		}
		close(ready)
		<-ctx.Done()
		return ctx.Err()
	}
	defer m.stop()
	m.start(t.Context())
	r := securityReporter{generation: 1, coordinator: &SecurityCoordinator{}}
	r.coordinator.active.Store(&activeSecurity{offer: RuntimeOffer{Generation: 1, Revision: 7, Mode: security.Monitor}, pair: &SecurityPair{runtime: m}})
	r.configure(t.Context(), 1, &RuntimeOffer{Revision: 7, Mode: security.Monitor, Rules: m.sensor.Rules}, "")
	if starts != 2 {
		t.Fatal("compatible poll did not restart failed worker")
	}
}

// A candidate must observe its own private probe without emitting a finding
// or accepting a stale observation from the preceding probe.
func TestRuntimeCandidateProbe(t *testing.T) {
	m := runtimeMonitor{sensor: fixtureRuntimeSensor(security.Interactive), detection: make(chan time.Time, 1), emit: func(security.Event) { t.Error("synthetic probe emitted evidence") }}
	m.consume(runtimeLine("shiftbox_detection_probe", "host", "git"))
	select {
	case <-m.detection:
	default:
		t.Fatal("candidate did not isolate its probe")
	}
	if m.rejected != 0 || m.dropped != 0 {
		t.Fatal("synthetic probe changed health counters")
	}
}

// Docker's containerd socket exists even when its CRI service is disabled.
// The default container plugin probes it and writes a warning into the JSON
// stream, so only the workspace's actual Docker engine should be enabled.
func TestRuntimeDockerOnly(t *testing.T) {
	engines := dockerEngineConfig()
	for _, name := range []string{"bpm", "containerd", "cri", "libvirt_lxc", "lxc", "podman", "docker"} {
		engine, ok := engines[name].(map[string]any)
		if !ok || engine["enabled"] != (name == "docker") {
			t.Errorf("dockerEngineConfig()[%q] = %v, want enabled=%t", name, engine, name == "docker")
		}
	}
	docker, _ := engines["docker"].(map[string]any)
	if sockets, ok := docker["sockets"].([]string); !ok || len(sockets) != 1 || sockets[0] != "/var/run/docker.sock" {
		t.Errorf("dockerEngineConfig() Docker sockets = %v, want only /var/run/docker.sock", sockets)
	}
}

// A failure of the configured engine still belongs in coverage diagnostics.
func TestRuntimeEngineWarningRejected(t *testing.T) {
	m := runtimeMonitor{sensor: fixtureRuntimeSensor(security.Setup), emit: func(security.Event) { t.Error("consume(warning) emitted an alert, want none") }}
	m.consume([]byte("Tue Dec 15 22:50:15 2026: [container-engine] [warn]: container engine unavailable, skipping it engine=docker"))
	if m.rejected != 1 {
		t.Fatalf("consume(warning) rejected = %d, want 1", m.rejected)
	}
}
