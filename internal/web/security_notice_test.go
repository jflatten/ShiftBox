package web

import (
	"database/sql"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/testsupport"
)

// TestGeneralNoticesExcludeSecurity keeps admin-only rows out of the existing
// general feed and receipt mutations even after their finding expires.
func TestGeneralNoticesExcludeSecurity(t *testing.T) {
	ctx := t.Context()
	f := testsupport.NewSecurityInputs(t)
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: f.SQLitePath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	err = database.Transaction(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO notices(id,severity,title,body,effective_at,created_at,origin,audience)
			VALUES('alert','critical','Review','Restricted',$1,$1,'system','admin')`, f.Now().Add(-time.Minute).Format(noticeTime))
		if err != nil {
			return err
		}
		for _, query := range []string{"", "?includeDismissed=true"} {
			r := httptest.NewRequest("GET", "/api/v1/notices"+query, nil)
			h, err := listNotices(ctx, tx, r, f.Owner, f.Now())
			if err != nil {
				return err
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 || w.Body.String() != "[]\n" {
				t.Errorf("general notices %q = %d %q, want empty list", query, w.Code, w.Body.String())
			}
		}
		for _, action := range []string{"notice.read", "notice.dismiss"} {
			target := AuthorizationTarget{Action: action, Resource: auth.Resource{ID: "alert"}}
			_, err := saveNoticeReceipt(ctx, tx, f.Owner, target, f.Now())
			if p, ok := err.(Problem); !ok || p.Status != 404 {
				t.Errorf("%s on restricted notice = %v, want 404", action, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
