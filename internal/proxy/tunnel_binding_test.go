package proxy

import (
	"errors"
	"testing"
)

// Replacing a guest tunnel within a generation must not let the second half of
// a probe open on a different registration using the first half's authority.
func TestOpenRejectsReplacedTunnelBinding(t *testing.T) {
	tunnels := &Tunnels{active: map[string]*activeTunnel{"workspace": {
		id: 8, authority: TunnelAuthority{WorkspaceID: "workspace", Generation: 2},
	}}}
	if got := tunnels.Binding("workspace", 2); got != 8 {
		t.Fatalf("Binding(current) = %d, want 8", got)
	}
	if got := tunnels.Binding("workspace", 1); got != 0 {
		t.Fatalf("Binding(old generation) = %d, want 0", got)
	}
	ctx := WithTunnelBinding(t.Context(), 7)
	_, err := tunnels.Open(ctx, "workspace", 2, StreamHeader{ServiceKey: "ide", Protocol: "websocket", RequestID: "readiness"})
	if !errors.Is(err, ErrTunnelServiceUnavailable) {
		t.Fatalf("Open(replaced registration) = %v, want unavailable", err)
	}
}
