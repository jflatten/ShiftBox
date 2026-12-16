package contract_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

type investigation struct {
	ID, AssigneeID, State, PredecessorID string
	ReviewRevision, OccurrenceCount      int
	History                              []struct {
		Type, Actor, Note, Reason, OldState, NewState string
		At                                            time.Time
	}
}

func (d securityDashboard) review(t *testing.T, user, path, body string) investigation {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
		path += "/reviews"
	}
	var got investigation
	if err := json.Unmarshal(d.send(t, user, method, path, body, 200), &got); err != nil {
		t.Fatalf("%s %s: decode investigation: %v", method, path, err)
	}
	return got
}

// TestSecurityReviewConcurrentAssignment checks competing administrators cannot
// silently replace the winning assignment or append a second history entry.
func TestSecurityReviewConcurrentAssignment(t *testing.T) {
	d := newSecurityDashboard(t)
	d.add(t, 100, 50, 1, "credential-read", "high")
	d.exec(t, "UPDATE security_findings SET assignee_id=NULL")
	path := dashboardPath + "/findings/" + testsupport.ID(50)
	start := make(chan struct{})
	type result struct {
		user string
		code int
	}
	results := make(chan result, 2)
	for _, user := range []string{d.Admin, d.Reviewer} {
		req := httptest.NewRequestWithContext(t.Context(), "POST", dashboardOrigin+path+"/reviews", strings.NewReader(fmt.Sprintf(`{"revision":1,"assigneeId":%q}`, user)))
		token := d.tokens[user]
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		req.Header.Set("Origin", dashboardOrigin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		go func() {
			w := httptest.NewRecorder()
			<-start
			d.mux.ServeHTTP(w, req)
			results <- result{user, w.Code}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.code == 409 {
		first, second = second, first
	}
	if first.code != 200 || second.code != 409 {
		t.Fatalf("POST concurrent assignments = %d, %d, want one 200 and one 409", first.code, second.code)
	}
	got := d.review(t, d.Admin, path, "")
	if got.ReviewRevision != 2 || got.AssigneeID != first.user || len(got.History) != 1 || got.History[0].Type != "assignment" {
		t.Errorf("GET after concurrent assignments = %+v, want revision 2 and only assignment to %s", got, first.user)
	}
}

// TestSecurityReviewConfidentiality verifies a demoted assignee cannot read or
// update notes, and a private marker stays out of summaries, owner data and audit.
func TestSecurityReviewConfidentiality(t *testing.T) {
	d := newSecurityDashboard(t)
	d.add(t, 100, 50, 1, "credential-read", "high")
	path := dashboardPath + "/findings/" + testsupport.ID(50)
	const marker = "PRIVATE_REVIEW_068"
	got := d.review(t, d.Reviewer, path, `{"revision":1,"note":"PRIVATE_REVIEW_068"}`)
	if got.ReviewRevision != 2 || len(got.History) != 1 || got.History[0].Note != marker || got.History[0].Actor == "" || got.History[0].At.IsZero() {
		t.Fatalf("POST note = %+v, want revision 2 with attributed, dated note", got)
	}
	d.exportCount(t, "audit_events WHERE action='security.review' AND actor_id=$1 AND resource_id=$2", 1, d.Reviewer, testsupport.ID(50))
	d.exec(t, "UPDATE users SET role='member' WHERE id=$1", d.Reviewer)
	for _, user := range []string{d.Reviewer, d.Owner, d.OtherOwner} {
		d.send(t, user, "GET", path, "", 403)
		d.send(t, user, "POST", path+"/reviews", `{"revision":2,"note":"unauthorized"}`, 403)
	}
	d.send(t, d.Admin, "POST", path+"/reviews", fmt.Sprintf(`{"revision":2,"assigneeId":%q}`, d.Reviewer), 400)
	for _, raw := range [][]byte{
		d.send(t, d.Admin, "GET", dashboardPath+"/findings", "", 200),
		d.send(t, d.Admin, "GET", dashboardPath+"/overview", "", 200),
		d.send(t, d.Owner, "GET", "/api/v1/workspaces/"+d.Workspace+"/security", "", 200),
	} {
		if bytes.Contains(raw, []byte(marker)) {
			t.Error("GET summary exposed the private note, want investigation detail only")
		}
	}
	d.exportCount(t, "audit_events WHERE metadata_json LIKE $1 OR reason_code LIKE $1 OR resource_id LIKE $1 OR action LIKE $1", 0, "%"+marker+"%")
	got = d.review(t, d.Admin, path, "")
	if got.ReviewRevision != 2 || len(got.History) != 1 || got.History[0].Note != marker {
		t.Errorf("GET after demotion = %+v, want the single original note", got)
	}
}

// TestSecurityReviewResolution rejects missing or unrecognized reasons,
// mixed edits and invalid state transitions without consuming the revision.
func TestSecurityReviewResolution(t *testing.T) {
	d := newSecurityDashboard(t)
	d.add(t, 100, 50, 1, "credential-read", "high")
	path := dashboardPath + "/findings/" + testsupport.ID(50)
	for _, body := range []string{
		`{"revision":1,"state":"resolved"}`,
		`{"revision":1,"state":"resolved","reason":"other"}`,
		`{"revision":1,"state":"under_review","reason":"remediated"}`,
		`{"revision":1,"state":"under_review","note":"mixed"}`,
		`{"revision":1,"note":"   "}`,
	} {
		d.send(t, d.Admin, "POST", path+"/reviews", body, 400)
	}
	d.review(t, d.Admin, path, `{"revision":1,"state":"under_review"}`)
	d.review(t, d.Reviewer, path, `{"revision":2,"state":"resolved","reason":"expected_development_activity"}`)
	d.send(t, d.Admin, "POST", path+"/reviews", `{"revision":3,"state":"under_review"}`, 400)
	got := d.review(t, d.Admin, path, "")
	if got.State != "resolved" || got.ReviewRevision != 3 || len(got.History) != 2 || got.History[0].OldState != "open" || got.History[0].NewState != "under_review" || got.History[1].NewState != "resolved" || got.History[1].Reason != "expected_development_activity" || got.History[0].Actor == got.History[1].Actor {
		t.Errorf("GET after resolution = %+v, want two ordered changes by distinct reviewers and a retained reason", got)
	}
	d.exportCount(t, "operations", 0)
}

// TestSecurityReviewRecurrence resolves through the management API between
// Critical batches. Retries must stay on the original group, while new events
// get a linked group, a new notice and independent delivery admissions.
func TestSecurityReviewRecurrence(t *testing.T) {
	for _, mode := range []security.Mode{security.Monitor, security.Enforce} {
		for _, source := range []security.Source{security.Falco, security.Prempti} {
			t.Run(string(mode)+"/"+string(source), func(t *testing.T) {
				d := newSecurityDashboard(t)
				d.exportRequest(t, d.Admin, "PUT", "", exportSettings(1, collectorA), 200)
				f := noticeTrial{SecurityInputs: d.SecurityInputs, db: d.db}
				snapshot, decision := testsupport.ID(21), security.Detected
				if source == security.Prempti {
					snapshot, decision = testsupport.ID(20), security.WouldBlock
					if mode == security.Enforce {
						decision = security.Deny
					}
				}
				d.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
 VALUES($1,$2,3,$3,$4,'current',$5,3,$5)`, d.Workspace, d.Generation, mode, snapshot, d.Now().Format(time.RFC3339Nano))
				for i := range 12 {
					f.ingest(t, uint32(100+i), 3, source, decision)
				}
				f.publish(t)
				f.count(t, "notices", 1)
				initial := d.get(t, "/findings", 1, 12)
				if len(initial.Items) != 1 {
					t.Fatalf("GET /findings = %d rows, want 1", len(initial.Items))
				}
				prior := initial.Items[0].ID
				path := dashboardPath + "/findings/" + prior
				d.review(t, d.Admin, path, `{"revision":1,"state":"resolved","reason":"remediated"}`)
				f.ingest(t, 100, 3, source, decision)
				d.get(t, "/findings?state=resolved", 1, 12)
				d.get(t, "/findings?state=open", 0, 0)
				for i := range 3 {
					f.ingest(t, uint32(112+i), 3, source, decision)
				}
				f.publish(t)
				d.get(t, "/findings", 2, 15)
				remaining := d.get(t, "/findings?state=open", 1, 3)
				if len(remaining.Items) != 1 {
					t.Fatalf("GET open findings = %d rows, want 1", len(remaining.Items))
				}
				next := d.review(t, d.Reviewer, dashboardPath+"/findings/"+remaining.Items[0].ID, "")
				old := d.review(t, d.Reviewer, path, "")
				if old.State != "resolved" || old.OccurrenceCount != 12 || len(old.History) != 1 || old.History[0].Reason != "remediated" {
					t.Errorf("GET original after recurrence = %+v, want 12 resolved occurrences with original review", old)
				}
				if next.PredecessorID != prior || next.State != "open" || next.OccurrenceCount != 3 || len(next.History) != 0 {
					t.Errorf("GET successor = %+v, want three open occurrences linked to %s without previous history", next, prior)
				}
				f.count(t, "security_pending_deliveries", 15)
				f.count(t, "notices", 2)
				list, _ := f.readers(t)
				list(d.Admin, false, 2)
				list(d.Reviewer, false, 2)
				list(d.Owner, true, 0)
			})
		}
	}
}
