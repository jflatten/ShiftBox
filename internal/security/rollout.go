package security

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
)

func policyIdentity(p Policy) string {
	return fmt.Sprintf("%d:%s/%s:%s/%s", p.Revision, p.ModeSource, p.EffectiveMode, p.SnapshotSource, p.EffectiveSnapshotID)
}

// Apply to every live generation using this stable project, regardless of the
// template revision it launched from. The caller wakes watchers after commit.
func rollout(ctx context.Context, tx *sql.Tx, actor, project string, old Policy, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,generation FROM workspaces WHERE desired_state<>'deleted' AND ($1='' OR template_id=$1) ORDER BY id`, project)
	if err != nil {
		return err
	}
	defer rows.Close()
	type target struct {
		id  string
		gen int64
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.gen); err != nil {
			return err
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range targets {
		if err := EnsureDeployment(ctx, tx, t.id, t.gen, now); err != nil {
			return err
		}
	}
	_, next, err := selection(ctx, tx, project)
	if err != nil {
		return err
	}
	if project == "" {
		project = "global"
	}
	resource := project + " " + policyIdentity(old) + " > " + policyIdentity(next)
	_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: actor, Action: "security.configure", ResourceType: "security_policy", ResourceID: resource, Outcome: "ok", ReasonCode: "policy_saved"})
	return err
}

// EnsureDeployment runs on a negotiated guest poll as well as a policy save.
// The workspace lock also serializes against acknowledgements. A new row keeps
// delayed evidence addressable and carries forward the exact confirmed pair.
func EnsureDeployment(ctx context.Context, tx *sql.Tx, id string, gen int64, now time.Time) error {
	var project, desired, observed string
	err := tx.QueryRowContext(ctx, `UPDATE workspaces SET generation=generation WHERE id=$1 AND generation=$2 AND desired_state<>'deleted' AND (SELECT rollout_held FROM security_settings WHERE singleton=1)=0
 RETURNING template_id,desired_state,observed_state`, id, gen).Scan(&project, &desired, &observed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	var mode Mode
	var snapshot sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(p.mode,s.default_mode),COALESCE(p.snapshot_id,s.snapshot_id)
 FROM security_settings s LEFT JOIN security_project_policies p ON p.project_id=$1 WHERE s.singleton=1`, project).Scan(&mode, &snapshot)
	if err != nil {
		return err
	}
	var previous Mode
	var pin, at sql.NullString
	var revision int64
	var confirmed sql.NullInt64
	var status string
	err = tx.QueryRowContext(ctx, `SELECT revision,mode,snapshot_id,confirmed_revision,confirmed_at,status FROM security_deployments
 WHERE workspace_id=$1 AND generation=$2 ORDER BY revision DESC LIMIT 1`, id, gen).Scan(&revision, &previous, &pin, &confirmed, &at, &status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	state := "updating"
	if desired != "running" || observed == "unreachable" || observed == "stopped" || observed == "failed" {
		state = "offline"
	}
	if previous == mode && snapshot == pin {
		if status == "offline" && state == "updating" {
			_, err = tx.ExecContext(ctx, `UPDATE security_deployments SET status='updating' WHERE workspace_id=$1 AND generation=$2 AND revision=$3`, id, gen, revision)
			return err
		}
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, gen, revision+1, mode, snapshot, state, stamp(now), confirmed, at)
	return err
}
