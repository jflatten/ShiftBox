//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// The PKG invokes the installed executable in the installing user's GUI domain.
// First install still waits for Finder. Only a running per-user job is renewed.
func startInstalledMacPackage(ctx context.Context, executable, dir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	app := macInstallDestination(home)
	if os.Geteuid() == 0 || executable != macUpdateExecutable(app) {
		return errMacUninstalledRegistration
	}
	_, build, _, _ := installedMacHelperRelease()
	if build <= 0 {
		return errors.New("could not read the installed helper build")
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	service := domain + "/com.shiftbox.local-helper"
	deadline, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	printJob := func(ctx context.Context) ([]byte, error) {
		return exec.CommandContext(ctx, "/bin/launchctl", "print", service).Output()
	}
	return withMacRegistrationLock(deadline, app, func() error {
		return replaceRunningMacAgent(deadline, dir, executable, build, printJob, func() error {
			if err := readMacLoginOverride(deadline, domain); err != nil {
				return err
			}
			// Unregistering this LaunchAgent terminates its old menu process.
			// The replacement registration takes its identity from this bundle.
			if err := unregisterMacUpdateLogin(); err != nil {
				return err
			}
			if err := registerHelperLogin(); err != nil {
				return fmt.Errorf("register the newly installed helper: %w", err)
			}
			return runMacBundleTool(deadline, "/bin/launchctl", "kickstart", service)
		})
	})
}

const macPackageRestart = "pkg-restart.json"

// Only a running home agent can create this restart intent. Keep it until the
// successor has actually started, so an interrupted unregister can be retried.
func replaceRunningMacAgent(ctx context.Context, dir, executable string, build int, printJob func(context.Context) ([]byte, error), refresh func() error) error {
	record := filepath.Join(dir, macPackageRestart)
	var oldPID int
	f, err := os.Open(record)
	if err == nil {
		err = readHelperResponse(f, &oldPID, 64)
		f.Close()
		if err != nil || oldPID <= 0 {
			return errors.New("invalid pending helper restart")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	output, err := printJob(ctx)
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 113) {
		return err
	}
	job := parseMacAgentJob(output)
	switch {
	case job.pid == 0 && oldPID == 0:
		return nil
	case job.pid > 0 && !macPIDHasExecutable(job.pid, executable) && !macPIDHasBundle(job.pid, macUpdateApp(executable)):
		// A shared installation owns this service. A previous home installer
		// cannot claim it, even if it left an unfinished restart on disk.
		return removeMacState(dir, macPackageRestart)
	case job.pid > 0 && job.pid != oldPID && (job.build == 0 || job.build == build) && macPIDMapsExecutable(job.pid, executable):
		return removeMacState(dir, macPackageRestart)
	}
	if oldPID == 0 {
		oldPID = job.pid
		if err := writeHelperState(record, oldPID); err != nil {
			return err
		}
	}
	ready := func(job macAgentJob) bool {
		if job.pid <= 0 || job.pid == oldPID || !macPIDHasExecutable(job.pid, executable) {
			return false
		}
		// Earlier launchctl versions may omit the parent build. Verify the
		// executable's mapped vnode directly in that case.
		return job.build == build || (job.build == 0 && macPIDMapsExecutable(job.pid, executable))
	}
	// During package replacement LaunchServices can briefly supply launchd
	// with the old launch constraint. Renew once on that specific spawn failure.
	for attempt := 0; attempt < 2; attempt++ {
		if err := refresh(); err != nil {
			if err == errMacLoginApproval {
				return removeMacState(dir, macPackageRestart)
			}
			return err
		}
		err = waitMacAgent(ctx, printJob, ready)
		if !errors.Is(err, errMacAgentSpawnFailed) {
			break
		}
	}
	if err != nil {
		return err
	}
	return removeMacState(dir, macPackageRestart)
}
