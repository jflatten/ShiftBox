package main

import (
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	trayIconID  = 1
	trayAdd     = 0      // NIM_ADD
	trayModify  = 1      // NIM_MODIFY
	trayDelete  = 2      // NIM_DELETE
	trayRefresh = 0x8001 // Private window messages (WM_APP).
	trayStop    = 0x8002
	wmTimer     = 0x0113
)

var (
	trayUser32      = windows.NewLazySystemDLL("user32.dll")
	trayControls    = windows.NewLazySystemDLL("comctl32.dll")
	shellNotifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	postTrayMessage = trayUser32.NewProc("PostMessageW")
	defSubclassProc = trayControls.NewProc("DefSubclassProc")
	trayCallback    = windows.NewCallback(trayWindowProc)
)

// trayIconData and trayMessage match NOTIFYICONDATAW and MSG on Windows x64 and ARM64.
type trayIconData struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}

type trayMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	X, Y           int32
	Private        uint32
}

type windowsTray struct {
	window uintptr
	stop   func()
}

func startHelperTray(executable string) (func(), error) {
	tray, err := newWindowsTray(filepath.Join(filepath.Dir(executable), "shiftbox-helper.ico"))
	return tray.stop, err
}

// Explorer broadcasts TaskbarCreated to top-level windows. Queue a refresh on
// the owner thread so the Shell call runs outside the broadcast.
func trayWindowProc(window, message, wParam, lParam, subclass, taskbarCreated uintptr) uintptr {
	if message == taskbarCreated {
		postTrayMessage.Call(window, trayRefresh, 0, 0)
	}
	result, _, _ := defSubclassProc.Call(window, message, wParam, lParam)
	return result
}

func newWindowsTray(iconFile string) (windowsTray, error) {
	ready := make(chan windowsTray)
	finished := make(chan error, 1)
	go func() {
		finished <- runWindowsTray(iconFile, ready)
	}()
	select {
	case err := <-finished:
		return windowsTray{}, err
	case tray := <-ready:
		tray.stop = sync.OnceFunc(func() {
			postTrayMessage.Call(tray.window, trayStop, 0, 0)
			<-finished
		})
		return tray, nil
	}
}

func runWindowsTray(iconFile string, ready chan<- windowsTray) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	iconPath, err := windows.UTF16PtrFromString(iconFile)
	if err != nil {
		return err
	}
	const imageIcon, loadFromFile = 1, 0x10
	metrics := trayUser32.NewProc("GetSystemMetrics")
	width, _, _ := metrics.Call(49)  // SM_CXSMICON
	height, _, _ := metrics.Call(50) // SM_CYSMICON
	icon, _, _ := trayUser32.NewProc("LoadImageW").Call(0, uintptr(unsafe.Pointer(iconPath)), imageIcon, width, height, loadFromFile)
	if icon != 0 {
		defer trayUser32.NewProc("DestroyIcon").Call(icon)
	} else {
		// Standalone developer builds can run without an installed icon file.
		icon, _, err = trayUser32.NewProc("LoadIconW").Call(0, 32512) // IDI_APPLICATION (shared)
		if icon == 0 {
			return err
		}
	}
	class, _ := windows.UTF16PtrFromString("STATIC")
	window, _, err := trayUser32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 0, 0, 0, 0, 0, 0, 0, 0) // hidden WS_POPUP
	if window == 0 {
		return err
	}
	defer trayUser32.NewProc("DestroyWindow").Call(window)
	messageName, _ := windows.UTF16PtrFromString("TaskbarCreated")
	taskbarCreated, _, err := trayUser32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(messageName)))
	if taskbarCreated == 0 {
		return err
	}
	ok, _, err := trayControls.NewProc("SetWindowSubclass").Call(window, trayCallback, 1, taskbarCreated)
	if ok == 0 {
		return err
	}
	defer trayControls.NewProc("RemoveWindowSubclass").Call(window, trayCallback, 1)

	data := trayIconData{Window: window, ID: trayIconID, Flags: 2 | 4, Icon: icon} // NIF_ICON | NIF_TIP
	data.Size = uint32(unsafe.Sizeof(data))
	tip, _ := windows.UTF16FromString(helperRunName)
	copy(data.Tip[:], tip)
	defer shellNotifyIcon.Call(trayDelete, uintptr(unsafe.Pointer(&data)))
	refresh := func() {
		ok, _, _ := shellNotifyIcon.Call(trayModify, uintptr(unsafe.Pointer(&data)))
		if ok == 0 {
			ok, _, _ = shellNotifyIcon.Call(trayAdd, uintptr(unsafe.Pointer(&data)))
		}
		if ok != 0 {
			trayUser32.NewProc("KillTimer").Call(window, 1)
		} else {
			// At sign-in Explorer may not have created its notification area yet.
			trayUser32.NewProc("SetTimer").Call(window, 1, 2000, 0)
		}
	}
	refresh()
	ready <- windowsTray{window: window}
	var msg trayMessage
	getMessage := trayUser32.NewProc("GetMessageW")
	dispatch := trayUser32.NewProc("DispatchMessageW")
	for {
		result, _, err := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) < 0 {
			return err
		}
		if result == 0 || msg.Message == trayStop {
			return nil
		}
		switch msg.Message {
		case trayRefresh, wmTimer:
			refresh()
		default:
			dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}
