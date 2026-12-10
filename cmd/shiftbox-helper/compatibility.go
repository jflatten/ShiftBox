package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

const helperReleasePath = "/api/v1/ssh/helper/macos/release"
const helperPackagePath = "/api/v1/ssh/helper/macos/package"

type helperInstallInfo struct {
	Build, Protocol         int
	Architecture, OSVersion string
}

// Offer is populated only after freshly authenticated metadata and all local eligibility checks.
type helperReleaseReport struct {
	Status                                   int
	Offline                                  bool
	Compatibility, Detail, ControllerVersion string
	Offer                                    *helperrelease.Package
	Err                                      error
}

func checkHelperRelease(ctx context.Context, client *http.Client, origin string, session helperSession, now func() time.Time, installed helperInstallInfo) helperReleaseReport {
	report := helperReleaseReport{Compatibility: "Compatibility unknown"}
	signInDetail := "Re-pair Helper to check for updates."
	if session.DeviceID != "" {
		signInDetail = "Checking authorization for this paired helper."
	}
	canonical, err := canonicalSSHOrigin(origin)
	if err != nil {
		report.Err = err
		report.Detail = "Invalid controller address"
		return report
	}
	if !session.validAt(now()) {
		report.Status = http.StatusUnauthorized
		report.Err = errSSHSignInRequired
		report.Detail = signInDetail
		return report
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, canonical+helperReleasePath, nil)
	if err != nil {
		report.Err = err
		return report
	}
	request.Header.Set("Authorization", "Bearer "+session.Credential)
	response, err := helperHTTPClient(client).Do(request)
	if err != nil {
		report.Offline = helperNetworkUnavailable(err)
		report.Err = err
		report.Detail = "Could not verify the controller’s release information."
		return report
	}
	defer response.Body.Close()
	report.Status = response.StatusCode
	switch response.StatusCode {
	case http.StatusNotFound:
		report.Detail = "This controller does not report helper compatibility."
		return report
	case http.StatusUnauthorized:
		report.Err = errSSHSignInRequired
		report.Detail = signInDetail
		return report
	case http.StatusForbidden:
		if session.DeviceID != "" && helperProblemCode(response.Body) == "helper.sign_in_required" {
			report.Err = errMacExternalSignIn
			report.Detail = report.Err.Error()
			return report
		}
		report.Detail = "This account cannot read helper updates."
		report.Err = errors.New(report.Detail)
		return report
	case http.StatusOK:
	default:
		report.Detail = fmt.Sprintf("The controller could not provide release information (HTTP %d).", response.StatusCode)
		report.Err = errors.New(report.Detail)
		return report
	}
	var metadata helperrelease.Metadata
	err = readHelperResponse(response.Body, &metadata, 32<<10)
	if err != nil || !helperrelease.ValidLabel(metadata.ControllerVersion) || (metadata.HelperProtocols != nil && !metadata.HelperProtocols.Valid()) {
		report.Detail = "The controller returned invalid release information."
		report.Err = errors.New(report.Detail)
		return report
	}
	if !session.validAt(now()) {
		report.Err = errSSHSignInRequired
		report.Status = http.StatusUnauthorized
		report.Detail = signInDetail
		return report
	}
	report.ControllerVersion = metadata.ControllerVersion
	supported := metadata.HelperProtocols
	switch {
	case installed.Build <= 0 || installed.Protocol <= 0:
		report.Detail = "This helper's installed release information is unavailable."
		return report
	case supported == nil:
		report.Detail = "This controller does not report its supported helper protocols."
	case installed.Protocol < supported.Min:
		report.Compatibility = "Helper update required"
	case installed.Protocol > supported.Max:
		report.Compatibility = "Controller update required"
		report.Detail = "Update the controller to support this helper protocol."
		return report
	default:
		report.Compatibility = "Compatible"
	}
	p := metadata.Package
	if p != nil {
		if err := p.Validate(); err != nil {
			report.Err = err
			report.Detail = "The controller's update information could not be verified."
			return report
		}
		protocolOK := p.Protocol == installed.Protocol
		if supported != nil {
			protocolOK = supported.Includes(p.Protocol)
		}
		if p.Build > installed.Build && protocolOK && p.Supports(installed.Architecture, installed.OSVersion) {
			report.Offer = p
			report.Detail = "Update available: " + p.Release
			return report
		}
	}
	if report.Compatibility == "Helper update required" {
		report.Detail = "This controller has no suitable helper update for this Mac."
	} else if report.Detail == "" {
		if p != nil && p.Build <= installed.Build {
			report.Detail = "Helper is up to date"
		} else {
			report.Detail = "No compatible update available for this Mac"
		}
	}
	return report
}

// A failed certificate check is a reachable but untrusted controller.
func helperNetworkUnavailable(err error) bool {
	var tlsError *tls.CertificateVerificationError
	var netError net.Error
	return errors.As(err, &netError) && !errors.As(err, &tlsError)
}
