package security

import (
	"context"
	"database/sql"
	"math/rand/v2"
	"time"
)

func (e *Exporter) transaction(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Dispatch delivers at most one committed record. A crash after sending can
// replay the same identifier once the claim expires.
func (e *Exporter) Dispatch(ctx context.Context) error {
	// Avoid taking a database write lock when the queue is empty.
	var pending bool
	if err := e.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM security_pending_deliveries)").Scan(&pending); err != nil || !pending {
		return err
	}
	unlock := e.Lock()
	defer unlock()
	var item claim
	err := e.transaction(ctx, func(tx *sql.Tx) error { return e.claim(ctx, tx, &item) })
	if err != nil || item.record.Occurrence == "" {
		return err
	}
	result := e.send(ctx, item.config, item.record)
	return e.transaction(ctx, func(tx *sql.Tx) error {
		if _, err := lockExport(ctx, tx); err != nil {
			return err
		}
		now := e.now()
		id := item.record.Occurrence
		if result.accepted || result.rejected {
			res, err := tx.ExecContext(ctx, "DELETE FROM security_pending_deliveries WHERE occurrence_id=$1 AND claim_until=$2", id, item.deadline)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err
			}
			if err = changed(ctx, tx); err != nil {
				return err
			}
			if result.accepted {
				_, err = tx.ExecContext(ctx, "UPDATE security_delivery_health SET last_success_at=$1,failure_code=NULLIF($2,''),next_retry_at=NULL", stamp(now), result.code)
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE security_delivery_health SET rejection_losses=rejection_losses+1,failure_code=$1,next_retry_at=NULL", result.code)
			}
			return err
		}
		delay := time.Second << min(item.attempt, 9)
		next := now.Add(delay + rand.N(delay/2))
		var limit any
		if result.retryAfter.After(now) {
			next = result.retryAfter
			limit = stamp(next)
		}
		res, err := tx.ExecContext(ctx, `UPDATE security_pending_deliveries SET claim_until=NULL,next_attempt_at=$1,retry_after=$2 WHERE occurrence_id=$3 AND claim_until=$4`, stamp(next), limit, id, item.deadline)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE security_delivery_health SET failure_code=$1,next_retry_at=$2", result.code, stamp(next))
		return err
	})
}

func (e *Exporter) Retry(ctx context.Context, tx *sql.Tx, revision int64) error {
	s, err := lockExport(ctx, tx)
	if err != nil {
		return err
	}
	if s.Revision != revision || !s.Enabled || s.DispatchHeld {
		return ErrConflict
	}
	_, err = tx.ExecContext(ctx, `UPDATE security_pending_deliveries SET next_attempt_at=CASE WHEN retry_after>$1 THEN retry_after ELSE $1 END WHERE claim_until IS NULL`, stamp(e.now()))
	return err
}

func (e *Exporter) Test(ctx context.Context, c ExportConfig) error {
	err := e.transaction(ctx, func(tx *sql.Tx) error {
		s, err := ReadExport(ctx, tx)
		if err != nil {
			return err
		}
		return e.prepare(ctx, tx, &c, s)
	})
	if err != nil {
		return err
	}
	if !e.send(ctx, c, exportRecord{Received: e.now()}).accepted {
		return ErrExport
	}
	return nil
}
