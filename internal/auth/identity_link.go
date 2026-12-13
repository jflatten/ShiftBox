package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
)

var (
	ErrIdentityLinkConflict  = errors.New("identity or target is unavailable for linking")
	ErrIdentityLinkStale     = errors.New("the reviewed account changed")
	ErrIdentityLinkForbidden = errors.New("identity review is not authorized")
)

// IdentityLink records the specific accounts and versions reviewed in People.
// LocalProof comes from consumption of the actor's action-specific local verification.
type IdentityLink struct {
	Actor                         Principal
	PendingID, TargetID           string
	PendingVersion, TargetVersion int64
	LocalProof                    bool
}

// LinkPendingIdentity moves a reviewed binding in the transaction that checked
// the browser's action proof. Errors must roll back the caller's transaction.
func LinkPendingIdentity(ctx context.Context, tx *sql.Tx, in IdentityLink, now time.Time) error {
	if _, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE singleton=1"); err != nil {
		return err
	}
	store := NewStore(nil)
	reviewer, err := store.PrincipalForSession(ctx, tx, in.Actor.Session.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrIdentityLinkForbidden
	}
	if err != nil {
		return err
	}
	if reviewer.User.ID != in.Actor.User.ID || !Authorize(reviewer, "user.approve", Resource{}, nil, now).Allowed {
		return ErrIdentityLinkForbidden
	}
	if in.PendingID == in.TargetID {
		return ErrIdentityLinkConflict
	}
	pending, err := store.User(ctx, tx, in.PendingID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrIdentityLinkConflict
	}
	if err != nil {
		return err
	}
	target, err := store.User(ctx, tx, in.TargetID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrIdentityLinkConflict
	}
	if err != nil {
		return err
	}
	if pending.Version != in.PendingVersion || target.Version != in.TargetVersion {
		return ErrIdentityLinkStale
	}
	if pending.MembershipState != "pending" || pending.CredentialMode != "external" || target.MembershipState != "active" {
		return ErrIdentityLinkConflict
	}
	if target.Role == "administrator" && (!in.LocalProof || reviewer.Session.AuthMethod != "local") {
		return ErrIdentityLinkForbidden
	}

	stamp := authTime(now)
	// Old-provider bindings stay on their owners. Only the one pending identity
	// on the current authority can move, and the target may have at most one there.
	result, err := tx.ExecContext(ctx, `UPDATE identity_bindings SET user_id=$1,linked_by=$2,linked_at=$3
		WHERE user_id=$4 AND (SELECT count(*) FROM identity_bindings WHERE user_id=$4)=1
		AND EXISTS (SELECT 1 FROM external_connector c
			WHERE c.installation_id=$5 AND c.issuer=identity_bindings.issuer AND c.connector_id=identity_bindings.connector_id)
		AND NOT EXISTS (SELECT 1 FROM identity_bindings b
			WHERE b.user_id=$1 AND b.issuer=identity_bindings.issuer AND b.connector_id=identity_bindings.connector_id)`,
		target.ID, reviewer.User.ID, stamp, pending.ID, reviewer.InstallationID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrIdentityLinkConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET membership_state='disabled',updated_at=$1,version=version+1 WHERE id=$2`, stamp, pending.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET updated_at=$1,version=version+1 WHERE id=$2`, stamp, target.ID); err != nil {
		return err
	}
	_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: reviewer.User.ID, Action: "user.link_identity", ResourceType: "user", ResourceID: target.ID, Outcome: "allowed", ReasonCode: "pending_identity_linked"})
	return err
}
