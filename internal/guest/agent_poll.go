package guest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

// WorkspaceLogOfferHeader advertises support for guest console output.
const WorkspaceLogOfferHeader = "ShiftBox-Workspace-Logs"

const pollPayloadLimit = agentPayloadLimit + MaxVSCodeSettings + (2 << 20)

var errGuestPollUnavailable = errors.New("guest poll HTTPS exchange failed")

const pollPath = "/internal/v1/guest/poll"

var errAgentOperationPending = errors.New("guest operation execution unavailable")
var errAgentIdentityRenewed = errors.New("guest identity renewed")

// Poll authenticates a single poll using the saved guest identity.
func (identity AgentIdentity) Poll(ctx context.Context, endpoint, serverName, protocol, release string) error {
	client := identity.pollClient(serverName)
	defer client.CloseIdleConnections()
	_, err := pollAgent(ctx, client, endpoint, newGuestPollRequest(protocol, release, nil), nil, devContainer{}, nil, nil)
	return err
}

func (identity AgentIdentity) pollClient(serverName string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: identity.Roots,
			Certificates: []tls.Certificate{identity.Certificate}, ServerName: serverName,
		}},
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type guestPollRequest struct {
	BrowserFailure       string                     `json:"-"`
	ProtocolVersion      string                     `json:"protocolVersion"`
	GuestRelease         string                     `json:"guestRelease"`
	LastOperationID      string                     `json:"lastOperationId,omitempty"`
	LastOperationVersion int64                      `json:"lastOperationVersion,omitempty"`
	Report               *OperationReport           `json:"operationReport,omitempty"`
	WatchedProcesses     *workspace.ProcessActivity `json:"watchedProcesses,omitempty"`
	SSHActivityAt        *time.Time                 `json:"sshActivityAt,omitempty"`
	ClaudeActivityAt     *time.Time                 `json:"claudeActivityAt,omitempty"`
	Probes               []workspace.ProbeResult    `json:"probes,omitempty"`
}

func newGuestPollRequest(protocol, release string, journal *localJournal) guestPollRequest {
	input := guestPollRequest{ProtocolVersion: protocol, GuestRelease: release}
	if journal == nil || journal.state.Operation == nil {
		return input
	}
	op := journal.state.Operation
	switch op.Phase {
	case localRemaining:
		if !op.IndependentStartup {
			break
		}
		fallthrough
	case localWaitReached, localSucceeded, localFailed:
		report := journal.report()
		input.LastOperationID = report.ID
		input.LastOperationVersion = op.Version
		input.Report = &report
	}
	return input
}

func pollAgent(ctx context.Context, client *http.Client, endpoint string, input guestPollRequest,
	journal *localJournal, runtime devContainer, tunnel *agentTunnel, probes *probeReporter,
) (time.Duration, error) {
	if !validPollEndpoint(endpoint) || input.ProtocolVersion == "" || input.GuestRelease == "" {
		return 0, errors.New("invalid guest poll configuration")
	}
	if probes != nil && probes.enabled {
		socket := probes.socket
		if tunnel != nil && tunnel.browserTarget != nil {
			socket = tunnel.browserTarget()
		}
		input.Probes = []workspace.ProbeResult{{ID: workspace.ProbeCodeServer, Status: probeCodeServer(ctx, socket)}}
	}
	if tunnel != nil && tunnel.activity != nil && tunnel.offer.sshActivity {
		if observed := tunnel.activity.latest(); !observed.IsZero() && time.Since(observed) <= workspace.SSHActivityFreshness {
			input.SSHActivityAt = &observed
		}
	}
	if tunnel != nil && tunnel.claude != nil && journal != nil {
		input.ClaudeActivityAt = tunnel.claude.activityAt(endpoint, journal.state.Generation, time.Now())
	}
	if journal != nil && journal.startupPeer == endpoint {
		if op := journal.state.Operation; op != nil && op.BrowserProblem == problemIDE {
			input.BrowserFailure = BrowserVerification(op.ID, op.Version, op.Generation, op.Connection.ID)
		}
	}
	response, err := sendGuestPoll(ctx, client, endpoint, input)
	if err != nil {
		return 0, err
	}
	if input.ClaudeActivityAt != nil && response.StatusCode == http.StatusBadRequest {
		// An older controller may replace one that advertised the extension.
		// Its strict decoder rejected this body before processing the operation.
		response.Body.Close()
		tunnel.claude.configure("", 0)
		input.ClaudeActivityAt = nil
		response, err = sendGuestPoll(ctx, client, endpoint, input)
		if err != nil {
			return 0, err
		}
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusUnauthorized:
		return 0, ErrGuestUnauthorized
	default:
		if response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests {
			return 0, errGuestPollUnavailable
		}
		return 0, errors.New("controller did not accept guest poll")
	}
	var result struct {
		Security        *RuntimeOffer   `json:"security,omitempty"`
		ProtocolVersion string          `json:"protocolVersion"`
		ServerTime      time.Time       `json:"serverTime"`
		Generation      int64           `json:"workspaceGeneration"`
		DesiredState    string          `json:"desiredState"`
		Operation       json.RawMessage `json:"operation"`
		Certificate     struct {
			RenewAfter time.Time `json:"renewAfter"`
		} `json:"certificate"`
		NextPollSeconds int `json:"nextPollAfterSeconds"`
	}
	if err := decodeAgentJSONLimit(response.Body, &result, pollPayloadLimit); err != nil || result.ProtocolVersion != input.ProtocolVersion ||
		result.Generation < 1 || result.ServerTime.IsZero() || result.Certificate.RenewAfter.IsZero() {
		return 0, errors.New("invalid guest poll response")
	}
	var primary string
	if journal != nil && journal.state.Operation != nil && journal.state.Operation.Generation == result.Generation {
		primary = journal.state.Operation.Connection.ID
	}
	if r := runtime.securityReports; r != nil {
		if result.DesiredState != "running" {
			r.stop()
		} else {
			if r.generation != result.Generation {
				r.stop()
			}
			r.swap.Lock()
			defer r.swap.Unlock()
			runtime.monitor = r.configure(ctx, result.Generation, result.Security, primary)
		}
	}
	if tunnel != nil {
		offer, err := readTunnelOffer(endpoint, response.Header, result.Generation, result.DesiredState)
		if err != nil {
			return 0, err
		}
		if err := journal.advanceWithDotfiles(ctx, runtime, result.Generation); err != nil {
			return 0, err
		}
		tunnel.update(ctx, offer)
		if tunnel.claude != nil {
			generation := int64(0)
			header := response.Header.Values(ClaudeActivityHeader)
			if result.DesiredState == "running" && len(header) == 1 && header[0] == "1" {
				generation = result.Generation
			}
			tunnel.claude.configure(endpoint, generation)
		}
	}
	offers := response.Header.Values(ServiceStartupHeader)
	runtime.earlyReceipt = len(offers) == 1 && offers[0] == "1" && result.DesiredState == "running"
	if journal != nil {
		journal.startupPeer = ""
		if runtime.earlyReceipt {
			journal.startupPeer = endpoint
		}
	}
	if probes != nil {
		probes.enabled = result.DesiredState == "running" && response.Header.Get(ProbeReportsHeader) == "1"
	}
	if runtime.applyImageCache != nil {
		mode := response.Header.Get(ImageCacheOfferHeader)
		if err := runtime.applyImageCache(mode); err != nil {
			return 0, err
		}
		runtime.imageCache = mode != ""
	}
	if response.Header.Get(BuiltImageOfferHeader) != "1" {
		runtime.builtTransport = nil
	}
	if response.Header.Get(LaunchTimingOfferHeader) != "1" {
		runtime.launchTiming = nil
	}
	if response.Header.Get(WorkspaceLogOfferHeader) != workspacelog.Format {
		runtime.logQueue = nil
	}
	runtime.detailedConfigureTiming = response.Header.Get(DetailedConfigureTimingHeader) == "1"
	if err := applyGuestPoll(ctx, journal, runtime, result.Generation, result.DesiredState, result.Operation); err != nil {
		return 0, err
	}
	if runtime.earlyReceipt && journal != nil {
		if acks := response.Header.Values(BrowserVerifiedHeader); len(acks) == 1 {
			if err := journal.startVerifiedExtensions(ctx, runtime, acks[0]); err != nil {
				return 0, err
			}
		}
	}
	// A new durable receipt is worth an immediate round trip. A replay of the
	// same phase keeps the normal interval, even if the controller redispatches.
	if journal != nil && journal.state.Operation != nil && journal.state.Operation.Command == ensureDevelopmentCommand {
		receipt := newGuestPollRequest(input.ProtocolVersion, input.GuestRelease, journal).Report
		if receipt != nil && (input.Report == nil || *input.Report != *receipt) {
			return 0, nil
		}
	}
	if result.NextPollSeconds == 1 {
		return time.Second + rand.N(250*time.Millisecond), nil
	}
	return 27*time.Second + rand.N(6*time.Second), nil
}

func sendGuestPoll(ctx context.Context, client *http.Client, endpoint string, input guestPollRequest) (*http.Response, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid guest poll request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(SecurityHeader, "2")
	request.Header.Set(ServiceStartupHeader, "1")
	request.Header.Set(VSCodeSettingsHeader, "1")
	request.Header.Set(DotfilesHeader, "1")
	if input.Report != nil && input.Report.DotfilesOutcome != "" {
		request.Header.Set(DotfilesOutcomeHeader, input.Report.DotfilesContainerID+"/"+input.Report.DotfilesOutcome)
	}
	if input.BrowserFailure != "" {
		request.Header.Set(BrowserFailureHeader, input.BrowserFailure)
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errGuestPollUnavailable
	}
	return response, nil
}

func applyGuestPoll(ctx context.Context, journal *localJournal, runtime devContainer, generation int64, desiredState string, raw json.RawMessage) error {
	hasOperation := len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	if journal == nil {
		if hasOperation {
			return errAgentOperationPending
		}
		return nil
	}
	if err := journal.advanceWithDotfiles(ctx, runtime, generation); err != nil {
		return err
	}
	if !hasOperation {
		return nil
	}
	var dispatch struct {
		ID        string `json:"id"`
		Version   int64  `json:"version"`
		Type      string `json:"type"`
		Command   string `json:"command"`
		Arguments struct {
			VSCodeSettings     json.RawMessage   `json:"vscodeSettings,omitempty"`
			RepositoryURL      string            `json:"repositoryUrl"`
			DotfilesRepository string            `json:"dotfilesRepository,omitempty"`
			RepositoryRef      string            `json:"repositoryRef"`
			Devcontainer       string            `json:"devcontainerPath"`
			RetainedMounts     []json.RawMessage `json:"retainedMounts"`
			ProductRelease     string            `json:"productRelease"`
		} `json:"arguments"`
	}
	if err := decodeAgentJSONLimit(bytes.NewReader(raw), &dispatch, pollPayloadLimit); err != nil {
		return errors.New("invalid guest operation dispatch")
	}
	settings := dispatch.Arguments.VSCodeSettings
	replacement := dispatch.Command == rebuildDevelopmentCommand || dispatch.Command == retryAfterRepairCommand
	if len(settings) > 0 && (settings[0] != '{' || len(settings) > MaxVSCodeSettings ||
		dispatch.Command != ensureDevelopmentCommand && !replacement) {
		return errors.New("invalid VS Code settings dispatch")
	}
	if repo := dispatch.Arguments.DotfilesRepository; repo != "" &&
		(dispatch.Command != ensureDevelopmentCommand || dispatch.Type != "provision" || !ValidGitRepository(repo)) {
		return errors.New("invalid personal dotfiles dispatch")
	}
	if dispatch.Command == stageGuestUpdateCommand || dispatch.Command == activateGuestUpdateCommand {
		if dispatch.Type != "update" || desiredState != "running" && desiredState != "stopped" ||
			dispatch.Arguments.RepositoryURL != "" || dispatch.Arguments.RepositoryRef != "" ||
			dispatch.Arguments.Devcontainer != "" || len(dispatch.Arguments.RetainedMounts) != 0 {
			return errors.New("invalid guest update dispatch")
		}
		bound := guestDispatch{ID: dispatch.ID, Version: dispatch.Version, Generation: generation,
			Command: dispatch.Command, ProductRelease: dispatch.Arguments.ProductRelease}
		if bound.Command == activateGuestUpdateCommand {
			return journal.activateUpdate(bound)
		}
		return journal.stageUpdate(ctx, bound, journal.downloadUpdate)
	}
	if dispatch.Arguments.ProductRelease != "" {
		return errors.New("unexpected guest update release")
	}
	if dispatch.Command == enterRepairCommand || dispatch.Command == exitRepairCommand {
		if desiredState != "running" || dispatch.Type != "repair" || dispatch.Arguments.RepositoryURL != "" ||
			dispatch.Arguments.RepositoryRef != "" || dispatch.Arguments.Devcontainer != "" || len(dispatch.Arguments.RetainedMounts) != 0 {
			return errors.New("invalid repair dispatch")
		}
		return journal.repair(ctx, guestDispatch{
			ID: dispatch.ID, Version: dispatch.Version, Generation: generation, Command: dispatch.Command,
		}, runtime)
	}
	if dispatch.Command == "shutdown-for-stop" {
		if desiredState != "stopped" || dispatch.Type != "stop" || dispatch.Arguments.RepositoryURL != "" ||
			dispatch.Arguments.RepositoryRef != "" || dispatch.Arguments.Devcontainer != "" || len(dispatch.Arguments.RetainedMounts) != 0 {
			return errors.New("invalid workload shutdown dispatch")
		}
		_, err := journal.shutdown(ctx, guestDispatch{
			ID: dispatch.ID, Version: dispatch.Version, Generation: generation, Command: dispatch.Command,
		}, runtime)
		return err
	}
	if dispatch.Command != ensureDevelopmentCommand && !replacement || len(dispatch.Arguments.RetainedMounts) != 0 {
		return errAgentOperationPending
	}
	if desiredState != "running" || !validDevContainerPath(dispatch.Arguments.Devcontainer) ||
		replacement != (dispatch.Type == "rebuild") {
		return errors.New("invalid development container dispatch")
	}
	if dispatch.Type != "provision" && dispatch.Type != "start" {
		runtime.launchTiming = nil
	}
	if dispatch.Type != "provision" && dispatch.Command != rebuildDevelopmentCommand {
		runtime.builtTransport = nil
	}
	runtime.config = dispatch.Arguments.Devcontainer
	_, err := journal.ensureDevelopment(ctx, guestDispatch{
		ID: dispatch.ID, Version: dispatch.Version, Generation: generation, Command: dispatch.Command, Config: runtime.config,
		Repository: dispatch.Arguments.RepositoryURL, Ref: dispatch.Arguments.RepositoryRef,
		VSCodeSettings: string(settings), DotfilesRepository: dispatch.Arguments.DotfilesRepository,
	}, runtime)
	return err
}

func validPollEndpoint(endpoint string) bool {
	target, err := url.Parse(endpoint)
	return err == nil && target.Scheme == "https" && target.Hostname() != "" && target.Path == pollPath &&
		target.User == nil && target.RawQuery == "" && !target.ForceQuery && target.Fragment == ""
}

// ServeAgent loads the on-disk identity or enrolls from mounted recovery media,
// then maintains authenticated contact until stopped by the supervisor.
func ServeAgent(ctx context.Context, stateDir, seedPath, protocol, release, secretSocket string) error {
	if !filepath.IsAbs(seedPath) {
		return errors.New("invalid guest service configuration")
	}
	return serveAgent(ctx, stateDir, protocol, release, secretSocket, func() (AgentIdentity, error) {
		seed, err := os.Open(seedPath)
		if err != nil {
			return AgentIdentity{}, errors.New("no valid guest identity or recovery media")
		}
		defer seed.Close()
		return EnrollAgent(ctx, stateDir, seed, protocol, release, time.Now())
	})
}

func serveAgent(ctx context.Context, stateDir, protocol, release, secretSocket string, enroll func() (AgentIdentity, error)) error {
	if !filepath.IsAbs(stateDir) {
		return errors.New("invalid guest service configuration")
	}
	identity, err := LoadAgentIdentity(stateDir, time.Now())
	if err != nil {
		identity, err = enroll()
		if err != nil {
			return err
		}
	}
	for {
		err := serveAgentIdentity(ctx, identity, stateDir, protocol, release, secretSocket)
		if !errors.Is(err, errAgentIdentityRenewed) {
			return err
		}
		identity, err = LoadAgentIdentity(stateDir, time.Now())
		if err != nil {
			return err
		}
	}
}

func serveAgentIdentity(ctx context.Context, identity AgentIdentity, stateDir, protocol, release, secretSocket string) error {
	client := identity.pollClient("")
	defer client.CloseIdleConnections()
	if secretSocket != "" {
		executable, err := os.Executable()
		if err != nil {
			return errors.New("cannot identify the running workspace command")
		}
		if err := prepareWorkspaceCommand(executable, filepath.Dir(secretSocket)); err != nil {
			return err
		}
		stopSecrets, err := listenSecretSocket(ctx, secretSocket, client, identity.PollEndpoint)
		if err != nil {
			return err
		}
		defer stopSecrets()
	}
	watches := newProcessWatches(time.Now)
	if secretSocket != "" {
		stopWatches, err := listenProcessWatchSocket(ctx, filepath.Join(filepath.Dir(secretSocket), "activity.sock"), watches)
		if err != nil {
			return err
		}
		defer stopWatches()
	}
	tunnel := &agentTunnel{protocol: protocol, tls: client.Transport.(*http.Transport).TLSClientConfig.Clone(),
		retry: 5 * time.Second}
	defer tunnel.close()
	journal, err := loadLocalJournal(filepath.Join(stateDir, "operation.json"))
	if err != nil {
		return err
	}
	defer journal.stopPostGateWork()
	tunnel.browserTarget = journal.browserTarget
	journal.downloadUpdate = func(ctx context.Context, productRelease string) ([sha256.Size]byte, error) {
		key, err := loadGuestUpdatePublisherKey(guestUpdatePublisherKeyPath)
		if err != nil {
			return [sha256.Size]byte{}, err
		}
		return downloadGuestUpdate(ctx, client, identity.PollEndpoint, stateDir, productRelease, protocol, key)
	}
	project := filepath.Join(stateDir, "project")
	reports := &securityReporter{stateDir: stateDir, client: client, endpoint: identity.PollEndpoint, protocol: protocol, release: release}
	defer reports.stop()
	runtime := devContainer{securityReports: reports, workspace: project, credentials: secretSocket != "", ide: true, retainHome: true,
		applyImageCache: func(mode string) error { return updateImageCache(stateDir, identity.PollEndpoint, mode) },
		repairImageFile: "/usr/local/share/shiftbox/repair-image", repairSocketDir: repairDirectory, repository: &repositoryPreparation{
			project: project,
			token: func(ctx context.Context, repository string) (string, error) {
				return requestGitToken(ctx, client, identity.PollEndpoint, repository)
			},
		}}
	if built := newBuiltImageGuestTransport(stateDir, identity.PollEndpoint, client); built != nil {
		uploadCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		defer func() {
			cancel()
			<-done
		}()
		runtime.builtTransport = built
		go func() {
			defer close(done)
			built.runUploads(uploadCtx)
		}()
	}
	if runtime.credentials {
		ssh, err := newWorkspaceSSH(stateDir, runtime)
		if err != nil {
			// A missing or damaged private key should leave the established
			// browser services available and never substitute a different key.
			slog.WarnContext(ctx, "Workspace SSH host key is unavailable")
		}
		tunnel.ssh = ssh
	}
	if endpoint := launchTimingEndpoint(identity.PollEndpoint); endpoint != "" {
		uploadCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		defer func() {
			cancel()
			<-done
		}()
		queue := make(chan launchTimingReport, 128)
		runtime.launchTiming = queue
		go func() {
			defer close(done)
			runLaunchTiming(uploadCtx, client, endpoint, queue, time.Second)
		}()
	}
	if endpoint := guestDiagnosticEndpoint(identity.PollEndpoint, workspacelog.GuestPath); endpoint != "" {
		uploadCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		defer func() {
			cancel()
			<-done
		}()
		queue := make(chan workspaceLogOutput, 256)
		runtime.logQueue = queue
		go func() {
			defer close(done)
			runWorkspaceLogUploads(uploadCtx, client, endpoint, queue)
		}()
	}
	observer := newClaudePollObserver()
	var claudeWake <-chan struct{}
	if runtime.credentials {
		tunnel.claude = observer
		claudeWake = observer.wake
		observerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			observer.run(observerCtx, func(ctx context.Context) (claudeActivitySample, error) {
				return sampleClaudeActivity(ctx, runtime)
			})
		}()
		defer func() { cancel(); <-done }()
	}
	reports.check = func(ctx context.Context) bool {
		t, err := runtime.workspaceSSHTarget(ctx)
		return err == nil && runtime.securityCommand(ctx, t.id, "security-check")
	}
	if journal.state.Generation > 0 {
		var primary string
		if op := journal.state.Operation; op != nil && op.Generation == journal.state.Generation {
			primary = op.Connection.ID
		}
		reports.configure(ctx, journal.state.Generation, nil, primary)
	}
	probes := &probeReporter{socket: proxy.IDESocket}
	firstPoll := true
	renewAfter := guestRenewAfter(identity.Certificate.Leaf)
	for {
		now := time.Now()
		if !now.Before(renewAfter) {
			if _, err := RenewAgentIdentity(ctx, stateDir, now); err == nil {
				return errAgentIdentityRenewed
			}
			// Continue with the current identity when the controller has not
			// replaced it. If the response was lost, the next attempt reuses
			// the pending key even across a supervisor restart.
		}
		if err := journal.collectPostGateResults(); err != nil {
			return err
		}
		input := newGuestPollRequest(protocol, release, journal)
		input.WatchedProcesses = watches.sample(now)
		var delay time.Duration
		poll := func(ctx context.Context) error {
			var err error
			delay, err = pollAgent(ctx, client, identity.PollEndpoint, input, journal, runtime, tunnel, probes)
			return err
		}
		var pollErr error
		if firstPoll {
			executable, err := os.Executable()
			if err != nil {
				return errors.New("cannot identify the running guest agent")
			}
			pollErr = confirmRunningGuestTrial(ctx, stateDir, executable, poll)
		} else {
			pollErr = poll(ctx)
		}
		if pollErr != nil {
			if !reports.retryOffline(pollErr, firstPoll) {
				return pollErr
			}
			// Retain locally confirmed policy while the controller is unreachable.
			delay = 5 * time.Second
		}
		firstPoll = false
		if delay == 0 && ctx.Err() == nil {
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-journal.postGateWake():
			timer.Stop()
		case <-claudeWake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
