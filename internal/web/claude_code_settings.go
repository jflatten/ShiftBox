package web

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
)

func claudeCodeEnabled(ctx context.Context, tx *sql.Tx, installationID string) (bool, error) {
	var enabled bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM installations
		WHERE id=$1 AND state='active' AND claude_code_enabled=1)`, installationID).Scan(&enabled)
	return enabled, err
}

// ClaudeCodeSettingsHandlers supplies the organization administrator settings routes.
func ClaudeCodeSettingsHandlers(db *sql.DB, origin string, now func() time.Time) (AuthorizedHandler, AuthorizedHandler) {
	const path = "/admin/settings/claude-code"
	const action = "infrastructure.manage"
	read := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodGet, Path: path, OperationID: "getClaudeCodeSettings", Action: action},
		Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: action}, nil
		},
		Apply: func(ctx context.Context, tx *sql.Tx, _ *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			var setting struct {
				Enabled bool  `json:"enabled"`
				Version int64 `json:"version"`
			}
			err := tx.QueryRowContext(ctx, `SELECT claude_code_enabled,claude_code_version FROM installations WHERE id=$1 AND state='active'`, actor.InstallationID).Scan(&setting.Enabled, &setting.Version)
			if err != nil {
				return nil, err
			}
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(setting)
			}), nil
		},
	}
	update := read
	update.Route = ManagementRoute{Method: http.MethodPut, Path: path, OperationID: "updateClaudeCodeSettings", Action: action}
	update.Apply = func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
		version, err := RequireVersion(r)
		if err != nil {
			return nil, err
		}
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		err = jsonv2.UnmarshalRead(http.MaxBytesReader(nil, r.Body, 4096), &input, jsonv2.RejectUnknownMembers(true))
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			return nil, Problem{Status: 413, Code: "request.too_large", Title: "Request is too large"}
		}
		if err != nil || input.Enabled == nil {
			return nil, Problem{Status: 400, Code: "request.invalid_body", Title: "Choose whether Claude Code is enabled"}
		}
		enabled := 0
		if *input.Enabled {
			enabled = 1
		}
		result, err := tx.ExecContext(ctx, `UPDATE installations SET claude_code_enabled=$1,claude_code_version=claude_code_version+1
			WHERE id=$2 AND state='active' AND claude_code_version=$3`, enabled, actor.InstallationID, version)
		if err != nil {
			return nil, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if count != 1 {
			return nil, Problem{Status: 412, Code: "request.version_mismatch", Title: "Refresh the Claude Code setting before saving"}
		}
		if _, err := audit.Append(ctx, tx, audit.Event{OccurredAt: now(), ActorType: "user", ActorID: actor.User.ID, Action: "settings.claude_code.update", ResourceType: "installation", ResourceID: actor.InstallationID, Outcome: "allowed", ReasonCode: "administrator_policy"}); err != nil {
			return nil, err
		}
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), nil
	}
	return read, update
}
