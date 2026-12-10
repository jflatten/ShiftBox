package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestMacAccessProcess runs the same lease acquisition used by a new SSH
// proxy in a separate process, so each test exercises actual kernel locks.
func TestMacAccessProcess(t *testing.T) {
	dir := os.Getenv("SHIFTBOX_TEST_LEASE_DIR")
	if dir == "" {
		t.Skip("subprocess entry point")
	}
	ctx, selection, release, err := claimMacAccess(t.Context(), dir, "", "https://work.test", "owner", nil)
	if err != nil || selection.KeychainSlot != "workspace-slot" {
		t.Fatalf("claimMacAccess(proxy) = %+v, %v; want committed slot", selection, err)
	}
	defer release()
	fmt.Println("lease acquired")
	<-ctx.Done()
}

func macAccessTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	selected := helperSelection{Origin: "https://work.test", AccountID: "owner", Generation: 2, KeychainSlot: "workspace-slot"}
	if err := saveHelperSelection(dir, selected); err != nil {
		t.Fatal(err)
	}
	return dir
}

func startMacAccessProcess(t *testing.T, dir string) *exec.Cmd {
	t.Helper()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMacAccessProcess$")
	child.Env = append(os.Environ(), "SHIFTBOX_TEST_LEASE_DIR="+dir)
	child.Stderr = os.Stderr
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	})
	scanner := bufio.NewScanner(out)
	if !scanner.Scan() || scanner.Text() != "lease acquired" {
		t.Fatalf("proxy registration = %q (%v), want lease acquired", scanner.Text(), scanner.Err())
	}
	return child
}

// TestMacProxyExitReleasesLease verifies a live or abruptly crashed SSH
// process is tracked independently of an exiting/restarting menu runner.
func TestMacProxyExitReleasesLease(t *testing.T) {
	dir := macAccessTestDir(t)
	child := startMacAccessProcess(t, dir)
	gate, err := lockMacAdmission(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.close()
	if active, err := gate.active(); !active || err != nil {
		t.Fatalf("active(live proxy) = %v, %v; want true", active, err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if active, err := gate.active(); active || err != nil {
		t.Fatalf("active(exited proxy) = %v, %v; want false", active, err)
	}
}

// TestMacConfirmedDisconnectIsScoped verifies an approved controller change
// ends the old user's relay without touching another profile's handoff.
func TestMacConfirmedDisconnectIsScoped(t *testing.T) {
	dir := macAccessTestDir(t)
	child := startMacAccessProcess(t, dir)
	otherCtx, _, releaseOther, err := claimMacAccess(t.Context(), macAccessTestDir(t), "", "https://work.test", "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseOther()
	gate, err := lockMacAdmission(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := gate.disconnect(ctx); err != nil {
		t.Fatalf("disconnect(confirmed) = %v, want proxy released", err)
	}
	if err := child.Wait(); err != nil {
		t.Fatalf("proxy exit after confirmed disconnect = %v, want clean close", err)
	}
	if otherCtx.Err() != nil {
		t.Errorf("other profile's context = %v, want live handoff", otherCtx.Err())
	}
}

// TestMacAdmissionChecksScopeBeforeCredentialRead fences stale SSH aliases,
// stale Claude preparations and late-arriving proxies before they load a slot.
func TestMacAdmissionChecksScopeBeforeCredentialRead(t *testing.T) {
	dir := macAccessTestDir(t)
	gate, err := lockMacAdmission(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, _, release, err := claimMacAccess(ctx, dir, "", "https://work.test", "owner", nil)
	gate.close()
	if release != nil {
		release()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("claimMacAccess(transition in progress) = %v, want deadline", err)
	}
	stale := uint64(1)
	for _, tc := range []struct {
		origin, account string
		generation      *uint64
	}{
		{"https://other.test", "owner", nil},
		{"https://work.test", "other", nil},
		{"https://work.test", "owner", &stale},
	} {
		_, selected, release, err := claimMacAccess(t.Context(), dir, "", tc.origin, tc.account, tc.generation)
		if release != nil {
			release()
		}
		if !errors.Is(err, errSSHSignInRequired) || selected.KeychainSlot != "" {
			t.Errorf("claimMacAccess(%s, %s) = %+v, %v; want stale scope rejection and no slot", tc.origin, tc.account, selected, err)
		}
	}
}
