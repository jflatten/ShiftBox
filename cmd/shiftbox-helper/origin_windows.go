package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func helperConfigDir() (string, error) { return os.UserCacheDir() } // LocalAppData

func bundledHelperOrigin(executable string) (string, error) {
	f, err := os.Open(filepath.Join(filepath.Dir(executable), "shiftbox-helper.json"))
	if errors.Is(err, os.ErrNotExist) {
		// Older Windows packages were portable and installed only the executable.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readBundledHelperOrigin(f)
}

func openHelperBrowser(ctx context.Context, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	url, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL)
}

func promptHelperOrigin(ctx context.Context) (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	// Use the inbox .NET input dialog. Only its result crosses stdout. The
	// entered address never becomes part of a PowerShell command.
	const dialog = `$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName Microsoft.VisualBasic
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::Write([Microsoft.VisualBasic.Interaction]::InputBox('Enter your ShiftBox HTTPS URL.', 'ShiftBox Local Helper'))`
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-STA", "-Command", dialog)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("could not open the controller address dialog: %w", err)
	}
	if value := strings.TrimSpace(string(out)); value != "" {
		return value, nil
	}
	return "", context.Canceled
}

func showHelperLaunchError(err error) {
	title, _ := windows.UTF16PtrFromString("ShiftBox Local Helper")
	message, convErr := windows.UTF16PtrFromString(err.Error())
	if convErr != nil {
		message, _ = windows.UTF16PtrFromString("ShiftBox Local Helper could not start.")
	}
	_, _ = windows.MessageBox(0, message, title, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}
