package main

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

const claudePrepareTimeout = 15 * time.Minute

var (
	errClaudeConnection      = errors.New("The helper could not match the workspace in your SSH and Claude settings. Check for a conflicting UUID host or an invalid ~/.claude/settings.json, then retry after the helper syncs.")
	errWindowsOpenSSHMissing = errors.New("ShiftBox requires the Windows OpenSSH Client. Ask a Windows administrator to install it, then reopen ShiftBox Local Helper.")
	errClaudeOpenSSHUpdate   = errors.New("Claude Desktop requires Microsoft OpenSSH 9.4 or later. Ask a Windows administrator to update the client, then reopen Claude Desktop.")
	errWindowsClaudeDesktop  = errors.New("Install the direct-download edition of Claude Desktop, version 2.31226.0 or later, to use your Windows SSH configuration.")
)

type claudeLaunchInput struct {
	Workspace string `json:"workspace"`
	Account   string `json:"account"`
}

type helperLaunchProblem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Code      string `json:"code"`
	Detail    string `json:"detail,omitempty"`
	RequestID string `json:"requestId"`
	Retryable bool   `json:"retryable"`
}

func launchProblem(status int, code, title string) *helperLaunchProblem {
	return &helperLaunchProblem{Type: "about:blank", Status: status, Code: code, Title: title}
}

func writeLaunchResult(w http.ResponseWriter, p *helperLaunchProblem) {
	if p == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	result := *p
	if result.RequestID == "" {
		result.RequestID = uuid.NewString()
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(result.Status)
	_ = json.NewEncoder(w).Encode(result)
}

func (s helperBrowserStatus) serveClaudeLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		headers := strings.Join(r.Header.Values("Access-Control-Request-Headers"), ",")
		if r.Header.Get("Access-Control-Request-Method") != "POST" || headers != "" && !strings.EqualFold(strings.TrimSpace(headers), "Content-Type") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			w.Header().Set("Access-Control-Allow-Private-Network", "true")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	var input claudeLaunchInput
	reader := http.MaxBytesReader(w, r.Body, 4096)
	if err := jsonv2.UnmarshalRead(reader, &input, jsonv2.RejectUnknownMembers(true)); err != nil || input.Account == "" || len(input.Account) > 128 || r.URL.RawQuery != "" {
		writeLaunchResult(w, launchProblem(400, "request.invalid_body", "Select a workspace and paired account"))
		return
	}
	id, err := uuid.Parse(input.Workspace)
	if err != nil || id.String() != input.Workspace {
		writeLaunchResult(w, launchProblem(400, "request.invalid_body", "Select a valid workspace"))
		return
	}
	// The ordinary loopback write deadline is ten seconds. Only this route
	// waits through a cold start and needs time to return its bounded result.
	deadline := time.Now().Add(claudePrepareTimeout + 10*time.Second)
	if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		writeLaunchResult(w, launchProblem(500, "helper.launch_unavailable", "Restart ShiftBox Local Helper and retry"))
		return
	}
	ctx, release, err := s.claimRequest(r.Context(), input.Account)
	if err != nil {
		writeLaunchResult(w, pairingRequired())
		return
	}
	defer release()
	key := claudeLaunchKey{input, s.origin, s.generation}
	problem := s.launches.run(ctx, key, func(ctx context.Context) *helperLaunchProblem { return s.prepareAndOpenClaude(ctx, input) })
	writeLaunchResult(w, problem)
}

type claudeLaunchKey struct {
	input      claudeLaunchInput
	origin     string
	generation uint64
}

type claudeLaunchAttempt struct {
	done    chan struct{}
	problem *helperLaunchProblem
}

type claudeLaunches struct {
	mu     sync.Mutex
	active map[claudeLaunchKey]*claudeLaunchAttempt
}

// Duplicate clicks join the initiating click's result. The initiating request
// owns preparation and handoff so its cancellation cannot leave an orphan opener.
func (l *claudeLaunches) run(ctx context.Context, key claudeLaunchKey, prepare func(context.Context) *helperLaunchProblem) *helperLaunchProblem {
	l.mu.Lock()
	if previous := l.active[key]; previous != nil {
		l.mu.Unlock()
		select {
		case <-previous.done:
			return previous.problem
		case <-ctx.Done():
			return launchInterrupted()
		}
	}
	if l.active == nil {
		l.active = make(map[claudeLaunchKey]*claudeLaunchAttempt)
	}
	attempt := &claudeLaunchAttempt{done: make(chan struct{})}
	l.active[key] = attempt
	l.mu.Unlock()
	attempt.problem = prepare(ctx)
	l.mu.Lock()
	delete(l.active, key)
	close(attempt.done)
	l.mu.Unlock()
	return attempt.problem
}

func launchInterrupted() *helperLaunchProblem {
	return launchProblem(504, "claude.interrupted", "Workspace preparation was interrupted. Check the workspace and retry.")
}

func pairingRequired() *helperLaunchProblem {
	return launchProblem(403, "helper.pairing_required", "Open or pair ShiftBox Local Helper for this account and workspace")
}

func helperAccessProblem(err error) *helperLaunchProblem {
	switch {
	case errors.Is(err, errClaudeConnection):
		return launchProblem(409, "claude.connection_unavailable", err.Error())
	case errors.Is(err, errMacExternalSignIn):
		return launchProblem(403, "helper.sign_in_required", "Sign in to your controller to resume access for this paired helper.")
	case errors.Is(err, errMacRefreshRestricted):
		return launchProblem(403, "helper.access_restricted", "Controller policy restricts this helper.")
	case errors.Is(err, errSSHSignInRequired), errors.Is(err, errNoHelperCredential), errors.Is(err, errMacGrantRevoked), errors.Is(err, errMacGrantExpired):
		return pairingRequired()
	default:
		return launchProblem(503, "helper.credential_unavailable", "Helper credentials are temporarily unavailable. Check the helper menu and retry.")
	}
}

func (s helperBrowserStatus) prepareAndOpenClaude(ctx context.Context, input claudeLaunchInput) *helperLaunchProblem {
	ctx, cancel := context.WithTimeout(ctx, claudePrepareTimeout)
	defer cancel()
	session, err := loadProxySession(s.store, s.origin, input.Account, s.now())
	if err != nil {
		return helperAccessProblem(err)
	}
	if s.paths.managedStanza(s.origin, input.Account, input.Workspace, input.Workspace) == "" {
		// A newly provisioned workspace can be authorized before periodic
		// discovery has written its SSH stanza. Refresh once for this click.
		if err := syncHelperAliases(ctx, s.client, s.paths, s.origin, session, s.now); err != nil {
			if ctx.Err() != nil {
				return launchInterrupted()
			}
			if errors.Is(err, errMacExternalSignIn) || errors.Is(err, errSSHSignInRequired) {
				return helperAccessProblem(err)
			}
			return launchProblem(503, "helper.discovery_unavailable", "The helper could not refresh workspace aliases. Retry the launch.")
		}
		if s.paths.managedStanza(s.origin, input.Account, input.Workspace, input.Workspace) == "" {
			if s.paths.activeAlias(s.origin, input.Account, input.Workspace) != "" {
				return helperAccessProblem(errClaudeConnection)
			}
			return pairingRequired()
		}
	}
	if ctx.Err() != nil {
		return launchInterrupted()
	}
	app, version, err := s.desktop(ctx)
	switch {
	case errors.Is(err, errWindowsOpenSSHMissing), errors.Is(err, errClaudeOpenSSHUpdate):
		return launchProblem(409, "claude.openssh_required", err.Error())
	case errors.Is(err, errWindowsClaudeDesktop):
		return launchProblem(409, "claude.desktop_update_required", errWindowsClaudeDesktop.Error())
	}
	if err != nil || app == "" || !supportsClaudeSSH(version) {
		return launchProblem(409, "claude.desktop_update_required", "Install or update Claude Desktop to version 2.31226.0 or later")
	}
	session, err = s.claudeMappingSession(input, session)
	if err != nil {
		return helperAccessProblem(err)
	}
	target, problem := s.requestClaudeTarget(ctx, input.Workspace, session.Credential)
	if problem != nil {
		return problem
	}
	// Pin the managed stanza from the last check through OS acceptance.
	// Hold the same writer lock as discovery while publishing the friendly label.
	lock, err := os.OpenFile(s.paths.AliasStateFile+".lock", os.O_RDWR, 0)
	if err != nil {
		return pairingRequired()
	}
	defer lock.Close()
	if err := lockRunner(lock); err != nil {
		return launchProblem(409, "helper.mapping_changing", "The helper is updating workspace aliases. Retry the launch.")
	}
	if _, err := s.claudeMappingSession(input, session); err != nil {
		return helperAccessProblem(err)
	}
	block := s.paths.managedStanza(s.origin, input.Account, input.Workspace, input.Workspace)
	if err := syncClaudeConnections(s.paths.ClaudeSettingsFile, claudeWorkspaces([]byte(block)), input.Workspace); err != nil {
		return helperAccessProblem(errClaudeConnection)
	}
	link := url.URL{Scheme: "claude", Host: "code", Path: "/new", RawQuery: url.Values{"ssh_host": {input.Workspace}, "ssh_folder": {target.ProjectFolder}}.Encode()}
	if ctx.Err() != nil {
		return launchInterrupted()
	}
	if err := s.openDesktop(ctx, app, link.String()); err != nil {
		return launchProblem(502, "claude.open_failed", "Claude Desktop could not open the workspace. Retry the launch.")
	}
	return nil
}

func (s helperBrowserStatus) claudeMappingSession(input claudeLaunchInput, session helperSession) (helperSession, error) {
	current, err := loadProxySession(s.store, s.origin, input.Account, s.now())
	if err != nil {
		return helperSession{}, err
	}
	// Access tokens rotate during normal use. The device grant is the
	// identity pinned by this handoff; legacy credentials identify themselves.
	if current.DeviceID != session.DeviceID || (session.DeviceID == "" && current.Credential != session.Credential) {
		return helperSession{}, errSSHSignInRequired
	}
	block := s.paths.managedStanza(s.origin, input.Account, input.Workspace, input.Workspace)
	if block == "" {
		return helperSession{}, errSSHSignInRequired
	}
	return current, nil
}

func (s helperBrowserStatus) requestClaudeTarget(ctx context.Context, workspace, credential string) (workspacessh.ClaudeTarget, *helperLaunchProblem) {
	var empty workspacessh.ClaudeTarget
	url := s.origin + "/api/v1/ssh/workspaces/" + workspace + "/claude-launch"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return empty, launchInterrupted()
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	client := helperHTTPClient(s.client)
	client.Timeout = claudePrepareTimeout
	response, err := client.Do(req)
	if err != nil {
		return empty, launchInterrupted()
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var problem helperLaunchProblem
		if response.StatusCode >= 400 && response.StatusCode <= 599 && readHelperResponse(response.Body, &problem, 8192) == nil && problem.Status == response.StatusCode && problem.Code != "" && problem.Title != "" {
			return empty, &problem
		}
		return empty, launchProblem(502, "claude.preparation_failed", "Workspace preparation failed. Check the workspace and retry.")
	}
	target, err := workspacessh.ReadClaudeTarget(response.Body)
	if err != nil {
		return empty, launchProblem(502, "claude.invalid_target", "The workspace did not return a valid project folder")
	}
	return target, nil
}

func supportsClaudeSSH(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	var components [3]uint64
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return false
		}
		components[i] = n
	}
	return components[0] > 2 || components[0] == 2 && components[1] >= 31226
}
