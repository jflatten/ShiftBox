package web

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/template"
)

type dotfilesRepositoryAccess interface {
	AuthorizeProjectSource(context.Context, string, string) (int64, error)
	AuthorizationViewInTx(context.Context, *sql.Tx, string) (identity.GitHubAuthorizationView, error)
}

// DotfilesPreferenceHandlers manages the signed-in developer's future workspace
// choice. Provider availability only affects saving a nonempty choice.
func DotfilesPreferenceHandlers(db *sql.DB, origin string, now func() time.Time, github *identity.GitHub, bitbucket *identity.Bitbucket) (AuthorizedHandler, AuthorizedHandler) {
	return dotfilesPreferenceHandlers(db, origin, now, func(bb bool) dotfilesRepositoryAccess {
		if bb {
			if bitbucket == nil {
				return nil
			}
			return bitbucket
		}
		if active := github.Active(); active != nil {
			return active
		}
		return nil
	})
}

func dotfilesPreferenceHandlers(db *sql.DB, origin string, now func() time.Time, sourceFor func(bool) dotfilesRepositoryAccess) (AuthorizedHandler, AuthorizedHandler) {
	read := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodGet, Path: "/account/dotfiles", OperationID: "getDotfilesPreference", Action: "git.manage"},
		Resolve: func(_ context.Context, _ *sql.Tx, _ *http.Request, actor auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: "git.manage", Resource: auth.Resource{Type: "user", ID: actor.User.ID}}, nil
		},
		Apply: func(ctx context.Context, tx *sql.Tx, _ *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			var repository *string
			if err := tx.QueryRowContext(ctx, "SELECT dotfiles_repository_url FROM users WHERE id=$1", actor.User.ID).Scan(&repository); err != nil {
				return nil, err
			}
			return dotfilesResponse(repository), nil
		},
	}
	update := read
	update.Route.Method, update.Route.OperationID = http.MethodPut, "updateDotfilesPreference"
	update.Apply = func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
		var fields map[string]*string
		err := jsonv2.UnmarshalRead(http.MaxBytesReader(nil, r.Body, 4096), &fields)
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			return nil, Problem{Status: 413, Code: "request.too_large", Title: "Request is too large"}
		}
		input, ok := fields["repositoryUrl"]
		if err != nil || !ok || len(fields) != 1 {
			return nil, Problem{Status: 400, Code: "request.invalid_body", Title: "Provide a dotfiles repository URL or clear the field"}
		}
		if input == nil {
			return saveDotfilesPreference(ctx, tx, actor.User.ID, nil)
		}
		canonical, bb := template.BitbucketRepository(*input)
		if !bb {
			canonical, ok = identity.CanonicalGitHubRepository(*input)
			if !ok || strings.ContainsAny(*input, "#%") {
				return nil, Problem{Status: 400, Code: "git.invalid_repository", Title: "Enter a GitHub.com or Bitbucket Cloud HTTPS repository URL without credentials"}
			}
		}
		source := sourceFor(bb)
		if source == nil {
			if bb {
				return nil, BitbucketProblem(identity.ErrBitbucketDisabled)
			}
			return nil, gitNotConfigured()
		}
		// Commit the initial authority check before provider I/O, which may
		// need its own database transaction for a token refresh.
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			version, err := source.AuthorizeProjectSource(r.Context(), actor.User.ID, canonical)
			if err != nil {
				WriteProblem(w, RequestID(r.Context()), dotfilesAccessProblem(err, bb))
				return
			}
			checked := update
			checked.Apply = func(ctx context.Context, tx *sql.Tx, _ *http.Request, current auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
				if current.User.ID != actor.User.ID {
					return nil, Problem{Status: 403, Code: "auth.forbidden", Title: "This action is not permitted"}
				}
				if sourceFor(bb) != source {
					return nil, Problem{Status: 409, Code: "git.reconnect_required", Title: "Reconnect your Git account and save again"}
				}
				view, err := source.AuthorizationViewInTx(ctx, tx, current.User.ID)
				if err != nil {
					return nil, dotfilesAccessProblem(err, bb)
				}
				if version < 1 || view.Version != version || view.State != "connected" {
					return nil, Problem{Status: 409, Code: "git.reconnect_required", Title: "Reconnect your Git account and save again"}
				}
				return saveDotfilesPreference(ctx, tx, current.User.ID, &canonical)
			}
			checked.ServeHTTP(w, r)
		}), nil
	}
	return read, update
}

func dotfilesAccessProblem(err error, bitbucket bool) error {
	if bitbucket {
		return BitbucketProblem(err)
	}
	switch {
	case errors.Is(err, identity.ErrGitHubRepositoryDenied):
		return Problem{Status: 403, Code: "git.repository_denied", Title: "Check the repository URL and your GitHub App access"}
	case errors.Is(err, identity.ErrGitHubReconnect):
		return gitProblem(err)
	default:
		return Problem{Status: 502, Code: "git.validation_unavailable", Title: "Could not check GitHub repository access. Try again.", Retryable: true}
	}
}

func saveDotfilesPreference(ctx context.Context, tx *sql.Tx, owner string, repository *string) (http.Handler, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE users SET dotfiles_repository_url=$1 WHERE id=$2", repository, owner); err != nil {
		return nil, err
	}
	return dotfilesResponse(repository), nil
}

func dotfilesResponse(repository *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Repository *string `json:"repositoryUrl"`
		}{repository})
	})
}
