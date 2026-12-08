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
	"strings"

	"golang.org/x/sys/unix"
)

const macHelperAppName = "ShiftBox Local Helper.app"

func macInstallDestination(home string) string {
	return filepath.Join(home, "Applications", macHelperAppName)
}

// prepareMacHelperLaunch runs before the runner lock. Finder offers installation
// from a disk image, while launchd starts only the already-installed executable.
func prepareMacHelperLaunch(ctx context.Context, executable string, supervised bool) (bool, error) {
	app := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	var volume unix.Statfs_t
	if err := unix.Statfs(app, &volume); err != nil {
		return false, fmt.Errorf("locate ShiftBox Local Helper: %w", err)
	}
	if supervised {
		return false, macLoginRegistration(true)
	}
	if volume.Flags&unix.MNT_RDONLY == 0 {
		err := startInstalledMacAgent(registerHelperLogin, func() error {
			target := fmt.Sprintf("gui/%d/com.shiftbox.local-helper", os.Getuid())
			return runMacBundleTool(ctx, "/bin/launchctl", "kickstart", target)
		})
		// An approval or startup failure leaves the explicit menu available for help.
		return err == nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		showMacInstallError(err)
		return true, err
	}
	dest := macInstallDestination(home)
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

func startInstalledMacAgent(register, kickstart func() error) error {
	if err := register(); err != nil {
		return err
	}
	// Without -k a live helper keeps its PID and all ongoing work.
	return kickstart()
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

// New destinations use no-replace publication. For a signed legacy install,
// exchange in one filesystem operation and retain the old inode through launch.
func installAndOpenMacBundle(ctx context.Context, source, destination string, open func(context.Context, string) error) error {
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := lockRunner(dir); err != nil {
		return fmt.Errorf("another installation is using %s: %w", parent, err)
	}
	incumbent, err := os.Lstat(destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if incumbent != nil && (!incumbent.IsDir() || !isLegacyMacInstall(ctx, destination)) {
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
	if incumbent == nil {
		if err := unix.RenamexNp(bundle, destination, unix.RENAME_EXCL); err != nil {
			return err
		}
	} else {
		unchanged, err := os.Lstat(destination)
		if err != nil || !os.SameFile(incumbent, unchanged) {
			return errors.New("the previous helper changed during installation; reopen the disk image")
		}
		if err := unix.RenamexNp(bundle, destination, unix.RENAME_SWAP); err != nil {
			return err
		}
	}
	if err := open(ctx, destination); err != nil {
		if incumbent != nil {
			if rollback := unix.RenamexNp(bundle, destination, unix.RENAME_SWAP); rollback != nil {
				keepBackup = true
				return fmt.Errorf("could not open the helper or restore its prior copy at %s: %w", bundle, errors.Join(err, rollback))
			}
		}
		return fmt.Errorf("open the installed app at %s: %w", destination, err)
	}
	return nil
}
