package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

var errMembershipPending = errors.New("membership approval is pending")

// issueExternalSession uses only the verified stable binding to resolve a user.
// First sign-in records a pending membership without issuing an access cookie.
func issueExternalSession(
	ctx context.Context,
	db *sql.DB,
	installation string,
	verified identity.VerifiedIdentity,
	now time.Time,
	newID func() string,
) (auth.Session, string, error) {
	if verified.ConnectorID == "local" || verified.AuthorizedAt.IsZero() || verified.AuthorizedAt.After(now) {
		return auth.Session{}, "", identity.ErrInvalidIdentity
	}
	store := auth.NewStore(db)
	var session auth.Session
	var token string
	var pending bool
	err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		// Serialize first login with approval and concurrent requests for the
		// same issuer, subject and connector.
		if err := lockExternalSessionWrite(ctx, tx); err != nil {
			return err
		}
		if err := checkVerifiedConnector(ctx, tx, verified); err != nil {
			return err
		}
		// The broker proof must belong to this short-lived login attempt.
		// Subsequent access is governed by the issued session expiry.
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT state='active' FROM installations WHERE id=$1", installation).Scan(&active); err != nil {
			return err
		}
		if !active || !now.Before(verified.AuthorizedAt.Add(externalAttemptMaxAge)) {
			return identity.ErrInvalidIdentity
		}
		user, bindingID, err := store.BoundIdentity(ctx, tx, verified.Issuer, verified.Subject, verified.ConnectorID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			pending = true
			return requestExternalMembership(ctx, tx, store, verified, now, newID)
		case err != nil:
			return err
		case user.MembershipState == "pending":
			pending = true
			return nil
		case user.MembershipState != "active":
			return identity.ErrInvalidIdentity
		}

		session, token, err = saveExternalSession(ctx, tx, store, installation, user.ID, bindingID, newID(), verified.AuthorizedAt, now)
		return err
	})
	if err != nil {
		return auth.Session{}, "", err
	}
	if pending {
		return auth.Session{}, "", errMembershipPending
	}
	return session, token, nil
}

func reauthorizeExternalSession(
	ctx context.Context,
	db *sql.DB,
	registry *proxy.Registry,
	sessionID string,
	verified identity.VerifiedIdentity,
	now time.Time,
	newID func() string,
) (auth.Session, string, error) {
	store := auth.NewStore(db)
	var session auth.Session
	var token string
	err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := lockExternalSessionWrite(ctx, tx); err != nil {
			return err
		}
		if err := checkVerifiedConnector(ctx, tx, verified); err != nil {
			return err
		}
		principal, err := store.PrincipalForSession(ctx, tx, sessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return identity.ErrInvalidIdentity
		}
		if err != nil {
			return err
		}
		// Expiry ends the old session. Never grant access from that session:
		// require fresh upstream proof and recheck membership, revocation and binding.
		if !canResumeSSO(principal, now) ||
			verified.AuthorizedAt.IsZero() || verified.AuthorizedAt.After(now) ||
			!now.Before(verified.AuthorizedAt.Add(externalAttemptMaxAge)) ||
			(principal.Session.ExternalAuthorizedAt != nil && !verified.AuthorizedAt.After(*principal.Session.ExternalAuthorizedAt)) {
			return identity.ErrInvalidIdentity
		}
		user, bindingID, err := store.BoundIdentity(ctx, tx, verified.Issuer, verified.Subject, verified.ConnectorID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (user.ID != principal.User.ID || bindingID != principal.Session.BindingID)) {
			return identity.ErrInvalidIdentity
		}
		if err != nil {
			return err
		}
		if err := store.RevokeSession(ctx, tx, sessionID, now, "external_reauthorization"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE origin_grants SET revoked_at=$1 WHERE session_id=$2 AND revoked_at IS NULL",
			now.UTC().Format(time.RFC3339Nano), sessionID); err != nil {
			return err
		}
		session, token, err = saveExternalSession(ctx, tx, store, principal.InstallationID, user.ID, bindingID, newID(), verified.AuthorizedAt, now)
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: user.ID,
			Action: "session.external_reauthorize", ResourceType: "user", ResourceID: user.ID, Outcome: "allowed", ReasonCode: "upstream_authorized"})
		return err
	})
	if err != nil {
		return auth.Session{}, "", err
	}
	if err := registry.CloseMatching(func(scope proxy.Scope) bool { return scope.SessionID == sessionID }); err != nil {
		return auth.Session{}, "", err
	}
	return session, token, nil
}

func lockExternalSessionWrite(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE singleton=1")
	return err
}

// checkVerifiedConnector fences a callback that crossed a connector change.
func checkVerifiedConnector(ctx context.Context, tx *sql.Tx, verified identity.VerifiedIdentity) error {
	kind := verified.Kind
	if kind == "" {
		kind = "oidc"
	}
	if verified.Subject == "" || verified.DexConnectorID == "" ||
		(kind != "microsoft" && (!verified.EmailVerified || strings.TrimSpace(verified.Email) == "")) {
		return identity.ErrInvalidIdentity
	}
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM external_connector c
		JOIN installations i ON c.installation_id=i.id WHERE i.singleton=1
		AND c.issuer=$1 AND c.connector_id=$2 AND c.dex_id=$3 AND c.kind=$4)`,
		verified.Issuer, verified.ConnectorID, verified.DexConnectorID, kind).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return identity.ErrInvalidIdentity
	}
	return nil
}

func saveExternalSession(ctx context.Context, tx *sql.Tx, store *auth.Store, installation, userID, bindingID, sessionID string, authorizedAt, now time.Time) (auth.Session, string, error) {
	lifetime, err := managementSessionLifetime(ctx, tx, installation)
	if err != nil {
		return auth.Session{}, "", err
	}
	session, token, err := auth.NewSession(sessionID, userID, "normal", now, lifetime)
	if err != nil {
		return auth.Session{}, "", err
	}
	session.AuthMethod = "external"
	session.BindingID = bindingID
	session.ExternalAuthorizedAt = &authorizedAt
	if err := store.SaveSession(ctx, tx, session); err != nil {
		return auth.Session{}, "", err
	}
	// A successful upstream login resumes devices approved through that exact identity.
	// Other browser sessions retain their own independent authorization deadlines.
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET external_authorized_at=$1
		WHERE user_id=$2 AND binding_id=$3 AND auth_method='external' AND revoked_at IS NULL
		AND id IN (SELECT session_id FROM helper_devices)
		AND (external_authorized_at IS NULL OR external_authorized_at<$1)`,
		authorizedAt.UTC().Format("2006-01-02T15:04:05.000000000Z"), userID, bindingID)
	return session, token, err
}

func requestExternalMembership(
	ctx context.Context,
	tx *sql.Tx,
	store *auth.Store,
	verified identity.VerifiedIdentity,
	now time.Time,
	newID func() string,
) error {
	if verified.Kind != "microsoft" && !verified.EmailVerified {
		return identity.ErrInvalidIdentity
	}
	id := newID()
	user := auth.User{ID: id, IdentityProvider: verified.Kind, PrimaryEmail: verified.Email, Role: "member", MembershipState: "pending", CredentialMode: "external"}
	if verified.Name != "" {
		user.DisplayName = &verified.Name
	}
	user, err := store.CreateUser(ctx, tx, user, id, now)
	if err != nil {
		return err
	}
	if err := store.BindIdentity(ctx, tx, auth.IdentityBinding{ID: newID(), UserID: id, Issuer: verified.Issuer,
		Subject: verified.Subject, ConnectorID: verified.ConnectorID, EmailAtLink: user.PrimaryEmail, LinkedBy: id, LinkedAt: now}); err != nil {
		return err
	}
	_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: id,
		Action: "user.request_membership", ResourceType: "user", ResourceID: id, Outcome: "pending", ReasonCode: "verified_external_identity"})
	return err
}

// An expired session identifies the expected account only. It cannot authorize a request.
func canResumeSSO(p auth.Principal, now time.Time) bool {
	s := p.Session
	return s.AuthMethod == "external" && s.Mode == "normal" && s.BindingID != "" && s.RevokedAt == nil &&
		!s.AuthenticatedAt.After(now) && s.ExternalAuthorizedAt != nil && s.UserID == p.User.ID &&
		p.User.MembershipState == "active" && !p.User.MustChangePassword &&
		(p.User.Role == "administrator" || p.User.Role == "member") && p.InstallationState == "active"
}
