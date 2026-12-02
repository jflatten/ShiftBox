//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func helperConfigDir() (string, error) { return os.UserConfigDir() }

func checkHelperOpenSSH(context.Context, bool) error { return nil }

func bundledHelperOrigin(executable string) (string, error) {
	resource := filepath.Join(filepath.Dir(executable), "..", "Resources", "shiftbox-helper.json")
	f, err := os.Open(resource)
	if err != nil {
		return "", errors.New("the app has no controller URL; download it from ShiftBox or run with --origin")
	}
	defer f.Close()
	return readBundledHelperOrigin(f)
}

func showHelperLaunchError(error) {}

func openHelperBrowser(ctx context.Context, target string) error {
	return exec.CommandContext(ctx, "/usr/bin/open", target).Run()
}

func promptHelperOrigin(ctx context.Context) (string, error) {
	// The dialog only collects the management URL. Pairing still happens in the
	// browser and the helper verifies TLS when it connects to the chosen origin.
	output, err := exec.CommandContext(ctx, "/usr/bin/osascript",
		"-e", "try",
		"-e", `return text returned of (display dialog "Enter your ShiftBox HTTPS URL." default answer "" with title "ShiftBox Local Helper" buttons {"Cancel", "Continue"} default button "Continue" cancel button "Cancel")`,
		"-e", "on error number -128",
		"-e", `return ""`,
		"-e", "end try").Output()
	if err != nil {
		return "", err
	}
	if value := strings.TrimSpace(string(output)); value != "" {
		return value, nil
	}
	return "", context.Canceled
}
