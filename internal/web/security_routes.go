package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/template"
)

func SecurityHandlers(db *sql.DB, origin string, now func() time.Time, registry *proxy.Registry, exporter *security.Exporter, factories ...SecurityRepositoryFactory) []AuthorizedHandler {
	var handlers []AuthorizedHandler
	for _, route := range ManagementRoutes() {
		if !strings.HasPrefix(route.Path, "/admin/security/") && route.OperationID != "getWorkspaceSecurity" {
			continue
		}
		h := AuthorizedHandler{DB: db, Origin: origin, Now: now, Route: route}
		exportRoute := strings.HasPrefix(route.Path, "/admin/security/export")
		if exportRoute && route.Method != "GET" {
			h.Lock = exporter.Lock
		}
		h.Resolve = func(ctx context.Context, tx *sql.Tx, r *http.Request, _ auth.Principal) (AuthorizationTarget, error) {
			target := AuthorizationTarget{Action: route.Action}
			if route.Action == "workspace.security_owner" {
				id := r.PathValue("workspaceId")
				if !ValidUUID(id) {
					return target, invalidAuthorizationFields()
				}
				target.Resource = auth.Resource{Type: "workspace", ID: id}
				err := tx.QueryRowContext(ctx, "SELECT owner_user_id FROM workspaces WHERE id=$1", id).Scan(&target.Resource.OwnerID)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return target, err
				}
			}
			return target, nil
		}
		h.Apply = func(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, target AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			if exportRoute {
				return securityExport(ctx, tx, r, route.OperationID, p.User.ID, exporter)
			}
			if route.OperationID == "securityEvents" {
				return securityEvents(h, registry, p)
			}
			if route.Path == "/admin/security/settings" {
				return securitySettings(ctx, tx, r, p, now(), exporter)
			}
			if strings.HasPrefix(route.Path, "/admin/security/policy/") {
				return securityPolicy(ctx, tx, r, p, h)
			}
			if strings.HasPrefix(route.Path, "/admin/security/rulesets") {
				return securityRulesets(ctx, tx, r, p, h, exporter, factories)
			}
			q, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				return nil, invalidAuthorizationFields()
			}
			f, err := security.ParseFilter(q)
			if err != nil {
				return nil, invalidAuthorizationFields()
			}
			switch route.OperationID {
			case "getWorkspaceSecurity":
				if f.Workspace != "" || f.Project != "" || f.Health != "" || f.Rollout != "" || q.Has("state") {
					return nil, invalidAuthorizationFields()
				}
				f.Workspace = target.Resource.ID
				workspaces, err := security.ReadHealth(ctx, tx, f, now())
				if err != nil {
					return nil, err
				}
				if len(workspaces) == 0 {
					return nil, Problem{Status: 404, Code: "workspace.not_found", Title: "Workspace not found"}
				}
				row := workspaces[0]
				// Policy definitions and rule diagnostics belong to the admin view.
				row.AgentRuleScope = nil
				items, next, err := security.ReadEvidence(ctx, tx, f)
				if err != nil {
					return nil, err
				}
				return securityJSON(map[string]any{"coverage": row, "gaps": row.Gaps, "mode": row.Mode, "occurrences": items, "nextCursor": next}), nil
			case "listSecurityWorkspaces":
				items, err := security.ReadHealth(ctx, tx, f, now())
				return securityJSON(map[string]any{"items": items}), err
			case "getSecurityFinding", "reviewSecurityFinding":
				return securityReview(ctx, tx, r, p, f, now())
			default:
				page, err := security.ReadPage(ctx, tx, f, route.OperationID == "getSecurityOverview", now())
				return securityJSON(page), err
			}
		}
		handlers = append(handlers, h)
	}
	return handlers
}

func securityJSON(value any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	})
}

type historySettings struct {
	BitbucketConfigured  bool    `json:"bitbucketConfigured"`
	Repository           *string `json:"repository"`
	RepositoryAuth       string  `json:"repositoryAuth"`
	CredentialConfigured bool    `json:"credentialConfigured"`
	Credential           string  `json:"repositoryCredential,omitempty"`
	GitHubAvailable      bool    `json:"githubAppAvailable"`
	Revision             int64   `json:"revision"`
	Days                 int     `json:"historyDays"`
	Critical             *bool   `json:"criticalNotices"`
}

func securitySettings(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, now time.Time, exporter *security.Exporter) (http.Handler, error) {
	var settings historySettings
	if r.Method == "PUT" {
		if err := DecodeJSON(nil, r, &settings, 16384); err != nil {
			return nil, err
		}
		if settings.Revision < 1 || settings.Days < 1 || settings.Days > 3652058 || settings.Critical == nil {
			return nil, invalidAuthorizationFields()
		}
		var exceeds bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM security_export_settings WHERE max_age_seconds>$1)", int64(settings.Days)*86400).Scan(&exceeds); err != nil {
			return nil, err
		}
		if exceeds {
			return nil, Problem{Status: 400, Code: "security.history_short", Title: "History must cover the maximum pending age"}
		}
		enabled := 0
		if *settings.Critical {
			enabled = 1
		}
		result, err := tx.ExecContext(ctx, "UPDATE security_settings SET history_days=$1,critical_notices=$2,revision=revision+1 WHERE singleton=1 AND revision=$3", settings.Days, enabled, settings.Revision)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n != 1 {
			return nil, Problem{Status: 409, Code: "security.stale", Title: "Reload the latest settings before saving"}
		}
		if settings.Repository != nil {
			if settings.RepositoryAuth == "bitbucket" {
				if _, ok := template.BitbucketRepository(*settings.Repository); !ok {
					return nil, invalidAuthorizationFields()
				}
			}
			if err := exporter.SaveRepository(ctx, tx, *settings.Repository, settings.RepositoryAuth, settings.Credential); err != nil {
				return nil, policyError(err)
			}
		} else if settings.Credential != "" || settings.RepositoryAuth != "" {
			return nil, invalidAuthorizationFields()
		}
		if _, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now, ActorType: "user", ActorID: p.User.ID, Action: "security.configure", ResourceType: "installation", ResourceID: p.InstallationID, Outcome: "allowed", ReasonCode: "administrator_policy"}); err != nil {
			return nil, err
		}
	}
	settings = historySettings{GitHubAvailable: exporter != nil && exporter.GitHubToken != nil}
	err := tx.QueryRowContext(ctx, "SELECT revision,history_days,critical_notices,COALESCE(repository,''),repository_auth,credential_id IS NOT NULL FROM security_settings WHERE singleton=1").Scan(&settings.Revision, &settings.Days, &settings.Critical, &settings.Repository, &settings.RepositoryAuth, &settings.CredentialConfigured)
	if err == nil && exporter != nil && exporter.BitbucketConfigured != nil {
		settings.BitbucketConfigured, err = exporter.BitbucketConfigured(ctx, tx)
	}
	return securityJSON(settings), err
}
