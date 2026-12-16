package contract_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"github.com/jflatten/ShiftBox/internal/web"
	_ "modernc.org/sqlite"
)

type noticeTrial struct {
	testsupport.SecurityInputs
	db *sql.DB
}

func newNoticeTrial(t *testing.T) *noticeTrial {
	t.Helper()
	f := &noticeTrial{SecurityInputs: testsupport.NewSecurityInputs(t)}
	f.reopen(t)
	t.Cleanup(func() { f.db.Close() })
	if err := database.Migrate(t.Context(), f.db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	f.SeedSecurityWorkspace(t, f.db, "sqlite")
	return f
}

func (f *noticeTrial) reopen(t *testing.T) {
	t.Helper()
	if f.db != nil {
		if err := f.db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	db, err := database.Open(t.Context(), database.Config{Profile: "sqlite", SQLitePath: f.SQLitePath})
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
}

func (f *noticeTrial) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *noticeTrial) count(t *testing.T, from string, want int) {
	t.Helper()
	var got int
	if err := f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+from).Scan(&got); err != nil || got != want {
		t.Errorf("count(%s) = %d, %v, want %d", from, got, err, want)
	}
}

func (f *noticeTrial) ingest(t *testing.T, id uint32, revision int64, source security.Source, decision security.Decision) {
	t.Helper()
	e := security.Event{SourceEventID: testsupport.ID(id), ObservedAt: f.Now(), Revision: revision, Source: source, RuleID: "credential-read", Kind: security.Runtime, Decision: decision, Phase: security.Interactive, ReasonCode: "credential_read", ResourceClass: "credential"}
	if source == security.Prempti {
		e.RuleID, e.Kind, e.ReasonCode, e.ResourceClass = "workflow-edit", security.PolicyDecision, "protected_edit", "workflow"
	}
	if _, err := security.Ingest(t.Context(), f.db, f.Workspace, f.Generation, []security.Event{e}, f.Now()); err != nil {
		t.Fatal(err)
	}
}

func (f *noticeTrial) publish(t *testing.T) {
	t.Helper()
	if err := security.PublishPendingNotices(t.Context(), f.db, f.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestSecurityNoticeRecurrence checks SC-013 across both modes and sources.
// Each unresolved group gets one notice. A linked successor qualifies independently.
func TestSecurityNoticeRecurrence(t *testing.T) {
	for _, mode := range []security.Mode{security.Monitor, security.Enforce} {
		for _, source := range []security.Source{security.Falco, security.Prempti} {
			t.Run(string(mode)+"/"+string(source), func(t *testing.T) {
				f := newNoticeTrial(t)
				snapshot, decision := testsupport.ID(21), security.Detected
				if source == security.Prempti {
					snapshot, decision = testsupport.ID(20), security.WouldBlock
					if mode == security.Enforce {
						decision = security.Deny
					}
				}
				f.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at,confirmed_revision,confirmed_at)
     VALUES($1,$2,3,$3,$4,'current',$5,3,$5)`, f.Workspace, f.Generation, mode, snapshot, f.Now().Format(time.RFC3339Nano))
				for i := range 10 {
					f.ingest(t, uint32(i+100), 3, source, decision)
				}
				f.publish(t)
				f.count(t, "security_occurrences", 10)
				f.count(t, "notices", 1)
				var finding string
				if err := f.db.QueryRow("SELECT id FROM security_findings").Scan(&finding); err != nil {
					t.Fatal(err)
				}
				if err := database.Transaction(t.Context(), f.db, func(tx *sql.Tx) error {
					return security.SaveReview(t.Context(), tx, f.Admin, finding, security.ReviewEdit{Revision: 1, State: "resolved", Reason: "remediated"}, f.Now())
				}); err != nil {
					t.Fatal(err)
				}
				f.ingest(t, 110, 3, source, decision)
				f.publish(t)
				f.count(t, `notices WHERE audience='admin' AND severity='critical' AND origin='system' AND finding_id IS NOT NULL`, 2)
				f.count(t, `notices n JOIN security_findings f ON n.finding_id=f.id JOIN notices p ON p.finding_id=f.predecessor_id`, 1)
				list, _ := f.readers(t)
				for _, id := range []string{f.Admin, f.Reviewer} {
					list(id, false, 2)
				}
				list(f.Owner, true, 0)
			})
		}
	}
}

// TestSecurityNoticeDisabledFirstTransition verifies a lower severity and a
// disabled first Critical are never backfilled on repeat or publication retry.
func TestSecurityNoticeDisabledFirstTransition(t *testing.T) {
	f := newNoticeTrial(t)
	f.ingest(t, 100, 1, security.Falco, security.Detected)
	f.count(t, "security_notice_intents", 0)
	f.exec(t, "UPDATE security_settings SET critical_notices=0")
	f.ingest(t, 101, 2, security.Falco, security.Detected)
	f.exec(t, "UPDATE security_settings SET critical_notices=1")
	f.ingest(t, 102, 2, security.Falco, security.Detected)
	f.publish(t)
	f.count(t, "security_findings WHERE first_critical_at IS NOT NULL", 1)
	f.count(t, "security_notice_intents", 0)
	f.count(t, "notices", 0)
}

// TestSecurityNoticeRestart retries a failed publication using a fresh
// connection and durable state. No fallback to a general announcement is allowed.
func TestSecurityNoticeRestart(t *testing.T) {
	f := newNoticeTrial(t)
	f.exec(t, `CREATE TRIGGER offline BEFORE INSERT ON notices BEGIN SELECT RAISE(ABORT,'offline'); END`)
	f.ingest(t, 100, 2, security.Falco, security.Detected)
	if err := security.PublishPendingNotices(t.Context(), f.db, f.Now()); err == nil {
		t.Fatal("publication succeeded despite failed insert")
	}
	f.count(t, "security_occurrences", 1)
	f.count(t, "security_notice_intents WHERE published_at IS NULL", 1)
	f.count(t, "notices", 0)
	f.reopen(t)
	f.exec(t, "DROP TRIGGER offline")
	f.publish(t)
	f.publish(t)
	f.count(t, "security_notice_intents WHERE published_at IS NOT NULL", 1)
	f.count(t, "notices WHERE audience='admin'", 1)
	f.count(t, "notices", 1)
}

type securityNoticeView struct {
	ID, FindingID, Audience, Origin string
	ReadAt, DismissedAt             *time.Time
}

func (f *noticeTrial) readers(t *testing.T) (func(string, bool, int) []securityNoticeView, func(string, string, string, int)) {
	t.Helper()
	tokens := map[string]string{}
	for _, id := range []string{f.Admin, f.Reviewer, f.Owner} {
		session, token, err := auth.NewSession(uuid.NewString(), id, "normal", f.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Transaction(t.Context(), f.db, func(tx *sql.Tx) error { return auth.NewStore(f.db).SaveSession(t.Context(), tx, session) }); err != nil {
			t.Fatal(err)
		}
		tokens[id] = token
	}
	const origin = "https://management.test"
	_, list, receipt := web.NoticeHandlers(f.db, origin, f.Now, uuid.NewString)
	mux := http.NewServeMux()
	for _, h := range []*web.AuthorizedHandler{&list, &receipt} {
		mux.Handle(h.Route.Method+" /api/v1"+h.Route.Path, h)
	}
	send := func(id, method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, origin+"/api/v1/notices"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: tokens[id]})
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(tokens[id]))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s notices%s as %s = %d, want %d", method, path, id, w.Code, want)
		}
		return w.Body.Bytes()
	}
	return func(id string, history bool, n int) []securityNoticeView {
			t.Helper()
			path := ""
			if history {
				path = "?includeDismissed=true"
			}
			var rows []securityNoticeView
			if err := json.Unmarshal(send(id, "GET", path, "", 200), &rows); err != nil || len(rows) != n {
				t.Fatalf("list notices as %s history=%v = %d rows, %v, want %d", id, history, len(rows), err, n)
			}
			return rows
		}, func(id, notice, state string, want int) {
			t.Helper()
			send(id, "PATCH", "/"+notice+"/receipt", `{"state":"`+state+`"}`, want)
		}
}

// TestSecurityNoticeReaders exercises real permission checks and independent
// receipts, including stale sessions after a role change and deleted evidence.
func TestSecurityNoticeReaders(t *testing.T) {
	f := newNoticeTrial(t)
	f.ingest(t, 100, 2, security.Falco, security.Detected)
	f.publish(t)
	list, save := f.readers(t)
	alert := list(f.Admin, false, 1)[0]
	if alert.Origin != "system" || alert.Audience != "admin" || !web.ValidUUID(alert.FindingID) {
		t.Fatal("missing admin-only finding link")
	}
	list(f.Owner, false, 0)
	save(f.Owner, alert.ID, "read", 404)
	save(f.Admin, alert.ID, "read", 204)
	save(f.Admin, alert.ID, "dismissed", 204)
	list(f.Admin, false, 0)
	if row := list(f.Admin, true, 1)[0]; row.ReadAt == nil || row.DismissedAt == nil {
		t.Error("reader's dismissed history lost")
	}
	if row := list(f.Reviewer, false, 1)[0]; row.ReadAt != nil || row.DismissedAt != nil {
		t.Error("other administrator inherited first reader's receipt")
	}
	f.count(t, "security_findings WHERE state='open' AND review_revision=1", 1)
	f.exec(t, "UPDATE users SET role='member' WHERE id=$1", f.Admin)
	list(f.Admin, true, 0)
	save(f.Admin, alert.ID, "read", 404)
	save(f.Admin, alert.ID, "dismissed", 404)
	f.exec(t, "DELETE FROM security_occurrences")
	f.exec(t, "DELETE FROM security_findings")
	if row := list(f.Reviewer, true, 1)[0]; row.FindingID != "" {
		t.Error("expired evidence left a stale finding link")
	}
	list(f.Owner, true, 0)
}

// TestSecurityNoticeArchive checks the legacy feed retains system notices for
// administrators without exposing expired investigation links to any reader.
func TestSecurityNoticeArchive(t *testing.T) {
	f := newNoticeTrial(t)
	f.exec(t, `INSERT INTO notices(id,severity,title,body,effective_at,created_at,origin,audience)
 VALUES($1,'critical','Review','Review the finding',$2,$2,'system','admin')`, testsupport.ID(130), f.Now().Add(-time.Minute).Format(time.RFC3339Nano))
	list, _ := f.readers(t)
	list(f.Owner, true, 0)
	if row := list(f.Admin, true, 1)[0]; row.FindingID != "" {
		t.Error("system notice after retention should have no link")
	}
}
