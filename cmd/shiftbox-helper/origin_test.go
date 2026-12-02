package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestPortableHelperRemembersController verifies that a portable app prompts
// for an HTTPS origin once and reuses it when the login item starts again.
func TestPortableHelperRemembersController(t *testing.T) {
	executable := portableOriginFixture(t)
	data := t.TempDir()
	calls := 0
	prompt := func(context.Context) (string, error) {
		calls++
		return "https://shiftbox.example.test:8443/", nil
	}
	for range 2 {
		origin, err := helperOrigin(t.Context(), "", executable, data, prompt)
		if err != nil || origin != "https://shiftbox.example.test:8443" {
			t.Fatalf("portable helper origin = %q (%v), want canonical HTTPS origin", origin, err)
		}
	}
	if calls != 1 {
		t.Fatalf("portable origin prompted %d times, want 1", calls)
	}
}

// TestPortableHelperDeclinedOriginLeavesNoState checks that a canceled or
// insecure first-run selection leaves the next launch free to prompt again.
func TestPortableHelperDeclinedOriginLeavesNoState(t *testing.T) {
	executable := portableOriginFixture(t)
	for _, tc := range []struct {
		name, value string
		err         error
	}{
		{name: "insecure address", value: "http://controller.test"},
		{name: "cancel", err: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			called := false
			_, err := helperOrigin(t.Context(), "", executable, data, func(context.Context) (string, error) {
				called = true
				return tc.value, tc.err
			})
			if !called || err == nil || (tc.err != nil && !errors.Is(err, tc.err)) {
				t.Errorf("helperOrigin(%s) prompted=%v, err=%v, want prompt and rejection", tc.name, called, err)
			}
			if _, err := os.Stat(filepath.Join(data, "controller-origin")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("controller-origin after %s: %v, want absent", tc.name, err)
			}
		})
	}
}

func portableOriginFixture(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Earlier portable Windows installers shipped only the executable.
		return filepath.Join(t.TempDir(), "shiftbox-helper.exe")
	}
	return helperOriginFixture(t, `{"portable":true}`)
}

func helperOriginFixture(t *testing.T, configuration string) string {
	t.Helper()
	contents := t.TempDir()
	resources := filepath.Join(contents, "Resources")
	for _, dir := range []string{resources, filepath.Join(contents, "MacOS")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(resources, "shiftbox-helper.json"), []byte(configuration), 0600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(contents, "MacOS", "shiftbox-helper")
}
