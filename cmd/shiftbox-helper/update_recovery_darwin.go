//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/helperrelease"
	"golang.org/x/sys/unix"
)

// update.json is the incumbent's write-ahead record. Bundle directory identities
// survive an exchange even if power fails before the next phase can be written.
type macBundleID struct {
	Device int32
	Inode  uint64
}

type macUpdateRecord struct {
	Phase                         string
	Original, Destination, Staged string
	OldID, NewID                  macBundleID
	Old                           helperSelection
	Offer                         helperrelease.Package
	Challenge                     string
	OldBlock                      []byte
}

type macUpdateOps struct {
	assess  func(context.Context, string) error
	verify  func(context.Context, string, helperrelease.Package) error
	handoff func(context.Context, macUpdateRecord, helperSession) error
	start   func(context.Context, string) error
	ready   func(context.Context, macUpdateRecord) error
	stop    func(context.Context) error
	retire  func(slot string) error
}

type macUpdateTxn struct {
	dir   string
	paths sshConfigPaths
	r     macUpdateRecord
	ops   macUpdateOps
}

func macUpdateExecutable(app string) string {
	return filepath.Join(app, "Contents", "MacOS", "shiftbox-helper")
}
func macUpdateApp(exe string) string { return filepath.Dir(filepath.Dir(filepath.Dir(exe))) }

func macBundleIdentity(path string) (macBundleID, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return macBundleID{}, err
	}
	if !info.IsDir() {
		return macBundleID{}, errors.New("expected a helper app directory")
	}
	st := info.Sys().(*syscall.Stat_t)
	return macBundleID{st.Dev, st.Ino}, nil
}

func newMacUpdateRecord(paths sshConfigPaths, old, dest, stage string, offer helperrelease.Package, sel helperSelection) (macUpdateRecord, error) {
	r := macUpdateRecord{Phase: "prepared", Original: old, Destination: dest, Staged: stage, Offer: offer, Old: sel, Challenge: uuid.NewString()}
	var err error
	if r.OldID, err = macBundleIdentity(old); err != nil {
		return r, err
	}
	if r.NewID, err = macBundleIdentity(stage); err != nil {
		return r, err
	}
	contents, _, err := readSSHUserConfig(paths.ConfigFile)
	if err != nil {
		return r, err
	}
	_, r.OldBlock, err = splitSSHManagedBlock(contents)
	if err != nil {
		return r, err
	}
	return r, r.validate()
}

func (r macUpdateRecord) nextSelection() helperSelection {
	next := r.Old
	next.Generation = max(next.Generation, 1)
	next.KeychainSlot = "update-" + r.Challenge
	return next
}

func (r macUpdateRecord) validate() error {
	for _, path := range []string{r.Original, r.Destination, r.Staged} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != macHelperAppName {
			return errors.New("unexpected helper update path")
		}
	}
	stageDir := filepath.Dir(r.Staged)
	if !strings.HasPrefix(filepath.Base(stageDir), ".shiftbox-update-") || filepath.Dir(stageDir) != filepath.Dir(r.Destination) || r.Original == r.Staged || r.OldID.Inode == 0 || r.NewID.Inode == 0 || r.OldID == r.NewID {
		return errors.New("invalid helper update staging directory")
	}
	info, err := os.Lstat(stageDir)
	if err != nil && !(errors.Is(err, os.ErrNotExist) && r.terminal()) {
		return err
	}
	if info != nil && (!info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid())) {
		return errors.New("helper update staging must be private to this user")
	}
	if _, err := uuid.Parse(r.Challenge); err != nil {
		return errors.New("invalid helper update challenge")
	}
	if err := r.nextSelection().validate(); err != nil {
		return err
	}
	if r.Old.KeychainSlot == "" || r.Old.KeychainSlot == r.nextSelection().KeychainSlot {
		return errors.New("invalid incumbent pairing slot")
	}
	switch r.Phase {
	case "prepared", "exchange", "awaiting", "rollback", "restored", "confirmed":
	default:
		return errors.New("unknown helper update phase")
	}
	return r.Offer.Validate()
}

func readMacUpdateRecord(dir string) (macUpdateRecord, error) {
	var r macUpdateRecord
	path := filepath.Join(dir, "update.json")
	info, err := os.Lstat(path)
	if err != nil {
		return r, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return r, errors.New("helper update journal must be private to this user")
	}
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	if err := readHelperResponse(f, &r, 2<<20); err != nil {
		return r, err
	}
	if err := r.validate(); err != nil {
		return r, fmt.Errorf("invalid helper update record: %v", err)
	}
	return r, nil
}

func (tx *macUpdateTxn) record(phase string) error {
	tx.r.Phase = phase
	return writeHelperState(filepath.Join(tx.dir, "update.json"), tx.r)
}

// Only the two app directories named in the record move. Never remove or
// replace a destination that appeared after authorization.
func (tx *macUpdateTxn) publishCandidate() error {
	r := tx.r
	if id, err := macBundleIdentity(r.Staged); err != nil || id != r.NewID {
		return errors.New("the staged helper changed")
	}
	if id, err := macBundleIdentity(r.Original); err != nil || id != r.OldID {
		return errors.New("the installed helper changed")
	}
	flag := uint32(unix.RENAME_SWAP)
	if r.Destination != r.Original {
		flag = unix.RENAME_EXCL
	}
	return renameMacUpdateBundle(r.Staged, r.Destination, flag)
}

func renameMacUpdateBundle(from, to string, flag uint32) error {
	if err := unix.RenamexNp(from, to, flag); err != nil {
		return err
	}
	for _, path := range []string{filepath.Dir(from), filepath.Dir(to)} {
		dir, err := os.Open(path)
		if err != nil {
			return err
		}
		if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
			return err
		}
	}
	return nil
}

func (r macUpdateRecord) candidateBlock() []byte {
	old := []byte("    ProxyCommand exec " + sshShellArgument(macUpdateExecutable(r.Original)) + " proxy ")
	next := []byte("    ProxyCommand exec " + sshShellArgument(macUpdateExecutable(r.Destination)) + " proxy ")
	return bytes.ReplaceAll(r.OldBlock, old, next)
}

func (tx *macUpdateTxn) execute(ctx context.Context, session helperSession) error {
	if err := tx.install(ctx, session); err != nil {
		// A cancelled install still needs its independent rollback deadline.
		rollback, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return errors.Join(err, tx.rollback(rollback, err))
	}
	return tx.cleanup(true)
}

func (tx *macUpdateTxn) install(ctx context.Context, s helperSession) error {
	r := tx.r
	if err := tx.ops.verify(ctx, r.Staged, r.Offer); err != nil {
		return err
	}
	if err := tx.record("exchange"); err != nil {
		return err
	}
	if err := tx.publishCandidate(); err != nil {
		return err
	}
	if err := tx.ops.verify(ctx, r.Destination, r.Offer); err != nil {
		return err
	}
	if err := tx.ops.assess(ctx, r.Destination); err != nil {
		return err
	}
	if err := tx.ops.handoff(ctx, r, s); err != nil {
		return err
	}
	if r.Original != r.Destination {
		if err := restoreMacSSHBlock(tx.paths, r.candidateBlock()); err != nil {
			return err
		}
	}
	if err := saveHelperSelection(tx.dir, r.nextSelection()); err != nil {
		return err
	}
	if err := tx.record("awaiting"); err != nil {
		return err
	}
	if err := tx.ops.start(ctx, r.Destination); err != nil {
		return fmt.Errorf("start updated helper: %w", err)
	}
	if err := tx.ops.ready(ctx, r); err != nil {
		return fmt.Errorf("updated helper did not become ready: %w", err)
	}
	return tx.record("confirmed")
}

func (r macUpdateRecord) terminal() bool { return r.Phase == "restored" || r.Phase == "confirmed" }

func (tx *macUpdateTxn) recover(ctx context.Context) error {
	if tx.r.terminal() {
		return tx.cleanup(tx.r.Phase == "confirmed")
	}
	return tx.rollback(ctx, errors.New("the previous helper update was interrupted"))
}

func (tx *macUpdateTxn) rollback(ctx context.Context, reason error) error {
	r := tx.r
	stopCandidate := r.Phase == "awaiting" || r.Phase == "rollback"
	if err := tx.record("rollback"); err != nil {
		return err
	}
	if stopCandidate && tx.ops.stop != nil {
		if err := tx.ops.stop(ctx); err != nil {
			return err
		}
	}
	dest, err := macBundleIdentity(r.Destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	switch {
	case dest == r.NewID:
		flag := uint32(unix.RENAME_EXCL)
		if r.Destination == r.Original {
			if backup, e := macBundleIdentity(r.Staged); e != nil || backup != r.OldID {
				return errors.New("the working helper backup is unavailable")
			}
			flag = unix.RENAME_SWAP
		}
		if err := renameMacUpdateBundle(r.Destination, r.Staged, flag); err != nil {
			return err
		}
	case r.Destination == r.Original && dest != r.OldID:
		return errors.New("the installed helper changed during rollback")
	}
	if old, err := macBundleIdentity(r.Original); err != nil || old != r.OldID {
		return errors.New("the working helper is unavailable")
	}
	if r.Old.Generation == 0 {
		if err := removeMacState(tx.dir, "selection.json"); err != nil {
			return err
		}
	} else if err := saveHelperSelection(tx.dir, r.Old); err != nil {
		return err
	}
	if err := restoreMacSSHBlock(tx.paths, r.OldBlock); err != nil {
		return err
	}
	failure := macUpdateFailure{Bundle: r.OldID, Intent: macUpdateIntent{r.Old, r.Offer},
		Message: "Update failed. " + reason.Error() + ". Choose Retry Update to try again."}
	if err := writeHelperState(filepath.Join(tx.dir, "update-retry.json"), failure); err != nil {
		return err
	}
	if err := tx.ops.start(ctx, r.Original); err != nil {
		return fmt.Errorf("restart the working helper: %w", err)
	}
	if err := tx.record("restored"); err != nil {
		return err
	}
	return tx.cleanup(false)
}

func removeMacState(dir, name string) error {
	err := os.Remove(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (tx *macUpdateTxn) cleanup(success bool) error {
	r := tx.r
	id := r.NewID
	slot := r.nextSelection().KeychainSlot
	if success {
		if got, err := macBundleIdentity(r.Destination); err != nil || got != r.NewID {
			return errors.New("the confirmed helper is missing")
		}
		id = r.OldID
		slot = r.Old.KeychainSlot
		if err := removeMacState(tx.dir, "update-retry.json"); err != nil {
			return err
		}
	}
	if tx.ops.retire != nil {
		// A candidate's private ACL can deny the incumbent's cleanup. An
		// unselected item is inert; never request broader Keychain access.
		_ = tx.ops.retire(slot)
	}
	if err := removeMacState(tx.dir, "update-ready.json"); err != nil {
		return err
	}
	// Only discard a bundle whose directory identity still matches the backup.
	if staged, err := macBundleIdentity(r.Staged); err == nil && staged == id {
		if err := os.RemoveAll(r.Staged); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Dir(r.Staged))
	return removeMacState(tx.dir, "update.json")
}

type macUpdateFailure struct {
	Bundle  macBundleID
	Intent  macUpdateIntent
	Message string
}

func readMacUpdateFailure(dir string) macUpdateFailure {
	file, err := os.Open(filepath.Join(dir, "update-retry.json"))
	if err != nil {
		return macUpdateFailure{}
	}
	defer file.Close()
	var failure macUpdateFailure
	// Older records were bare strings with no way to identify the failed offer.
	if err := readHelperResponse(file, &failure, 8192); err != nil {
		return macUpdateFailure{}
	}
	return failure
}

func (h *macHelper) restoreMacUpdateRetry() {
	failure := readMacUpdateFailure(h.dataDir)
	if failure.Message == "" {
		return
	}
	installed, err := macBundleIdentity(macUpdateApp(h.paths.HelperExecutable))
	if err != nil || installed != failure.Bundle {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.updateIntent.Selection.Origin == "" {
		h.updateIntent, h.updateStatus, h.updateRetry = failure.Intent, failure.Message, true
	}
}

type macUpdateReady struct {
	Challenge, Executable string
	Build, PID            int
}

func (ready macUpdateReady) matches(r macUpdateRecord) bool {
	return ready.PID > 1 && ready.Challenge == r.Challenge && ready.Build == r.Offer.Build && ready.Executable == macUpdateExecutable(r.Destination)
}
