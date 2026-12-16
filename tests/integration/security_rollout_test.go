//go:build integration

package integration_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/web"
)

func rolloutOffer(t *testing.T, label string, revision int64) guest.RuntimeOffer {
	t.Helper()
	raw, err := os.ReadFile("../contract/testdata/security/manifest-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct{ Snapshots map[string]security.Manifest }
	if err = json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	m := fixtures.Snapshots[label]
	digest, err := security.ManifestDigest(m)
	if err != nil {
		t.Fatalf("ManifestDigest(%s) = %v, want validated fixture", label, err)
	}
	return guest.RuntimeOffer{Generation: 1, Revision: revision, Mode: security.Enforce, Repository: "https://example.org/policy.git", Commit: strings.Repeat(strings.ToLower(label), 40), Label: label, Digest: digest, Rules: m.Falco, Agent: m.Prempti}
}

// A previous release can still poll even when the controller has an assignment.
// Without capability negotiation even a populated contact must omit the offer.
func TestSecurityRolloutLegacyPoll(t *testing.T) {
	offer := rolloutOffer(t, "A", 1)
	handler := web.GuestPollHandler(web.GuestCompatibility{Protocol: "1", CurrentRelease: "current", PreviousRelease: "previous"}, func(_ context.Context, _ *x509.Certificate, now time.Time, r guest.PollReport) (guest.Contact, *guest.PollOperation, error) {
		if r.SecurityCapable {
			t.Error("GuestPollHandler(legacy) advertised support, want no opt-in")
		}
		return guest.Contact{Security: &offer, Generation: 1, DesiredState: "running", RenewAfter: now.Add(time.Hour)}, nil, nil
	}, time.Now, "")
	r := httptest.NewRequest(http.MethodPost, "https://guest.test/internal/v1/guest/poll", strings.NewReader(`{"protocolVersion":"1","guestRelease":"previous"}`))
	r.Header.Set("Content-Type", "application/json")
	r.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, VerifiedChains: [][]*x509.Certificate{{{}}}}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || body["security"] != nil || body["operation"] == nil {
		t.Fatalf("GuestPollHandler(legacy) = HTTP %d, security present %v, decode %v, want 200 with ordinary poll only", w.Code, body["security"] != nil, err)
	}
}

// A 204 renewal and a broken transport must not strand a connected guest.
// Publish while a watch is outstanding and verify immediate generation-bound fetch.
func TestSecurityRolloutWatchReconnect(t *testing.T) {
	offer := rolloutOffer(t, "B", 2)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	var calls, fetches atomic.Int32
	waiting, wake := make(chan struct{}), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST " + guest.SecurityPath + "watch":
			var request struct {
				ProtocolVersion, GuestRelease, EngineVersion, CatalogVersion string
				Generation, ActiveRevision                                   int64
				Tools, Actions                                               []string
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil || request.Generation != 1 || request.ActiveRevision != 1 || request.ProtocolVersion != "1" || request.GuestRelease != "current" || request.EngineVersion != "0.45.2" || request.CatalogVersion != "1" || !slices.Contains(request.Tools, "Edit") || !slices.Contains(request.Tools, "Write") || !slices.Contains(request.Actions, "deny") || !slices.Contains(request.Actions, "ask") {
				t.Error("watch after reconnect lost revision, generation or supported capabilities")
				w.WriteHeader(400)
				return
			}
			switch calls.Add(1) {
			case 1:
				w.WriteHeader(204)
				return
			case 2:
				panic(http.ErrAbortHandler)
			case 3:
				close(waiting)
			}
			select {
			case <-wake:
			case <-r.Context().Done():
				return
			}
			header := offer
			header.Rules, header.Agent = nil, nil
			json.NewEncoder(w).Encode(header)
		case "GET " + guest.SecurityPath + "bundle/2":
			fetches.Add(1)
			query := r.URL.Query()
			if query.Get("generation") != "1" || query.Get("guestRelease") != "current" || query.Get("protocolVersion") != "1" {
				t.Error("bundle fetch omitted authenticated generation or release")
			}
			json.NewEncoder(w).Encode(offer)
		default:
			t.Errorf("watch used unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	defer cancel()
	done := make(chan error, 1)
	var applied atomic.Int32
	go func() {
		done <- guest.WatchSecurity(ctx, server.Client(), server.URL+"/internal/v1/guest/poll", "1", "current", 1, func() int64 { return 1 }, func(_ context.Context, b guest.RuntimeOffer) error {
			if b.Revision != 2 || b.Generation != 1 || b.Digest != offer.Digest || !slices.Equal(b.Rules, offer.Rules) || !slices.Equal(b.Agent, offer.Agent) {
				t.Error("watch delivered a different or incomplete policy")
			}
			applied.Add(1)
			cancel()
			return nil
		})
	}()
	select {
	case <-waiting:
		close(wake)
	case err := <-done:
		t.Fatalf("WatchSecurity before wake = %v after %d attempts, want reconnect", err, calls.Load())
	case <-ctx.Done():
		t.Fatalf("watch attempts = %d, want connected third watch", calls.Load())
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("WatchSecurity did not apply the live change within 2s")
	}
	if applied.Load() != 1 || fetches.Load() != 1 {
		t.Errorf("WatchSecurity fetched %d, applied %d, want one each", fetches.Load(), applied.Load())
	}
}

// The adapters observe the same activity during overlap. Staged observations
// cannot escape and an old event buffered past the switch cannot count twice.
func TestSecurityRolloutPairFence(t *testing.T) {
	a, b := rolloutOffer(t, "A", 1), rolloutOffer(t, "B", 2)
	var seen []int64
	emitters := map[int64]func(security.Event){}
	var stops []int64
	var failures []string
	failProbe := true
	coordinator := guest.SecurityCoordinator{StateDir: t.TempDir(), Emit: func(e security.Event) { seen = append(seen, e.Revision) }}
	coordinator.Report = func(_ context.Context, _ guest.RuntimeOffer, code string) error {
		if code != "" {
			failures = append(failures, code)
		}
		return nil
	}
	coordinator.Stage = func(_ context.Context, offer guest.RuntimeOffer, emit func(security.Event)) (*guest.SecurityPair, error) {
		emitters[offer.Revision] = emit
		return &guest.SecurityPair{
			Probe: func(context.Context) error {
				emit(security.Event{Revision: offer.Revision, Source: security.Falco, ObservedAt: time.Now()})
				if offer.Revision == 2 {
					requireRolloutPair(t, &coordinator, 1, security.High, security.Deny)
					if failProbe {
						return errors.New("candidate agent probe failed")
					}
				}
				return nil
			},
			Stop: func() { stops = append(stops, offer.Revision) },
		}, nil
	}
	if err := coordinator.Apply(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err := coordinator.Apply(t.Context(), b); err == nil || !slices.Equal(stops, []int64{2}) || !slices.Equal(failures, []string{"probe_failed"}) {
		t.Fatalf("Apply(partial) = %v, stops %v failures %v, want discarded B and failed probe", err, stops, failures)
	}
	requireRolloutPair(t, &coordinator, 1, security.High, security.Deny)
	emitters[1](security.Event{Revision: 1, Source: security.Falco, ObservedAt: before})
	failProbe = false
	if err := coordinator.Apply(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	requireRolloutPair(t, &coordinator, 2, security.Critical, security.Ask)
	after := time.Now()
	for _, rev := range []int64{1, 2} {
		if rev == 2 {
			emitters[rev](security.Event{Revision: rev, Source: security.Falco, ObservedAt: before})
		}
		emitters[rev](security.Event{Revision: rev, Source: security.Falco, ObservedAt: after})
	}
	if !slices.Equal(seen, []int64{1, 2}) || !slices.Equal(stops, []int64{2, 1}) {
		t.Errorf("handoff revisions %v stops %v, want [1 2] and [2 1]", seen, stops)
	}
	off := guest.RuntimeOffer{Generation: 1, Revision: 3, Mode: security.Off}
	if err := coordinator.Apply(t.Context(), off); err != nil || coordinator.Current().Mode != security.Off || !slices.Equal(stops, []int64{2, 1, 2}) {
		t.Errorf("Apply(Off) = %v stopped %v, want both workers retired", err, stops)
	}
}

func requireRolloutPair(t *testing.T, c *guest.SecurityCoordinator, revision int64, severity security.Severity, action security.Decision) {
	t.Helper()
	active := c.Current()
	if active.Revision != revision || len(active.Rules) == 0 || len(active.Agent) == 0 || active.Rules[0].Severity != severity || active.Agent[0].Action != action {
		t.Fatalf("Current() revision %d, want intact %d with %s and %s", active.Revision, revision, severity, action)
	}
}

// A lost acknowledgement arrives after durable activation. Re-probe on
// reconnect and process restart without rewriting or replacing the active file.
func TestSecurityRolloutLostAcknowledgement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "security-active.json")
	offer := rolloutOffer(t, "A", 1)
	stages, probes, reports := 0, 0, 0
	newCoordinator := func() *guest.SecurityCoordinator {
		return &guest.SecurityCoordinator{
			StateDir: dir,
			Stage: func(context.Context, guest.RuntimeOffer, func(security.Event)) (*guest.SecurityPair, error) {
				stages++
				return &guest.SecurityPair{Probe: func(context.Context) error { probes++; return nil }, Stop: func() {}}, nil
			},
			Report: func(_ context.Context, b guest.RuntimeOffer, code string) error {
				if code != "" {
					return nil
				}
				reports++
				raw, err := os.ReadFile(path)
				var committed guest.RuntimeOffer
				if err != nil || json.Unmarshal(raw, &committed) != nil || committed.Revision != b.Revision || committed.Digest != b.Digest {
					t.Error("status sent before durable revision and digest")
				}
				if reports == 1 {
					return io.ErrUnexpectedEOF
				}
				return nil
			},
		}
	}
	c := newCoordinator()
	if err := c.Apply(t.Context(), offer); err == nil {
		t.Fatal("Apply(lost reply) succeeded, want unconfirmed local commit")
	}
	committed, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Apply(t.Context(), offer); err != nil {
		t.Fatal(err)
	}
	if stages != 1 || probes != 2 || reports != 2 {
		t.Fatalf("retry stage/probe/report = %d/%d/%d, want 1/2/2", stages, probes, reports)
	}
	restarted := newCoordinator()
	if err = restarted.Restore(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	restored, err := os.Stat(path)
	if err != nil || !os.SameFile(committed, restored) || stages != 2 || probes != 3 || reports != 3 {
		t.Fatalf("Restore after lost reply = %v, stages/probes/reports %d/%d/%d, want same commit and 2/3/3", err, stages, probes, reports)
	}
	changed := rolloutOffer(t, "B", 1)
	if err = restarted.Apply(t.Context(), changed); err == nil {
		t.Fatal("Apply(same revision, different digest) unexpectedly succeeded")
	}
	requireRolloutPair(t, restarted, 1, security.High, security.Deny)
}

// Losing power after staging but before commit leaves A recoverable. If a
// worker can no longer start, report the gap instead of confirming protection.
func TestSecurityRolloutInterruptedRestore(t *testing.T) {
	a, b := rolloutOffer(t, "A", 1), rolloutOffer(t, "B", 2)
	dir := t.TempDir()
	interrupted, cancel := context.WithCancel(t.Context())
	defer cancel()
	fail := false
	var statuses []string
	coordinator := func() *guest.SecurityCoordinator {
		return &guest.SecurityCoordinator{
			StateDir: dir,
			Stage: func(_ context.Context, o guest.RuntimeOffer, _ func(security.Event)) (*guest.SecurityPair, error) {
				if fail {
					return nil, errors.New("worker unavailable")
				}
				return &guest.SecurityPair{Probe: func(context.Context) error {
					if o.Revision == 2 {
						cancel()
					}
					return nil
				}, Stop: func() {}}, nil
			},
			Report: func(_ context.Context, _ guest.RuntimeOffer, code string) error {
				statuses = append(statuses, code)
				return nil
			},
		}
	}
	c := coordinator()
	if err := c.Apply(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(interrupted, b); err == nil {
		t.Fatal("Apply(interrupted B) succeeded, want A retained")
	}
	recovered := coordinator()
	if err := recovered.Restore(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	requireRolloutPair(t, recovered, 1, security.High, security.Deny)
	fail = true
	failed := coordinator()
	statuses = nil
	if err := failed.Restore(t.Context(), 1); err == nil || failed.Current().Revision != 0 || !slices.Equal(statuses, []string{"restore_failed"}) {
		t.Errorf("Restore(unavailable worker) = %v, revision %d, statuses %v, want loss with no active tuple", err, failed.Current().Revision, statuses)
	}
}
