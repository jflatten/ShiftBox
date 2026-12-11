package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ReadServiceStartup selects the latest lifecycle attempt before looking for its
// receipt. An older configured primary cannot stand in for a pending resume.
// Callers can use their existing authorization transaction for the final check.
func ReadServiceStartup(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string, now time.Time) (ServiceStartup, error) {
	var s ServiceStartup
	var admitted, kind, status, action, dispatchStatus, problem, expiry string
	var running, personalReady bool
	err := db.QueryRowContext(ctx, `SELECT w.installation_id,w.id,w.generation,w.last_manual_stop_version,
		i.claude_code_enabled,(w.observed_state='running' AND w.provider_instance_id IS NOT NULL),
		COALESCE(r.certificate_not_after,''),COALESCE(o.id,''),COALESCE(o.type,''),COALESCE(o.originating_action,''),
		COALESCE(o.status,''),COALESCE(o.created_at,''),COALESCE(d.dispatch_version,0),COALESCE(d.status,''),
		COALESCE(d.container_id,''),COALESCE(d.problem,''),
		(w.dotfiles_repository_url IS NULL OR w.dotfiles_outcome='unsupported' OR
		 (w.dotfiles_outcome IS NOT NULL AND d.dotfiles_container_id=d.container_id)) IS TRUE
		FROM workspaces w JOIN installations i ON i.id=w.installation_id AND i.state='active'
		JOIN users owner ON owner.id=w.owner_user_id AND owner.membership_state='active'
		LEFT JOIN guest_registrations r ON r.workspace_id=w.id AND r.generation=w.generation AND r.state='active'
		LEFT JOIN operations o ON o.id=(SELECT latest.id FROM operations latest WHERE latest.workspace_id=w.id
			AND latest.generation=w.generation AND latest.type IN ('provision','start','stop','rebuild','repair','delete')
			ORDER BY CASE WHEN latest.status IN ('pending','running','waiting') THEN 0 ELSE 1 END,
			RTRIM(latest.created_at,'Z') DESC,latest.id DESC LIMIT 1)
		LEFT JOIN guest_dispatches d ON d.operation_id=o.id
		WHERE w.id=$1 AND w.desired_state='running' AND w.deletion_commit_at IS NULL`, id).
		Scan(&s.InstallationID, &s.WorkspaceID, &s.Generation, &s.ManualStopVersion, &s.ClaudeEnabled, &running,
			&expiry, &s.OperationID, &kind, &action, &status, &admitted, &s.DispatchVersion, &dispatchStatus, &s.PrimaryID, &problem, &personalReady)
	if errors.Is(err, sql.ErrNoRows) {
		return ServiceStartup{}, nil
	}
	if err != nil {
		return ServiceStartup{}, err
	}
	if (kind == "provision" && action != "workspace.launch") || (kind == "start" && action != "workspace.start") ||
		(kind == "rebuild" && action != "workspace.rebuild" && action != "workspace.repair") ||
		(kind != "provision" && kind != "start" && kind != "rebuild") || status == "cancelled" {
		return ServiceStartup{}, nil
	}
	s.AdmittedAt, _ = time.Parse(time.RFC3339Nano, admitted)
	s.Starting = status == "pending" || status == "running" || status == "waiting"
	certExpiry, err := time.Parse(time.RFC3339Nano, expiry)
	s.Probeable = s.PrimaryID != "" && (dispatchStatus == "running" || dispatchStatus == "succeeded" || dispatchStatus == "failed") &&
		(kind != "provision" || personalReady) && running && err == nil && now.Before(certExpiry)
	if (dispatchStatus == "failed" || status == "failed") && s.PrimaryID == "" {
		switch problem {
		case "guest.repository_preparation_failed":
			s.GateFailure = "The workspace repository could not be prepared. Check repository access and retry."
		case "guest.lifecycle_interrupted":
			s.GateFailure = "Required workspace setup was interrupted. Review the setup log and retry."
		default:
			s.GateFailure = "Required workspace setup failed. Review the setup log and retry."
		}
	}
	return s, nil
}
