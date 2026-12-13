package app

import (
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
)

// TestLocalActionProofBinding checks that only the same local administrator
// can authorize the exact reviewed operation, once, under the current policy.
func TestLocalActionProofBinding(t *testing.T) {
	now := time.Now().UTC()
	action := localAction{Operation: "link", Generation: 1, Revision: 2, PendingID: "pending", TargetID: "target", PendingVersion: 3, TargetVersion: 4}
	p := auth.Principal{InstallationState: "active", User: auth.User{ID: "actor", Role: "administrator", MembershipState: "active", CredentialMode: "local"}, Session: auth.Session{ID: "session", AuthMethod: "local", Mode: "normal", TokenDigest: "digest", ExpiresAt: now.Add(time.Hour)}}
	for _, tc := range []struct {
		name   string
		change func(*localMFAAttempt, *auth.Principal, *localAction)
	}{
		{"external sign-in", func(_ *localMFAAttempt, p *auth.Principal, _ *localAction) { p.Session.AuthMethod = "external" }},
		{"wrong actor", func(_ *localMFAAttempt, p *auth.Principal, _ *localAction) { p.User.ID = "other" }},
		{"another browser", func(_ *localMFAAttempt, p *auth.Principal, _ *localAction) { p.Session.ID = "another" }},
		{"wrong purpose", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.Operation = "disable" }},
		{"changed generation", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.Generation++ }},
		{"changed revision", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.Revision++ }},
		{"different request", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.PendingID = "other" }},
		{"different target", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.TargetID = "other" }},
		{"changed request", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.PendingVersion++ }},
		{"changed target", func(_ *localMFAAttempt, _ *auth.Principal, a *localAction) { a.TargetVersion++ }},
		{"changed MFA policy", func(a *localMFAAttempt, _ *auth.Principal, _ *localAction) { a.version-- }},
		{"missing TOTP", func(a *localMFAAttempt, _ *auth.Principal, _ *localAction) { a.required = false }},
		{"password change session", func(_ *localMFAAttempt, p *auth.Principal, _ *localAction) { p.Session.Mode = "password_change" }},
		{"expired", func(a *localMFAAttempt, _ *auth.Principal, _ *localAction) { a.expires = now }},
		{"cancelled verification", func(a *localMFAAttempt, _ *auth.Principal, _ *localAction) { a.verified = false }},
		{"success", func(*localMFAAttempt, *auth.Principal, *localAction) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newLocalMFA(nil, "installation", nil, func() time.Time { return now }, nil)
			a := localMFAAttempt{state: "proof", actor: p.User.ID, session: p.Session.ID, tokenDigest: p.Session.TokenDigest, started: now, expires: now.Add(time.Minute), required: true, version: 5, verified: true, action: action}
			actor, requested := p, action
			tc.change(&a, &actor, &requested)
			m.remember(a)
			want := tc.name == "success"
			if ok := m.consumeAction("proof", actor, requested, 5, true); ok != want {
				t.Errorf("consumeAction(%s) = %v, want %v", tc.name, ok, want)
			}
			if want && m.consumeAction("proof", actor, requested, 5, true) {
				t.Fatal("consumed proof permitted replay")
			}
		})
	}
}
