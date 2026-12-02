package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A fresh Windows installation must use its packaged controller before prompting.
func TestWindowsInstallerSuppliesController(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shiftbox-helper.json"), []byte(`{"origin":"https://controller.example.test:8443/"}`), 0600); err != nil {
		t.Fatal(err)
	}
	origin, err := helperOrigin(t.Context(), "", filepath.Join(dir, "shiftbox-helper.exe"), t.TempDir(), func(context.Context) (string, error) {
		t.Fatal("controller-specific installer asked for an address")
		return "", nil
	})
	if err != nil || origin != "https://controller.example.test:8443" {
		t.Fatalf("origin = %q, error = %v", origin, err)
	}
}
