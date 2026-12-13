package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/oauth2"
)

type localMFAPolicy struct {
	Mode      string `json:"mode"`
	Version   int64  `json:"version"`
	CanChange bool   `json:"canChange"`
	Reason    string `json:"reason,omitempty"`
}

// RegisterLocalMFA shares the browser's in-flight OIDC attempts with the
// management endpoints that begin and confirm policy changes.
func (s ManagementServices) RegisterLocalMFA(ctx context.Context, login *SetupLogin, registry *proxy.Registry) {
	origin := strings.TrimSuffix(login.Config.RedirectURL, "/auth/callback")
	for op, h := range login.localMFA.handlers(ctx, origin, registry) {
		s.Handlers[op] = h
	}
}

func (m *localMFA) handlers(lifetime context.Context, origin string, registry *proxy.Registry) map[string]web.AuthorizedHandler {
	handlers := map[string]web.AuthorizedHandler{}
	for _, route := range web.ManagementRoutes() {
		if !strings.HasPrefix(route.Path, "/admin/settings/local-mfa") {
			continue
		}
		h := web.AuthorizedHandler{DB: m.db, Now: m.now, Origin: origin, Route: route,
			Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (web.AuthorizationTarget, error) {
				return web.AuthorizationTarget{Action: route.Action, Resource: auth.Resource{Type: "installation", ID: m.installation}}, nil
			},
			Apply: func(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, _ web.AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
				var policy localMFAPolicy
				if err := tx.QueryRowContext(ctx, "SELECT local_mfa_mode,local_mfa_version FROM installations WHERE id=$1", m.installation).Scan(&policy.Mode, &policy.Version); err != nil {
					return nil, err
				}
				policy.CanChange = p.InstallationState == "active" && p.Session.AuthMethod == "local" && p.User.CredentialMode == "local" && p.Session.Mode == "normal" && p.InstallationID == m.installation
				if !policy.CanChange {
					policy.Reason = "Sign in with an active local administrator account to change this policy."
				}
				if route.OperationID == "getLocalMFAPolicy" {
					return localMFAResponse(policy), nil
				}
				if !policy.CanChange {
					return nil, web.Problem{Status: 403, Code: "auth.forbidden", Title: policy.Reason}
				}
				expected, err := web.RequireVersion(r)
				if err != nil {
					return nil, err
				}
				if policy.Version != expected {
					return nil, web.Problem{Status: 412, Code: "request.version_mismatch", Title: "The sign-in policy changed. Refresh the setting."}
				}
				if route.OperationID == "beginLocalMFAChange" {
					return m.beginChange(r, p, policy)
				}
				return m.confirmChange(lifetime, ctx, tx, r, p, policy, registry)
			},
		}
		if route.Method == http.MethodPost {
			h.Lookup = web.SerializedMembershipPrincipal(m.db)
		}
		if route.OperationID == "confirmLocalMFAChange" {
			h.Lock = m.login.LockLocalCredentials
		}
		handlers[route.OperationID] = h
	}
	return handlers
}

func localMFAResponse(value any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	})
}

func (m *localMFA) beginChange(r *http.Request, p auth.Principal, policy localMFAPolicy) (http.Handler, error) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := web.DecodeJSON(nil, r, &in, 4096); err != nil {
		return nil, err
	}
	if in.Mode != "off" && in.Mode != "required" {
		return nil, web.Problem{Status: 400, Code: "request.invalid_mode", Title: "Choose Off or Required"}
	}
	if in.Mode == policy.Mode {
		return nil, web.Problem{Status: 409, Code: "local_mfa.already_saved", Title: "This sign-in policy is already saved"}
	}
	if m.login.TOTP == nil {
		return nil, web.Problem{Status: 503, Code: "local_mfa.unavailable", Title: "Authenticator verification is unavailable"}
	}
	now := m.now()
	a := localMFAAttempt{state: policyStatePrefix + m.newID(), actor: p.User.ID, session: p.Session.ID, tokenDigest: p.Session.TokenDigest, email: p.User.PrimaryEmail, target: in.Mode, version: policy.Version, started: now, expires: now.Add(5 * time.Minute), required: true, verifier: oauth2.GenerateVerifier()}
	if p.Session.ExpiresAt.Before(a.expires) {
		a.expires = p.Session.ExpiresAt
	}
	url := m.login.TOTP.Config.AuthCodeURL(a.state, oauth2.S256ChallengeOption(a.verifier), oauth2.SetAuthURLParam("nonce", loginBinding("nonce", a.verifier)), oauth2.SetAuthURLParam("connector_id", "local"), oauth2.SetAuthURLParam("prompt", "login"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.remember(a) {
			web.WriteProblem(w, web.RequestID(r.Context()), web.Problem{Status: 503, Code: "local_mfa.unavailable", Title: "Try verification again shortly"})
			return
		}
		localMFAResponse(map[string]string{"changeId": a.state, "authorizationUrl": url}).ServeHTTP(w, r)
	}), nil
}

func (m *localMFA) confirmChange(lifetime, ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, policy localMFAPolicy, registry *proxy.Registry) (http.Handler, error) {
	var in struct {
		ChangeID string `json:"changeId"`
	}
	if err := web.DecodeJSON(nil, r, &in, 4096); err != nil {
		return nil, err
	}
	a, ok := m.attempt(in.ChangeID)
	if !ok || a.action.Operation != "" || !a.verified || !a.matchesPrincipal(p) || a.version != policy.Version || a.target == policy.Mode {
		return nil, web.Problem{Status: 409, Code: "local_mfa.verification_required", Title: "Start verification again for this sign-in policy"}
	}
	now := m.now()
	if _, err := tx.ExecContext(ctx, "UPDATE installations SET local_mfa_mode=$1,local_mfa_version=local_mfa_version+1 WHERE id=$2", a.target, m.installation); err != nil {
		return nil, err
	}
	var revoked []string
	if a.target == "required" {
		var err error
		revoked, err = revokePasswordOnlyLocalSessions(ctx, tx, now)
		if err != nil {
			return nil, err
		}
	}
	_, err := audit.Append(ctx, tx, audit.Event{ActorType: "user", ActorID: p.User.ID, Action: "settings.local_mfa.update", ResourceType: "installation", ResourceID: m.installation, OccurredAt: now, Outcome: "allowed", ReasonCode: "local_mfa_" + a.target})
	if err != nil {
		return nil, err
	}
	signIn := slices.Contains(revoked, p.Session.ID)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.forgetLocked(a)
		m.mu.Unlock()
		if signIn {
			web.ClearSessionCookie(w)
		}
		// Closing a connection may need a retry after the durable change has committed.
		// The registry worker retains those connections until closure or controller exit.
		if err := closeRevokedLocalSessions(lifetime, registry, revoked); err != nil {
			web.WriteProblem(w, web.RequestID(r.Context()), web.Problem{Status: 503, Code: "local_mfa.connections_closing", Title: "The policy is saved. Workspace connections are still closing.", Detail: "Refresh the setting after signing in."})
			return
		}
		localMFAResponse(map[string]any{"mode": a.target, "version": policy.Version + 1, "signInRequired": signIn}).ServeHTTP(w, r)
	}), nil
}
