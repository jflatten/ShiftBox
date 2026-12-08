//go:build darwin && cgo

package main

import (
	"context"
	"debug/macho"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
	"golang.org/x/sys/unix"
)

type macUpdateBundleOps struct {
	attach func(context.Context, string, string) error
	detach func(context.Context, string) error
	copy   func(context.Context, string, string) error
	verify func(context.Context, string, helperrelease.Package) error
}

// The caller has verified the downloaded image's length and SHA-256 against its
// clicked offer and owns the private destination on the intended install volume.
func stageMacUpdate(ctx context.Context, image, stageDir string, offer helperrelease.Package) (string, error) {
	ops := macUpdateBundleOps{
		attach: func(ctx context.Context, image, mount string) error {
			return runMacBundleTool(ctx, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-noautoopen", "-mountpoint", mount, image)
		},
		detach: func(ctx context.Context, mount string) error {
			if err := runMacBundleTool(ctx, "/usr/bin/hdiutil", "detach", mount); err != nil {
				return runMacBundleTool(ctx, "/usr/bin/hdiutil", "detach", "-force", mount)
			}
			return nil
		},
		copy: func(ctx context.Context, src, dst string) error {
			return runMacBundleTool(ctx, "/usr/bin/ditto", "--rsrc", "--extattr", "--qtn", src, dst)
		},
		verify: verifyMacUpdateBundle,
	}
	return ops.stage(ctx, image, stageDir, offer)
}

func runMacBundleTool(ctx context.Context, name string, args ...string) error {
	if output, err := exec.CommandContext(ctx, name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w (%s)", filepath.Base(name), err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (ops macUpdateBundleOps) stage(ctx context.Context, image, stageDir string, offer helperrelease.Package) (string, error) {
	var dir unix.Stat_t
	if err := unix.Lstat(stageDir, &dir); err != nil {
		return "", err
	}
	if !filepath.IsAbs(stageDir) || dir.Mode&unix.S_IFMT != unix.S_IFDIR || dir.Mode&0077 != 0 || int(dir.Uid) != os.Getuid() {
		return "", errors.New("the update staging directory must be private to this Mac account")
	}
	work, err := os.MkdirTemp(stageDir, ".verify-")
	if err != nil {
		return "", err
	}
	mounted := false
	defer func() {
		if !mounted {
			os.RemoveAll(work)
		}
	}()
	mount := filepath.Join(work, "mounted")
	if err := os.Mkdir(mount, 0700); err != nil {
		return "", err
	}
	if err := ops.attach(ctx, image, mount); err != nil {
		return "", err
	}
	mounted = true
	src, dst := filepath.Join(mount, macHelperAppName), filepath.Join(work, macHelperAppName)
	err = ops.verify(ctx, src, offer)
	if err == nil {
		err = ops.copy(ctx, src, dst)
	}
	if err == nil {
		err = ops.verify(ctx, dst, offer)
	}
	// A canceled menu click must still unmount the private disk image.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	detachErr := ops.detach(cleanup, mount)
	cancel()
	if detachErr != nil {
		return "", errors.Join(err, fmt.Errorf("detach verified update disk image: %w", detachErr))
	}
	mounted = false
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dest := filepath.Join(stageDir, macHelperAppName)
	if err := unix.RenamexNp(dst, dest, unix.RENAME_EXCL); err != nil {
		return "", err
	}
	return dest, nil
}

func verifyMacUpdateBundle(ctx context.Context, bundle string, offer helperrelease.Package) error {
	if err := offer.Validate(); err != nil {
		return err
	}
	_, _, _, osVersion := installedMacHelperRelease()
	if !offer.Supports(runtime.GOARCH, osVersion) {
		return errors.New("this update does not support this Mac")
	}
	if filepath.Base(bundle) != macHelperAppName {
		return errors.New("unexpected macOS update bundle name")
	}
	// Our signed helper is self-contained. A link or special file would let a
	// payload navigate outside the mounted bundle while it is copied.
	if err := filepath.WalkDir(bundle, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return errors.New("unexpected linked or special file in the update")
		}
		return ctx.Err()
	}); err != nil {
		return err
	}
	if err := macVerifySignature(ctx, bundle, macPublisherTeamID, offer.Architectures...); err != nil {
		return err
	}

	info := filepath.Join(bundle, "Contents", "Info.plist")
	stat, err := os.Stat(info)
	if err != nil {
		return err
	}
	if stat.Size() > 1<<20 {
		return errors.New("unexpected size for helper bundle properties")
	}
	data, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", info).Output()
	if err != nil {
		return fmt.Errorf("read signed helper properties: %w", err)
	}
	var props struct {
		CFBundleIdentifier, CFBundleExecutable, CFBundlePackageType, CFBundleVersion, LSMinimumSystemVersion string
		ShiftBoxHelperRelease, ShiftBoxSourceRevision                                                        string
		ShiftBoxHelperProtocol                                                                               int
	}
	if err := json.Unmarshal(data, &props); err != nil {
		return err
	}
	if props.CFBundleIdentifier != "com.shiftbox.local-helper" || props.CFBundleExecutable != "shiftbox-helper" || props.CFBundlePackageType != "APPL" ||
		props.CFBundleVersion != strconv.Itoa(offer.Build) || props.ShiftBoxHelperRelease != offer.Release || props.ShiftBoxHelperProtocol != offer.Protocol ||
		props.LSMinimumSystemVersion != offer.MinimumMacOS || (offer.SourceRevision != "" && props.ShiftBoxSourceRevision != offer.SourceRevision) {
		return errors.New("the signed app identity does not match the selected update")
	}
	executable := filepath.Join(bundle, "Contents", "MacOS", "shiftbox-helper")
	file, err := os.Stat(executable)
	if err != nil {
		return err
	}
	if !file.Mode().IsRegular() || file.Mode().Perm()&0111 == 0 {
		return errors.New("missing executable in helper update")
	}
	architectures, err := macUpdateSlices(executable, offer.MinimumMacOS)
	if err != nil {
		return err
	}
	expected := slices.Clone(offer.Architectures)
	slices.Sort(expected)
	slices.Sort(architectures)
	if !slices.Equal(architectures, expected) {
		return errors.New("helper executable slices differ from the selected update")
	}
	return nil
}

// Packaging pins the Apple team into the executable before signing. Neither
// the controller offer nor the downloaded bundle can select its own publisher.
var macPublisherTeamID string

var macTeamIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)

func macSignatureRequirement(team string) (string, error) {
	const identifier = `=identifier "com.shiftbox.local-helper"`
	if team == "" {
		return identifier, nil
	}
	if !macTeamIDPattern.MatchString(team) {
		return "", errors.New("invalid Developer ID team in the helper build")
	}
	// Apple's Developer ID issuer and Application certificate extensions (TN3127).
	return identifier + ` and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists` +
		` and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "` + team + `"`, nil
}

func macVerifySignature(ctx context.Context, app, team string, architectures ...string) error {
	requirement, err := macSignatureRequirement(team)
	if err != nil {
		return err
	}
	if err := runMacBundleTool(ctx, "/usr/bin/codesign", "--verify", "--all-architectures", "--deep", "--strict", "-R", requirement, app); err != nil {
		return err
	}
	if team != "" {
		return nil
	}

	// Local test fixtures and the original pre-menu installation used ad-hoc
	// signing. The publisher-signed updater never selects this path for a candidate.
	if len(architectures) == 0 {
		architectures = []string{runtime.GOARCH}
	}
	for _, arch := range architectures {
		if arch == "amd64" {
			arch = "x86_64"
		}
		output, err := exec.CommandContext(ctx, "/usr/bin/codesign", "-dvv", "--arch", arch, app).CombinedOutput()
		if err != nil || !slices.Contains(strings.Split(string(output), "\n"), "Signature=adhoc") {
			return errors.New("the helper requires an intact ad-hoc signature for each selected slice")
		}
	}
	return nil
}

func macUpdateSlices(executable, minimum string) ([]string, error) {
	universal, err := macho.OpenFat(executable)
	var files []*macho.File
	switch {
	case err == nil:
		defer universal.Close()
		for _, arch := range universal.Arches {
			files = append(files, arch.File)
		}
	case errors.Is(err, macho.ErrNotFat):
		file, err := macho.Open(executable)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		files = []*macho.File{file}
	default:
		return nil, err
	}
	var architectures []string
	for _, file := range files {
		if file.Type != macho.TypeExec {
			return nil, errors.New("helper Mach-O is not an executable")
		}
		switch file.Cpu {
		case macho.CpuArm64:
			architectures = append(architectures, "arm64")
		case macho.CpuAmd64:
			architectures = append(architectures, "amd64")
		default:
			return nil, errors.New("unsupported helper Mach-O architecture")
		}
		var target string
		for _, load := range file.Loads {
			raw := load.Raw()
			// LC_BUILD_VERSION records platform (1 = macOS) and minos, encoded
			// as major:16/minor:8/patch:8 in the slice's byte order.
			if len(raw) >= 24 && file.ByteOrder.Uint32(raw) == 0x32 && file.ByteOrder.Uint32(raw[8:]) == 1 {
				version := file.ByteOrder.Uint32(raw[12:])
				target = fmt.Sprintf("%d.%d", version>>16, (version>>8)&255)
				if patch := version & 255; patch != 0 {
					target += fmt.Sprintf(".%d", patch)
				}
				break
			}
		}
		if target != minimum {
			return nil, errors.New("the executable's minimum macOS differs from the selected update")
		}
	}
	return architectures, nil
}
