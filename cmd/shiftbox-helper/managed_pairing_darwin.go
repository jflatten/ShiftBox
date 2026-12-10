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
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const macPairCallback = "com.shiftbox.local-helper://pairing/callback"

// The capability is public so that an unpaired Mac can detect an older controller
// before opening a session whose callback that controller cannot deliver.
func checkMacPairingCapability(ctx context.Context, client *http.Client, origin string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/v1/ssh/helper/pairing-capabilities", nil)
	if err != nil {
		return false, err
	}
	response, err := helperHTTPClient(client).Do(req)
	if err != nil {
		return false, fmt.Errorf("check controller pairing support: %w", err)
	}
	defer response.Body.Close()
	var capability struct {
		Version int `json:"managedPairingVersion"`
		Durable int `json:"durablePairingVersion"`
	}
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusOK && (readHelperResponse(response.Body, &capability, 8<<10) != nil || capability.Version != 3) {
		return false, errors.New("update the ShiftBox controller to support macOS pairing, then try again")
	}
	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("controller pairing check returned HTTP %d; try again when the controller is available", response.StatusCode)
	}
	return capability.Durable == 1, nil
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
	durable, err := checkMacPairingCapability(ctx, client, origin)
	if err != nil {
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
	if durable {
		host, _ := os.Hostname()
		name := strings.TrimSpace(strings.TrimSuffix(host, ".local"))
		if name == "" || len(name) > 128 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			name = "Mac"
		}
		params.Set("pairingVersion", "4")
		params.Set("deviceName", name)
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
	session, err := exchangeHelperCode(ctx, client, origin, code, state, verifier, macPairCallback, now)
	if err != nil {
		return helperSession{}, err
	}
	if durable && (session.DeviceID == "" || !helperOpaque(session.RefreshToken) || session.PendingRefreshToken != "") {
		return helperSession{}, errors.New("controller did not return the approved device credential")
	}
	return session, nil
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
