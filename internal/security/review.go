package security

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/audit"
)

var ErrInvalidReview = errors.New("invalid finding review")

type ReviewEdit struct {
	Revision   int64  `json:"revision"`
	AssigneeID string `json:"assigneeId"`
	State      string `json:"state"`
	Note       string `json:"note"`
	Reason     string `json:"reason"`
}

type Reviewer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ReviewEntry struct {
	Type            string `json:"type"`
	Actor           string `json:"actor"`
	At              string `json:"at"`
	OldState        string `json:"oldState,omitempty"`
	NewState        string `json:"newState,omitempty"`
	OldAssignee     string `json:"oldAssignee,omitempty"`
	NewAssignee     string `json:"newAssignee,omitempty"`
	Note            string `json:"note,omitempty"`
	Reason          string `json:"reason,omitempty"`
	OperationID     string `json:"operationId,omitempty"`
	OperationStatus string `json:"operationStatus,omitempty"`
}

// Keep reviewer-only fields off list, notification and owner projections.
type Investigation struct {
	MetadataCatalog *MetadataCatalog `json:"metadataCatalog,omitempty"`
	Alert
	AssigneeID       string        `json:"assigneeId,omitempty"`
	Assignee         string        `json:"assignee,omitempty"`
	Reviewers        []Reviewer    `json:"reviewers"`
	History          []ReviewEntry `json:"history"`
	CanStop          bool          `json:"canStop"`
	WorkspaceVersion int64         `json:"workspaceVersion"`
}

const reviewerCriteria = "role='administrator' AND membership_state='active'"

func activeReviewer(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var allowed bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND "+reviewerCriteria+")", id).Scan(&allowed)
	return allowed, err
}

func validResolution(reason string) bool {
	switch reason {
	case "confirmed_security_incident", "false_positive", "expected_development_activity", "accepted_risk", "remediated":
		return true
	}
	return false
}

// SaveReview advances the revision and appends the human action in one transaction.
// Ingestion can update occurrence counts without invalidating the review draft.
func SaveReview(ctx context.Context, tx *sql.Tx, actor, id string, e ReviewEdit, now time.Time) error {
	ok, err := activeReviewer(ctx, tx, actor)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPolicyForbidden
	}
	var state, assigned string
	var revision int64
	err = tx.QueryRowContext(ctx, "SELECT state,COALESCE(assignee_id,''),review_revision FROM security_findings WHERE id=$1", id).Scan(&state, &assigned, &revision)
	if err != nil {
		return err
	}
	if e.Revision < 1 {
		return ErrInvalidReview
	}
	if e.Revision != revision {
		return ErrConflict
	}
	entry := ReviewEntry{}
	switch {
	case e.AssigneeID != "" && e.State == "" && e.Note == "" && e.Reason == "":
		eligible, err := activeReviewer(ctx, tx, e.AssigneeID)
		if err != nil {
			return err
		}
		if !eligible || assigned == e.AssigneeID {
			return ErrInvalidReview
		}
		entry.Type, entry.OldAssignee, entry.NewAssignee = "assignment", assigned, e.AssigneeID
		assigned = e.AssigneeID
	case e.Note != "" && e.AssigneeID == "" && e.State == "" && e.Reason == "":
		entry.Type, entry.Note = "note", strings.TrimSpace(e.Note)
		if entry.Note == "" || strings.ContainsRune(e.Note, 0) {
			return ErrInvalidReview
		}
	case e.State != "" && e.AssigneeID == "" && e.Note == "":
		begin := state == "open" && e.State == "under_review" && e.Reason == ""
		resolve := (state == "open" || state == "under_review") && e.State == "resolved" && validResolution(e.Reason)
		if !begin && !resolve {
			return ErrInvalidReview
		}
		entry.Type, entry.OldState, entry.NewState, entry.Reason = "state", state, e.State, e.Reason
		state = e.State
	default:
		return ErrInvalidReview
	}
	result, err := tx.ExecContext(ctx, `UPDATE security_findings SET state=$1,assignee_id=NULLIF($2,''),review_revision=review_revision+1 WHERE id=$3 AND review_revision=$4`, state, assigned, id, e.Revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return appendReview(ctx, tx, actor, id, entry, now)
}

func appendReview(ctx context.Context, tx *sql.Tx, actor, id string, e ReviewEntry, now time.Time) error {
	// Time-ordered IDs break ties when multiple changes share a timestamp.
	key, err := uuid.NewV7()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO security_reviews(id,finding_id,actor_id,created_at,change_type,old_state,new_state,old_assignee_id,new_assignee_id,note,resolution_code,operation_id)
 VALUES($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),NULLIF($8,''),NULLIF($9,''),NULLIF($10,''),NULLIF($11,''),NULLIF($12,''))`, key.String(), id, actor, stamp(now), e.Type, e.OldState, e.NewState, e.OldAssignee, e.NewAssignee, e.Note, e.Reason, e.OperationID)
	if err != nil {
		return err
	}
	_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: actor, Action: "security.review", ResourceType: "security_finding", ResourceID: id, Outcome: "allowed", ReasonCode: e.Type})
	return err
}

func ReadInvestigation(ctx context.Context, tx *sql.Tx, a Alert) (Investigation, error) {
	d := Investigation{Alert: a, Reviewers: []Reviewer{}, History: []ReviewEntry{}}
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(f.assignee_id,''),COALESCE(NULLIF(u.display_name,''),u.primary_email,''),w.version,
 w.desired_state='running' AND w.observed_state='running' AND w.provider_instance_id IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.workspace_id=w.id AND o.generation=w.generation AND o.status IN ('pending','running','waiting'))
 FROM security_findings f JOIN workspaces w ON w.id=f.workspace_id LEFT JOIN users u ON u.id=f.assignee_id WHERE f.id=$1`, a.ID).Scan(&d.AssigneeID, &d.Assignee, &d.WorkspaceVersion, &d.CanStop)
	if err != nil {
		return d, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,COALESCE(NULLIF(display_name,''),primary_email) FROM users WHERE "+reviewerCriteria+" ORDER BY 2,id")
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Reviewer
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return d, err
		}
		d.Reviewers = append(d.Reviewers, r)
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	history, err := tx.QueryContext(ctx, `SELECT r.change_type,COALESCE(NULLIF(actor.display_name,''),actor.primary_email),r.created_at,COALESCE(r.old_state,''),COALESCE(r.new_state,''),
 COALESCE(NULLIF(prev.display_name,''),prev.primary_email,''),COALESCE(NULLIF(next_user.display_name,''),next_user.primary_email,''),COALESCE(r.note,''),COALESCE(r.resolution_code,''),COALESCE(o.id,''),COALESCE(o.status,'')
 FROM security_reviews r JOIN users actor ON actor.id=r.actor_id
 LEFT JOIN users prev ON prev.id=r.old_assignee_id LEFT JOIN users next_user ON next_user.id=r.new_assignee_id
 LEFT JOIN operations o ON o.id=r.operation_id WHERE finding_id=$1 ORDER BY r.created_at,r.id`, a.ID)
	if err != nil {
		return d, err
	}
	defer history.Close()
	for history.Next() {
		var e ReviewEntry
		if err := history.Scan(&e.Type, &e.Actor, &e.At, &e.OldState, &e.NewState, &e.OldAssignee, &e.NewAssignee, &e.Note, &e.Reason, &e.OperationID, &e.OperationStatus); err != nil {
			return d, err
		}
		d.History = append(d.History, e)
	}
	return d, history.Err()
}

// RecordResponse runs in the same admission transaction as the stop. The
// journal remains authoritative for the result, including ambiguous replies.
func RecordResponse(ctx context.Context, tx *sql.Tx, actor, id, workspace, operation string, now time.Time) error {
	var linked string
	err := tx.QueryRowContext(ctx, "SELECT finding_id FROM security_reviews WHERE operation_id=$1", operation).Scan(&linked)
	if err == nil {
		if linked != id {
			return ErrConflict
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	result, err := tx.ExecContext(ctx, "UPDATE security_findings SET review_revision=review_revision+1 WHERE id=$1 AND workspace_id=$2", id, workspace)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrInvalidReview
	}
	return appendReview(ctx, tx, actor, id, ReviewEntry{Type: "response", OperationID: operation}, now)
}
