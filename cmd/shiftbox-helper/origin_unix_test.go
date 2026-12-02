//go:build !windows

package main

import (
	"context"
	"testing"
)

// TestPackagedControllerOriginTakesPrecedence keeps a private installation's
// bundled URL independent of an earlier portable choice on the same Mac.
func TestPackagedControllerOriginTakesPrecedence(t *testing.T) {
	executable := helperOriginFixture(t, `{"origin":"https://shiftbox.rc3.test:8443"}`)
	origin, err := helperOrigin(t.Context(), "", executable, t.TempDir(), func(context.Context) (string, error) {
		t.Fatal("an installation-specific package asked for an origin")
		return "", nil
	})
	if err != nil || origin != "https://shiftbox.rc3.test:8443" {
		t.Fatalf("packaged helper origin = %q (%v), want rc3 HTTPS origin", origin, err)
	}
}
