//go:build darwin && cgo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exercise the real AppKit menu and dialog with diagnostic text and independently changing states.
func TestMacMenuAndAboutPresentation(t *testing.T) {
	dir := t.TempDir()
	// The probe supplies the Go callbacks itself and never starts the menu runner.
	if err := os.WriteFile(filepath.Join(dir, "_cgo_export.h"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "menu-presentation")
	cmd := exec.Command("/usr/bin/clang", "-I", dir, "-Wno-deprecated-declarations", "testdata/menu_presentation.m", "-framework", "AppKit", "-o", binary)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile AppKit presentation probe: %v\n%s", err, out)
	}
	if out, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("AppKit presentation: %v\n%s", err, out)
	}
}
