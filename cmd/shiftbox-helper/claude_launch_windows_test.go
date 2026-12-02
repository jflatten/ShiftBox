package main

import (
	"errors"
	"testing"
)

// TestWindowsSSHVersion distinguishes general OpenSSH setup from Claude's
// Microsoft-specific version floor, including fallback from an older client.
func TestWindowsSSHVersion(t *testing.T) {
	for _, tc := range []struct {
		versions []string
		claude   bool
		want     error
	}{
		{nil, false, errWindowsOpenSSHMissing},
		{[]string{"OpenSSH_for_Windows_8.1p1, LibreSSL"}, false, nil},
		{[]string{"OpenSSH_for_Windows_9.3p2, LibreSSL"}, true, errClaudeOpenSSHUpdate},
		{[]string{"OpenSSH_9.9p1, OpenSSL"}, true, errWindowsOpenSSHMissing},
		{[]string{"OpenSSH_for_Windows_9.3p2, LibreSSL", "OpenSSH_for_Windows_9.4p1, LibreSSL"}, true, nil},
	} {
		if got := windowsSSHRequirement(tc.versions, tc.claude); !errors.Is(got, tc.want) {
			t.Errorf("Windows SSH requirement %q (Claude %v) = %v, want %v", tc.versions, tc.claude, got, tc.want)
		}
	}
}

// TestWindowsClaudeEdition requires the direct-download package and its
// protocol registration; a similarly named Store app cannot receive the link.
func TestWindowsClaudeEdition(t *testing.T) {
	for _, tc := range []struct {
		family, signature string
		registered, want  bool
	}{
		{"Claude_pzs8sxrjxfjjc", "Developer", true, true},
		{"Claude_pzs8sxrjxfjjc", "Store", true, false},
		{"OtherClaude_123", "Developer", true, false},
		{"Claude_pzs8sxrjxfjjc", "Developer", false, false},
	} {
		pkg := windowsClaudePackage{Family: tc.family, Signature: tc.signature, Protocol: tc.registered}
		if got := pkg.compatible(); got != tc.want {
			t.Errorf("compatible package(%+v) = %v, want %v", pkg, got, tc.want)
		}
	}
}
