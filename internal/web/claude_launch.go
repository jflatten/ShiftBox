package web

import (
	"context"
	"database/sql"
	"errors"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/workspace"
	"io"
	"net/http"

	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

var (
	claudeDisabled          = Problem{Status: http.StatusForbidden, Code: "claude.disabled", Title: "Claude Code is disabled for this organization"}
	claudeGuestIncompatible = Problem{Status: http.StatusServiceUnavailable, Code: "claude.guest_incompatible", Title: "Update the workspace guest and verify its developer container before opening Claude Code"}
)

func (s workspaceSSH) prepareClaudeLaunch(w http.ResponseWriter, r *http.Request, token string) {
	id := r.PathValue("workspaceId")
	if !ValidUUID(id) {
		writeSSHProblem(w, r, sshDenied)
		return
	}
	if data, err := io.ReadAll(io.LimitReader(r.Body, 1)); err != nil || len(data) != 0 {
		WriteProblem(w, RequestID(r.Context()), Problem{Status: http.StatusBadRequest, Code: "request.invalid_body", Title: "Send an empty Claude launch request"})
		return
	}
	// Only this request applies the launch toggle. Desktop's later SSH
	// connection authorizes independently through the regular helper route.
	target, err := s.prepareClaudeTarget(r.Context(), id, token)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			err = Problem{Status: http.StatusGatewayTimeout, Code: "claude.timeout", Title: "Workspace preparation timed out. Check startup in Workspaces and retry."}
		case errors.Is(err, context.Canceled):
			err = sshDenied
		case errors.Is(err, errSSHNotReady), errors.Is(err, proxy.ErrTunnelServiceUnavailable):
			err = sshUnavailable
		}
		writeSSHProblem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = workspacessh.WriteClaudeTarget(w, target.ProjectFolder)
}

func (s workspaceSSH) prepareClaudeTarget(ctx context.Context, id, token string) (workspacessh.ClaudeTarget, error) {
	caller := s.helperCaller(token)
	click, err := s.admitHelperClick(ctx, caller, id, workspace.ServiceClaude, nil, false)
	var target workspacessh.ClaudeTarget
	if err != nil {
		return target, err
	}
	err = s.waitForService(ctx, click, caller, func(ctx context.Context, tx *sql.Tx, actor auth.Principal, authority AuthorizationTarget, proof workspace.ServiceObservation) error {
		if proof.ProjectFolder == "" {
			return claudeGuestIncompatible
		}
		if click.scope.GrantID != "" {
			if err := recordConnectionAudit(ctx, tx, actor, authority, s.now()); err != nil {
				return err
			}
		}
		target.ProjectFolder = proof.ProjectFolder
		return nil
	})
	return target, err
}
