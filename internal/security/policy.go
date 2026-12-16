package security

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var (
	ErrInvalidPolicy   = errors.New("invalid security policy")
	ErrPolicyForbidden = errors.New("security administrator required")
)

// A nil project field restores inheritance independently of the other field.
type PolicyEdit struct {
	Revision   int64   `json:"revision"`
	Mode       *Mode   `json:"mode"`
	SnapshotID *string `json:"snapshotId"`
}

type Policy struct {
	PolicyEdit
	EffectiveMode       Mode   `json:"effectiveMode"`
	EffectiveSnapshotID string `json:"effectiveSnapshotId"`
	ModeSource          string `json:"modeSource"`
	SnapshotSource      string `json:"snapshotSource"`
	Pending             int    `json:"pending"`
}

func resolvePolicy(global Settings, edit PolicyEdit) Policy {
	p := Policy{PolicyEdit: edit, EffectiveMode: global.DefaultMode, EffectiveSnapshotID: global.SelectedRuleset, ModeSource: "global", SnapshotSource: "global"}
	if edit.Mode != nil {
		p.EffectiveMode, p.ModeSource = *edit.Mode, "project"
	}
	if edit.SnapshotID != nil {
		p.EffectiveSnapshotID, p.SnapshotSource = *edit.SnapshotID, "project"
	}
	return p
}

func selection(ctx context.Context, tx *sql.Tx, project string) (Settings, Policy, error) {
	var s Settings
	var e PolicyEdit
	err := tx.QueryRowContext(ctx, `SELECT s.revision,COALESCE(s.repository,''),s.default_mode,COALESCE(s.snapshot_id,''),p.mode,p.snapshot_id
 FROM security_settings s LEFT JOIN security_project_policies p ON p.project_id=$1
 WHERE s.singleton=1 AND ($1='' OR EXISTS(SELECT 1 FROM project_templates WHERE id=$1 AND state='active'))`, project).
		Scan(&s.Revision, &s.Repository, &s.DefaultMode, &s.SelectedRuleset, &e.Mode, &e.SnapshotID)
	if errors.Is(err, sql.ErrNoRows) {
		return s, Policy{}, ErrInvalidPolicy
	}
	if err != nil {
		return s, Policy{}, err
	}
	e.Revision = s.Revision
	p := resolvePolicy(s, e)
	if project == "" {
		p.Mode = &s.DefaultMode
		if s.SelectedRuleset != "" {
			p.SnapshotID = &s.SelectedRuleset
		}
	}
	return s, p, nil
}

func ReadPolicy(ctx context.Context, tx *sql.Tx, project string) (Policy, error) {
	_, p, err := selection(ctx, tx, project)
	if err != nil {
		return Policy{}, err
	}
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspaces w
 JOIN security_deployments d ON d.workspace_id=w.id AND d.generation=w.generation
 WHERE ($1='' OR w.template_id=$1) AND w.desired_state<>'deleted' AND d.status<>'current'
 AND d.revision=(SELECT MAX(revision) FROM security_deployments WHERE workspace_id=w.id AND generation=w.generation)`, project).Scan(&p.Pending)
	return p, err
}

func validatePin(ctx context.Context, tx *sql.Tx, repository string, mode Mode, pin string) error {
	if pin == "" {
		if mode != Off {
			return ErrInvalidPolicy
		}
		return nil
	}
	_, err := LoadSnapshot(ctx, tx, repository, pin)
	if errors.Is(err, ErrSnapshot) {
		return ErrInvalidPolicy
	}
	return err
}

// A global change must also leave projects inheriting just one field valid.
func validateOverrides(ctx context.Context, tx *sql.Tx, s Settings) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT COALESCE(mode,$1),COALESCE(snapshot_id,$2) FROM security_project_policies WHERE mode IS NULL OR snapshot_id IS NULL`, s.DefaultMode, s.SelectedRuleset)
	if err != nil {
		return err
	}
	defer rows.Close()
	type pair struct {
		mode Mode
		pin  string
	}
	var pairs []pair
	for rows.Next() {
		var v pair
		if err := rows.Scan(&v.mode, &v.pin); err != nil {
			return err
		}
		pairs = append(pairs, v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, v := range pairs {
		if err := validatePin(ctx, tx, s.Repository, v.mode, v.pin); err != nil {
			return err
		}
	}
	return nil
}

// SavePolicy serializes every scope on the shared revision. Even deleting and
// re-creating the same override invalidates an editor's stale copy.
func SavePolicy(ctx context.Context, tx *sql.Tx, actor, project string, e PolicyEdit, now time.Time) (Policy, error) {
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND role='administrator' AND membership_state='active')`, actor).Scan(&allowed); err != nil {
		return Policy{}, err
	}
	if !allowed {
		return Policy{}, ErrPolicyForbidden
	}
	if project == "" && e.Mode == nil || e.Mode != nil && *e.Mode != Off && *e.Mode != Monitor && *e.Mode != Enforce || e.SnapshotID != nil && *e.SnapshotID == "" {
		return Policy{}, ErrInvalidPolicy
	}
	var rev int64
	err := tx.QueryRowContext(ctx, `UPDATE security_settings SET revision=revision WHERE singleton=1 AND revision=$1 AND rollout_held=0 RETURNING revision`, e.Revision).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return Policy{}, ErrConflict
	}
	if err != nil {
		return Policy{}, err
	}
	s, old, err := selection(ctx, tx, project)
	if err != nil {
		return Policy{}, err
	}
	if project == "" {
		s.SelectedRuleset = ""
	}
	p := resolvePolicy(s, e)
	if err := validatePin(ctx, tx, s.Repository, p.EffectiveMode, p.EffectiveSnapshotID); err != nil {
		return Policy{}, err
	}
	if project == "" {
		s.DefaultMode, s.SelectedRuleset = p.EffectiveMode, p.EffectiveSnapshotID
		if err := validateOverrides(ctx, tx, s); err != nil {
			return Policy{}, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE security_settings SET default_mode=$1,snapshot_id=$2,revision=revision+1 WHERE singleton=1`, e.Mode, e.SnapshotID)
	} else {
		if e.Mode == nil && e.SnapshotID == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM security_project_policies WHERE project_id=$1", project)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO security_project_policies(project_id,mode,snapshot_id,revision) VALUES($1,$2,$3,$4)
 ON CONFLICT(project_id) DO UPDATE SET mode=excluded.mode,snapshot_id=excluded.snapshot_id,revision=excluded.revision`, project, e.Mode, e.SnapshotID, rev+1)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE security_settings SET revision=revision+1 WHERE singleton=1")
		}
	}
	if err != nil {
		return Policy{}, err
	}
	if err := rollout(ctx, tx, actor, project, old, now); err != nil {
		return Policy{}, err
	}
	return ReadPolicy(ctx, tx, project)
}
