//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

type updateTestFixture struct {
	txn     macUpdateTxn
	slots   switchTestSlots
	session helperSession
	starts  []string
}

func newUpdateTestFixture(t *testing.T) *updateTestFixture {
	t.Helper()
	f := newMacSwitchFixture(t)
	appRoot := t.TempDir()
	old := filepath.Join(appRoot, macHelperAppName)
	stage, err := os.MkdirTemp(appRoot, ".shiftbox-update-")
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(stage, macHelperAppName)
	for app, contents := range map[string]string{old: "working", next: "candidate"} {
		exe := macUpdateExecutable(app)
		if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	f.paths.HelperExecutable = macUpdateExecutable(old)
	if err := reconcileSSHConfig(f.paths, f.old.Origin, f.old.AccountID, f.eligible); err != nil {
		t.Fatal(err)
	}
	offer := helperrelease.Package{Release: "new", Build: 3, Protocol: 1, Architectures: []string{"arm64"}, MinimumMacOS: "13.0", SizeBytes: 1, SHA256: strings.Repeat("a", 64)}
	rec, err := newMacUpdateRecord(f.paths, old, old, next, offer, f.old)
	if err != nil {
		t.Fatal(err)
	}
	u := &updateTestFixture{txn: macUpdateTxn{dir: f.dir, paths: f.paths, r: rec}, slots: f.slots, session: f.slots[f.old.KeychainSlot]}
	u.txn.ops = macUpdateOps{
		retire: u.slots.Remove,
		assess: func(context.Context, string) error { return nil },
		verify: func(context.Context, string, helperrelease.Package) error { return nil },
		handoff: func(_ context.Context, r macUpdateRecord, s helperSession) error {
			return u.slots.Save(r.nextSelection().KeychainSlot, s)
		},
		start: func(_ context.Context, app string) error { u.starts = append(u.starts, app); return nil },
		ready: func(context.Context, macUpdateRecord) error { return nil },
	}
	return u
}

func (u *updateTestFixture) assertWorking(t *testing.T) {
	t.Helper()
	r := u.txn.r
	got, err := os.ReadFile(macUpdateExecutable(r.Original))
	if err != nil || string(got) != "working" {
		t.Fatalf("old installed app %q, %v", got, err)
	}
	sel, err := committedMacSelection(u.txn.dir)
	if err != nil || sel != r.Old || u.slots[sel.KeychainSlot] != u.session {
		t.Fatalf("rollback pairing %+v %v", sel, err)
	}
	if got := readSSHConfigFixture(t, u.txn.paths.ConfigFile); !strings.Contains(got, macUpdateExecutable(r.Original)) || !strings.Contains(got, "Host personal") {
		t.Fatalf("restored aliases %q", got)
	}
	if len(u.starts) == 0 || u.starts[len(u.starts)-1] != r.Original || !strings.Contains(readMacUpdateFailure(u.txn.dir).Message, "Retry Update") {
		t.Fatalf("rollback registration %v or missing Retry Update action", u.starts)
	}
}

// A crash on either side of the atomic exchange must recover the actual bundles,
// even when the phase on disk still describes the original placement.
func TestMacUpdateInterruptedPhases(t *testing.T) {
	for _, stage := range []string{"prepared", "exchange-before", "exchange-after", "awaiting", "confirmed"} {
		t.Run(stage, func(t *testing.T) {
			u := newUpdateTestFixture(t)
			tx := &u.txn
			phase := stage
			if strings.HasPrefix(phase, "exchange-") {
				phase = "exchange"
			}
			if err := tx.record(phase); err != nil {
				t.Fatal(err)
			}
			if stage == "exchange-after" || stage == "awaiting" || stage == "confirmed" {
				if err := tx.publishCandidate(); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "awaiting" || stage == "confirmed" {
				u.slots[tx.r.nextSelection().KeychainSlot] = u.session
				if err := saveHelperSelection(tx.dir, tx.r.nextSelection()); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(filepath.Join(tx.dir, "update.json"))
			if err != nil || bytes.Contains(data, []byte(u.session.Credential)) {
				t.Fatalf("journal must be readable and secret-free: %v", err)
			}
			tx.r, err = readMacUpdateRecord(tx.dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if stage == "confirmed" {
				sel, _ := committedMacSelection(tx.dir)
				got, _ := os.ReadFile(macUpdateExecutable(tx.r.Destination))
				if sel != tx.r.nextSelection() || string(got) != "candidate" || readMacUpdateFailure(tx.dir).Message != "" {
					t.Fatal("committed successor did not survive restart")
				}
			} else {
				u.assertWorking(t)
			}
		})
	}
}

// Failures at the launch policy, Keychain readback, service start or readiness
// boundary restore the working app and permit an explicit retry.
func TestMacUpdateFailureRollback(t *testing.T) {
	for _, failure := range []string{"launch-policy", "keychain-read-denied", "runner-start", "readiness-timeout"} {
		t.Run(failure, func(t *testing.T) {
			u := newUpdateTestFixture(t)
			denied := errors.New(failure)
			switch failure {
			case "launch-policy":
				u.txn.ops.assess = func(context.Context, string) error { return denied }
				u.txn.ops.handoff = func(context.Context, macUpdateRecord, helperSession) error {
					t.Fatal("unapproved app received a credential")
					return nil
				}
			case "keychain-read-denied":
				u.txn.ops.handoff = func(context.Context, macUpdateRecord, helperSession) error { return denied }
			case "runner-start":
				first := true
				u.txn.ops.start = func(_ context.Context, app string) error {
					u.starts = append(u.starts, app)
					if first {
						first = false
						return denied
					}
					return nil
				}
			case "readiness-timeout":
				u.txn.ops.ready = func(context.Context, macUpdateRecord) error { return context.DeadlineExceeded }
			}
			if err := u.txn.execute(t.Context(), u.session); err == nil {
				t.Fatal("failed candidate committed")
			}
			u.assertWorking(t)
		})
	}
}

// A stale observation, wrong build or unrelated executable cannot commit an update.
func TestMacUpdateReadinessBinding(t *testing.T) {
	u := newUpdateTestFixture(t)
	r := u.txn.r
	ready := macUpdateReady{Challenge: r.Challenge, Executable: macUpdateExecutable(r.Destination), Build: r.Offer.Build, PID: os.Getpid()}
	if !ready.matches(r) {
		t.Fatal("valid health evidence rejected")
	}
	for _, bad := range []macUpdateReady{{Challenge: "stale", Executable: ready.Executable, Build: ready.Build, PID: ready.PID}, {Challenge: ready.Challenge, Executable: "/unrelated", Build: ready.Build, PID: ready.PID}, {Challenge: ready.Challenge, Executable: ready.Executable, Build: ready.Build - 1, PID: ready.PID}} {
		if bad.matches(r) {
			t.Fatalf("accepted invalid candidate readiness: %+v", bad)
		}
	}
}

// A fresh menu must reach AppKit while the worker retains exclusive admission.
// Conversely, a proxy after an interrupted cutover cannot use half-committed state.
func TestMacCandidateStartupUnderAdmission(t *testing.T) {
	u := newUpdateTestFixture(t)
	gate, err := lockMacAdmission(t.Context(), u.txn.dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	err = recoverMacSwitch(ctx, u.txn.dir, u.txn.paths, u.slots, time.Now)
	gate.close()
	if err != nil {
		t.Fatalf("no-journal candidate startup blocked on incumbent: %v", err)
	}
	if err := u.txn.record("exchange"); err != nil {
		t.Fatal(err)
	}
	old := u.txn.r.Old
	_, _, release, err := claimMacAccess(t.Context(), u.txn.dir, u.txn.paths.HelperExecutable, old.Origin, old.AccountID, nil)
	if err == nil {
		release()
		t.Fatal("orphaned transaction admitted a new proxy")
	}
}

// After relocation, a failed health check restores the working shared installation,
// removes the rejected user copy, and retains all personal OpenSSH configuration.
func TestMacUpdateRelocationRollback(t *testing.T) {
	u := newUpdateTestFixture(t)
	r := &u.txn.r
	parent := t.TempDir()
	r.Destination = filepath.Join(parent, macHelperAppName)
	stage, err := os.MkdirTemp(parent, ".shiftbox-update-")
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(stage, macHelperAppName)
	if err := os.Rename(r.Staged, next); err != nil {
		t.Fatal(err)
	}
	r.Staged = next
	u.txn.ops.ready = func(context.Context, macUpdateRecord) error {
		contents := readSSHConfigFixture(t, u.txn.paths.ConfigFile)
		if !strings.Contains(contents, macUpdateExecutable(r.Destination)) || strings.Contains(contents, macUpdateExecutable(r.Original)) {
			t.Fatalf("relocation did not install new alias path: %q", contents)
		}
		return errors.New("restart failed")
	}
	if err := u.txn.execute(t.Context(), u.session); err == nil {
		t.Fatal("failed user install committed")
	}
	u.assertWorking(t)
	if _, err := os.Lstat(r.Destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected relocated app remains: %v", err)
	}
}

// The journal owns both copies once the worker records its preparation, even
// if its acknowledgement never reaches the original process.
func TestMacUpdateStagingSurvivesLostAcknowledgement(t *testing.T) {
	fixture := newUpdateTestFixture(t)
	tx := &fixture.txn
	if err := tx.record("prepared"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(tx.r.Staged)
	cleanupUnclaimedMacStage(tx.dir, dir)
	if _, err := os.Stat(tx.r.Staged); err != nil {
		t.Fatalf("journal lost its staged bundle: %v", err)
	}
	spare, err := os.MkdirTemp(filepath.Dir(dir), ".shiftbox-update-")
	if err != nil {
		t.Fatal(err)
	}
	cleanupUnclaimedMacStage(tx.dir, spare)
	if _, err := os.Stat(spare); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unused stage was not removed: %v", err)
	}
}

// Only a locally healthy successor becomes the selected pairing. Retirement
// removes the previous item and backup after readiness, without contacting the controller.
func TestMacUpdateOfflineSuccess(t *testing.T) {
	u := newUpdateTestFixture(t)
	old := u.txn.r.Old
	u.txn.ops.ready = func(context.Context, macUpdateRecord) error {
		if _, ok := u.slots[old.KeychainSlot]; !ok {
			t.Fatal("incumbent credential retired before readiness")
		}
		contents, err := os.ReadFile(macUpdateExecutable(u.txn.r.Staged))
		if err != nil || string(contents) != "working" {
			t.Fatalf("no rollback copy during readiness: %q %v", contents, err)
		}
		return nil
	}
	if err := u.txn.execute(t.Context(), u.session); err != nil {
		t.Fatal(err)
	}
	sel, err := committedMacSelection(u.txn.dir)
	if err != nil || sel != u.txn.r.nextSelection() || u.slots[sel.KeychainSlot] != u.session {
		t.Fatalf("wrong committed selection %+v %v", sel, err)
	}
	if _, ok := u.slots[old.KeychainSlot]; ok {
		t.Fatal("old item retained after commit")
	}
	if _, err := os.Stat(u.txn.r.Staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup retained after commit: %v", err)
	}
}

// An interruption between removing the backup and removing the completed
// journal can finish cleanup without requiring an already removed stage.
func TestMacUpdateTerminalCleanup(t *testing.T) {
	for _, phase := range []string{"confirmed", "restored"} {
		t.Run(phase, func(t *testing.T) {
			u := newUpdateTestFixture(t)
			if phase == "confirmed" {
				if err := u.txn.publishCandidate(); err != nil {
					t.Fatal(err)
				}
				if err := saveHelperSelection(u.txn.dir, u.txn.r.nextSelection()); err != nil {
					t.Fatal(err)
				}
			}
			if err := u.txn.record(phase); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Dir(u.txn.r.Staged)); err != nil {
				t.Fatal(err)
			}
			var err error
			u.txn.r, err = readMacUpdateRecord(u.txn.dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := u.txn.recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(u.txn.dir, "update.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("completed journal still present: %v", err)
			}
		})
	}
}

// Relaunch after rollback recovers Retry for that exact offer. A successor that
// starts before confirmation and a package upgrade must not resurrect the old failure.
func TestMacUpdateRestoreActionableRetry(t *testing.T) {
	u := newUpdateTestFixture(t)
	tx := &u.txn
	tx.ops.assess = func(context.Context, string) error { return errors.New("Gatekeeper rejected candidate") }
	if err := tx.execute(t.Context(), u.session); err == nil {
		t.Fatal("execute(rejected candidate) = nil, want a rollback")
	}
	h := macHelper{dataDir: tx.dir, paths: tx.paths, selected: tx.r.Old, releaseReport: helperReleaseReport{Offer: &tx.r.Offer}}
	h.restoreMacUpdateRetry()
	var state helperMenuObservation
	h.applyUpdateStatus(&state)
	if !state.RetryAvailable || !strings.Contains(state.UpdateStatus, "Gatekeeper rejected candidate") {
		t.Fatalf("restoreMacUpdateRetry(working incumbent) = %+v, want actionable rejection", state)
	}
	h.releaseReport = helperReleaseReport{Status: 200, Detail: "Helper is up to date"}
	h.applyUpdateStatus(&state)
	if state.RetryAvailable || state.UpdateStatus != h.releaseReport.Detail {
		t.Errorf("applyUpdateStatus(after install) = %q, retry %t; want up to date without retry", state.UpdateStatus, state.RetryAvailable)
	}
	// A PKG can install an intermediate build while an even newer offer remains.
	// A failure attached to the old app must not mark its replacement as failed.
	if err := os.Rename(tx.r.Original, tx.r.Original+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(tx.r.Original, 0700); err != nil {
		t.Fatal(err)
	}
	replaced := macHelper{dataDir: tx.dir, paths: tx.paths, selected: tx.r.Old, releaseReport: helperReleaseReport{Offer: &tx.r.Offer, Detail: "Update available"}}
	replaced.restoreMacUpdateRetry()
	replaced.applyUpdateStatus(&state)
	if state.RetryAvailable || !state.UpdateAvailable || state.UpdateStatus != "Update available" {
		t.Errorf("restoreMacUpdateRetry(replaced bundle) = %+v, want new offer without Retry", state)
	}
	// Pre-build-12 records do not identify a package or pairing. They cannot
	// establish that a corrected offer has failed on the newly installed build.
	if err := writeHelperState(filepath.Join(tx.dir, "update-retry.json"), "Old Gatekeeper rejection"); err != nil {
		t.Fatal(err)
	}
	legacy := macHelper{dataDir: tx.dir, paths: tx.paths, selected: tx.r.Old, releaseReport: helperReleaseReport{Offer: &tx.r.Offer, Detail: "Update available"}}
	legacy.restoreMacUpdateRetry()
	legacy.applyUpdateStatus(&state)
	if state.RetryAvailable || state.UpdateStatus != "Update available" || !state.UpdateAvailable {
		t.Errorf("restoreMacUpdateRetry(legacy record) = %+v, want available offer without obsolete failure", state)
	}
}
