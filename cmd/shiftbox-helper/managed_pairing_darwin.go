//go:build darwin && cgo

package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const macPairCallback = "com.shiftbox.local-helper://pairing/callback"

// The capability is public so that an unpaired Mac can detect an older controller
// before opening a session whose callback that controller cannot deliver.
func checkMacPairingCapability(ctx context.Context, client *http.Client, origin string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/v1/ssh/helper/pairing-capabilities", nil)
	if err != nil {
		return err
	}
	response, err := helperHTTPClient(client).Do(req)
	if err != nil {
		return fmt.Errorf("check controller pairing support: %w", err)
	}
	defer response.Body.Close()
	var capability struct {
		Version int `json:"managedPairingVersion"`
	}
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusOK && (readHelperResponse(response.Body, &capability, 8<<10) != nil || capability.Version != 3) {
		return errors.New("update the ShiftBox controller to support macOS pairing, then try again")
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("controller pairing check returned HTTP %d; try again when the controller is available", response.StatusCode)
	}
	return nil
}

// The verifier stays on this Mac. The OS returns the exact approval URL to this
// session, and only the selected HTTPS controller receives the code for exchange.
func pairMacManaged(ctx context.Context, client *http.Client, origin string, now func() time.Time, present func(context.Context, string) (string, error)) (helperSession, error) {
	origin, err := canonicalSSHOrigin(origin)
	if err != nil {
		return helperSession{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, helperPairTimeout)
	defer cancel()
	if err := checkMacPairingCapability(ctx, client, origin); err != nil {
		return helperSession{}, err
	}
	state, err := randomHelperSecret()
	if err != nil {
		return helperSession{}, err
	}
	verifier, err := randomHelperSecret()
	if err != nil {
		return helperSession{}, err
	}
	digest := sha256.Sum256([]byte(verifier))
	deadline, _ := ctx.Deadline()
	params := url.Values{
		"state": {state}, "challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "redirectUri": {macPairCallback},
		"pairingVersion": {"3"}, "expiresAt": {strconv.FormatInt(deadline.Unix(), 10)},
	}
	callback, err := present(ctx, origin+"/account/helper/?"+params.Encode())
	if ctx.Err() != nil {
		return helperSession{}, ctx.Err()
	}
	if err != nil {
		return helperSession{}, err
	}
	code, err := macPairingCode(callback, state)
	if err != nil {
		return helperSession{}, err
	}
	return exchangeHelperCode(ctx, client, origin, code, state, verifier, macPairCallback, now)
}

func macPairingCode(callback, state string) (string, error) {
	dest, query, ok := strings.Cut(callback, "?")
	fields, err := url.ParseQuery(query)
	if !ok || dest != macPairCallback || strings.Contains(callback, "#") || err != nil || len(fields) != 2 || len(fields["state"]) != 1 || subtle.ConstantTimeCompare([]byte(fields.Get("state")), []byte(state)) != 1 {
		return "", errors.New("invalid macOS pairing callback; start pairing again")
	}
	if len(fields["error"]) == 1 && fields.Get("error") == "access_denied" {
		return "", context.Canceled
	}
	if len(fields["code"]) != 1 || !helperOpaque(fields.Get("code")) {
		return "", errors.New("invalid macOS pairing approval; start pairing again")
	}
	return fields.Get("code"), nil
}
