package auth

import (
	"context"
	"database/sql"
)

// HasLocalAdministrator checks recovery access while the caller holds the
// installation write lock. Pass the account that is about to lose access.
func HasLocalAdministrator(ctx context.Context, tx *sql.Tx, excludingID string) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id<>$1
 AND role='administrator' AND credential_mode='local' AND membership_state='active'
 AND must_change_password=0 AND mfa_reset_pending=0)`, excludingID).Scan(&ok)
	return ok, err
}
