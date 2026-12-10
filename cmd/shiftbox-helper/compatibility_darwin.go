//go:build darwin && cgo

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

func (h *macHelper) readInstalledRelease() {
	label, build, protocol, osVersion := installedMacHelperRelease()
	h.release = label
	h.installInfo = helperInstallInfo{Build: build, Protocol: protocol, Architecture: runtime.GOARCH, OSVersion: osVersion}
}

// refreshRelease reports native metadata separately from SSH discovery. A
// controller can offer a remedy even when it cannot service this protocol.
func (h *macHelper) refreshRelease(ctx context.Context, client *http.Client, sel helperSelection, session helperSession, o *helperMenuObservation) {
	report := checkHelperRelease(ctx, client, sel.Origin, session, h.now, h.installInfo)
	h.releaseReport = report
	o.Compatibility = report.Compatibility
	o.UpdateAvailable = report.Offer != nil
	switch {
	case report.Offline:
		o.Connection = "Offline"
	case report.Status != 0:
		o.Connection = "Connected"
	}
	if errors.Is(report.Err, errMacExternalSignIn) {
		o.Pairing = "Sign in to continue"
	}
	if report.Status == http.StatusUnauthorized && session.DeviceID == "" {
		o.Pairing = "Pairing revoked"
	}
	if report.ControllerVersion != "" {
		o.ControllerVersion = report.ControllerVersion
		o.ObservedAt = h.now()
	}
}

// Keep only the last release label and its observation time across login or
// reboot. A cached version never grants permission to download an update.
func (h *macHelper) publishObservedMenu(o helperMenuObservation) {
	if h.dataDir != "" && o.Origin != "" {
		cache := filepath.Join(h.dataDir, fmt.Sprintf("controller-%x.json", sha256.Sum256([]byte(o.Origin))))
		var last struct {
			Version string    `json:"version"`
			At      time.Time `json:"at"`
		}
		switch {
		case o.Connection == "Connected" && helperrelease.ValidLabel(o.ControllerVersion) && !o.ObservedAt.IsZero():
			last.Version, last.At = o.ControllerVersion, o.ObservedAt
			_ = writeHelperState(cache, last)
		case o.Connection == "Offline":
			if f, err := os.Open(cache); err == nil {
				err = readHelperResponse(f, &last, 1024)
				f.Close()
				if err == nil && helperrelease.ValidLabel(last.Version) && !last.At.IsZero() {
					o.ControllerVersion, o.lastSeen = last.Version, last.At
				}
			}
		}
	}
	h.menu.publish(o)
}
