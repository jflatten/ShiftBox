package guest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/security"
)

type runtimeSensor struct {
	Revision    int64
	Phase       security.Phase
	ContainerID string
	Rules       []security.RuntimeRule
	lastDrops   uint64
}

func (s *runtimeSensor) observeDrops(total uint64) uint64 {
	last := s.lastDrops
	s.lastDrops = total
	if total < last {
		return total
	}
	return total - last
}

// Legacy policy pins select from these fixed predicates. Native files supply
// their own expressions and receive a final guest-controlled output override.
var runtimePredicates = map[string]struct{ class, condition string }{
	"credential_read":   {"credential", `evt.type in (open,openat,openat2) and evt.is_open_read=true and evt.failed=false and fd.name endswith "/.aws/credentials"`},
	"security_write":    {"security_setting", `evt.type in (open,openat,openat2) and evt.is_open_write=true and evt.failed=false and fd.name="/etc/docker/daemon.json"`},
	"container_control": {"container_manager", `evt.type=connect and fd.type=unix and (fd.name endswith "/run/docker.sock" or fd.name endswith "/var/run/docker.sock")`},
}

func runtimeCatalog(rules []security.RuntimeRule, probe string) ([]byte, error) {
	var entries []map[string]any
	seen := map[string]bool{}
	for _, r := range rules {
		if rules[0].Native != nil {
			entries = append(entries, outputOverride(r.Name, "shiftbox_native"))
			continue
		}
		p, ok := runtimePredicates[r.Match]
		if !ok || seen[r.Match] {
			return nil, errors.New("unsupported or ambiguous runtime predicate")
		}
		seen[r.Match] = true
		entries = append(entries, map[string]any{"rule": r.Match, "desc": r.Match, "condition": p.condition, "output": r.Match, "priority": "ERROR"})
	}
	if len(entries) == 0 {
		return nil, errors.New("empty runtime catalog")
	}
	if probe != "" {
		entries = append(entries, map[string]any{"rule": "shiftbox_detection_probe", "desc": "Local sensor probe", "condition": "evt.type in (open,openat,openat2) and evt.is_open_read=true and evt.failed=false and fd.name=" + strconv.Quote(probe), "output": "shiftbox_detection_probe", "priority": "ERROR"})
	}
	return json.Marshal(entries)
}

type kernelRecord struct {
	Hostname string    `json:"hostname"`
	Time     time.Time `json:"time"`
	Rule     string    `json:"rule"`
	Source   string    `json:"source"`
	Priority string    `json:"priority"`
	Message  string    `json:"message"`
	Fields   struct {
		Time    uint64 `json:"evt.time"`
		Groups  string `json:"thread.cgroups"`
		Process string `json:"proc.name"`
		Parent  string `json:"proc.pname"`
	} `json:"output_fields"`
}

func processLabel(name string) string {
	switch name {
	case "git", "docker", "node", "claude":
		return name
	case "python", "python3":
		return "python"
	case "bash", "sh", "zsh", "dash":
		return "shell"
	case "gcc", "clang", "cc", "rustc":
		return "compiler"
	}
	return "unknown"
}

var dockerScope = regexp.MustCompile(`/docker[-/]([a-f0-9]{64})(?:[.]scope)?(?:[ /,]|$)`)

// Use kernel cgroups for attribution even when Docker enrichment is active.
// Keep host names and cgroup paths inside this decoder.
func (r kernelRecord) origin() string {
	groups := r.Fields.Groups
	if match := dockerScope.FindStringSubmatch(groups); match != nil {
		return match[1][:12]
	}
	if strings.Contains(groups, "/docker") || strings.Contains(groups, "/kubepods") || strings.Contains(groups, "/containerd") {
		return ""
	}
	if strings.Contains(groups, "/system.slice/") || strings.Contains(groups, "/user.slice/") {
		return "host"
	}
	return ""
}

var errSensorOutput = errors.New("invalid runtime observation")

func (s *runtimeSensor) observe(line []byte) (security.Event, bool, error) {
	var r kernelRecord
	if json.Unmarshal(line, &r, json.RejectUnknownMembers(true)) != nil || r.Source != "syscall" || r.Time.IsZero() {
		return security.Event{}, false, errSensorOutput
	}
	id := r.origin()
	if len(s.Rules) > 0 && s.Rules[0].Native != nil {
		if r.Message != "shiftbox_native" {
			return security.Event{}, false, errSensorOutput
		}
		if id == "" || id != "host" && id != s.ContainerID {
			return security.Event{}, false, nil
		}
		for _, rule := range s.Rules {
			if !rule.Disabled && rule.Name == r.Rule {
				return security.Event{SourceEventID: uuid.NewString(), ObservedAt: r.Time.UTC(), Revision: s.Revision, Source: security.Falco,
					RuleID: rule.ID, Kind: security.Runtime, Decision: security.Detected, Phase: s.Phase, ReasonCode: "native_runtime",
					ResourceClass: "runtime", Process: processLabel(r.Fields.Process), Parent: processLabel(r.Fields.Parent)}, true, nil
			}
		}
		return security.Event{}, false, errSensorOutput
	}
	if r.Message != r.Rule {
		return security.Event{}, false, errSensorOutput
	}
	if r.Rule == "security_write" {
		if id != "host" {
			return security.Event{}, false, nil
		}
	} else if id == "" || id == "host" || id != s.ContainerID {
		return security.Event{}, false, nil
	}
	for _, rule := range s.Rules {
		if rule.Match != r.Rule {
			continue
		}
		p, ok := runtimePredicates[r.Rule]
		if !ok {
			return security.Event{}, false, errSensorOutput
		}
		return security.Event{SourceEventID: uuid.NewString(), ObservedAt: r.Time.UTC(), Revision: s.Revision, Source: security.Falco,
			RuleID: rule.ID, Kind: security.Runtime, Decision: security.Detected, Phase: s.Phase,
			ReasonCode: r.Rule, ResourceClass: p.class, Process: processLabel(r.Fields.Process), Parent: processLabel(r.Fields.Parent)}, true, nil
	}
	return security.Event{}, false, nil
}

type earlyObservation struct {
	container string
	event     security.Event
}

// runtimeMonitor spans the devcontainer lifecycle. Only sanitized records
// and short local container IDs wait for the CLI to identify the primary.
type runtimeMonitor struct {
	lifecycle         sync.Mutex
	worker            func(context.Context, chan<- struct{}) error
	cancel            context.CancelFunc
	done              chan struct{}
	mu                sync.Mutex
	sensor            runtimeSensor
	early             []earlyObservation
	emit              func(security.Event)
	dropped, rejected uint64
	probe             time.Time
	proofPath         string
	detection         chan time.Time
}

func (m *runtimeMonitor) begin(rebuild bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropped += uint64(len(m.early))
	m.early = nil
	m.sensor.ContainerID = ""
	m.sensor.Phase = security.Setup
	if rebuild {
		m.probe = time.Time{}
		m.sensor.Phase = security.Rebuild
	}
}
func (m *runtimeMonitor) bind(id string) {
	if m == nil || !dockerContainerID.MatchString(id) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sensor.ContainerID = id[:12]
	for _, r := range m.early {
		if r.container == id[:12] {
			m.emit(r.event)
		}
	}
	m.early = nil
}
func (m *runtimeMonitor) interactive(id string) {
	if m == nil || !dockerContainerID.MatchString(id) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if id[:12] == m.sensor.ContainerID {
		m.sensor.Phase = security.Interactive
	}
}
func (m *runtimeMonitor) consume(line []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sensor
	if m.detection != nil && bytes.Contains(line, []byte("shiftbox_detection_probe")) {
		var r kernelRecord
		if json.Unmarshal(line, &r) == nil && r.Rule == "shiftbox_detection_probe" && r.Source == "syscall" && r.Message == r.Rule {
			select {
			case m.detection <- r.Time:
			default:
			}
			return
		}
	}
	if s.ContainerID == "" {
		var r kernelRecord
		if json.Unmarshal(line, &r) != nil {
			m.rejected++
			return
		}
		s.ContainerID = r.origin()
	}
	e, ok, err := s.observe(line)
	if err != nil {
		m.rejected++
		return
	}
	if !ok {
		return
	}
	if m.sensor.ContainerID == "" && s.ContainerID != "host" {
		if len(m.early) >= 100 {
			m.dropped++
			return
		}
		m.early = append(m.early, earlyObservation{s.ContainerID, e})
		return
	}
	m.emit(e)
}

func (m *runtimeMonitor) metrics(line []byte) bool {
	var sample struct {
		Fields map[string]jsontext.Value `json:"output_fields"`
	}
	if json.Unmarshal(line, &sample) != nil {
		return false
	}
	var events, loss bool
	var drops uint64
	for k, raw := range sample.Fields {
		if k != "scap.n_evts" && !strings.HasSuffix(k, ".n_drops") {
			continue
		}
		var value uint64
		if raw.Kind() != '0' || json.Unmarshal(raw, &value) != nil {
			return false
		}
		if k == "scap.n_evts" {
			events = true
		} else {
			loss = true
			drops = max(drops, value)
		}
	}
	if !events || !loss {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropped += m.sensor.observeDrops(drops)
	m.probe = time.Now().UTC()
	return true
}

// The guest uses Docker. Probing its underlying containerd socket as a CRI
// service can put a plain-text plugin warning in Falco's JSON event stream.
// The plugin schema requires an explicit choice for each of these engines.
func dockerEngineConfig() map[string]any {
	engines := map[string]any{
		"docker": map[string]any{"enabled": true, "sockets": []string{"/var/run/docker.sock"}},
	}
	for _, name := range []string{"bpm", "containerd", "cri", "libvirt_lxc", "lxc", "podman"} {
		engines[name] = map[string]any{"enabled": false}
	}
	return engines
}

// run starts only for an issued runtime section. The caller waits for the
// first kernel sample before setup. The pipes never enter the workspace,
// journal or a persistent telemetry file.
func (m *runtimeMonitor) run(ctx context.Context, ready chan<- struct{}) error {
	dir, err := os.MkdirTemp("", "shiftbox-falco-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	proof := filepath.Join(dir, "probe")
	if err := os.WriteFile(proof, nil, 0600); err != nil {
		return err
	}
	m.mu.Lock()
	m.proofPath = proof
	m.detection = make(chan time.Time, 1)
	m.mu.Unlock()
	rules, err := runtimeCatalog(m.sensor.Rules, proof)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "rules.yaml")
	if err := os.WriteFile(path, rules, 0600); err != nil {
		return err
	}
	cfg := map[string]any{
		"rules_files": []string{path}, "engine": map[string]string{"kind": "modern_ebpf"},
		"json_output": true, "json_include_output_property": false, "json_include_message_property": true, "json_include_tags_property": false,
		"append_output":    []any{map[string]any{"extra_fields": []string{"thread.cgroups", "proc.name", "proc.pname"}}},
		"buffered_outputs": false, "log_stderr": false, "log_syslog": false,
		"stdout_output": map[string]bool{"enabled": true}, "syslog_output": map[string]bool{"enabled": false}, "webserver": map[string]bool{"enabled": false},
		"metrics": map[string]any{"enabled": true, "interval": "15s", "output_rule": false, "output_file": "/proc/self/fd/3", "include_empty_values": true, "kernel_event_counters_enabled": true},
	}
	if f := m.sensor.Rules[0].Native; f != nil {
		if err := nativeRules(cfg, path, f); err != nil {
			return err
		}
		cfg["plugins"] = []any{map[string]any{"name": "container", "library_path": "/usr/local/lib/shiftbox/security/libcontainer.so", "init_config": map[string]any{
			"with_size": false, "label_max_len": 100, "engines": dockerEngineConfig(),
		}}}
		cfg["load_plugins"] = []string{"container"}
	}
	config, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(file, config, 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/local/lib/shiftbox/security/falco", "-c", file)
	metrics, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer metrics.Close()
	defer writer.Close()
	cmd.ExtraFiles = []*os.File{writer}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer output.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	writer.Close()
	var readers sync.WaitGroup
	scan := func(r io.Reader, handle func([]byte)) {
		defer cancel()
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			handle(scanner.Bytes())
		}
	}
	readers.Go(func() { scan(output, m.consume) })
	readers.Go(func() {
		scan(metrics, func(line []byte) {
			if m.metrics(line) && ready != nil {
				close(ready)
				ready = nil
			}
		})
	})
	readers.Wait()
	err = cmd.Wait()
	m.mu.Lock()
	m.probe = time.Time{}
	m.mu.Unlock()
	return err
}

// start waits for kernel counters before monitored setup. An unavailable
// worker leaves coverage unverified without denying routine workspace use.
func (m *runtimeMonitor) start(ctx context.Context) {
	if m == nil || m.sensor.Revision < 1 {
		return
	}
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	if m.cancel != nil {
		select {
		case <-m.done:
			m.cancel()
		default:
			return
		}
	}
	worker := m.worker
	if worker == nil {
		worker = m.run
	}
	workerCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	ready, done := make(chan struct{}), make(chan struct{})
	m.done = done
	go func() {
		defer close(done)
		if err := worker(workerCtx, ready); err != nil && workerCtx.Err() == nil {
			m.mu.Lock()
			m.rejected++
			m.mu.Unlock()
		}
	}()
	select {
	case <-ready:
	case <-done:
	case <-time.After(30 * time.Second):
		cancel()
	case <-ctx.Done():
		cancel()
	}
}

func (m *runtimeMonitor) stop() {
	if m == nil {
		return
	}
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	if m.cancel != nil {
		m.cancel()
		<-m.done
		m.cancel = nil
	}
}

// Confirm a fresh kernel read through this worker's own temporary rule.
func (m *runtimeMonitor) detect(ctx context.Context) error {
	m.mu.Lock()
	path, seen := m.proofPath, m.detection
	m.mu.Unlock()
	start := time.Now()
	if _, err := os.ReadFile(path); err != nil {
		return errSensorOutput
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case at := <-seen:
			if !at.Before(start) {
				return nil
			}
		}
	}
}
