//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
	for _, kind := range []string{"legacy", "launch failure", "current", "wrong signed app", "damaged legacy"} {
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
	if err := installAndOpenMacBundle(t.Context(), next, dest, func(ctx context.Context, path string) error { return macVerifyInstallSignature(ctx, path) }); err != nil {
		t.Fatal(err)
	}
	if isLegacyMacInstall(t.Context(), dest) {
		t.Fatal("the pre-menu app remained installed")
	}
}

// Reopening an enabled installation should also restart a previously stopped
// job. A user-disabled background item must never receive a kickstart.
func TestManualMacAgentStart(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		kicks := 0
		register := func() error {
			if disabled {
				return errors.New("login item disabled")
			}
			return nil
		}
		kick := func() error { kicks++; return nil }
		err := startInstalledMacAgent(register, kick)
		if disabled && (err == nil || kicks != 0) || !disabled && (err != nil || kicks != 1) {
			t.Errorf("disabled=%t: kickstarts=%d, err=%v", disabled, kicks, err)
		}
	}
}
