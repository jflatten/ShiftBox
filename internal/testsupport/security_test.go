package testsupport

import (
	"testing"
	"time"
)

// TestSecurityInputs prevents false authorization or replay successes through shared identities or state.
func TestSecurityInputs(t *testing.T) {
	a, b := NewSecurityInputs(t), NewSecurityInputs(t)
	seen := map[string]bool{}
	for _, id := range []string{a.Admin, a.Reviewer, a.Owner, a.OtherOwner, a.Project, a.OtherProject, a.Workspace, a.OtherWorkspace} {
		if id == "" || seen[id] {
			t.Fatal("missing or overlapping fixture identity")
		}
		seen[id] = true
	}
	if a.Generation < 2 || a.Generation != b.Generation || a.Owner != b.Owner || a.Now() != b.Now() || a.Now().Location() != time.UTC {
		t.Fatal("need repeatable identities, UTC time and a valid previous generation")
	}
	if a.SQLitePath == b.SQLitePath || a.PostgresSchema == b.PostgresSchema {
		t.Fatal("independent runners share database state")
	}
}
