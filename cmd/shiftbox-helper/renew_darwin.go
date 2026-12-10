//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

var (
	errMacRenewDuringUpdate = errors.New("helper update in progress; credential renewal will resume after restart")
)

// The update transaction can span sleep. A verified successor may transfer a
// renewable credential without treating its expired access token as authority.
func (s helperSession) transferableAt(now time.Time) bool {
	if s.DeviceID == "" {
		return s.validAt(now)
	}
	return s.AccountID != "" && helperOpaque(s.Credential) && helperOpaque(s.RefreshToken) &&
		(s.PendingRefreshToken == "" || helperOpaque(s.PendingRefreshToken))
}

// An inactive device and a deliberately revoked one both require new
// approval. Keep that distinction after removing the unusable secrets.
func (s helperSession) grantStatus() error {
	if s.GrantExpired {
		return errMacGrantExpired
	}
	if s.RefreshToken == "" {
		return errMacGrantRevoked
	}
	return nil
}

func lockMacRenewal(ctx context.Context, dir string) (*os.File, error) {
	lock, err := macLockFile(dir, "token-renewal.lock")
	if err != nil {
		return nil, err
	}
	if err := waitMacLock(ctx, lock, unix.LOCK_EX); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

// loadMacAccessSession is shared by discovery, SSH, browser handoff and update.
// Keychain holds both sides of an unfinished rotation until the controller's
// response is safely stored. The lock coordinates independent helper processes.
func loadMacAccessSession(ctx context.Context, dir string, sel helperSelection, store helperCredentialStore, client *http.Client, now func() time.Time) (helperSession, error) {
	return macAccessAfterRejection(ctx, dir, sel, store, client, now, "")
}

// A resource may reject a still-unexpired bearer. Re-read under the same lock
// and rotate only if another process hasn't already replaced that bearer.
func macAccessAfterRejection(ctx context.Context, dir string, sel helperSelection, store helperCredentialStore, client *http.Client, now func() time.Time, rejected string) (helperSession, error) {
	session, err := store.Load(sel.KeychainSlot)
	if err != nil {
		return helperSession{}, err
	}
	if sel.AccountID != "" && session.AccountID != sel.AccountID {
		return helperSession{}, errSSHSignInRequired
	}
	if session.DeviceID == "" {
		return session, nil
	}
	if err := session.grantStatus(); err != nil {
		return helperSession{}, err
	}
	if session.Credential != rejected && session.PendingRefreshToken == "" && session.validAt(now().Add(time.Minute)) {
		return session, nil
	}

	lock, err := lockMacRenewal(ctx, dir)
	if err != nil {
		return helperSession{}, err
	}
	defer lock.Close()
	// The worker journals its handoff while holding this lock. Rotating
	// afterwards could leave the rollback slot with a spent refresh token.
	if _, err := os.Lstat(filepath.Join(dir, "update.json")); err == nil {
		return session, errMacRenewDuringUpdate
	} else if !errors.Is(err, os.ErrNotExist) {
		return helperSession{}, err
	}
	// A concurrent reader may have completed the rotation while this one waited.
	current, err := store.Load(sel.KeychainSlot)
	if err != nil {
		return helperSession{}, err
	}
	if session.DeviceID != current.DeviceID || session.AccountID != current.AccountID {
		return helperSession{}, errSSHSignInRequired
	}
	if err := current.grantStatus(); err != nil {
		return helperSession{}, err
	}
	if current.Credential != rejected && current.PendingRefreshToken == "" && current.validAt(now().Add(time.Minute)) {
		return current, nil
	}

	origin, err := canonicalSSHOrigin(sel.Origin)
	if err != nil {
		return helperSession{}, err
	}
	if !helperOpaque(current.RefreshToken) {
		return helperSession{}, errors.New("invalid saved helper refresh credential")
	}
	if current.PendingRefreshToken == "" {
		current.PendingRefreshToken, err = randomHelperSecret()
		if err != nil {
			return helperSession{}, err
		}
		if err := store.Save(sel.KeychainSlot, current); err != nil {
			return helperSession{}, err
		}
	}
	body, err := json.Marshal(struct {
		RefreshToken string `json:"refreshToken"`
		Next         string `json:"nextRefreshToken"`
	}{current.RefreshToken, current.PendingRefreshToken})
	if err != nil {
		return helperSession{}, err
	}
	defer clear(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/v1/ssh/helper/refresh", bytes.NewReader(body))
	if err != nil {
		return helperSession{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := helperHTTPClient(client).Do(req)
	if err != nil {
		return current, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		switch helperProblemCode(res.Body) {
		case "helper.pairing_expired":
			current.GrantExpired = true
		case "ssh.sign_in_required":
		default:
			return current, errors.New("controller authentication endpoint unavailable")
		}
		// Retain the account and device label for the menu, but never retry a
		// revoked refresh token on every subsequent poll.
		current.Credential, current.RefreshToken, current.PendingRefreshToken = "", "", ""
		if err := store.Save(sel.KeychainSlot, current); err != nil {
			return helperSession{}, err
		}
		return current, current.grantStatus()
	case http.StatusForbidden:
		if helperProblemCode(res.Body) == "helper.sign_in_required" {
			return current, errMacExternalSignIn
		}
		return current, errMacRefreshRestricted
	case http.StatusOK:
	default:
		return current, fmt.Errorf("helper credential renewal returned HTTP %d", res.StatusCode)
	}
	var next helperSession
	if readHelperResponse(res.Body, &next, 8192) != nil || next.PendingRefreshToken != "" || next.AccountID != current.AccountID || next.DeviceID != current.DeviceID || next.RefreshToken != current.PendingRefreshToken || !next.validAt(now()) {
		return current, errors.New("invalid helper credential renewal response")
	}
	if err := store.Save(sel.KeychainSlot, next); err != nil {
		return helperSession{}, err
	}
	return next, nil
}

func (h *macHelper) loadAccess(ctx context.Context, sel helperSelection) (helperSession, error) {
	client := h.client
	if client == nil {
		client = macDiscoveryClient
	}
	return loadMacAccessSession(ctx, h.dataDir, sel, h.store, client, h.now)
}

func (a sshProxyAccess) loadSession(origin, account string) (helperSession, error) {
	sel := helperSelection{Origin: origin, AccountID: account, KeychainSlot: a.slot}
	session, err := loadMacAccessSession(a.ctx, a.dir, sel, nativeHelperStore{}, nil, time.Now)
	if errors.Is(err, errNoHelperCredential) || (err == nil && !session.validAt(time.Now())) {
		return helperSession{}, errSSHSignInRequired
	}
	return session, err
}
