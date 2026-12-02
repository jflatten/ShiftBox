//go:build !windows

package main

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func watchHelperStop(ctx context.Context, executable string) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func claimHelperProxy() (func(), error) { return func() {}, nil }

func helperMaintenance(context.Context, []string) error {
	return errors.New("installer maintenance commands are available on Windows only")
}

func lockRunner(f *os.File) error     { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
func lockAliases(f *os.File) error    { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }
func tryReadAliases(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) }
func lockBusy(err error) bool         { return errors.Is(err, unix.EWOULDBLOCK) }
