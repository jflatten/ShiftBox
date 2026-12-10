//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
	"golang.org/x/sys/unix"
)

type macWorkerInput struct {
	Record    macUpdateRecord
	Session   helperSession
	ParentPID int
}

// The incumbent and the successor receive the bearer only through an inherited
// pipe. Neither the command line nor a file holds the handoff payload.
func startMacUpdateWorker(ctx context.Context, gate *macAdmission, exe, dest, stage string, offer helperrelease.Package, sel helperSelection) error {
	old := macUpdateApp(exe)
	if macUpdateExecutable(old) != exe {
		return errors.New("the helper is not running from its installed app")
	}
	if err := checkUpdateDestination(old, dest); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(gate.dir, "update.json")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("another helper update requires recovery")
	}
	if _, err := os.Lstat(filepath.Join(gate.dir, "switch.json")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("a controller switch requires recovery")
	}
	if err := macVerifySignature(ctx, old, macPublisherTeamID); err != nil {
		return err
	}
	// Freeze credential rotation until the worker has journaled the handoff.
	renewLock, err := lockMacRenewal(ctx, gate.dir)
	if err != nil {
		return err
	}
	defer renewLock.Close()
	s, err := readMacKeychain(sel.KeychainSlot)
	if err != nil {
		return fmt.Errorf("read the current pairing without Keychain interaction: %w", err)
	}
	if !s.validAt(time.Now()) || (sel.AccountID != "" && sel.AccountID != s.AccountID) {
		return errSSHSignInRequired
	}
	sel.AccountID = s.AccountID
	paths, _, err := helperPaths(exe)
	if err != nil {
		return err
	}
	r, err := newMacUpdateRecord(paths, old, dest, stage, offer, sel)
	if err != nil {
		return err
	}
	return spawnMacWorker(ctx, exe, "mac-update-worker", macWorkerInput{r, s, os.Getpid()}, gate.lock)
}

func checkUpdateDestination(old, dest string) error {
	if dest == old {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if dest != macInstallDestination(home) {
		return errors.New("unexpected destination for this user's helper")
	}
	return nil
}

func spawnMacWorker(ctx context.Context, exe, mode string, input macWorkerInput, lock *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return err
	}
	defer clear(payload)
	// Explicit OS pipes permit the parent to close its acknowledgment endpoint
	// without tying the detached process lifetime to the menu context.
	inR, inW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer inR.Close()
	defer inW.Close()
	ackR, ackW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer ackR.Close()
	defer ackW.Close()
	child := exec.Command(exe, mode)
	child.Stdin = inR
	child.Stdout = ackW
	child.ExtraFiles = []*os.File{lock}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return err
	}
	go func() { _ = child.Wait() }()
	inR.Close()
	ackW.Close()
	deadline := time.Now().Add(20 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = inW.SetWriteDeadline(deadline)
	_ = ackR.SetReadDeadline(deadline)
	if _, err := inW.Write(payload); err != nil {
		_ = child.Process.Kill()
		return err
	}
	inW.Close()
	var ack [1]byte
	if _, err := io.ReadFull(ackR, ack[:]); err != nil || ack[0] != 'Y' {
		_ = child.Process.Kill()
		return errors.New("the update worker could not take ownership")
	}
	return nil
}

func runMacUpdateMaintenance(ctx context.Context, mode string) error {
	exe, err := currentHelperExecutable()
	if err != nil {
		return err
	}
	paths, dir, err := helperPaths(exe)
	if err != nil {
		return err
	}
	switch mode {
	case "mac-update-after-pkg":
		return startInstalledMacPackage(ctx, exe, dir)
	case "mac-update-register", "mac-update-register-move":
		return ensureMacAgentStarted(ctx, macUpdateApp(exe), mode == "mac-update-register-move")
	case "mac-update-handoff":
		var in macWorkerInput
		if err := readPrivateHandoff(&in); err != nil {
			return err
		}
		r, err := readMacUpdateRecord(dir)
		if err != nil {
			return err
		}
		if r.Phase != "exchange" || r.Challenge != in.Record.Challenge || exe != macUpdateExecutable(r.Destination) || in.Session.AccountID != r.Old.AccountID || !in.Session.transferableAt(time.Now()) {
			return errors.New("invalid successor pairing handoff")
		}
		if err := verifyMacUpdateBundle(ctx, r.Destination, r.Offer); err != nil {
			return err
		}
		return saveMacUpdateSlot(r.nextSelection().KeychainSlot, in.Session)
	case "mac-update-worker", "mac-update-recover":
		return runMacWorker(ctx, mode, exe, dir, paths)
	default:
		return errors.New("unknown helper update operation")
	}
}

func readPrivateHandoff(value *macWorkerInput) error {
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("helper update requires a private inherited pipe")
	}
	return readHelperResponse(os.Stdin, value, 2<<20)
}

func runMacWorker(parent context.Context, mode, exe, dir string, paths sshConfigPaths) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	var in macWorkerInput
	if err := readPrivateHandoff(&in); err != nil {
		return err
	}
	if err := in.Record.validate(); err != nil {
		return err
	}
	if err := checkUpdateDestination(in.Record.Original, in.Record.Destination); err != nil {
		return err
	}
	lockName := "access-admission.lock"
	if mode == "mac-update-recover" {
		lockName = "update-worker.lock"
	}
	inherited := os.NewFile(3, lockName)
	if inherited == nil {
		return errors.New("missing inherited helper lock")
	}
	defer inherited.Close()
	unix.CloseOnExec(3)
	held, err := inherited.Stat()
	if err != nil {
		return err
	}
	expected, err := os.Stat(filepath.Join(dir, lockName))
	if err != nil || !os.SameFile(held, expected) {
		return errors.New("incorrect inherited helper lock")
	}
	tx := macUpdateTxn{dir: dir, paths: paths, r: in.Record}
	tx.ops = workerUpdateOps(dir, tx.r)
	if mode == "mac-update-worker" {
		if exe != macUpdateExecutable(tx.r.Original) {
			return errors.New("the worker must be launched by the incumbent")
		}
		owner, err := macLockFile(dir, "update-worker.lock")
		if err != nil {
			return err
		}
		defer owner.Close()
		if err := lockRunner(owner); err != nil {
			return err
		}
		if err := tx.record("prepared"); err != nil {
			return err
		}
	} else {
		old, err := locateMacIncumbent(tx.r)
		if err != nil || exe != macUpdateExecutable(old) {
			return errors.New("recovery requires the working helper")
		}
	}
	if _, err := os.Stdout.Write([]byte{'Y'}); err != nil {
		return err
	}
	_ = os.Stdout.Close()
	// Launchd is allowed to retire the menu cleanly. Wait for that PID to leave
	// before asking the same per-user job to start the new executable.
	if in.ParentPID <= 1 {
		return errors.New("missing incumbent process")
	}
	if err := waitMacUpdate(ctx, func() bool { return errors.Is(unix.Kill(in.ParentPID, 0), unix.ESRCH) }); err != nil {
		return err
	}
	if mode == "mac-update-recover" {
		gate, err := lockMacAdmission(ctx, dir)
		if err != nil {
			return err
		}
		defer gate.close()
		return tx.recover(ctx)
	}
	return tx.execute(ctx, in.Session)
}

func workerUpdateOps(dir string, r macUpdateRecord) macUpdateOps {
	service := fmt.Sprintf("gui/%d/com.shiftbox.local-helper", os.Getuid())
	return macUpdateOps{
		verify: verifyMacUpdateBundle,
		assess: func(ctx context.Context, app string) error {
			// Ask the operating system for its execution decision at the final
			// path before the new executable receives any credential or runs.
			if err := runMacBundleTool(ctx, "/usr/sbin/spctl", "--assess", "--type", "execute", app); err != nil {
				return fmt.Errorf("macOS did not approve the updated helper for execution: %w", err)
			}
			return nil
		},
		handoff: func(ctx context.Context, r macUpdateRecord, s helperSession) error {
			payload, err := json.Marshal(macWorkerInput{Record: r, Session: s})
			if err != nil {
				return err
			}
			defer clear(payload)
			child := exec.CommandContext(ctx, macUpdateExecutable(r.Destination), "mac-update-handoff")
			child.Stdin = bytes.NewReader(payload)
			if err := child.Run(); err != nil {
				return fmt.Errorf("the verified successor could not save and read its pairing without interaction: %w", err)
			}
			return nil
		},
		start: func(ctx context.Context, app string) error {
			mode := "mac-update-register"
			if r.Original != r.Destination {
				mode = "mac-update-register-move"
			}
			if err := runMacBundleTool(ctx, macUpdateExecutable(app), mode); err != nil {
				return err
			}
			return runMacBundleTool(ctx, "/bin/launchctl", "kickstart", service)
		},
		stop: func(ctx context.Context) error {
			runner, err := macLockFile(dir, "runner.lock")
			if err != nil {
				return err
			}
			defer runner.Close()
			if err = lockRunner(runner); err == nil {
				return nil
			} else if !lockBusy(err) {
				return err
			}
			if err := runMacBundleTool(ctx, "/bin/launchctl", "kill", "SIGTERM", service); err != nil {
				return err
			}
			// Allow the registered runner to release its lock after AppKit drains.
			return waitMacLock(ctx, runner, unix.LOCK_EX)
		},
		ready: func(ctx context.Context, r macUpdateRecord) error {
			deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return waitMacUpdate(deadline, func() bool {
				var evidence macUpdateReady
				p, err := os.ReadFile(filepath.Join(dir, "update-ready.json"))
				if err != nil || len(p) > 8192 || json.Unmarshal(p, &evidence) != nil || !evidence.matches(r) || !macPIDHasExecutable(evidence.PID, evidence.Executable) {
					return false
				}
				runner, err := macLockFile(dir, "runner.lock")
				if err != nil {
					return false
				}
				defer runner.Close()
				return lockBusy(lockRunner(runner))
			})
		},
		retire: removeMacUpdateSlot,
	}
}

func waitMacUpdate(ctx context.Context, condition func() bool) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if condition() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func locateMacIncumbent(r macUpdateRecord) (string, error) {
	for _, app := range []string{r.Original, r.Staged} {
		if id, err := macBundleIdentity(app); err == nil && id == r.OldID {
			return app, nil
		}
	}
	return "", errors.New("could not locate the working helper for rollback")
}

func recoverMacUpdateAtStartup(ctx context.Context, exe, dir string, paths sshConfigPaths) (bool, error) {
	r, err := readMacUpdateRecord(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := checkUpdateDestination(r.Original, r.Destination); err != nil {
		return false, err
	}
	if exe != macUpdateExecutable(r.Original) && exe != macUpdateExecutable(r.Destination) {
		return true, errors.New("an update is in progress at another installed helper path")
	}
	owner, err := macLockFile(dir, "update-worker.lock")
	if err != nil {
		return true, err
	}
	defer owner.Close()
	if err := lockRunner(owner); lockBusy(err) {
		allowed := (r.Phase == "awaiting" && exe == macUpdateExecutable(r.Destination)) || ((r.Phase == "rollback" || r.Phase == "restored") && exe == macUpdateExecutable(r.Original)) || (r.Phase == "confirmed" && exe == macUpdateExecutable(r.Destination))
		return !allowed, nil
	} else if err != nil {
		return true, err
	}
	if r.terminal() {
		tx := macUpdateTxn{dir: dir, paths: paths, r: r, ops: workerUpdateOps(dir, r)}
		return false, tx.cleanup(r.Phase == "confirmed")
	}
	old, err := locateMacIncumbent(r)
	if err != nil {
		return true, err
	}
	if err := macVerifySignature(ctx, old, macPublisherTeamID); err != nil {
		return true, err
	}
	return true, spawnMacWorker(ctx, macUpdateExecutable(old), "mac-update-recover", macWorkerInput{Record: r, ParentPID: os.Getpid()}, owner)
}

// AppKit calls only after its status button and menu have entered the event
// loop. Readiness uses local checks to work when the controller is offline.
func publishMacUpdateReadiness(exe, dir string, paths sshConfigPaths) {
	r, err := readMacUpdateRecord(dir)
	if err != nil || r.Phase != "awaiting" {
		return
	}
	_, build, _, _ := installedMacHelperRelease()
	evidence := macUpdateReady{r.Challenge, exe, build, os.Getpid()}
	if !evidence.matches(r) || macLoginRegistration(true) != nil {
		return
	}
	selected, err := committedMacSelection(dir)
	if err != nil || selected != r.nextSelection() {
		return
	}
	session, err := readMacKeychain(selected.KeychainSlot)
	if err != nil || session.AccountID != selected.AccountID || !session.transferableAt(time.Now()) {
		return
	}
	config, _, err := readSSHUserConfig(paths.ConfigFile)
	if err != nil {
		return
	}
	_, block, err := splitSSHManagedBlock(config)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(block), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ProxyCommand ") && !strings.HasPrefix(line, "ProxyCommand exec "+sshShellArgument(exe)+" proxy ") {
			return
		}
	}
	_ = writeHelperState(filepath.Join(dir, "update-ready.json"), evidence)
}
