package guest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/security"
)

// TestSecurityRetry keeps a lost acknowledgement from minting a new event
// or allowing a report past either transport bound.
func TestSecurityRetry(t *testing.T) {
	var first []byte
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || len(data) > 256<<10 || r.URL.Path != "/internal/v1/guest/security/events" || bytes.Contains(data, []byte("activity")) {
			t.Error("unexpected security report")
		}
		var report struct{ Events []security.Event }
		if json.Unmarshal(data, &report) != nil || len(report.Events) != 100 {
			t.Error("invalid event batch")
			return
		}
		calls++
		if calls == 1 {
			first = data
			w.WriteHeader(503)
			return
		}
		if !bytes.Equal(first, data) {
			t.Error("retry changed the report")
		}
		var ids []string
		for _, e := range report.Events {
			ids = append(ids, e.SourceEventID)
		}
		json.NewEncoder(w).Encode(map[string]any{"acknowledged": ids})
	}))
	defer server.Close()
	s := fixtureRuntimeSensor(security.Interactive)
	r := securityReporter{client: server.Client(), endpoint: server.URL + pollPath, protocol: "1", release: "current", generation: 2}
	var events []security.Event
	for range 101 {
		e, ok, err := s.observe(runtimeLine("credential_read", runtimeContainer, "git"))
		if err != nil || !ok {
			t.Fatal("invalid runtime event")
		}
		events = append(events, e)
	}
	if err := r.sendEvents(t.Context(), events); err == nil || calls != 0 {
		t.Fatal("oversized batch sent")
	}
	if err := r.sendEvents(t.Context(), events[:100]); err != nil || calls != 2 {
		t.Fatalf("retry calls=%d, error=%v", calls, err)
	}
	r.release = strings.Repeat("x", 256<<10)
	if err := r.sendEvents(t.Context(), events[:1]); err == nil || calls != 2 {
		t.Fatal("oversized bytes sent")
	}
}
