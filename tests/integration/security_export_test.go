//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

type exportTrial struct {
	testsupport.SecurityInputs
	db       *sql.DB
	cfg      database.Config
	now      time.Time
	exporter *security.Exporter
	server   *httptest.Server
	roots    *x509.CertPool
	config   security.ExportConfig
	requests chan exportRequest
	replies  chan exportReply
	route    chan chan exportRequest
}

type exportRequest struct {
	path, bearer, custom string
	client               bool
	body                 []byte
}

type exportReply struct {
	ID, BodyHex, BodyText, AfterRead, Expect string
	Headers                                  map[string]string
	Status                                   int
	PartialSuccess                           *struct {
		RejectedLogRecords int64
		ErrorMessage       string
	}
}

// The receiver reads the complete body before simulating an uncertain reply.
func (f *exportTrial) receive(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil || r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-protobuf" {
		w.WriteHeader(400)
		return
	}
	target := f.requests
	select {
	case target = <-f.route:
	default:
	}
	target <- exportRequest{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Test-Collector-Key"), len(r.TLS.VerifiedChains) > 0, raw}
	w.Header().Set("Content-Type", "application/x-protobuf")
	select {
	case res := <-f.replies:
		switch res.AfterRead {
		case "wait_for_cancellation":
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			return
		case "close_without_reply":
			panic(http.ErrAbortHandler)
		}
		for k, v := range res.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(res.Status)
		if res.PartialSuccess != nil {
			data, _ := proto.Marshal(&collector.ExportLogsServiceResponse{PartialSuccess: &collector.ExportLogsPartialSuccess{RejectedLogRecords: res.PartialSuccess.RejectedLogRecords, ErrorMessage: res.PartialSuccess.ErrorMessage}})
			w.Write(data)
		} else if res.BodyHex != "" {
			data, _ := hex.DecodeString(res.BodyHex)
			w.Write(data)
		} else {
			io.WriteString(w, res.BodyText)
		}
	default:
		w.WriteHeader(http.StatusOK)
	}
}

// Generate throwaway trust anchors in memory. The dial override never disables
// verification of the HTTPS hostname, key, expiry or client certificate.
func exportCert(t *testing.T, name string, from, until time.Time) (tls.Certificate, string, string, *x509.CertPool) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: from, NotAfter: until, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, public, key)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return pair, string(certPEM), string(keyPEM), pool
}

func newExportTrial(t *testing.T, profile, kind, trust string) *exportTrial {
	t.Helper()
	f := &exportTrial{SecurityInputs: testsupport.NewSecurityInputs(t), now: time.Now().UTC().Truncate(time.Second), requests: make(chan exportRequest, 64), replies: make(chan exportReply, 1)}
	f.route = make(chan chan exportRequest, 1)
	f.cfg = database.Config{Profile: profile, SQLitePath: f.SQLitePath}
	if profile == "postgres" {
		f.cfg.PostgresURI = os.Getenv("SHIFTBOX_TEST_POSTGRES_URI")
		if f.cfg.PostgresURI == "" {
			t.Skip("requires disposable TLS PostgreSQL")
		}
		f.cfg.Schema = f.PostgresSchema
		admin, err := sql.Open("pgx", f.cfg.PostgresURI)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Close() })
		if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+f.cfg.Schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP SCHEMA " + f.cfg.Schema + " CASCADE"); err != nil {
				t.Error(err)
			}
		})
	}
	from, until := f.now.Add(-time.Hour), f.now.Add(time.Hour)
	host := "example.com"
	switch trust {
	case "wrong-name":
		host = "wrong.example.com"
	case "expired-server":
		until = f.now.Add(-time.Minute)
	case "future-server":
		from = f.now.Add(time.Minute)
	}
	pair, ca, _, roots := exportCert(t, host, from, until)
	f.server = httptest.NewUnstartedServer(http.HandlerFunc(f.receive))
	f.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.server.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}
	f.config = security.ExportConfig{Revision: 1, Enabled: true, AuthKind: kind, Endpoint: "https://example.com/v1/logs", MinimumSeverity: "low", MaxAgeSeconds: 3600, MaxCount: 100}
	f.roots = roots
	if trust == "private" || trust == "untrusted-server" {
		f.roots = x509.NewCertPool()
		if trust == "private" {
			f.config.CA = ca
		}
	}
	switch kind {
	case "bearer":
		f.config.Bearer = "TEST_ONLY_TOKEN_A"
	case "headers":
		f.config.Headers = map[string]string{"X-Test-Collector-Key": "TEST_ONLY_HEADER_A"}
	case "mtls":
		expiry := f.now.Add(time.Hour)
		if trust == "expired-client" {
			expiry = f.now.Add(-time.Minute)
		}
		_, cert, key, clients := exportCert(t, "client.test", f.now.Add(-time.Hour), expiry)
		if trust == "wrong-client-key" {
			_, _, key, _ = exportCert(t, "other.test", from, until)
		}
		if trust == "untrusted-client" {
			clients = x509.NewCertPool()
		}
		f.server.TLS.ClientAuth = tls.RequireAndVerifyClientCert
		f.server.TLS.ClientCAs = clients
		f.config.Certificate, f.config.PrivateKey = cert, key
	}
	f.server.StartTLS()
	t.Cleanup(f.server.Close)
	f.restart(t)
	t.Cleanup(func() { f.db.Close() })
	if err := database.Migrate(t.Context(), f.db, profile); err != nil {
		t.Fatal(err)
	}
	f.SeedSecurityWorkspace(t, f.db, profile)
	return f
}

func (f *exportTrial) restart(t *testing.T) {
	t.Helper()
	if f.db != nil {
		if err := f.db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	db, err := database.Open(t.Context(), f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
	cipher, err := cryptostore.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	f.exporter = security.NewExporter(db, cipher, testsupport.ID(10), "https://management.test", func() time.Time { return f.now })
	f.exporter.Roots = f.roots
	f.exporter.Timeout = 2 * time.Second
	f.exporter.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", f.server.Listener.Addr().String())
	}
}

func (f *exportTrial) change(t *testing.T, c security.ExportConfig) error {
	t.Helper()
	return database.Transaction(t.Context(), f.db, func(tx *sql.Tx) error { return f.exporter.Save(t.Context(), tx, f.Admin, c) })
}

func (f *exportTrial) save(t *testing.T) {
	t.Helper()
	if err := f.change(t, f.config); err != nil {
		t.Fatal(err)
	}
	f.config.Revision++
}

func (f *exportTrial) enqueue(t *testing.T, sequence uint32, revision int64) string {
	t.Helper()
	event := security.Event{SourceEventID: testsupport.ID(sequence), ObservedAt: f.now.Add(-time.Minute), Revision: revision, Source: security.Falco, RuleID: "credential-read", Kind: security.Runtime, Decision: security.Detected, Phase: security.Interactive, ReasonCode: "credential_read", ResourceClass: "credential", Process: "git"}
	if _, err := security.Ingest(t.Context(), f.db, f.Workspace, f.Generation, []security.Event{event}, f.now); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := f.db.QueryRow("SELECT id FROM security_occurrences WHERE source_event_id=$1", event.SourceEventID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *exportTrial) dispatch(t *testing.T) {
	t.Helper()
	if err := f.exporter.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *exportTrial) check(t *testing.T, q string, want int) {
	t.Helper()
	var n int
	if err := f.db.QueryRow("SELECT " + q).Scan(&n); err != nil || n != want {
		t.Errorf("%s = %d, %v, want %d", q, n, err, want)
	}
}

func (f *exportTrial) next(t *testing.T) exportRequest {
	t.Helper()
	select {
	case r := <-f.requests:
		return r
	case <-time.After(time.Second):
		t.Fatal("expected an OTLP POST")
		return exportRequest{}
	}
}

func exportAttrs(attrs []*common.KeyValue) map[string]string {
	m := map[string]string{}
	for _, a := range attrs {
		m[a.Key] = a.Value.GetStringValue()
	}
	return m
}

func (f *exportTrial) decode(t *testing.T, r exportRequest) *logs.LogRecord {
	t.Helper()
	for _, bad := range []string{"TEST_ONLY_", "PRIVATE KEY", f.Owner, "actor2@example.test"} {
		if bytes.Contains(r.body, []byte(bad)) {
			t.Fatal("sensitive fixture material reached an OTLP record")
		}
	}
	var req collector.ExportLogsServiceRequest
	if err := proto.Unmarshal(r.body, &req); err != nil || len(req.ResourceLogs) != 1 {
		t.Fatalf("OTLP decode = %v, resources %d, want one", err, len(req.ResourceLogs))
	}
	group := req.ResourceLogs[0]
	if exportAttrs(group.GetResource().GetAttributes())["service.name"] != "shiftbox" || len(group.ScopeLogs) != 1 || len(group.ScopeLogs[0].LogRecords) != 1 {
		t.Fatal("want one ShiftBox resource with one log record")
	}
	return group.ScopeLogs[0].LogRecords[0]
}

func (f *exportTrial) delivered(t *testing.T) string {
	t.Helper()
	return exportAttrs(f.decode(t, f.next(t)).Attributes)["shiftbox.occurrence.id"]
}

func exportDatabases(t *testing.T, run func(*testing.T, string)) {
	t.Helper()
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) { run(t, profile) })
	}
}

// TestSecurityExportWire verifies synthetic isolation and decodes the actual
// queued occurrence through each credential path, under both trust models.
func TestSecurityExportWire(t *testing.T) {
	exportDatabases(t, func(t *testing.T, profile string) {
		for _, kind := range []string{"none", "bearer", "headers", "mtls"} {
			for _, trust := range []string{"public", "private"} {
				t.Run(kind+"/"+trust, func(t *testing.T) {
					f := newExportTrial(t, profile, kind, trust)
					if err := f.exporter.Test(t.Context(), f.config); err != nil {
						t.Fatal(err)
					}
					synthetic := f.next(t)
					f.decode(t, synthetic)
					if bytes.Contains(synthetic.body, []byte(f.Workspace)) || bytes.Contains(synthetic.body, []byte(f.Project)) || !bytes.Contains(bytes.ToLower(synthetic.body), []byte("synthetic")) {
						t.Fatal("expected explicit synthetic record without workspace identity")
					}
					f.check(t, "count(*) FROM security_occurrences", 0)
					f.save(t)
					id := f.enqueue(t, 100, 2)
					f.enqueue(t, 100, 2)
					f.check(t, "count(*) FROM security_pending_deliveries", 1)
					f.restart(t)
					f.dispatch(t)
					r := f.next(t)
					for _, request := range []exportRequest{synthetic, r} {
						if request.path != "/v1/logs" || (request.bearer == "Bearer TEST_ONLY_TOKEN_A") != (kind == "bearer") || (request.custom == "TEST_ONLY_HEADER_A") != (kind == "headers") || request.client != (kind == "mtls") {
							t.Error("unexpected collector path or authentication")
						}
					}
					record := f.decode(t, r)
					if record.SeverityNumber != 21 || !strings.EqualFold(record.SeverityText, "critical") || record.TimeUnixNano != uint64(f.now.Add(-time.Minute).UnixNano()) || record.ObservedTimeUnixNano != uint64(f.now.UnixNano()) || record.Body.GetStringValue() == "" {
						t.Error("wrong severity, timestamps or safe summary")
					}
					attrs := exportAttrs(record.Attributes)
					for k, v := range map[string]string{"occurrence.id": id, "workspace.id": f.Workspace, "project.id": f.Project, "source": "falco", "rule.id": "credential-read", "decision": "detected", "mode": "monitor", "phase": "interactive", "reason": "credential_read", "resource.class": "credential"} {
						if attrs["shiftbox."+k] != v {
							t.Errorf("wrong or missing OTLP attribute %s", k)
						}
					}
					if attrs["shiftbox.finding.id"] == "" || attrs["shiftbox.ruleset.commit"] == "" {
						t.Error("missing finding or pinned ruleset")
					}
					f.enqueue(t, 100, 2)
					f.check(t, "count(*) FROM security_pending_deliveries", 0)
					f.check(t, "count(*) FROM security_occurrences", 1)
				})
			}
		}
	})
}

// TestSecurityExportTrust proves invalid certificates cannot receive log data.
func TestSecurityExportTrust(t *testing.T) {
	exportDatabases(t, func(t *testing.T, profile string) {
		for _, trust := range []string{"untrusted-server", "wrong-name", "expired-server", "future-server", "expired-client", "untrusted-client", "wrong-client-key"} {
			t.Run(trust, func(t *testing.T) {
				kind := "bearer"
				if strings.Contains(trust, "client") {
					kind = "mtls"
				}
				f := newExportTrial(t, profile, kind, trust)
				if err := f.exporter.Test(t.Context(), f.config); err == nil || strings.Contains(err.Error(), "TEST_ONLY_") {
					t.Error("expected safe TLS failure")
				}
				if len(f.requests) != 0 {
					t.Error("invalid certificate delivered a log record")
				}
			})
		}
	})
}

// TestSecurityExportOutcomes drives the checked-in receiver matrix, including
// uncertain delivery, restart, explicit receiver backoff and partial success.
func TestSecurityExportOutcomes(t *testing.T) {
	raw, err := os.ReadFile("testdata/security/export.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Responses []exportReply }
	if err := json.Unmarshal(raw, &fixture); err != nil || len(fixture.Responses) == 0 {
		t.Fatalf("invalid receiver cases: %v", err)
	}
	exportDatabases(t, func(t *testing.T, profile string) {
		for i := range fixture.Responses {
			tc := fixture.Responses[i]
			t.Run(tc.ID, func(t *testing.T) {
				f := newExportTrial(t, profile, "bearer", "public")
				f.save(t)
				id := f.enqueue(t, 100, 2)
				f.replies <- tc
				if tc.ID == "timeout" {
					f.exporter.Timeout = 350 * time.Millisecond
				}
				f.dispatch(t)
				if f.delivered(t) != id || len(f.requests) != 0 {
					t.Fatal("wrong occurrence or unexpected redirect")
				}
				f.check(t, "count(*) FROM security_occurrences", 1)
				f.check(t, "count(*) FROM security_delivery_health WHERE failure_code LIKE '%TEST_ONLY%'", 0)
				switch tc.Expect {
				case "ack", "ack_with_warning":
					f.check(t, "count(*) FROM security_pending_deliveries", 0)
					f.check(t, "count(*) FROM security_delivery_health WHERE last_success_at IS NOT NULL", 1)
					f.check(t, "rejection_losses FROM security_delivery_health", 0)
				case "permanent_loss", "never_follow":
					f.check(t, "count(*) FROM security_pending_deliveries", 0)
					f.check(t, "rejection_losses FROM security_delivery_health", 1)
				case "hold", "retry_same_id":
					f.check(t, "count(*) FROM security_pending_deliveries", 1)
					f.check(t, "count(*) FROM security_delivery_health WHERE last_success_at IS NOT NULL", 0)
					f.restart(t)
					if tc.ID == "throttled" {
						f.now = f.now.Add(14 * time.Second)
						if err := database.Transaction(t.Context(), f.db, func(tx *sql.Tx) error { return f.exporter.Retry(t.Context(), tx, f.config.Revision) }); err != nil {
							t.Fatal(err)
						}
					}
					f.dispatch(t)
					if len(f.requests) > 0 {
						t.Error("replayed before retry time")
					}
					f.now = f.now.Add(30 * time.Minute)
					f.dispatch(t)
					if f.delivered(t) != id {
						t.Error("retry changed occurrence ID")
					}
					f.check(t, "count(*) FROM security_pending_deliveries", 0)
				default:
					t.Fatal("unknown receiver outcome")
				}
			})
		}
	})
}

// TestSecurityExportBounds verifies disabling stops admission and dispatch,
// and count/age losses leave local findings intact across recovery.
func TestSecurityExportBounds(t *testing.T) {
	exportDatabases(t, func(t *testing.T, profile string) {
		f := newExportTrial(t, profile, "none", "public")
		f.config.MaxCount = 2
		f.config.MaxAgeSeconds = 60
		f.save(t)
		first := f.enqueue(t, 100, 2)
		f.now = f.now.Add(time.Second)
		f.enqueue(t, 101, 2)
		f.enqueue(t, 102, 2)
		f.check(t, "capacity_losses FROM security_delivery_health", 1)
		f.config.Enabled = false
		f.save(t)
		f.enqueue(t, 103, 2)
		f.dispatch(t)
		f.check(t, "count(*) FROM security_pending_deliveries", 2)
		f.check(t, "capacity_losses FROM security_delivery_health", 1)
		if len(f.requests) != 0 {
			t.Error("disabled delivery sent a pending record")
		}
		f.config.Enabled = true
		f.save(t)
		f.restart(t)
		f.dispatch(t)
		if f.delivered(t) != first {
			t.Error("resume lost oldest queued occurrence")
		}
		f.now = f.now.Add(61 * time.Second)
		f.dispatch(t)
		if len(f.requests) != 0 {
			t.Error("expired item reached receiver")
		}
		f.check(t, "expiry_losses FROM security_delivery_health", 1)
		f.check(t, "count(*) FROM security_pending_deliveries", 0)
		f.check(t, "count(*) FROM security_occurrences", 4)
		f.check(t, "count(*) FROM security_findings", 1)
	})
}

// TestSecurityExportDestination binds decisions to ten admitted identifiers
// and proves only a confirmed transfer can move their delivery to a new URL.
func TestSecurityExportDestination(t *testing.T) {
	exportDatabases(t, func(t *testing.T, profile string) {
		for _, choice := range []string{"transfer", "discard", "cancel", "rotate"} {
			t.Run(choice, func(t *testing.T) {
				f := newExportTrial(t, profile, "bearer", "public")
				f.save(t)
				ids := make([]string, 10)
				for i := range ids {
					ids[i] = f.enqueue(t, uint32(i+100), 2)
				}
				change := f.config
				change.Bearer = "TEST_ONLY_TOKEN_B"
				if choice != "rotate" {
					change.Endpoint = "https://example.com/other/logs"
					var review *security.ExportReview
					if err := f.change(t, change); !errors.As(err, &review) || review.PendingCount != 10 || review.ReviewToken == "" {
						t.Fatalf("expected ten-item destination review, got %v", err)
					}
					change.ReviewToken = review.ReviewToken
					change.Choice = choice
				}
				if choice != "cancel" {
					if err := f.change(t, change); err != nil {
						t.Fatal(err)
					}
				}
				f.restart(t)
				for range ids {
					f.dispatch(t)
				}
				f.check(t, "count(*) FROM security_occurrences", 10)
				f.check(t, "count(*) FROM security_pending_deliveries", 0)
				if choice == "discard" {
					if len(f.requests) != 0 {
						t.Fatal("discard delivered data")
					}
					return
				}
				var got []string
				for range ids {
					r := f.next(t)
					expected := change
					if choice == "cancel" {
						expected = f.config
					}
					if !strings.HasSuffix(expected.Endpoint, r.path) || r.bearer != "Bearer "+expected.Bearer {
						t.Error("wrong target or credential after destination decision")
					}
					got = append(got, exportAttrs(f.decode(t, r).Attributes)["shiftbox.occurrence.id"])
				}
				slices.Sort(ids)
				slices.Sort(got)
				if !slices.Equal(got, ids) || len(f.requests) != 0 {
					t.Error("delivery changed pending identifiers")
				}
			})
		}
	})
}

// TestSecurityExportRouting changes downstream destinations at the receiver
// without editing ShiftBox. Admission applies all four filters independently.
func TestSecurityExportRouting(t *testing.T) {
	exportDatabases(t, func(t *testing.T, profile string) {
		f := newExportTrial(t, profile, "none", "public")
		f.config.MinimumSeverity = "critical"
		f.config.Projects = []string{f.Project}
		f.config.Sources = []string{"falco"}
		f.config.Decisions = []string{"detected", "would_ask"}
		f.save(t)
		ids := []string{f.enqueue(t, 100, 2), f.enqueue(t, 101, 2), f.enqueue(t, 102, 2)}
		f.enqueue(t, 103, 1) // High, below the configured Critical threshold.
		// The Prempti decision would pass the decision filter, but not the source filter.
		agent := security.Event{SourceEventID: testsupport.ID(104), ObservedAt: f.now, Revision: 2, Source: security.Prempti, RuleID: "workflow-edit", Kind: security.PolicyDecision, Decision: security.WouldAsk, Phase: security.Interactive, ReasonCode: "protected_edit", ResourceClass: "workflow"}
		if _, err := security.Ingest(t.Context(), f.db, f.Workspace, f.Generation, []security.Event{agent}, f.now); err != nil {
			t.Fatal(err)
		}
		f.config.Sources = nil
		f.save(t)
		agent.SourceEventID = testsupport.ID(105)
		agent.Revision = 1
		agent.Decision = security.WouldBlock // Excluded solely by decision.
		if _, err := security.Ingest(t.Context(), f.db, f.Workspace, f.Generation, []security.Event{agent}, f.now); err != nil {
			t.Fatal(err)
		}
		f.config.Projects = []string{f.OtherProject}
		f.save(t)
		f.enqueue(t, 106, 2) // Excluded solely by project.
		f.check(t, "count(*) FROM security_occurrences", 7)
		f.check(t, "count(*) FROM security_pending_deliveries", 3)
		downstreamA, downstreamB := make(chan exportRequest, 3), make(chan exportRequest, 3)
		for _, route := range []chan exportRequest{downstreamA, downstreamB, downstreamB} {
			f.route <- route
			f.dispatch(t)
			if len(f.route) != 0 {
				t.Fatal("no delivery to configured receiver")
			}
		}
		if len(downstreamA) != 1 || len(downstreamB) != 2 || len(f.requests) != 0 {
			t.Fatal("unexpected downstream delivery counts")
		}
		var got []string
		for _, r := range []exportRequest{<-downstreamA, <-downstreamB, <-downstreamB} {
			got = append(got, exportAttrs(f.decode(t, r).Attributes)["shiftbox.occurrence.id"])
		}
		slices.Sort(got)
		slices.Sort(ids)
		if !slices.Equal(got, ids) {
			t.Error("admitted and delivered identifiers differ")
		}
		f.check(t, "revision FROM security_export_settings", int(f.config.Revision))
	})
}

// TestSecurityExportClaimRestart simulates a controller dying with a committed lease.
func TestSecurityExportClaimRestart(t *testing.T) {
	exportDatabases(t, func(t *testing.T, profile string) {
		f := newExportTrial(t, profile, "none", "public")
		f.save(t)
		id := f.enqueue(t, 100, 2)
		if _, err := f.db.Exec("UPDATE security_pending_deliveries SET claim_until=$1,attempt_count=1", f.now.Add(30*time.Second).Format("2006-01-02T15:04:05.000000000Z")); err != nil {
			t.Fatal(err)
		}
		f.restart(t)
		f.dispatch(t)
		if len(f.requests) != 0 {
			t.Fatal("replayed a live claim")
		}
		f.now = f.now.Add(31 * time.Second)
		f.dispatch(t)
		if f.delivered(t) != id {
			t.Fatal("lost original ID after claim recovery")
		}
	})
}
