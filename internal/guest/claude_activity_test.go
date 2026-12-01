package guest

import (
	"strings"
	"testing"
	"time"
)

// TestClaudeActivitySnapshots exercises concurrent remote sessions, autonomous
// waits, approval and expired-login blocks, and unsupported status combinations.
func TestClaudeActivitySnapshots(t *testing.T) {
	for _, tc := range []struct {
		name, data    string
		active, known bool
	}{
		{"idle helper", "[]", false, true},
		{"interactive work", `[{"kind":"interactive","status":"busy"}]`, true, true},
		{"approval", `[{"kind":"interactive","status":"waiting","waitingFor":"permission prompt"}]`, false, true},
		{"idle", `[{"kind":"interactive","status":"idle"}]`, false, true},
		{"autonomous wait", `[{"kind":"background","state":"working","status":"idle"}]`, true, true},
		{"expired seat", `[{"kind":"background","state":"blocked"}]`, false, true},
		{"terminal", `[{"kind":"background","state":"done"},{"kind":"background","state":"failed"},{"kind":"background","state":"stopped"}]`, false, true},
		{"active sibling", `[{"kind":"background","state":"blocked"},{"kind":"interactive","status":"busy"}]`, true, true},
		{"contradictory", `[{"kind":"background","state":"working","status":"waiting","waitingFor":"permission prompt"}]`, false, false},
		{"unknown", `[{"kind":"interactive","status":"new-state"}]`, false, false},
		{"truncated", `[{"kind":"background"`, false, false},
		{"missing", "null", false, false},
		{"oversized", strings.Repeat(" ", 1024*1024) + "[]", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active, err := claudeSessionsActive(strings.NewReader(tc.data), nil)
			if active != tc.active || (err == nil) != tc.known {
				t.Errorf("active=%t, error=%v", active, err)
			}
		})
	}
}

// TestClaudeActivityMissingSession prevents a live remote process omitted
// from a status snapshot from being interpreted as the last task finishing.
func TestClaudeActivityMissingSession(t *testing.T) {
	if _, err := claudeSessionsActive(strings.NewReader("[]"), []int{321}); err == nil {
		t.Fatal("missing live session was reported as quiescent")
	}
}

// TestClaudeActivityInterSampleTurn reproduces the matching runtime's idle
// snapshots on either side of a short turn. A quiet sample cannot renew or
// fabricate an original completion time from work the sampler did not see.
func TestClaudeActivityInterSampleTurn(t *testing.T) {
	observer := newClaudePollObserver()
	observer.configure("controller", 1)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	observe := func(at time.Time, active bool) {
		observer.observe(observer.epoch, claudeActivitySample{Primary: "fixture", Active: active, SampledAt: at})
	}
	observe(now, false)
	observe(now.Add(30*time.Second), false)
	if at := observer.activityAt("controller", 1, now.Add(30*time.Second)); at != nil {
		t.Fatalf("quiet samples created activity at %v", at)
	}
	observe(now.Add(time.Minute), true)
	stopped := now.Add(90 * time.Second)
	observe(stopped, false)
	observe(stopped, false)
	observe(stopped.Add(30*time.Second), false)
	if at := observer.activityAt("controller", 1, stopped.Add(30*time.Second)); at == nil || !at.Equal(stopped) {
		t.Fatalf("replayed or subsequent quiet sample changed the last transition: %v", at)
	}
}
