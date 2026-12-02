//go:build !windows

package main

import (
	"os"
	"testing"
)

// TestSSHConfigPreservesMode checks reconciliation retains private POSIX permissions.
func TestSSHConfigPreservesMode(t *testing.T) {
	paths := sshConfigFixture(t)
	if err := os.WriteFile(paths.ConfigFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(paths.ConfigFile, 0640); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSSHConfig(paths, "https://controller.test", "account", []sshAliasWorkspace{{ID: "one", Name: "project"}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0640 {
		t.Errorf("config permissions = %o, want 640", mode)
	}
}
