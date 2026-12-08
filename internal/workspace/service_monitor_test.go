package workspace

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func monitorStartup() ServiceStartup {
	return ServiceStartup{
		ServiceBinding: ServiceBinding{WorkspaceID: "dev", OperationID: "fresh", Generation: 1,
			DispatchVersion: 4, PrimaryID: "final", TunnelID: 7},
		Starting: true, AdmittedAt: time.Now(), Probeable: true, ClaudeEnabled: true,
	}
}

// Each check has its own completion channel. The test controls the precise
// order in which the routes become available, independently of the fake clock.
type monitorChecks map[string]chan chan ServiceProof

func newMonitorChecks() monitorChecks {
	return monitorChecks{"code-server": make(chan chan ServiceProof), "ssh": make(chan chan ServiceProof), "claude-code": make(chan chan ServiceProof)}
}

func (c monitorChecks) run(ctx context.Context, _ ServiceBinding, service string) ServiceProof {
	reply := make(chan ServiceProof)
	select {
	case <-ctx.Done():
		return ServiceProof{}
	case c[service] <- reply:
	}
	select {
	case <-ctx.Done():
		return ServiceProof{}
	case result := <-reply:
		return result
	}
}

func (c monitorChecks) next(t *testing.T, service string) chan ServiceProof {
	t.Helper()
	synctest.Wait()
	select {
	case reply := <-c[service]:
		return reply
	default:
		t.Fatalf("%s check was not started at %v", service, time.Now())
		return nil
	}
}

func (c monitorChecks) idle(t *testing.T, service string) {
	t.Helper()
	synctest.Wait()
	select {
	case <-c[service]:
		t.Fatalf("unexpected %s check at %v", service, time.Now())
	default:
	}
}

func monitorState(t *testing.T, m *ServiceMonitor, service, want string) {
	t.Helper()
	synctest.Wait()
	got := m.Snapshot("dev")[service]
	if got.State != want {
		t.Fatalf("Snapshot(dev)[%s] = %+v, want state %s", service, got, want)
	}
}

// Multiple views, helper requests and lifecycle checks share the same three
// outstanding probes. A retry does not wait for a timer or wake either view.
func TestServiceMonitorIndependentStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checks := newMonitorChecks()
		m := NewServiceMonitor(checks.run)
		defer m.Close()
		start := monitorStartup()
		var events atomic.Int32
		cancel := m.Subscribe(func(id string) {
			if id == "dev" {
				events.Add(1)
			}
		})
		defer cancel()
		m.Update(start)
		browser := checks.next(t, "code-server")
		ssh := checks.next(t, "ssh")
		claude := checks.next(t, "claude-code")
		for range 4 {
			go func() { m.Update(start); m.Snapshot("dev") }()
		}
		result := make(chan ServiceObservation, 1)
		go func() {
			o, _ := m.Wait(t.Context(), start.ServiceBinding, "claude-code")
			result <- o
		}()
		for id := range checks {
			checks.idle(t, id)
		}
		count := events.Load()
		for range 2 {
			ssh <- ServiceProof{}
			ssh = checks.next(t, "ssh")
		}
		if got := events.Load(); got != count {
			t.Fatalf("notifications after transient misses = %d, want %d", got, count)
		}
		claude <- ServiceProof{Available: true, ProjectFolder: "/workspaces/dev"}
		o := <-result
		if o.State != "available" || o.ProjectFolder != "/workspaces/dev" || o.ServiceBinding != start.ServiceBinding {
			t.Fatalf("Wait(claude-code) = %+v, want available folder bound to original primary", o)
		}
		monitorState(t, m, "code-server", "starting")
		monitorState(t, m, "ssh", "starting")
		ssh <- ServiceProof{Failure: "Workspace SSH host key changed"}
		browser <- ServiceProof{Available: true}
		monitorState(t, m, "ssh", "failed")
		monitorState(t, m, "code-server", "available")
		for id := range checks {
			checks.idle(t, id)
		}
		time.Sleep(30 * time.Second)
		for id := range checks {
			checks.next(t, id) <- ServiceProof{}
			checks.idle(t, id)
		}
		monitorState(t, m, "ssh", "failed")
	})
}

// A held required hook consumes the original admission budget. Both views
// and the click waiting before the first dispatch must see its expiry.
func TestServiceMonitorDeadlineDuringGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checks := newMonitorChecks()
		m := NewServiceMonitor(checks.run)
		defer m.Close()
		start := monitorStartup()
		start.Probeable = false
		start.PrimaryID, start.TunnelID, start.DispatchVersion = "", 0, 0
		start.AdmittedAt = time.Now().Add(-11 * time.Minute)
		m.Update(start)
		result := make(chan ServiceObservation, 1)
		go func() {
			o, _ := m.Wait(t.Context(), start.ServiceBinding, "ssh")
			result <- o
		}()
		for id := range checks {
			checks.idle(t, id)
			monitorState(t, m, id, "starting")
		}
		time.Sleep(time.Minute)
		for id := range checks {
			monitorState(t, m, id, "timed_out")
		}
		if got := <-result; got.State != "timed_out" {
			t.Errorf("Wait(ssh) = %+v, want timeout during shared gate", got)
		}
	})
}

// A success delivered at the deadline may enable a new click. The first click
// must time out even if the scheduled deadline callback has not yet executed.
func TestServiceMonitorLateCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checks := newMonitorChecks()
		m := NewServiceMonitor(checks.run)
		defer m.Close()
		start := monitorStartup()
		now := start.AdmittedAt
		m.now = func() time.Time { return now }
		m.Update(start)
		check := checks.next(t, "ssh")
		result := make(chan ServiceObservation, 1)
		go func() {
			o, _ := m.Wait(t.Context(), start.ServiceBinding, "ssh")
			result <- o
		}()
		synctest.Wait()
		now = now.Add(ServiceStartupTimeout)
		check <- ServiceProof{Available: true}
		if got := <-result; got.State != "timed_out" {
			t.Errorf("Wait(ssh) at exact deadline = %+v, want timeout", got)
		}
		monitorState(t, m, "ssh", "available")
		o, err := m.Wait(t.Context(), start.ServiceBinding, "ssh")
		if err != nil || o.State != "available" {
			t.Errorf("new Wait(ssh) = %+v, %v, want available", o, err)
		}
	})
}

// Routine misses after startup cannot keep an earlier success alive. The
// browser and SSH observations age separately from their own successful check.
func TestServiceMonitorIndependentExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checks := newMonitorChecks()
		m := NewServiceMonitor(checks.run)
		defer m.Close()
		start := monitorStartup()
		start.Starting = false
		m.Update(start)
		checks.next(t, "code-server") <- ServiceProof{Available: true}
		checks.next(t, "ssh") <- ServiceProof{}
		monitorState(t, m, "ssh", "unknown")
		time.Sleep(30 * time.Second)
		checks.next(t, "ssh") <- ServiceProof{Available: true}
		monitorState(t, m, "ssh", "available")
		var events atomic.Int32
		cancel := m.Subscribe(func(string) { events.Add(1) })
		defer cancel()
		time.Sleep(60 * time.Second)
		monitorState(t, m, "code-server", "unknown")
		monitorState(t, m, "ssh", "available")
		if events.Load() == 0 {
			t.Error("Subscribe received no invalidation when browser evidence expired")
		}
		time.Sleep(30 * time.Second)
		monitorState(t, m, "ssh", "unknown")
	})
}

// Replacing a primary within one generation must cancel and join the previous
// check before probing the new target, even if the old check returns success.
func TestServiceMonitorJoinsReplacedCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelled, release := make(chan struct{}), make(chan struct{})
		var replacement atomic.Bool
		m := NewServiceMonitor(func(ctx context.Context, b ServiceBinding, id string) ServiceProof {
			if id == "ssh" && b.PrimaryID == "final" {
				<-ctx.Done()
				close(cancelled)
				<-release
				return ServiceProof{Available: true}
			}
			if id == "ssh" {
				replacement.Store(true)
			}
			<-ctx.Done()
			return ServiceProof{}
		})
		defer m.Close()
		start := monitorStartup()
		m.Update(start)
		old := make(chan error, 1)
		go func() {
			_, err := m.Wait(t.Context(), start.ServiceBinding, "ssh")
			old <- err
		}()
		synctest.Wait()
		start.PrimaryID = "replacement"
		go m.Update(start)
		<-cancelled
		synctest.Wait()
		premature := replacement.Load()
		close(release)
		synctest.Wait()
		if premature || !replacement.Load() {
			t.Errorf("replacement check before/after joining old check = %t/%t, want false/true", premature, replacement.Load())
		}
		if err := <-old; err == nil {
			t.Errorf("Wait(old primary) accepted replacement, want binding conflict")
		}
		if o := m.Snapshot("dev")["ssh"]; o.PrimaryID != "replacement" || o.State == "available" {
			t.Errorf("Snapshot(dev)[ssh] = %+v, want replacement without old success", o)
		}
	})
}

// When varying check durations shift ordinary retries, freshness expiry must
// wake the checker immediately rather than waiting out the next interval.
func TestServiceMonitorChecksOnExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checks := newMonitorChecks()
		m := NewServiceMonitor(checks.run)
		defer m.Close()
		start := monitorStartup()
		start.Starting = false
		m.Update(start)
		checks.next(t, "ssh") <- ServiceProof{Available: true}
		monitorState(t, m, "ssh", "available")
		for range 2 {
			time.Sleep(30 * time.Second)
			reply := checks.next(t, "ssh")
			time.Sleep(7 * time.Second)
			reply <- ServiceProof{}
			synctest.Wait()
		}
		time.Sleep(16 * time.Second)
		monitorState(t, m, "ssh", "unknown")
		checks.next(t, "ssh") <- ServiceProof{Available: true}
		monitorState(t, m, "ssh", "available")
	})
}

// Browser readiness can settle the power journal while a user still waits on
// SSH. Its own startup retries and original admission deadline remain active.
func TestServiceMonitorFinishesEachStartupIndependently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checks := newMonitorChecks()
		m := NewServiceMonitor(checks.run)
		defer m.Close()
		start := monitorStartup()
		m.Update(start)
		checks.next(t, "code-server") <- ServiceProof{Available: true}
		ssh := checks.next(t, "ssh")
		monitorState(t, m, "code-server", "available")
		start.Starting = false
		m.Update(start)
		monitorState(t, m, "ssh", "starting")
		ssh <- ServiceProof{}
		checks.next(t, "ssh") <- ServiceProof{Available: true}
		monitorState(t, m, "ssh", "available")
	})
}
