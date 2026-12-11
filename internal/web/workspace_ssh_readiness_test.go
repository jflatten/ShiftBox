package web

import (
	"context"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/jflatten/ShiftBox/internal/testutil/claudessh"
)

// TestSSHRouteProof separates a refused startup connection, host-key
// authentication, developer execution and the Claude folder response.
func TestSSHRouteProof(t *testing.T) {
	const id = "workspace"
	primary := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, service, folder                    string
		ready, target, legacy, wrongKey, refused bool
		available, failed                        bool
		wantFolder                               string
	}{
		{name: "connection refused during launch", service: "ssh", refused: true},
		{name: "handshake alone", service: "ssh", failed: true},
		{name: "developer can execute", service: "ssh", ready: true, available: true},
		{name: "Claude folder", service: "claude-code", target: true, folder: "/work/demo", available: true, wantFolder: "/work/demo"},
		{name: "invalid folder", service: "claude-code", target: true, folder: "relative", failed: true},
		{name: "invalid Claude folder preserves SSH", service: "ssh", ready: true, target: true, folder: "relative", available: true},
		{name: "wrong SSH key", service: "ssh", ready: true, wrongKey: true, failed: true},
		{name: "wrong Claude key", service: "claude-code", target: true, folder: "/work/demo", wrongKey: true, failed: true},
		{name: "older fixed subsystem proves SSH", service: "ssh", target: true, folder: "/work/demo", legacy: true, available: true},
		{name: "older guest requires update", service: "ssh", legacy: true, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := claudessh.New(t, id, tc.folder)
			guest.Subsystem, guest.Readiness = tc.target, tc.ready
			if tc.wrongKey {
				guest.Pinned = claudessh.Signer(t).PublicKey()
			}
			open := guest.Open
			if tc.refused {
				open = func(context.Context, string, int64, string) (net.Conn, string, error) {
					return nil, "", syscall.ECONNREFUSED
				}
			}
			proof := ProbeSSHRoute(t.Context(), open, id, 1, primary, tc.service, tc.legacy)
			if proof.Available != tc.available || (proof.Failure != "") != tc.failed || proof.ProjectFolder != tc.wantFolder {
				t.Errorf("ProbeSSHRoute(%s) = %+v, want available=%t failure=%t folder=%q", tc.service, proof, tc.available, tc.failed, tc.wantFolder)
			}
			if tc.name == "invalid folder" && !strings.Contains(strings.ToLower(proof.Failure), "folder") {
				t.Errorf("invalid Claude target reason = %q, want a project folder diagnostic", proof.Failure)
			}
			if tc.legacy && tc.failed && !strings.Contains(strings.ToLower(proof.Failure), "update") {
				t.Errorf("guest guidance = %q, want guest update", proof.Failure)
			}
		})
	}
}

// TestDotfilesSSHReadinessRejectsStaleGeneration ensures an old personal
// setup attempt cannot prove the SSH route for a different workspace generation.
func TestDotfilesSSHReadinessRejectsStaleGeneration(t *testing.T) {
	guest := claudessh.New(t, "workspace", "/work/demo")
	guest.Readiness = true
	proof := ProbeSSHRoute(t.Context(), guest.Open, "workspace", 2, strings.Repeat("a", 64), "ssh", false)
	if proof.Available {
		t.Fatal("SSH proof accepted the previous generation's registration")
	}
}
