//go:build darwin && cgo

package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Every helper uses the file-based login Keychain. Verify the OS-level UI
// policy and query context without reading or modifying any user's items.
func TestMacKeychainQueryCannotPrompt(t *testing.T) {
	probe := filepath.Join(t.TempDir(), "keychain-policy")
	build := exec.Command("/usr/bin/clang", "testdata/keychain_policy.m", "-Wno-deprecated-declarations",
		"-framework", "AppKit", "-framework", "Security", "-framework", "LocalAuthentication", "-framework", "AuthenticationServices", "-framework", "ServiceManagement", "-o", probe)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Keychain policy probe: %v, %s", err, output)
	}
	if output, err := exec.Command(probe).CombinedOutput(); err != nil {
		t.Fatalf("Keychain policy probe: %v, %s", err, output)
	}
}
