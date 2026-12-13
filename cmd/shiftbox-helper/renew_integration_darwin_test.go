//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

// Exercise the native handshake and renewable Keychain payload against the
// mounted HTTPS controller. Logout and expiry must require zero new approvals;
// disabling the account must stop the very same credential.
func TestMacDurablePairingControllerTLS(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	origin := "https://" + server.Listener.Addr().String()
	db, _ := claudeControllerDB(t, origin)
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	store := auth.NewStore(db)
	browser, cookie, err := auth.NewSession("approval-browser", "paired-account", "normal", now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Transaction(t.Context(), db, func(tx *sql.Tx) error { return store.SaveSession(t.Context(), tx, browser) }); err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, nil, now, origin, nil)
	server.StartTLS()
	client := server.Client()

	s, err := pairMacManaged(t.Context(), client, origin, now, func(ctx context.Context, target string) (string, error) {
		u, err := url.Parse(target)
		if err != nil {
			return "", err
		}
		q := u.Query()
		if q.Get("pairingVersion") != "4" {
			return "", errors.New("helper requested legacy pairing")
		}
		input := map[string]any{"pairingVersion": 4, "state": q.Get("state"), "challenge": q.Get("challenge"), "deviceName": q.Get("deviceName"), "redirectUri": q.Get("redirectUri")}
		b, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/v1/ssh/helper/approve", bytes.NewReader(b))
		if err != nil {
			return "", err
		}
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: cookie})
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(cookie))
		res, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return "", errors.New("browser approval failed: " + res.Status)
		}
		var approved struct{ CallbackURL string }
		err = readHelperResponse(res.Body, &approved, 8192)
		return approved.CallbackURL, err
	})
	if err != nil {
		t.Fatal(err)
	}
	// A Mac paired before the controller supplied a display name must recover
	// its missing label at renewal without another approval.
	if _, err := db.ExecContext(t.Context(), `UPDATE users SET primary_email='', display_name='Alex Example' WHERE id=$1`, s.AccountID); err != nil {
		t.Fatal(err)
	}
	s.AccountLabel = ""
	sel := helperSelection{Origin: origin, AccountID: s.AccountID, KeychainSlot: "saved", Generation: 1}
	secrets := &memoryHelperStore{origin: "saved", session: s}
	dir := t.TempDir()
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		return store.RevokeSession(t.Context(), tx, browser.ID, now(), "session.logout")
	}); err != nil {
		t.Fatal(err)
	}
	clock.Store(s.ExpiresAt.Add(time.Second).UnixNano())
	fresh, err := loadMacAccessSession(t.Context(), dir, sel, secrets, client, now)
	if err != nil || fresh.DeviceID != s.DeviceID || fresh.RefreshToken == s.RefreshToken || !fresh.validAt(now()) {
		t.Fatalf("native refresh after logout and expiry failed: %v", err)
	}
	h := macHelper{selected: sel, store: secrets, paths: sshConfigFixture(t), dataDir: dir, now: now, client: client}
	h.refresh(t.Context())
	if got := h.menu.snapshot(); got.Pairing != "Paired" || got.AccountLabel != "Alex Example" {
		t.Errorf("refresh after renewal = %q, %q, want Paired, Alex Example", got.Pairing, got.AccountLabel)
	}
	if _, err := discoverHelperAliases(t.Context(), client, origin, fresh, now); err != nil {
		t.Fatalf("protected discovery after fresh access: %v", err)
	}
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), `UPDATE users SET membership_state='disabled' WHERE id=$1`, s.AccountID); err != nil {
			return err
		}
		return store.RevokeUserSessions(t.Context(), tx, s.AccountID, now(), "membership_disabled")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := discoverHelperAliases(t.Context(), client, origin, fresh, now); !errors.Is(err, errSSHSignInRequired) {
		t.Fatalf("access after disabling account = %v, want unauthorized", err)
	}
	clock.Store(fresh.ExpiresAt.Add(time.Second).UnixNano())
	if _, err := loadMacAccessSession(t.Context(), dir, sel, secrets, client, now); !errors.Is(err, errMacGrantRevoked) {
		t.Fatalf("refresh after disabling account = %v, want revoked", err)
	}
}

// Both Macs pair at the same instant. One reconnects just inside the grace
// period; the second first reaches the real HTTPS renewal route at day seven.
func TestMacControllerSevenDayOfflineBoundary(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	origin := "https://" + server.Listener.Addr().String()
	db, _ := claudeControllerDB(t, origin)
	store := auth.NewStore(db)
	start := time.Now().UTC()
	var clock atomic.Int64
	clock.Store(start.UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	server.Config.Handler = web.NewWorkspaceSSHAPI(db, &proxy.Registry{}, nil, nil, now, origin, nil)
	server.StartTLS()
	for _, tc := range []struct {
		gap     time.Duration
		expired bool
	}{{7*24*time.Hour - time.Second, false}, {7 * 24 * time.Hour, true}} {
		var tokens auth.HelperTokens
		err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
			var err error
			tokens, err = store.IssueHelperDevice(t.Context(), tx, "desktop-session", "Test Mac", start)
			return err
		})
		if err != nil {
			t.Fatalf("creating device for %v boundary: %v", tc.gap, err)
		}
		clock.Store(start.Add(tc.gap).UnixNano())
		sel := helperSelection{Origin: origin, KeychainSlot: "test-slot", AccountID: tokens.AccountID}
		saved := switchTestSlots{sel.KeychainSlot: {DeviceID: tokens.DeviceID, Credential: tokens.Credential, RefreshToken: tokens.RefreshToken, AccountID: tokens.AccountID, ExpiresAt: tokens.ExpiresAt}}
		result, err := loadMacAccessSession(t.Context(), t.TempDir(), sel, saved, server.Client(), now)
		if tc.expired {
			if !errors.Is(err, errMacGrantExpired) || !saved[sel.KeychainSlot].GrantExpired {
				t.Errorf("controller response at day 7 = %v, want expired grant remembered", err)
			}
		} else if err != nil || !result.validAt(now()) || result.DeviceID != tokens.DeviceID {
			t.Errorf("refresh just before day 7 = %v, want renewed access to same grant", err)
		}
	}
}
