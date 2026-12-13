package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

const resetAuthenticatorAction = "user.reset_authenticator"

type authenticatorResetter interface {
	ResetLocalAuthenticator(context.Context, string) error
}

func resetAuthenticatorHandler(db *sql.DB, origin string, registry *proxy.Registry, dex authenticatorResetter, now func() time.Time, change *sync.Mutex) web.AuthorizedHandler {
	return web.AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: web.ManagementRoute{Method: http.MethodPost, Path: "/admin/users/{userId}/authenticator-reset", OperationID: "resetLocalAuthenticator", Action: resetAuthenticatorAction},
		Resolve: func(_ context.Context, _ *sql.Tx, r *http.Request, _ auth.Principal) (web.AuthorizationTarget, error) {
			id := r.PathValue("userId")
			if !web.ValidUUID(id) {
				return web.AuthorizationTarget{}, web.Problem{Status: 400, Code: "request.invalid_id", Title: "Invalid user identifier"}
			}
			return web.AuthorizationTarget{Action: resetAuthenticatorAction, Resource: auth.Resource{Type: "user", ID: id}}, nil
		},
		Apply: func(_ context.Context, _ *sql.Tx, r *http.Request, _ auth.Principal, target web.AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			version, err := web.RequireVersion(r)
			if err != nil {
				return nil, err
			}
			token, err := web.SessionToken(r)
			if err != nil {
				return nil, err
			}
			if dex == nil || registry == nil {
				return nil, authenticatorResetUnavailable()
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Serialize the entire cross-service reset, including an administrator's
				// retry after a partial Dex response, with other credential changes.
				change.Lock()
				defer change.Unlock()
				ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
				defer cancel()
				event, err := beginAuthenticatorReset(ctx, db, token, target.Resource.ID, version, now())
				if err == nil {
					err = registry.CloseMatching(func(scope proxy.Scope) bool { return scope.UserID == target.Resource.ID && scope.SessionID != "" })
					if err == nil {
						err = dex.ResetLocalAuthenticator(ctx, target.Resource.ID)
					}
					err = finishAuthenticatorReset(ctx, db, event, now(), err, "authenticator_cleared")
				}
				if err != nil {
					web.WriteProblem(w, web.RequestID(ctx), err)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}), nil
		},
	}
}

func beginAuthenticatorReset(ctx context.Context, db *sql.DB, token, id string, version int64, now time.Time) (audit.Event, error) {
	var event audit.Event
	store := auth.NewStore(db)
	err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE singleton=1"); err != nil {
			return err
		}
		actor, err := store.Principal(ctx, tx, token)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !auth.Authorize(actor, "session.view", auth.Resource{}, nil, now).Allowed) {
			return web.Problem{Status: 401, Code: "auth.required", Title: "Sign in to continue"}
		}
		if err != nil {
			return err
		}
		if !auth.Authorize(actor, resetAuthenticatorAction, auth.Resource{Type: "user", ID: id}, nil, now).Allowed {
			return web.Problem{Status: 403, Code: "auth.forbidden", Title: "This action is not permitted"}
		}
		user, err := store.User(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return web.Problem{Status: 404, Code: "user.not_found", Title: "User not found"}
		}
		if err != nil {
			return err
		}
		if user.Version != version {
			return web.Problem{Status: 412, Code: "request.version_mismatch", Title: "Refresh the membership before resetting the authenticator"}
		}
		if user.ID == actor.User.ID || user.CredentialMode != "local" || user.MembershipState != "active" {
			return web.Problem{Status: 409, Code: "user.reset_unavailable", Title: "Choose another active local account to reset its authenticator"}
		}
		if user.Role == "administrator" {
			other, err := auth.HasLocalAdministrator(ctx, tx, id)
			if err != nil {
				return err
			}
			if !other {
				return web.Problem{Status: 409, Code: "user.last_administrator", Title: "Keep an active local administrator with sign-in access"}
			}
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		result, err := tx.ExecContext(ctx, "UPDATE users SET mfa_reset_pending=1,updated_at=$1,version=version+1 WHERE id=$2 AND mfa_reset_pending=0", stamp, id)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		event = audit.Event{OccurredAt: now, ActorType: "user", ActorID: actor.User.ID, Action: resetAuthenticatorAction, ResourceType: "user", ResourceID: id, Outcome: "started", ReasonCode: "sessions_revoked"}
		// An earlier intent already revoked access. Keep admission blocked while retrying.
		if changed == 0 {
			return nil
		}
		if err := store.RevokeUserSessions(ctx, tx, id, now, "authenticator_reset"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE origin_grants SET revoked_at=$1 WHERE user_id=$2 AND revoked_at IS NULL", stamp, id); err != nil {
			return err
		}
		_, err = audit.Append(ctx, tx, event)
		return err
	})
	return event, err
}

// A completed reset invalidates any earlier OAuth attempt, including callbacks
// that arrive after the native factor was removed. Failures retain the marker.
func finishAuthenticatorReset(ctx context.Context, db *sql.DB, event audit.Event, now time.Time, resetErr error, successReason string) error {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := database.Transaction(finish, db, func(tx *sql.Tx) error {
		event.OccurredAt = now
		if resetErr != nil {
			event.Outcome, event.ReasonCode = "failed", "reset_retry_required"
		} else {
			stamp := now.UTC().Format(time.RFC3339Nano)
			if _, err := tx.ExecContext(finish, "UPDATE users SET mfa_reset_pending=0,mfa_reset_at=$1,updated_at=$1,version=version+1 WHERE id=$2 AND mfa_reset_pending=1", stamp, event.ResourceID); err != nil {
				return err
			}
			event.Outcome, event.ReasonCode = "allowed", successReason
		}
		_, err := audit.Append(finish, tx, event)
		return err
	})
	if err != nil {
		return err
	}
	if resetErr != nil {
		return authenticatorResetUnavailable()
	}
	return nil
}

func authenticatorResetUnavailable() web.Problem {
	return web.Problem{Status: 503, Code: "user.authenticator_reset_unavailable", Title: "Authenticator reset could not be completed", Detail: "Refresh the membership and retry the reset."}
}
