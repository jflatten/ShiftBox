package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func helperMaintenance(ctx context.Context, args []string) error {
	if len(args) != 1 || (args[0] != "stop" && args[0] != "uninstall") {
		return errors.New("usage: shiftbox-helper maintenance stop|uninstall")
	}
	executable, err := currentHelperExecutable()
	if err != nil {
		return err
	}
	program, err := installedWindowsHelper()
	if err != nil {
		return err
	}
	installed, err := filepath.EvalSymlinks(program)
	if err != nil || !strings.EqualFold(executable, installed) {
		return errors.New("run maintenance using the ShiftBox Local Helper installed for this Windows user")
	}
	return withStoppedWindowsHelper(ctx, executable, func() error {
		if args[0] == "stop" {
			return nil
		}
		paths, _, err := helperPaths(executable)
		if err != nil {
			return err
		}
		return cleanupWindowsHelper(paths, removeWindowsHelperCredentials)
	})
}

func checkUninstallMarker(executable string) error {
	_, err := os.Lstat(filepath.Join(filepath.Dir(executable), "uninstalling"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect the ShiftBox uninstall marker: %w", err)
	}
	return errors.New("ShiftBox Local Helper is being uninstalled")
}

func claimHelperProxy() (func(), error) {
	executable, err := currentHelperExecutable()
	if err != nil {
		return nil, err
	}
	return claimWindowsProxy(executable)
}

// All live proxies hold a reference to the same named event. Register before
// looking for maintenance so neither side can miss the other's presence.
func claimWindowsProxy(executable string) (func(), error) {
	name, err := runnerEventName(executable, "proxy-active")
	if err != nil {
		return nil, err
	}
	proxy, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, err
	}
	release := func() { windows.CloseHandle(proxy) }
	if err := checkUninstallMarker(executable); err != nil {
		release()
		return nil, err
	}
	stopName, err := runnerStopEventName(executable)
	if err == nil {
		var stop windows.Handle
		stop, err = windows.OpenEvent(windows.SYNCHRONIZE, false, stopName)
		if err == nil {
			var state uint32
			state, err = windows.WaitForSingleObject(stop, 0)
			windows.CloseHandle(stop)
			if err == nil && state == windows.WAIT_OBJECT_0 {
				err = errors.New("ShiftBox Local Helper is under maintenance; retry after setup finishes")
			}
		} else if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			err = nil
		}
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func withStoppedWindowsHelper(ctx context.Context, executable string, work func() error) error {
	name, err := runnerStopEventName(executable)
	if err != nil {
		return err
	}
	stop, err := windows.CreateEvent(nil, 1, 1, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	defer windows.CloseHandle(stop)
	if err := windows.SetEvent(stop); err != nil {
		return err
	}
	doneName, err := runnerDoneEventName(executable)
	if err != nil {
		return err
	}
	done, err := windows.OpenEvent(windows.SYNCHRONIZE, false, doneName)
	if err == nil {
		defer windows.CloseHandle(done)
		state, waitErr := windows.WaitForSingleObject(done, uint32((10 * time.Second).Milliseconds()))
		if waitErr != nil {
			return waitErr
		}
		if state != windows.WAIT_OBJECT_0 {
			return errors.New("the ShiftBox runner is still busy; close the helper and retry")
		}
	} else if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return err
	}
	proxyName, err := runnerEventName(executable, "proxy-active")
	if err != nil {
		return err
	}
	proxy, err := windows.OpenEvent(windows.SYNCHRONIZE, false, proxyName)
	if err == nil {
		windows.CloseHandle(proxy)
		return errors.New("close the active ShiftBox SSH connections and retry setup")
	}
	if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return err
	}
	if ctx.Err() != nil {
		return errors.New("ShiftBox maintenance was interrupted; retry setup")
	}
	return work()
}

// --origin can acquire a credential before discovery has created alias history.
// Enumerate this application's exact generic credential namespace in the
// current user's vault. Neither the original controller nor its network is needed.
func removeWindowsHelperCredentials() error {
	filter, err := windows.UTF16PtrFromString(helperCredentialPrefix + "https://*")
	if err != nil {
		return err
	}
	var entries **winCredential
	var count uint32
	ok, _, err := advapi.NewProc("CredEnumerateW").Call(uintptr(unsafe.Pointer(filter)), 0,
		uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&entries)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return nil
		}
		return fmt.Errorf("list ShiftBox credentials in Windows Credential Manager: %w", err)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(entries)))
	for _, entry := range unsafe.Slice(entries, count) {
		if entry.Type != credTypeGeneric || entry.Persist != credPersistLocalMachine {
			continue
		}
		name := windows.UTF16PtrToString(entry.TargetName)
		origin, owned := strings.CutPrefix(name, helperCredentialPrefix)
		canonical, err := canonicalSSHOrigin(origin)
		if !owned || err != nil || canonical != origin {
			continue
		}
		if err := (nativeHelperStore{}).Remove(origin); err != nil {
			return err
		}
	}
	return nil
}

func cleanupWindowsHelper(paths sshConfigPaths, removeCredentials func() error) error {
	if err := removeWindowsSSHBlock(paths); err != nil {
		return fmt.Errorf("could not clean the ShiftBox block in %s; close any editor and retry: %w", paths.ConfigFile, err)
	}
	if err := syncClaudeConnections(paths.ClaudeSettingsFile, nil, ""); err != nil {
		return err
	}
	if err := removeCredentials(); err != nil {
		return err
	}
	// Delete the saved controller only after every owned credential is gone,
	// including when retrying a previous interruption.
	return cleanWindowsHelperDirectory(filepath.Dir(paths.AliasStateFile), paths.PinDir)
}

func removeWindowsSSHBlock(paths sshConfigPaths) error {
	target, err := filepath.EvalSymlinks(paths.ConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	before, mode, err := readSSHUserConfig(target)
	if err != nil {
		return err
	}
	personal, err := withoutSSHManagedBlock(before)
	if err != nil {
		return err
	}
	if len(personal) == 0 {
		// A short (8.3) parent path and its long spelling identify the same
		// config. Only an actual link at the config entry needs preserving.
		entry, err := os.Lstat(paths.ConfigFile)
		if err != nil {
			return err
		}
		if !entry.Mode().IsRegular() {
			return writeSSHFile(target, before, personal, mode, &paths)
		}
		file, err := os.Open(target)
		if err != nil {
			return err
		}
		owned, err := paths.ownsSSHConfig(file)
		file.Close()
		if err != nil {
			return err
		}
		if owned {
			return deleteOwnedWindowsConfig(paths.ConfigFile, before, paths)
		}
	}
	return writeSSHFile(target, before, personal, mode, &paths)
}

// Deny writes and renames while comparing the final snapshot. Mark the
// inspected handle for deletion so a replacement personal file cannot be lost.
func deleteOwnedWindowsConfig(target string, before []byte, paths sshConfigPaths) error {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.DELETE, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(h), target)
	defer file.Close()
	owned, err := paths.ownsSSHConfig(file)
	if err != nil {
		return err
	}
	current, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	if !owned || !bytes.Equal(before, current) {
		return errors.New("the SSH config changed during uninstall; retry")
	}
	deleteOnClose := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &deleteOnClose, 1)
}

var helperPinName = regexp.MustCompile(`^shiftbox-[0-9a-f]{64}\.known_hosts$`)

func cleanWindowsHelperDirectory(dir, pinDir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unexpected helper data path %q; inspect it before retrying uninstall", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if filepath.Join(dir, name) == pinDir {
			if err := cleanWindowsHelperDirectory(pinDir, pinDir); err != nil {
				return err
			}
			continue
		}
		owned := helperPinName.MatchString(name) || strings.HasPrefix(name, ".pin-")
		if dir != pinDir {
			switch name {
			case "controller-origin", "aliases.json", "ssh-config-owner", "aliases.json.lock", "runner.lock":
				owned = true
			default:
				owned = strings.HasPrefix(name, ".controller-origin-") || strings.HasPrefix(name, ".shiftbox-ssh-")
			}
		}
		if owned {
			if entry.IsDir() {
				return fmt.Errorf("expected a ShiftBox file at %q; inspect it before retrying uninstall", filepath.Join(dir, name))
			}
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
	}
	err = os.Remove(dir)
	if errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) {
		return nil // Preserve unrelated files and their containing directory.
	}
	return err
}
