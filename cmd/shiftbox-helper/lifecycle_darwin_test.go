package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if got.Pairing != "Pairing required" || !got.NeedsAttention || got.PairAction != "Pair Helper…" ||
		!strings.Contains(got.Detail, got.PairAction) || !strings.Contains(got.Detail, "sign-in window") ||
		!got.LoginSettings || got.StartupStatus != h.startupStatus {
		t.Errorf("refresh with inaccessible legacy pairing = %+v, want pairing guidance and login settings", got)
	}
	if requests != 0 || readSSHConfigFixture(t, paths.ConfigFile) != before || h.selected.Generation != 0 {
		t.Fatalf("denied refresh made %d requests or changed the saved state, want untouched aliases and selection", requests)
	}
	h.store = &memoryHelperStore{origin: origin, session: helperSession{
		AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour),
	}}
	h.refresh(t.Context())
	if got := h.menu.snapshot(); got.Pairing != "Paired" || requests == 0 || h.selected.Generation == 0 {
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
