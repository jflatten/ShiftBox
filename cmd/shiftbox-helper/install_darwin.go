//go:build darwin && cgo

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
// a temporary executable with Service Management. Finder owns the first copy.
func prepareMacHelperLaunch(ctx context.Context, executable string, supervised bool) (bool, error) {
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
		// An approval or startup failure leaves the explicit menu available for help.
		return err == nil, err
	}
	if supervised {
		return true, errors.New("the login agent must run from the installed ShiftBox Local Helper")
	}
	dest := macInstallDestination(home)
	var volume unix.Statfs_t
	if err := unix.Statfs(app, &volume); err != nil {
		return true, fmt.Errorf("locate ShiftBox Local Helper: %w", err)
	}
	if volume.Flags&unix.MNT_RDONLY == 0 || !isLegacyMacInstall(ctx, dest) {
		showMacInstallGuide(dest)
		return true, nil
	}
	if !offerMacInstall(dest) {
		return true, nil
	}
	if err := installAndOpenMacBundle(ctx, app, dest, func(ctx context.Context, path string) error {
		return exec.CommandContext(ctx, "/usr/bin/open", "-n", path).Run()
	}); err != nil {
		showMacInstallError(err)
		return true, err
	}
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
	checkOverride := func() error {
		output, err := exec.CommandContext(ctx, "/bin/launchctl", "print-disabled", domain).Output()
		if err != nil {
			return err
		}
		return checkMacLoginOverride(string(output))
	}
	return withMacRegistrationLock(app, func() error {
		if relocating {
			if err := checkOverride(); err != nil {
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
			if err := checkOverride(); err != nil {
				return err
			}
			return repairMacLoginRegistration()
		})
	})
}

// A successful kickstart can leave xpcproxy waiting to spawn the app. Only the
// installed executable confirms startup. A stale registration instead leaves
// launchd reporting a spawn failure with EX_CONFIG.
func waitMacAgentProcess(ctx context.Context, executable string, printJob func(context.Context) ([]byte, error)) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		output, err := printJob(ctx)
		if err != nil {
			return err
		}
		var pid int
		var spawnFailed, configError bool
		for line := range strings.SplitSeq(string(output), "\n") {
			switch {
			case strings.HasPrefix(line, "\tpid = "):
				pid, _ = strconv.Atoi(strings.TrimPrefix(line, "\tpid = "))
			case line == "\tjob state = spawn failed":
				spawnFailed = true
			case line == "\tlast exit code = 78: EX_CONFIG", line == "\tlast exit code = 78":
				configError = true
			}
		}
		if pid > 0 && macPIDHasExecutable(pid, executable) {
			return nil
		}
		if spawnFailed && configError {
			return errMacAgentSpawnFailed
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Serialize explicit opens of the same installed bundle. Another opener must
// observe the repaired job before deciding whether to unregister it.
func withMacRegistrationLock(app string, start func() error) error {
	dir, err := os.Open(app)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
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

// The pre-menu app had a fixed build and no helper protocol. Only adopt an
// intact, sealed older helper at the expected per-user path.
func isLegacyMacInstall(ctx context.Context, app string) bool {
	if filepath.Base(app) != macHelperAppName {
		return false
	}
	if err := macVerifyInstallSignature(ctx, app); err != nil {
		return false
	}
	data, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return false
	}
	var info struct {
		CFBundleExecutable, CFBundleVersion, CFBundlePackageType string
		ShiftBoxHelperProtocol, ShiftBoxHelperRelease            json.RawMessage
		LSUIElement                                              bool
	}
	if json.Unmarshal(data, &info) != nil {
		return false
	}
	return info.CFBundleVersion == "1" && info.CFBundleExecutable == "shiftbox-helper" && info.CFBundlePackageType == "APPL" &&
		info.LSUIElement && len(info.ShiftBoxHelperProtocol) == 0 && len(info.ShiftBoxHelperRelease) == 0
}

func macVerifyInstallSignature(ctx context.Context, app string) error {
	if err := runMacBundleTool(ctx, "/usr/bin/codesign", "--verify", "--all-architectures", "--deep", "--strict", "-R", `=identifier "com.shiftbox.local-helper"`, app); err != nil {
		return err
	}
	data, err := exec.CommandContext(ctx, "/usr/bin/codesign", "-dvv", app).CombinedOutput()
	if err != nil || !slices.Contains(strings.Split(string(data), "\n"), "Signature=adhoc") {
		return errors.New("the installed helper requires an intact ad-hoc signature")
	}
	return nil
}

// A verified pre-menu app has no updater. Retain its inode through the explicit
// migration so a failed launch can restore the original installation.
func installAndOpenMacBundle(ctx context.Context, source, destination string, open func(context.Context, string) error) error {
	parent := filepath.Dir(destination)
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := lockRunner(dir); err != nil {
		return fmt.Errorf("another installation is using %s: %w", parent, err)
	}
	incumbent, err := os.Lstat(destination)
	if err != nil {
		return err
	}
	if !incumbent.IsDir() || !isLegacyMacInstall(ctx, destination) {
		return fmt.Errorf("an app already exists at %s; open that copy to manage it", destination)
	}
	stage, err := os.MkdirTemp(parent, ".shiftbox-install-")
	if err != nil {
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			os.RemoveAll(stage)
		}
	}()
	bundle := filepath.Join(stage, macHelperAppName)
	if err := runMacBundleTool(ctx, "/usr/bin/ditto", "--rsrc", "--extattr", "--qtn", source, bundle); err != nil {
		return err
	}
	if err := macVerifyInstallSignature(ctx, bundle); err != nil {
		return err
	}
	unchanged, err := os.Lstat(destination)
	if err != nil || !os.SameFile(incumbent, unchanged) {
		return errors.New("the previous helper changed during installation; reopen the disk image")
	}
	if err := unix.RenamexNp(bundle, destination, unix.RENAME_SWAP); err != nil {
		return err
	}
	if err := open(ctx, destination); err != nil {
		if rollback := unix.RenamexNp(bundle, destination, unix.RENAME_SWAP); rollback != nil {
			keepBackup = true
			return fmt.Errorf("could not open the helper or restore its prior copy at %s: %w", bundle, errors.Join(err, rollback))
		}
		return fmt.Errorf("open the installed app at %s: %w", destination, err)
	}
	return nil
}
