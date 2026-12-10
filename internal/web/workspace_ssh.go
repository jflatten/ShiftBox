package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

type workspaceSSH struct {
	monitor  *workspace.ServiceMonitor
	db       *sql.DB
	registry *proxy.Registry
	journal  *operation.Journal
	open     func(context.Context, string, int64, string) (net.Conn, string, error)
	now      func() time.Time
}

type sshWorkspaceAlias struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var (
	sshSignIn      = Problem{Status: http.StatusUnauthorized, Code: "ssh.sign_in_required", Title: "Sign in to ShiftBox to use workspace SSH"}
	sshDenied      = Problem{Status: http.StatusForbidden, Code: "ssh.connection_denied", Title: "Workspace SSH access is unavailable or not permitted"}
	errSSHNotReady = errors.New("workspace is not ready for SSH")
)

// NewWorkspaceSSHAPI mounts workstation access and browser pairing at the
// management origin. Downloads and pairing approval require a browser session.
func NewWorkspaceSSHAPI(db *sql.DB, registry *proxy.Registry, journal *operation.Journal,
	open func(context.Context, string, int64, string) (net.Conn, string, error), now func() time.Time, origin string, helperFiles fs.FS, monitors ...*workspace.ServiceMonitor,
) http.Handler {
	ssh := workspaceSSH{db: db, registry: registry, journal: journal, open: open, now: now}
	if len(monitors) > 0 {
		ssh.monitor = monitors[0]
	}
	macRelease := embeddedMacRelease(helperFiles)
	pairing := &helperPairing{db: db, origin: origin, now: now, pending: make(map[string]pairingApproval)}
	mux := http.NewServeMux()
	for _, route := range WorkspaceSSHRoutes() {
		pattern := route.Method + " /api/v1" + route.Path
		switch route.OperationID {
		case "listSSHWorkspaces":
			mux.Handle(pattern, ssh.authenticated(ssh.list))
		case "getWorkspaceSSHReadiness":
			mux.Handle(pattern, ssh.authenticated(ssh.readiness))
		case "connectWorkspaceSSH":
			mux.Handle(pattern, ssh.authenticated(ssh.connect))
		case "prepareClaudeLaunch":
			mux.Handle(pattern, ssh.authenticated(ssh.prepareClaudeLaunch))
		case "getMacHelperRelease", "downloadMacHelperPackage":
			mux.Handle(pattern, ssh.authenticated(ssh.macReleaseRead(helperFiles, macRelease, route.OperationID == "downloadMacHelperPackage")))
		case "downloadWorkspaceSSHHelper":
			mux.Handle(pattern, helperDownloadHandler(db, origin, now, route, helperFiles))
		case "listPairedHelpers", "revokePairedHelper":
			mux.Handle(pattern, ssh.pairedHelpers(origin, route))
		case "refreshHelperDevice":
			mux.HandleFunc(pattern, ssh.refreshDevice)
		case "getHelperPairingCapabilities":
			mux.HandleFunc(pattern, managedPairingCapabilities)
		case "approveWorkspaceSSHHelper":
			mux.HandleFunc(pattern, pairing.approve)
		case "exchangeWorkspaceSSHHelper":
			mux.HandleFunc(pattern, pairing.exchange)
		}
	}
	return WithRequestID(mux)
}

func (s workspaceSSH) authenticated(handler func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || len(r.Header.Values("Origin")) != 0 {
			WriteProblem(w, RequestID(r.Context()), sshDenied)
			return
		}
		headers := r.Header.Values("Authorization")
		if len(headers) != 1 {
			WriteProblem(w, RequestID(r.Context()), sshSignIn)
			return
		}
		token, ok := strings.CutPrefix(headers[0], "Bearer ")
		if !ok || token == "" {
			WriteProblem(w, RequestID(r.Context()), sshSignIn)
			return
		}
		handler(w, r, token)
	})
}

func (s workspaceSSH) list(w http.ResponseWriter, r *http.Request, token string) {
	ctx := r.Context()
	items := []sshWorkspaceAlias{}
	var claudeEnabled bool
	err := database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		now := s.now()
		store := auth.NewStore(nil)
		principal, _, err := store.HelperPrincipal(ctx, tx, token, now)
		if err != nil {
			return err
		}
		claudeEnabled, err = claudeCodeEnabled(ctx, tx, principal.InstallationID)
		if err != nil {
			return err
		}
		aliases, err := sshAliasCandidates(ctx, tx, principal)
		if err != nil {
			return err
		}
		for _, alias := range aliases {
			click, start, _, err := s.resolveClick(ctx, tx, principal, alias.ID, workspace.ServiceSSH, now)
			var denial Problem
			if errors.As(err, &denial) && denial.Code == sshDenied.Code {
				continue
			}
			if err != nil {
				return err
			}
			if start.CanStart || start.OperationID != "" || click.binding.PrimaryID != "" {
				items = append(items, alias)
			}
		}
		return nil
	})
	if err != nil {
		writeSSHProblem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Items         []sshWorkspaceAlias `json:"items"`
		ClaudeEnabled bool                `json:"claudeEnabled"`
	}{Items: items, ClaudeEnabled: claudeEnabled})
}

func sshAliasCandidates(ctx context.Context, tx *sql.Tx, principal auth.Principal) ([]sshWorkspaceAlias, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,name,repository_url FROM workspaces
		WHERE installation_id=$1 AND observed_state<>'deleted' AND (owner_user_id=$2 OR $3='administrator')
		ORDER BY name,id`, principal.InstallationID, principal.User.ID, principal.User.Role)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var aliases []sshWorkspaceAlias
	for rows.Next() {
		var alias sshWorkspaceAlias
		var repository string
		if err := rows.Scan(&alias.ID, &alias.Name, &repository); err != nil {
			return nil, err
		}
		if alias.Name == "" {
			alias.Name = strings.TrimSuffix(path.Base(repository), ".git")
		}
		aliases = append(aliases, alias)
	}
	return aliases, rows.Err()
}

func (s workspaceSSH) helperCaller(token string) serviceCaller {
	return func(ctx context.Context, tx *sql.Tx) (auth.Principal, time.Time, error) {
		return auth.NewStore(nil).HelperPrincipal(ctx, tx, token, s.now())
	}
}

func (s workspaceSSH) admitHelperClick(ctx context.Context, caller serviceCaller, id, service string, prior *serviceClick, automatic bool) (serviceClick, error) {
	var click serviceClick
	err := database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		actor, deadline, err := caller(ctx, tx)
		if err != nil {
			return err
		}
		if err := workspace.LockPowerAdmission(ctx, tx, actor.InstallationID); err != nil {
			return powerAdmissionProblem(err)
		}
		op := ""
		if prior != nil {
			current, _, _, err := s.resolveClick(ctx, tx, actor, id, service, deadline)
			if err != nil {
				return err
			}
			if current.scope != prior.scope {
				return sshDenied
			}
			if prior.binding.ManualStopVersion != current.binding.ManualStopVersion {
				return powerAdmissionProblem(workspace.ErrManualStop)
			}
			if prior.binding.Generation != current.binding.Generation {
				return openSuperseded
			}
			op = prior.binding.OperationID
		}
		click, err = s.admitClick(ctx, tx, actor, deadline, id, service, op, "ssh-start-"+RequestID(ctx), 0, automatic)
		return err
	})
	return click, err
}

func (s workspaceSSH) connect(w http.ResponseWriter, r *http.Request, token string) {
	id := r.PathValue("workspaceId")
	if !ValidUUID(id) {
		writeSSHProblem(w, r, sshDenied)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	caller := s.helperCaller(token)
	var initial serviceClick
	err := database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		actor, deadline, err := caller(ctx, tx)
		if err == nil {
			initial, _, _, err = s.resolveClick(ctx, tx, actor, id, workspace.ServiceSSH, deadline)
		}
		return err
	})
	if err != nil {
		writeSSHProblem(w, r, err)
		return
	}
	if r.Header.Get("Sec-WebSocket-Protocol") != workspacessh.Subprotocol ||
		!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		WriteProblem(w, RequestID(ctx), Problem{Status: http.StatusBadRequest, Code: "ssh.upgrade_required", Title: "Use the ShiftBox helper to connect"})
		return
	}
	// The initial check authorizes this control channel. Report later stop
	// and revocation decisions over it so installed helpers can display them.
	socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{workspacessh.Subprotocol}})
	if err != nil {
		return
	}
	defer socket.CloseNow()
	unregister, err := s.registry.Register(initial.scope, func() error {
		return database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			actor, deadline, err := caller(ctx, tx)
			if err != nil {
				return err
			}
			current, _, _, err := s.resolveClick(ctx, tx, actor, id, workspace.ServiceSSH, deadline)
			if err != nil {
				return err
			}
			if current.scope != initial.scope {
				return sshDenied
			}
			if current.binding.ManualStopVersion != initial.binding.ManualStopVersion {
				return powerAdmissionProblem(workspace.ErrManualStop)
			}
			return nil
		})
	}, func() error { cancel(); return nil })
	if err != nil {
		writeSSHControlError(ctx, socket, err)
		return
	}
	defer unregister()
	active, expire := context.WithTimeout(ctx, initial.deadline.Sub(s.now()))
	defer expire()
	stopSocket := context.AfterFunc(active, func() { _ = socket.CloseNow() })
	defer stopSocket()

	client := websocket.NetConn(active, socket, websocket.MessageBinary)
	socket.SetReadLimit(1 << 20)
	input, writer := io.Pipe()
	ready := make(chan struct{})
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		defer cancel()
		defer writer.Close()
		readWorkspaceSSH(active, socket, writer, ready)
	}()
	defer func() {
		cancel()
		_ = input.Close()
		_ = socket.CloseNow()
		<-peerDone
	}()

	click, err := s.admitHelperClick(active, caller, id, workspace.ServiceSSH, &initial, true)
	if err != nil {
		writeSSHControlError(active, socket, err)
		return
	}
	if s.monitor != nil && s.monitor.Snapshot(id)[workspace.ServiceSSH].State != workspace.ServiceAvailable {
		if err := wsjson.Write(active, socket, workspacessh.Control{Type: workspacessh.Progress, Message: "Waiting for workspace SSH"}); err != nil {
			return
		}
	}
	err = s.waitForService(active, click, caller, func(_ context.Context, _ *sql.Tx, _ auth.Principal, _ AuthorizationTarget, o workspace.ServiceObservation) error {
		click.binding = o.ServiceBinding
		return nil
	})
	if err != nil {
		writeSSHControlError(active, socket, err)
		return
	}
	if s.open == nil {
		writeSSHControlError(active, socket, sshUnavailable)
		return
	}
	guest, hostKey, err := s.open(proxy.WithTunnelBinding(active, click.binding.TunnelID), id, click.binding.Generation, RequestID(ctx))
	if err != nil {
		writeSSHControlError(active, socket, sshUnavailable)
		return
	}
	defer guest.Close()
	err = database.Transaction(active, s.db, func(tx *sql.Tx) error {
		actor, target, err := s.recheckClick(active, tx, click, caller)
		if err != nil {
			return err
		}
		proof, err := s.freshProof(active, tx, click)
		if err != nil {
			return err
		}
		if proof.ServiceBinding != click.binding {
			return openSuperseded
		}
		if click.scope.GrantID != "" {
			return recordConnectionAudit(active, tx, actor, target, s.now())
		}
		return nil
	})
	if err != nil {
		writeSSHControlError(active, socket, err)
		return
	}
	releaseProof, current := s.monitor.GuardAvailable(click.binding, workspace.ServiceSSH, cancel)
	if !current {
		writeSSHControlError(active, socket, openSuperseded)
		return
	}
	defer releaseProof()
	forwardWorkspaceSSH(active, socket, client, guest, input, ready, id, hostKey)
}

// readWorkspaceSSH watches for disconnection even before there is a guest.
// It is the only WebSocket reader and rejects SSH input until readiness.
func readWorkspaceSSH(ctx context.Context, socket *websocket.Conn, writer *io.PipeWriter, ready <-chan struct{}) {
	for {
		kind, message, err := socket.Reader(ctx)
		if err != nil || kind != websocket.MessageBinary {
			return
		}
		select {
		case <-ready:
		default:
			return
		}
		if _, err := io.Copy(writer, message); err != nil {
			return
		}
	}
}

func forwardWorkspaceSSH(ctx context.Context, socket *websocket.Conn, client, guest net.Conn,
	input *io.PipeReader, ready chan<- struct{}, id, hostKey string,
) {
	stopRelay := context.AfterFunc(ctx, func() {
		_ = guest.Close()
		_ = socket.CloseNow()
	})
	defer stopRelay()
	close(ready)
	if err := wsjson.Write(ctx, socket, workspacessh.Control{
		Type: workspacessh.Ready, WorkspaceID: id, HostPublicKey: hostKey,
	}); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(guest, input)
		_ = guest.Close()
	}()
	_, _ = io.Copy(client, guest)
	_ = input.Close()
	_ = guest.Close()
	<-done
	_ = socket.Close(websocket.StatusNormalClosure, "")
}

func writeSSHControlError(ctx context.Context, socket *websocket.Conn, err error) {
	if ctx.Err() != nil {
		return
	}
	message := "Workspace SSH is unavailable"
	var problem Problem
	switch {
	case errors.Is(err, auth.ErrHelperCredential):
		message = sshSignIn.Title
	case errors.Is(err, context.DeadlineExceeded):
		message = "Workspace SSH did not become ready. Open Workspaces to review startup."
	case errors.As(err, &problem) && problem.Title != "":
		message = problem.Title
	}
	_ = wsjson.Write(ctx, socket, workspacessh.Control{Type: workspacessh.Error, Message: message})
}

func writeSSHProblem(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrHelperExpired) {
		err = Problem{Status: http.StatusUnauthorized, Code: "helper.pairing_expired", Title: "Pair this Mac again after seven days without renewal"}
	} else if errors.Is(err, auth.ErrHelperReauthorization) {
		err = helperSignInRequired
	} else if errors.Is(err, auth.ErrHelperCredential) {
		err = sshSignIn
	}
	WriteProblem(w, RequestID(r.Context()), err)
}
