package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

type connectorAdmin interface {
	Create(context.Context, string, string, identity.ExternalConnectorConfig) error
	Delete(context.Context, string) error
}

type externalConfiguration struct {
	staging      sync.Mutex
	db           *sql.DB
	origin       string
	registry     *proxy.Registry
	dex          connectorAdmin
	discover     func(context.Context, identity.ExternalConnectorConfig) error
	now          func() time.Time
	mu           sync.Mutex
	pending      *draftAttempt
	installation string
	login        *SetupLogin
	cipher       *cryptostore.Store
	lifetime     context.Context
}

// CurrentExternalConnector reads the one connector authorized to start a flow.
func CurrentExternalConnector(ctx context.Context, db *sql.DB) (identity.ConnectorIdentity, error) {
	var connector identity.ConnectorIdentity
	err := db.QueryRowContext(ctx, `SELECT c.issuer,c.connector_id,c.dex_id,c.kind FROM external_connector c
		JOIN installations i ON c.installation_id=i.id WHERE i.singleton=1 AND i.state IN ('active','blocked')`).
		Scan(&connector.Issuer, &connector.ID, &connector.DexID, &connector.Kind)
	return connector, err
}

// ExternalConfigurationHandler keeps the old route behind its original permission
// while directing legacy clients through the mandatory verification workflow.
func ExternalConfigurationHandler(db *sql.DB, origin string, registry *proxy.Registry, dex identity.ExternalConnectorAdmin, now func() time.Time) web.AuthorizedHandler {
	return (&externalConfiguration{db: db, origin: origin, now: now}).handler()
}

func (s *externalConfiguration) handler() web.AuthorizedHandler {
	return web.AuthorizedHandler{DB: s.db, Origin: s.origin, Now: s.now,
		Route: web.ManagementRoute{Method: "PUT", Path: "/admin/identity/external", OperationID: "configureExternalIdentity", Action: "infrastructure.manage"},
		Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (web.AuthorizationTarget, error) {
			return web.AuthorizationTarget{Action: "infrastructure.manage"}, nil
		},
		Apply: func(context.Context, *sql.Tx, *http.Request, auth.Principal, web.AuthorizationTarget, auth.Decision) (http.Handler, error) {
			return nil, web.Problem{Status: 409, Code: "auth.test_required", Title: "Save and test a provider in Settings, then verify with your local administrator account"}
		}}
}

// RegisterExternalIdentity shares the managed broker and the administrator's
// browser verification flow with the settings handlers.
func (services ManagementServices) RegisterExternalIdentity(ctx context.Context, state *ControllerState, login *SetupLogin, registry *proxy.Registry, dex identity.ExternalConnectorAdmin) {
	s := &externalConfiguration{db: state.DB, installation: state.Installation.InstallationID, origin: state.Installation.Settings.ManagementOrigin,
		login: login, registry: registry, dex: dex, now: time.Now, cipher: state.cipher, lifetime: ctx,
		discover: func(ctx context.Context, cfg identity.ExternalConnectorConfig) error { return cfg.Discover(ctx) }}
	login.external.drafts = s
	if dex.Client != nil {
		go s.reconcileLoop(ctx)
	}
	for id, h := range s.handlers() {
		services.Handlers[id] = h
	}
}

func (s *externalConfiguration) handlers() map[string]web.AuthorizedHandler {
	handlers := map[string]web.AuthorizedHandler{"configureExternalIdentity": s.handler()}
	for _, route := range web.ManagementRoutes() {
		if route.OperationID != "linkExternalIdentity" && route.Path != "/admin/identity/external" && !strings.HasPrefix(route.Path, "/admin/identity/external/") {
			continue
		}
		if route.OperationID == "configureExternalIdentity" {
			continue
		}
		h := web.AuthorizedHandler{DB: s.db, Origin: s.origin, Now: s.now, Route: route,
			Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (web.AuthorizationTarget, error) {
				return web.AuthorizationTarget{Action: route.Action}, nil
			},
			Apply: func(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, _ web.AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
				switch route.OperationID {
				case "linkExternalIdentity":
					return s.linkIdentity(ctx, tx, r, p)
				case "getExternalIdentity":
					return s.read(ctx, tx, p)
				case "saveExternalDraft":
					return s.save(ctx, tx, r, p)
				}
				if p.Session.AuthMethod != "local" || p.User.CredentialMode != "local" || p.Session.Mode != "normal" || p.InstallationState != "active" {
					return nil, web.Problem{Status: 403, Code: "auth.local_required", Title: "Sign in as a local administrator to continue"}
				}
				switch route.OperationID {
				case "beginExternalTest":
					return s.test(ctx, tx, r, p)
				case "completeExternalTest":
					return s.complete(ctx, tx, p)
				case "verifyExternalAction":
					return s.login.localMFA.beginAction(ctx, tx, r, p)
				case "activateExternalIdentity", "disableExternalIdentity":
					return s.change(ctx, tx, r, p, route.OperationID == "disableExternalIdentity")
				}
				return nil, invalidExternalConfig()
			}}
		if route.Method != "GET" {
			h.Lookup = web.SerializedMembershipPrincipal(s.db)
		}
		handlers[route.OperationID] = h
	}
	return handlers
}

func (s *externalConfiguration) change(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, disable bool) (http.Handler, error) {
	generation, err := web.RequireVersion(r)
	if err != nil {
		return nil, err
	}
	var input struct {
		Revision int64  `json:"revision"`
		ChangeID string `json:"changeId"`
	}
	if err := web.DecodeJSON(nil, r, &input, 4096); err != nil {
		return nil, err
	}
	activation := config.Activation{ExpectedGeneration: generation, ActorID: p.User.ID, ActivatedAt: s.now()}
	settings, err := currentIdentitySettings(ctx, tx, &activation)
	if err != nil {
		return nil, err
	}
	var active identity.ConnectorIdentity
	var revision int64
	err = tx.QueryRowContext(ctx, "SELECT kind,issuer,connector_id,dex_id,revision FROM external_connector WHERE installation_id=$1", s.installation).Scan(&active.Kind, &active.Issuer, &active.ID, &active.DexID, &revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var draft *providerDraft
	operation, reason := "activate", "external_connector_configured"
	if disable {
		if active.ID == "" || revision != input.Revision {
			return nil, staleExternalConfig()
		}
		operation, reason = "disable", "external_connector_disabled"
	} else {
		draft, err = s.loadDraft(ctx, tx)
		if err != nil {
			return nil, err
		}
		if draft == nil || draft.Revision != input.Revision || draft.TestStatus != "passed" || draft.dexID == "" {
			return nil, web.Problem{Status: 409, Code: "auth.test_required", Title: "Test this saved draft before activation"}
		}
		if inventory, ok := s.dex.(connectorInventory); ok {
			probe, cancel := context.WithTimeout(ctx, 3*time.Second)
			ids, listErr := inventory.ListIDs(probe)
			cancel()
			if listErr != nil {
				return nil, externalConfigUnavailable()
			}
			if !slices.Contains(ids, draft.dexID) {
				return nil, web.Problem{Status: 409, Code: "auth.test_required", Title: "Test the saved draft again before activation"}
			}
		}
	}
	ok, err := auth.HasLocalAdministrator(ctx, tx, "")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, web.Problem{Status: 409, Code: "user.last_administrator", Title: "Keep an active local administrator"}
	}
	action := localAction{Operation: operation, Generation: generation, Revision: input.Revision}
	if err := s.login.localMFA.requireAction(ctx, tx, p, input.ChangeID, action); err != nil {
		return nil, err
	}

	if _, err = config.RecordInstallationSettings(ctx, tx, activation, settings); err != nil {
		return nil, err
	}
	affected := map[string]bool{}
	if active.ID != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM external_connector WHERE installation_id=$1", s.installation); err != nil {
			return nil, err
		}
		if err := revokeExternalConfigurationSessions(ctx, tx, s.now(), affected); err != nil {
			return nil, err
		}
	}
	if !disable {
		namespace := active.ID
		if active.Kind != draft.Kind || active.Issuer != draft.Issuer {
			namespace = uuid.NewString()
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id,kind,label,domain,tenant_id,client_id,revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, s.installation, draft.Issuer, namespace, draft.dexID, draft.Kind, draft.Label, draft.Domain, draft.TenantID, draft.ClientID, draft.Revision)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE external_draft SET dex_id='',test_status='untested',test_account='',test_id='',tested_at='' WHERE installation_id=$1", s.installation); err != nil {
			return nil, err
		}

	}
	after, err := s.saved(ctx, tx, p, reason, active.DexID)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var revoked []string
		for id := range affected {
			revoked = append(revoked, id)
		}
		if err := closeRevokedLocalSessions(s.lifetime, s.registry, revoked); err != nil {
			slog.Warn("Retrying revoked session closure")
		}
		after.ServeHTTP(w, r)
	}), nil
}

func (s *externalConfiguration) saved(ctx context.Context, tx *sql.Tx, p auth.Principal, reason, retire string) (http.Handler, error) {
	_, err := audit.Append(ctx, tx, audit.Event{OccurredAt: s.now(), ActorType: "user", ActorID: p.User.ID, Action: "infrastructure.manage", ResourceType: "installation", ResourceID: s.installation, Outcome: "allowed", ReasonCode: reason})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.retireConnector(r.Context(), retire)
		w.WriteHeader(http.StatusNoContent)
	}), nil
}

func currentIdentitySettings(ctx context.Context, tx *sql.Tx, activation *config.Activation) (config.InstallationSettings, error) {
	var generation int64
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT i.id,i.config_generation,a.settings_json FROM installations i
		JOIN activated_configurations a ON a.installation_id=i.id AND a.generation=i.config_generation AND a.retired_at IS NULL
		WHERE i.singleton=1 AND i.state='active'`).Scan(&activation.InstallationID, &generation, &raw)
	if err != nil {
		return config.InstallationSettings{}, err
	}
	if generation != activation.ExpectedGeneration {
		return config.InstallationSettings{}, staleExternalConfig()
	}
	var settings config.InstallationSettings
	err = json.Unmarshal([]byte(raw), &settings)
	return settings, err
}

func revokeExternalConfigurationSessions(ctx context.Context, tx *sql.Tx, now time.Time, affected map[string]bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM sessions WHERE auth_method='external' AND revoked_at IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		affected[id] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=$1,revocation_reason='external_connector_changed'
		WHERE revoked_at IS NULL AND auth_method='external'`, stamp); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE origin_grants SET revoked_at=$1
		WHERE revoked_at IS NULL AND session_id IN (SELECT id FROM sessions WHERE auth_method='external')`, stamp)
	return err
}

func (s *externalConfiguration) retireConnector(ctx context.Context, id string) {
	if id == "" {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.deleteUnused(cleanup, id); err != nil {
		slog.WarnContext(cleanup, "Unable to remove an inactive Dex connector")
	}
}

func staleExternalConfig() web.Problem {
	return web.Problem{Status: 412, Code: "request.version_mismatch", Title: "Refresh configuration before saving changes"}
}

func invalidExternalConfig() web.Problem {
	return web.Problem{Status: 400, Code: "auth.invalid_external_configuration", Title: "Provide a valid HTTPS issuer, connector and client credentials"}
}

func externalConfigUnavailable() web.Problem {
	return web.Problem{Status: 503, Code: "auth.external_unavailable", Title: "External identity configuration could not be completed"}
}

type connectorInventory interface {
	ListIDs(context.Context) ([]string, error)
}

// Concrete IDs are generated once and cannot be reused. A failed commit
// response is ambiguous, so always check both durable pointers before deletion.
func (s *externalConfiguration) deleteUnused(ctx context.Context, id string) error {
	if !strings.HasPrefix(id, "shiftbox-external-") {
		return nil
	}
	var used bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM external_connector WHERE dex_id=$1
 UNION ALL SELECT 1 FROM external_draft WHERE dex_id=$1)`, id).Scan(&used)
	if err != nil || used {
		return err
	}
	return s.dex.Delete(ctx, id)
}

// Reconcile also runs after a restore. A missing staged credential cannot
// inherit a passed test from an earlier copy of the application database.
func (s *externalConfiguration) reconcile(ctx context.Context) error {
	inventory, ok := s.dex.(connectorInventory)
	if !ok {
		return identity.ErrExternalConnector
	}
	var staged string
	err := s.db.QueryRowContext(ctx, "SELECT dex_id FROM external_draft WHERE installation_id=$1 AND test_status='passed'", s.installation).Scan(&staged)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ids, err := inventory.ListIDs(ctx)
	if err != nil {
		return err
	}
	if staged != "" && !slices.Contains(ids, staged) {
		if _, err := s.db.ExecContext(ctx, `UPDATE external_draft SET dex_id='',test_id='',test_status='untested',tested_at='',test_account=''
 WHERE installation_id=$1 AND dex_id=$2 AND test_status='passed'`, s.installation, staged); err != nil {
			return err
		}
	}
	var failures error
	for _, id := range ids {
		if err := s.deleteUnused(ctx, id); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

func (s *externalConfiguration) reconcileLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := s.reconcile(probe)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Will retry external connector reconciliation")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}
