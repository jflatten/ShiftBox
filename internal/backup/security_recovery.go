package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
)

// RecoverySecurity contains checkpoint evidence only. The restricted listener
// cannot contact guests or test a collector with restored credentials.
type RecoverySecurity struct {
	Destination     string             `json:"destination"`
	Enabled         bool               `json:"enabled"`
	PendingCount    int64              `json:"pendingCount"`
	CredentialReady bool               `json:"credentialReady"`
	Conflicts       []RecoveryConflict `json:"conflicts"`
	Token           string             `json:"token"`
}

type RecoveryConflict struct {
	WorkspaceName    string `json:"workspaceName"`
	GuestRevision    int64  `json:"guestRevision"`
	RestoredRevision int64  `json:"restoredRevision"`
}

func recoverySecurity(ctx context.Context, db recoveryQueryer, id string, now time.Time) (*RecoverySecurity, error) {
	s := RecoverySecurity{Conflicts: []RecoveryConflict{}}
	var config, membership, policy int64
	var kind, expiry, credential, ca string
	var configured bool
	err := db.QueryRowContext(ctx, `SELECT COALESCE(e.endpoint,''),e.enabled,e.revision,e.membership_revision,
 e.auth_kind,COALESCE(e.certificate_expires_at,''),COALESCE(e.credential_id,''),COALESCE(e.ca_id,''),
 (SELECT COUNT(*) FROM security_pending_deliveries),s.revision,
 s.snapshot_id IS NOT NULL OR EXISTS(SELECT 1 FROM security_project_policies)
 FROM security_export_settings e JOIN security_settings s USING(singleton) WHERE singleton=1`).Scan(
		&s.Destination, &s.Enabled, &config, &membership, &kind, &expiry, &credential, &ca, &s.PendingCount, &policy, &configured)
	if err != nil {
		return nil, err
	}
	s.CredentialReady = kind == "none" || credential != ""
	if kind == "mtls" {
		until, err := time.Parse(time.RFC3339Nano, expiry)
		s.CredentialReady = s.CredentialReady && err == nil && now.Before(until)
	}
	// Bind the approval to the queue membership revision, not just its size.
	h := sha256.New()
	enc := json.NewEncoder(h)
	if err := enc.Encode([]any{id, config, membership, policy, credential, ca, kind, expiry}); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT w.id,COALESCE(NULLIF(w.name,''),'Workspace'),w.generation,d.revision,
 COALESCE((SELECT MAX(c.revision) FROM security_coverage c WHERE c.workspace_id=w.id AND c.generation=w.generation),d.confirmed_revision,0),
 COALESCE(d.confirmed_revision,0),d.mode,COALESCE(d.snapshot_id,'')
 FROM workspaces w JOIN security_deployments d ON d.workspace_id=w.id AND d.generation=w.generation
 WHERE w.observed_state<>'deleted' AND d.revision=(SELECT MAX(x.revision) FROM security_deployments x
 WHERE x.workspace_id=w.id AND x.generation=w.generation) ORDER BY w.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c RecoveryConflict
		var workspace, mode, pin string
		var generation, confirmed int64
		if err := rows.Scan(&workspace, &c.WorkspaceName, &generation, &c.RestoredRevision, &c.GuestRevision, &confirmed, &mode, &pin); err != nil {
			return nil, err
		}
		if err := enc.Encode([]any{workspace, generation, c, confirmed, mode, pin}); err != nil {
			return nil, err
		}
		configured = configured || mode != "off"
		if c.GuestRevision != c.RestoredRevision || confirmed != c.RestoredRevision {
			s.Conflicts = append(s.Conflicts, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !configured && !s.Enabled && s.Destination == "" && s.PendingCount == 0 && len(s.Conflicts) == 0 {
		return nil, nil
	}
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	s.Token = fmt.Sprintf("%x", h.Sum(nil))
	return &s, nil
}

// The audit receipt is specific to this review version. Rechecking inventory
// invalidates the previous decision even when the queue is unchanged.
func securityReceipt(r RecoveryReview) string {
	return fmt.Sprintf("%s/%d/%s", r.ID, r.Version, r.Sections.Security.Token)
}

func releaseSecurity(ctx context.Context, tx *sql.Tx, r RecoveryReview, actor string, now time.Time) error {
	held := 0
	if s := r.Sections.Security; s != nil {
		var approved bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_events WHERE resource_type='recovery_security'
 AND resource_id=$1 AND action='recovery.review' AND outcome='recorded')`, securityReceipt(r)).Scan(&approved); err != nil {
			return err
		}
		if !approved {
			return ErrRecoveryReview
		}
		if !s.CredentialReady {
			held = 1
		}
		reason := "security_reviewed"
		if held == 1 {
			reason = "credential_replacement_required"
		}
		if _, err := audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: actor, Action: "recovery.activate", ResourceType: "recovery_security", ResourceID: r.ID, Outcome: "recorded", ReasonCode: reason}); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE security_export_settings SET dispatch_held=$1 WHERE singleton=1", held); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE security_settings SET rollout_held=0 WHERE singleton=1")
	return err
}
