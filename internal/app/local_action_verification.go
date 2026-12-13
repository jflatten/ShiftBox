package app

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/oauth2"
)

// localAction identifies the exact operation the administrator will confirm
// after returning from the managed Dex password or TOTP flow.
type localAction struct {
	Operation      string `json:"operation"`
	Generation     int64  `json:"generation"`
	Revision       int64  `json:"revision"`
	PendingID      string `json:"pendingId"`
	TargetID       string `json:"targetId"`
	PendingVersion int64  `json:"pendingVersion"`
	TargetVersion  int64  `json:"targetVersion"`
}

func (m *localMFA) actionPolicy(ctx context.Context, tx *sql.Tx) (int64, bool, error) {
	var mode string
	var version int64
	err := tx.QueryRowContext(ctx, "SELECT local_mfa_version,local_mfa_mode FROM installations WHERE id=$1", m.installation).Scan(&version, &mode)
	return version, mode == "required", err
}

func (m *localMFA) beginAction(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal) (http.Handler, error) {
	var in localAction
	if err := web.DecodeJSON(nil, r, &in, 4096); err != nil {
		return nil, err
	}
	switch in.Operation {
	case "activate", "disable":
		if in.Generation <= 0 {
			return nil, staleExternalConfig()
		}
	case "link":
		if !web.ValidUUID(in.PendingID) || !web.ValidUUID(in.TargetID) || in.PendingVersion <= 0 || in.TargetVersion <= 0 {
			return nil, staleExternalConfig()
		}
	default:
		return nil, invalidExternalConfig()
	}
	version, required, err := m.actionPolicy(ctx, tx)
	if err != nil {
		return nil, err
	}
	client := m.login
	if required {
		client = m.login.TOTP
	}
	if client == nil {
		return nil, externalConfigUnavailable()
	}
	now := m.now()
	a := localMFAAttempt{state: policyStatePrefix + m.newID(), actor: p.User.ID, session: p.Session.ID, tokenDigest: p.Session.TokenDigest,
		email: p.User.PrimaryEmail, target: "external-action", version: version, started: now, expires: now.Add(5 * time.Minute),
		required: required, verifier: oauth2.GenerateVerifier(), action: in}
	if !a.matchesPrincipal(p) {
		return nil, web.Problem{Status: 403, Code: "auth.local_required", Title: "Sign in as a local administrator to verify this action"}
	}
	if p.Session.ExpiresAt.Before(a.expires) {
		a.expires = p.Session.ExpiresAt
	}
	location := client.Config.AuthCodeURL(a.state, oauth2.S256ChallengeOption(a.verifier), oauth2.SetAuthURLParam("nonce", loginBinding("nonce", a.verifier)), oauth2.SetAuthURLParam("connector_id", "local"), oauth2.SetAuthURLParam("prompt", "login"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.remember(a) {
			web.WriteProblem(w, web.RequestID(r.Context()), externalConfigUnavailable())
			return
		}
		localMFAResponse(map[string]string{"authorizationUrl": location, "changeId": a.state}).ServeHTTP(w, r)
	}), nil
}

func (m *localMFA) consumeAction(id string, p auth.Principal, action localAction, version int64, required bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[id]
	if !ok || !a.verified || a.action != action || action.Operation == "" || a.version != version || a.required != required || !m.now().Before(a.expires) || a.tokenDigest != p.Session.TokenDigest || !a.matchesPrincipal(p) {
		return false
	}
	m.forgetLocked(a)
	return true
}

func (m *localMFA) requireAction(ctx context.Context, tx *sql.Tx, p auth.Principal, id string, action localAction) error {
	version, required, err := m.actionPolicy(ctx, tx)
	if err != nil {
		return err
	}
	if !m.consumeAction(id, p, action, version, required) {
		return web.Problem{Status: 409, Code: "auth.verification_required", Title: "Verify this action again with your local administrator account"}
	}
	return nil
}
