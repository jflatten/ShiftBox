//go:build darwin && cgo

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

func macBundleFixture(t *testing.T, app, id, executable string) helperrelease.Package {
	t.Helper()
	contents := filepath.Join(app, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0700); err != nil {
		t.Fatal(err)
	}
	info := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleExecutable</key><string>` + executable + `</string><key>CFBundleVersion</key><string>42</string><key>ShiftBoxHelperRelease</key><string>v1.4.0-rc.2</string><key>ShiftBoxSourceRevision</key><string>` + strings.Repeat("a", 40) + `</string><key>ShiftBoxHelperProtocol</key><integer>1</integer><key>LSMinimumSystemVersion</key><string>13.0</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0600); err != nil {
		t.Fatal(err)
	}
	compile := exec.CommandContext(t.Context(), "/usr/bin/clang", "-mmacosx-version-min=13.0", "-x", "c", "-", "-o", filepath.Join(contents, "MacOS", executable))
	compile.Stdin = strings.NewReader("int main(void){return 0;}")
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile fixture: %v %s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), "/usr/bin/codesign", "--force", "--sign", "-", app).CombinedOutput(); err != nil {
		t.Fatalf("sign fixture: %v %s", err, out)
	}
	return helperrelease.Package{Release: "v1.4.0-rc.2", Build: 42, Protocol: 1, Architectures: []string{runtime.GOARCH}, MinimumMacOS: "13.0", SourceRevision: strings.Repeat("a", 40), SizeBytes: 100, SHA256: strings.Repeat("b", 64)}
}

// Use actual ad-hoc signatures, Info.plists, and Mach-O files. All offers use a
// matching download hash fixture so validation must inspect the app itself.
func TestVerifyMacUpdateBundle(t *testing.T) {
	for _, tc := range []string{"valid", "wrong ID", "wrong executable", "different name", "different build", "different arch", "different OS", "different protocol", "different source", "damaged seal", "symlink executable"} {
		t.Run(tc, func(t *testing.T) {
			id, executable, name := "com.shiftbox.local-helper", "shiftbox-helper", macHelperAppName
			switch tc {
			case "wrong ID":
				id = "com.example.other"
			case "wrong executable":
				executable = "other"
			case "different name":
				name = "Different.app"
			}
			app := filepath.Join(t.TempDir(), name)
			p := macBundleFixture(t, app, id, executable)
			switch tc {
			case "different build":
				p.Build++
			case "different arch":
				p.Architectures = []string{"amd64", "arm64"}
			case "different OS":
				p.MinimumMacOS = "14.0"
			case "different protocol":
				p.Protocol++
			case "different source":
				p.SourceRevision = strings.Repeat("c", 40)
			case "damaged seal":
				if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink executable":
				binary := filepath.Join(app, "Contents", "MacOS", executable)
				copy := filepath.Join(t.TempDir(), executable)
				if err := os.Rename(binary, copy); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(copy, binary); err != nil {
					t.Fatal(err)
				}
			}
			err := verifyMacUpdateBundle(t.Context(), app, p)
			if (err == nil) != (tc == "valid") {
				t.Errorf("verifyMacUpdateBundle(%s) = %v", tc, err)
			}
		})
	}
}

// A failed attachment cannot produce a candidate. Every successful attachment
// must be detached, including when a distinct staged copy fails verification.
func TestStageMacUpdateCleanup(t *testing.T) {
	for _, tc := range []string{"valid", "attach failure", "wrong mounted path", "bad copied bundle", "detach failure", "public staging"} {
		t.Run(tc, func(t *testing.T) {
			stage := t.TempDir()
			if err := os.Chmod(stage, 0700); err != nil {
				t.Fatal(err)
			}
			if tc == "public staging" {
				if err := os.Chmod(stage, 0755); err != nil {
					t.Fatal(err)
				}
			}
			attachments, detaches, verified := 0, 0, 0
			ops := macUpdateBundleOps{
				attach: func(_ context.Context, _, mount string) error {
					attachments++
					if tc == "attach failure" {
						return errors.New("attach failed")
					}
					name := macHelperAppName
					if tc == "wrong mounted path" {
						name = "Elsewhere.app"
					}
					return os.Mkdir(filepath.Join(mount, name), 0700)
				},
				detach: func(context.Context, string) error {
					detaches++
					if tc == "detach failure" {
						return errors.New("busy")
					}
					return nil
				},
				copy: func(_ context.Context, _, dst string) error { return os.Mkdir(dst, 0700) },
				verify: func(_ context.Context, app string, _ helperrelease.Package) error {
					verified++
					if _, err := os.Stat(app); err != nil {
						return err
					}
					if tc == "bad copied bundle" && verified == 2 {
						return errors.New("copy damaged")
					}
					return nil
				},
			}
			path, err := ops.stage(t.Context(), "test.dmg", stage, helperrelease.Package{})
			if tc == "valid" {
				if err != nil || path != filepath.Join(stage, macHelperAppName) || verified != 2 {
					t.Fatalf("stage = %q, %v; verifications=%d", path, err, verified)
				}
			} else if err == nil || path != "" {
				t.Fatalf("stage = %q, %v; want failure", path, err)
			}
			if tc == "public staging" && attachments != 0 {
				t.Error("mounted into public staging")
			}
			if tc != "attach failure" && detaches != attachments {
				t.Errorf("attachments=%d detaches=%d", attachments, detaches)
			}
			if tc != "valid" && tc != "detach failure" {
				entries, err := os.ReadDir(stage)
				if err != nil || len(entries) != 0 {
					t.Errorf("remaining entries = %v, %v", entries, err)
				}
			}
		})
	}
}

// Release qualification supplies a finished native DMG and its sibling
// descriptor. Exercise the same mount, verification, copy and detach as one click.
func TestStagePackagedMacUpdate(t *testing.T) {
	image := os.Getenv("SHIFTBOX_TEST_MAC_UPDATE_IMAGE")
	if image == "" {
		t.Skip("set SHIFTBOX_TEST_MAC_UPDATE_IMAGE to a packaged helper DMG")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(image), "macos-helper-release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var offer helperrelease.Package
	if err := json.Unmarshal(data, &offer); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := stageMacUpdate(t.Context(), image, dir, offer)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyMacUpdateBundle(t.Context(), path, offer); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != macHelperAppName {
		t.Fatalf("staging remains = %v, %v", entries, err)
	}
}
