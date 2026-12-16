package security

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrConflict = errors.New("security report conflicts with current assignment")

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }

type Coverage struct {
	Mode                                                   Mode
	Source                                                 Source
	Running, MissingHook                                   bool
	Generation, Revision, ReportGeneration, ReportRevision int64
	LastReceived, LastProbe                                time.Time
	Dropped, Rejected                                      int64
}

const staleAfter = 90 * time.Second

func (c Coverage) Status(now time.Time) string {
	switch {
	case c.Mode == Off:
		return "disabled"
	case !c.Running:
		return "inactive"
	case c.Generation != c.ReportGeneration || c.Revision != c.ReportRevision:
		return "unverified"
	case c.MissingHook:
		return "unavailable"
	case c.LastReceived.IsZero():
		return "unverified"
	case now.Sub(c.LastReceived) >= staleAfter:
		return "unavailable"
	case c.LastProbe.IsZero():
		return "unverified"
	case now.Sub(c.LastProbe) >= staleAfter:
		return "unavailable"
	case c.Dropped > 0 || c.Rejected > 0:
		return "degraded"
	default:
		return "healthy"
	}
}

type HealthReport struct {
	ExpandedInputs bool   `json:"expandedInputs,omitempty"`
	Digest         string `json:"digest,omitempty"`
	FailureCode    string `json:"failureCode,omitempty"`
	AgentInstalled bool   `json:"agentInstalled,omitempty"`
	MissingHook    bool   `json:"missingHook,omitempty"`
	AgentDegraded  bool   `json:"agentDegraded,omitempty"`
	Revision       int64  `json:"revision"`
	Mode           Mode   `json:"mode"`
	RuntimeReady   bool   `json:"runtimeReady"`
	AgentReady     bool   `json:"agentReady"`
	Dropped        int64  `json:"droppedCount"`
	Rejected       int64  `json:"rejectedCount"`
}

// Serialize reports for one workspace without advancing developer activity.
func lockWorkspace(ctx context.Context, tx *sql.Tx, id string, gen int64) (string, string, error) {
	var owner, project string
	err := tx.QueryRowContext(ctx, `UPDATE workspaces SET generation=generation WHERE id=$1 AND generation=$2 AND desired_state='running' RETURNING owner_user_id,template_id`, id, gen).Scan(&owner, &project)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrConflict
	}
	return owner, project, err
}

func gap(ctx context.Context, tx *sql.Tx, id string, gen int64, source Source, status string, at time.Time) error {
	args := []any{id, gen, source, stamp(at)}
	if _, err := tx.ExecContext(ctx, `UPDATE security_coverage_gaps SET ended_at=$4 WHERE workspace_id=$1 AND generation=$2 AND source=$3 AND ended_at IS NULL AND reason_code<>$5`, append(args, status)...); err != nil {
		return err
	}
	if status != "unavailable" && status != "degraded" && status != "unverified" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO security_coverage_gaps(workspace_id,generation,source,started_at,reason_code,id)
 SELECT $1,$2,$3,$4,$5,$6 WHERE NOT EXISTS(SELECT 1 FROM security_coverage_gaps WHERE workspace_id=$1 AND generation=$2 AND source=$3 AND ended_at IS NULL)`, append(args, status, uuid.NewString())...)
	return err
}

// RecordHealth keeps component readiness distinct from paired confirmation.
func RecordHealth(ctx context.Context, tx *sql.Tx, id string, gen int64, r HealthReport, now time.Time) error {
	if _, _, err := lockWorkspace(ctx, tx, id, gen); err != nil {
		return err
	}
	var rev int64
	var mode Mode
	var state, digest string
	var negotiated, native bool
	err := tx.QueryRowContext(ctx, `SELECT d.revision,d.mode,d.status,COALESCE(s.digest,''),COALESCE(s.prempti_path,'')<>'',
 EXISTS(SELECT 1 FROM security_coverage WHERE workspace_id=$1 AND generation=$2 AND engine_version='0.45.2' AND catalog_version='1')
 FROM security_deployments d LEFT JOIN security_snapshots s ON s.id=d.snapshot_id
 WHERE d.workspace_id=$1 AND d.generation=$2 ORDER BY d.revision DESC LIMIT 1`, id, gen).Scan(&rev, &mode, &state, &digest, &native, &negotiated)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	// Legacy monitor-only guests predate digest negotiation.
	legacy := mode == Monitor && !native && !negotiated && r.Digest == "" && r.FailureCode == ""
	if r.ExpandedInputs && (!native || mode == Off) || r.Revision != rev || r.Mode != mode || !legacy && r.Digest != digest || r.Dropped < 0 || r.Rejected < 0 {
		return ErrConflict
	}
	if (r.AgentReady || r.AgentInstalled) && (r.MissingHook || r.AgentDegraded) || mode == Off && (r.RuntimeReady || r.AgentReady || r.AgentInstalled || r.AgentDegraded || r.MissingHook) {
		return ErrConflict
	}
	if r.FailureCode != "" {
		switch r.FailureCode {
		case "validation_failed", "staging_failed", "restore_failed", "probe_failed", "commit_failed":
		default:
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, `UPDATE security_deployments SET status='failed',error_code=$4,error_at=$5 WHERE workspace_id=$1 AND generation=$2 AND revision=$3`, id, gen, rev, r.FailureCode, stamp(now))
		if err != nil || r.FailureCode != "restore_failed" {
			return err
		}
	}
	for _, src := range []Source{Falco, Prempti} {
		c := Coverage{Running: true, Source: src, Mode: mode, Generation: gen, ReportGeneration: gen, Revision: rev, ReportRevision: rev, LastReceived: now}
		if src == Falco {
			c.Dropped, c.Rejected = r.Dropped, r.Rejected
		}
		var probe any
		if src == Falco && r.RuntimeReady || src == Prempti && r.AgentReady {
			c.LastProbe = now
			probe = stamp(now)
		}
		c.MissingHook = src == Prempti && r.MissingHook
		status := c.Status(now)
		// Input scope is a property of the applied policy. Only a failed
		// sensor or missing evidence opens a health gap.
		if src == Prempti && !r.MissingHook && r.AgentDegraded {
			status = "degraded"
		}
		if r.FailureCode == "restore_failed" {
			status = "unavailable"
			probe = nil
		}
		// An installed broker passed its probe but has not handled a tool.
		// Keep interception unverified in storage and retain the fresh probe
		// separately so older reports without proof cannot look ready.
		waiting := src == Prempti && status == "unverified" && r.AgentInstalled
		if waiting {
			probe = stamp(now)
		}
		var prev sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT last_received_at FROM security_coverage WHERE workspace_id=$1 AND generation=$2 AND source=$3`, id, gen, src).Scan(&prev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if last, e := time.Parse(time.RFC3339Nano, prev.String); e == nil && now.Sub(last) >= staleAfter {
			if err := gap(ctx, tx, id, gen, src, "unavailable", last.Add(staleAfter)); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO security_coverage(workspace_id,generation,source,status,last_probe_at,last_received_at,dropped_count,rejected_count,revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(workspace_id,generation,source) DO UPDATE SET status=excluded.status,last_probe_at=excluded.last_probe_at,last_received_at=excluded.last_received_at,dropped_count=excluded.dropped_count,rejected_count=excluded.rejected_count,revision=excluded.revision`, id, gen, src, status, probe, stamp(now), c.Dropped, c.Rejected, rev)
		if err != nil {
			return err
		}
		// The Falco row holds negotiation data for the transport. Only the
		// Prempti row describes the input projection of this guest.
		if src == Prempti {
			version := "1"
			if r.ExpandedInputs {
				version = "2"
			}
			if _, err = tx.ExecContext(ctx, `UPDATE security_coverage SET catalog_version=$3 WHERE workspace_id=$1 AND generation=$2 AND source='prempti' AND COALESCE(catalog_version,'')<>$3`, id, gen, version); err != nil {
				return err
			}
		}
		if waiting {
			status = "ready"
		}
		if err = gap(ctx, tx, id, gen, src, status, now); err != nil {
			return err
		}
	}
	if r.FailureCode == "" && state != "current" && (mode == Off || r.RuntimeReady && (r.AgentReady || r.AgentInstalled)) {
		_, err = tx.ExecContext(ctx, `UPDATE security_deployments SET status='current',error_code=NULL,error_at=NULL,confirmed_revision=revision,confirmed_at=$4 WHERE workspace_id=$1 AND generation=$2 AND revision=$3`, id, gen, rev, stamp(now))
	}
	return err
}

// ExpireCoverage opens gaps at the freshness deadline even if maintenance runs late.
func ExpireCoverage(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `UPDATE security_coverage AS c SET status=CASE WHEN EXISTS
 (SELECT 1 FROM workspaces w WHERE w.id=c.workspace_id AND w.generation=c.generation AND w.desired_state='running')
 THEN 'unavailable' ELSE 'inactive' END
 WHERE status NOT IN ('disabled','inactive') AND (
 (status<>'unavailable' AND last_received_at<=$1) OR NOT EXISTS
 (SELECT 1 FROM workspaces w WHERE w.id=c.workspace_id AND w.generation=c.generation AND w.desired_state='running'))
 RETURNING workspace_id,generation,source,status,last_received_at`, stamp(now.Add(-staleAfter)))
	if err != nil {
		return err
	}
	defer rows.Close()
	type change struct {
		id, status string
		gen        int64
		src        Source
		last       sql.NullString
	}
	var changes []change
	for rows.Next() {
		var c change
		if err = rows.Scan(&c.id, &c.gen, &c.src, &c.status, &c.last); err != nil {
			return err
		}
		changes = append(changes, c)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		at := now
		if c.status == "unavailable" {
			if last, e := time.Parse(time.RFC3339Nano, c.last.String); e == nil {
				at = last.Add(staleAfter)
			}
		}
		if err = gap(ctx, tx, c.id, c.gen, c.src, c.status, at); err != nil {
			return err
		}
	}
	return tx.Commit()
}
