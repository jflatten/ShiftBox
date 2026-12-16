package auth_test

import (
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
)

// TestSecurityOwnerProjection keeps a workspace's private timeline separate
// from project launch grants, administrative investigations and IDE access.
func TestSecurityOwnerProjection(t *testing.T) {
	p := activePrincipal()
	now := p.Session.AuthenticatedAt.Add(time.Minute)
	const action = "workspace.security_owner"
	for _, tc := range []struct {
		role, kind, id, owner string
		want                  bool
	}{
		{"member", "workspace", "ws", "alice", true},
		{"administrator", "workspace", "ws", "alice", true},
		{"member", "workspace", "ws", "bob", false},
		{"administrator", "workspace", "ws", "bob", false},
		{"member", "template", "project", "alice", false},
		{"member", "workspace", "", "alice", false},
	} {
		p.User.Role = tc.role
		resource := auth.Resource{Type: tc.kind, ID: tc.id, OwnerID: tc.owner, LaunchGranted: true, Eligible: true}
		grants := []auth.ResourceGrant{{SubjectUserID: p.User.ID, ResourceType: "workspace", ResourceID: "ws", Action: "workspace.connect_admin"}}
		got := auth.Authorize(p, action, resource, grants, now)
		want := auth.Decision{}
		if tc.want {
			want = auth.Decision{Allowed: true, OwnerContext: tc.owner}
		}
		if got != want {
			t.Errorf("Authorize(%s, %s, %+v) = %+v, want %+v", tc.role, action, resource, got, want)
		}
	}
}

// TestSecurityAdministrativeAuthority checks current permissions again for a
// delayed action, even if the former administrator owns the affected workspace.
func TestSecurityAdministrativeAuthority(t *testing.T) {
	for _, action := range []string{"security.read", "security.review", "security.configure"} {
		p := activePrincipal()
		now := p.Session.AuthenticatedAt.Add(time.Minute)
		resource := auth.Resource{Type: "workspace", ID: "ws", OwnerID: p.User.ID, LaunchGranted: true}
		p.User.Role = "administrator"
		if !auth.Authorize(p, action, resource, nil, now).Allowed {
			t.Errorf("Authorize(administrator, %s) denied, want allow", action)
		}
		p.User.Role = "member"
		if auth.Authorize(p, action, resource, nil, now).Allowed {
			t.Errorf("Authorize(demoted owner, %s) allowed, want denial", action)
		}
	}
}

// TestSecurityRestrictedSession prevents a blocked installation or restricted
// login from retaining access to previously visible security data.
func TestSecurityRestrictedSession(t *testing.T) {
	for _, action := range []string{"workspace.security_owner", "security.read", "security.review", "security.configure"} {
		p := activePrincipal()
		p.User.Role = "administrator"
		now := p.Session.AuthenticatedAt.Add(time.Minute)
		resource := auth.Resource{Type: "workspace", ID: "ws", OwnerID: p.User.ID}
		p.InstallationState = "blocked"
		if auth.Authorize(p, action, resource, nil, now).Allowed {
			t.Errorf("Authorize(blocked, %s) allowed, want denial", action)
		}
		p.InstallationState = "active"
		p.Session.Mode = "password_change"
		if auth.Authorize(p, action, resource, nil, now).Allowed {
			t.Errorf("Authorize(password_change, %s) allowed, want denial", action)
		}
	}
}
