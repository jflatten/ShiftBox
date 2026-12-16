package guest

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
)

// RuntimeAssignment exposes both validated sections to a capable Monitor guest.
func (e *Enrollment) RuntimeAssignment(ctx context.Context, c Contact) (*RuntimeOffer, error) {
	var offer RuntimeOffer
	var raw, agent string
	err := e.db.QueryRowContext(ctx, `SELECT d.revision,d.mode,s.runtime_json,s.agent_json FROM security_deployments d
 JOIN security_snapshots s ON s.id=d.snapshot_id
 WHERE d.workspace_id=$1 AND d.generation=$2 AND (SELECT rollout_held FROM security_settings WHERE singleton=1)=0 AND d.mode='monitor' AND d.status IN ('updating','current')
 AND d.revision=(SELECT COALESCE(confirmed_revision,revision) FROM security_deployments WHERE workspace_id=$1 AND generation=$2 ORDER BY revision DESC LIMIT 1)`, c.WorkspaceID, c.Generation).Scan(&offer.Revision, &offer.Mode, &raw, &agent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &offer.Rules); err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(agent), &offer.Agent); err != nil {
		return nil, err
	}
	return &offer, nil
}

func (e *Enrollment) ReceiveSecurity(ctx context.Context, leaf *x509.Certificate, now time.Time, generation int64, health *security.HealthReport, events []security.Event) ([]string, error) {
	var ids []string
	err := database.Transaction(ctx, e.db, func(tx *sql.Tx) error {
		c, err := e.authenticate(ctx, tx, leaf, now, false)
		if err != nil {
			return err
		}
		if generation != c.Generation || c.DesiredState != "running" {
			return security.ErrConflict
		}
		if health != nil {
			return security.RecordHealth(ctx, tx, c.WorkspaceID, generation, *health, now)
		}
		ids, err = security.IngestTx(ctx, tx, c.WorkspaceID, generation, events, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}
