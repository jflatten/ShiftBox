package security

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

// The partial index arbitrates concurrent creation. A conflict updates the
// unresolved row without disturbing assignment, review state or history.
func groupFinding(ctx context.Context, tx *sql.Tx, workspace string, e Event, severity Severity, at string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `INSERT INTO security_findings(workspace_id,source,rule_id,decision,id,first_received_at,last_received_at,peak_severity,predecessor_id)
 VALUES($1,$2,$3,$4,$5,$6,$6,$7,(SELECT f.id FROM security_findings f JOIN security_occurrences o ON o.finding_id=f.id WHERE f.workspace_id=$1 AND f.source=$2 AND f.rule_id=$3 AND f.decision=$4 AND f.state='resolved' ORDER BY o.cursor DESC LIMIT 1))
 ON CONFLICT(workspace_id,source,rule_id,decision) WHERE state<>'resolved' DO UPDATE SET
 last_received_at=CASE WHEN excluded.last_received_at>security_findings.last_received_at THEN excluded.last_received_at ELSE security_findings.last_received_at END,
 peak_severity=CASE WHEN 'critical' IN (security_findings.peak_severity,excluded.peak_severity) THEN 'critical'
 WHEN 'high' IN (security_findings.peak_severity,excluded.peak_severity) THEN 'high'
 WHEN 'medium' IN (security_findings.peak_severity,excluded.peak_severity) THEN 'medium' ELSE 'low' END RETURNING id`, workspace, e.Source, e.RuleID, e.Decision, uuid.NewString(), at, severity).Scan(&id)
	if err != nil || severity != Critical {
		return id, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE security_findings SET first_critical_at=$2 WHERE id=$1 AND first_critical_at IS NULL`, id, at)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return id, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO security_notice_intents(finding_id,created_at) SELECT $1,$2 FROM security_settings WHERE singleton=1 AND critical_notices=1`, id, at)
	return id, err
}

// PublishPendingNotices runs separately from intake. A failed publication
// rolls back its claim and leaves evidence available for review.
func PublishPendingNotices(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `UPDATE security_notice_intents SET published_at=$1 WHERE published_at IS NULL RETURNING finding_id`, stamp(now))
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		_, err = tx.ExecContext(ctx, `INSERT INTO notices(id,severity,title,body,effective_at,created_at,audience,origin,finding_id)
 VALUES($1,'critical','Critical security finding','Review this finding in Administration → Security.',$2,$2,'admin','system',$3) ON CONFLICT(finding_id) DO NOTHING`, uuid.NewString(), stamp(now), id)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
