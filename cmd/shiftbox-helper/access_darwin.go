package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// The admission lock serializes joining a session with committing a controller
// switch or replacing the app. A separate shared lock represents actual access
// and is released by the kernel even if a proxy or menu process crashes.
type macAdmission struct {
	dir  string
	lock *os.File
}

func lockMacAdmission(ctx context.Context, dir string) (*macAdmission, error) {
	file, err := macLockFile(dir, "access-admission.lock")
	if err != nil {
		return nil, err
	}
	if err := waitMacLock(ctx, file, unix.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return &macAdmission{dir: dir, lock: file}, nil
}

func (g *macAdmission) close() { g.lock.Close() }

func macLockFile(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0600)
}

func waitMacLock(ctx context.Context, file *os.File, mode int) error {
	for ctx.Err() == nil {
		err := unix.Flock(int(file.Fd()), mode|unix.LOCK_NB)
		if !lockBusy(err) && !errors.Is(err, unix.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	return ctx.Err()
}

func (g *macAdmission) active() (bool, error) {
	return g.affectedByUpdate(true)
}

// Legacy helpers, the retiring runner's browser/Claude handoffs, and proxies
// still preparing a connection all hold the original lifetime lock. Only an
// independent proxy that finished TLS authentication and host pinning can rely
// solely on the relay lock during same-path replacement.
func (g *macAdmission) affectedByUpdate(relocating bool) (bool, error) {
	active, err := g.lockOccupied("access-lifetime.lock")
	if active || err != nil || !relocating {
		return active, err
	}
	return g.lockOccupied("access-relay.lock")
}

func (g *macAdmission) lockOccupied(name string) (bool, error) {
	file, err := macLockFile(g.dir, name)
	if err != nil {
		return false, err
	}
	defer file.Close()
	err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if lockBusy(err) {
		return true, nil
	}
	return false, err
}

// disconnect is reserved for a confirmed, disruptive selection change. The
// caller holds admission until commit, so the pulse only reaches older leases.
func (g *macAdmission) disconnect(ctx context.Context) error {
	if err := writeHelperState(filepath.Join(g.dir, "access-disconnect"), uuid.NewString()); err != nil {
		return err
	}
	for _, name := range []string{"access-lifetime.lock", "access-relay.lock"} {
		lifetime, err := macLockFile(g.dir, name)
		if err != nil {
			return err
		}
		err = waitMacLock(ctx, lifetime, unix.LOCK_EX)
		lifetime.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func readDisconnectPulse(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// claimMacAccess validates the scope and joins its lifetime under admission.
// Claude supplies the generation it checked; standalone proxies supply the
// origin/account captured in their generated SSH stanza.
func claimMacAccess(ctx context.Context, dir, executable, origin, account string, expected *uint64) (context.Context, helperSelection, func(), error) {
	lease, selected, err := acquireMacLease(ctx, dir, executable, origin, account, expected, false)
	return lease.ctx, selected, lease.release, err
}

func claimMacSharedLock(ctx context.Context, dir, name string) (*os.File, error) {
	file, err := macLockFile(dir, name)
	if err != nil {
		return nil, err
	}
	if err := waitMacLock(ctx, file, unix.LOCK_SH); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func acquireMacLease(ctx context.Context, dir, executable, origin, account string, expected *uint64, independent bool) (sshProxyAccess, helperSelection, error) {
	gate, err := lockMacAdmission(ctx, dir)
	if err != nil {
		return sshProxyAccess{}, helperSelection{}, err
	}
	defer gate.close()
	for _, journal := range []string{"switch.json", "update.json"} {
		if _, err := os.Lstat(filepath.Join(dir, journal)); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				err = errors.New("ShiftBox is recovering a helper change; retry the connection")
			}
			return sshProxyAccess{}, helperSelection{}, err
		}
	}
	selected, err := loadHelperSelection("", executable, dir)
	if err != nil {
		return sshProxyAccess{}, helperSelection{}, err
	}
	if account == "" || origin == "" || origin != selected.Origin || (selected.AccountID != "" && account != selected.AccountID) ||
		(expected != nil && *expected != selected.Generation) {
		return sshProxyAccess{}, helperSelection{}, errSSHSignInRequired
	}
	path := filepath.Join(dir, "access-disconnect")
	pulse, err := readDisconnectPulse(path)
	if err != nil {
		return sshProxyAccess{}, helperSelection{}, err
	}
	file, err := claimMacSharedLock(ctx, dir, "access-lifetime.lock")
	if err != nil {
		return sshProxyAccess{}, helperSelection{}, err
	}
	var relay *os.File
	if independent {
		relay, err = claimMacSharedLock(ctx, dir, "access-relay.lock")
		if err != nil {
			file.Close()
			return sshProxyAccess{}, helperSelection{}, err
		}
	}
	access, cancel := context.WithCancel(ctx)
	go func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-access.Done():
				return
			case <-tick.C:
				current, err := readDisconnectPulse(path)
				if err == nil && !bytes.Equal(pulse, current) {
					cancel()
					return
				}
			}
		}
	}()
	lease := sshProxyAccess{ctx: access, dir: dir, slot: selected.KeychainSlot, release: func() {
		cancel()
		file.Close()
		if relay != nil {
			relay.Close()
		}
	}}
	if independent {
		lease.established = func() { file.Close() }
	}
	return lease, selected, nil
}

func claimProxyAccess(ctx context.Context, origin, account string) (sshProxyAccess, error) {
	executable, err := currentHelperExecutable()
	if err != nil {
		return sshProxyAccess{}, err
	}
	_, dir, err := helperPaths(executable)
	if err != nil {
		return sshProxyAccess{}, err
	}
	access, _, err := acquireMacLease(ctx, dir, executable, origin, account, nil, true)
	if err != nil {
		return sshProxyAccess{}, fmt.Errorf("admit ShiftBox workspace connection: %w", err)
	}
	return access, nil
}
