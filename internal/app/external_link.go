package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/web"
)

// The membership lock is held while checking both account versions, consuming
// the administrator's proof and moving the reviewed identity.
func (s *externalConfiguration) linkIdentity(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal) (http.Handler, error) {
	version, err := web.RequireVersion(r)
	if err != nil {
		return nil, err
	}
	var input struct {
		TargetID      string `json:"targetId"`
		TargetVersion int64  `json:"targetVersion"`
		ChangeID      string `json:"changeId"`
	}
	if err := web.DecodeJSON(nil, r, &input, 4096); err != nil {
		return nil, err
	}
	pending := r.PathValue("userId")
	if !web.ValidUUID(pending) || !web.ValidUUID(input.TargetID) || input.TargetVersion <= 0 {
		return nil, web.Problem{Status: 400, Code: "request.invalid_id", Title: "Choose an active account to link"}
	}
	link := auth.IdentityLink{Actor: p, PendingID: pending, TargetID: input.TargetID, PendingVersion: version, TargetVersion: input.TargetVersion}
	target, err := auth.NewStore(s.db).User(ctx, tx, input.TargetID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, web.Problem{Status: 409, Code: "user.link_unavailable", Title: "Choose an active account to link"}
	}
	if err != nil {
		return nil, err
	}
	if target.Version != input.TargetVersion {
		return nil, staleReview()
	}
	if target.Role == "administrator" {
		if p.Session.AuthMethod != "local" || p.User.CredentialMode != "local" {
			return nil, web.Problem{Status: 403, Code: "auth.local_required", Title: "Sign in locally to link an administrator"}
		}
		action := localAction{Operation: "link", PendingID: pending, TargetID: input.TargetID, PendingVersion: version, TargetVersion: input.TargetVersion}
		if err := s.login.localMFA.requireAction(ctx, tx, p, input.ChangeID, action); err != nil {
			return nil, err
		}
		link.LocalProof = true
	}
	err = auth.LinkPendingIdentity(ctx, tx, link, s.now())
	switch {
	case errors.Is(err, auth.ErrIdentityLinkStale):
		return nil, staleReview()
	case errors.Is(err, auth.ErrIdentityLinkConflict):
		return nil, web.Problem{Status: 409, Code: "user.link_unavailable", Title: "Refresh People and review the identity and active account again"}
	case errors.Is(err, auth.ErrIdentityLinkForbidden):
		return nil, web.Problem{Status: 403, Code: "user.link_forbidden", Title: "Administrator approval is required"}
	case err != nil:
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), nil
}

func staleReview() web.Problem {
	return web.Problem{Status: 412, Code: "request.version_mismatch", Title: "Refresh People and check both accounts before linking"}
}
