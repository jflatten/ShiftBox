package app

import (
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/backup"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

const recoveryCollector = "https://example.com/v1/logs"

type recoveryQueue struct {
	testsupport.SecurityInputs
	db      *sql.DB
	id      string
	sent    chan []byte
	release chan struct{}
}

func (q *recoveryQueue) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := q.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// Enqueue through ingestion so the payload and identifier are a real committed pair.
func pendingRecoveryExport(t *testing.T) *recoveryQueue {
	t.Helper()
	q := &recoveryQueue{SecurityInputs: testsupport.NewSecurityInputs(t), sent: make(chan []byte, 2), release: make(chan struct{}, 2)}
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: q.SQLitePath})
	if err != nil {
		t.Fatal(err)
	}
	q.db = db
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	q.SeedSecurityWorkspace(t, db, "sqlite")
	q.exec(t, "UPDATE workspaces SET name='workspace-first',provider_instance_id='retained'")
	q.exec(t, "UPDATE security_export_settings SET enabled=1,endpoint=$1", recoveryCollector)
	event := security.Event{SourceEventID: testsupport.ID(101), ObservedAt: q.Now(), Revision: 2, Source: security.Falco, RuleID: "credential-read", Kind: security.Runtime, Decision: security.Detected, Phase: security.Interactive, ReasonCode: "credential_read", ResourceClass: "credential"}
	if _, err := security.Ingest(ctx, db, q.Workspace, q.Generation, []security.Event{event}, q.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT occurrence_id FROM security_pending_deliveries").Scan(&q.id); err != nil {
		t.Fatal(err)
	}
	return q
}

// The test collector waits for explicit acknowledgement and never contacts the configured host.
func (q *recoveryQueue) exporter(t *testing.T) *security.Exporter {
	t.Helper()
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		select {
		case q.sent <- body:
		case <-r.Context().Done():
			return
		}
		select {
		case <-q.release:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(receiver.Close)
	e := security.NewExporter(q.db, nil, testsupport.ID(10), "https://management.test", q.Now)
	e.Roots = x509.NewCertPool()
	e.Roots.AddCert(receiver.Certificate())
	e.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, receiver.Listener.Addr().String())
	}
	return e
}

// TestSecurityRecoveryCheckpoint verifies a fresh worker resumes queued work on
// ordinary restart and the checkpoint cannot split its claim and acknowledgement.
func TestSecurityRecoveryCheckpoint(t *testing.T) {
	q := pendingRecoveryExport(t)
	e := q.exporter(t)
	fence := &backup.WriteFence{}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- RunSecurityExport(ctx, e, fence) }()
	defer func() { cancel(); <-done }()
	select {
	case body := <-q.sent:
		if !bytes.Contains(body, []byte(q.id)) {
			t.Error("restarted worker sent a different occurrence ID")
		}
	case <-ctx.Done():
		t.Fatal("ordinary restart did not dispatch the pending record")
	}
	drain, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if resume, err := fence.Pause(drain); !errors.Is(err, context.DeadlineExceeded) {
		if resume != nil {
			resume()
		}
		t.Fatalf("Pause during dispatch = %v, want deadline exceeded", err)
	}
	q.release <- struct{}{}
	resume, err := fence.Pause(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer resume()
	var count int
	if err := q.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM security_pending_deliveries").Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending at drained checkpoint = %d, %v, want 0", count, err)
	}
}

// TestSecurityRecoveryFence protects a running guest from stale policy and
// preserves the queued ID until an authorized operator activates the review.
func TestSecurityRecoveryFence(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "ready"
		if stale {
			name = "expired certificate"
		}
		t.Run(name, func(t *testing.T) {
			q := pendingRecoveryExport(t)
			ctx := t.Context()
			if stale {
				q.exec(t, "INSERT INTO protected_values(id,value_json) VALUES('sealed','{}')")
				q.exec(t, "UPDATE security_export_settings SET auth_kind='mtls',credential_id='sealed',certificate_expires_at='2000-01-01T00:00:00Z'")
			}
			q.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,status,issued_at,confirmed_revision,confirmed_at)
 VALUES($1,$2,3,'off','updating',$3,2,$3)`, q.Workspace, q.Generation, q.Now().Format(time.RFC3339Nano))
			journal := operation.NewJournal(q.db, q.Now, uuid.NewString)
			reviewID, err := backup.EnterRecovery(ctx, q.db, journal, testsupport.ID(10), uuid.NewString(), q.Admin, q.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := database.Transaction(ctx, q.db, func(tx *sql.Tx) error { return security.EnsureDeployment(ctx, tx, q.Workspace, q.Generation, q.Now()) }); !errors.Is(err, security.ErrConflict) {
				t.Errorf("EnsureDeployment during recovery = %v, want conflict", err)
			}
			if err := securityMaintenancePass(ctx, q.db, q.Now()); err != nil {
				t.Fatal(err)
			}
			e := q.exporter(t)
			q.release <- struct{}{}
			assertHeld := func() {
				t.Helper()
				if err := e.Dispatch(ctx); err != nil {
					t.Fatal(err)
				}
				var id string
				var attempts int
				if err := q.db.QueryRowContext(ctx, "SELECT occurrence_id,attempt_count FROM security_pending_deliveries").Scan(&id, &attempts); err != nil || id != q.id || attempts != 0 || len(q.sent) != 0 {
					t.Fatalf("held queue = %q, %d attempts, %d sends, %v, want original ID and no claim", id, attempts, len(q.sent), err)
				}
			}
			assertHeld()
			fresh := []backup.RecoveryWorkspace{{WorkspaceID: q.Workspace, Generation: q.Generation, Version: 1, Power: provider.Running, Match: "matched"}}
			change := func(actor string, d backup.RecoveryDecisions) error {
				return database.Transaction(ctx, q.db, func(tx *sql.Tx) error {
					_, err := backup.UpdateRecoveryReview(ctx, tx, reviewID, actor, d, q.Now())
					return err
				})
			}
			if err := change(q.Admin, backup.RecoveryDecisions{Version: 1, Section: "identities", UserIDs: []string{q.Admin, q.Reviewer, q.Owner, q.OtherOwner}}); err != nil {
				t.Fatal(err)
			}
			if err := change(q.Admin, backup.RecoveryDecisions{Version: 2, Section: "provider", Workspaces: fresh}); err != nil {
				t.Fatal(err)
			}
			review, err := backup.ReadRecoveryReview(ctx, q.db, reviewID)
			if err != nil {
				t.Fatal(err)
			}
			s := review.Sections.Security
			if s.Destination != recoveryCollector || s.PendingCount != 1 || s.CredentialReady == stale || s.Token == "" || len(s.Conflicts) != 1 {
				t.Fatal("review missing restored endpoint, readiness, pending membership or unconfirmed policy")
			}
			d := backup.RecoveryDecisions{Section: "authorization_retention", Version: review.Version, AcceptRetention: true}
			if err := change(q.Admin, d); !errors.Is(err, backup.ErrRecoveryReview) {
				t.Fatalf("retention alone = %v, want rejection", err)
			}
			d.AcceptSecurity = true
			d.SecurityToken = "stale-evidence"
			if err := change(q.Admin, d); !errors.Is(err, backup.ErrRecoveryReview) {
				t.Fatalf("stale security decision = %v, want rejection", err)
			}
			// Replacing queue membership at the same count must invalidate approval.
			d.SecurityToken = s.Token
			q.exec(t, "UPDATE security_export_settings SET membership_revision=membership_revision+1")
			if err := change(q.Admin, d); !errors.Is(err, backup.ErrRecoveryReview) {
				t.Fatalf("changed membership accepted: %v", err)
			}
			review, err = backup.ReadRecoveryReview(ctx, q.db, reviewID)
			if err != nil {
				t.Fatal(err)
			}
			d.SecurityToken = review.Sections.Security.Token
			q.exec(t, "UPDATE users SET role='member' WHERE id=$1", q.Admin)
			if err := change(q.Admin, d); !errors.Is(err, backup.ErrRecoveryReview) {
				t.Fatalf("revoked reviewer = %v, want rejection", err)
			}
			if err := change(q.Reviewer, d); err != nil {
				t.Fatal(err)
			}
			var recorded int
			if err := q.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events
				WHERE action='recovery.review' AND resource_id=$1 AND actor_id=$2 AND reason_code='authorization_retention'`, reviewID, q.Reviewer).Scan(&recorded); err != nil || recorded != 1 {
				t.Fatalf("review approvals before activation = %d, %v, want one", recorded, err)
			}
			assertHeld()
			if err := database.Transaction(ctx, q.db, func(tx *sql.Tx) error {
				_, err := backup.ActivateRecoveryInTx(ctx, tx, journal, reviewID, q.Reviewer, uuid.NewString(), fresh, q.Now())
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if stale {
				assertHeld()
				var held bool
				if err := q.db.QueryRowContext(ctx, "SELECT dispatch_held FROM security_export_settings").Scan(&held); err != nil || !held {
					t.Fatalf("expired certificate hold = %t, %v, want true", held, err)
				}
				return
			}
			if err := e.Dispatch(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case body := <-q.sent:
				if !bytes.Contains(body, []byte(q.id)) {
					t.Error("activated export did not retain occurrence ID")
				}
			default:
				t.Fatal("authorized activation did not resume pending export")
			}
		})
	}
}

// TestSecurityRecoveryNewerGuest reopens a retained guest journal after a
// controller restore and verifies an older offer cannot replace its revision.
func TestSecurityRecoveryNewerGuest(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	report := func(context.Context, guest.RuntimeOffer, string) error { return nil }
	running := guest.SecurityCoordinator{StateDir: dir, Report: report}
	offer := guest.RuntimeOffer{Generation: 2, Revision: 9, Mode: security.Off}
	if err := running.Apply(ctx, offer); err != nil {
		t.Fatal(err)
	}
	reconnected := guest.SecurityCoordinator{StateDir: dir, Report: report}
	if err := reconnected.Restore(ctx, offer.Generation); err != nil {
		t.Fatal(err)
	}
	offer.Revision = 3
	if err := reconnected.Apply(ctx, offer); !errors.Is(err, security.ErrSnapshot) || reconnected.Current().Revision != 9 {
		t.Fatalf("Apply(restored revision 3) = %v, active revision %d, want rejection and revision 9", err, reconnected.Current().Revision)
	}
}
