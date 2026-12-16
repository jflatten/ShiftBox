package security

import "testing"

// TestExportDestination rejects local services and configuration that could leak credentials.
func TestExportDestination(t *testing.T) {
	e := NewExporter(nil, nil, "", "https://management.test", nil)
	for _, url := range []string{"http://example.com", "https://user@example.com", "https://example.com?token=value", "https://example.com#fragment", "https://management.test:8080", "https://localhost.", "https://[::1]", "https://169.254.169.254", "https://[::ffff:127.0.0.1]"} {
		if e.validEndpoint(url) {
			t.Errorf("accepted %s", url)
		}
	}
	if !e.validEndpoint("https://10.20.30.40:4318/v1/logs") {
		t.Error("private collector refused")
	}
}

// TestExportFilter exercises the conjunction across all categories.
func TestExportFilter(t *testing.T) {
	c := ExportConfig{MinimumSeverity: "high", Sources: []string{"falco", "prempti"}, Projects: []string{"a", "b"}, Decisions: []string{"deny", "ask"}}
	if !c.matches("critical", "prempti", "b", "ask") || c.matches("medium", "prempti", "b", "ask") || c.matches("high", "prempti", "b", "defer") || c.matches("high", "prempti", "c", "deny") {
		t.Fatal("incorrect filter")
	}
}
