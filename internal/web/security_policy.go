package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/security"
)

type SecurityRepository interface {
	List(context.Context) ([]security.Selection, error)
	Read(context.Context, security.Selection) ([]byte, error)
}
type SecurityRepositoryFactory func(security.Repository) SecurityRepository

func policyError(err error) error {
	var rule *security.RuleError
	switch {
	case errors.Is(err, security.ErrConflict):
		return Problem{Status: 409, Code: "security.stale", Title: "Reload the saved policy before continuing"}
	case errors.Is(err, security.ErrPolicyForbidden):
		return Problem{Status: 403, Code: "security.forbidden", Title: "Administrator access required"}
	case errors.As(err, &rule):
		return Problem{Status: 400, Code: "security.invalid_rule", Title: "Check the " + rule.Section + " rules", Fields: map[string]string{"ruleId": rule.RuleID, "reason": rule.Code}}
	case errors.Is(err, security.ErrInvalidPolicy), errors.Is(err, security.ErrSnapshot), errors.Is(err, security.ErrRepository):
		return invalidAuthorizationFields()
	}
	return err
}

func securityPolicy(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, h AuthorizedHandler) (http.Handler, error) {
	id := r.PathValue("id")
	if strings.Contains(h.Route.Path, "/projects/") && !ValidUUID(id) {
		return nil, invalidAuthorizationFields()
	}
	if r.Method == "GET" {
		policy, err := security.ReadPolicy(ctx, tx, id)
		return securityJSON(policy), policyError(err)
	}
	// Missing fields are never interpreted as a request to clear an override.
	var body struct {
		Revision int64           `json:"revision"`
		Mode     json.RawMessage `json:"mode"`
		Pin      json.RawMessage `json:"snapshotId"`
	}
	if err := DecodeJSON(nil, r, &body, 4096); err != nil {
		return nil, err
	}
	edit := security.PolicyEdit{Revision: body.Revision}
	if body.Revision < 1 || json.Unmarshal(body.Mode, &edit.Mode) != nil || json.Unmarshal(body.Pin, &edit.SnapshotID) != nil {
		return nil, invalidAuthorizationFields()
	}
	saved, err := security.SavePolicy(ctx, tx, p.User.ID, id, edit, h.Now())
	if err != nil {
		return nil, policyError(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guest.NotifySecurity(h.DB)
		securityJSON(saved).ServeHTTP(w, r)
	}), nil
}

type reviewRequest struct {
	security.Selection
	Revision int64  `json:"revision"`
	Project  string `json:"projectId"`
}

// Cached pins remain usable for review and rollback when Git is unavailable.
func securityRulesets(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, h AuthorizedHandler, e *security.Exporter, factories []SecurityRepositoryFactory) (http.Handler, error) {
	inspect := h.Route.OperationID == "inspectSecurityRuleset"
	var input reviewRequest
	tree := r.URL.Query().Get("commit")
	if tree != "" && !(security.Selection{Commit: tree}).Valid() {
		return nil, invalidAuthorizationFields()
	}
	repo, rev, method, err := e.ReadRepository(ctx, tx)
	if err != nil {
		return nil, policyError(err)
	}
	if r.Method == "POST" {
		if err := DecodeJSON(nil, r, &input, 1<<20); err != nil {
			return nil, err
		}
		if input.Revision != rev {
			return nil, policyError(security.ErrConflict)
		}
		if repo.URL == "" || !input.Selection.Valid() || input.Project != "" && !ValidUUID(input.Project) {
			return nil, invalidAuthorizationFields()
		}
		var id string
		err := tx.QueryRowContext(ctx, "SELECT id FROM security_snapshots WHERE repository=$1 AND commit_id=$2 AND falco_path=$3 AND prempti_path=$4", repo.URL, input.Commit, input.FalcoPaths, input.PremptiPaths).Scan(&id)
		if err == nil {
			snap, err := security.LoadSnapshot(ctx, tx, repo.URL, id)
			if err != nil {
				return nil, policyError(err)
			}
			if inspect {
				rows, err := security.InspectManifest(snap.Manifest)
				return securityJSON(map[string]any{"rules": rows}), policyError(err)
			}
			return reviewedRules(ctx, tx, h, p, input, snap)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items := []security.Selection{}
		files := []string{}
		var snap security.Snapshot
		var inspected []security.InspectedRule
		var remoteErr error
		if repo.URL != "" {
			if method == "bitbucket" {
				if e == nil || e.BitbucketToken == nil {
					remoteErr = security.ErrRepository
				} else {
					repo.Token, remoteErr = e.BitbucketToken(r.Context(), p.User.ID, repo.URL)
				}
			} else if method == "github_app" {
				if e == nil || e.GitHubToken == nil {
					remoteErr = security.ErrRepository
				} else {
					repo.Token, remoteErr = e.GitHubToken(r.Context(), repo.URL)
				}
			}
			if remoteErr == nil {
				var remote SecurityRepository = repo
				if len(factories) > 0 {
					remote = factories[0](repo)
				}
				if r.Method == "GET" {
					if tree == "" {
						items, remoteErr = remote.List(r.Context())
					} else if lister, ok := remote.(interface {
						Files(context.Context, string) ([]string, error)
					}); ok {
						files, remoteErr = lister.Files(r.Context(), tree)
					} else {
						remoteErr = security.ErrRepository
					}
				} else if inspect {
					reader, ok := remote.(interface {
						Inspect(context.Context, security.Selection) ([]security.InspectedRule, error)
					})
					if !ok {
						remoteErr = security.ErrRepository
					} else {
						inspected, remoteErr = reader.Inspect(r.Context(), input.Selection)
					}
				} else {
					var data []byte
					data, remoteErr = remote.Read(r.Context(), input.Selection)
					if remoteErr == nil {
						snap, remoteErr = security.ValidateSnapshot(repo.URL, input.Selection, data)
					}
				}
			}
		}
		// Repeat the full session, CSRF and role checks after network I/O.
		fresh := h
		fresh.Apply = func(ctx context.Context, tx *sql.Tx, _ *http.Request, current auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			if current.User.ID != p.User.ID {
				return nil, policyError(security.ErrPolicyForbidden)
			}
			var same bool
			if err := tx.QueryRowContext(ctx, "SELECT revision=$1 AND COALESCE(repository,'')=$2 FROM security_settings WHERE singleton=1", rev, repo.URL).Scan(&same); err != nil {
				return nil, err
			}
			if !same {
				return nil, policyError(security.ErrConflict)
			}
			if r.Method == "GET" {
				return securityCatalog(ctx, tx, repo.URL, items, files, remoteErr != nil)
			}
			if remoteErr != nil {
				var invalid *security.RuleError
				if errors.As(remoteErr, &invalid) || errors.Is(remoteErr, security.ErrSnapshot) {
					return nil, policyError(remoteErr)
				}
				return nil, Problem{Status: 503, Code: "security.git_unavailable", Title: "Check repository access and the selected commit", Retryable: true}
			}
			if inspect {
				return securityJSON(map[string]any{"rules": inspected}), nil
			}
			pin, err := security.CacheSnapshot(ctx, tx, rev, snap)
			if err != nil {
				return nil, policyError(err)
			}
			return reviewedRules(ctx, tx, h, current, input, pin)
		}
		fresh.ServeHTTP(w, r)
	}), nil
}

func policyImpact(ctx context.Context, tx *sql.Tx, project string) (int, []string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(r.name,'Unknown profile'),COUNT(*),COUNT(c.workspace_id)
 FROM workspaces w LEFT JOIN template_revisions t ON t.template_id=w.template_id AND t.revision=w.template_revision
 LEFT JOIN resource_profiles r ON r.id=t.resource_profile_id
 LEFT JOIN security_coverage c ON c.workspace_id=w.id AND c.generation=w.generation AND c.source='falco' AND c.engine_version='0.45.2' AND c.catalog_version='1'
 WHERE w.desired_state<>'deleted' AND ($1='' OR w.template_id=$1) GROUP BY r.name ORDER BY r.name`, project)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	total := 0
	missing := []string{}
	for rows.Next() {
		var name string
		var count, covered int
		if err := rows.Scan(&name, &count, &covered); err != nil {
			return 0, nil, err
		}
		total += count
		if covered < count {
			missing = append(missing, name)
		}
	}
	return total, missing, rows.Err()
}

func reviewedRules(ctx context.Context, tx *sql.Tx, h AuthorizedHandler, p auth.Principal, input reviewRequest, snap security.Snapshot) (http.Handler, error) {
	if _, err := security.ReadPolicy(ctx, tx, input.Project); err != nil {
		return nil, policyError(err)
	}
	count, incompatible, err := policyImpact(ctx, tx, input.Project)
	if err != nil {
		return nil, err
	}
	_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: h.Now(), ActorType: "user", ActorID: p.User.ID, Action: "security.configure", ResourceType: "security_snapshot", ResourceID: snap.ID, Outcome: "allowed", ReasonCode: "rules_validated"})
	catalog := security.RuleCatalog(snap.Manifest, snap.Commit)
	// Native documents remain in the delivery snapshot. Administrators review the
	// validated index without rendering conditions or untrusted output templates.
	details := security.RuleDescriptions(snap.Manifest)
	snap.Manifest.Falco[0].Native = nil
	snap.Manifest.Prempti[0].Native = nil
	return securityJSON(map[string]any{"ruleDetails": details, "metadataCatalog": catalog, "snapshot": snap, "affected": count, "incompatible": incompatible, "actions": []string{"deny", "ask"}}), err
}

func securityCatalog(ctx context.Context, tx *sql.Tx, repo string, items []security.Selection, files []string, offline bool) (http.Handler, error) {
	_, incompatible, err := policyImpact(ctx, tx, "")
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,label,commit_id,falco_path,prempti_path FROM security_snapshots WHERE repository=$1 ORDER BY validated_at,id`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pins := []map[string]any{}
	for rows.Next() {
		var id, label, commit string
		var falco, prempti security.Paths
		if err := rows.Scan(&id, &label, &commit, &falco, &prempti); err != nil {
			return nil, err
		}
		pin := map[string]any{"id": id, "label": label, "commit": commit}
		if len(falco) > 0 {
			pin["falcoPaths"], pin["premptiPaths"] = falco, prempti
		}
		pins = append(pins, pin)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	projects := []map[string]string{}
	rows, err = tx.QueryContext(ctx, "SELECT id,name FROM project_templates WHERE state='active' ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		projects = append(projects, map[string]string{"id": id, "name": name})
	}
	if items == nil {
		items = []security.Selection{}
	}
	return securityJSON(map[string]any{"metadataCatalog": security.RuleCatalog(security.Manifest{}, ""), "items": items, "files": files, "snapshots": pins, "projects": projects, "incompatible": incompatible, "offline": offline, "actions": []string{"deny", "ask"}}), rows.Err()
}
