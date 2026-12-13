//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The runner owns the menu and the user-selected pairing. Proxy processes use
// the on-disk selection, so an OpenSSH invocation does not need a GUI.
type macHelper struct {
	mu            sync.Mutex
	pairing       bool
	updateRunning bool
	updateRetry   bool
	updateStatus  string
	updateIntent  macUpdateIntent
	stopRunner    context.CancelFunc
	wakeRefreshed chan struct{}
	selected      helperSelection
	paths         sshConfigPaths
	dataDir       string
	store         helperCredentialStore
	client        *http.Client
	now           func() time.Time
	authenticate  func(context.Context, string) (string, error)
	menu          helperMenuState
	startupStatus string
	browserNotice string
	loginSettings bool
	release       string
	installInfo   helperInstallInfo
	releaseReport helperReleaseReport
	launches      claudeLaunches
}

func runMacHelper(ctx context.Context, exe, configured string, supervised bool) error {
	paths, dir, err := helperPaths(exe)
	if err != nil {
		return err
	}
	if exit, err := recoverMacUpdateAtStartup(ctx, exe, dir, paths); err != nil || exit {
		return err
	}
	handedOff, notice := prepareMacHelperLaunch(ctx, exe, supervised, showMacInstallGuide)
	if handedOff {
		return notice
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "runner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if acquired, err := claimMacRunner(lock, supervised); !acquired {
		if err == nil && !supervised {
			return sendMacExplicitOpen(ctx, dir)
		}
		return err
	}
	if err := recoverMacSwitch(ctx, dir, paths, nativeHelperStore{}, time.Now); err != nil {
		return err
	}
	selection, err := loadHelperSelection(configured, exe, dir)
	if err != nil {
		return err
	}
	h := &macHelper{selected: selection, paths: paths, dataDir: dir, store: nativeHelperStore{}, now: time.Now, authenticate: macWebAuthenticate, wakeRefreshed: make(chan struct{}, 1)}
	h.readInstalledRelease()
	h.setLoginStatus(supervised, notice)
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", helperBrowserAddress)
	if err != nil {
		h.browserNotice = "Browser connection unavailable: " + err.Error()
	} else {
		server := &http.Server{Handler: http.HandlerFunc(h.browserStatus), ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second}
		defer server.Close()
		go func() { _ = server.Serve(listener) }()
	}
	ctx, cancel := context.WithCancel(ctx)
	h.stopRunner = cancel
	defer cancel()
	menuReady := make(chan struct{})
	stopOpens, err := listenMacExplicitOpen(dir, menuReady, func() { h.firstOpen(showMacFirstConnect) })
	if err != nil {
		h.browserNotice = strings.TrimSpace(h.browserNotice + " Choose Pair Helper… in the menu to set up this Mac.")
	} else {
		defer stopOpens()
	}
	h.menu.publish(helperMenuObservation{Origin: selection.Origin, Pairing: "Checking pairing", HelperVersion: h.release, StartupStatus: h.startupStatus, Detail: h.browserNotice, LoginSettings: h.loginSettings})
	go func() {
		// Read the successor slot without interaction before letting ordinary
		// discovery rewrite aliases or open the user’s Keychain.
		if err := waitMacUpdate(ctx, func() bool {
			_, err := os.Lstat(filepath.Join(dir, "update.json"))
			return errors.Is(err, os.ErrNotExist)
		}); err != nil {
			return
		}
		// The worker clears previous failures only after this runner signals readiness.
		h.restoreMacUpdateRetry()
		h.pollController(ctx)
	}()
	return runMacHelperUI(ctx, &h.menu, h.action, func() {
		close(menuReady)
		if !supervised {
			h.firstOpen(showMacFirstConnect)
		}
		if notice == nil && listener != nil {
			publishMacUpdateReadiness(exe, dir, paths)
		}
	})
}

// Discovery needs to notice a VPN coming online even when the previous route
// silently dropped packets. A short DNS/TCP deadline leaves the normal response
// timeout and the transport's proxy, TLS and keep-alive settings in place.
var macDiscoveryClient = &http.Client{Transport: newMacDiscoveryTransport(http.DefaultTransport.(*http.Transport))}

func newMacDiscoveryTransport(base *http.Transport) *http.Transport {
	transport := base.Clone()
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return base.DialContext(dialCtx, network, addr)
	}
	return transport
}

func (h *macHelper) pollController(ctx context.Context) {
	h.refresh(ctx)
	for ctx.Err() == nil {
		delay := helperPollInterval
		if h.menu.snapshot().Connection == "Offline" {
			delay = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-h.wakeRefreshed:
			// Wake already refreshed discovery. Use its result to reset the interval.
		case <-time.After(delay):
			h.refresh(ctx)
		}
	}
}

func (h *macHelper) setLoginStatus(supervised bool, notice error) {
	h.loginSettings = notice != nil
	switch {
	case errors.Is(notice, errMacLoginApproval):
		h.startupStatus = "Allow ShiftBox in Login Items to start at login"
	case !supervised:
		h.startupStatus = "Running manually — check Login Items"
	case notice != nil:
		h.startupStatus = "Could not verify login startup — check Login Items"
	default:
		h.startupStatus = "Starts automatically at login"
	}
}

type selectedMacStore struct {
	helperCredentialStore
	selection helperSelection
	helper    *macHelper
	ctx       context.Context
}

func (s selectedMacStore) Load(origin string) (helperSession, error) {
	if origin == "" || origin != s.selection.Origin {
		return helperSession{}, errNoHelperCredential
	}
	return s.helper.loadAccess(s.ctx, s.selection)
}

func (h *macHelper) browserStatus(w http.ResponseWriter, r *http.Request) {
	if !macBrowserPeerOwnedBy(r.RemoteAddr, helperBrowserAddress, os.Getuid()) {
		http.Error(w, "Open ShiftBox Local Helper in this Mac account", http.StatusForbidden)
		return
	}
	h.mu.Lock()
	selected := h.selected
	h.mu.Unlock()
	if selected.Origin == "" {
		http.Error(w, "Pair the helper first", http.StatusForbidden)
		return
	}
	handler := helperBrowserStatus{origin: selected.Origin, generation: selected.Generation, paths: h.paths, store: selectedMacStore{h.store, selected, h, r.Context()}, client: h.client, now: h.now, launches: &h.launches, desktop: installedClaudeDesktop, openDesktop: openClaudeDesktop}
	handler.claim = func(ctx context.Context, account string) (context.Context, func(), error) {
		access, _, release, err := claimMacAccess(ctx, h.dataDir, h.paths.HelperExecutable, selected.Origin, account, &selected.Generation)
		return access, release, err
	}
	handler.ServeHTTP(w, r)
}

func (h *macHelper) refresh(ctx context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refreshLocked(ctx, "")
}

func (h *macHelper) refreshLocked(ctx context.Context, detail string) {
	sel := h.selected
	h.releaseReport = helperReleaseReport{}
	o := helperMenuObservation{Origin: sel.Origin, HelperVersion: h.release, Pairing: "Unpaired", StartupStatus: h.startupStatus, Detail: strings.TrimSpace(h.browserNotice + " " + detail), LoginSettings: h.loginSettings}
	defer func() {
		h.applyUpdateStatus(&o)
		if h.pairing {
			o.Pairing = "Awaiting pairing approval"
		}
		h.publishObservedMenu(o)
	}()
	if sel.Origin == "" {
		return
	}
	session, err := h.loadAccess(ctx, sel)
	if h.observeSessionError(&o, sel, session, err) {
		return
	}
	o.AccountLabel = session.AccountLabel
	if sel.Generation == 0 && !h.pairing {
		sel, err = adoptLegacyMacPairing(ctx, h.dataDir, sel, session, h.now())
		if err != nil {
			o.Detail = strings.TrimSpace(o.Detail + " " + err.Error())
			return
		}
		h.selected = sel
	}
	discoveryClient := h.client
	if discoveryClient == nil {
		discoveryClient = macDiscoveryClient
	}
	if session.DeviceID != "" {
		var eligible []sshAliasWorkspace
		eligible, err = discoverHelperAliases(ctx, discoveryClient, sel.Origin, session, h.now)
		if errors.Is(err, errSSHSignInRequired) {
			session, err = macAccessAfterRejection(ctx, h.dataDir, sel, h.store, discoveryClient, h.now, session.Credential)
			if h.observeSessionError(&o, sel, session, err) {
				return
			}
			eligible, err = discoverHelperAliases(ctx, discoveryClient, sel.Origin, session, h.now)
		}
		if h.observeSessionError(&o, sel, session, err) {
			return
		}
		err = reconcileSSHConfig(h.paths, sel.Origin, session.AccountID, eligible)
	} else {
		err = syncHelperAliases(ctx, discoveryClient, h.paths, sel.Origin, session, h.now)
	}
	if errors.Is(err, errSSHSignInRequired) {
		if !session.validAt(h.now()) {
			o.Pairing = "Pairing expired"
			return
		}
		// Legacy discovery also uses 401 for authorization policy. Modern
		// metadata distinguishes a restricted account from revoked pairing.
		o.Connection = "Connected"
		o.Pairing = "Pairing revoked"
		h.refreshRelease(ctx, discoveryClient, sel, session, &o)
		switch h.releaseReport.Status {
		case http.StatusForbidden, http.StatusOK:
			o.Pairing = "Paired"
		}
		return
	}
	o.Pairing = "Paired"
	if err != nil {
		if helperNetworkUnavailable(err) {
			o.Connection = "Offline"
		} else {
			o.Connection = "Unavailable"
		}
		o.Detail = strings.TrimSpace(o.Detail + " " + err.Error())
		if o.Connection == "Offline" {
			return
		}
	} else {
		o.Connection = "Connected"
	}
	h.refreshRelease(ctx, discoveryClient, sel, session, &o)
}

func (h *macHelper) observeSessionError(o *helperMenuObservation, sel helperSelection, session helperSession, err error) bool {
	if errors.Is(err, errMacKeychainAccess) {
		o.Pairing = "Waiting for Keychain"
		o.Detail = strings.TrimSpace(o.Detail + " Unlock your login Keychain to resume. ShiftBox will retry automatically.")
		return true
	}
	switch {
	case errors.Is(err, errMacGrantExpired), errors.Is(err, errMacGrantRevoked):
		if session.DeviceID != "" {
			o.Connection = "Connected"
		}
		o.Pairing = "Pairing revoked"
		if errors.Is(err, errMacGrantExpired) {
			o.Pairing = "Pairing expired"
			o.Detail = "This Mac has gone seven days without renewing its pairing. Choose Re-pair Helper… to reconnect."
		}
		if clearErr := reconcileSSHConfig(h.paths, sel.Origin, "", nil); clearErr != nil {
			o.Detail = clearErr.Error()
		}
		return true
	case errors.Is(err, errMacExternalSignIn):
		o.Connection = "Connected"
		o.Pairing = "Sign in to continue"
		o.Detail = "Renew your ShiftBox sign-in to resume this Mac’s access."
		return true
	case errors.Is(err, errMacRefreshRestricted):
		o.Connection = "Connected"
		o.Pairing = "Paired"
		o.Detail = err.Error()
		return true
	case err != nil && session.DeviceID != "":
		o.Pairing = "Paired"
		o.Connection = "Unavailable"
		if helperNetworkUnavailable(err) {
			o.Connection = "Offline"
		}
		o.Detail = err.Error()
		return true
	}
	if err != nil {
		if !errors.Is(err, errNoHelperCredential) {
			o.Detail = strings.TrimSpace(o.Detail + " " + err.Error())
		}
		if sel.AccountID != "" {
			o.Pairing = "Pairing required"
		}
		return true
	}
	return false
}

func (h *macHelper) action(ctx context.Context, cmd macMenuCommand, value string) {
	if cmd == "sign-in" {
		h.mu.Lock()
		origin := h.selected.Origin
		needed := h.menu.snapshot().Pairing == "Sign in to continue"
		h.mu.Unlock()
		if needed && origin != "" {
			err := openHelperBrowser(ctx, origin+"/account/")
			if err != nil {
				h.mu.Lock()
				h.refreshLocked(ctx, "Could not open the controller sign-in.")
				h.mu.Unlock()
			}
		}
		return
	}
	if cmd == "explicit-open" {
		h.firstOpen(showMacFirstConnect)
		return
	}
	if cmd == "update" {
		h.updateFromMenu(ctx)
		return
	}
	if cmd == "wake" {
		h.refresh(ctx)
		select {
		case h.wakeRefreshed <- struct{}{}:
		default:
		}
		return
	}
	if cmd == "login-settings" {
		openMacLoginSettings()
		return
	}
	if cmd != "pair" && cmd != "change" {
		return
	}
	h.mu.Lock()
	previous := h.selected
	if value == "" {
		value = previous.Origin
	}
	if h.pairing || value == "" {
		h.mu.Unlock()
		return
	}
	origin, err := canonicalSSHOrigin(strings.TrimSpace(value))
	if err != nil {
		h.refreshLocked(ctx, err.Error())
		h.mu.Unlock()
		return
	}
	h.pairing = true
	o := h.menu.snapshot().helperMenuObservation
	o.Pairing = "Awaiting pairing approval"
	h.menu.publish(o)
	h.mu.Unlock()

	approval, cancel := context.WithTimeout(ctx, helperPairTimeout)
	defer cancel()
	detail, err := h.pair(approval, previous, origin)
	if errors.Is(err, context.Canceled) {
		detail = "Pairing canceled."
	} else if errors.Is(err, context.DeadlineExceeded) {
		detail = "Pairing expired. Choose Pair Helper… or Re-pair Helper… to try again."
	} else if err != nil {
		detail = fmt.Sprintf("Pairing failed: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pairing = false
	h.refreshLocked(ctx, detail)
}

func (h *macHelper) pair(ctx context.Context, previous helperSelection, origin string) (string, error) {
	session, err := pairMacManaged(ctx, h.client, origin, h.now, h.authenticate)
	if err != nil {
		return "", err
	}
	slot, eligible, err := stageHelperCandidate(ctx, h.client, origin, session, h.store, h.now)
	if err != nil {
		return "", err
	}
	next := helperSelection{Generation: previous.Generation + 1, Origin: origin, AccountID: session.AccountID, KeychainSlot: slot}
	commit := func(consent bool) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if previous != h.selected {
			return errors.New("pairing changed during approval")
		}
		if err := commitMacSwitch(ctx, h.dataDir, h.paths, h.store, previous, next, eligible, consent, h.now); err != nil {
			// A crash or filesystem error can follow the durable selection write.
			if saved, readErr := committedMacSelection(h.dataDir); readErr == nil && saved.Generation != 0 {
				h.selected = saved
			}
			return err
		}
		h.selected = next
		return nil
	}
	proposed := origin
	if session.AccountLabel != "" {
		proposed += " (" + session.AccountLabel + ")"
	}
	err = commit(false)
	if errors.Is(err, errMacDisconnectRequired) {
		if confirmMacSwitch(ctx, previous.Origin, proposed) {
			// Approval may have expired or the controller may have revoked access
			// while the user considered disconnecting existing work.
			eligible, err = discoverHelperAliases(ctx, h.client, origin, session, h.now)
			if err == nil {
				err = commit(true)
			}
		} else {
			err = context.Canceled
		}
	}
	if err != nil {
		return "", errors.Join(err, discardMacCandidate(h.dataDir, h.store, slot))
	}
	return "Paired with " + proposed + ".", nil
}
