package workspacessh

import (
	"bytes"
	"strings"
	"testing"
)

// TestClaudeTargetRoundTrip preserves the exact path chosen by the devcontainer
// even when its characters need special handling in Desktop's launch link.
func TestClaudeTargetRoundTrip(t *testing.T) {
	folder := "/work trees/Frühling & #2"
	var output bytes.Buffer
	if err := WriteClaudeTarget(&output, folder); err != nil {
		t.Fatal(err)
	}
	got, err := ReadClaudeTarget(&output)
	if err != nil || got.ProjectFolder != folder {
		t.Fatalf("ReadClaudeTarget = %+v, %v; want %q", got, err, folder)
	}
}

// TestClaudeTargetRejectsInvalidOutput prevents a failed guest subsystem from
// supplying truncated, ambiguous or unrelated data to the local application.
func TestClaudeTargetRejectsInvalidOutput(t *testing.T) {
	for _, raw := range []string{
		"{}", `{"projectFolder":"relative"}`, `{"projectFolder":"/a\n"}`,
		`{"projectFolder":"/a","projectFolder":"/b"}`, `{"ProjectFolder":"/a"}`,
		`{"projectFolder":"/a","unexpected":true}`, `{"projectFolder":"/a"}{}`,
		"{\"projectFolder\":\"/\xff\"}", `{"projectFolder":"/` + strings.Repeat("a", 8192) + `"}`,
	} {
		if _, err := ReadClaudeTarget(strings.NewReader(raw)); err == nil {
			t.Errorf("ReadClaudeTarget accepted invalid response (%d bytes)", len(raw))
		}
	}
}
