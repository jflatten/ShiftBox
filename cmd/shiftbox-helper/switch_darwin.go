package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

var errMacKeychainAccess = errors.New("macOS Keychain access requires user interaction")

var errMacDisconnectRequired = errors.New("switching would disconnect active workspace connections")

// The committed selection is the decision record. While this journal exists,
// new proxies wait for recovery so they cannot use a mismatched alias block.
type macSwitchRecord struct {
	Old           helperSelection     `json:"old"`
	Candidate     helperSelection     `json:"candidate"`
	PreviousBlock []byte              `json:"previousBlock"`
	Eligible      []sshAliasWorkspace `json:"eligible"`
	Disconnect    bool                `json:"disconnect"`
}

func commitMacSwitch(ctx context.Context, dir string, paths sshConfigPaths, store helperCredentialStore, old, candidate helperSelection,
	eligible []sshAliasWorkspace, allowDisconnect bool, now func() time.Time) error {
	if err := candidate.validate(); err != nil {
		return err
	}
	if candidate.Generation != old.Generation+1 || candidate.KeychainSlot == old.KeychainSlot {
		return errors.New("the proposed helper pairing is no longer current")
	}
	gate, err := lockMacAdmission(ctx, dir)
	if err != nil {
		return err
	}
	defer gate.close()
	if _, err := os.Stat(filepath.Join(dir, "switch.json")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("a helper controller change already requires recovery")
	}
	if _, err := os.Lstat(filepath.Join(dir, "update.json")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("a helper update requires recovery")
	}
	committed, err := committedMacSelection(dir)
	if err != nil {
		return err
	}
	if committed != old && (committed.Generation != 0 || old.Generation != 0) {
		return errors.New("the helper pairing changed during approval")
	}
	if _, err := loadProxySession(store, candidate.KeychainSlot, candidate.AccountID, now()); err != nil {
		return err
	}
	oldAccount := old.AccountID
	if old.Generation == 0 && old.KeychainSlot != "" {
		// A pre-menu pairing stored the account only in Keychain. It may
		// already have live leases under its original origin-based slot.
		s, err := store.Load(old.KeychainSlot)
		if err != nil && !errors.Is(err, errNoHelperCredential) && !errors.Is(err, errMacKeychainAccess) {
			return err
		}
		if err == nil {
			oldAccount = s.AccountID
		}
	}
	active, err := gate.active()
	if err != nil {
		return err
	}
	disruptive := active && (old.Origin != candidate.Origin || oldAccount != candidate.AccountID)
	if disruptive && !allowDisconnect {
		return errMacDisconnectRequired
	}
	config, _, err := readSSHUserConfig(paths.ConfigFile)
	if err != nil {
		return err
	}
	_, previous, err := splitSSHManagedBlock(config)
	if err != nil {
		return err
	}
	record := macSwitchRecord{Old: old, Candidate: candidate, PreviousBlock: previous, Eligible: eligible, Disconnect: disruptive}
	if err := writeHelperState(filepath.Join(dir, "switch.json"), record); err != nil {
		return err
	}
	// First reserve the new aliases, then publish the durable selection. An
	// error before the selection changes leaves the original choice in force.
	err = reconcileSSHConfig(paths, candidate.Origin, candidate.AccountID, eligible)
	if err == nil {
		_, err = loadProxySession(store, candidate.KeychainSlot, candidate.AccountID, now())
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = saveHelperSelection(dir, candidate)
	}
	if err != nil {
		return errors.Join(err, gate.finishSwitch(ctx, paths, store, record, now))
	}
	return gate.finishSwitch(ctx, paths, store, record, now)
}

func readMacSwitchRecord(dir string) (macSwitchRecord, error) {
	var record macSwitchRecord
	file, err := os.Open(filepath.Join(dir, "switch.json"))
	if err != nil {
		return record, err
	}
	defer file.Close()
	if err := json.NewDecoder(file).Decode(&record); err != nil {
		return record, fmt.Errorf("read pending controller change: %w", err)
	}
	if err := record.Candidate.validate(); err != nil {
		return record, err
	}
	if record.Candidate.Generation != record.Old.Generation+1 || record.Candidate.KeychainSlot == record.Old.KeychainSlot {
		return record, errors.New("invalid pending controller change")
	}
	return record, nil
}

func recoverMacSwitch(ctx context.Context, dir string, paths sshConfigPaths, store helperCredentialStore, now func() time.Time) error {
	// A new update runner must report local health while the incumbent worker
	// still holds admission. No switch journal means there is nothing to repair.
	if _, err := os.Lstat(filepath.Join(dir, "switch.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	gate, err := lockMacAdmission(ctx, dir)
	if err != nil {
		return err
	}
	defer gate.close()
	record, err := readMacSwitchRecord(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return gate.finishSwitch(ctx, paths, store, record, now)
}

func (g *macAdmission) finishSwitch(ctx context.Context, paths sshConfigPaths, store helperCredentialStore, record macSwitchRecord, now func() time.Time) error {
	selected, err := committedMacSelection(g.dir)
	if err != nil {
		return err
	}
	retired := record.Candidate.KeychainSlot
	switch {
	case selected == record.Candidate:
		account, eligible := selected.AccountID, record.Eligible
		if _, err := loadProxySession(store, selected.KeychainSlot, account, now()); errors.Is(err, errSSHSignInRequired) {
			// The browser approval can expire across an interrupted commit.
			account, eligible = "", nil
		} else if err != nil && !errors.Is(err, errMacKeychainAccess) {
			return err
		}
		// A locked item leaves the previously approved aliases in place.
		// Each new connection still requires the selected account's credential.
		if err := reconcileSSHConfig(paths, selected.Origin, account, eligible); err != nil {
			return err
		}
		if record.Disconnect {
			if err := g.disconnect(ctx); err != nil {
				return err
			}
		}
		retired = record.Old.KeychainSlot
	case selected == record.Old || (selected.Generation == 0 && record.Old.Generation == 0):
		block := record.PreviousBlock
		if record.Old.KeychainSlot != "" {
			s, err := store.Load(record.Old.KeychainSlot)
			if errors.Is(err, errNoHelperCredential) || (err == nil && !s.validAt(now())) {
				block = nil
			} else if err != nil && !errors.Is(err, errMacKeychainAccess) {
				return err
			}
		}
		if err := restoreMacSSHBlock(paths, block); err != nil {
			return err
		}
	default:
		return errors.New("pending controller change does not match the saved pairing")
	}
	if retired != "" {
		// A prior ad-hoc build may own this item. The new selection already
		// points elsewhere; leave the protected credential in its Keychain.
		_, err := store.Load(retired)
		if err == nil {
			err = store.Remove(retired)
		}
		if err != nil && !errors.Is(err, errNoHelperCredential) && !errors.Is(err, errMacKeychainAccess) {
			return err
		}
	}
	return os.Remove(filepath.Join(g.dir, "switch.json"))
}

// Leave personal SSH edits made during the switch intact. Restore only the
// helper-owned block to the latest contents of the resolved config target.
func restoreMacSSHBlock(paths sshConfigPaths, block []byte) error {
	if err := os.MkdirAll(filepath.Dir(paths.AliasStateFile), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(paths.AliasStateFile+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockAliases(lock); err != nil {
		return err
	}
	path, err := sshConfigTarget(paths.ConfigFile)
	if err != nil {
		return err
	}
	current, mode, err := readSSHUserConfig(path)
	if err != nil {
		return err
	}
	personal, managed, err := splitSSHManagedBlock(current)
	if err != nil || bytes.Equal(block, managed) {
		return err
	}
	return writeSSHFile(path, current, append(bytes.Clone(block), personal...), mode, &paths)
}

// discardMacCandidate is safe after an uncertain commit or a canceled
// confirmation: neither an active nor a journal-referenced slot is discarded.
func discardMacCandidate(dir string, store helperCredentialStore, slot string) error {
	if slot == "" {
		return nil
	}
	gate, err := lockMacAdmission(context.Background(), dir)
	if err != nil {
		return err
	}
	defer gate.close()
	selected, err := committedMacSelection(dir)
	if err != nil || selected.KeychainSlot == slot {
		return err
	}
	record, err := readMacSwitchRecord(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if record.Old.KeychainSlot == slot || record.Candidate.KeychainSlot == slot {
		return nil
	}
	return store.Remove(slot)
}
