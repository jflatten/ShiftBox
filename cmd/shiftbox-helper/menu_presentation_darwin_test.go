//go:build darwin && cgo

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Exercise the real AppKit menu and dialog with diagnostic text and independently changing states.
func TestMacMenuAndAboutPresentation(t *testing.T) {
	dir := t.TempDir()
	// The probe supplies the Go callbacks and runs independently of the user's helper.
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
	// The update worker waits for the incumbent to exit, including when the user
	// has reopened About to watch the update. No further click should be needed.
	for _, state := range []string{"idle", "about"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, binary, state).CombinedOutput(); err != nil {
				t.Fatalf("tray shutdown with %s menu = %v (%v), want clean exit\n%s", state, err, ctx.Err(), out)
			}
		})
	}
}
