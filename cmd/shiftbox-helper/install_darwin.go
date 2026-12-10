//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const macHelperAppName = "ShiftBox Local Helper.app"

func macInstallDestination(home string) string {
	return filepath.Join(home, "Applications", macHelperAppName)
}

func isInstalledMacBundle(app, home string) bool {
	return app == macInstallDestination(home) || app == filepath.Join("/Applications", macHelperAppName)
}

// A mounted or translocated app can explain installation, but cannot register
// a temporary executable with Service Management. Installer handles fresh installs and migration.
func prepareMacHelperLaunch(ctx context.Context, executable string, supervised bool, guide func(string)) (bool, error) {
	app := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	home, err := os.UserHomeDir()
	if err != nil {
		return true, err
	}
	if isInstalledMacBundle(app, home) {
		if supervised {
			return false, macLoginRegistration(true)
		}
		err := ensureMacAgentStarted(ctx, app, false)
		if err == nil {
			_, dir, err := helperPaths(executable)
			if err != nil {
				return true, err
			}
			return true, sendMacExplicitOpen(ctx, dir)
		}
		// An approval or startup failure leaves the explicit menu available for help.
		return false, err
	}
	if supervised {
		return true, errors.New("the login agent must run from the installed ShiftBox Local Helper")
	}
	guide(macInstallDestination(home))
	return true, nil
}

var errMacUninstalledRegistration = errors.New("open the installed ShiftBox Local Helper to register login startup")
var errMacAgentSpawnFailed = errors.New("macOS could not start the registered ShiftBox helper")

// Finder and the updater both enter from the installed bundle. Older workers
// also issue their own no-restart kick after this command returns successfully.
func ensureMacAgentStarted(ctx context.Context, app string, relocating bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if !isInstalledMacBundle(app, home) {
		return errMacUninstalledRegistration
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	service := domain + "/com.shiftbox.local-helper"
	return withMacRegistrationLock(ctx, app, func() error {
		if relocating {
			if err := readMacLoginOverride(ctx, domain); err != nil {
				return err
			}
			if err := unregisterMacUpdateLogin(); err != nil {
				return err
			}
		}
		return startInstalledMacAgent(registerHelperLogin, func() error {
			// Allow one launchd throttle interval for an earlier failed launch.
			deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			if err := runMacBundleTool(deadline, "/bin/launchctl", "kickstart", service); err != nil {
				return err
			}
			return waitMacAgentProcess(deadline, macUpdateExecutable(app), func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "/bin/launchctl", "print", service).Output()
			})
		}, func() error {
			if err := readMacLoginOverride(ctx, domain); err != nil {
				return err
			}
			return repairMacLoginRegistration()
		})
	})
}

type macAgentJob struct {
	pid, build  int
	spawnFailed bool
}

func parseMacAgentJob(output []byte) macAgentJob {
	var job macAgentJob
	var spawnFailed, registrationError bool
	for line := range strings.SplitSeq(string(output), "\n") {
		switch {
		case strings.HasPrefix(line, "\tpid = "):
			job.pid, _ = strconv.Atoi(strings.TrimPrefix(line, "\tpid = "))
		case strings.HasPrefix(line, "\tparent bundle version = "):
			job.build, _ = strconv.Atoi(strings.TrimPrefix(line, "\tparent bundle version = "))
		case line == "\tjob state = spawn failed":
			spawnFailed = true
		case line == "\tlast exit code = 78: EX_CONFIG", line == "\tlast exit code = 78", line == "\tlast exit reason = OS_REASON_CODESIGNING":
			registrationError = true
		}
	}
	job.spawnFailed = spawnFailed && registrationError
	return job
}

// A successful kickstart can leave xpcproxy waiting to spawn the app.
// Confirm the installed executable before treating the job as running.
func waitMacAgentProcess(ctx context.Context, executable string, printJob func(context.Context) ([]byte, error)) error {
	return waitMacAgent(ctx, printJob, func(job macAgentJob) bool {
		return job.pid > 0 && macPIDHasExecutable(job.pid, executable)
	})
}

func waitMacAgent(ctx context.Context, printJob func(context.Context) ([]byte, error), ready func(macAgentJob) bool) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		output, err := printJob(ctx)
		if err != nil {
			return err
		}
		job := parseMacAgentJob(output)
		if ready(job) {
			return nil
		}
		if job.spawnFailed {
			return errMacAgentSpawnFailed
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func readMacLoginOverride(ctx context.Context, domain string) error {
	output, err := exec.CommandContext(ctx, "/bin/launchctl", "print-disabled", domain).Output()
	if err != nil {
		return err
	}
	return checkMacLoginOverride(string(output))
}

// Serialize explicit opens of the same installed bundle. Another opener must
// observe the repaired job before deciding whether to unregister it.
func withMacRegistrationLock(ctx context.Context, app string, start func() error) error {
	dir, err := os.Open(app)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := waitMacLock(ctx, dir, unix.LOCK_EX); err != nil {
		return err
	}
	return start()
}

func startInstalledMacAgent(register, kickstart, repair func() error) error {
	if err := register(); err != nil {
		return err
	}
	// Without -k a live helper keeps its PID and all ongoing work. launchctl
	// returns 113 when the approved service is missing from this GUI domain.
	err := kickstart()
	var exit *exec.ExitError
	missing := errors.As(err, &exit) && exit.ExitCode() == 113
	if !missing && !errors.Is(err, errMacAgentSpawnFailed) {
		return err
	}
	if err := repair(); err != nil {
		return err
	}
	return kickstart()
}

// An explicit "launchctl disable" is a separate override from Login Items.
func checkMacLoginOverride(output string) error {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "disabled services = {" || strings.TrimSpace(lines[len(lines)-1]) != "}" {
		return errors.New("could not read the login service override")
	}
	for _, line := range lines {
		key, value, ok := strings.Cut(line, "=>")
		if ok && strings.TrimSpace(key) == `"com.shiftbox.local-helper"` && strings.TrimSpace(value) != "enabled" {
			return errMacLoginApproval
		}
	}
	return nil
}

func claimMacRunner(file *os.File, supervised bool) (bool, error) {
	err := lockRunner(file)
	if lockBusy(err) {
		if supervised {
			return false, errSupervisedRunnerBusy
		}
		return false, nil
	}
	return err == nil, err
}
