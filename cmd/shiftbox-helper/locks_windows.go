package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// All participants lock the first byte of the installation's lock file.
// Closing the handle releases the lock, including after process exit.
func lockHelperFile(file *os.File, flags uint32) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
}

func lockRunner(file *os.File) error {
	return lockHelperFile(file, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY)
}

func lockAliases(file *os.File) error { return lockHelperFile(file, windows.LOCKFILE_EXCLUSIVE_LOCK) }
func tryReadAliases(file *os.File) error {
	return lockHelperFile(file, windows.LOCKFILE_FAIL_IMMEDIATELY)
}
func lockBusy(err error) bool { return errors.Is(err, windows.ERROR_LOCK_VIOLATION) }
