package contract_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

const (
	exportPath = dashboardPath + "/export"
	collectorA = "https://a.collector.test/v1/logs"
	collectorB = "https://b.collector.test/v1/logs"
)

type exportView struct {
	OldestPendingAt                                       string
	ExpiringCount                                         int
	Revision, PendingCount, MaxAgeSeconds, MaxCount       int
	Endpoint, AuthKind, MinimumSeverity                   string
	Sources, Projects, Decisions                          []string
	CredentialConfigured, Enabled                         bool
	Code, ReviewToken, PreviousEndpoint, ProposedEndpoint string
}

func exportSettings(revision int, endpoint string) map[string]any {
	return map[string]any{"revision": revision, "enabled": true, "endpoint": endpoint, "authKind": "bearer", "bearer": "TEST_ONLY_TOKEN_A",
		"minimumSeverity": "high", "sources": []string{}, "projects": []string{}, "decisions": []string{}, "maxCount": 25, "maxAgeSeconds": 172800}
}

// Exercise the real authorization middleware on both mutation methods.
func (d securityDashboard) exportRequest(t *testing.T, user, method, suffix string, input map[string]any, want int) exportView {
	t.Helper()
	var data []byte
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		data = raw
	}
	r := httptest.NewRequestWithContext(t.Context(), method, dashboardOrigin+exportPath+suffix, bytes.NewReader(data))
	token := d.tokens[user]
	r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", dashboardOrigin)
	r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	w := httptest.NewRecorder()
	d.mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s /export%s = %d, want %d", method, suffix, w.Code, want)
	}
	if strings.Contains(w.Body.String(), "TEST_ONLY_") {
		t.Fatalf("%s /export%s leaked a secret", method, suffix)
	}
	var v exportView
	if want == 200 || want == 409 {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatalf("%s /export%s response = %v, want JSON", method, suffix, err)
		}
	}
	return v
}

func (d securityDashboard) exportCount(t *testing.T, from string, want int, args ...any) {
	t.Helper()
	var n int
	if err := d.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+from, args...).Scan(&n); err != nil || n != want {
		t.Fatalf("count(%s) = %d, %v, want %d", from, n, err, want)
	}
}

func (d securityDashboard) exportEvents(t *testing.T, first, count int) []security.Event {
	t.Helper()
	events := make([]security.Event, count)
	for i := range events {
		events[i] = security.Event{SourceEventID: testsupport.ID(uint32(first + i)), ObservedAt: d.Now(), Revision: 2,
			Source: security.Falco, Kind: security.Runtime, RuleID: "credential-read", Decision: security.Detected,
			Phase: security.Interactive, ReasonCode: "credential_read", ResourceClass: "credential"}
	}
	return events
}

func (d securityDashboard) ingestExport(t *testing.T, events ...security.Event) {
	t.Helper()
	if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, events, d.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestSecurityExportAuthorization requires current administrator authority,
// including the synthetic test and manual retry endpoints, and a CSRF token.
func TestSecurityExportAuthorization(t *testing.T) {
	d := newSecurityDashboard(t)
	input := exportSettings(1, collectorA)
	for _, r := range []struct{ method, suffix string }{{"GET", ""}, {"PUT", ""}, {"POST", "/test"}, {"POST", "/retry"}} {
		d.exportRequest(t, d.Owner, r.method, r.suffix, nil, 403)
		if r.method == "GET" {
			continue
		}
		req := httptest.NewRequestWithContext(t.Context(), r.method, dashboardOrigin+exportPath+r.suffix, strings.NewReader("{}"))
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: d.tokens[d.Admin]})
		req.Header.Set("Origin", dashboardOrigin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		d.mux.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Errorf("%s /export%s without CSRF = %d, want 403", r.method, r.suffix, w.Code)
		}
	}
	d.exportRequest(t, d.Admin, "PUT", "", input, 200)
	d.exec(t, "UPDATE users SET role='member' WHERE id=$1", d.Admin)
	d.exportRequest(t, d.Admin, "GET", "", nil, 403)
	d.exportRequest(t, d.Admin, "POST", "/retry", map[string]any{"revision": 2}, 403)
}

// TestSecurityExportSettings checks write-only material, credential rotation,
// test isolation and limits in both directions across retention and export.
func TestSecurityExportSettings(t *testing.T) {
	d := newSecurityDashboard(t)
	initial := d.exportRequest(t, d.Admin, "GET", "", nil, 200)
	if initial.Revision != 1 || initial.Enabled || initial.CredentialConfigured {
		t.Fatal("initial export settings must be disabled and empty")
	}
	input := exportSettings(1, collectorA)
	for _, bad := range []map[string]any{
		{"maxAgeSeconds": 2592001}, {"maxCount": 0}, {"maxAgeSeconds": 0}, {"minimumSeverity": "unknown"},
		{"sources": []string{"unknown"}}, {"decisions": []string{"unknown"}},
		{"endpoint": "http://a.collector.test/v1/logs"}, {"endpoint": "https://TEST_ONLY_TOKEN_A@a.collector.test/"},
		{"endpoint": collectorA + "?token=TEST_ONLY_TOKEN_A"}, {"endpoint": collectorA + "#fragment"},
		{"endpoint": dashboardOrigin + "/v1/logs"}, {"endpoint": "https://127.0.0.1/v1/logs"},
		{"endpoint": "https://169.254.169.254/v1/logs"},
	} {
		proposal := maps.Clone(input)
		maps.Copy(proposal, bad)
		d.exportRequest(t, d.Admin, "PUT", "", proposal, 400)
	}
	d.exportRequest(t, d.Admin, "PUT", "", input, 200)
	d.exportRequest(t, d.Admin, "PUT", "", input, 409)
	d.exportRequest(t, d.Admin, "POST", "/retry", map[string]any{"revision": 2}, 204)
	d.send(t, d.Admin, "PUT", dashboardPath+"/settings", `{"revision":2,"historyDays":1,"criticalNotices":true}`, 400)
	d.exportRequest(t, d.Admin, "POST", "/test", exportSettings(2, "http://invalid.test"), 400)
	v := d.exportRequest(t, d.Admin, "GET", "", nil, 200)
	if v.Revision != 2 || !v.Enabled || v.Endpoint != collectorA || v.AuthKind != "bearer" || !v.CredentialConfigured || v.MaxAgeSeconds != 172800 || v.MaxCount != 25 {
		t.Fatal("saved bearer configuration did not survive reload or failed test")
	}
	d.exportCount(t, "security_occurrences", 0)
	d.exportCount(t, "security_pending_deliveries", 0)
	d.exportCount(t, "security_notice_intents", 0)
	headers := exportSettings(2, collectorA)
	delete(headers, "bearer")
	headers["authKind"] = "headers"
	headers["headers"] = map[string]string{"Host": "TEST_ONLY_HEADER_A"}
	d.exportRequest(t, d.Admin, "PUT", "", headers, 400)
	headers["headers"] = map[string]string{"X-Test-Collector-Key": "TEST_ONLY_HEADER_A"}
	d.exportRequest(t, d.Admin, "PUT", "", headers, 200)
	saved := d.exportRequest(t, d.Admin, "GET", "", nil, 200)
	if saved.Revision != 3 || saved.AuthKind != "headers" || !saved.CredentialConfigured {
		t.Fatal("header configuration missing after reload")
	}
	d.exportCount(t, "security_export_settings s JOIN protected_values p ON p.id=s.credential_id", 1)
	d.exportCount(t, "protected_values WHERE value_json LIKE '%TEST_ONLY_%'", 0)
	d.exportCount(t, "audit_events WHERE metadata_json LIKE '%TEST_ONLY_%' OR resource_id LIKE '%TEST_ONLY_%'", 0)
}

// TestSecurityExportReplay verifies that a lost acknowledgement, a conflicting
// replay and later filter changes never duplicate or revise the original admission.
func TestSecurityExportReplay(t *testing.T) {
	d := newSecurityDashboard(t)
	input := exportSettings(1, collectorA)
	input["minimumSeverity"] = "critical"
	input["sources"] = []string{"falco"}
	input["projects"] = []string{d.Project}
	input["decisions"] = []string{"detected", "deny"}
	d.exportRequest(t, d.Admin, "PUT", "", input, 200)
	v := d.exportRequest(t, d.Admin, "GET", "", nil, 200)
	if v.MinimumSeverity != "critical" || len(v.Sources) != 1 || v.Sources[0] != "falco" || len(v.Projects) != 1 || v.Projects[0] != d.Project || len(v.Decisions) != 2 {
		t.Fatal("filter selections did not survive reload")
	}
	first := d.exportEvents(t, 100, 1)[0]
	d.ingestExport(t, first)
	records := d.pendingExports(t)
	d.ingestExport(t, first)
	changed := first
	changed.ObservedAt = changed.ObservedAt.Add(-time.Second)
	if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, []security.Event{changed}, d.Now()); !errors.Is(err, security.ErrConflict) {
		t.Fatalf("changed replay = %v, want conflict", err)
	}
	d.exportCount(t, "security_occurrences", 1)
	d.exportCount(t, "security_notice_intents", 1)
	// Publish after both retries and verify the same accepted occurrence is
	// represented exactly once in each eligible administrator's inbox.
	f := noticeTrial{SecurityInputs: d.SecurityInputs, db: d.db}
	f.publish(t)
	f.publish(t)
	f.count(t, "notices WHERE finding_id IS NOT NULL", 1)
	list, _ := f.readers(t)
	list(d.Admin, false, 1)
	list(d.Reviewer, false, 1)
	list(d.Owner, true, 0)
	if len(records) != 1 || !reflect.DeepEqual(records, d.pendingExports(t)) {
		t.Fatal("replay altered the original admission")
	}
	batch := d.exportEvents(t, 101, 4)
	batch[2].Revision = 1 // Same stable rule, below threshold.
	batch[3] = security.Event{SourceEventID: testsupport.ID(104), ObservedAt: d.Now(), Revision: 1, Source: security.Prempti, Kind: security.PolicyDecision, RuleID: "workflow-edit", Decision: security.WouldBlock, Phase: security.Interactive, ReasonCode: "protected_edit", ResourceClass: "workflow"}
	d.ingestExport(t, batch...)
	d.exportCount(t, "security_occurrences", 5)
	d.exportCount(t, "security_pending_deliveries", 3)
	d.exportCount(t, `security_pending_deliveries p JOIN security_occurrences o ON o.id=p.occurrence_id
 WHERE o.severity='critical' AND o.source='falco' AND o.decision='detected'`, 3)
	input["revision"] = 2
	input["decisions"] = []string{"deny"}
	d.exportRequest(t, d.Admin, "PUT", "", input, 200)
	d.ingestExport(t, d.exportEvents(t, 105, 1)...)
	d.exportCount(t, "security_pending_deliveries", 3)
}

type pendingExport struct {
	ID, Created string
	Version     int64
}

func (d securityDashboard) pendingExports(t *testing.T) []pendingExport {
	t.Helper()
	rows, err := d.db.QueryContext(t.Context(), `SELECT occurrence_id,created_at,endpoint_version FROM security_pending_deliveries ORDER BY occurrence_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []pendingExport
	for rows.Next() {
		var item pendingExport
		if err := rows.Scan(&item.ID, &item.Created, &item.Version); err != nil {
			t.Fatal(err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

// TestSecurityExportDestinationChange keeps all ten records under their
// reviewed destination until an authorized, current decision commits.
func TestSecurityExportDestinationChange(t *testing.T) {
	for _, choice := range []string{"cancel", "rotate", "transfer", "discard", "equal-count", "arrival", "demotion", "other-admin", "other-endpoint"} {
		t.Run(choice, func(t *testing.T) {
			d := newSecurityDashboard(t)
			d.exportRequest(t, d.Admin, "PUT", "", exportSettings(1, collectorA), 200)
			d.ingestExport(t, d.exportEvents(t, 100, 10)...)
			before := d.pendingExports(t)
			if len(before) != 10 {
				t.Fatalf("backlog = %d, want 10", len(before))
			}
			smaller := exportSettings(2, collectorA)
			smaller["maxCount"] = 9
			d.exportRequest(t, d.Admin, "PUT", "", smaller, 400)
			expired := exportSettings(2, collectorB)
			delete(expired, "bearer")
			d.exportRequest(t, d.Admin, "PUT", "", expired, 400)
			proposal := exportSettings(2, collectorB)
			proposal["bearer"] = "TEST_ONLY_TOKEN_B"
			review := d.exportRequest(t, d.Admin, "PUT", "", proposal, 409)
			if review.Code == "" || review.ReviewToken == "" || review.PreviousEndpoint != collectorA || review.ProposedEndpoint != collectorB || review.PendingCount != 10 {
				t.Fatal("destination conflict missing review binding, count or destination labels")
			}
			if !reflect.DeepEqual(before, d.pendingExports(t)) {
				t.Fatal("opening confirmation altered the queue")
			}
			proposal["reviewToken"] = review.ReviewToken
			proposal["choice"] = "transfer"
			endpoint, wantCount, revision := collectorA, 10, 2
			switch choice {
			case "cancel":
				// Closing the review dialog sends no follow-up mutation.
			case "rotate":
				rotation := exportSettings(2, collectorA)
				rotation["bearer"] = "TEST_ONLY_TOKEN_B"
				d.exportRequest(t, d.Admin, "PUT", "", rotation, 200)
				revision = 3
				d.exportRequest(t, d.Admin, "PUT", "", proposal, 409)
			case "transfer", "discard":
				proposal["choice"] = choice
				d.exportRequest(t, d.Admin, "PUT", "", proposal, 200)
				endpoint, revision = collectorB, 3
				if choice == "discard" {
					wantCount = 0
				}
				d.exportCount(t, "audit_events WHERE actor_id=$1 AND outcome='ok' AND (action LIKE $2 OR reason_code LIKE $2 OR metadata_json LIKE $2)", 1, d.Admin, "%"+choice+"%")
				d.exportCount(t, "audit_events WHERE resource_type='export_destination' AND resource_id LIKE '%a.collector.test%> %b.collector.test%' AND reason_code=$1", 1, "export_"+choice+"_10")
				d.exportCount(t, "security_occurrences", 10)
				d.exportCount(t, "security_findings", 1)
				d.exportRequest(t, d.Admin, "PUT", "", proposal, 409)
			case "arrival", "equal-count":
				d.ingestExport(t, d.exportEvents(t, 200, 1)...)
				if choice == "equal-count" {
					// Model the dispatcher's committed removal and revision bump. Neither
					// the count nor the destination distinguishes these two sets.
					d.exec(t, "DELETE FROM security_pending_deliveries WHERE occurrence_id=$1", before[0].ID)
					d.exec(t, "UPDATE security_export_settings SET membership_revision=membership_revision+1")
				} else {
					wantCount++
				}
				current := d.pendingExports(t)
				if len(current) != wantCount || reflect.DeepEqual(current, before) {
					t.Fatal("arrival fixture did not replace the reviewed membership")
				}
				before = current
				d.exportRequest(t, d.Admin, "PUT", "", proposal, 409)
			case "other-endpoint":
				proposal["endpoint"] = "https://c.collector.test/v1/logs"
				d.exportRequest(t, d.Admin, "PUT", "", proposal, 409)
			case "other-admin":
				d.exec(t, "UPDATE users SET role='administrator' WHERE id=$1", d.OtherOwner)
				d.exportRequest(t, d.OtherOwner, "PUT", "", proposal, 409)
			case "demotion":
				d.exec(t, "UPDATE users SET role='member' WHERE id=$1", d.Admin)
				d.exportRequest(t, d.Admin, "PUT", "", proposal, 403)
				d.exec(t, "UPDATE users SET role='administrator' WHERE id=$1", d.Admin)
			}
			current := d.exportRequest(t, d.Admin, "GET", "", nil, 200)
			if current.Endpoint != endpoint || current.PendingCount != wantCount || current.Revision != revision {
				t.Fatalf("after %s endpoint/count/revision = %q/%d/%d, want %q/%d/%d", choice, current.Endpoint, current.PendingCount, current.Revision, endpoint, wantCount, revision)
			}
			after := d.pendingExports(t)
			if len(after) != wantCount {
				t.Fatalf("remaining queue = %d, want %d", len(after), wantCount)
			}
			for i, item := range after {
				old := before[i]
				if old.ID != item.ID || old.Created != item.Created || (old.Version != item.Version) != (choice == "transfer") {
					t.Errorf("%s changed ID, age or routing unexpectedly: %v -> %v", choice, old, item)
				}
			}
			d.exportCount(t, "security_pending_deliveries WHERE endpoint_version<>(SELECT endpoint_version FROM security_export_settings)", 0)
			d.exportCount(t, "audit_events WHERE metadata_json LIKE '%TEST_ONLY_%' OR metadata_json LIKE $1", 0, "%"+review.ReviewToken+"%")
		})
	}
}

// TestSecurityExportAgeReview protects older pending records from a silent limit reduction.
func TestSecurityExportAgeReview(t *testing.T) {
	d := newSecurityDashboard(t)
	d.exportRequest(t, d.Admin, "PUT", "", exportSettings(1, collectorA), 200)
	event := d.exportEvents(t, 100, 1)
	if _, err := security.Ingest(t.Context(), d.db, d.Workspace, d.Generation, event, d.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	v := d.exportRequest(t, d.Admin, "GET", "", nil, 200)
	oldest, err := time.Parse(time.RFC3339Nano, v.OldestPendingAt)
	if err != nil || !oldest.Equal(d.Now().Add(-time.Hour)) {
		t.Fatal("oldest pending time missing")
	}
	c := exportSettings(2, collectorA)
	c["maxAgeSeconds"] = 120
	r := d.exportRequest(t, d.Admin, "PUT", "", c, 409)
	if r.ExpiringCount != 1 || r.ReviewToken == "" {
		t.Fatal("missing expiration warning")
	}
	d.exportCount(t, "security_pending_deliveries", 1)
	c["choice"] = "expire"
	c["reviewToken"] = r.ReviewToken
	d.exportRequest(t, d.Admin, "PUT", "", c, 200)
	d.exportCount(t, "security_pending_deliveries", 0)
	d.exportCount(t, "security_delivery_health WHERE expiry_losses=1", 1)
	d.exportCount(t, "security_occurrences", 1)
}
