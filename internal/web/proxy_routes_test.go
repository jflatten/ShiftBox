package web

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testutil/linkedsession"
)

// TestLinkedProxyDeadline closes IDE and preview authority at the session deadline for the external session only.
func TestLinkedProxyDeadline(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	resource := auth.Resource{Type: "workspace", OwnerID: f.User, Eligible: true}
	err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		for _, tc := range []struct {
			s    auth.Session
			want time.Time
		}{{f.Local, f.Local.ExpiresAt}, {f.External, f.External.ExpiresAt}} {
			grant := proxy.OriginAuthority{SessionID: tc.s.ID, UserID: f.User, Permission: "workspace.connect_owner", CookieExpiresAt: tc.s.ExpiresAt}
			due, err := authorizeService(ctx, tx, grant, resource, f.Now)
			if err != nil || !due.Equal(tc.want) {
				t.Errorf("authorizeService(%s) = %v, %v, want %v", tc.s.ID, due, err, tc.want)
			}
			if _, err := authorizeService(ctx, tx, grant, resource, tc.want); !errors.Is(err, proxy.ErrOriginGrant) {
				t.Errorf("authorizeService(%s, deadline) = %v, want denial", tc.s.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
