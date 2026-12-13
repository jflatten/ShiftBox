package main

import (
	"sync"
	"time"
)

// helperMenuObservation contains display information the background runner can
// make available without blocking AppKit on a controller or Keychain read.
type helperMenuObservation struct {
	Origin            string
	AccountLabel      string
	Pairing           string
	Connection        string
	HelperVersion     string
	ControllerVersion string
	ObservedAt        time.Time
	lastSeen          time.Time
	Compatibility     string
	StartupStatus     string
	Detail            string
	UpdateAvailable   bool
	UpdateStatus      string
	RetryAvailable    bool
	LoginSettings     bool
}

type helperMenuSnapshot struct {
	helperMenuObservation
	PairAction     string
	NeedsAttention bool
	LastSeen       time.Time
}

type controllerObservation struct {
	version string
	at      time.Time
}

type helperMenuState struct {
	mu      sync.RWMutex
	current helperMenuSnapshot
	seen    map[string]controllerObservation
	notify  func()
}

// publish replaces the complete visible state. A release learned while
// connected is retained strictly under the origin that supplied it.
func (m *helperMenuState) publish(o helperMenuObservation) {
	m.mu.Lock()

	next := helperMenuSnapshot{helperMenuObservation: o, PairAction: "Pair Helper…", LastSeen: o.lastSeen}
	switch o.Pairing {
	case "Paired":
		next.PairAction = "Re-pair Helper…"
	case "Sign in to continue":
		next.PairAction = "Sign in to continue…"
		next.NeedsAttention = true
	case "Waiting for Keychain":
		next.NeedsAttention = true
	case "Pairing expired", "Pairing revoked":
		next.PairAction = "Re-pair Helper…"
		next.NeedsAttention = true
	case "", "Unpaired", "Pairing required":
		next.NeedsAttention = true
	}
	if o.ControllerVersion != "" && o.Origin != "" && o.Connection == "Connected" {
		if m.seen == nil {
			m.seen = make(map[string]controllerObservation)
		}
		m.seen[o.Origin] = controllerObservation{o.ControllerVersion, o.ObservedAt}
	}
	if o.ControllerVersion == "" {
		next.ControllerVersion = "Unavailable"
		if last, ok := m.seen[o.Origin]; ok && o.Connection == "Offline" {
			next.ControllerVersion = last.version
			next.LastSeen = last.at
		}
	}
	m.current = next
	notify := m.notify
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// setNotify lets the native UI schedule a redraw on its main thread.
func (m *helperMenuState) setNotify(notify func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notify = notify
}

func (m *helperMenuState) snapshot() helperMenuSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}
