package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
)

func (e *PowerExecutor) start(ctx context.Context, op operation.Operation, step operation.Step, req provider.CreateRequest) (provider.Inventory, error) {
	got, err := e.provider.Inspect(ctx, req.Ref)
	if err != nil {
		return got, err
	}
	if err := verifyWorkspaceVM(req, got); err != nil {
		return got, err
	}
	if got.Power == provider.Running {
		return got, nil
	}
	now := e.now().UTC()
	if got.Power != provider.Stopped || got.ObservedAt.Before(*op.StartedAt) || got.ObservedAt.After(now) {
		return got, provider.ErrOutcomeUnknown
	}
	requiresRecovery, err := e.store.needsEnrollment(ctx, req.Ref, "running", now)
	if err != nil {
		return got, err
	}
	start := provider.StartRequest{Ref: req.Ref, OperationID: op.ID, NetworkMode: req.NetworkMode, RequiresEnrollment: requiresRecovery}
	timed := e.store.observeLaunchTiming(ctx, op.ID, req.Ref.WorkspaceID)
	if requiresRecovery {
		if e.recovery == nil || e.recovery.enrollment == nil {
			return got, &operation.StepWaiting{Detail: "The stopped guest needs fresh enrollment media. Check the controller's recovery configuration."}
		}
		deliveryStarted := time.Now()
		start.EnrollmentMedia, err = e.recovery.enrollment.Deliver(ctx, op.ID, got, now,
			e.recovery.mediaRoot, e.recovery.endpoint, e.recovery.pollEndpoint, e.provider.DeliverEnrollment)
		provider.ReportLaunchTiming(timed, "enrollment_delivery", deliveryStarted, err)
		if err != nil {
			return got, &operation.StepWaiting{Detail: "ShiftBox could not deliver fresh enrollment data to the stopped guest. Check the provider and controller enrollment service.", Cause: err}
		}
	}
	// Recheck authorization after the external effect. Revocation may have
	// cancelled the start while the controller was delivering the media.
	current, err := e.request(ctx, op, step)
	if err != nil {
		return got, err
	}
	if current != req {
		return got, provider.ErrOwnershipMismatch
	}
	stillRequires, err := e.store.needsEnrollment(ctx, req.Ref, "running", e.now().UTC())
	if err != nil {
		return got, err
	}
	if stillRequires != start.RequiresEnrollment {
		return got, provider.ErrOutcomeUnknown
	}
	bootStarted := time.Now()
	got, err = e.provider.Start(timed, start)
	provider.ReportLaunchTiming(timed, "vm_start", bootStarted, err)
	return got, err
}

// needsEnrollment transitions only the current expired leaf on the verified
// stopped VM. The enrollment service separately checks grant authority.
func (s *Store) needsEnrollment(ctx context.Context, ref provider.WorkspaceRef, desired string, now time.Time) (bool, error) {
	var state, expiry string
	err := s.db.QueryRowContext(ctx, `SELECT r.state,COALESCE(r.certificate_not_after,'')
		FROM guest_registrations r JOIN workspaces w ON w.id=r.workspace_id AND w.generation=r.generation
		WHERE w.id=$1 AND w.generation=$2 AND w.installation_id=$3 AND w.ownership_marker=$4
		AND w.provider_instance_id=$5 AND w.desired_state=$6 AND w.deletion_commit_at IS NULL`,
		ref.WorkspaceID, ref.Generation, ref.InstallationID, ref.OwnershipMarker, ref.InstanceID, desired).Scan(&state, &expiry)
	if errors.Is(err, sql.ErrNoRows) || err == nil && state != "active" && state != "expired" {
		return false, &operation.StepFailure{Detail: "The retained guest identity is ineligible for automatic recovery. Ask an administrator to verify the workspace."}
	}
	if err != nil || state == "expired" {
		return state == "expired", err
	}
	deadline, err := time.Parse(time.RFC3339Nano, expiry)
	if err != nil {
		return false, &operation.StepFailure{Detail: "ShiftBox could not verify the retained guest's certificate expiration."}
	}
	if now.Before(deadline) {
		return false, nil
	}
	result, err := s.db.ExecContext(ctx, `UPDATE guest_registrations SET state='expired'
		WHERE workspace_id=$1 AND generation=$2 AND state='active' AND certificate_not_after=$3`,
		ref.WorkspaceID, ref.Generation, expiry)
	if err := capacityWrite(result, err); err != nil {
		return false, err
	}
	return true, nil
}
