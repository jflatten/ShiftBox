package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperSelectionLegacyOrigins keeps first adoption compatible with each
// Mac package and leaves an unconfigured login free to show its quiet menu.
func TestHelperSelectionLegacyOrigins(t *testing.T) {
	for _, tc := range []struct {
		name, bundle, legacy, want string
	}{
		{"fresh portable", `{"portable":true}`, "", ""},
		{"previous portable", `{"portable":true}`, "https://portable.test/\n", "https://portable.test"},
		{"controller-specific", `{"origin":"https://bundle.test/"}`, "", "https://bundle.test"},
		{"bundled origin was previously effective", `{"origin":"https://bundle.test"}`, "https://old.test", "https://bundle.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.legacy != "" {
				if err := os.WriteFile(filepath.Join(dir, "controller-origin"), []byte(tc.legacy), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := loadHelperSelection("", helperOriginFixture(t, tc.bundle), dir)
			if err != nil || got.Origin != tc.want || got.KeychainSlot != tc.want {
				t.Errorf("loadHelperSelection(%q) = %+v, %v; want origin and legacy Keychain slot %q", tc.name, got, err, tc.want)
			}
		})
	}
}

// TestHelperSelectionUserOverride survives relaunch and keeps an intentional
// one-off run or another Mac user's selection from changing the active pairing.
func TestHelperSelectionUserOverride(t *testing.T) {
	executable := helperOriginFixture(t, `{"origin":"https://bundle.test"}`)
	dir := t.TempDir()
	want := helperSelection{Generation: 2, Origin: "https://paired.test", AccountID: "developer", KeychainSlot: "approved-slot"}
	if err := saveHelperSelection(dir, want); err != nil {
		t.Fatalf("saveHelperSelection(%+v) = %v, want success", want, err)
	}
	explicit, err := loadHelperSelection("https://override.test/", executable, dir)
	if err != nil || explicit.Origin != "https://override.test" || explicit.KeychainSlot == want.KeychainSlot {
		t.Errorf("loadHelperSelection(override) = %+v, %v; want override origin with a separate credential slot", explicit, err)
	}
	other, err := loadHelperSelection("", executable, t.TempDir())
	if err != nil || other.Origin != "https://bundle.test" || other.KeychainSlot == want.KeychainSlot {
		t.Errorf("loadHelperSelection(other user) = %+v, %v; want bundled origin with separate slot", other, err)
	}
	got, err := loadHelperSelection("", executable, dir)
	if err != nil || got != want {
		t.Errorf("loadHelperSelection(relaunch) = %+v, %v; want %+v", got, err, want)
	}
}

// TestHelperSelectionRejectsInsecureReplacement preserves the current
// approved selection when an invalid replacement reaches the persistence boundary.
func TestHelperSelectionRejectsInsecureReplacement(t *testing.T) {
	dir := t.TempDir()
	executable := portableOriginFixture(t)
	want := helperSelection{Generation: 1, Origin: "https://paired.test", AccountID: "developer", KeychainSlot: "current-slot"}
	if err := saveHelperSelection(dir, want); err != nil {
		t.Fatalf("saveHelperSelection(%+v) = %v, want success", want, err)
	}
	bad := want
	bad.Origin = "http://untrusted.test"
	if err := saveHelperSelection(dir, bad); err == nil {
		t.Fatalf("saveHelperSelection(%q) = nil, want invalid HTTPS origin error", bad.Origin)
	}
	got, err := loadHelperSelection("", executable, dir)
	if err != nil || got != want {
		t.Errorf("loadHelperSelection(after rejection) = %+v, %v; want %+v", got, err, want)
	}
}

// An existing controller-bound app can accept updates as soon as its legacy
// Keychain credential is available, without re-pairing or moving the item.
func TestAdoptLegacyMacPairing(t *testing.T) {
	dir := t.TempDir()
	const origin = "https://legacy.test"
	old := helperSelection{Origin: origin, KeychainSlot: origin}
	s := helperSession{AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}
	got, err := adoptLegacyMacPairing(t.Context(), dir, old, s, time.Now())
	if err != nil || got.Generation != 1 || got.KeychainSlot != origin || got.AccountID != "owner" {
		t.Fatalf("adopt existing pairing = %+v, %v", got, err)
	}
	saved, err := committedMacSelection(dir)
	if err != nil || saved != got {
		t.Fatalf("reopened pairing = %+v, %v", saved, err)
	}
}
