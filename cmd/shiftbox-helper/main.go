// ShiftBox Local Helper pairs a workstation with one controller and keeps its eligible
// workspace aliases available to native OpenSSH.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// launchd retries a supervised runner once the previous login helper releases the lock.
var errSupervisedRunnerBusy = errors.New("the previous ShiftBox runner is still active")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := helperCommand(ctx, os.Args[1:]); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, flag.ErrHelp) {
		if errors.Is(err, errSupervisedRunnerBusy) {
			os.Exit(75)
		}
		fmt.Fprintln(os.Stderr, "ShiftBox Local Helper:", err)
		if len(os.Args) == 1 || os.Args[1] == "run" {
			showHelperLaunchError(err)
		}
		if errors.Is(err, errSSHSignInRequired) {
			fmt.Fprintln(os.Stderr, "Open ShiftBox Local Helper to complete browser sign-in.")
		}
		os.Exit(1)
	}
}

func helperCommand(ctx context.Context, args []string) error {
	if len(args) == 1 && strings.HasPrefix(args[0], "mac-update-") {
		return runMacUpdateMaintenance(ctx, args[0])
	}
	if len(args) > 0 && args[0] == "maintenance" {
		return helperMaintenance(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "proxy" {
		return helperProxyCommand(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "run" {
		args = args[1:]
	}
	flags := flag.NewFlagSet("shiftbox-helper run", flag.ContinueOnError)
	supervised := flags.Bool("agent", false, "run as the installed macOS login agent")
	configuredOrigin := flags.String("origin", "", "ShiftBox controller HTTPS origin")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: shiftbox-helper run [--origin HTTPS_ORIGIN]")
	}
	executable, err := currentHelperExecutable()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return runMacHelper(ctx, executable, *configuredOrigin, *supervised)
	}
	if *supervised {
		return errors.New("the login agent requires macOS")
	}
	ctx, releaseRunner, err := watchHelperStop(ctx, executable)
	if err != nil {
		return err
	}
	defer releaseRunner()
	paths, dataDir, err := helperPaths(executable)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	// A second launch must not open another browser approval or replace the
	// first process's authorized alias snapshot.
	startup, err := os.OpenFile(filepath.Join(dataDir, "runner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer startup.Close()
	if err := lockRunner(startup); err != nil {
		if lockBusy(err) {
			return nil
		}
		return err
	}
	stopTray, err := startHelperTray(executable)
	if err != nil {
		return fmt.Errorf("start ShiftBox notification icon: %w", err)
	}
	defer stopTray()
	if err := checkHelperOpenSSH(ctx, false); err != nil {
		return err
	}
	origin, err := helperOrigin(ctx, *configuredOrigin, executable, dataDir, promptHelperOrigin)
	if err != nil {
		return err
	}
	if err := registerHelperLogin(); err != nil {
		if runtime.GOOS == "windows" {
			return fmt.Errorf("register ShiftBox Local Helper for Windows sign-in: %w", err)
		}
		fmt.Fprintln(os.Stderr, "ShiftBox login item:", err)
	}
	store := nativeHelperStore{}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", helperBrowserAddress)
	if err != nil {
		if runtime.GOOS == "windows" {
			return fmt.Errorf("could not open the ShiftBox browser connection on %s; close the conflicting application and reopen ShiftBox Local Helper: %w", helperBrowserAddress, err)
		}
		fmt.Fprintln(os.Stderr, "ShiftBox browser status:", err)
	} else {
		server := &http.Server{
			Handler: helperBrowserStatus{origin: origin, paths: paths, store: store, now: time.Now,
				launches: &claudeLaunches{}, desktop: installedClaudeDesktop, openDesktop: openClaudeDesktop},
			ReadHeaderTimeout: 2 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       15 * time.Second,
		}
		defer server.Close()
		go func() {
			if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintln(os.Stderr, "ShiftBox browser status:", err)
			}
		}()
	}
	return runHelper(ctx, nil, paths, origin, store, time.Now, openHelperBrowser, os.Stderr)
}

func helperProxyCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("shiftbox-helper proxy", flag.ContinueOnError)
	controller := flags.String("origin", "", "ShiftBox controller HTTPS origin")
	account := flags.String("account", "", "Paired ShiftBox account")
	workspace := flags.String("workspace", "", "ShiftBox workspace")
	pins := flags.String("pin-dir", "", "ShiftBox SSH pin directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *account == "" || *workspace == "" || *pins == "" {
		return errors.New("invalid ShiftBox SSH proxy command")
	}
	origin, err := canonicalSSHOrigin(*controller)
	if err != nil {
		return err
	}
	access, err := claimProxyAccess(ctx, origin, *account)
	if err != nil {
		return err
	}
	defer access.release()
	session, err := access.loadSession(origin, *account)
	if err != nil {
		return err
	}
	return runSSHProxy(access.ctx, nil, origin, *workspace, session.Credential, *pins, os.Stdin, os.Stdout, os.Stderr, access.established)
}

func currentHelperExecutable() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(executable)
}

func helperPaths(executable string) (sshConfigPaths, string, error) {
	configDir, err := helperConfigDir()
	if err != nil {
		return sshConfigPaths{}, "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return sshConfigPaths{}, "", err
	}
	dataDir := filepath.Join(configDir, "ShiftBox", "Local Helper")
	return sshConfigPaths{
		ConfigFile:         filepath.Join(home, ".ssh", "config"),
		ClaudeSettingsFile: filepath.Join(home, ".claude", "settings.json"),
		AliasStateFile:     filepath.Join(dataDir, "aliases.json"),
		HelperExecutable:   executable,
		PinDir:             filepath.Join(dataDir, "pins"),
	}, dataDir, nil
}
