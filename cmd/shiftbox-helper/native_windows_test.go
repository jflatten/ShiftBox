package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestWindowsCredentialFormat checks the actual Win32 record without writing
// to the developer's vault. Only this machine and canonical origin may reuse it.
func TestWindowsCredentialFormat(t *testing.T) {
	session := helperSession{Credential: strings.Repeat("A", 43), AccountID: "member", ExpiresAt: time.Now().UTC().Add(time.Hour)}
	entry, err := newWindowsCredential("https://CONTROLLER.test:443/", session)
	if err != nil {
		t.Fatal(err)
	}
	if target := windows.UTF16PtrToString(entry.TargetName); target != "ShiftBox Local Helper/https://controller.test" || entry.Persist != 2 || entry.Type != 1 {
		t.Errorf("credential target=%q persist=%d type=%d, want canonical, local and generic", target, entry.Persist, entry.Type)
	}
	var stored helperSession
	if err := json.Unmarshal(unsafe.Slice(entry.Blob, entry.BlobSize), &stored); err != nil || stored != session {
		t.Errorf("credential blob did not round-trip the account, expiry and opaque token")
	}
}

// TestWindowsRunnerStopIsScoped exercises the native maintenance signal and
// startup lock using unique temporary installation paths.
func TestWindowsRunnerStopIsScoped(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "shiftbox-helper.exe")
	ctx, closeRunner, err := watchHelperStop(t.Context(), exe)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRunner()
	other, closeOther, err := watchHelperStop(t.Context(), filepath.Join(t.TempDir(), "shiftbox-helper.exe"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeOther()
	name, err := runnerStopEventName(exe)
	if err != nil {
		t.Fatal(err)
	}
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(event)
	if err := windows.SetEvent(event); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not stop")
	}
	if other.Err() != nil {
		t.Fatal("maintenance canceled a different installation")
	}
	if _, release, err := watchHelperStop(t.Context(), exe); !errors.Is(err, context.Canceled) {
		if release != nil {
			release()
		}
		t.Errorf("runner started during maintenance: %v", err)
	}
	lockPath := filepath.Join(t.TempDir(), "runner.lock")
	first, err := os.Create(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := lockRunner(first); err != nil {
		t.Fatal(err)
	}
	if err := lockRunner(second); !lockBusy(err) {
		t.Errorf("second runner lock got %v, want busy", err)
	}
}

// TestWindowsStartupPath quotes the stable executable when LocalAppData contains spaces.
func TestWindowsStartupPath(t *testing.T) {
	t.Setenv("LocalAppData", t.TempDir())
	cmd, err := helperStartupCommand()
	want := `"` + filepath.Join(os.Getenv("LocalAppData"), "Programs", "ShiftBox Local Helper", "shiftbox-helper.exe") + `" run`
	if err != nil || cmd != want {
		t.Errorf("helperStartupCommand() = %q, %v, want %q", cmd, err, want)
	}
}
