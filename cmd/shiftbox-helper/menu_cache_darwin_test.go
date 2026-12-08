//go:build darwin && cgo

package main

import (
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// An offline restart may restore only display data from the selected origin.
// Cached offers never enable an update or imply current protocol compatibility.
func TestMacMenuOfflineRestart(t *testing.T) {
	dir := t.TempDir()
	initial := &macHelper{dataDir: dir}
	at := time.Now().UTC().Truncate(time.Second)
	initial.publishObservedMenu(helperMenuObservation{Origin: "https://a.test", Connection: "Connected", ControllerVersion: "A12", ObservedAt: at, UpdateAvailable: true, Compatibility: "Compatible"})
	for _, tc := range []struct {
		origin, version string
		cached          bool
	}{
		{"https://a.test", "A12", true}, {"https://b.test", "Unavailable", false},
	} {
		restarted := &macHelper{dataDir: dir}
		restarted.publishObservedMenu(helperMenuObservation{Origin: tc.origin, Connection: "Offline"})
		got := restarted.menu.snapshot()
		if got.ControllerVersion != tc.version || got.LastSeen.Equal(at) != tc.cached || got.UpdateAvailable || got.Compatibility == "Compatible" {
			t.Errorf("offline restart at %s: %+v", tc.origin, got)
		}
	}
}

// A controller presenting an untrusted certificate is reachable. Treating it
// as offline would display a stale release as the response to a trust failure.
func TestMacMenuRejectsInvalidServerCertificate(t *testing.T) {
	h := macHelper{selected: helperSelection{Origin: "https://bad-tls.test", Generation: 1, KeychainSlot: "slot", AccountID: "owner"},
		store:   &memoryHelperStore{origin: "slot", session: helperSession{AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}},
		dataDir: t.TempDir(), paths: sshConfigFixture(t), now: time.Now,
		client: &http.Client{Transport: claudeTestTransport(func(*http.Request) (*http.Response, error) {
			return nil, &tls.CertificateVerificationError{Err: errors.New("unrecognized certificate issuer")}
		})},
	}
	h.refresh(t.Context())
	got := h.menu.snapshot()
	if got.Connection == "Offline" || got.UpdateAvailable || got.Detail == "" {
		t.Fatalf("untrusted controller rendered %+v", got)
	}
}

// Older workspace discovery reports policy blocks as 401. The current release
// route can distinguish a still-paired restricted account from a revoked login.
func TestMacMenuDiscoveryAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name            string
		status          int
		pairing, detail string
	}{
		{"blocked by policy", 403, "Paired", "cannot read helper updates"},
		{"revoked", 401, "Pairing revoked", "Re-pair"},
		{"legacy", 404, "Pairing revoked", "does not report"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := macHelper{selected: helperSelection{Origin: "https://controller.test", Generation: 1, KeychainSlot: "slot", AccountID: "owner"},
				store:   &memoryHelperStore{origin: "slot", session: helperSession{AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}},
				dataDir: t.TempDir(), paths: sshConfigFixture(t), now: time.Now,
				client: &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
					status := http.StatusUnauthorized
					if r.URL.Path == helperReleasePath {
						status = tc.status
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
				})},
			}
			h.refresh(t.Context())
			got := h.menu.snapshot()
			if got.Pairing != tc.pairing || got.Connection != "Connected" || got.UpdateAvailable || !strings.Contains(got.Detail, tc.detail) {
				t.Fatalf("discovery 401 + metadata %d rendered %+v", tc.status, got)
			}
		})
	}
}
