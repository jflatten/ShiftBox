package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type switchTestSlots map[string]helperSession

func (m switchTestSlots) Load(slot string) (helperSession, error) {
	s, ok := m[slot]
	if !ok {
		return helperSession{}, errNoHelperCredential
	}
	return s, nil
}
func (m switchTestSlots) Save(slot string, s helperSession) error { m[slot] = s; return nil }
func (m switchTestSlots) Remove(slot string) error                { delete(m, slot); return nil }

type macSwitchFixture struct {
	dir       string
	paths     sshConfigPaths
	old, next helperSelection
	slots     switchTestSlots
	oldBlock  []byte
	eligible  []sshAliasWorkspace
}

func newMacSwitchFixture(t *testing.T) macSwitchFixture {
	t.Helper()
	f := macSwitchFixture{
		dir: t.TempDir(), paths: sshConfigFixture(t), slots: switchTestSlots{},
		old:      helperSelection{1, "https://old.test", "owner", "old-slot"},
		next:     helperSelection{2, "https://next.test", "next-owner", "next-slot"},
		eligible: []sshAliasWorkspace{{ID: "b", Name: "Next"}},
	}
	for _, s := range []helperSelection{f.old, f.next} {
		f.slots[s.KeychainSlot] = helperSession{Credential: strings.Repeat("A", 43), AccountID: s.AccountID, ExpiresAt: time.Now().Add(time.Hour)}
	}
	target := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(target, []byte("Host personal\n    HostName user.test\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.paths.ConfigFile); err != nil {
		t.Fatal(err)
	}
	if err := saveHelperSelection(f.dir, f.old); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSSHConfig(f.paths, f.old.Origin, f.old.AccountID, []sshAliasWorkspace{{ID: "a", Name: "Previous"}}); err != nil {
		t.Fatal(err)
	}
	original := readSSHConfigFixture(t, f.paths.ConfigFile)
	f.oldBlock = []byte(original[:strings.Index(original, "Host personal")])
	return f
}

// TestMacSwitchConsentAndScope checks the two choices for a disruptive
// same-origin account change, as well as a renewal that can keep a relay live.
func TestMacSwitchConsentAndScope(t *testing.T) {
	for _, renew := range []bool{false, true} {
		f := newMacSwitchFixture(t)
		f.next.Origin = f.old.Origin
		if renew {
			f.next.AccountID = f.old.AccountID
			s := f.slots[f.next.KeychainSlot]
			s.AccountID = f.old.AccountID
			f.slots[f.next.KeychainSlot] = s
		}
		lease, _, release, err := claimMacAccess(t.Context(), f.dir, f.paths.HelperExecutable, f.old.Origin, f.old.AccountID, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		err = commitMacSwitch(t.Context(), f.dir, f.paths, f.slots, f.old, f.next, f.eligible, false, time.Now)
		if !renew {
			if !errors.Is(err, errMacDisconnectRequired) || lease.Err() != nil {
				t.Fatalf("commitMacSwitch(account change) = %v, lease %v; want consent required and live lease", err, lease.Err())
			}
			if old, err := loadHelperSelection("", f.paths.HelperExecutable, f.dir); err != nil || old != f.old {
				t.Fatalf("loadHelperSelection(declined) = %+v,%v; want %+v", old, err, f.old)
			}
			go func() { <-lease.Done(); release() }()
			err = commitMacSwitch(t.Context(), f.dir, f.paths, f.slots, f.old, f.next, f.eligible, true, time.Now)
		}
		if err != nil {
			t.Fatalf("commitMacSwitch(renew=%v) = %v, want success", renew, err)
		}
		if renew && lease.Err() != nil {
			t.Fatalf("renewal canceled existing relay: %v", lease.Err())
		}
		got, err := loadHelperSelection("", f.paths.HelperExecutable, f.dir)
		if err != nil || got != f.next {
			t.Errorf("loadHelperSelection(relaunch) = %+v, %v; want %+v", got, err, f.next)
		}
	}
}

// TestMacSwitchRecoversSelectionAndManagedBlock interrupts each side of the
// durable selection write. Personal edits and the user's symlink survive both.
func TestMacSwitchRecoversSelectionAndManagedBlock(t *testing.T) {
	for _, phase := range []string{"journal", "aliases", "selection"} {
		t.Run(phase, func(t *testing.T) {
			f := newMacSwitchFixture(t)
			journal := macSwitchRecord{Old: f.old, Candidate: f.next, PreviousBlock: f.oldBlock, Eligible: f.eligible}
			if err := writeHelperState(filepath.Join(f.dir, "switch.json"), journal); err != nil {
				t.Fatal(err)
			}
			if phase != "journal" {
				if err := reconcileSSHConfig(f.paths, f.next.Origin, f.next.AccountID, f.eligible); err != nil {
					t.Fatal(err)
				}
			}
			want := f.old
			if phase == "selection" {
				want = f.next
				if err := saveHelperSelection(f.dir, want); err != nil {
					t.Fatal(err)
				}
			}
			personal, err := os.OpenFile(f.paths.ConfigFile, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			const extra = "Host user-added\n    HostName edited.test\n"
			_, err = personal.WriteString(extra)
			if err = errors.Join(err, personal.Close()); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := recoverMacSwitch(t.Context(), f.dir, f.paths, f.slots, time.Now); err != nil {
					t.Fatalf("recoverMacSwitch(%s) = %v, want success", phase, err)
				}
			}
			got, err := loadHelperSelection("", f.paths.HelperExecutable, f.dir)
			if got != want || err != nil {
				t.Fatalf("loadHelperSelection(%s) = %+v,%v; want %+v", phase, got, err, want)
			}
			data := readSSHConfigFixture(t, f.paths.ConfigFile)
			if !strings.Contains(data, want.Origin) || !strings.HasSuffix(data, extra) || !strings.Contains(data, "Host personal\n") {
				t.Errorf("SSH config after recovery(%s) = %q, want expected managed origin and both personal entries", phase, data)
			}
			link, err := os.Lstat(f.paths.ConfigFile)
			if err != nil || link.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("SSH config link after recovery = %v,%v; want symlink", link, err)
			}
			info, err := os.Stat(f.paths.ConfigFile)
			if err != nil || info.Mode().Perm() != 0640 {
				t.Fatalf("SSH config target after recovery = %v,%v; want mode 0640", info, err)
			}
			if _, err := f.slots.Load(want.KeychainSlot); err != nil {
				t.Fatalf("Load(%q) = %v, want retained credential", want.KeychainSlot, err)
			}
		})
	}
}

// TestMacSwitchExpiredCandidatePreservesCurrent prevents an expired approval
// replacing a working pairing after a user spends time considering a switch.
func TestMacSwitchExpiredCandidatePreservesCurrent(t *testing.T) {
	f := newMacSwitchFixture(t)
	before := readSSHConfigFixture(t, f.paths.ConfigFile)
	err := commitMacSwitch(t.Context(), f.dir, f.paths, f.slots, f.old, f.next, f.eligible, true, func() time.Time { return time.Now().Add(2 * time.Hour) })
	if !errors.Is(err, errSSHSignInRequired) {
		t.Errorf("commitMacSwitch(expired) = %v, want sign-in required", err)
	}
	if after := readSSHConfigFixture(t, f.paths.ConfigFile); !bytes.Equal([]byte(before), []byte(after)) {
		t.Errorf("expired commit changed SSH config to %q", after)
	}
}

type lockedMacSwitchSlots struct {
	switchTestSlots
	locked string
}

func (s lockedMacSwitchSlots) Load(slot string) (helperSession, error) {
	if slot == s.locked {
		return helperSession{}, errMacKeychainAccess
	}
	return s.switchTestSlots.Load(slot)
}

// A browser-approved re-pair can replace an unreadable pre-menu pairing. An
// unknown account still needs disconnect consent while a legacy relay is active.
func TestMacRePairLockedLegacyItem(t *testing.T) {
	f := newMacSwitchFixture(t)
	if err := os.Remove(filepath.Join(f.dir, "selection.json")); err != nil {
		t.Fatal(err)
	}
	f.old = helperSelection{Origin: f.old.Origin, KeychainSlot: f.old.Origin}
	f.next.Generation, f.next.Origin = 1, f.old.Origin
	store := lockedMacSwitchSlots{f.slots, f.old.KeychainSlot}
	store.switchTestSlots[store.locked] = f.slots["old-slot"]

	lease, err := claimMacSharedLock(t.Context(), f.dir, "access-lifetime.lock")
	if err != nil {
		t.Fatal(err)
	}
	err = commitMacSwitch(t.Context(), f.dir, f.paths, store, f.old, f.next, f.eligible, false, time.Now)
	if closeErr := lease.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, errMacDisconnectRequired) {
		t.Errorf("commitMacSwitch(active relay, locked legacy item) = %v, want disconnect consent", err)
	}
	if err := commitMacSwitch(t.Context(), f.dir, f.paths, store, f.old, f.next, f.eligible, false, time.Now); err != nil {
		t.Fatalf("commitMacSwitch(locked legacy item) = %v, want success", err)
	}
	if got, err := committedMacSelection(f.dir); err != nil || got != f.next {
		t.Errorf("committedMacSelection(re-pair) = %+v, %v, want %+v", got, err, f.next)
	}
	if _, ok := store.switchTestSlots[store.locked]; !ok {
		t.Error("re-pair removed a Keychain item it could not read")
	}
}

// Recovery before the durable selection write restores the exact saved aliases
// even when macOS cannot grant silent access to the incumbent credential.
func TestMacSwitchRecoveryPreservesLockedIncumbent(t *testing.T) {
	f := newMacSwitchFixture(t)
	store := lockedMacSwitchSlots{f.slots, f.old.KeychainSlot}
	before := readSSHConfigFixture(t, f.paths.ConfigFile)
	record := macSwitchRecord{Old: f.old, Candidate: f.next, PreviousBlock: f.oldBlock, Eligible: f.eligible}
	if err := writeHelperState(filepath.Join(f.dir, "switch.json"), record); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSSHConfig(f.paths, f.next.Origin, f.next.AccountID, f.eligible); err != nil {
		t.Fatal(err)
	}
	if err := recoverMacSwitch(t.Context(), f.dir, f.paths, store, time.Now); err != nil {
		t.Fatalf("recoverMacSwitch(locked incumbent) = %v, want success", err)
	}
	if got := readSSHConfigFixture(t, f.paths.ConfigFile); got != before {
		t.Errorf("SSH config after rollback = %q, want %q", got, before)
	}
	if _, ok := store.switchTestSlots[store.locked]; !ok {
		t.Error("rollback removed the locked incumbent")
	}
}

// If Keychain locks after commit, retain the already-published selection and
// aliases. Finishing the journal lets the menu show that re-pairing is needed.
func TestMacSwitchRecoveryAfterCommittedKeychainLocks(t *testing.T) {
	f := newMacSwitchFixture(t)
	store := lockedMacSwitchSlots{f.slots, f.next.KeychainSlot}
	record := macSwitchRecord{Old: f.old, Candidate: f.next, PreviousBlock: f.oldBlock, Eligible: f.eligible}
	if err := writeHelperState(filepath.Join(f.dir, "switch.json"), record); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSSHConfig(f.paths, f.next.Origin, f.next.AccountID, f.eligible); err != nil {
		t.Fatal(err)
	}
	if err := saveHelperSelection(f.dir, f.next); err != nil {
		t.Fatal(err)
	}
	before := readSSHConfigFixture(t, f.paths.ConfigFile)
	if err := recoverMacSwitch(t.Context(), f.dir, f.paths, store, time.Now); err != nil {
		t.Fatalf("recoverMacSwitch(locked committed pairing) = %v, want success", err)
	}
	if got := readSSHConfigFixture(t, f.paths.ConfigFile); got != before {
		t.Errorf("SSH config after committed recovery = %q, want %q", got, before)
	}
	if _, err := readMacSwitchRecord(f.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("readMacSwitchRecord(after committed recovery) = %v, want missing", err)
	}
}
