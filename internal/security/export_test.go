package security

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

// TestExportAuthority rejects ambiguous authorities before opening a connection.
func TestExportAuthority(t *testing.T) {
	e := NewExporter(nil, nil, "", "https://management.test", nil)
	e.DialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Error("unexpected dial for invalid collector")
		return nil, ErrExport
	}
	for _, endpoint := range []string{"https://[example.com]/logs", "https://management.test../logs", "https://collector..example/logs", "https://example.com:0/logs", "https://[fd00:ec2::254]/logs"} {
		if got := e.send(t.Context(), ExportConfig{Endpoint: endpoint, AuthKind: "none"}, exportRecord{}); got.code != "configuration" {
			t.Errorf("accepted %q with result %s", endpoint, got.code)
		}
	}
}

// TestExportPinnedCollector checks that an escaped OTLP path and a redirect
// cannot change the dial target, HTTP authority or verified TLS identity.
func TestExportPinnedCollector(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com:4318" || r.TLS.ServerName != "example.com" || r.RequestURI != "/team%2Fa/v1/logs" {
			t.Errorf("unexpected host %q SNI %q path %q", r.Host, r.TLS.ServerName, r.RequestURI)
		}
		w.Header().Set("Location", "https://other.example/logs")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	e := NewExporter(nil, nil, "", "https://management.test", nil)
	e.Roots = x509.NewCertPool()
	e.Roots.AddCert(server.Certificate())
	e.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "example.com:4318" {
			t.Errorf("unexpected target %s", address)
			return nil, ErrExport
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	got := e.send(t.Context(), ExportConfig{Endpoint: "https://example.com:4318/team%2Fa/v1/logs", AuthKind: "none"}, exportRecord{})
	if !got.rejected {
		t.Errorf("expected rejected redirect, got %+v", got)
	}
}
