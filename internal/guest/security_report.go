package guest

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

const SecurityHeader = "ShiftBox-Security"
const SecurityPath = "/internal/v1/guest/security/"
const maxSecurityBytes = 256 << 10
const maxSecurityEvents = 100

// RuntimeOffer is an optional initial runtime assignment. Only the paired
// policy coordinator can confirm agent coverage or change an active pair.
type RuntimeOffer struct {
	Generation int64                  `json:"generation,omitempty"`
	Repository string                 `json:"repository,omitempty"`
	Commit     string                 `json:"commit,omitempty"`
	Label      string                 `json:"label,omitempty"`
	Digest     string                 `json:"digest,omitempty"`
	Agent      []security.AgentRule   `json:"agent,omitempty"`
	Revision   int64                  `json:"revision"`
	Mode       security.Mode          `json:"mode"`
	Rules      []security.RuntimeRule `json:"rules,omitempty"`
}

type securityReporter struct {
	currentAgent                atomic.Pointer[agentMonitor]
	stateDir                    string
	primary                     string
	swap                        sync.Mutex
	coordinator                 *SecurityCoordinator
	listener                    net.Listener
	workers                     sync.WaitGroup
	paired                      atomic.Int64
	unconfirmed                 atomic.Int64
	check                       func(context.Context) bool
	client                      *http.Client
	endpoint, protocol, release string
	generation                  int64

	queue  chan security.Event
	lost   atomic.Uint64
	cancel context.CancelFunc
}

var errSecurityReport = errors.New("security report unavailable")

func (r *securityReporter) post(ctx context.Context, route string, fields map[string]any, ids []string) error {
	fields["generation"] = r.generation
	fields["protocolVersion"] = r.protocol
	fields["guestRelease"] = r.release
	data, err := json.Marshal(fields)
	if err != nil || len(data) > maxSecurityBytes {
		return errSecurityReport
	}
	target := guestDiagnosticEndpoint(r.endpoint, SecurityPath+route)
	attempts := 3
	// Re-probe status after an ambiguous receipt. Only event batches are
	// replayed byte for byte.
	if route == "status" {
		attempts = 1
	}
	for attempt := range attempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(data))
		if err != nil {
			return errSecurityReport
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := r.client.Do(req)
		if err != nil {
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(res.Body, maxSecurityBytes+1))
		res.Body.Close()
		if readErr != nil || len(raw) > maxSecurityBytes {
			continue
		}
		if res.StatusCode == 204 && ids == nil {
			return nil
		}
		if res.StatusCode == 200 && ids != nil {
			var reply struct {
				Acknowledged []string `json:"acknowledged"`
			}
			if json.Unmarshal(raw, &reply) == nil && slices.Equal(ids, reply.Acknowledged) {
				return nil
			}
			continue
		}
		if res.StatusCode < 500 && res.StatusCode != 429 {
			break
		}
	}
	return errSecurityReport
}

func (r *securityReporter) sendEvents(ctx context.Context, events []security.Event) error {
	if len(events) == 0 || len(events) > maxSecurityEvents {
		return errSecurityReport
	}
	ids := make([]string, len(events))
	for i, e := range events {
		ids[i] = e.SourceEventID
	}
	return r.post(ctx, "events", map[string]any{"events": events}, ids)
}

func (r *securityReporter) stop() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	r.workers.Wait()
	if s := r.coordinator.active.Load(); s != nil && s.pair != nil {
		s.pair.Stop()
	}
	r.currentAgent.Store(nil)
	r.cancel = nil
	r.listener = nil
	r.coordinator = nil
}

func (r *securityReporter) configure(ctx context.Context, generation int64, offer *RuntimeOffer, primary string) *runtimeMonitor {
	if r == nil {
		return nil
	}
	if r.generation != generation {
		r.stop()
	}
	if r.coordinator == nil {
		if offer == nil {
			if _, err := os.Stat(filepath.Join(r.stateDir, "security-active.json")); err != nil {
				return nil
			}
		}
		ctx, r.cancel = context.WithCancel(ctx)
		r.generation = generation
		r.primary = primary
		r.lost.Store(0)
		r.paired.Store(0)
		r.unconfirmed.Store(0)
		r.queue = make(chan security.Event, 400)
		c := &SecurityCoordinator{StateDir: r.stateDir, generation: generation, Stage: r.stage, Report: r.status, Emit: r.emit,
			mode: func(mode security.Mode) error { return r.publishMode(ctx, mode) }}
		c.onCommit = func(p *SecurityPair) {
			if p == nil {
				r.currentAgent.Store(nil)
			} else {
				r.currentAgent.Store(p.agent)
			}
		}
		r.coordinator = c
		_ = c.Restore(ctx, generation)
		if offer != nil && offer.Generation == generation && c.Current().Revision < offer.Revision {
			_ = c.Apply(ctx, *offer)
		}
		r.workers.Go(func() { r.report(ctx) })
		r.workers.Go(func() {
			_ = WatchSecurity(ctx, r.client, r.endpoint, r.protocol, r.release, generation, func() int64 { return c.Current().Revision }, func(ctx context.Context, o RuntimeOffer) error {
				// A concurrent rebuild owns the current container binding. Retry on the
				// next watch rather than staging against a disappearing container.
				if !r.swap.TryLock() {
					return errSecurityReport
				}
				defer r.swap.Unlock()
				return c.Apply(ctx, o)
			})
		})
	}
	if s := r.coordinator.active.Load(); s != nil && s.pair != nil {
		s.pair.runtime.start(ctx)
		return s.pair.runtime
	}
	return nil
}

func (r *securityReporter) emit(e security.Event) {
	select {
	case r.queue <- e:
	default:
		r.lost.Add(1)
	}
}

func (r *securityReporter) bind(primary string) {
	r.primary = primary
	r.currentAgent.Load().bind(primary)
}

func (r *securityReporter) stage(ctx context.Context, o RuntimeOffer, emit func(security.Event)) (*SecurityPair, error) {
	ctx, cancel := context.WithCancel(ctx)
	m := &runtimeMonitor{sensor: runtimeSensor{Revision: o.Revision, Rules: o.Rules, Phase: security.Setup}, emit: emit}
	m.bind(r.primary)
	m.interactive(r.primary)
	a := &agentMonitor{mode: o.Mode, rules: effectiveAgentRules(o.Agent), revision: o.Revision, emit: emit, primary: r.primary, check: r.check}
	var workers sync.WaitGroup
	workers.Go(func() { a.workers(ctx) })
	m.start(ctx)
	return &SecurityPair{runtime: m, agent: a, Stop: func() { cancel(); m.stop(); workers.Wait() }, Probe: func(ctx context.Context) error {
		m.mu.Lock()
		live := !m.probe.IsZero() && time.Since(m.probe) < 90*time.Second
		m.mu.Unlock()
		if !live || m.detect(ctx) != nil {
			return errHook
		}
		return a.checkCandidate(ctx)
	}}, nil
}

// Exercise the plugin directly, with opaque synthetic tokens, before routing
// native requests to it. This never counts as evidence of a real invocation.
func (a *agentMonitor) checkCandidate(ctx context.Context) error {
	a.mu.Lock()
	socket, primary := a.socket, a.primary
	a.mu.Unlock()
	if primary != "" && (a.check == nil || !a.check(ctx)) {
		return errHook
	}
	if !a.probeWorker(ctx, socket) {
		return errHook
	}
	if a.native() {
		return nil
	}
	seen := map[security.Decision]bool{}
	for _, rule := range a.rules {
		if seen[rule.Action] {
			continue
		}
		req := hookRequest{Tool: rule.Tool, Target: targetKey(rule.Path)}
		want := rule.Action
		if d, err := brokerRequest(ctx, socket, req); err != nil || d != want {
			return errHook
		}
		seen[want] = true
	}
	return nil
}

// The developer only needs the fallback mode. The policy and active record
// stay in the guest's private state directory.
func (r *securityReporter) publishMode(ctx context.Context, mode security.Mode) error {
	if mode == "" {
		mode = security.Off
	}
	if mode != security.Off && r.listener == nil {
		l, err := listenSecurityHook()
		if err != nil {
			return err
		}
		r.listener = l
		r.workers.Go(func() {
			serveSecurityHook(ctx, l, func(ctx context.Context, conn net.Conn) {
				c := r.coordinator
				c.gate.RLock()
				defer c.gate.RUnlock()
				if s := c.active.Load(); s != nil && s.pair != nil {
					s.pair.agent.handle(ctx, conn)
				}
			})
		})
	}
	f, err := os.CreateTemp(credentialDirectory, ".security-mode-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(string(mode))
	if errors.Join(err, f.Chmod(0644), f.Close()) != nil {
		return errHook
	}
	if err := os.Rename(f.Name(), filepath.Join(credentialDirectory, "security.mode")); err != nil {
		return err
	}
	if mode == security.Off && r.listener != nil {
		r.listener.Close()
		r.listener = nil
	}
	return nil
}

func (r *securityReporter) status(ctx context.Context, o RuntimeOffer, code string) error {
	fields := map[string]any{"revision": o.Revision, "mode": o.Mode, "digest": o.Digest, "runtimeReady": false, "agentReady": false}
	if code != "" {
		fields["failureCode"] = code
		return r.post(ctx, "status", fields, nil)
	}
	s := r.coordinator.active.Load()
	if s == nil || s.offer.Revision != o.Revision {
		return errSecurityReport
	}
	if s.pair != nil {
		m := s.pair.runtime
		m.mu.Lock()
		fields["runtimeReady"] = !m.probe.IsZero() && time.Since(m.probe) < 90*time.Second
		fields["droppedCount"] = m.dropped + r.lost.Load()
		fields["rejectedCount"] = m.rejected
		m.mu.Unlock()
		ready, missing, degraded, installed := s.pair.agent.probe(ctx)
		// Advertise the adapter capability separately from readiness. Earlier
		// agents omit this field and receive a conservative assessment.
		if s.pair.agent.native() {
			fields["expandedInputs"] = true
		}
		fields["agentInstalled"] = installed
		fields["agentReady"] = ready
		fields["missingHook"] = missing
		fields["agentDegraded"] = degraded
	}
	if r.coordinator.active.Load() != s {
		return errSecurityReport
	}
	if err := r.post(ctx, "status", fields, nil); err != nil {
		r.unconfirmed.Store(o.Revision)
		return err
	}
	r.unconfirmed.CompareAndSwap(o.Revision, 0)
	if fields["runtimeReady"] == true && fields["agentInstalled"] == true {
		r.paired.Store(o.Revision)
	}
	return nil
}

func (r *securityReporter) report(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			o := r.coordinator.Current()
			if o.Revision > 0 && r.unconfirmed.Load() == o.Revision {
				if r.swap.TryLock() {
					_ = r.coordinator.Apply(ctx, o)
					r.swap.Unlock()
				}
			} else if o.Revision > 0 {
				_ = r.status(ctx, o, "")
			}
		case first := <-r.queue:
			batch := []security.Event{first}
			for len(batch) < maxSecurityEvents && len(r.queue) > 0 {
				batch = append(batch, <-r.queue)
			}
			o := r.coordinator.Current()
			if r.paired.Load() != o.Revision {
				for _, e := range batch {
					if e.Source == security.Prempti || e.Phase == security.Interactive {
						_ = r.status(ctx, o, "")
						break
					}
				}
			}
			if err := r.sendEvents(ctx, batch); err != nil {
				r.lost.Add(uint64(len(batch)))
			}
		}
	}
}

// Bridge requests run on SSH goroutines independently of the poll loop.
func (r *securityReporter) newBridge() {
	if r == nil {
		return
	}
	if a := r.currentAgent.Load(); a != nil {
		a.mu.Lock()
		a.observed = false
		a.epoch++
		a.mu.Unlock()
	}
}

func (r *securityReporter) retryOffline(err error, firstPoll bool) bool {
	if !errors.Is(err, errGuestPollUnavailable) || r.coordinator == nil || r.coordinator.Current().Revision == 0 {
		return false
	}
	if !firstPoll {
		return true
	}
	trial, err := loadGuestUpdateTrial(filepath.Join(r.stateDir, "update-trial.json"))
	return err == nil && trial.Phase != "testing"
}
