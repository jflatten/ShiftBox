package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// TestWindowsSSHConfigReconciliation preserves a personal include, its alias
// and the protected DACL while publishing a Windows-compatible proxy and pin.
func TestWindowsSSHConfigReconciliation(t *testing.T) {
	paths := sshConfigFixture(t)
	const original = "Include \"personal aliases\"\r\n# keep exactly\r\n"
	if err := os.WriteFile(paths.ConfigFile, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(paths.ConfigFile), "personal aliases"), []byte("Host shiftbox-project\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(paths.ConfigFile, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(paths.ConfigFile, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	before, err := windows.GetNamedSecurityInfo(paths.ConfigFile, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://controller.test"
	row := sshAliasWorkspace{ID: "one", Name: "Project"}
	if err := reconcileSSHConfig(paths, origin, "account", []sshAliasWorkspace{row}); err != nil {
		t.Fatal(err)
	}
	config := readSSHConfigFixture(t, paths.ConfigFile)
	if !strings.HasSuffix(config, original) || !strings.HasPrefix(config, sshConfigStart+"\r\n") ||
		!strings.Contains(config, "ProxyCommand \""+filepath.ToSlash(paths.HelperExecutable)+"\" proxy ") ||
		!strings.Contains(config, "UserKnownHostsFile \""+filepath.ToSlash(paths.PinDir)+"/") {
		t.Errorf("Windows SSH config = %q, want quoted native paths and preserved CRLF", config)
	}
	after, err := windows.GetNamedSecurityInfo(paths.ConfigFile, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if after.String() != before.String() {
		t.Errorf("config DACL = %s, want %s", after, before)
	}
	if alias := paths.activeAlias(origin, "account", "one"); alias != "shiftbox-project-2" {
		t.Errorf("activeAlias = %q, want shiftbox-project-2", alias)
	}
	if err := os.WriteFile(paths.ConfigFile, []byte(strings.Replace(config, "StrictHostKeyChecking yes", "StrictHostKeyChecking no", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if alias := paths.activeAlias(origin, "account", "one"); alias != "" {
		t.Errorf("activeAlias for changed stanza = %q, want none", alias)
	}
}

// TestWindowsSSHConfigConcurrentCreation ensures that even a newly created,
// empty personal config counts as an edit after the helper observed no file.
func TestWindowsSSHConfigConcurrentCreation(t *testing.T) {
	paths := sshConfigFixture(t)
	if err := os.WriteFile(paths.ConfigFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceSSHFile(paths.ConfigFile, nil, []byte("stale snapshot"), 0600); err == nil {
		t.Error("replaceSSHFile for a newly created personal config succeeded, want retry")
	}
	if got := readSSHConfigFixture(t, paths.ConfigFile); got != "" {
		t.Errorf("personal config = %q, want empty", got)
	}
}

// TestWindowsSSHConfigOwnership tracks the helper-created config through
// updates, without claiming an existing or independently replaced file.
func TestWindowsSSHConfigOwnership(t *testing.T) {
	for _, existing := range []bool{false, true} {
		paths := sshConfigFixture(t)
		if existing {
			if err := os.WriteFile(paths.ConfigFile, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, rows := range [][]sshAliasWorkspace{{{ID: "one", Name: "Project"}}, nil} {
			if err := reconcileSSHConfig(paths, "https://controller.test", "account", rows); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(paths.ConfigFile)
			if err != nil {
				t.Fatal(err)
			}
			owned, err := paths.ownsSSHConfig(file)
			file.Close()
			if err != nil || owned == existing {
				t.Errorf("ownsSSHConfig(existing %v) = %v, %v; want %v", existing, owned, err, !existing)
			}
		}
		if err := os.Rename(paths.ConfigFile, paths.ConfigFile+".previous"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.ConfigFile, nil, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(paths.ConfigFile)
		if err != nil {
			t.Fatal(err)
		}
		owned, err := paths.ownsSSHConfig(file)
		file.Close()
		if err != nil || owned {
			t.Errorf("ownsSSHConfig(replaced config) = %v, %v; want false", owned, err)
		}
	}
}
