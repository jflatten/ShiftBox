package workspace

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	ServiceSSH    = "ssh"
	ServiceClaude = "claude-code"

	ServiceStarting  = "starting"
	ServiceAvailable = "available"
	ServiceFailed    = "failed"
	ServiceTimedOut  = "timed_out"
	ServiceUnknown   = "unknown"

	ServiceStartupTimeout = 12 * time.Minute
	serviceCheckInterval  = 30 * time.Second
	serviceCheckTimeout   = 10 * time.Second
)

var ErrServiceSuperseded = errors.New("the workspace service request is no longer current")

// ServiceBinding names the specific primary for which a result can be used.
// An admitted startup can gain its dispatch, final primary and tunnel later.
type ServiceBinding struct {
	InstallationID, WorkspaceID, OperationID, PrimaryID string
	Generation, DispatchVersion, ManualStopVersion      int64
	TunnelID                                            uint64
	EarlyReceipt                                        bool
}

// ServiceStartup is the current authenticated controller snapshot. Probeable
// requires both the shared gate receipt and current controller-side eligibility.
type ServiceStartup struct {
	ServiceBinding
	AdmittedAt                         time.Time
	Starting, Probeable, ClaudeEnabled bool
	GateFailure, BrowserFailure        string
}

// ServiceProof is returned by an authenticated route check. Its zero value
// denotes an expected miss. Failure must be a classified, user-facing reason.
type ServiceProof struct {
	Available              bool
	Failure, ProjectFolder string
}

// ServiceObservation holds controller-internal proof. Only State and Reason
// are intended for the caller-filtered browser health projection.
type ServiceObservation struct {
	ServiceBinding
	Service, State, Reason, ProjectFolder string
	CheckedAt, ExpiresAt, Deadline        time.Time
}

type serviceCheck func(context.Context, ServiceBinding, string) ServiceProof

type monitoredService struct {
	ServiceObservation
	probeable  bool
	cancel     context.CancelFunc
	done       chan struct{}
	expiry     *time.Timer
	wake       chan struct{}
	nextExpiry time.Time
}

type monitorRow struct {
	start    ServiceStartup
	services map[string]*monitoredService
}

type serviceWait struct {
	attached bool
	binding  ServiceBinding
	service  string
	done     chan serviceOutcome
}

type serviceOutcome struct {
	observation ServiceObservation
	err         error
}

// ServiceMonitor shares live route evidence between views, lifecycle workers
// and entry requests. Update and Remove serialize replacements and join checks.
type ServiceMonitor struct {
	updateMu    sync.Mutex
	mu          sync.Mutex
	rows        map[string]*monitorRow
	waiters     map[*serviceWait]struct{}
	subscribers map[*func(string)]struct{}
	check       serviceCheck
	now         func() time.Time
	closed      bool
}

func NewServiceMonitor(check func(context.Context, ServiceBinding, string) ServiceProof) *ServiceMonitor {
	return &ServiceMonitor{
		rows: make(map[string]*monitorRow), waiters: make(map[*serviceWait]struct{}),
		subscribers: make(map[*func(string)]struct{}), check: check, now: time.Now,
	}
}

// Update applies one snapshot from the journal and the current tunnel registry.
// Callers serialize acquiring those source snapshots with submitting them.
func (m *ServiceMonitor) Update(start ServiceStartup) {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	m.mu.Lock()
	if m.closed || start.WorkspaceID == "" {
		m.mu.Unlock()
		return
	}
	row := m.rows[start.WorkspaceID]
	if row == nil {
		row = &monitorRow{services: make(map[string]*monitoredService)}
		m.rows[start.WorkspaceID] = row
	} else if row.start == start {
		m.mu.Unlock()
		return
	}
	row.start = start
	now := m.now()
	changed := false
	var stopping []<-chan struct{}
	var starting []*monitoredService
	for _, id := range []string{ProbeCodeServer, ServiceSSH, ServiceClaude} {
		old := row.services[id]
		failure := start.GateFailure
		if id == ProbeCodeServer && failure == "" {
			failure = start.BrowserFailure
		}
		enabled := id != ServiceClaude || start.ClaudeEnabled
		probeable := enabled && start.Probeable && start.PrimaryID != "" && start.TunnelID != 0 && failure == "" && m.check != nil
		if old != nil && enabled && old.ServiceBinding == start.ServiceBinding && old.probeable == probeable {
			changed = m.applyStartupLocked(old, start, failure, now) || changed
			continue
		}
		if old != nil {
			old.stop()
			if old.done != nil {
				stopping = append(stopping, old.done)
			}
			delete(row.services, id)
			changed = true
		}
		if !enabled {
			continue
		}
		s := &monitoredService{ServiceObservation: ServiceObservation{
			ServiceBinding: start.ServiceBinding, Service: id, State: ServiceUnknown,
		}, probeable: probeable}
		if start.Starting {
			s.State = ServiceStarting
		}
		if old != nil && sameServiceAttempt(old.ServiceBinding, start.ServiceBinding) {
			// Losing a proven route immediately removes entry. Preserve a prior
			// terminal result across first dispatch/tunnel arrival after timeout.
			switch {
			case old.State == ServiceStarting:
				s.State, s.Deadline = old.State, old.Deadline
			case old.State == ServiceTimedOut || old.State == ServiceFailed:
				s.State, s.Reason = old.State, old.Reason
			case old.State == ServiceAvailable || old.State == ServiceUnknown:
				s.State = ServiceUnknown
			}
		}
		row.services[id] = s
		m.applyStartupLocked(s, start, failure, now)
		changed = true
		if probeable {
			starting = append(starting, s)
		}
	}
	// Retire obsolete waiters now. No stale success can appear while the
	// previously bound transports are unwinding outside the lock.
	if changed {
		m.changedLocked(start.WorkspaceID)
	}
	m.mu.Unlock()
	for _, done := range stopping {
		<-done
	}
	m.mu.Lock()
	for _, s := range starting {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel, s.done, s.wake = cancel, make(chan struct{}), make(chan struct{}, 1)
		go m.run(ctx, s)
	}
	m.mu.Unlock()
}

func (m *ServiceMonitor) applyStartupLocked(s *monitoredService, start ServiceStartup, failure string, now time.Time) bool {
	oldState, oldReason := s.State, s.Reason
	if start.Starting {
		s.Deadline = start.AdmittedAt.Add(ServiceStartupTimeout)
	}
	// The browser can settle the power operation before a sibling finishes.
	// A service already starting keeps its own remaining deadline and waiter.
	if failure != "" {
		s.setState(ServiceFailed, failure)
	}
	m.expireLocked(s, now)
	m.armLocked(s, now)
	return s.State != oldState || s.Reason != oldReason
}

func (s *monitoredService) stop() {
	if s.expiry != nil {
		s.expiry.Stop()
	}
	if s.cancel != nil {
		s.cancel()
	}
}

func sameServiceAttempt(a, b ServiceBinding) bool {
	return a.InstallationID == b.InstallationID && a.WorkspaceID == b.WorkspaceID && a.OperationID == b.OperationID &&
		a.Generation == b.Generation && a.ManualStopVersion == b.ManualStopVersion
}

// followsService permits only the first binding of previously absent pieces.
func followsService(a, b ServiceBinding) bool {
	return sameServiceAttempt(a, b) &&
		(a.DispatchVersion == 0 || a.DispatchVersion == b.DispatchVersion) &&
		(a.PrimaryID == "" || a.PrimaryID == b.PrimaryID) &&
		(a.TunnelID == 0 || a.TunnelID == b.TunnelID)
}

func (m *ServiceMonitor) run(ctx context.Context, s *monitoredService) {
	defer close(s.done)
	for ctx.Err() == nil {
		checkCtx, cancel := context.WithTimeout(ctx, serviceCheckTimeout)
		result := m.check(checkCtx, s.ServiceBinding, s.Service)
		if checkCtx.Err() != nil {
			result = ServiceProof{}
		}
		cancel()
		m.mu.Lock()
		if ctx.Err() != nil || m.currentLocked(s.WorkspaceID, s.Service) != s {
			m.mu.Unlock()
			return
		}
		now := m.now()
		// Timer callbacks may be delayed. Publish expiry to direct waiters
		// before a late success can restore the visible service state.
		if m.expireLocked(s, now) {
			m.changedLocked(s.WorkspaceID)
		}
		oldState, oldReason := s.State, s.Reason
		s.CheckedAt = now
		switch {
		case result.Failure != "":
			s.setState(ServiceFailed, result.Failure)
		case result.Available:
			s.State, s.Reason = ServiceAvailable, ""
			s.ExpiresAt = now.Add(probeFreshness)
			s.ProjectFolder = result.ProjectFolder
		}
		if s.State != oldState || s.Reason != oldReason {
			m.changedLocked(s.WorkspaceID)
		}
		m.armLocked(s, now)
		retry := s.State == ServiceStarting
		m.mu.Unlock()
		if retry {
			continue
		}
		timer := time.NewTimer(serviceCheckInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *monitoredService) setState(state, reason string) {
	s.State = state
	s.Reason = boundedServiceReason(reason)
	s.ExpiresAt = time.Time{}
	s.ProjectFolder = ""
}

func boundedServiceReason(reason string) string {
	var b strings.Builder
	for _, r := range reason {
		if unicode.IsControl(r) {
			r = ' '
		}
		if b.Len() >= 240 {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func (m *ServiceMonitor) currentLocked(id, service string) *monitoredService {
	if row := m.rows[id]; row != nil {
		return row.services[service]
	}
	return nil
}

func (m *ServiceMonitor) expireLocked(s *monitoredService, now time.Time) bool {
	switch {
	case s.State == ServiceStarting && !s.Deadline.IsZero() && !now.Before(s.Deadline):
		s.setState(ServiceTimedOut, "Workspace service startup timed out.")
	case s.State == ServiceAvailable && !now.Before(s.ExpiresAt):
		s.setState(ServiceUnknown, "")
		select {
		case s.wake <- struct{}{}:
		default:
		}
	default:
		return false
	}
	return true
}

func (m *ServiceMonitor) armLocked(s *monitoredService, now time.Time) {
	var next time.Time
	switch s.State {
	case ServiceStarting:
		next = s.Deadline
	case ServiceAvailable:
		next = s.ExpiresAt
	}
	if next.Equal(s.nextExpiry) {
		return
	}
	s.nextExpiry = next
	if s.expiry != nil {
		s.expiry.Stop()
		s.expiry = nil
	}
	if next.IsZero() {
		return
	}
	s.expiry = time.AfterFunc(next.Sub(now), func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.currentLocked(s.WorkspaceID, s.Service) == s && m.expireLocked(s, m.now()) {
			m.changedLocked(s.WorkspaceID)
		}
	})
}

// Snapshot reads all live observations together, independently of any caller's
// permissions. Views must filter which services and fields may be disclosed.
func (m *ServiceMonitor) Snapshot(id string) map[string]ServiceObservation {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]ServiceObservation)
	if row := m.rows[id]; row != nil {
		now := m.now()
		for service, s := range row.services {
			if m.expireLocked(s, now) {
				m.changedLocked(id)
			}
			out[service] = s.ServiceObservation
		}
	}
	return out
}

// BeginWait registers the click before its power admission transaction commits.
// The returned function consumes the first outcome after the caller refreshes the
// committed startup. The original request context releases abandoned admissions.
func (m *ServiceMonitor) BeginWait(ctx context.Context, binding ServiceBinding, service string) func(context.Context) (ServiceObservation, error) {
	w := &serviceWait{binding: binding, service: service, done: make(chan serviceOutcome, 1)}
	m.mu.Lock()
	if s := m.currentLocked(binding.WorkspaceID, service); s != nil && m.expireLocked(s, m.now()) {
		m.changedLocked(binding.WorkspaceID)
	}
	m.waiters[w] = struct{}{}
	m.resolveLocked(w)
	m.mu.Unlock()

	stop := context.AfterFunc(ctx, func() {
		m.mu.Lock()
		if _, pending := m.waiters[w]; pending {
			delete(m.waiters, w)
			w.done <- serviceOutcome{err: ctx.Err()}
		}
		m.mu.Unlock()
	})
	return func(active context.Context) (ServiceObservation, error) {
		defer stop()
		m.mu.Lock()
		if _, pending := m.waiters[w]; pending {
			// The committed row has been refreshed. A missing or mismatched row
			// now means the admitted startup was superseded.
			w.attached = true
			m.resolveLocked(w)
		}
		m.mu.Unlock()
		select {
		case outcome := <-w.done:
			if err := active.Err(); err != nil {
				return ServiceObservation{}, err
			}
			return outcome.observation, outcome.err
		case <-active.Done():
			m.mu.Lock()
			delete(m.waiters, w)
			m.mu.Unlock()
			return ServiceObservation{}, active.Err()
		}
	}
}

// Wait consumes the first terminal observation for an already-published startup.
func (m *ServiceMonitor) Wait(ctx context.Context, binding ServiceBinding, service string) (ServiceObservation, error) {
	return m.BeginWait(ctx, binding, service)(ctx)
}

func (m *ServiceMonitor) resolveLocked(w *serviceWait) {
	s := m.currentLocked(w.binding.WorkspaceID, w.service)
	var result serviceOutcome
	switch {
	case m.closed:
		result.err = ErrServiceSuperseded
	case s == nil || !followsService(w.binding, s.ServiceBinding):
		if !w.attached {
			// A stopped click can register before its first monitor row exists.
			return
		}
		result.err = ErrServiceSuperseded
	case s.State == ServiceStarting:
		w.binding = s.ServiceBinding
		w.attached = true
		return
	default:
		result.observation = s.ServiceObservation
	}
	delete(m.waiters, w)
	w.done <- result
}

// Subscribe registers a change callback. A callback must only enqueue a wakeup
// and return promptly; it runs under the monitor lock after waiter delivery.
func (m *ServiceMonitor) Subscribe(notify func(string)) func() {
	m.mu.Lock()
	if !m.closed {
		m.subscribers[&notify] = struct{}{}
	}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.subscribers, &notify)
		m.mu.Unlock()
	}
}

func (m *ServiceMonitor) changedLocked(id string) {
	for w := range m.waiters {
		if w.binding.WorkspaceID == id {
			m.resolveLocked(w)
		}
	}
	for sub := range m.subscribers {
		(*sub)(id)
	}
}

// Remove retires a stopped, deleted or otherwise ineligible workspace.
func (m *ServiceMonitor) Remove(id string) {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	m.remove(id)
}

func (m *ServiceMonitor) remove(id string) {
	m.mu.Lock()
	row := m.rows[id]
	if row != nil {
		delete(m.rows, id)
		for _, s := range row.services {
			s.stop()
		}
		m.changedLocked(id)
	}
	m.mu.Unlock()
	if row != nil {
		for _, s := range row.services {
			if s.done != nil {
				<-s.done
			}
		}
	}
}

// Close discards live evidence and ends all checks and pending opens.
func (m *ServiceMonitor) Close() {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	m.mu.Lock()
	m.closed = true
	for w := range m.waiters {
		m.resolveLocked(w)
	}
	m.mu.Unlock()
	for id := range m.rows {
		m.remove(id)
	}
	m.mu.Lock()
	clear(m.subscribers)
	m.mu.Unlock()
}

// Refresh invalidates caller-specific visibility and service policy on open
// views, including installations with no live observations.
func (m *ServiceMonitor) Refresh() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for sub := range m.subscribers {
		(*sub)("")
	}
}

// GuardAvailable registers an established service stream against its exact
// proof. Cancellation is synchronous with invalidation and only signals the
// stream's context; the registry still owns session and connection revocation.
func (m *ServiceMonitor) GuardAvailable(binding ServiceBinding, service string, cancel context.CancelFunc) (func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := func() bool {
		s := m.currentLocked(binding.WorkspaceID, service)
		return s != nil && s.ServiceBinding == binding && s.State == ServiceAvailable && m.now().Before(s.ExpiresAt)
	}
	if !current() {
		return nil, false
	}
	notify := func(id string) {
		if id == binding.WorkspaceID && !current() {
			cancel()
		}
	}
	m.subscribers[&notify] = struct{}{}
	return func() {
		m.mu.Lock()
		delete(m.subscribers, &notify)
		m.mu.Unlock()
	}, true
}
