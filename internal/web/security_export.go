package web

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/jflatten/ShiftBox/internal/security"
)

func exportProblem(err error) error {
	if errors.Is(err, security.ErrConflict) {
		return Problem{Status: 409, Code: "security.stale", Title: "Reload the latest export settings"}
	}
	if errors.Is(err, security.ErrExport) {
		return Problem{Status: 400, Code: "security.invalid_export", Title: "Check the destination, credentials, filters and limits"}
	}
	return err
}

func securityExport(ctx context.Context, tx *sql.Tx, r *http.Request, operation, actor string, e *security.Exporter) (http.Handler, error) {
	empty := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if r.Method != "GET" {
		var c security.ExportConfig
		if err := DecodeJSON(nil, r, &c, 256<<10); err != nil {
			return nil, err
		}
		switch operation {
		case "testSecurityExport":
			// The authorized handler commits before opening a network connection.
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := e.Test(r.Context(), c); err != nil {
					WriteProblem(w, RequestID(r.Context()), exportProblem(err))
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}), nil
		case "retrySecurityExport":
			return empty, exportProblem(e.Retry(ctx, tx, c.Revision))
		case "updateSecurityExport":
			err := e.Save(ctx, tx, actor, c)
			var review *security.ExportReview
			if errors.As(err, &review) {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusConflict)
					securityJSON(review).ServeHTTP(w, r)
				}), nil
			}
			if err != nil {
				return nil, exportProblem(err)
			}
		}
	}
	s, err := security.ReadExport(ctx, tx)
	return securityJSON(s), err
}
