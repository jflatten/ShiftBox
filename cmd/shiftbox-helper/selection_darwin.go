package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// A selection identifies one approved pairing without storing its bearer. Old
// installations use their controller origin as their Keychain account name.
type helperSelection struct {
	Generation   uint64 `json:"generation"`
	Origin       string `json:"origin"`
	AccountID    string `json:"accountId"`
	KeychainSlot string `json:"keychainSlot"`
}

func (s helperSelection) validate() error {
	origin, err := canonicalSSHOrigin(s.Origin)
	if err != nil || origin != s.Origin || s.Generation == 0 ||
		s.AccountID == "" || len(s.AccountID) > 128 || strings.IndexFunc(s.AccountID, unicode.IsControl) >= 0 ||
		s.KeychainSlot == "" || strings.IndexFunc(s.KeychainSlot, unicode.IsControl) >= 0 {
		return errors.New("invalid committed ShiftBox helper selection")
	}
	return nil
}

// loadHelperSelection never prompts. The menu handles user-initiated entry
// for a portable helper. Reading a legacy origin retains its Keychain lookup.
func loadHelperSelection(configured, executable, dataDir string) (helperSelection, error) {
	saved, err := committedMacSelection(dataDir)
	if err != nil {
		return helperSelection{}, err
	}

	if configured != "" {
		origin, err := canonicalSSHOrigin(configured)
		if err != nil {
			return helperSelection{}, err
		}
		if origin != saved.Origin {
			return helperSelection{Origin: origin, KeychainSlot: origin}, nil
		}
	}
	if saved.Origin != "" {
		return saved, nil
	}
	origin, err := bundledHelperOrigin(executable)
	if err != nil {
		return helperSelection{}, err
	}
	if origin == "" {
		legacy, err := os.ReadFile(filepath.Join(dataDir, "controller-origin"))
		if errors.Is(err, os.ErrNotExist) {
			return helperSelection{}, nil
		}
		if err != nil {
			return helperSelection{}, err
		}
		origin, err = canonicalSSHOrigin(strings.TrimSpace(string(legacy)))
		if err != nil {
			return helperSelection{}, err
		}
	}
	return helperSelection{Origin: origin, KeychainSlot: origin}, nil
}

func committedMacSelection(dir string) (helperSelection, error) {
	var saved helperSelection
	file, err := os.Open(filepath.Join(dir, "selection.json"))
	if errors.Is(err, os.ErrNotExist) {
		return helperSelection{}, nil
	}
	if err != nil {
		return helperSelection{}, fmt.Errorf("open helper selection: %w", err)
	}
	defer file.Close()
	if err := readHelperResponse(file, &saved, 16<<10); err != nil {
		return helperSelection{}, fmt.Errorf("read helper selection: %w", err)
	}
	return saved, saved.validate()
}

func saveHelperSelection(dataDir string, selection helperSelection) error {
	if err := selection.validate(); err != nil {
		return err
	}
	return writeHelperState(filepath.Join(dataDir, "selection.json"), selection)
}

// Write and sync the new record before replacing the pathname. A reader can
// use the old or new generation even when the GUI exits during a transition.
func writeHelperState(path string, value any) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".helper-state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(value); err != nil {
		file.Close()
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

// Adopt the original per-origin credential in place. Existing proxy processes
// keep their original access and the updater can bind to a committed generation.
func adoptLegacyMacPairing(ctx context.Context, dir string, current helperSelection, session helperSession, now time.Time) (helperSelection, error) {
	if current.Generation != 0 || current.Origin == "" || !session.validAt(now) {
		return current, nil
	}
	gate, err := lockMacAdmission(ctx, dir)
	if err != nil {
		return current, err
	}
	defer gate.close()
	saved, err := committedMacSelection(dir)
	if err != nil {
		return current, err
	}
	if saved.Generation != 0 {
		// A command-line override is scoped to that invocation.
		if saved.Origin == current.Origin {
			return saved, nil
		}
		return current, nil
	}
	if _, err := os.Lstat(filepath.Join(dir, "switch.json")); !errors.Is(err, os.ErrNotExist) {
		return current, errors.New("previous controller change needs recovery")
	}
	next := helperSelection{Origin: current.Origin, Generation: 1, AccountID: session.AccountID, KeychainSlot: current.KeychainSlot}
	if err := saveHelperSelection(dir, next); err != nil {
		return current, err
	}
	return next, nil
}
