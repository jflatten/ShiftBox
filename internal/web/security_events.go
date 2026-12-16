package web

import (
	"fmt"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

// Only send a change token. Reconnecting clients fetch an authorized snapshot.
func securityEvents(h AuthorizedHandler, registry *proxy.Registry, p auth.Principal) (http.Handler, error) {
	if registry == nil {
		return nil, Problem{Status: 503, Code: "security.unavailable", Title: "Live updates unavailable"}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorize := func() (proxy.Scope, error) { return authorizeManagementStream(r, h.DB, h.Now(), h.Resolve) }
		scope := proxy.Scope{UserID: p.User.ID, SessionID: p.Session.ID}
		control := http.NewResponseController(w)
		ctx, release, err := registerEventStream(r.Context(), control, registry, scope, authorize)
		if err != nil {
			WriteProblem(w, RequestID(r.Context()), err)
			return
		}
		defer release()
		// Allow net/http to finish the final chunk after revocation cancels writes.
		defer control.SetWriteDeadline(time.Time{})
		setEventStreamHeaders(w)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		var previous string
		for {
			var last, total, revision, reviews int64
			var health string
			if err = h.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(cursor),0),COUNT(*),(SELECT COUNT(*) FROM security_reviews),(SELECT revision FROM security_settings WHERE singleton=1),(SELECT COALESCE(MAX(last_received_at),'') FROM security_coverage) FROM security_occurrences`).Scan(&last, &total, &reviews, &revision, &health); err != nil {
				return
			}
			current, err := authorize()
			if err != nil || current != scope {
				return
			}
			token := fmt.Sprintf("%d-%d-%d-%d-%s", last, total, reviews, revision, health)
			chunk := ": heartbeat\n\n"
			if previous != token {
				chunk = fmt.Sprintf("id: %s\nevent: change\ndata: {\"cursor\":%q}\n\n", token, token)
				previous = token
			}
			if writeEventChunk(ctx, control, w, chunk) != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}), nil
}
