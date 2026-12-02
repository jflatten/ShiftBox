package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A locked vault must leave the saved origin available for an offline retry.
func TestWindowsUninstallRetriesCredentialFailure(t *testing.T) {
	paths := sshConfigFixture(t)
	dataDir := filepath.Dir(paths.AliasStateFile)
	const personal = "Host personal\r\n    HostName server.internal\r\n"
	if err := os.WriteFile(paths.ConfigFile, []byte(personal), 0600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSSHConfig(paths, "https://controller.test", "account", []sshAliasWorkspace{{ID: "one", Name: "Project"}}); err != nil {
		t.Fatal(err)
	}
	alias, pin, err := sshHostPin("https://controller.test", "one", paths.PinDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := pinSSHHost(pin, alias, testSSHHostKey(t)); err != nil {
		t.Fatal(err)
	}
	originFile := filepath.Join(dataDir, "controller-origin")
	if err := os.WriteFile(originFile, []byte("https://controller.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	vaultErr := errors.New("credential store is busy")
	if err := cleanupWindowsHelper(paths, func() error { return vaultErr }); !errors.Is(err, vaultErr) {
		t.Fatalf("cleanupWindowsHelper(locked vault) = %v, want %v", err, vaultErr)
	}
	if _, err := os.Stat(originFile); err != nil {
		t.Fatalf("saved origin after credential failure = %v, want available for retry", err)
	}
	for range 2 {
		if err := cleanupWindowsHelper(paths, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if got := readSSHConfigFixture(t, paths.ConfigFile); got != personal {
		t.Fatalf("personal config after retry = %q, want %q", got, personal)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("helper data directory after retry = %v, want absent", err)
	}
}

// A concurrent personal editor wins. A later uninstall preserves its bytes.
func TestWindowsUninstallConcurrentEdit(t *testing.T) {
	paths := sshConfigFixture(t)
	if err := reconcileSSHConfig(paths, "https://controller.test", "account", []sshAliasWorkspace{{ID: "one", Name: "Project"}}); err != nil {
		t.Fatal(err)
	}
	editor, err := os.OpenFile(paths.ConfigFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()
	const personal = "Host editor-added\r\n"
	if _, err := editor.WriteString(personal); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWindowsHelper(paths, func() error { return nil }); err == nil {
		t.Fatal("cleanupWindowsHelper(open editor) = nil, want retry")
	}
	editor.Close()
	if err := cleanupWindowsHelper(paths, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := readSSHConfigFixture(t, paths.ConfigFile); got != personal {
		t.Fatalf("config after retry = %q, want %q", got, personal)
	}
}

// Only a config first created by ShiftBox may disappear when its managed block is all that remains.
func TestWindowsUninstallEmptyConfig(t *testing.T) {
	for _, existing := range []bool{false, true} {
		paths := sshConfigFixture(t)
		if existing {
			if err := os.WriteFile(paths.ConfigFile, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := reconcileSSHConfig(paths, "https://controller.test", "account", []sshAliasWorkspace{{ID: "one", Name: "Project"}}); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWindowsHelper(paths, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(paths.ConfigFile)
		if existing && (err != nil || len(got) != 0) || !existing && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("config after uninstall (pre-existing %t) = %q, %v", existing, got, err)
		}
	}
}

// Maintenance stops this installation's runner and refuses cleanup with an active SSH proxy.
func TestWindowsMaintenanceWaitsForOwnedProcesses(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "shiftbox-helper.exe")
	ctx, releaseRunner, err := watchHelperStop(t.Context(), exe)
	if err != nil {
		t.Fatal(err)
	}
	go func() { <-ctx.Done(); releaseRunner() }()
	releaseProxy, err := claimWindowsProxy(exe)
	if err != nil {
		t.Fatal(err)
	}
	err = withStoppedWindowsHelper(t.Context(), exe, func() error { t.Error("cleanup ran with a live proxy"); return nil })
	releaseProxy()
	if err == nil {
		t.Fatal("maintenance with a live proxy succeeded, want retry")
	}
	err = withStoppedWindowsHelper(t.Context(), exe, func() error {
		if release, err := claimWindowsProxy(exe); err == nil {
			release()
			t.Error("new proxy accepted while maintenance held the stop event")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(exe), "uninstalling"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, release, err := watchHelperStop(t.Context(), exe); err == nil {
		release()
		t.Error("watchHelperStop during installer file removal succeeded, want startup denied")
	}
}
