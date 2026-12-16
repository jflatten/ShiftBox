package web

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/security"
)

func reviewError(err error) error {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Problem{Status: 404, Code: "security.not_found", Title: "Finding unavailable"}
	case errors.Is(err, security.ErrConflict):
		return Problem{Status: 409, Code: "security.stale", Title: "The finding changed. Refresh and review before trying again."}
	case errors.Is(err, security.ErrInvalidReview):
		return Problem{Status: 400, Code: "security.invalid_review", Title: "Check the reviewer, note or resolution reason"}
	}
	return policyError(err)
}

func securityReview(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, f security.Filter, now time.Time) (http.Handler, error) {
	f.Finding = r.PathValue("id")
	if !ValidUUID(f.Finding) {
		return nil, invalidAuthorizationFields()
	}
	if r.Method == http.MethodPost {
		var edit security.ReviewEdit
		if err := DecodeJSON(nil, r, &edit, 16384); err != nil {
			return nil, err
		}
		if err := security.SaveReview(ctx, tx, p.User.ID, f.Finding, edit, now); err != nil {
			return nil, reviewError(err)
		}
	}
	page, err := security.ReadPage(ctx, tx, f, false, now)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return nil, reviewError(sql.ErrNoRows)
	}
	item := page.Items[0]
	item.Occurrences, item.Next, err = security.ReadEvidence(ctx, tx, f)
	if err != nil {
		return nil, err
	}
	detail, err := security.ReadInvestigation(ctx, tx, item)
	if err != nil {
		return nil, err
	}
	catalog := security.FindingCatalog(detail.Occurrences)
	detail.MetadataCatalog = &catalog
	detail.CanStop = detail.CanStop && auth.Authorize(p, "workspace.stop", auth.Resource{Type: "workspace", ID: item.WorkspaceID}, nil, now).Allowed
	return securityJSON(detail), nil
}
