//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Only a helper the user opened from an Applications folder can own the login
// agent. A writable Downloads folder and a Gatekeeper mount are first-open cases.
func TestMacInstalledLaunchPath(t *testing.T) {
	home := t.TempDir()
	for _, tc := range []struct {
		location string
		want     bool
	}{
		{filepath.Join(home, "Applications"), true},
		{"/Applications", true},
		{filepath.Join(home, "Downloads"), false},
		{"/Volumes/ShiftBox Local Helper", false},
		{"/private/var/folders/test/T/AppTranslocation/example/d", false},
	} {
		app := filepath.Join(tc.location, macHelperAppName)
		if got := isInstalledMacBundle(app, home); got != tc.want {
			t.Errorf("isInstalledMacBundle(%q) = %t, want %t", app, got, tc.want)
		}
	}
}

// A missing incumbent can never turn a legacy upgrade into a fresh self-install.
func TestMacLegacyAdoptionRequiresIncumbent(t *testing.T) {
	dest := macInstallDestination(t.TempDir())
	source := filepath.Join(t.TempDir(), macHelperAppName)
	_ = macBundleFixture(t, source, "com.shiftbox.local-helper", "shiftbox-helper")
	err := installAndOpenMacBundle(t.Context(), source, dest, func(context.Context, string) error {
		t.Error("unexpected launch for fresh installation")
		return nil
	})
	if err == nil {
		t.Fatal("legacy adoption accepted a fresh installation")
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(%q) after refused adoption = %v, want missing", dest, err)
	}
}

// A mounted installer must resolve the signed-in user's home even if that user has no Applications directory yet.
func TestMacInstallDestination(t *testing.T) {
	home := t.TempDir()
	got := macInstallDestination(home)
	if want := filepath.Join(home, "Applications", "ShiftBox Local Helper.app"); got != want {
		t.Fatalf("macInstallDestination(%q) = %q, want %q", home, got, want)
	}
}

// Opening a disk image a second time cannot overwrite an existing user's installed application.
func TestMacInstallCollision(t *testing.T) {
	dest := macInstallDestination(t.TempDir())
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dest, "kept")
	if err := os.WriteFile(sentinel, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installAndOpenMacBundle(context.Background(), filepath.Join(t.TempDir(), "untrusted.app"), dest, func(context.Context, string) error { t.Fatal("opened unrelated collision"); return nil }); err == nil {
		t.Fatalf("installMacBundle(existing %q) = success, want refused overwrite", dest)
	}
	if got, err := os.ReadFile(sentinel); err != nil || string(got) != "original" {
		t.Fatalf("ReadFile(%q) after collision = %q, %v; want original", sentinel, got, err)
	}
}

// A supervised launch cannot copy software or change background-item approval.
func TestSupervisedLaunchSkipsInstall(t *testing.T) {
	done, err := prepareMacHelperLaunch(context.Background(), "/missing.app/Contents/MacOS/shiftbox-helper", true)
	if !done || err == nil {
		t.Fatalf("prepareMacHelperLaunch(missing supervised bundle) = %t, %v; want exit before registration", done, err)
	}
}

// Opening a new DMG adopts only the signed pre-menu ShiftBox release. A failed
// launch restores its directory inode, including its original sealed contents.
func TestMacLegacyAdoption(t *testing.T) {
	for _, kind := range []string{"legacy", "launch failure", "current", "wrong signed app", "damaged legacy", "ad-hoc successor in signed build"} {
		t.Run(kind, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), macHelperAppName)
			_ = macBundleFixture(t, source, "com.shiftbox.local-helper", "shiftbox-helper")
			dest := filepath.Join(t.TempDir(), macHelperAppName)
			id := "com.shiftbox.local-helper"
			if kind == "wrong signed app" {
				id = "com.example.different"
			}
			_ = macBundleFixture(t, dest, id, "shiftbox-helper")
			if kind != "current" {
				plist := filepath.Join(dest, "Contents", "Info.plist")
				for _, args := range [][]string{{"-replace", "CFBundleVersion", "-string", "1"}, {"-insert", "LSUIElement", "-bool", "true"}, {"-remove", "ShiftBoxHelperProtocol"}, {"-remove", "ShiftBoxHelperRelease"}, {"-remove", "ShiftBoxSourceRevision"}} {
					if out, err := exec.Command("/usr/bin/plutil", append(args, plist)...).CombinedOutput(); err != nil {
						t.Fatalf("legacy plist: %s, %v", out, err)
					}
				}
				if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", dest).CombinedOutput(); err != nil {
					t.Fatalf("sign old app: %s, %v", out, err)
				}
				if kind == "damaged legacy" {
					if err := os.WriteFile(plist, []byte("broken"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if kind == "ad-hoc successor in signed build" {
				previous := macPublisherTeamID
				macPublisherTeamID = "A1B2C3D4E5"
				t.Cleanup(func() { macPublisherTeamID = previous })
				if !isLegacyMacInstall(t.Context(), dest) {
					t.Fatal("isLegacyMacInstall(old ad-hoc app) = false, want true for adoption")
				}
			}
			original, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			launches := 0
			err = installAndOpenMacBundle(t.Context(), source, dest, func(context.Context, string) error {
				launches++
				if kind == "launch failure" {
					return errors.New("Launch Services refused the new bundle")
				}
				return nil
			})
			installed, statErr := os.Lstat(dest)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if kind == "legacy" {
				if err != nil || os.SameFile(original, installed) || launches != 1 {
					t.Fatalf("adoption = %v, launches %d", err, launches)
				}
			} else {
				if err == nil || !os.SameFile(original, installed) {
					t.Fatalf("original app was replaced: err %v", err)
				}
				if kind != "launch failure" && launches != 0 {
					t.Fatalf("launched over %s", kind)
				}
			}
		})
	}
}

// launchd must retry after a legacy runner releases its lock. An unrelated
// explicit second open stays quiet and never launches a competing menu.
func TestBusyMacRunnerPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.lock")
	owner, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	second, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := lockRunner(owner); err != nil {
		t.Fatal(err)
	}
	if acquired, err := claimMacRunner(second, false); acquired || err != nil {
		t.Fatalf("explicit duplicate = %t, %v", acquired, err)
	}
	if acquired, err := claimMacRunner(second, true); acquired || !errors.Is(err, errSupervisedRunnerBusy) {
		t.Fatalf("supervised duplicate = %t, %v", acquired, err)
	}
}

// A retained, previously distributed pre-menu app can be adopted from the new
// disk image at the same path. Keep this qualification inside disposable copies.
func TestAdoptPackagedLegacyMac(t *testing.T) {
	old, next := os.Getenv("SHIFTBOX_TEST_LEGACY_MAC_APP"), os.Getenv("SHIFTBOX_TEST_NEW_MAC_APP")
	if old == "" || next == "" {
		t.Skip("set legacy and new packaged Mac app paths for adoption qualification")
	}
	dest := filepath.Join(t.TempDir(), macHelperAppName)
	if err := runMacBundleTool(t.Context(), "/usr/bin/ditto", "--rsrc", "--extattr", "--qtn", old, dest); err != nil {
		t.Fatal(err)
	}
	if !isLegacyMacInstall(t.Context(), dest) {
		t.Fatal("the retained signed pre-menu release was not recognized")
	}
	if err := installAndOpenMacBundle(t.Context(), next, dest, func(ctx context.Context, path string) error { return macVerifySignature(ctx, path, macPublisherTeamID) }); err != nil {
		t.Fatal(err)
	}
	if isLegacyMacInstall(t.Context(), dest) {
		t.Fatal("the pre-menu app remained installed")
	}
}

// Finder may open an app whose login item is approved but whose job was
// removed from launchd. Only that failure should renew the registration.
func TestManualMacAgentStart(t *testing.T) {
	missing := exec.Command("/bin/sh", "-c", "exit 113").Run()
	denied := exec.Command("/bin/sh", "-c", "exit 1").Run()
	for _, tc := range []struct {
		name                                 string
		initial, firstKick, repair, nextKick error
		wantRepairs, wantKicks               int
		wantErr                              error
	}{
		{name: "already running", wantKicks: 1},
		{name: "booted out", firstKick: missing, wantRepairs: 1, wantKicks: 2},
		{name: "macOS accepted launch but could not spawn helper", firstKick: errMacAgentSpawnFailed, wantRepairs: 1, wantKicks: 2},
		{name: "spawn still fails after repair", firstKick: errMacAgentSpawnFailed, nextKick: errMacAgentSpawnFailed, wantRepairs: 1, wantKicks: 2, wantErr: errMacAgentSpawnFailed},
		{name: "startup confirmation timed out", firstKick: context.DeadlineExceeded, wantKicks: 1, wantErr: context.DeadlineExceeded},
		{name: "requires approval", initial: errMacLoginApproval, wantErr: errMacLoginApproval},
		{name: "disabled during repair", firstKick: missing, repair: errMacLoginApproval, wantRepairs: 1, wantKicks: 1, wantErr: errMacLoginApproval},
		{name: "unrelated launch failure", firstKick: denied, wantKicks: 1, wantErr: denied},
		{name: "still missing", firstKick: missing, nextKick: missing, wantRepairs: 1, wantKicks: 2, wantErr: missing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var repairs, kicks int
			err := startInstalledMacAgent(func() error { return tc.initial }, func() error {
				kicks++
				if kicks == 1 {
					return tc.firstKick
				}
				return tc.nextKick
			}, func() error { repairs++; return tc.repair })
			if !errors.Is(err, tc.wantErr) || kicks != tc.wantKicks || repairs != tc.wantRepairs {
				t.Errorf("startInstalledMacAgent() = %v, %d kicks, %d repairs; want %v, %d kicks, %d repairs", err, kicks, repairs, tc.wantErr, tc.wantKicks, tc.wantRepairs)
			}
		})
	}
}

// launchd can acknowledge kickstart before xpcproxy resolves the installed
// bundle. Confirm the executable, and only repair the observed EX_CONFIG failure.
func TestMacAgentLaunchConfirmation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	pid := fmt.Sprintf("\tpid = %d\n", os.Getpid())
	const failed = "\tstate = spawn scheduled\n\tlast exit code = 78: EX_CONFIG\n\tjob state = spawn failed\n"
	for _, tc := range []struct {
		name, fields, path string
		want               error
	}{
		{"installed process", pid + "\tjob state = running\n", executable, nil},
		{"old exit code with current process", pid + "\tlast exit code = 78: EX_CONFIG\n", executable, nil},
		{"missing background item", failed, executable, errMacAgentSpawnFailed},
		{"different executable", pid + "\tjob state = running\n", "/usr/libexec/xpcproxy", context.DeadlineExceeded},
		{"previous exit code during ordinary startup", "\tlast exit code = 78: EX_CONFIG\n", executable, context.DeadlineExceeded},
		{"unrelated spawn failure", "\tjob state = spawn failed\n\tlast exit code = 1\n", executable, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err := waitMacAgentProcess(ctx, tc.path, func(context.Context) ([]byte, error) {
				return []byte("gui/501/com.shiftbox.local-helper = {\n" + tc.fields + "}\n"), nil
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("waitMacAgentProcess(%q, %q) = %v, want %v", tc.path, tc.fields, err, tc.want)
			}
		})
	}
}

// launchctl can keep a disabled override even if the agent remains approved in
// Service Management. Repair must respect that explicit choice.
func TestMacLoginRepairOverride(t *testing.T) {
	for _, tc := range []struct {
		entry   string
		allowed bool
	}{
		{`"com.shiftbox.local-helper" => disabled`, false},
		{`"com.shiftbox.local-helper" => enabled`, true},
		{`"com.example.other" => disabled`, true},
		{`"com.shiftbox.local-helper" => unknown`, false},
	} {
		output := "disabled services = {\n\t" + tc.entry + "\n}"
		err := checkMacLoginOverride(output)
		if (err == nil) != tc.allowed {
			t.Errorf("checkMacLoginOverride(%q) = %v, want allowed %v", tc.entry, err, tc.allowed)
		}
	}
}

// Two Finder opens that race after bootout must renew the service just once.
// The second open should see the repaired job and keep its runner alive.
func TestMacConcurrentLoginRepair(t *testing.T) {
	app := t.TempDir()
	missing := exec.Command("/bin/sh", "-c", "exit 113").Run()
	var repairs atomic.Int32
	var ready atomic.Bool
	duplicate := make(chan struct{})
	entered, finish := make(chan struct{}), make(chan struct{})
	result := make(chan error, 2)
	open := func() {
		result <- withMacRegistrationLock(app, func() error {
			return startInstalledMacAgent(func() error { return nil }, func() error {
				if !ready.Load() {
					return missing
				}
				return nil
			}, func() error {
				if repairs.Add(1) == 1 {
					close(entered)
				} else {
					close(duplicate)
				}
				<-finish
				ready.Store(true)
				return nil
			})
		})
	}
	go open()
	select {
	case <-entered:
	case err := <-result:
		t.Fatalf("first open exited before repair: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("first open did not start repairing the missing job")
	}
	go open()
	select {
	case <-duplicate:
		t.Error("second open renewed the job during the first repair")
	case <-time.After(50 * time.Millisecond):
	}
	close(finish)
	for range 2 {
		if err := <-result; err != nil {
			t.Errorf("open error = %v, want nil", err)
		}
	}
	if got := repairs.Load(); got != 1 {
		t.Errorf("concurrent login repairs = %d, want one", got)
	}
}

// A worker invokes the successor's register command directly. Neither a DMG
// nor a standalone executable should be allowed to register a temporary job
// or unregister the real installation during relocation.
func TestUpdateRegistrationRequiresInstalledBundle(t *testing.T) {
	for _, mode := range []string{"mac-update-register", "mac-update-register-move"} {
		if err := runMacUpdateMaintenance(t.Context(), mode); !errors.Is(err, errMacUninstalledRegistration) {
			t.Errorf("runMacUpdateMaintenance(%q) outside installed app = %v, want refused registration", mode, err)
		}
	}
}
