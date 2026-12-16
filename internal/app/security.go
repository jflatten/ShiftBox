package app

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/jflatten/ShiftBox/internal/backup"
	"github.com/jflatten/ShiftBox/internal/security"
)

// RunSecurityMaintenance recovers committed publication intents on restart.
// Publication never holds the authenticated reporting transaction open.
func RunSecurityMaintenance(ctx context.Context, db *sql.DB, fence *backup.WriteFence) error {
	return runHistoryRetention(ctx, 15*time.Second, func(ctx context.Context) error {
		return withCheckpointActivity(ctx, fence, func() error {
			return securityMaintenancePass(ctx, db, time.Now().UTC())
		})
	}, func(error) { slog.WarnContext(ctx, "Security history or notification processing will retry") })
}

// Keep checkpoint evidence unchanged even if a worker is started on the
// restricted database before recovery activation.
func securityMaintenancePass(ctx context.Context, db *sql.DB, now time.Time) error {
	var active bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM installations WHERE singleton=1 AND state='active')").Scan(&active); err != nil || !active {
		return err
	}
	return errors.Join(security.ExpireCoverage(ctx, db, now), security.PublishPendingNotices(ctx, db, now))
}

// RunSecurityExport keeps collector outages independent of notice publication.
func RunSecurityExport(ctx context.Context, e *security.Exporter, fence *backup.WriteFence) error {
	return runHistoryRetention(ctx, time.Second, func(ctx context.Context) error {
		return withCheckpointActivity(ctx, fence, func() error { return e.Dispatch(ctx) })
	}, func(error) { slog.WarnContext(ctx, "Security export queue processing will retry") })
}
