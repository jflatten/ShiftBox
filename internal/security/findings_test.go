package security_test

import (
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

type findingFixture struct {
	testsupport.SecurityInputs
	db *sql.DB
}

func newFindingFixture(t *testing.T, profile string) findingFixture {
	t.Helper()
	f := testsupport.NewSecurityInputs(t)
	cfg := database.Config{Profile: profile, SQLitePath: f.SQLitePath}
	if profile == "postgres" {
		cfg.PostgresURI = os.Getenv("SHIFTBOX_TEST_POSTGRES_URI")
		if cfg.PostgresURI == "" {
			t.Skip("requires isolated TLS PostgreSQL")
		}
		cfg.Schema = f.PostgresSchema
		admin, err := sql.Open("pgx", cfg.PostgresURI)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Close() })
		if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+cfg.Schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP SCHEMA " + cfg.Schema + " CASCADE"); err != nil {
				t.Errorf("drop finding schema: %v", err)
			}
		})
	}
	db, err := database.Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(t.Context(), db, profile); err != nil {
		t.Fatal(err)
	}
	f.SeedSecurityWorkspace(t, db, profile)
	return findingFixture{f, db}
}

func (f findingFixture) count(t *testing.T, want int, from string, args ...any) {
	t.Helper()
	var n int
	if err := f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+from, args...).Scan(&n); err != nil || n != want {
		t.Errorf("count(%s, %v) = %d, %v, want %d", from, args, n, err, want)
	}
}

func (f findingFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatalf("fixture %s: %v", q, err)
	}
}

func (f findingFixture) read(id uint32, revision int64) security.Event {
	return security.Event{SourceEventID: testsupport.ID(id), ObservedAt: f.Now().Add(-time.Minute),
		Revision: revision, Source: security.Falco, RuleID: "credential-read", Kind: security.Runtime, Decision: security.Detected,
		Phase: security.Interactive, ReasonCode: "credential_read", ResourceClass: "credential"}
}

func (f findingFixture) ingest(t *testing.T, at time.Time, events ...security.Event) {
	t.Helper()
	acks, err := security.Ingest(t.Context(), f.db, f.Workspace, f.Generation, events, at)
	if err != nil || len(acks) != len(events) {
		t.Fatalf("Ingest(%d events) = %d acknowledgements, %v", len(events), len(acks), err)
	}
}

// TestConcurrentFindingCreation races the first Critical match and verifies
// the unique grouping key, receipt cursor and single publication intent.
func TestConcurrentFindingCreation(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			f := newFindingFixture(t, profile)
			// PostgreSQL also exercises competing transactions across connections.
			if profile == "postgres" {
				f.db.SetMaxOpenConns(4)
			}
			const total = 10
			start := make(chan struct{})
			results := make(chan error, total)
			ctx := t.Context()
			for i := range total {
				e := f.read(uint32(i+100), 2)
				go func() {
					<-start
					_, err := security.Ingest(ctx, f.db, f.Workspace, f.Generation, []security.Event{e}, f.Now())
					results <- err
				}()
			}
			close(start)
			for range total {
				if err := <-results; err != nil {
					t.Errorf("concurrent Ingest = %v, want successful commit", err)
				}
			}
			f.count(t, 1, "security_findings")
			f.count(t, 1, "security_findings WHERE state='open' AND first_critical_at IS NOT NULL AND peak_severity='critical'")
			f.count(t, total, "security_occurrences WHERE finding_id IS NOT NULL")
			f.count(t, 1, "security_notice_intents")
			f.count(t, 1, "(SELECT finding_id FROM security_occurrences GROUP BY finding_id HAVING count(DISTINCT cursor)=10) AS grouped")
		})
	}
}

// TestFindingSeverity preserves evidence under the issued revision when a
// delayed High arrives after the first Critical on the same reviewed rule.
func TestFindingSeverity(t *testing.T) {
	f := newFindingFixture(t, "sqlite")
	f.ingest(t, f.Now(), f.read(100, 1))
	f.count(t, 1, "security_findings WHERE peak_severity='high' AND first_critical_at IS NULL")
	f.count(t, 0, "security_notice_intents")
	f.exec(t, "UPDATE security_findings SET state='under_review',review_revision=2")
	f.ingest(t, f.Now().Add(time.Minute), f.read(101, 2))
	f.count(t, 1, "security_notice_intents")
	f.ingest(t, f.Now().Add(2*time.Minute), f.read(102, 1), f.read(103, 2))
	f.count(t, 1, "security_findings")
	f.count(t, 1, `security_findings f JOIN security_occurrences o ON o.finding_id=f.id
  WHERE f.peak_severity='critical' AND f.state='under_review' AND f.first_critical_at=o.received_at AND o.source_event_id=$1`, testsupport.ID(101))
	for i, severity := range []string{"high", "critical"} {
		f.count(t, 2, `security_occurrences o JOIN security_snapshots s ON o.commit_id=s.commit_id
   WHERE o.revision=$1 AND o.severity=$2 AND s.id=$3`, i+1, severity, testsupport.ID(uint32(20+i)))
	}
	f.count(t, 1, "security_notice_intents")
}

// TestFindingRecurrenceAndExpiry uses receipt order to link a late report to
// the latest resolved finding and only expires reviews with their last evidence.
func TestFindingRecurrenceAndExpiry(t *testing.T) {
	f := newFindingFixture(t, "sqlite")
	now := f.Now()
	f.exec(t, `INSERT INTO audit_events(occurred_at,actor_type,actor_id,action,resource_type,resource_id,outcome,reason_code,metadata_json)
 VALUES('now','user',$1,'read','workspace',$2,'ok','allowed','{}')`, f.Admin, f.Workspace)
	f.ingest(t, now, f.read(100, 2))
	f.ingest(t, now.Add(2*time.Hour), f.read(101, 2))
	var last string
	for i := range 2 {
		if err := f.db.QueryRowContext(t.Context(), "SELECT id FROM security_findings WHERE state='open'").Scan(&last); err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(i+3) * time.Hour)
		f.exec(t, "UPDATE security_findings SET state='resolved',review_revision=2 WHERE id=$1", last)
		f.exec(t, `INSERT INTO security_reviews(id,finding_id,actor_id,created_at,change_type,old_state,new_state,resolution_code)
   VALUES($1,$2,$3,$4,'state','open','resolved','remediated')`, testsupport.ID(uint32(i+200)), last, f.Reviewer, at.Format(time.RFC3339Nano))
		late := f.read(uint32(102+i), 2)
		f.ingest(t, at.Add(time.Minute), late)
		f.count(t, 1, "security_findings WHERE state='open' AND predecessor_id=$1", last)
	}
	f.ingest(t, now.Add(5*time.Hour), f.read(104, 2))
	f.count(t, 2, "security_findings WHERE state='resolved'")
	f.count(t, 2, "security_occurrences o JOIN security_findings f ON o.finding_id=f.id WHERE f.state='open' AND f.predecessor_id=$1", last)
	f.count(t, 3, "security_notice_intents")
	expire := func(hours int) {
		t.Helper()
		if err := security.ExpireHistory(t.Context(), f.db, now.AddDate(0, 0, 30).Add(time.Duration(hours)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	expire(1)
	f.count(t, 4, "security_occurrences")
	f.count(t, 2, "security_reviews")
	expire(4)
	f.count(t, 2, "security_occurrences")
	f.count(t, 0, "security_reviews")
	f.count(t, 1, "security_findings WHERE predecessor_id IS NULL AND first_critical_at IS NOT NULL")
	f.count(t, 1, "security_notice_intents")
	expire(6)
	f.count(t, 0, "security_findings")
	f.count(t, 0, "security_notice_intents")
	f.count(t, 1, "audit_events WHERE resource_id=$1", f.Workspace)
	f.count(t, 1, "workspaces WHERE id=$1", f.Workspace)
	f.count(t, 2, "security_deployments WHERE workspace_id=$1", f.Workspace)
}

// TestFailedFindingPublication forces the notice insert to fail after intake.
// Both local evidence and an unpublished durable intent must survive.
func TestFailedFindingPublication(t *testing.T) {
	f := newFindingFixture(t, "sqlite")
	f.exec(t, `CREATE TRIGGER reject_publication BEFORE INSERT ON notices
 BEGIN SELECT RAISE(ABORT,'publication offline'); END`)
	f.ingest(t, f.Now(), f.read(100, 2))
	if err := security.PublishPendingNotices(t.Context(), f.db, f.Now()); err == nil {
		t.Error("PublishPendingNotices with failed insert succeeded, want publication failure")
	}
	f.count(t, 0, "notices")
	f.count(t, 1, "security_occurrences WHERE source_event_id=$1", testsupport.ID(100))
	f.count(t, 1, "security_findings WHERE peak_severity='critical'")
	f.count(t, 1, "security_notice_intents WHERE published_at IS NULL")
}
