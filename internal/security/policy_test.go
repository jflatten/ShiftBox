package security

import (
	"testing"
)

// TestSecurityPolicyResolution ensures an explicit Off or project pin survives
// an unrelated global edit. Clearing one field inherits only that setting.
func TestSecurityPolicyResolution(t *testing.T) {
	global := Settings{DefaultMode: Enforce, SelectedRuleset: "v3"}
	monitor, off, pin := Monitor, Off, "v2"
	for _, tc := range []struct {
		name                                 string
		edit                                 PolicyEdit
		mode                                 Mode
		snapshot, modeSource, snapshotSource string
	}{
		{"inherit both", PolicyEdit{}, Enforce, "v3", "global", "global"},
		{"mode only", PolicyEdit{Mode: &monitor}, Monitor, "v3", "project", "global"},
		{"pin only", PolicyEdit{SnapshotID: &pin}, Enforce, "v2", "global", "project"},
		{"off still inherits pin", PolicyEdit{Mode: &off}, Off, "v3", "project", "global"},
		{"off retains explicit pin", PolicyEdit{Mode: &off, SnapshotID: &pin}, Off, "v2", "project", "project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolvePolicy(global, tc.edit)
			if got.EffectiveMode != tc.mode || got.EffectiveSnapshotID != tc.snapshot || got.ModeSource != tc.modeSource || got.SnapshotSource != tc.snapshotSource {
				t.Errorf("resolvePolicy(%s) = %q, %q, %q, %q, want %q, %q, %q, %q", tc.name, got.EffectiveMode, got.EffectiveSnapshotID, got.ModeSource, got.SnapshotSource, tc.mode, tc.snapshot, tc.modeSource, tc.snapshotSource)
			}
		})
	}
}
