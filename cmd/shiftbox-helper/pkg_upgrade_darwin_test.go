//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Installing over a running helper must refresh once and wait for the successor
// PID under the new registration, even though the executable path stayed the same.
func TestMacPackageReplacesRunningAgent(t *testing.T) {
	start := func() int {
		t.Helper()
		cmd := exec.Command("/bin/sleep", "15")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd.Process.Pid
	}
	oldPID, newPID := start(), start()
	jobs := []struct{ pid, build int }{{oldPID, 8}, {oldPID, 9}, {newPID, 8}, {newPID, 9}}
	reads, repairs := 0, 0
	err := replaceRunningMacAgent(t.Context(), t.TempDir(), "/bin/sleep", 9, func(context.Context) ([]byte, error) {
		if reads >= len(jobs) {
			return nil, errors.New("unexpected extra launchd observation")
		}
		j := jobs[reads]
		reads++
		return fmt.Appendf(nil, "\tpid = %d\n\tparent bundle version = %d\n", j.pid, j.build), nil
	}, func() error { repairs++; return nil })
	if err != nil || repairs != 1 || reads != len(jobs) {
		t.Errorf("replaceRunningMacAgent(8 to 9) = %v, %d repairs, %d reads; want nil, 1 repair, 4 reads", err, repairs, reads)
	}
}

// Fresh installs and manual-only or differently located helpers leave registration alone.
// A disabled login item remains disabled and a real refresh failure reaches Installer.
func TestMacPackagePreservesStartupChoice(t *testing.T) {
	missing := exec.Command("/bin/sh", "-c", "exit 113").Run()
	failed := errors.New("registration refresh failed")
	exe, err := currentHelperExecutable()
	if err != nil {
		t.Fatal(err)
	}
	running := fmt.Sprintf("\tpid = %d\n\tparent bundle version = 8\n", os.Getpid())
	for _, tc := range []struct {
		name, job, path       string
		lookup, refresh, want error
		repairs               int
	}{
		{name: "first install", path: exe, lookup: missing},
		{name: "idle", path: exe, job: "\tstate = not running\n"},
		{name: "another installation", path: "/Applications/ShiftBox Local Helper.app/Contents/MacOS/shiftbox-helper", job: running},
		{name: "disabled or approval required", path: exe, job: running, refresh: errMacLoginApproval, repairs: 1},
		{name: "registration failure", path: exe, job: running, refresh: failed, want: failed, repairs: 1},
		{name: "cannot observe login job", path: exe, lookup: failed, want: failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var repairs int
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err := replaceRunningMacAgent(ctx, t.TempDir(), tc.path, 9, func(context.Context) ([]byte, error) {
				return []byte(tc.job), tc.lookup
			}, func() error { repairs++; return tc.refresh })
			if !errors.Is(err, tc.want) || repairs != tc.repairs {
				t.Errorf("replaceRunningMacAgent(%s) = %v, %d repairs; want %v, %d repairs", tc.name, err, repairs, tc.want, tc.repairs)
			}
		})
	}
}

// An interrupted unregister leaves no launchd job. A retry must recover that
// specific intent, respect a later disable, and be harmless once completed.
func TestMacPackageRestartAfterRegistrationFailure(t *testing.T) {
	exe, err := currentHelperExecutable()
	if err != nil {
		t.Fatal(err)
	}
	for _, disabled := range []bool{false, true} {
		dir := t.TempDir()
		initial := fmt.Appendf(nil, "\tpid = %d\n\tparent bundle version = 8\n", os.Getpid())
		failed := errors.New("registration failed after unregister")
		err = replaceRunningMacAgent(t.Context(), dir, exe, 9, func(context.Context) ([]byte, error) { return initial, nil }, func() error { return failed })
		if !errors.Is(err, failed) {
			t.Fatalf("interrupted upgrade = %v, want %v", err, failed)
		}
		missing := exec.Command("/bin/sh", "-c", "exit 113").Run()
		// A separate child instance of this test binary stands in for the replacement menu process.
		cmd := exec.Command(exe, "-test.run=^TestMacPackageChild$")
		cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_PKG_CHILD=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		done := false
		printJob := func(context.Context) ([]byte, error) {
			if !done {
				return nil, missing
			}
			// Older launchctl versions omit the parent bundle version.
			return fmt.Appendf(nil, "\tpid = %d\n", cmd.Process.Pid), nil
		}
		calls := 0
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		err = replaceRunningMacAgent(ctx, dir, exe, 9, printJob, func() error {
			calls++
			if disabled {
				return errMacLoginApproval
			}
			done = true
			return nil
		})
		cancel()
		if err != nil || calls != 1 {
			t.Fatalf("retry after unregister (disabled %t) = %v, %d refreshes; want nil and 1", disabled, err, calls)
		}
		err = replaceRunningMacAgent(t.Context(), dir, exe, 9, printJob, func() error { t.Fatal("completed or disabled restart was attempted again"); return nil })
		if err != nil {
			t.Fatalf("repeat completed recovery = %v, want nil", err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("completed recovery files = %v, %v; want empty", entries, err)
		}
	}
}

// A disposable child gives the integration fixture a distinct PID of the same binary.
func TestMacPackageChild(t *testing.T) {
	if os.Getenv("SHIFTBOX_TEST_PKG_CHILD") == "1" {
		time.Sleep(15 * time.Second)
	}
}

// Replacing the executable file at the same path must invalidate the loaded image
// check even on hosts whose launchctl output omits the parent bundle version.
func TestMacPackageMappedExecutable(t *testing.T) {
	exe, err := currentHelperExecutable()
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "same-name")
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(other, b, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(other, "-test.run=^TestMacPackageChild$")
	cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_PKG_CHILD=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if !macPIDMapsExecutable(cmd.Process.Pid, other) {
		t.Fatalf("mapped child executable %q before replacement = false, want true", other)
	}
	if err = os.WriteFile(other+".new", b, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(other+".new", other); err != nil {
		t.Fatal(err)
	}
	if macPIDMapsExecutable(cmd.Process.Pid, other) {
		t.Fatalf("mapped child executable %q after replacement = true, want false", other)
	}
}

// LaunchServices may finish indexing the new ad-hoc signature just after launchd
// rejects the first spawn. Retry the full registration once and verify the result.
func TestMacPackageRetriesStaleLaunchConstraint(t *testing.T) {
	exe, err := currentHelperExecutable()
	if err != nil {
		t.Fatal(err)
	}
	rejected := []byte("\tjob state = spawn failed\n\tlast exit reason = OS_REASON_CODESIGNING\n")
	old := fmt.Appendf(nil, "\tpid = %d\n\tparent bundle version = 8\n", os.Getpid())
	for _, recoverable := range []bool{false, true} {
		reads, refreshes := 0, 0
		cmd := exec.Command(exe, "-test.run=^TestMacPackageChild$")
		cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_PKG_CHILD=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := replaceRunningMacAgent(ctx, t.TempDir(), exe, 9, func(context.Context) ([]byte, error) {
			reads++
			if reads == 1 {
				return old, nil
			}
			if refreshes == 2 && recoverable {
				return fmt.Appendf(nil, "\tpid = %d\n\tparent bundle version = 9\n", cmd.Process.Pid), nil
			}
			return rejected, nil
		}, func() error { refreshes++; return nil })
		cancel()
		want := errMacAgentSpawnFailed
		if recoverable {
			want = nil
		}
		if !errors.Is(err, want) || refreshes != 2 {
			t.Errorf("retry stale registration (recoverable %t) = %v, %d refreshes; want %v, 2", recoverable, err, refreshes, want)
		}
	}
}
