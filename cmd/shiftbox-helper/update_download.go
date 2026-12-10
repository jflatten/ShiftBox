package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

var (
	errMacUpdateTransfer   = errors.New("could not download and verify the Helper update")
	errMacUpdateDenied     = errors.New("this account cannot download Helper updates")
	errMacUpdateSuperseded = errors.New("the controller's Helper offer changed")
)

// fetchMacHelperUpdate binds this click to a fresh offer and returns a private,
// closed disk image only after both authenticated reads and integrity checks.
func fetchMacHelperUpdate(ctx context.Context, client *http.Client, origin string, session helperSession, now func() time.Time, installed helperInstallInfo, expected helperrelease.Package, stageDir string) (string, error) {
	canonical, err := canonicalSSHOrigin(origin)
	if err != nil {
		return "", err
	}
	report := checkHelperRelease(ctx, client, canonical, session, now, installed)
	switch {
	case report.Status == http.StatusUnauthorized:
		return "", errSSHSignInRequired
	case report.Status == http.StatusForbidden:
		return "", errMacUpdateDenied
	case report.Err != nil:
		return "", fmt.Errorf("%w: %w", errMacUpdateTransfer, report.Err)
	case report.Offer == nil || report.Offer.Build != expected.Build || !strings.EqualFold(report.Offer.SHA256, expected.SHA256):
		return "", errMacUpdateSuperseded
	}
	p := report.Offer
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, canonical+helperPackagePath, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+session.Credential)
	downloadClient := helperHTTPClient(client)
	downloadClient.Timeout = 5 * time.Minute
	response, err := downloadClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errMacUpdateTransfer, err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized:
		return "", errSSHSignInRequired
	case http.StatusForbidden:
		return "", errMacUpdateDenied
	case http.StatusOK:
	default:
		return "", fmt.Errorf("%w (HTTP %d)", errMacUpdateTransfer, response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != p.SizeBytes {
		return "", fmt.Errorf("%w: unexpected package size", errMacUpdateTransfer)
	}
	file, err := os.CreateTemp(stageDir, "helper-*.dmg")
	if err != nil {
		return "", fmt.Errorf("%w: %w", errMacUpdateTransfer, err)
	}
	verified := false
	defer func() {
		if !verified {
			os.Remove(file.Name())
		}
	}()
	digest := sha256.New()
	n, writeErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(response.Body, p.SizeBytes+1))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", fmt.Errorf("%w: %w", errMacUpdateTransfer, err)
	}
	if n != p.SizeBytes || !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), p.SHA256) {
		return "", fmt.Errorf("%w: package size or SHA-256 digest changed", errMacUpdateTransfer)
	}
	if !session.validAt(now()) {
		return "", errSSHSignInRequired
	}
	verified = true
	return file.Name(), nil
}
