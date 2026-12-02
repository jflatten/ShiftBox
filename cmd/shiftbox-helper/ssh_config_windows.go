package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceSSHFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func windowsFileIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%08x-%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

func (paths sshConfigPaths) ownershipFile() string {
	return filepath.Join(filepath.Dir(paths.AliasStateFile), "ssh-config-owner")
}

func (paths sshConfigPaths) ownsSSHConfig(file *os.File) (bool, error) {
	marker, err := os.ReadFile(paths.ownershipFile())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	id, err := windowsFileIdentity(file)
	if err != nil {
		return false, err
	}
	for value := range strings.FieldsSeq(string(marker)) {
		if value == id {
			return true, nil
		}
	}
	return false, nil
}

// ReplaceFile gives the resulting file the replacement's file ID. Remember
// both identities before publishing so interruption on either side of the
// replacement still permits safe offline cleanup, including of an empty file.
func (paths sshConfigPaths) recordSSHConfigOwnership(current *os.File, temp string) error {
	ids := ""
	if current != nil {
		owned, err := paths.ownsSSHConfig(current)
		if err != nil || !owned {
			return err
		}
		id, err := windowsFileIdentity(current)
		if err != nil {
			return err
		}
		ids = id + "\n"
	}
	file, err := os.Open(temp)
	if err != nil {
		return err
	}
	id, err := windowsFileIdentity(file)
	file.Close()
	if err != nil {
		return err
	}
	marker := paths.ownershipFile()
	old, err := os.ReadFile(marker)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return replaceSSHFile(marker, old, []byte(ids+id+"\n"), 0600)
}

func publishSSHFile(path, temp string, previous []byte, config *sshConfigPaths) error {
	target, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	replacement, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	if previous == nil {
		if config != nil {
			if err := config.recordSSHConfigOwnership(nil, temp); err != nil {
				return err
			}
		}
		// No replace flag: a personal config created since discovery wins.
		return windows.MoveFileEx(replacement, target, 0)
	}
	// Deny concurrent writes while verifying the last snapshot. Sharing delete
	// allows ReplaceFile to merge the original DACL and metadata atomically.
	handle, err := windows.CreateFile(target, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	current := os.NewFile(uintptr(handle), path)
	defer current.Close()
	data, err := io.ReadAll(current)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, previous) {
		return errors.New("workspace SSH config changed during reconciliation; retry")
	}
	if config != nil {
		if err := config.recordSSHConfigOwnership(current, temp); err != nil {
			return err
		}
	}
	backup := temp + ".previous"
	backupPath, err := windows.UTF16PtrFromString(backup)
	if err != nil {
		return err
	}
	ok, _, callErr := replaceSSHFileW.Call(uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(replacement)),
		uintptr(unsafe.Pointer(backupPath)), 0, 0, 0)
	if ok == 0 {
		if _, err := os.Lstat(backup); err == nil {
			// Windows may have moved the old name before reporting failure.
			// Never overwrite a new personal file while restoring the backup.
			if err := windows.MoveFileEx(backupPath, target, 0); err != nil {
				return fmt.Errorf("SSH config replacement failed; original saved at %q: %w", backup, errors.Join(callErr, err))
			}
		}
		return fmt.Errorf("replace SSH file %q: %w", path, callErr)
	}
	return os.Remove(backup)
}
