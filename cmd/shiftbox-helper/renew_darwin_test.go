//go:build darwin && cgo

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A refresh accepted by the controller can lose its response. Independent SSH and
// menu readers must resume the same rotation and see one committed successor.
func TestMacRenewResumesAndSerializes(t *testing.T) {
	dir := t.TempDir()
	sel := helperSelection{Origin: "https://controller.test", AccountID: "user", KeychainSlot: "saved"}
	session := helperSession{Credential: strings.Repeat("A", 43), AccountID: "user", DeviceID: "device", RefreshToken: strings.Repeat("B", 42) + "A", ExpiresAt: time.Now().Add(-time.Minute)}
	store := &memoryHelperStore{origin: "saved", session: session}
	var calls atomic.Int32
	var first string
	client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.String() != sel.Origin+"/api/v1/ssh/helper/refresh" {
			t.Errorf("refresh URL = %s %s", r.Method, r.URL)
		}
		var req struct{ RefreshToken, NextRefreshToken string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		saved, err := store.Load("saved")
		if err != nil || saved.PendingRefreshToken != req.NextRefreshToken || !helperOpaque(req.NextRefreshToken) || req.RefreshToken != session.RefreshToken {
			return nil, errors.New("rotation was not persisted before transmission")
		}
		if calls.Add(1) == 1 {
			first = req.NextRefreshToken
			return nil, io.ErrUnexpectedEOF
		}
		if first != req.NextRefreshToken {
			return nil, errors.New("changed pending rotation")
		}
		next := session
		next.RefreshToken = req.NextRefreshToken
		next.ExpiresAt = time.Now().Add(10 * time.Minute)
		data, _ := json.Marshal(next)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
	})}
	read := func() (helperSession, error) {
		return loadMacAccessSession(t.Context(), dir, sel, store, client, time.Now)
	}
	if _, err := read(); err == nil {
		t.Fatal("dropped refresh returned success")
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			s, err := read()
			if err != nil || !s.validAt(time.Now()) || s.RefreshToken != first || s.PendingRefreshToken != "" {
				t.Errorf("resuming credential failed: %v", err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 2 {
		t.Errorf("refresh requests = %d, want 2", calls.Load())
	}
}

// Renewal must distinguish upstream reauthentication from revocation and must
// preserve the approved device when authorization can resume.
func TestMacRenewControllerErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want error
	}{
		{403, `{"code":"helper.sign_in_required"}`, errMacExternalSignIn},
		{403, `{"code":"helper.restricted"}`, errMacRefreshRestricted},
		{401, `{"code":"ssh.sign_in_required"}`, errMacGrantRevoked},
	} {
		t.Run(fmt.Sprint(tc.code, tc.body), func(t *testing.T) {
			sel := helperSelection{Origin: "https://controller.test", KeychainSlot: "saved", AccountID: "user"}
			store := &memoryHelperStore{origin: "saved", session: helperSession{AccountID: "user", Credential: strings.Repeat("A", 43), RefreshToken: strings.Repeat("A", 43), DeviceID: "device"}}
			client := &http.Client{Transport: claudeTestTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			_, err := loadMacAccessSession(t.Context(), t.TempDir(), sel, store, client, time.Now)
			if !errors.Is(err, tc.want) {
				t.Errorf("renew = %v, want %v", err, tc.want)
			}
			s, _ := store.Load(sel.KeychainSlot)
			if tc.code == 403 && s.DeviceID != "device" {
				t.Fatal("interactive sign-in lost the pairing")
			}
		})
	}
}

// Only a controller advertising durable pairing may receive the v4 device
// label. A downgraded exchange on that negotiated flow must be rejected.
func TestMacDurablePairNegotiation(t *testing.T) {
	for _, durable := range []bool{true, false} {
		client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
			body := `{"managedPairingVersion":3,"durablePairingVersion":1}`
			if r.URL.Path == helperExchangePath {
				s := helperSession{AccountID: "user", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}
				if durable {
					s.DeviceID = "device"
					s.RefreshToken = strings.Repeat("A", 43)
				}
				b, _ := json.Marshal(s)
				body = string(b)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		_, err := pairMacManaged(t.Context(), client, "https://controller.test", time.Now, func(_ context.Context, target string) (string, error) {
			u, _ := url.Parse(target)
			q := u.Query()
			if q.Get("pairingVersion") != "4" || q.Get("deviceName") == "" {
				return "", errors.New("durable approval not requested")
			}
			return macPairCallback + "?code=" + strings.Repeat("A", 43) + "&state=" + q.Get("state"), nil
		})
		if (err == nil) != durable {
			t.Errorf("durable exchange (%v) = %v", durable, err)
		}
	}
}

// Even before its advertised expiry, a bearer can be rejected. Only the
// refresh endpoint can establish that the durable pairing was revoked.
func TestMacMenuRecoversRejectedAccess(t *testing.T) {
	origin := "https://controller.test"
	old := helperSession{Credential: strings.Repeat("A", 43), RefreshToken: strings.Repeat("A", 43), DeviceID: "mac", AccountID: "user", ExpiresAt: time.Now().Add(time.Hour)}
	sel := helperSelection{Generation: 1, Origin: origin, AccountID: "user", KeychainSlot: "slot"}
	store := &memoryHelperStore{origin: "slot", session: old}
	h := macHelper{selected: sel, store: store, now: time.Now, paths: sshConfigFixture(t), dataDir: t.TempDir()}
	refreshes := 0
	h.client = &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		body, code := "", 200
		switch r.URL.Path {
		case helperDiscoveryPath:
			if r.Header.Get("Authorization") == "Bearer "+old.Credential {
				code = 401
			} else {
				body = `{"items":[]}`
			}
		case "/api/v1/ssh/helper/refresh":
			refreshes++
			var req struct{ NextRefreshToken string }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			next := old
			next.RefreshToken = req.NextRefreshToken
			next.Credential = strings.Repeat("C", 42) + "A"
			data, _ := json.Marshal(next)
			body = string(data)
		case helperReleasePath:
			code = 404
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	h.refresh(t.Context())
	if s := h.menu.snapshot(); s.Pairing != "Paired" || s.Connection != "Connected" || refreshes != 1 {
		t.Errorf("refresh after access rejection = %s/%s, %d rotations; want connected, paired and one rotation", s.Connection, s.Pairing, refreshes)
	}
}

// A user can close the lid while the installer owns the login agent. Its
// successor or rollback must keep the exact unfinished refresh, even though
// the access token expires during sleep. Neither slot may rotate mid-update.
func TestMacUpdatePreservesDurablePairingAcrossSleep(t *testing.T) {
	for _, success := range []bool{true, false} {
		t.Run(fmt.Sprint(success), func(t *testing.T) {
			f := newUpdateTestFixture(t)
			old := f.txn.r.Old
			s := f.session
			s.DeviceID = "device"
			s.ExpiresAt = time.Now().Add(-time.Hour)
			s.RefreshToken = strings.Repeat("A", 43)
			s.PendingRefreshToken = strings.Repeat("C", 42) + "A"
			f.slots[old.KeychainSlot] = s
			if !s.transferableAt(time.Now()) {
				t.Fatal("expired access rejected a saved renewable grant")
			}
			legacy := s
			legacy.DeviceID = ""
			legacy.RefreshToken = ""
			legacy.PendingRefreshToken = ""
			if legacy.transferableAt(time.Now()) {
				t.Fatal("legacy expiry accepted during update")
			}
			f.txn.ops.ready = func(ctx context.Context, r macUpdateRecord) error {
				seen := f.slots[r.nextSelection().KeychainSlot]
				if seen != s {
					return errors.New("successor lost pending rotation")
				}
				client := &http.Client{Transport: claudeTestTransport(func(*http.Request) (*http.Response, error) {
					t.Error("successor tried to rotate before commit")
					return nil, errors.New("offline")
				})}
				if _, err := loadMacAccessSession(ctx, f.txn.dir, r.nextSelection(), f.slots, client, time.Now); !errors.Is(err, errMacRenewDuringUpdate) {
					return fmt.Errorf("read during update: %v", err)
				}
				if !success {
					return errors.New("roll back fixture")
				}
				return nil
			}
			err := f.txn.execute(t.Context(), s)
			if (err == nil) != success {
				t.Fatalf("update completed = %v, want %v (error %v)", err == nil, success, err)
			}
			selected, err := committedMacSelection(f.txn.dir)
			if err != nil || f.slots[selected.KeychainSlot] != s {
				t.Fatalf("update preserved pairing = false, error %v", err)
			}
		})
	}
}

// A metadata request can cross the access expiry boundary after successful
// discovery. Its 401 must not invite the user to replace a durable grant.
func TestMacDurableReleaseDoesNotDeclareRevocation(t *testing.T) {
	s := helperSession{AccountID: "user", Credential: strings.Repeat("A", 43), DeviceID: "mac", RefreshToken: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}
	h := macHelper{now: time.Now}
	for _, status := range []int{401, 403} {
		client := &http.Client{Transport: claudeTestTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"code":"helper.sign_in_required"}`))}, nil
		})}
		o := helperMenuObservation{Pairing: "Paired"}
		h.refreshRelease(t.Context(), client, helperSelection{Origin: "https://controller.test"}, s, &o)
		want := "Paired"
		if status == 403 {
			want = "Sign in to continue"
		}
		if o.Pairing != want || strings.Contains(h.releaseReport.Detail, "Re-pair") {
			t.Errorf("metadata denial %d = %s, %s; want %s", status, o.Pairing, h.releaseReport.Detail, want)
		}
	}
}

// Locked Keychain, offline renewal and upstream sign-in are recoverable during
// Claude handoff and must not advertise the browser's pair-again action.
func TestMacClaudeRenewalGuidance(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{errMacKeychainAccess, "helper.credential_unavailable"},
		{errMacExternalSignIn, "helper.sign_in_required"},
		{io.ErrUnexpectedEOF, "helper.credential_unavailable"},
		{errMacGrantRevoked, "helper.pairing_required"},
	} {
		f := newClaudeHelperFixture(t)
		f.handler.store = failingRefreshStore{helperCredentialStore: f.handler.store, err: tc.err}
		w := f.launch(t.Context())
		if !strings.Contains(w.Body.String(), tc.code) {
			t.Errorf("launch after %v = %s, want %s", tc.err, w.Body.String(), tc.code)
		}
	}
}

type failingRefreshStore struct {
	helperCredentialStore
	err error
}

func (s failingRefreshStore) Load(string) (helperSession, error) { return helperSession{}, s.err }

// After a Mac has been offline for seven days the controller retires the grant.
// The runner must remember the reason through restart, erase the tokens and
// wait for an explicit re-pair without requesting more tokens or showing UI.
func TestMacOfflinePairingExpirySurvivesRestart(t *testing.T) {
	now := time.Now()
	sel := helperSelection{Generation: 1, Origin: "https://controller.test", AccountID: "user", KeychainSlot: "saved"}
	store := switchTestSlots{"saved": {DeviceID: "device", AccountID: "user", Credential: strings.Repeat("A", 43), RefreshToken: strings.Repeat("B", 42) + "A", ExpiresAt: now.Add(-7 * 24 * time.Hour)}}
	requests := 0
	client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path != "/api/v1/ssh/helper/refresh" {
			t.Errorf("expired grant used at %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(`{"code":"helper.pairing_expired"}`))}, nil
	})}
	dir := t.TempDir()
	paths := sshConfigFixture(t)
	for range 2 {
		h := macHelper{selected: sel, store: store, dataDir: dir, paths: paths, now: func() time.Time { return now }, client: client, authenticate: func(context.Context, string) (string, error) {
			t.Fatal("expired grant automatically opened approval")
			return "", nil
		}}
		h.refresh(t.Context())
		got := h.menu.snapshot()
		if got.Pairing != "Pairing expired" || got.PairAction != "Re-pair Helper…" || !got.NeedsAttention {
			t.Errorf("expired pairing = %s/%s, want explicit re-pair", got.Pairing, got.PairAction)
		}
		b, err := json.Marshal(store[sel.KeychainSlot])
		if err != nil {
			t.Fatal(err)
		}
		var restored helperSession
		if err := json.Unmarshal(b, &restored); err != nil {
			t.Fatal(err)
		}
		if restored.Credential != "" || restored.RefreshToken != "" || restored.PendingRefreshToken != "" {
			t.Fatal("expired grant kept credential material")
		}
		store[sel.KeychainSlot] = restored
	}
	if requests != 1 {
		t.Errorf("network requests after expiry and restart = %d, want 1", requests)
	}
}
