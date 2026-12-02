package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	helperRunKey            = `Software\Microsoft\Windows\CurrentVersion\Run`
	helperRunName           = "ShiftBox Local Helper"
	helperCredentialPrefix  = "ShiftBox Local Helper/"
	credTypeGeneric         = 1
	credPersistLocalMachine = 2 // Same logon user, survives logoff, never roams.
	credMaxBlobSize         = 5 * 512
)

var (
	advapi     = windows.NewLazySystemDLL("advapi32.dll")
	credRead   = advapi.NewProc("CredReadW")
	credWrite  = advapi.NewProc("CredWriteW")
	credDelete = advapi.NewProc("CredDeleteW")
	credFree   = advapi.NewProc("CredFree")
)

// winCredential mirrors CREDENTIALW from wincred.h. Pointer-sized fields
// retain native alignment on both supported architectures.
type winCredential struct {
	Flags, Type             uint32
	TargetName, Comment     *uint16
	LastWritten             windows.Filetime
	BlobSize                uint32
	Blob                    *byte
	Persist, AttributeCount uint32
	Attributes              uintptr
	TargetAlias, UserName   *uint16
}

type nativeHelperStore struct{}

func helperCredentialTarget(origin string) (*uint16, error) {
	canonical, err := canonicalSSHOrigin(origin)
	if err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(helperCredentialPrefix + canonical)
}

func newWindowsCredential(origin string, session helperSession) (*winCredential, error) {
	target, err := helperCredentialTarget(origin)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(session)
	if err != nil {
		return nil, err
	}
	if len(data) > credMaxBlobSize {
		clear(data)
		return nil, errors.New("ShiftBox workspace credential exceeds the Windows Credential Manager limit")
	}
	return &winCredential{TargetName: target, Type: credTypeGeneric, Persist: credPersistLocalMachine,
		Blob: unsafe.SliceData(data), BlobSize: uint32(len(data))}, nil
}

func (nativeHelperStore) Save(origin string, session helperSession) error {
	entry, err := newWindowsCredential(origin, session)
	if err != nil {
		return err
	}
	defer clear(unsafe.Slice(entry.Blob, entry.BlobSize))
	ok, _, err := credWrite.Call(uintptr(unsafe.Pointer(entry)), 0)
	if ok == 0 {
		return fmt.Errorf("save ShiftBox credential in Windows Credential Manager: %w", err)
	}
	return nil
}

func (nativeHelperStore) Load(origin string) (helperSession, error) {
	target, err := helperCredentialTarget(origin)
	if err != nil {
		return helperSession{}, err
	}
	var entry *winCredential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return helperSession{}, errNoHelperCredential
		}
		return helperSession{}, fmt.Errorf("read ShiftBox credential from Windows Credential Manager: %w", err)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(entry)))
	if entry.Blob == nil || entry.BlobSize == 0 || entry.BlobSize > credMaxBlobSize || entry.Persist != credPersistLocalMachine {
		return helperSession{}, errors.New("invalid local ShiftBox workspace credential in Windows Credential Manager")
	}
	data := unsafe.Slice(entry.Blob, entry.BlobSize)
	defer clear(data)
	var session helperSession
	if json.Unmarshal(data, &session) != nil {
		return helperSession{}, errors.New("invalid scoped ShiftBox workspace credential in Windows Credential Manager")
	}
	return session, nil
}

func (nativeHelperStore) Remove(origin string) error {
	target, err := helperCredentialTarget(origin)
	if err != nil {
		return err
	}
	ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if ok == 0 && !errors.Is(err, windows.ERROR_NOT_FOUND) {
		return fmt.Errorf("remove ShiftBox credential from Windows Credential Manager: %w", err)
	}
	return nil
}

func installedWindowsHelper() (string, error) {
	root, err := helperConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Programs", "ShiftBox Local Helper", "shiftbox-helper.exe"), nil
}

func helperStartupCommand() (string, error) {
	executable, err := installedWindowsHelper()
	if err != nil {
		return "", err
	}
	return windows.EscapeArg(executable) + " run", nil
}

func registerHelperLogin() error {
	command, err := helperStartupCommand()
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, helperRunKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(helperRunName, command)
}

func runnerEventName(executable, kind string) (*uint16, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	scope := sha256.Sum256([]byte(user.User.Sid.String() + "\x00" + strings.ToLower(filepath.Clean(executable))))
	return windows.UTF16PtrFromString(fmt.Sprintf(`Global\ShiftBox.LocalHelper.%x.%s`, scope, kind))
}

func runnerStopEventName(executable string) (*uint16, error) {
	return runnerEventName(executable, "stop")
}
func runnerDoneEventName(executable string) (*uint16, error) {
	return runnerEventName(executable, "done")
}

// Publish the done event before looking for a maintenance request. A concurrent
// uninstaller can either wait for this runner, or keep the stop event signaled
// so later launches exit before creating files. Both events use the user's DACL.
func watchHelperStop(ctx context.Context, executable string) (context.Context, func(), error) {
	doneName, err := runnerDoneEventName(executable)
	if err != nil {
		return nil, nil, err
	}
	stopName, err := runnerStopEventName(executable)
	if err != nil {
		return nil, nil, err
	}
	done, err := windows.CreateEvent(nil, 1, 0, doneName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(done)
		return nil, nil, context.Canceled
	}
	if err != nil {
		return nil, nil, err
	}
	signalDone := func() {
		windows.SetEvent(done)
		windows.CloseHandle(done)
	}
	if err := checkUninstallMarker(executable); err != nil {
		signalDone()
		return nil, nil, err
	}
	stop, err := windows.CreateEvent(nil, 1, 0, stopName)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		signalDone()
		return nil, nil, err
	}
	state, err := windows.WaitForSingleObject(stop, 0)
	if err != nil || state == windows.WAIT_OBJECT_0 {
		windows.CloseHandle(stop)
		signalDone()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, context.Canceled
	}
	run, cancel := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, _ = windows.WaitForMultipleObjects([]windows.Handle{stop, done}, false, windows.INFINITE)
		cancel()
	}()
	return run, func() {
		windows.SetEvent(done)
		<-finished
		windows.CloseHandle(stop)
		windows.CloseHandle(done)
	}, nil
}
