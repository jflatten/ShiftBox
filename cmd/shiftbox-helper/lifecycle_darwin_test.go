package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type deniedMacCredentialStore struct{ helperCredentialStore }

func (deniedMacCredentialStore) Load(string) (helperSession, error) {
	return helperSession{}, errMacKeychainAccess
}

// An older app's Keychain entry can exist before its account is known.
// Startup and wake must keep the menu usable until the pairing is readable.
func TestMacRefreshDeniedKeychain(t *testing.T) {
	const origin = "https://legacy.test"
	paths := sshConfigFixture(t)
	if err := reconcileSSHConfig(paths, origin, "owner", []sshAliasWorkspace{{ID: "live", Name: "Live"}}); err != nil {
		t.Fatal(err)
	}
	before := readSSHConfigFixture(t, paths.ConfigFile)
	h := macHelper{
		selected: helperSelection{Origin: origin, KeychainSlot: origin},
		store:    deniedMacCredentialStore{}, paths: paths, dataDir: t.TempDir(), now: time.Now,
		startupStatus: "Allow ShiftBox in Login Items to start at login", loginSettings: true,
	}
	requests := 0
	h.client = &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("network is unavailable")
	})}
	h.refresh(t.Context())
	h.action(t.Context(), "wake", "")
	got := h.menu.snapshot()
	if got.Pairing != "Waiting for Keychain" || !got.NeedsAttention ||
		!strings.Contains(got.Detail, "Keychain") || strings.Contains(got.Detail, "sign-in window") ||
		!got.LoginSettings || got.StartupStatus != h.startupStatus {
		t.Errorf("refresh with inaccessible legacy pairing = %+v, want pairing guidance and login settings", got)
	}
	if requests != 0 || readSSHConfigFixture(t, paths.ConfigFile) != before || h.selected.Generation != 0 {
		t.Fatalf("denied refresh made %d requests or changed the saved state, want untouched aliases and selection", requests)
	}
	h.store = &memoryHelperStore{origin: origin, session: helperSession{
		AccountID: "owner", AccountLabel: "alex@example.test", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour),
	}}
	h.refresh(t.Context())
	if got := h.menu.snapshot(); got.Pairing != "Paired" || got.AccountLabel != "alex@example.test" || requests == 0 || h.selected.Generation == 0 {
		t.Errorf("refresh after Keychain access returns = %+v, requests %d, want existing pairing adopted", got, requests)
	}
}

// TestMacLoginNeedsApprovalQuietly covers revoked and expired sessions at
// login. Neither case may surprise a user by opening a sign-in browser tab.
func TestMacLoginNeedsApprovalQuietly(t *testing.T) {
	for _, expired := range []bool{false, true} {
		now := time.Now()
		session := helperSession{Credential: strings.Repeat("A", 43), AccountID: "account", ExpiresAt: now.Add(time.Hour)}
		if expired {
			session.ExpiresAt = now
		}
		h := macHelper{
			selected: helperSelection{Origin: "https://login.test", AccountID: "account", KeychainSlot: "slot", Generation: 1},
			store:    &memoryHelperStore{origin: "slot", session: session},
			dataDir:  t.TempDir(), paths: sshConfigFixture(t), now: func() time.Time { return now },
			client: &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
				if expired {
					t.Errorf("refresh(expired) requested %s, want local expiry before network", r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			})},
			authenticate: func(context.Context, string) (string, error) {
				t.Error("refresh at login opened a browser, want quiet recovery")
				return "", context.Canceled
			},
		}
		h.refresh(t.Context())
		got := h.menu.snapshot()
		if !got.NeedsAttention || got.PairAction != "Re-pair Helper…" {
			t.Errorf("refresh(expired=%v) = %+v, want attention and re-pair command", expired, got)
		}
	}
}

// TestMacWakeRestoresConnection checks a transient network loss retains the
// pairing and a later wake refreshes aliases and connectivity without sign-in.
func TestMacWakeRestoresConnection(t *testing.T) {
	now := time.Now()
	online := false
	h := macHelper{
		selected: helperSelection{Origin: "https://wake.test", AccountID: "account", KeychainSlot: "slot", Generation: 1},
		store:    &memoryHelperStore{origin: "slot", session: helperSession{Credential: strings.Repeat("A", 43), AccountID: "account", ExpiresAt: now.Add(time.Hour)}},
		dataDir:  t.TempDir(), paths: sshConfigFixture(t), now: func() time.Time { return now },
		client: &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
			if !online {
				return nil, errors.New("network is unavailable")
			}
			if r.URL.Path != "/api/v1/ssh/workspaces" {
				return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"items":[{"id":"workspace","name":"Recovered"}]}`))}, nil
		})},
		authenticate: func(context.Context, string) (string, error) {
			t.Error("background recovery opened a browser, want quiet refresh")
			return "", context.Canceled
		},
	}
	h.refresh(t.Context())
	if got := h.menu.snapshot(); got.Connection != "Offline" || got.Pairing != "Paired" {
		t.Errorf("refresh(unreachable) = %+v, want Offline and existing pairing", got)
	}
	online = true
	h.action(t.Context(), macMenuCommand("wake"), "")
	if got := h.menu.snapshot(); got.Connection != "Connected" || got.Pairing != "Paired" {
		t.Errorf("action(wake) = %+v, want Connected and Paired", got)
	}
	if got := readSSHConfigFixture(t, h.paths.ConfigFile); !strings.Contains(got, "Host shiftbox-recovered") {
		t.Errorf("SSH config after wake = %q, want recovered alias", got)
	}
}

// TestMacPortableMenuPairingAndStartupNotice verifies that an unconfigured
// install stays interactive on launch failures and opens only the chosen URL.
func TestMacPortableMenuPairingAndStartupNotice(t *testing.T) {
	for _, tc := range []struct{ startup, browser string }{
		{startup: "Allow ShiftBox in Login Items to start at login"},
		{browser: "Browser connection port is already in use"},
	} {
		var opens []string
		h := macHelper{store: &memoryHelperStore{}, paths: sshConfigFixture(t), dataDir: t.TempDir(), now: time.Now, client: managedPairingClient(t, 3, nil), startupStatus: tc.startup, browserNotice: tc.browser,
			authenticate: func(_ context.Context, target string) (string, error) {
				opens = append(opens, target)
				return "", context.Canceled
			},
		}
		h.refresh(t.Context())
		h.action(t.Context(), macMenuCommand("pair"), "")
		if got := h.menu.snapshot(); !got.NeedsAttention || got.StartupStatus != tc.startup || got.Detail != tc.browser || len(opens) != 0 {
			t.Fatalf("portable menu after cancel = %+v, browser opens %d; want attention, startup guidance and zero opens", got, len(opens))
		}
		h.action(t.Context(), macMenuCommand("pair"), "https://portable.test")
		if len(opens) != 1 {
			t.Fatalf("action(pair with origin) opened %d browser tabs, want one", len(opens))
		}
		approval, err := url.Parse(opens[0])
		if err != nil || approval.Scheme != "https" || approval.Host != "portable.test" || approval.Path != "/account/helper/" {
			t.Errorf("pair approval target = %v, %v; want portable controller approval", approval, err)
		}
	}
}

// TestMacFirstPairUsesBundledController lets the user approve their first
// pairing for a deployment-specific package without typing its HTTPS origin.
func TestMacFirstPairUsesBundledController(t *testing.T) {
	executable := helperOriginFixture(t, `{"origin":"https://bundled.test"}`)
	dir := t.TempDir()
	selection, err := loadHelperSelection("", executable, dir)
	if err != nil {
		t.Fatal(err)
	}
	opened := false
	h := macHelper{
		selected: selection, client: managedPairingClient(t, 3, nil), store: &memoryHelperStore{}, dataDir: dir, paths: sshConfigFixture(t), now: time.Now,
		authenticate: func(_ context.Context, target string) (string, error) {
			opened = true
			u, err := url.Parse(target)
			if err != nil || u.Scheme != "https" || u.Host != "bundled.test" || u.Path != "/account/helper/" {
				t.Errorf("action(first bundled pair) opened %v, %v; want approved bundled controller", u, err)
			}
			return "", context.Canceled
		},
	}
	h.refresh(t.Context())
	if opened {
		t.Fatal("refresh(bundled origin) opened browser; want quiet startup")
	}
	h.action(t.Context(), macMenuCommand("pair"), "")
	if !opened {
		t.Error("action(first bundled pair) opened zero tabs; want bundled controller approval")
	}
}

// TestMacDuplicateRunnerLock protects login/first-open races from running two
// menu apps or competing for the user's browser pairing flow.
func TestMacDuplicateRunnerLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.lock")
	first, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })
	if err := lockRunner(first); err != nil {
		t.Fatalf("lockRunner(first) = %v, want acquired", err)
	}
	second, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	if err := lockRunner(second); !lockBusy(err) {
		t.Errorf("lockRunner(second) = %v, want busy", err)
	}
}

// A paired Mac starts polling before its VPN route is available. A retry must
// restore its aliases promptly and subsequent healthy polling must slow down.
func TestMacControllerPollingAfterLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var online atomic.Bool
		var attempts atomic.Int32
		const slot = "paired-slot"
		h := macHelper{
			wakeRefreshed: make(chan struct{}, 1),
			selected:      helperSelection{Origin: "https://controller.test", AccountID: "owner", KeychainSlot: slot, Generation: 1},
			store: &memoryHelperStore{origin: slot, session: helperSession{
				AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour),
			}},
			dataDir: t.TempDir(), paths: sshConfigFixture(t), now: time.Now,
			client: &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != helperDiscoveryPath {
					return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
				}
				attempts.Add(1)
				if !online.Load() {
					return nil, &net.DNSError{Err: "test VPN route unavailable", Name: r.URL.Host}
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"items":[{"id":"workspace","name":"Recovered"}]}`))}, nil
			})},
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go h.pollController(ctx)
		synctest.Wait()
		if got := h.menu.snapshot(); got.Connection != "Offline" || got.Pairing != "Paired" || attempts.Load() != 1 {
			t.Fatalf("initial poll = %s/%s in %d attempts, want Offline/Paired in 1", got.Connection, got.Pairing, attempts.Load())
		}
		online.Store(true)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := h.menu.snapshot(); got.Connection != "Connected" || got.Pairing != "Paired" || attempts.Load() != 2 {
			t.Fatalf("poll after route recovery = %s/%s in %d attempts, want Connected/Paired in 2", got.Connection, got.Pairing, attempts.Load())
		}
		if got := readSSHConfigFixture(t, h.paths.ConfigFile); !strings.Contains(got, "Host shiftbox-recovered") {
			t.Fatalf("config after recovery = %q, want workspace alias", got)
		}
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if attempts.Load() != 2 {
			t.Fatalf("discovery requests after 29s online = %d, want 2", attempts.Load())
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if attempts.Load() != 3 {
			t.Errorf("discovery requests after 30s online = %d, want 3", attempts.Load())
		}
		// Wake can discover a missing VPN while the healthy timer still has
		// 30 seconds left. The next retry must use the newly observed state.
		online.Store(false)
		h.action(ctx, "wake", "")
		synctest.Wait()
		if got := h.menu.snapshot().Connection; got != "Offline" {
			t.Fatalf("connection on wake = %s, want Offline", got)
		}
		online.Store(true)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := h.menu.snapshot().Connection; got != "Connected" || attempts.Load() != 5 {
			t.Errorf("poll after wake route recovery = %s in %d attempts, want Connected in 5", got, attempts.Load())
		}
	})
}

// A black-holed VPN route can stall the TCP or DNS dial before any controller
// response arrives. Bound that dial while preserving the full response timeout.
func TestMacDiscoveryDialTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil
		base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(30 * time.Second):
				return nil, errors.New("simulated TCP timeout")
			}
		}
		client := helperHTTPClient(&http.Client{Transport: newMacDiscoveryTransport(base)})
		start := time.Now()
		_, err := client.Get("https://controller.test")
		if elapsed := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || elapsed != 3*time.Second || client.Timeout != 15*time.Second {
			t.Errorf("unreachable discovery route returned %v after %s (response timeout %s), want dial timeout after 3s and 15s response timeout", err, elapsed, client.Timeout)
		}
	})
}
