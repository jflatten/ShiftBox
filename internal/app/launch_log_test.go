package app

import (
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/imagecache"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

// A failed registry response and repeated successful health probes must
// expose useful transfer and readiness details without private references.
func TestLaunchDiagnostics(t *testing.T) {
	var logs workspacelog.Store
	now := time.Now()
	logCacheTransfer(&logs, "work", imagecache.Observation{StartedAt: now, FinishedAt: now.Add(time.Second), Status: 502, Reference: "private", PullStats: imagecache.PullStats{CachedBytes: 512}})
	for range 2 {
		logServiceProof(&logs, workspace.ServiceBinding{WorkspaceID: "work", OperationID: "op"}, workspace.ServiceSSH, workspace.ServiceProof{Available: true})
	}
	batches := logs.After("work", 0)
	if len(batches) != 2 || !strings.Contains(batches[0].Text, "502") || !strings.Contains(batches[0].Text, "512") || strings.Contains(batches[0].Text, "private") || !strings.Contains(batches[1].Text, "SSH") {
		t.Errorf("launch diagnostics = %+v, want one classified transfer and one SSH readiness message", batches)
	}
}
