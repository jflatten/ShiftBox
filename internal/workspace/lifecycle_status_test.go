package workspace

import (
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/operation"
)

// Each displayed lifecycle transition uses three times its original budget,
// including shutdown variants that may wait behind storage or provider work.
func TestLifecycleTransitionBudgets(t *testing.T) {
	id := "workspace"
	cases := []struct {
		key, kind, action string
		want              time.Duration
	}{
		{key: "provision", want: 33_444 * time.Millisecond},
		{key: "enroll", want: 118_080 * time.Millisecond},
		{key: "start", want: 55_176 * time.Millisecond},
		{key: "configure", want: 594_126 * time.Millisecond},
		{key: "verify_ide", want: 4_812 * time.Millisecond},
		{key: "repair_enter", want: 286_158 * time.Millisecond},
		{key: "verify_repair", want: 286_158 * time.Millisecond},
		{key: "shutdown", kind: "stop", want: 418_860 * time.Millisecond},
		{key: "shutdown", kind: "delete", want: 442_734 * time.Millisecond},
		{key: "shutdown", kind: "delete", action: retentionDeleteAction, want: 9 * time.Minute},
		{key: "stop", want: 138_126 * time.Millisecond},
		{key: "delete", want: 56_808 * time.Millisecond},
		{key: "maintenance_boot", want: 9 * time.Minute},
		{key: "maintenance_stage", want: 15 * time.Minute},
		{key: "maintenance_activate", want: 15 * time.Minute},
		{key: "maintenance_verify", want: 15 * time.Minute},
		{key: "maintenance_restore", want: 6 * time.Minute},
	}
	for _, tc := range cases {
		op := operation.Operation{WorkspaceID: &id, Type: tc.kind, OriginatingAction: tc.action,
			Steps: []operation.Step{{Key: tc.key}}}
		if got := lifecycleTransitionLimit(op, 0).Duration; got != tc.want {
			t.Errorf("%s (%s, %s) limit = %s, want %s", tc.key, tc.kind, tc.action, got, tc.want)
		}
	}
}
