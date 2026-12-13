package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/web"
)

type externalProfile struct {
	ActiveRevision int64  `json:"revision,omitempty"`
	Kind           string `json:"kind"`
	Label          string `json:"label"`
	Issuer         string `json:"issuer"`
	Domain         string `json:"domain"`
	TenantID       string `json:"tenantId"`
	ClientID       string `json:"clientId"`
	HasSecret      bool   `json:"hasSecret"`
	TestStatus     string `json:"testStatus"`
	TestAccount    string `json:"testAccount"`
}

type providerDraft struct {
	externalProfile
	Revision                int64 `json:"-"`
	secretID, dexID, testID string
}

type draftAttempt struct {
	id, session, actor, account  string
	connector                    identity.ConnectorIdentity
	revision                     int64
	expires                      time.Time
	processing, finished, passed bool
}

func (s *externalConfiguration) loadDraft(ctx context.Context, tx *sql.Tx) (*providerDraft, error) {
	var d providerDraft
	err := tx.QueryRowContext(ctx, `SELECT revision,kind,label,issuer,domain,tenant_id,client_id,secret_id,dex_id,test_id,test_status,test_account
 FROM external_draft WHERE installation_id=$1`, s.installation).Scan(&d.Revision, &d.Kind, &d.Label, &d.Issuer, &d.Domain, &d.TenantID, &d.ClientID, &d.secretID, &d.dexID, &d.testID, &d.TestStatus, &d.TestAccount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	d.HasSecret = d.secretID != ""
	return &d, err
}

func (s *externalConfiguration) read(ctx context.Context, tx *sql.Tx, p auth.Principal) (http.Handler, error) {
	var response struct {
		Generation  int64            `json:"generation"`
		Revision    int64            `json:"revision"`
		CallbackURL string           `json:"callbackUrl"`
		CanVerify   bool             `json:"canVerify"`
		Active      *externalProfile `json:"active,omitempty"`
		Draft       *providerDraft   `json:"draft,omitempty"`
	}
	response.CallbackURL = s.origin + "/dex/callback"
	response.CanVerify = p.Session.AuthMethod == "local" && p.User.CredentialMode == "local" && p.Session.Mode == "normal" && p.InstallationState == "active"
	var current externalProfile
	if err := tx.QueryRowContext(ctx, "SELECT config_generation FROM installations WHERE id=$1", s.installation).Scan(&response.Generation); err != nil {
		return nil, err
	}
	err := tx.QueryRowContext(ctx, "SELECT kind,label,issuer,domain,tenant_id,client_id,revision FROM external_connector WHERE installation_id=$1", s.installation).Scan(&current.Kind, &current.Label, &current.Issuer, &current.Domain, &current.TenantID, &current.ClientID, &current.ActiveRevision)
	if err == nil {
		current.TestStatus = "active"
		current.HasSecret = true
		response.Active = &current
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	response.Draft, err = s.loadDraft(ctx, tx)
	if err != nil {
		return nil, err
	}
	if response.Draft != nil {
		response.Revision = response.Draft.Revision
	}
	return localMFAResponse(response), nil
}

func (s *externalConfiguration) secretContext() cryptostore.Context {
	return cryptostore.Context{KeyVersion: 1, RecordType: "external_provider", Scope: "installation", OwnerID: s.installation, RecordID: "external_provider:" + s.installation, Name: "client_secret"}
}

func (s *externalConfiguration) save(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal) (http.Handler, error) {
	revision, err := web.RequireVersion(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		Kind           string `json:"kind"`
		Label          string `json:"label"`
		Issuer         string `json:"issuer"`
		Domain         string `json:"domain"`
		TenantID       string `json:"tenantId"`
		ClientID       string `json:"clientId"`
		ClientSecret   string `json:"clientSecret"`
		Retain         bool   `json:"retainSecret"`
		LegacyInterval int64  `json:"authorizationIntervalSeconds"` // Accepted from older clients only.
	}
	if err := web.DecodeJSON(nil, r, &in, 16384); err != nil {
		return nil, err
	}
	old, err := s.loadDraft(ctx, tx)
	if err != nil {
		return nil, err
	}
	if (old == nil && revision != 0) || (old != nil && revision != old.Revision) {
		return nil, staleExternalConfig()
	}
	label := strings.TrimSpace(in.Label)
	switch in.Kind {
	case "google":
		label = "Google"
	case "microsoft":
		label = "Microsoft"
	case "oidc":
	default:
		return nil, invalidExternalConfig()
	}
	if label == "" || len(label) > 128 {
		return nil, invalidExternalConfig()
	}
	cfg := identity.ExternalConnectorConfig{ID: "draft", Kind: in.Kind, Issuer: strings.TrimSpace(in.Issuer), ClientID: strings.TrimSpace(in.ClientID), Domain: in.Domain, TenantID: in.TenantID, ClientSecret: in.ClientSecret}
	if in.Retain {
		if old == nil || in.ClientSecret != "" {
			return nil, invalidExternalConfig()
		}
		cfg.ClientSecret, err = s.secret(ctx, tx, old.secretID)
		if err != nil {
			return nil, err
		}
	}
	cfg, err = cfg.Normalized()
	if err != nil {
		return nil, invalidExternalConfig()
	}
	if in.Retain && (cfg.Issuer != old.Issuer || cfg.ClientID != old.ClientID || cfg.Kind != old.Kind) {
		return nil, web.Problem{Status: 400, Code: "auth.new_secret_required", Title: "Enter the client secret for this registration"}
	}
	binding := s.secretContext()
	if !in.Retain {
		protected, err := s.cipher.Seal(binding, []byte(cfg.ClientSecret))
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(protected)
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO protected_values(id,value_json) VALUES($1,$2)
 ON CONFLICT(id) DO UPDATE SET value_json=excluded.value_json`, binding.RecordID, string(encoded)); err != nil {
			return nil, err
		}
	}
	// Retain the existing non-null column for database compatibility.
	lifetime, err := managementSessionLifetime(ctx, tx, s.installation)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO external_draft(installation_id,revision,kind,label,issuer,domain,tenant_id,client_id,secret_id,interval_seconds)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(installation_id) DO UPDATE SET revision=excluded.revision,kind=excluded.kind,label=excluded.label,
 issuer=excluded.issuer,domain=excluded.domain,tenant_id=excluded.tenant_id,client_id=excluded.client_id,
 secret_id=excluded.secret_id,interval_seconds=excluded.interval_seconds,dex_id='',test_id='',test_status='untested',test_account='',tested_at=''`,
		s.installation, revision+1, cfg.Kind, label, cfg.Issuer, cfg.Domain, cfg.TenantID, cfg.ClientID, binding.RecordID, int64(lifetime/time.Second))
	if err != nil {
		return nil, err
	}
	var retired string
	if old != nil {
		retired = old.dexID
	}
	return s.saved(ctx, tx, p, "external_draft_saved", retired)
}

func (s *externalConfiguration) secret(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	var encoded string
	if err := tx.QueryRowContext(ctx, "SELECT value_json FROM protected_values WHERE id=$1", id).Scan(&encoded); err != nil {
		return "", err
	}
	var value cryptostore.Value
	if json.Unmarshal([]byte(encoded), &value) != nil {
		return "", externalConfigUnavailable()
	}
	raw, err := s.cipher.Open(s.secretContext(), value)
	defer clear(raw)
	if err != nil {
		return "", externalConfigUnavailable()
	}
	return string(raw), nil
}

// Commit the new test ID before contacting Dex. A slow or failed retest
// immediately invalidates any earlier pass without affecting live sign-in.
func (s *externalConfiguration) test(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal) (http.Handler, error) {
	revision, err := web.RequireVersion(r)
	if err != nil {
		return nil, err
	}
	d, err := s.loadDraft(ctx, tx)
	if err != nil {
		return nil, err
	}
	if d == nil || d.Revision != revision {
		return nil, staleExternalConfig()
	}
	secret, err := s.secret(ctx, tx, d.secretID)
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	connector := identity.ConnectorIdentity{ID: "draft", Issuer: d.Issuer, Kind: d.Kind, DexID: "shiftbox-external-" + uuid.NewString()}
	cfg := identity.ExternalConnectorConfig{ID: connector.ID, Kind: d.Kind, Issuer: d.Issuer, ClientID: d.ClientID, ClientSecret: secret, Domain: d.Domain, TenantID: d.TenantID}
	_, err = tx.ExecContext(ctx, "UPDATE external_draft SET test_status='testing',test_account='',tested_at='',dex_id=$1,test_id=$2 WHERE installation_id=$3", connector.DexID, id, s.installation)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		s.retireConnector(ctx, d.dexID)
		err := s.discover(ctx, cfg)
		if err == nil {
			err = s.dex.Create(ctx, connector.DexID, s.origin, cfg)
		}
		if err != nil {
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer stop()
			_, _ = s.db.ExecContext(cleanup, "UPDATE external_draft SET test_status='failed',dex_id='' WHERE installation_id=$1 AND test_id=$2", s.installation, id)
			s.retireConnector(cleanup, connector.DexID)
			web.WriteProblem(w, web.RequestID(ctx), externalConfigUnavailable())
			return
		}
		s.staging.Lock()
		defer s.staging.Unlock()
		var current string
		if err := s.db.QueryRowContext(ctx, "SELECT test_id FROM external_draft WHERE installation_id=$1", s.installation).Scan(&current); err != nil || current != id {
			s.retireConnector(ctx, connector.DexID)
			web.WriteProblem(w, web.RequestID(ctx), staleExternalConfig())
			return
		}
		location, expires := s.login.external.begin(w, connector, "test-"+id, "")
		s.mu.Lock()
		s.pending = &draftAttempt{id: id, connector: connector, session: p.Session.ID, actor: p.User.ID, revision: revision, expires: expires}
		s.mu.Unlock()
		localMFAResponse(map[string]string{"authorizationUrl": location}).ServeHTTP(w, r)
	}), nil
}

// Only the original local browser can finalize the observed upstream identity.
func (s *externalConfiguration) complete(ctx context.Context, tx *sql.Tx, p auth.Principal) (http.Handler, error) {
	s.mu.Lock()
	a := s.pending
	if a == nil || !a.finished || a.actor != p.User.ID || a.session != p.Session.ID || !s.now().Before(a.expires) {
		s.mu.Unlock()
		return nil, web.Problem{Status: 409, Code: "auth.test_expired", Title: "Start a new sign-in test from the original local session"}
	}
	result := *a
	s.mu.Unlock()
	status := "failed"
	if result.passed {
		status = "passed"
	}
	update, err := tx.ExecContext(ctx, `UPDATE external_draft SET test_status=$1,test_account=$2,tested_at=$3
 WHERE installation_id=$4 AND revision=$5 AND test_id=$6 AND dex_id=$7 AND test_status='testing'`,
		status, result.account, s.now().UTC().Format(time.RFC3339Nano), s.installation, result.revision, result.id, result.connector.DexID)
	if err != nil {
		return nil, err
	}
	count, err := update.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, staleExternalConfig()
	}
	return s.saved(ctx, tx, p, "external_test_"+status, "")
}
