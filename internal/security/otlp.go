package security

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	"golang.org/x/net/http/httpguts"
	"google.golang.org/protobuf/proto"
)

func allowedIP(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.Equal(net.ParseIP("100.100.100.200")) && !ip.Equal(net.ParseIP("fd00:ec2::254"))
}
func (e *Exporter) validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(raw, "https://") || u.User != nil || strings.ContainsAny(raw, "?#") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.Contains(host, "%") {
		return false
	}
	if origin, _ := url.Parse(e.origin); origin != nil && strings.EqualFold(host, strings.TrimSuffix(origin.Hostname(), ".")) {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		return allowedIP(ip)
	}
	return httpguts.ValidHostHeader(host) && !strings.Contains(host, ":")
}

// Resolve once per request and connect to the exact checked address, retaining TLS hostname verification.
func (e *Exporter) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	local, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !allowedIP(ip) {
			return nil, ErrExport
		}
		for _, a := range local {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return nil, ErrExport
			}
		}
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, ErrExport
}

func (e *Exporter) transport(c ExportConfig) (*tls.Config, http.Header, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: e.Roots}
	if c.CA != "" {
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM([]byte(c.CA)) {
			return nil, nil, ErrExport
		}
	}
	h := http.Header{"Content-Type": {"application/x-protobuf"}}
	if c.Bearer != "" && c.AuthKind != "bearer" || len(c.Headers) > 0 && c.AuthKind != "headers" || (c.Certificate != "" || c.PrivateKey != "") && c.AuthKind != "mtls" {
		return nil, nil, ErrExport
	}
	switch c.AuthKind {
	case "none":
	case "bearer":
		if strings.TrimSpace(c.Bearer) == "" || !httpguts.ValidHeaderFieldValue(c.Bearer) {
			return nil, nil, ErrExport
		}
		h.Set("Authorization", "Bearer "+c.Bearer)
	case "headers":
		if len(c.Headers) == 0 {
			return nil, nil, ErrExport
		}
		for k, v := range c.Headers {
			name := strings.ToLower(k)
			if !httpguts.ValidHeaderFieldName(k) || !httpguts.ValidHeaderFieldValue(v) || strings.TrimSpace(v) == "" || h.Get(k) != "" || strings.HasPrefix(name, "proxy-") || strings.HasPrefix(name, "content-") || strings.HasPrefix(name, "x-forwarded-") || slices.Contains([]string{"host", "connection", "transfer-encoding", "te", "trailer", "upgrade", "keep-alive", "expect", "forwarded", "cookie", "accept-encoding", "user-agent"}, name) {
				return nil, nil, ErrExport
			}
			h.Set(k, v)
		}
	case "mtls":
		pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.PrivateKey))
		if err != nil || pair.Leaf == nil || e.now().Before(pair.Leaf.NotBefore) || !e.now().Before(pair.Leaf.NotAfter) {
			return nil, nil, ErrExport
		}
		cfg.Certificates = []tls.Certificate{pair}
	default:
		return nil, nil, ErrExport
	}
	return cfg, h, nil
}

func strValue(v string) *common.AnyValue {
	return &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: v}}
}
func attr(k, v string) *common.KeyValue { return &common.KeyValue{Key: k, Value: strValue(v)} }
func wire(r exportRecord) ([]byte, error) {
	record := &logs.LogRecord{Body: strValue("Synthetic ShiftBox security test"), SeverityText: "low", SeverityNumber: 9, ObservedTimeUnixNano: uint64(r.Received.UnixNano()), TimeUnixNano: uint64(r.Received.UnixNano())}
	if r.Occurrence != "" {
		if r.Observed.Unix() > 0 && r.Observed.UnixNano() > 0 {
			record.TimeUnixNano = uint64(r.Observed.UnixNano())
		}
		record.Body = strValue("ShiftBox workspace security alert")
		record.SeverityText = r.Severity
		record.SeverityNumber = logs.SeverityNumber(9 + 4*slices.Index(levels, r.Severity))
		for k, v := range map[string]string{"schema.version": "1", "occurrence.id": r.Occurrence, "finding.id": r.Finding, "workspace.id": r.Workspace, "project.id": r.Project, "source": r.Source, "rule.id": r.Rule, "decision": r.Decision, "mode": r.Mode, "ruleset.commit": r.Commit, "phase": r.Phase, "reason": r.Reason, "resource.class": r.Resource} {
			record.Attributes = append(record.Attributes, attr("shiftbox."+k, v))
		}
	}
	return proto.Marshal(&collector.ExportLogsServiceRequest{ResourceLogs: []*logs.ResourceLogs{{
		Resource:  &resource.Resource{Attributes: []*common.KeyValue{attr("service.name", "shiftbox")}},
		ScopeLogs: []*logs.ScopeLogs{{LogRecords: []*logs.LogRecord{record}}},
	}}})
}

type outcome struct {
	accepted, rejected bool
	code               string
	retryAfter         time.Time
}

func (e *Exporter) send(ctx context.Context, c ExportConfig, r exportRecord) outcome {
	cfg, h, err := e.transport(c)
	if err != nil || !e.validEndpoint(c.Endpoint) {
		return outcome{code: "configuration"}
	}
	data, err := wire(r)
	if err != nil {
		return outcome{code: "encoding"}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Endpoint, bytes.NewReader(data))
	if err != nil {
		return outcome{code: "configuration"}
	}
	req.Header = h
	dial := e.DialContext
	if dial == nil {
		dial = e.dial
	}
	tr := &http.Transport{TLSClientConfig: cfg, DialContext: dial, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384}
	client := http.Client{Transport: tr, Timeout: e.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return outcome{code: "tls"}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return outcome{code: "timeout"}
		}
		return outcome{code: "connection"}
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 429, 502, 503, 504:
		v := res.Header.Get("Retry-After")
		at, _ := http.ParseTime(v)
		if seconds, err := strconv.ParseUint(v, 10, 32); err == nil {
			at = e.now().Add(time.Duration(seconds) * time.Second)
		}
		return outcome{code: "unavailable", retryAfter: at}
	case 200:
		var resp collector.ExportLogsServiceResponse
		b, err := io.ReadAll(io.LimitReader(res.Body, 65537))
		if err != nil || len(b) > 65536 || proto.Unmarshal(b, &resp) != nil || len(resp.ProtoReflect().GetUnknown()) > 0 {
			return outcome{code: "invalid_response"}
		}
		if p := resp.PartialSuccess; p != nil {
			switch p.RejectedLogRecords {
			case 0:
				return outcome{accepted: true, code: "warning"}
			case 1:
				return outcome{rejected: true, code: "rejected"}
			default:
				return outcome{code: "invalid_response"}
			}
		}
		return outcome{accepted: true}
	default:
		return outcome{rejected: true, code: "rejected"}
	}
}
