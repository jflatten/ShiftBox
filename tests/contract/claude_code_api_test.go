package contract_test

import (
	"os"
	"strings"
	"testing"
)

// TestClaudeDesktopAPIContract keeps a native helper launch under helper credentials
// while changing the organization setting requires the administrator's web session.
func TestClaudeDesktopAPIContract(t *testing.T) {
	data, err := os.ReadFile("../../specs/001-shiftbox-mvp/contracts/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path     string
		required []string
	}{
		{"/admin/settings/claude-code", []string{"getClaudeCodeSettings", "updateClaudeCodeSettings", "#/components/parameters/CSRFToken", "#/components/parameters/IfMatch", "enabled"}},
		{"/ssh/workspaces/{workspaceId}/claude-launch", []string{"prepareClaudeLaunch", "workspaceHelper: []", "projectFolder"}},
	} {
		_, body, found := strings.Cut(string(data), "\n  "+tc.path+":\n")
		if !found {
			t.Errorf("OpenAPI missing %s", tc.path)
			continue
		}
		body, _, _ = strings.Cut(body, "\n  /")
		for _, field := range tc.required {
			if !strings.Contains(body, field) {
				t.Errorf("OpenAPI %s missing %s", tc.path, field)
			}
		}
	}
	_, inventory, _ := strings.Cut(string(data), "\n    Workspace:\n")
	inventory, _, _ = strings.Cut(inventory, "\n    WorkspaceLifecycle:")
	if !strings.Contains(inventory, "enum: [code-server, ssh, claude-code]") {
		t.Error("Workspace inventory is missing the workspace service actions")
	}
}
