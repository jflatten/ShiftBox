//go:build darwin && cgo

package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// Opening a menu again while the macOS session awaits approval cannot create
// a second pairing attempt, even if a background refresh has run meanwhile.
func TestMacPairActionRemainsPendingDuringRefresh(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var opens atomic.Int32
	h := macHelper{client: managedPairingClient(t, 3, nil), selected: helperSelection{Origin: "https://controller.test", KeychainSlot: "https://controller.test"}, store: &memoryHelperStore{}, now: time.Now, paths: sshConfigFixture(t), dataDir: t.TempDir(),
		authenticate: func(ctx context.Context, target string) (string, error) {
			if opens.Add(1) == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return "", context.Canceled
		},
	}
	finished := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() { defer close(finished); h.action(ctx, "pair", "") }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first pairing never opened the macOS session")
	}
	h.refresh(ctx)
	state := h.menu.snapshot()
	h.action(ctx, "pair", "")
	close(release)
	<-finished
	if state.Pairing != "Awaiting pairing approval" || opens.Load() != 1 {
		t.Errorf("refresh while pairing = %q, session opens = %d, want pending and one open", state.Pairing, opens.Load())
	}
}
