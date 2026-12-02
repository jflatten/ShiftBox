package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Explorer can restart independently of the helper. Its replacement must get a
// new icon, and stopping the runner must remove it even after that recovery.
func TestWindowsTrayExplorerLifecycle(t *testing.T) {
	if os.Getenv("SHIFTBOX_TEST_WINDOWS_TRAY") != "1" {
		t.Skip("set SHIFTBOX_TEST_WINDOWS_TRAY=1 to exercise the interactive Explorer desktop")
	}
	shell, _, _ := trayUser32.NewProc("GetShellWindow").Call()
	if shell == 0 {
		t.Fatal("GetShellWindow() returned no interactive Windows shell")
	}
	tray, err := newWindowsTray(filepath.Join("..", "..", "branding", "icons", "favicon.ico"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tray.stop)
	type identifier struct {
		Size   uint32
		Window uintptr
		ID     uint32
		GUID   windows.GUID
	}
	id := identifier{Window: tray.window, ID: trayIconID}
	id.Size = uint32(unsafe.Sizeof(id))
	getRect := windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconGetRect")
	waitIcon := func(want bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			var rect [4]int32
			result, _, _ := getRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&rect)))
			if (int32(result) >= 0) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Shell_NotifyIconGetRect() = %#x, want present=%t", result, want)
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	waitIcon(true)
	data := trayIconData{Window: tray.window, ID: trayIconID}
	data.Size = uint32(unsafe.Sizeof(data))
	shellNotifyIcon.Call(trayDelete, uintptr(unsafe.Pointer(&data)))
	waitIcon(false)
	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	taskbarCreated, _, _ := trayUser32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(name)))
	trayUser32.NewProc("SendMessageW").Call(tray.window, taskbarCreated, 0, 0)
	waitIcon(true)
	tray.stop()
	waitIcon(false)
}
