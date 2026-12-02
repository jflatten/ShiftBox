package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This package family identifies Anthropic's direct-download MSIX.
const windowsClaudeFamily = "Claude_pzs8sxrjxfjjc"

var (
	microsoftSSHVersion      = regexp.MustCompile(`^OpenSSH_for_Windows_([0-9]+)\.([0-9]+)(p[0-9]+)?(,|$)`)
	queryProtocolAssociation = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
)

func windowsSSHRequirement(versions []string, forClaude bool) error {
	found := false
	for _, output := range versions {
		match := microsoftSSHVersion.FindStringSubmatch(strings.TrimSpace(output))
		if match == nil {
			continue
		}
		found = true
		major, err1 := strconv.Atoi(match[1])
		minor, err2 := strconv.Atoi(match[2])
		if err1 == nil && err2 == nil && (!forClaude || major > 9 || major == 9 && minor >= 4) {
			return nil
		}
	}
	if found {
		return errClaudeOpenSSHUpdate
	}
	return errWindowsOpenSSHMissing
}

func checkHelperOpenSSH(ctx context.Context, forClaude bool) error {
	// Desktop checks PATH, the optional Windows capability and Microsoft's
	// standalone OpenSSH installation, in that order.
	var candidates []string
	if path, err := exec.LookPath("ssh.exe"); err == nil {
		candidates = append(candidates, path)
	}
	if dir, err := windows.GetSystemDirectory(); err == nil {
		candidates = append(candidates, filepath.Join(dir, "OpenSSH", "ssh.exe"))
	}
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		candidates = append(candidates, filepath.Join(dir, "OpenSSH", "ssh.exe"))
	}
	var versions []string
	for _, path := range candidates {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		cmd := exec.CommandContext(probe, path, "-V")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		output, err := cmd.CombinedOutput()
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			versions = append(versions, string(output))
			if windowsSSHRequirement(versions, forClaude) == nil {
				return nil
			}
		}
	}
	return windowsSSHRequirement(versions, forClaude)
}

type windowsClaudePackage struct {
	Family, Signature, Version string
	Protocol                   bool
}

func (p windowsClaudePackage) compatible() bool {
	return p.Family == windowsClaudeFamily && p.Protocol && (p.Signature == "Developer" || p.Signature == "Enterprise")
}

// Verify the effective per-user URI handler before preparation and again at
// handoff. Windows resolves Store and direct-download editions independently.
func claudeHandlerID() string {
	const assocProtocol = 0x1000 // ASSOCF_IS_PROTOCOL
	const assocAppID = 21        // ASSOCSTR_APPID
	scheme, _ := windows.UTF16PtrFromString("claude")
	var name [256]uint16
	size := uint32(len(name))
	hr, _, _ := queryProtocolAssociation.Call(assocProtocol, assocAppID, uintptr(unsafe.Pointer(scheme)), 0, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size)))
	if hr != 0 {
		return ""
	}
	return windows.UTF16ToString(name[:])
}

func installedClaudeDesktop(ctx context.Context) (string, string, error) {
	if err := checkHelperOpenSSH(ctx, true); err != nil {
		return "", "", err
	}
	id := claudeHandlerID()
	if !strings.HasPrefix(id, windowsClaudeFamily+"!") {
		return "", "", errWindowsClaudeDesktop
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", "", errWindowsClaudeDesktop
	}
	// The current user's package registration contains the signed identity,
	// version and protocol manifest. No launch URI is passed to PowerShell.
	const inspect = `$ErrorActionPreference = 'Stop'
$p = Get-AppxPackage -Name Claude | Where-Object Status -eq Ok | Select-Object -First 1
if (!$p) { exit 1 }
$manifest = $p | Get-AppxPackageManifest
$protocol = $manifest.SelectSingleNode("//*[local-name()='Extension' and @Category='windows.protocol']/*[local-name()='Protocol' and @Name='claude']")
@{Family=$p.PackageFamilyName; Signature=$p.SignatureKind.ToString(); Version=([version]$p.Version).ToString(3); Protocol=($null -ne $protocol)} | ConvertTo-Json -Compress`
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", inspect)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.Output()
	var pkg windowsClaudePackage
	if err != nil || json.Unmarshal(output, &pkg) != nil || !pkg.compatible() {
		return "", "", errWindowsClaudeDesktop
	}
	return id, pkg.Version, nil
}

func openClaudeDesktop(ctx context.Context, app, link string) error {
	if !strings.HasPrefix(app, windowsClaudeFamily+"!") || app != claudeHandlerID() {
		return errWindowsClaudeDesktop
	}
	return openHelperBrowser(ctx, link)
}
