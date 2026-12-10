//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
	"golang.org/x/sys/unix"
)

type macUpdateIntent struct {
	Selection helperSelection
	Package   helperrelease.Package
}

func macUpdateDecision(intent macUpdateIntent, current helperSelection, report helperReleaseReport, active, relocating bool) string {
	switch {
	case current != intent.Selection:
		return "superseded"
	case report.Status == http.StatusUnauthorized:
		return "pair"
	case report.Status == http.StatusForbidden:
		return "denied"
	case report.Offline || report.Status >= 500:
		return "wait-network"
	case report.Err != nil:
		return "retry"
	case report.Offer == nil || report.Offer.Build != intent.Package.Build || !strings.EqualFold(report.Offer.SHA256, intent.Package.SHA256):
		return "superseded"
	case active:
		// Only affected leases are reported by the gate for this destination.
		return "wait-connections"
	default:
		return "install"
	}
}

func macUpdateDestination(executable, home string, replaceable func(string) bool) (string, bool, error) {
	app := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if !filepath.IsAbs(app) || filepath.Base(app) != macHelperAppName || executable != filepath.Join(app, "Contents", "MacOS", "shiftbox-helper") {
		return "", false, errors.New("open the installed ShiftBox Local Helper app to update")
	}
	if replaceable(app) {
		return app, false, nil
	}
	destination := macInstallDestination(home)
	if destination == app || !filepath.IsAbs(home) {
		return "", false, errors.New("the installed helper cannot be replaced in your Applications folder")
	}
	return destination, true, nil
}

func approveMacUpdateDestination(ctx context.Context, source, destination string, relocating bool, confirm func(context.Context, string, string) bool) bool {
	return !relocating || confirm(ctx, source, destination)
}

func (h *macHelper) beginMacUpdate() (macUpdateIntent, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.updateRunning || h.pairing || h.releaseReport.Offer == nil {
		return macUpdateIntent{}, false
	}
	h.updateRunning = true
	h.updateRetry = false
	h.updateIntent = macUpdateIntent{h.selected, *h.releaseReport.Offer}
	return h.updateIntent, true
}

// Keep progress visible while ordinary refresh replaces connection and release data.
func (h *macHelper) updateProgress(message string, running, retry bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.updateStatus, h.updateRunning, h.updateRetry = message, running, retry
	o := h.menu.snapshot().helperMenuObservation
	h.applyUpdateStatus(&o)
	h.menu.publish(o)
}
func (h *macHelper) applyUpdateStatus(o *helperMenuObservation) {
	o.UpdateStatus = h.releaseReport.Detail
	o.UpdateAvailable = h.releaseReport.Offer != nil && !h.updateRunning && !h.pairing
	matchesOffer := o.UpdateAvailable && h.selected == h.updateIntent.Selection &&
		h.releaseReport.Offer.Build == h.updateIntent.Package.Build &&
		strings.EqualFold(h.releaseReport.Offer.SHA256, h.updateIntent.Package.SHA256)
	o.RetryAvailable = matchesOffer && h.updateRetry
	if h.updateStatus != "" && (h.updateRunning || matchesOffer) {
		o.UpdateStatus = h.updateStatus
	}
}

func (h *macHelper) updateFromMenu(ctx context.Context) {
	// Pin the displayed offer before fetching fresh metadata, including on Retry.
	intent, ok := h.beginMacUpdate()
	if !ok {
		return
	}
	h.updateProgress("Preparing helper update…", true, false)
	err := h.performMacUpdate(ctx, intent)
	if err == nil {
		return
	} // The worker now owns the staged app and retiring runner.
	message, canRetry := err.Error(), true
	switch {
	case errors.Is(err, context.Canceled):
		message, canRetry = "Update canceled.", false
	case errors.Is(err, errMacUpdateSuperseded):
		message, canRetry = "The update offer changed. Review the current offer.", false
	case errors.Is(err, errSSHSignInRequired):
		message, canRetry = "Re-pair Helper to update.", false
	case errors.Is(err, errMacUpdateDenied):
		message, canRetry = "This account cannot install the controller’s helper update.", false
	}
	h.updateProgress(message, false, canRetry)
	h.refresh(ctx)
}

func (h *macHelper) performMacUpdate(ctx context.Context, intent macUpdateIntent) error {
	executable := h.paths.HelperExecutable
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	destination, relocating, err := macUpdateDestination(executable, home, func(app string) bool {
		return unix.Access(filepath.Dir(app), unix.W_OK|unix.X_OK) == nil
	})
	if err != nil {
		return err
	}
	currentApp := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if !approveMacUpdateDestination(ctx, currentApp, destination, relocating, confirmMacMove) {
		return context.Canceled
	}
	if relocating {
		if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
			return errors.New("the destination already exists or cannot be accessed")
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
			return err
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".shiftbox-update-")
	if err != nil {
		return err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			cleanupUnclaimedMacStage(h.dataDir, stage)
		}
	}()
	session, err := h.loadAccess(ctx, intent.Selection)
	if err != nil {
		return err
	}
	h.updateProgress("Downloading helper update…", true, false)
	image, err := fetchMacHelperUpdate(ctx, h.client, intent.Selection.Origin, session, h.now, h.installInfo, intent.Package, stage)
	if err != nil {
		return err
	}
	h.updateProgress("Verifying helper update…", true, false)
	bundle, err := stageMacUpdate(ctx, image, stage, intent.Package)
	if err != nil {
		return err
	}
	if err := os.Remove(image); err != nil {
		return err
	}
	h.updateProgress("Preparing to restart helper…", true, false)
	for {
		decision, err := h.tryMacUpdate(ctx, intent, destination, bundle, relocating)
		if err != nil {
			return err
		}
		switch decision {
		case "install":
			handedOff = true
			h.stopRunner()
			return nil
		case "wait-network":
			h.updateProgress("Update pending. Waiting for the controller.", true, false)
		case "wait-connections":
			h.updateProgress("Update pending. Close active workspace connections to finish.", true, false)
		case "superseded":
			return errMacUpdateSuperseded
		case "pair":
			return errSSHSignInRequired
		case "denied":
			return errMacUpdateDenied
		default:
			return errors.New("could not verify the current helper offer")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (h *macHelper) tryMacUpdate(ctx context.Context, intent macUpdateIntent, destination, bundle string, relocating bool) (string, error) {
	// Check metadata outside admission so a controller outage does not stall
	// connecting proxies. Reload the committed selection under the gate.
	selected, err := loadHelperSelection("", h.paths.HelperExecutable, h.dataDir)
	if err != nil {
		return "", err
	}
	if selected != intent.Selection {
		return "superseded", nil
	}
	session, err := h.loadAccess(ctx, intent.Selection)
	if err != nil {
		return "", err
	}
	report := checkHelperRelease(ctx, h.client, intent.Selection.Origin, session, h.now, h.installInfo)
	gate, err := lockMacAdmission(ctx, h.dataDir)
	if err != nil {
		return "", err
	}
	defer gate.close()
	current, err := loadHelperSelection("", h.paths.HelperExecutable, h.dataDir)
	if err != nil {
		return "", err
	}
	active, err := gate.affectedByUpdate(relocating)
	if err != nil {
		return "", err
	}
	decision := macUpdateDecision(intent, current, report, active, relocating)
	if decision == "install" {
		if !session.validAt(h.now()) {
			return "pair", nil
		}
		if err := startMacUpdateWorker(ctx, gate, h.paths.HelperExecutable, destination, bundle, intent.Package, intent.Selection); err != nil {
			return "", fmt.Errorf("start helper update: %w", err)
		}
	}
	return decision, nil
}

// Preserve the worker's backup if the parent misses its acknowledgement.
func cleanupUnclaimedMacStage(dir, stage string) {
	record, err := readMacUpdateRecord(dir)
	if err == nil && filepath.Dir(record.Staged) == stage {
		return
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
	_ = os.RemoveAll(stage)
}
