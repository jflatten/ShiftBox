//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A queued update may complete only for the same signed-in selection and
// exact offer that the user accepted. Both protocol users count as live leases.
func TestMacUpdatePendingDecisions(t *testing.T) {
	selected := helperSelection{Generation: 3, Origin: "https://work.test", AccountID: "owner", KeychainSlot: "selected-slot"}
	p := downloadTestOffer("first image")
	intent := macUpdateIntent{Selection: selected, Package: p}
	for _, tc := range []struct {
		name, want       string
		active, relocate bool
	}{
		{"idle unchanged", "install", false, false},
		{"live SSH", "wait-connections", true, false},
		{"live Claude relocation", "wait-connections", true, true},
		{"last lease released", "install", false, true},
		{"build replaced while live", "superseded", true, false},
		{"same build digest replaced while live", "superseded", true, true},
		{"re-paired while live", "superseded", true, false},
		{"changed controller", "superseded", false, true},
		{"offline while pending", "wait-network", false, true},
		{"unauthorized", "pair", true, true},
		{"forbidden", "denied", true, true},
		{"identical offer after reconnect", "install", false, true},
		{"withdrawn offer", "superseded", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := selected
			offered := p
			report := helperReleaseReport{Status: http.StatusOK, Offer: &offered}
			switch tc.name {
			case "build replaced while live":
				offered.Build++
			case "same build digest replaced while live":
				offered.SHA256 = strings.Repeat("a", 64)
			case "re-paired while live":
				current.Generation++
			case "changed controller":
				current.Origin = "https://other.test"
			case "offline while pending":
				report = helperReleaseReport{Offline: true, Err: errors.New("controller unavailable")}
			case "unauthorized":
				report = helperReleaseReport{Status: http.StatusUnauthorized, Err: errSSHSignInRequired}
			case "forbidden":
				report = helperReleaseReport{Status: http.StatusForbidden, Err: errMacUpdateDenied}
			case "withdrawn offer":
				report.Offer = nil
			}
			if got := macUpdateDecision(intent, current, report, tc.active, tc.relocate); got != tc.want {
				t.Fatalf("pending decision = %q, want %q", got, tc.want)
			}
		})
	}
}

// Repeated menu clicks during the same transfer result in one authorized worker.
func TestMacUpdateDuplicateClicks(t *testing.T) {
	p := downloadTestOffer("same offer")
	selected := helperSelection{Generation: 2, Origin: "https://work.test", AccountID: "owner", KeychainSlot: "current-slot"}
	h := &macHelper{selected: selected, releaseReport: helperReleaseReport{Status: 200, Offer: &p}}
	for i := 0; i < 3; i++ {
		got, ok := h.beginMacUpdate()
		if i == 0 && (!ok || got.Selection != selected || got.Package.Build != p.Build || got.Package.SHA256 != p.SHA256) {
			t.Fatal("first click did not bind the current user and offer")
		}
		if i > 0 && ok {
			t.Fatal("duplicate click started another worker")
		}
	}
}

// The final install gate holds new proxies outside the decision while both
// SSH and Claude leases drain. An ordinary update never disconnects them.
func TestMacUpdateAdmissionWhileLastLeaseCloses(t *testing.T) {
	dir := macAccessTestDir(t)
	ssh, selected, releaseSSH, err := claimMacAccess(t.Context(), dir, "", "https://work.test", "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	claude, _, releaseClaude, err := claimMacAccess(t.Context(), dir, "", selected.Origin, selected.AccountID, &selected.Generation)
	if err != nil {
		releaseSSH()
		t.Fatal(err)
	}
	gate, err := lockMacAdmission(t.Context(), dir)
	if err != nil {
		releaseSSH()
		releaseClaude()
		t.Fatal(err)
	}
	defer gate.close()
	p := downloadTestOffer("disk image")
	intent := macUpdateIntent{Selection: selected, Package: p}
	report := helperReleaseReport{Status: 200, Offer: &p}
	check := func(want string) {
		t.Helper()
		active, err := gate.active()
		if err != nil {
			t.Fatal(err)
		}
		if got := macUpdateDecision(intent, selected, report, active, true); got != want {
			t.Fatalf("relocation decision = %q, want %q", got, want)
		}
	}
	check("wait-connections")
	if ssh.Err() != nil || claude.Err() != nil {
		t.Fatal("update interrupted a live connection")
	}
	releaseSSH()
	check("wait-connections")
	releaseClaude()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, _, release, err := claimMacAccess(ctx, dir, "", selected.Origin, selected.AccountID, nil)
	if release != nil {
		release()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("new admission returned %v while final update owns the gate", err)
	}
	check("install")
}

// A writable shared app stays in place. A protected shared copy requires the
// user's explicit one-time choice before changing their per-user destination.
func TestMacUpdateLocationDecisions(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(t.TempDir(), "Applications", macHelperAppName)
	executable := filepath.Join(app, "Contents", "MacOS", "shiftbox-helper")
	for _, tc := range []struct {
		name              string
		writable, consent bool
	}{
		{"writable shared", true, false}, {"decline protected move", false, false}, {"accept protected move", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest, move, err := macUpdateDestination(executable, home, func(path string) bool {
				if path != app {
					t.Fatalf("checked %q, want installed app %q", path, app)
				}
				return tc.writable
			})
			if err != nil {
				t.Fatal(err)
			}
			want := app
			if !tc.writable {
				want = macInstallDestination(home)
			}
			if dest != want || move == tc.writable {
				t.Fatalf("destination %q move %t, want %q move %t", dest, move, want, !tc.writable)
			}
			calls := 0
			proceed := approveMacUpdateDestination(t.Context(), app, dest, move, func(ctx context.Context, from, to string) bool {
				calls++
				if from != app || to != dest {
					t.Fatal("confirmation has incorrect installed or proposed path")
				}
				return tc.consent
			})
			if proceed != (tc.writable || tc.consent) || (calls == 1) != move {
				t.Fatalf("proceed %t, confirmed %d times", proceed, calls)
			}
		})
	}
}

// Deleting the retired Keychain item after a switch must discard a pending
// package without consulting the old account or contacting its controller.
func TestMacUpdateForRetiredSelection(t *testing.T) {
	dir := macAccessTestDir(t)
	selected, err := committedMacSelection(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := selected
	old.Generation--
	old.Origin = "https://previous.test"
	old.KeychainSlot = "retired-slot"
	h := macHelper{dataDir: dir, paths: sshConfigFixture(t), store: switchTestSlots{}, now: time.Now}
	decision, err := h.tryMacUpdate(t.Context(), macUpdateIntent{Selection: old}, "", "", false)
	if err != nil || decision != "superseded" {
		t.Errorf("retired selection: decision=%q, error=%v", decision, err)
	}
}

// A failure remains actionable only for the verified offer and pairing that failed.
// Reconnect can restore Retry, while a newer install, replacement offer, or changed
// controller must show its own status.
func TestMacUpdateRetryFollowsCurrentOffer(t *testing.T) {
	offer := downloadTestOffer("failed offer")
	selected := helperSelection{Generation: 2, Origin: "https://work.test", AccountID: "owner", KeychainSlot: "slot"}
	h := macHelper{selected: selected, releaseReport: helperReleaseReport{Offer: &offer}}
	if _, ok := h.beginMacUpdate(); !ok {
		t.Fatal("beginMacUpdate(failed offer) = false, want true")
	}
	const failure = "macOS declined the candidate"
	h.updateProgress(failure, false, true)
	other := offer
	other.SHA256 = strings.Repeat("b", 64)
	for _, tc := range []struct {
		name      string
		report    helperReleaseReport
		wantRetry bool
	}{
		{"offline", helperReleaseReport{Offline: true, Detail: "Waiting for controller"}, false},
		{"unauthorized", helperReleaseReport{Status: 401, Detail: "Re-pair Helper"}, false},
		{"already installed by PKG", helperReleaseReport{Status: 200, Detail: "Helper is up to date"}, false},
		{"offer replaced", helperReleaseReport{Status: 200, Detail: "New offer", Offer: &other}, false},
		{"original offer after reconnect", helperReleaseReport{Status: 200, Offer: &offer}, true},
		{"pairing replaced", helperReleaseReport{Status: 200, Detail: "Update available", Offer: &offer}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "pairing replaced" {
				h.selected.Generation++
			}
			h.releaseReport = tc.report
			var o helperMenuObservation
			h.applyUpdateStatus(&o)
			want := tc.report.Detail
			if tc.wantRetry {
				want = failure
			}
			if o.UpdateStatus != want || o.RetryAvailable != tc.wantRetry {
				t.Errorf("applyUpdateStatus(%s) = %q, retry %t; want %q, retry %t", tc.name, o.UpdateStatus, o.RetryAvailable, want, tc.wantRetry)
			}
		})
	}
}
