package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// WorkspacePowerHandler admits lifecycle actions for the workspace owner
// or administrator through the contextual workspace action route.
func WorkspacePowerHandler(db *sql.DB, origin string, now func() time.Time, journal *operation.Journal, registry *proxy.Registry) AuthorizedHandler {
	return AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodPost, Path: "/workspaces/{workspaceId}/actions/{action}", OperationID: "requestWorkspaceAction", Resolver: "workspace_action"},
		Resolve: func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal) (AuthorizationTarget, error) {
			target, err := resolveWorkspaceView(ctx, tx, r, actor)
			if err != nil {
				return AuthorizationTarget{}, err
			}
			action := r.PathValue("action")
			if action == "retry" {
				// This endpoint retries setup as part of leaving repair and
				// therefore uses the permission that admitted repair.
				action = "repair"
			}
			return (WorkspaceAuthorization{Workspace: target.Resource}).Action(actor, action)
		},
		Apply: func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, target AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			if journal == nil || registry == nil {
				return nil, errors.New("workspace power actions are incompletely wired")
			}
			version, err := RequireVersion(r)
			if err != nil {
				return nil, err
			}
			key, err := IdempotencyKey(r)
			if err != nil {
				return nil, err
			}
			var input struct {
				FindingID       string          `json:"findingId"`
				ConfirmDataLoss bool            `json:"confirmDataLoss"`
				Service         json.RawMessage `json:"service"`
			}
			if r.ContentLength != 0 {
				if err := DecodeJSON(nil, r, &input, 4096); err != nil {
					return nil, err
				}
			}
			action := r.PathValue("action")
			if input.FindingID != "" {
				if action != "stop" || !ValidUUID(input.FindingID) {
					return nil, invalidAuthorizationFields()
				}
				if !auth.Authorize(actor, "security.review", auth.Resource{}, nil, now()).Allowed {
					return nil, reviewError(security.ErrPolicyForbidden)
				}
			}
			if input.Service != nil {
				var service string
				if action != "start" || json.Unmarshal(input.Service, &service) != nil || (service != "ssh" && service != workspace.ProbeCodeServer) {
					return nil, Problem{Status: 400, Code: "request.invalid_body", Title: "Select a supported service for a workspace start"}
				}
				// Power authority alone lets an administrator start a VM. A
				// service click also requires current access to that workspace.
				access := workspaceSSH{now: now}
				_, _, _, err := access.resolveClick(ctx, tx, actor, target.Resource.ID, service, actor.Session.ExpiresAt)
				if denial, ok := errors.AsType[Problem](err); ok && denial.Code == sshDenied.Code {
					return nil, Problem{Status: 403, Code: "workspace.service_denied", Title: "Workspace service access is unavailable or not permitted"}
				}
				if err != nil {
					return nil, err
				}
			}
			if action == "delete" && !input.ConfirmDataLoss {
				return nil, Problem{Status: 400, Code: "workspace.confirm_data_loss", Title: "Confirm permanent deletion of the workspace and retained files"}
			}
			op, err := workspace.AdmitPower(ctx, tx, journal, workspace.PowerIntent{
				WorkspaceID: target.Resource.ID, ActorID: actor.User.ID, RequestKey: key,
				Action: action, Version: version, FindingID: input.FindingID,
			}, now())
			if err != nil {
				return nil, powerAdmissionProblem(err)
			}
			if input.FindingID != "" {
				if err := security.RecordResponse(ctx, tx, actor.User.ID, input.FindingID, target.Resource.ID, op.ID, now()); err != nil {
					return nil, reviewError(err)
				}
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if op.WorkspaceID != nil && journal.WorkspaceChanged != nil {
					if err := journal.WorkspaceChanged(r.Context(), *op.WorkspaceID); err != nil {
						WriteProblem(w, RequestID(r.Context()), err)
						return
					}
				}
				if action == "delete" {
					if err := registry.CloseWorkspaceAccess(target.Resource.ID, true); err != nil {
						WriteProblem(w, RequestID(r.Context()), Problem{Status: 503, Code: "workspace.connection_closure_pending",
							Title: "Deletion is queued. Retry to finish closing workspace connections.", Retryable: true})
						return
					}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(op)
			}), nil
		},
	}
}

func powerAdmissionProblem(err error) error {
	switch {
	case errors.Is(err, workspace.ErrManualStop):
		return Problem{Status: 409, Code: "workspace.manually_stopped", Title: "Workspace is stopped. Open Workspaces in ShiftBox and select Start or a service to reconnect."}
	case errors.Is(err, workspace.ErrPowerConflict):
		return Problem{Status: 409, Code: "workspace.action_conflict", Title: "This request identifier is already in use"}
	case errors.Is(err, workspace.ErrVersionMismatch):
		return Problem{Status: 412, Code: "request.version_mismatch", Title: "Refresh before making this change"}
	case errors.Is(err, workspace.ErrOperationInProgress):
		return Problem{Status: 409, Code: "workspace.operation_in_progress", Title: "Wait for the current workspace operation"}
	case errors.Is(err, provider.ErrInvalidState), errors.Is(err, workspace.ErrCapacityConflict):
		return Problem{Status: 409, Code: "workspace.action_unavailable", Title: "This workspace action is unavailable"}
	}
	return launchAdmissionProblem(err) // Both launch and start can exhaust the same capacity budget.
}
