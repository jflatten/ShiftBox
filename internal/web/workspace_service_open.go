package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

var (
	openSuperseded  = Problem{Status: 409, Code: "workspace.service_changed", Title: "Workspace startup changed. Open the service again."}
	openTimeout     = Problem{Status: 504, Code: "workspace.service_timeout", Title: "Workspace service startup timed out."}
	openUnavailable = Problem{Status: 503, Code: "workspace.service_unavailable", Title: "Workspace service status is unknown. Check startup and try again."}
)

// serviceClick retains only the authority and lifecycle identity of this request.
type serviceClick struct {
	await    func(context.Context) (workspace.ServiceObservation, error)
	binding  workspace.ServiceBinding
	scope    proxy.Scope
	service  string
	deadline time.Time
}
type serviceCaller func(context.Context, *sql.Tx) (auth.Principal, time.Time, error)

func (s workspaceSSH) resolveClick(ctx context.Context, tx *sql.Tx, principal auth.Principal, id, service string, deadline time.Time) (serviceClick, workspace.SSHStart, AuthorizationTarget, error) {
	resource := auth.Resource{ID: id, Type: "workspace"}
	var b workspace.ServiceBinding
	var enabled bool
	err := tx.QueryRowContext(ctx, `SELECT w.owner_user_id,w.installation_id,w.generation,w.last_manual_stop_version,i.claude_code_enabled
		FROM workspaces w JOIN installations i ON i.id=w.installation_id AND i.state='active'
		JOIN users owner ON owner.id=w.owner_user_id AND owner.membership_state='active'
		WHERE w.id=$1 AND w.installation_id=$2 AND w.deletion_commit_at IS NULL AND w.desired_state<>'deleted'`, id, principal.InstallationID).Scan(&resource.OwnerID, &b.InstallationID, &b.Generation, &b.ManualStopVersion, &enabled)
	var click serviceClick
	var start workspace.SSHStart
	var target AuthorizationTarget
	if errors.Is(err, sql.ErrNoRows) {
		return click, start, target, sshDenied
	}
	if err != nil {
		return click, start, target, err
	}
	if service == workspace.ServiceClaude && !enabled {
		return click, start, target, claudeDisabled
	}
	start, err = workspace.ReadSSHStart(ctx, tx, id, b.Generation, "", s.now())
	if err != nil {
		return click, start, target, err
	}
	state, err := workspace.ReadServiceStartup(ctx, tx, id, s.now())
	if err != nil {
		return click, start, target, err
	}
	if state.WorkspaceID != "" {
		b = state.ServiceBinding
	}
	b.WorkspaceID = id
	resource.Eligible = start.ManualStop || start.CanStart || start.OperationID != "" || b.OperationID != ""
	target, err = serviceEntryTarget(ctx, tx, auth.NewStore(nil), principal, resource)
	if err != nil {
		return click, start, target, err
	}
	decision := auth.Authorize(principal, target.Action, resource, target.Grants, s.now())
	if !decision.Allowed {
		return click, start, target, sshDenied
	}
	scope := proxy.Scope{UserID: principal.User.ID, SessionID: principal.Session.ID, WorkspaceID: id, Service: service}
	if decision.AuditRequired {
		for _, g := range target.Grants {
			if g.Action == target.Action {
				scope.GrantID = g.ID
				break
			}
		}
	}
	click = serviceClick{binding: b, scope: scope, service: service, deadline: deadline}
	return click, start, target, nil
}

// admitClick joins intent under the same lock that protects the capacity and
// manual-stop decisions for a new start. It does not wait on the guest.
func (s workspaceSSH) admitClick(ctx context.Context, tx *sql.Tx, actor auth.Principal, deadline time.Time, id, service, operationID, key string, version int64, automatic bool) (serviceClick, error) {
	if err := workspace.LockPowerAdmission(ctx, tx, actor.InstallationID); err != nil {
		return serviceClick{}, powerAdmissionProblem(err)
	}
	click, start, target, err := s.resolveClick(ctx, tx, actor, id, service, deadline)
	if err != nil {
		return click, err
	}
	if automatic && start.ManualStop {
		return click, powerAdmissionProblem(workspace.ErrManualStop)
	}
	if operationID != "" {
		if operationID != click.binding.OperationID {
			return click, openSuperseded
		}
	} else if version != 0 && version != start.Version {
		if version < click.binding.ManualStopVersion {
			return click, openSuperseded
		}
		match, err := joinedStoppedVersion(ctx, tx, click.binding.OperationID, version)
		if err != nil {
			return click, err
		}
		if !match {
			return click, powerAdmissionProblem(workspace.ErrVersionMismatch)
		}
	}
	if click.binding.OperationID == "" {
		if !start.CanStart || s.journal == nil || !auth.Authorize(actor, "workspace.start", target.Resource, nil, s.now()).Allowed {
			return click, sshDenied
		}
		op, err := workspace.AdmitPower(ctx, tx, s.journal, workspace.PowerIntent{WorkspaceID: id, ActorID: actor.User.ID, RequestKey: key, Action: "start", Version: start.Version, AutomaticStart: automatic}, s.now())
		if err != nil {
			return click, powerAdmissionProblem(err)
		}
		click.binding.OperationID = op.ID
	}
	if s.monitor != nil {
		click.await = s.monitor.BeginWait(ctx, click.binding, service)
	}
	return click, nil
}

func joinedStoppedVersion(ctx context.Context, tx *sql.Tx, id string, version int64) (bool, error) {
	if id == "" {
		return false, nil
	}
	var payload []byte
	err := tx.QueryRowContext(ctx, `SELECT e.payload_json FROM operation_events e JOIN operations o ON o.id=e.operation_id
		WHERE e.operation_id=$1 AND e.event_id=1 AND o.type='start' AND o.originating_action='workspace.start'`, id).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var event struct{ WorkspaceVersion int64 }
	err = json.Unmarshal(payload, &event)
	return event.WorkspaceVersion == version, err
}

func sameClickBinding(admitted, current workspace.ServiceBinding) bool {
	return admitted.WorkspaceID == current.WorkspaceID && admitted.InstallationID == current.InstallationID &&
		admitted.Generation == current.Generation && admitted.OperationID == current.OperationID && admitted.ManualStopVersion == current.ManualStopVersion &&
		(admitted.PrimaryID == "" || admitted.PrimaryID == current.PrimaryID) && (admitted.DispatchVersion == 0 || admitted.DispatchVersion == current.DispatchVersion)
}

func (s workspaceSSH) recheckClick(ctx context.Context, tx *sql.Tx, click serviceClick, caller serviceCaller) (auth.Principal, AuthorizationTarget, error) {
	actor, deadline, err := caller(ctx, tx)
	if err != nil {
		return actor, AuthorizationTarget{}, err
	}
	current, _, target, err := s.resolveClick(ctx, tx, actor, click.scope.WorkspaceID, click.service, deadline)
	if err != nil {
		return actor, target, err
	}
	if current.binding.ManualStopVersion != click.binding.ManualStopVersion {
		return actor, target, powerAdmissionProblem(workspace.ErrManualStop)
	}
	if current.scope != click.scope {
		return actor, target, sshDenied
	}
	if !sameClickBinding(click.binding, current.binding) {
		return actor, target, openSuperseded
	}
	return actor, target, nil
}

type serviceHandoff func(context.Context, *sql.Tx, auth.Principal, AuthorizationTarget, workspace.ServiceObservation) error

func (s workspaceSSH) waitForService(ctx context.Context, click serviceClick, caller serviceCaller, handoff serviceHandoff) error {
	if click.await == nil || s.registry == nil {
		return openUnavailable
	}
	ttl := min(click.deadline.Sub(s.now()), workspace.ServiceStartupTimeout)
	active, expire := context.WithTimeout(ctx, ttl)
	defer expire()
	active, revoke := context.WithCancelCause(active)
	defer revoke(nil)
	recheck := func() error {
		return database.Transaction(active, s.db, func(tx *sql.Tx) error { _, _, err := s.recheckClick(active, tx, click, caller); return err })
	}
	unregister, err := s.registry.Register(click.scope, recheck, func() error { revoke(sshDenied); return nil })
	if err != nil {
		return err
	}
	defer unregister()
	if s.journal != nil && s.journal.WorkspaceChanged != nil {
		if err := s.journal.WorkspaceChanged(active, click.scope.WorkspaceID); err != nil {
			return err
		}
	}
	result, err := click.await(active)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return openTimeout
		case errors.Is(err, context.Canceled):
			var denial Problem
			if errors.As(context.Cause(active), &denial) && denial.Code == sshDenied.Code {
				return sshDenied
			}
			return openSuperseded
		case errors.Is(err, workspace.ErrServiceSuperseded):
			// A grant loss or accepted manual stop can coincide with removal
			// of this row. Preserve the more specific recovery guidance.
			if authorityErr := recheck(); authorityErr != nil {
				return authorityErr
			}
			return openSuperseded
		default:
			return err
		}
	}
	// Grant and binding checks are repeated in the same transaction that
	// issues the IDE credential or records actual administrator entry.
	click.binding = result.ServiceBinding
	return database.Transaction(active, s.db, func(tx *sql.Tx) error {
		actor, target, err := s.recheckClick(active, tx, click, caller)
		if err != nil {
			return err
		}
		switch result.State {
		case workspace.ServiceTimedOut:
			return openTimeout
		case workspace.ServiceFailed:
			if click.service == workspace.ServiceClaude && result.Reason == errGuestProofUnavailable.Error() {
				return claudeGuestIncompatible
			}
			return Problem{Status: 503, Code: "workspace.service_failed", Title: result.Reason}
		case workspace.ServiceAvailable:
		default:
			return openUnavailable
		}
		durable, err := workspace.ReadServiceStartup(active, tx, click.scope.WorkspaceID, s.now())
		if err != nil {
			return err
		}
		fresh := s.monitor.Snapshot(click.scope.WorkspaceID)[click.service]
		if !durable.Probeable || !sameClickBinding(result.ServiceBinding, durable.ServiceBinding) || fresh.ServiceBinding != result.ServiceBinding || fresh.State != workspace.ServiceAvailable || !s.now().Before(fresh.ExpiresAt) {
			return openSuperseded
		}
		return handoff(active, tx, actor, target, fresh)
	})
}

func browserCaller(token string, now func() time.Time) serviceCaller {
	return func(ctx context.Context, tx *sql.Tx) (auth.Principal, time.Time, error) {
		actor, err := auth.NewStore(nil).Principal(ctx, tx, token)
		if err != nil || !auth.Authorize(actor, "session.view", auth.Resource{}, nil, now()).Allowed {
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return actor, time.Time{}, err
			}
			return actor, time.Time{}, Problem{Status: 401, Code: "auth.required", Title: "Sign in to continue"}
		}
		deadline := actor.Session.ExpiresAt
		if actor.User.CredentialMode == "external" && actor.Session.ExternalAuthorizedAt != nil {
			if external := actor.Session.ExternalAuthorizedAt.Add(actor.ExternalAuthInterval); external.Before(deadline) {
				deadline = external
			}
		}
		return actor, deadline, nil
	}
}

// WorkspaceServiceOpenHandler binds one browser click to one operation and
// answers only after that caller's selected service has fresh evidence.
func WorkspaceServiceOpenHandler(db *sql.DB, origin string, now func() time.Time, journal *operation.Journal, registry *proxy.Registry, hosts *config.ServiceHosts, monitor *workspace.ServiceMonitor) AuthorizedHandler {
	s := workspaceSSH{db: db, registry: registry, journal: journal, monitor: monitor, now: now}
	type requestKey struct{ actor, key string }
	var mu sync.Mutex
	used := map[requestKey]time.Time{}
	return AuthorizedHandler{DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodPost, Path: "/workspaces/{workspaceId}/service-opens", OperationID: "openWorkspaceService", Resolver: "workspace_entry"},
		Resolve: func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal) (AuthorizationTarget, error) {
			view, err := resolveWorkspaceView(ctx, tx, r, actor)
			if err != nil {
				return view, err
			}
			view.Resource.Eligible = true
			return serviceEntryTarget(ctx, tx, auth.NewStore(nil), actor, view.Resource)
		},
		// A waiting click is not yet administrator entry. Record actual IDE
		// entry at issuance; SSH records its connection when forwarding starts.
		Audit: func(context.Context, *sql.Tx, auth.Principal, AuthorizationTarget) error { return nil },
		Apply: func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			var input struct {
				Service     string `json:"service"`
				OperationID string `json:"operationId,omitempty"`
			}
			if err := DecodeJSON(nil, r, &input, 1024); err != nil {
				return nil, err
			}
			if input.Service != workspace.ServiceSSH && input.Service != workspace.ProbeCodeServer || input.OperationID != "" && !ValidUUID(input.OperationID) {
				return nil, Problem{Status: 400, Code: "request.invalid_body", Title: "Select a supported workspace service and startup."}
			}
			version, err := RequireVersion(r)
			if err != nil {
				return nil, err
			}
			if version <= 0 {
				return nil, powerAdmissionProblem(workspace.ErrVersionMismatch)
			}
			key, err := IdempotencyKey(r)
			if err != nil {
				return nil, err
			}
			token, err := SessionToken(r)
			if err != nil {
				return nil, err
			}
			caller := browserCaller(token, now)
			_, deadline, err := caller(ctx, tx)
			if err != nil {
				return nil, err
			}
			k := requestKey{actor.User.ID, key}
			mu.Lock()
			for id, expires := range used {
				if !now().Before(expires) {
					delete(used, id)
				}
			}
			_, duplicate := used[k]
			if !duplicate {
				used[k] = deadline
			}
			mu.Unlock()
			if duplicate {
				return nil, powerAdmissionProblem(workspace.ErrPowerConflict)
			}
			click, err := s.admitClick(ctx, tx, actor, deadline, r.PathValue("workspaceId"), input.Service, input.OperationID, key, version, false)
			if err != nil {
				mu.Lock()
				delete(used, k)
				mu.Unlock()
				return nil, err
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var result struct {
					ExchangeURL string    `json:"exchangeUrl"`
					ExpiresAt   time.Time `json:"expiresAt"`
				}
				err := s.waitForService(r.Context(), click, caller, func(ctx context.Context, tx *sql.Tx, actor auth.Principal, target AuthorizationTarget, proof workspace.ServiceObservation) error {
					if input.Service == workspace.ServiceSSH {
						return nil
					}
					if hosts == nil {
						return openUnavailable
					}
					host, err := hosts.ServiceAuthority(click.scope.WorkspaceID, "ide")
					if err != nil {
						return err
					}
					authz := proxy.OriginAuthority{Scope: proxy.OriginScope{WorkspaceID: click.scope.WorkspaceID, Generation: proof.Generation, Service: "ide", Origin: "https://" + host, Primary: primaryOrigin(proof.ServiceBinding)}, UserID: click.scope.UserID, SessionID: click.scope.SessionID, Permission: target.Action, ResourceGrantID: click.scope.GrantID}
					token, expiry, err := proxy.IssueOriginGrant(ctx, tx, authz, now())
					if err != nil {
						return err
					}
					if click.scope.GrantID != "" {
						if err := recordConnectionAudit(ctx, tx, actor, target, now()); err != nil {
							return err
						}
					}
					result.ExchangeURL = authz.Scope.Origin + ServiceEntryPath + "?" + url.Values{"grant": {token}}.Encode()
					result.ExpiresAt = expiry
					return nil
				})
				if err != nil {
					WriteProblem(w, RequestID(r.Context()), err)
					return
				}
				if input.Service == workspace.ServiceSSH {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(result)
			}), nil
		},
	}
}

// freshProof compares the monitor observation with the current durable gate.
// The stream opener separately requires the same registration at use.
func (s workspaceSSH) freshProof(ctx context.Context, tx *sql.Tx, click serviceClick) (workspace.ServiceObservation, error) {
	if s.monitor == nil {
		return workspace.ServiceObservation{}, sshUnavailable
	}
	o := s.monitor.Snapshot(click.scope.WorkspaceID)[click.service]
	d, err := workspace.ReadServiceStartup(ctx, tx, click.scope.WorkspaceID, s.now())
	if err != nil {
		return o, err
	}
	if !d.Probeable || !sameClickBinding(o.ServiceBinding, d.ServiceBinding) || o.State != workspace.ServiceAvailable || !s.now().Before(o.ExpiresAt) {
		return o, sshUnavailable
	}
	return o, nil
}
