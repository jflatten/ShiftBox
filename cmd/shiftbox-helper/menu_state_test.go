package main

import (
	"sync"
	"testing"
	"time"
)

// An absent, expired or revoked pairing stays actionable even before any network request succeeds.
func TestMenuSnapshotPairingAttention(t *testing.T) {
	for _, tc := range []struct {
		origin, pairing, action string
		attention               bool
	}{
		{"", "Unpaired", "Pair Helper…", true},
		{"https://a.test", "Unpaired", "Pair Helper…", true},
		{"https://a.test", "Pairing expired", "Re-pair Helper…", true},
		{"https://a.test", "Pairing revoked", "Re-pair Helper…", true},
		{"https://a.test", "Paired", "Re-pair Helper…", false},
	} {
		var state helperMenuState
		state.publish(helperMenuObservation{Origin: tc.origin, Pairing: tc.pairing, HelperVersion: "A1"})
		got := state.snapshot()
		if got.PairAction != tc.action || got.NeedsAttention != tc.attention || got.ControllerVersion != "Unavailable" || got.HelperVersion != "A1" {
			t.Errorf("snapshot(%q, %q) = %+v, want %q, attention %t, unavailable controller and helper A1", tc.origin, tc.pairing, got, tc.action, tc.attention)
		}
	}
}

// Opening the menu offline reads the last release observed at this controller only.
func TestMenuSnapshotOfflineController(t *testing.T) {
	var state helperMenuState
	observed := time.Unix(1000, 0)
	state.publish(helperMenuObservation{Origin: "https://a.test", Pairing: "Paired", Connection: "Connected", ControllerVersion: "A10", ObservedAt: observed})
	state.publish(helperMenuObservation{Origin: "https://a.test", Pairing: "Paired", Connection: "Offline"})
	got := state.snapshot()
	if got.ControllerVersion != "A10" || !got.LastSeen.Equal(observed) || got.Connection != "Offline" {
		t.Errorf("snapshot(offline A) = %+v, want Offline with A10 last seen at %v", got, observed)
	}
	state.publish(helperMenuObservation{Origin: "https://b.test", Pairing: "Paired", Connection: "Offline"})
	got = state.snapshot()
	if got.ControllerVersion != "Unavailable" || !got.LastSeen.IsZero() {
		t.Errorf("snapshot(offline B) = %+v, want unavailable release and no last-seen time", got)
	}
}

// A menu opened during refresh must never combine one controller's address with another release.
func TestMenuSnapshotConcurrentRefresh(t *testing.T) {
	var state helperMenuState
	var writers sync.WaitGroup
	for _, host := range []string{"a", "b"} {
		writers.Go(func() {
			for range 100 {
				state.publish(helperMenuObservation{Origin: "https://" + host + ".test", Connection: "Connected", ControllerVersion: host, ObservedAt: time.Unix(1000, 0)})
				got := state.snapshot()
				if got.Origin != "https://"+got.ControllerVersion+".test" {
					t.Errorf("snapshot(during refresh) = %+v, want matching origin and release", got)
					return
				}
			}
		})
	}
	writers.Wait()
}
