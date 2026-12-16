package security

import (
	"context"
	"database/sql"
	"time"
)

// ExpireHistory removes evidence by controller receipt, then orphaned reviews
// via the finding foreign key. Active policy and audit records are independent.
func ExpireHistory(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := lockExport(ctx, tx)
	if err != nil {
		return err
	}
	if err = expirePending(ctx, tx, &s, now); err != nil {
		return err
	}
	var days int
	if err = tx.QueryRowContext(ctx, "SELECT history_days FROM security_settings WHERE singleton=1").Scan(&days); err != nil {
		return err
	}
	cutoff := stamp(now.UTC().AddDate(0, 0, -days))
	for _, q := range []string{
		"DELETE FROM security_occurrences WHERE received_at<$1",
		"DELETE FROM security_findings WHERE last_received_at<$1 AND NOT EXISTS (SELECT 1 FROM security_occurrences o WHERE o.finding_id=security_findings.id)",
		"DELETE FROM security_coverage_gaps WHERE ended_at<$1",
	} {
		if _, err = tx.ExecContext(ctx, q, cutoff); err != nil {
			return err
		}
	}
	return tx.Commit()
}
