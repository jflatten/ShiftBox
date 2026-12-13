package workspace

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/launchlog"
	"github.com/jflatten/ShiftBox/internal/provider"
)

// Provider effects remain authoritative when the optional diagnostic write fails.
func (s *Store) observeLaunchTiming(ctx context.Context, operationID, workspaceID string) context.Context {
	return provider.WithLaunchTiming(ctx, func(phase string, started, finished time.Time, effectErr error) {
		if s.LaunchLogs != nil {
			result := "succeeded"
			if effectErr != nil {
				result = "unconfirmed, checking provider state"
			}
			s.LaunchLogs.Append(workspaceID, uuid.NewString(), "[provider] "+strings.ReplaceAll(phase, "_", " ")+" "+result+" ("+finished.Sub(started).Round(time.Millisecond).String()+")\n")
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := launchlog.RecordProvider(writeCtx, s.db, operationID, phase, started, finished, effectErr); err != nil {
			slog.WarnContext(ctx, "Could not record provider launch timing", "operation_id", operationID, "phase", phase)
		}
	})
}

func (s *Store) markLaunchVMRunning(ctx context.Context, operationID string, inventory provider.Inventory) {
	if inventory.Power != provider.Running {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := launchlog.MarkVMRunning(writeCtx, s.db, operationID, inventory.ObservedAt); err != nil {
		slog.WarnContext(ctx, "Could not record provider running milestone", "operation_id", operationID)
	}
}
