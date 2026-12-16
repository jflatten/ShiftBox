package security_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/security"
)

// A stale resolution must neither hide a concurrent note nor consume another revision.
func TestReviewStaleResolution(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			f := newFindingFixture(t, profile)
			f.ingest(t, f.Now(), f.read(100, 2))
			var id string
			if err := f.db.QueryRow("SELECT id FROM security_findings").Scan(&id); err != nil {
				t.Fatal(err)
			}
			save := func(edit security.ReviewEdit) error {
				return database.Transaction(t.Context(), f.db, func(tx *sql.Tx) error {
					return security.SaveReview(t.Context(), tx, f.Admin, id, edit, f.Now())
				})
			}
			if err := save(security.ReviewEdit{Revision: 1, Note: "Check rollout"}); err != nil {
				t.Fatal(err)
			}
			if err := save(security.ReviewEdit{Revision: 1, State: "resolved", Reason: "accepted_risk"}); !errors.Is(err, security.ErrConflict) {
				t.Fatalf("stale resolution returned %v", err)
			}
			f.count(t, 1, "security_findings WHERE state='open' AND review_revision=2")
			f.count(t, 1, "security_reviews WHERE change_type='note'")
		})
	}
}
