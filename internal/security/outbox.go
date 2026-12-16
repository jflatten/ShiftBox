package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Only fixed controller fields and approved event categories cross the queue boundary.
type exportRecord struct {
	Occurrence, Finding, Workspace, Project, Source, Rule, Decision, Mode, Commit, Phase, Reason, Resource, Severity string
	Observed, Received                                                                                               time.Time
}

func lockExport(ctx context.Context, tx *sql.Tx) (ExportStatus, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE security_export_settings SET revision=revision WHERE singleton=1"); err != nil {
		return ExportStatus{}, err
	}
	return ReadExport(ctx, tx)
}
func changed(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE security_export_settings SET membership_revision=membership_revision+1 WHERE singleton=1")
	return err
}
func cutoffAge(now time.Time, seconds int64) string {
	return stamp(now.UTC().AddDate(0, 0, -int(seconds/86400)).Add(-time.Duration(seconds%86400) * time.Second))
}
func expirePending(ctx context.Context, tx *sql.Tx, s *ExportStatus, now time.Time) error {
	res, err := tx.ExecContext(ctx, "DELETE FROM security_pending_deliveries WHERE created_at<=$1", cutoffAge(now, s.MaxAgeSeconds))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	s.PendingCount -= n
	s.membership++
	if _, err = tx.ExecContext(ctx, "UPDATE security_delivery_health SET expiry_losses=expiry_losses+$1", n); err != nil {
		return err
	}
	return changed(ctx, tx)
}

func admit(ctx context.Context, tx *sql.Tx, r exportRecord) error {
	s, err := lockExport(ctx, tx)
	if err != nil {
		return err
	}
	if !s.Enabled || !s.matches(r.Severity, r.Source, r.Project, r.Decision) {
		return nil
	}
	if err = expirePending(ctx, tx, &s, r.Received); err != nil {
		return err
	}
	if s.PendingCount >= s.MaxCount {
		_, err = tx.ExecContext(ctx, "UPDATE security_delivery_health SET capacity_losses=capacity_losses+1")
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO security_pending_deliveries(occurrence_id,payload_json,endpoint_version,created_at,next_attempt_at) VALUES($1,$2,$3,$4,$4)`, r.Occurrence, string(raw), s.version, stamp(r.Received))
	if err != nil {
		return err
	}
	return changed(ctx, tx)
}

type claim struct {
	record   exportRecord
	config   ExportConfig
	attempt  int64
	deadline string
}

func (e *Exporter) claim(ctx context.Context, tx *sql.Tx, item *claim) error {
	now := e.now()
	s, err := lockExport(ctx, tx)
	if err != nil {
		return err
	}
	if s.DispatchHeld {
		return nil
	}
	if err = expirePending(ctx, tx, &s, now); err != nil || !s.Enabled || s.PendingCount == 0 {
		return err
	}
	item.deadline = stamp(now.Add(30 * time.Second))
	var raw string
	err = tx.QueryRowContext(ctx, `UPDATE security_pending_deliveries SET claim_until=$1,attempt_count=attempt_count+1
 WHERE occurrence_id=(SELECT occurrence_id FROM security_pending_deliveries WHERE endpoint_version=$2 AND next_attempt_at<=$3 AND (claim_until IS NULL OR claim_until<=$3) ORDER BY next_attempt_at,occurrence_id LIMIT 1)
 RETURNING payload_json,attempt_count`, item.deadline, s.version, stamp(now)).Scan(&raw, &item.attempt)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(raw), &item.record); err != nil {
		return err
	}
	item.config = s.ExportConfig
	return e.prepare(ctx, tx, &item.config, s)
}
