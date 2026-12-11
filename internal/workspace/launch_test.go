package workspace

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
)

// TestLaunchAdmission commits the launch snapshot, reservation, and operation
// at once, replays the original operation, and rolls back a refused launch.
func TestLaunchAdmission(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			ctx := context.Background()
			db := openWorkspaceDatabase(t, profile)
			seedReservationWorkspaces(t, db)
			defer func() {
				for _, stmt := range []string{
					"DELETE FROM operation_events WHERE operation_id='test-launch-op'",
					"DELETE FROM operation_steps WHERE operation_id='test-launch-op'",
					"DELETE FROM operations WHERE id='test-launch-op'",
					"DELETE FROM reservations WHERE workspace_id IN ('launch-one','launch-two')",
					"DELETE FROM workspaces WHERE id IN ('launch-one','launch-two')",
					"DELETE FROM capacity_budgets WHERE installation_id=$1",
				} {
					var args []any
					if stmt == "DELETE FROM capacity_budgets WHERE installation_id=$1" {
						args = append(args, testInstallation)
					}
					if _, err := db.Exec(stmt, args...); err != nil {
						t.Errorf("clean up launch fixture: %v", err)
					}
				}
			}()
			now := time.Now().UTC()
			store := NewStore(db)
			allocation := Allocation{CPU: 2, MemoryMiB: 1024, DiskMiB: 40}
			if err := store.SetCapacityBudget(ctx, testInstallation, allocation, 0, "reservation-owner", now); err != nil {
				t.Fatal(err)
			}
			sequence := 0
			journal := operation.NewJournal(db, func() time.Time { return now }, func() string {
				sequence++
				if sequence == 1 {
					return "test-launch-op"
				}
				return "refused-launch-op"
			})
			launch := LaunchIntent{
				InstallationID: testInstallation, WorkspaceID: "launch-one", OwnerID: "reservation-owner",
				RequestKey: "launch-request-one", TemplateID: "template", TemplateRevision: 1, ArtifactID: "reservation-artifact",
				RepositoryURL: "https://github.com/example/project", DevcontainerPath: ".devcontainer/devcontainer.json",
				Allocation: allocation, NetworkPolicyJSON: `{"mode":"shared"}`, SecretNames: []string{"API_KEY"}, OwnershipMarker: "owned-one",
			}
			initialRetention := int64(3600)
			launch.RetentionSeconds = &initialRetention
			admit := func(intent LaunchIntent) (operation.Operation, error) {
				var result operation.Operation
				err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
					var err error
					result, err = AdmitLaunch(ctx, tx, journal, intent, now)
					return err
				})
				return result, err
			}
			// The same amd64 architecture must not allow an EC2 deployment to
			// pin an existing UTM bundle in its launch snapshot.
			cloud := launch
			cloud.ProviderKind = "ec2"
			cloud.Allocation = Allocation{CPU: 2, MemoryMiB: 4096, DiskMiB: 32768}
			if _, err := admit(cloud); !errors.Is(err, ErrCapacityConflict) {
				t.Fatalf("EC2 admission with a UTM bundle = %v, want refusal", err)
			}
			first, err := admit(launch)
			if err != nil || first.WorkspaceID == nil || *first.WorkspaceID != launch.WorkspaceID || first.Status != "pending" || len(first.Steps) < 4 {
				t.Fatalf("AdmitLaunch = %+v, %v, want pending operation with persisted workflow", first, err)
			}
			checkReservation(t, db, launch.WorkspaceID, "reserved", "reserved")
			var desired, observed, names string
			var deadline sql.NullString
			err = db.QueryRow("SELECT desired_state,observed_state,secret_names_json,retention_deadline FROM workspaces WHERE id=$1", launch.WorkspaceID).
				Scan(&desired, &observed, &names, &deadline)
			if err != nil || desired != "running" || observed != "unknown" || names != `["API_KEY"]` ||
				deadline.String != now.Add(time.Hour).Format(time.RFC3339Nano) {
				t.Errorf("launch snapshot = %s/%s %s, deadline %v, %v, want running/unknown, captured names and deadline one hour from launch", desired, observed, names, deadline, err)
			}

			launch.WorkspaceID = "launch-two"
			launch.OwnershipMarker = "owned-two"
			if _, err := db.ExecContext(ctx, "UPDATE workspaces SET retention_seconds=7200 WHERE id=$1", "launch-one"); err != nil {
				t.Fatal(err)
			}
			replay, err := admit(launch)
			if err != nil || replay.ID != first.ID || sequence != 1 {
				t.Fatalf("replayed launch = %s, %v, counter %d, want original operation", replay.ID, err, sequence)
			}
			launch.TemplateRevision++
			if _, err := admit(launch); !errors.Is(err, ErrLaunchConflict) {
				t.Errorf("reused key with revised template = %v, want conflict", err)
			}
			launch.RequestKey = "launch-request-two"
			var capacity *CapacityError
			if _, err := admit(launch); !errors.As(err, &capacity) {
				t.Errorf("over-capacity admission = %v, want capacity error", err)
			}
			var count int
			if err := db.QueryRow("SELECT COUNT(*) FROM workspaces WHERE id='launch-two'").Scan(&count); err != nil || count != 0 {
				t.Errorf("refused workspace count = %d, %v, want zero", count, err)
			}
			if err := db.QueryRow("SELECT COUNT(*) FROM operations WHERE requested_by=$1", launch.OwnerID).Scan(&count); err != nil || count != 1 {
				t.Errorf("operation count = %d, %v, want one", count, err)
			}
		})
	}
}

// TestLaunchSnapshotRejectsUnverifiedInput keeps structurally invalid snapshots
// out of admission before they can create pending work.
func TestLaunchSnapshotRejectsUnverifiedInput(t *testing.T) {
	_, err := AdmitLaunch(context.Background(), nil, nil, LaunchIntent{}, time.Now())
	if !errors.Is(err, provider.ErrInvalidState) {
		t.Errorf("empty launch = %v, want invalid state", err)
	}
}

// TestLaunchSnapshotsOwnerDotfiles checks that concurrent users of one template
// get their own launch-time choices and request retries retain the original choice.
func TestLaunchSnapshotsOwnerDotfiles(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC()
			db := openWorkspaceDatabase(t, profile)
			seedReservationWorkspaces(t, db)
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tx.Rollback() })
			if _, err := tx.ExecContext(ctx, `INSERT INTO capacity_budgets
				(installation_id,cpu_limit,memory_mib_limit,disk_mib_limit,updated_by,updated_at,version)
				VALUES($1,16,8192,1024,'reservation-owner',$2,1)`, testInstallation, testStamp); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO users
				(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
				VALUES('dotfiles-member','dotfiles@example.test','member','active','local','setup',$1,$1,1)`, testStamp); err != nil {
				t.Fatal(err)
			}

			const first = "https://github.com/dev/dotfiles.git"
			const second = "https://bitbucket.org/team/settings.git"
			setPreference := func(owner string, url any) {
				t.Helper()
				if _, err := tx.ExecContext(ctx, "UPDATE users SET dotfiles_repository_url=$1 WHERE id=$2", url, owner); err != nil {
					t.Fatal(err)
				}
			}
			journal := operation.NewJournal(db, func() time.Time { return now }, uuid.NewString)
			admit := func(owner, id string, want sql.NullString) {
				t.Helper()
				launch := LaunchIntent{
					InstallationID: testInstallation, WorkspaceID: id, OwnerID: owner,
					RequestKey: "dotfiles-request-" + id, TemplateID: "template", TemplateRevision: 1, ArtifactID: "reservation-artifact",
					RepositoryURL: "https://github.com/example/project", DevcontainerPath: ".devcontainer/devcontainer.json",
					Allocation: Allocation{CPU: 2, MemoryMiB: 1024, DiskMiB: 40}, NetworkPolicyJSON: `{"mode":"shared"}`, OwnershipMarker: "owned-" + id,
				}
				op, err := AdmitLaunch(ctx, tx, journal, launch, now)
				if err != nil || op.WorkspaceID == nil || *op.WorkspaceID != id {
					t.Fatalf("AdmitLaunch(%s, %s) = %+v, %v, want operation for %s", owner, id, op, err, id)
				}
				var got sql.NullString
				if err := tx.QueryRowContext(ctx, "SELECT dotfiles_repository_url FROM workspaces WHERE id=$1", id).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("AdmitLaunch(%s, %s) dotfiles = %v, want %v", owner, id, got, want)
				}
			}

			a, b := sql.NullString{String: first, Valid: true}, sql.NullString{String: second, Valid: true}
			setPreference("reservation-owner", first)
			setPreference("dotfiles-member", second)
			admit("reservation-owner", "first", a)
			admit("dotfiles-member", "second", b)
			setPreference("reservation-owner", second)
			admit("reservation-owner", "first", a)
			admit("reservation-owner", "changed", b)
			setPreference("reservation-owner", nil)
			admit("reservation-owner", "first", a)
			admit("reservation-owner", "cleared", sql.NullString{})
		})
	}
}
