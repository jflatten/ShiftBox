package app

import (
	"context"
	"database/sql"
	"time"

	"github.com/jflatten/ShiftBox/internal/proxy"
)

// The caller holds the installation lock through the policy and revocation commit.
func revokePasswordOnlyLocalSessions(ctx context.Context, tx *sql.Tx, now time.Time) ([]string, error) {
	const affected = "revoked_at IS NULL AND local_totp_verified=0 AND user_id IN (SELECT id FROM users WHERE credential_mode='local')"
	stamp := now.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, "UPDATE origin_grants SET revoked_at=$1 WHERE revoked_at IS NULL AND session_id IN (SELECT id FROM sessions WHERE "+affected+")", stamp); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "UPDATE sessions SET revoked_at=$1,revocation_reason='local_mfa_required' WHERE "+affected+" RETURNING id", stamp)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ctx belongs to the controller. The durable revocation survives an interrupted response.
func closeRevokedLocalSessions(ctx context.Context, registry *proxy.Registry, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	sessions := make(map[string]bool, len(ids))
	for _, id := range ids {
		sessions[id] = true
	}
	match := func(scope proxy.Scope) bool { return sessions[scope.SessionID] }
	err := registry.CloseMatching(match)
	if err != nil {
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if registry.CloseMatching(match) == nil {
						return
					}
				}
			}
		}()
	}
	return err
}
