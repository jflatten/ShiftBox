package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	api "github.com/dexidp/dex/api/v2"
	"google.golang.org/grpc"
)

// ErrExternalConnector hides upstream and Dex errors that can contain credentials.
var ErrExternalConnector = errors.New("external identity connector is unavailable")

var (
	connectorIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	tenantIDPattern    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	domainPattern      = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// ExternalConnectorConfig is the reviewed configuration for one upstream issuer.
type ExternalConnectorConfig struct {
	ID, Issuer, ClientID, ClientSecret string
	Kind, Domain, TenantID             string
	RootCAFile                         string
}

// Normalized validates one configuration and derives the authority for a named provider.
// Existing connectors omit Kind and use the generic OIDC profile.
func (c ExternalConnectorConfig) Normalized() (ExternalConnectorConfig, error) {
	if !connectorIDPattern.MatchString(c.ID) || c.ID == "local" || strings.TrimSpace(c.ClientID) == "" || strings.TrimSpace(c.ClientSecret) == "" {
		return ExternalConnectorConfig{}, ErrExternalConnector
	}
	if c.Kind == "" {
		c.Kind = "oidc"
	}
	var issuer string
	switch c.Kind {
	case "google":
		c.Domain = strings.ToLower(strings.TrimSpace(c.Domain))
		if len(c.Domain) > 253 || !domainPattern.MatchString(c.Domain) || c.TenantID != "" || c.RootCAFile != "" {
			return ExternalConnectorConfig{}, ErrExternalConnector
		}
		issuer = "https://accounts.google.com"
	case "microsoft":
		c.TenantID = strings.ToLower(strings.TrimSpace(c.TenantID))
		if !tenantIDPattern.MatchString(c.TenantID) || c.Domain != "" || c.RootCAFile != "" {
			return ExternalConnectorConfig{}, ErrExternalConnector
		}
		issuer = "https://login.microsoftonline.com/" + c.TenantID + "/v2.0"
	case "oidc":
		if !identityURL(c.Issuer) || c.Domain != "" || c.TenantID != "" || (c.RootCAFile != "" && !filepath.IsAbs(c.RootCAFile)) {
			return ExternalConnectorConfig{}, ErrExternalConnector
		}
		issuer = c.Issuer
	default:
		return ExternalConnectorConfig{}, ErrExternalConnector
	}
	if c.Issuer != "" && c.Issuer != issuer {
		return ExternalConnectorConfig{}, ErrExternalConnector
	}
	c.Issuer = issuer
	return c, nil
}

// Validate checks the configured authority, namespace and client credentials.
func (c ExternalConnectorConfig) Validate() error {
	_, err := c.Normalized()
	return err
}

// Discover verifies the upstream's discovery metadata and its HTTPS endpoints.
func (c ExternalConnectorConfig) Discover(ctx context.Context) error {
	c, err := c.Normalized()
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if _, err := NewOIDC(ctx, c.Issuer, c.ClientID, client, time.Now); err != nil {
		return ErrExternalConnector
	}
	return nil
}

// ExternalConnectorAdmin calls the managed Dex connector API over private mTLS.
type ExternalConnectorAdmin struct {
	Client ExternalConnectorAPI
}

// ExternalConnectorAPI is the connector subset of the private Dex API.
type ExternalConnectorAPI interface {
	CreateConnector(context.Context, *api.CreateConnectorReq, ...grpc.CallOption) (*api.CreateConnectorResp, error)
	DeleteConnector(context.Context, *api.DeleteConnectorReq, ...grpc.CallOption) (*api.DeleteConnectorResp, error)
}

// Create stages a new Dex connector ID. ShiftBox only uses it after activation.
func (a ExternalConnectorAdmin) Create(ctx context.Context, dexID, origin string, cfg ExternalConnectorConfig) error {
	cfg, err := cfg.Normalized()
	if err != nil || a.Client == nil || !connectorIDPattern.MatchString(dexID) || !strings.HasPrefix(dexID, "shiftbox-external-") ||
		!identityURL(origin) {
		return ErrExternalConnector
	}
	connectorType, name := "oidc", "Organization"
	document := map[string]any{"clientID": cfg.ClientID, "clientSecret": cfg.ClientSecret, "redirectURI": origin + "/dex/callback"}
	if cfg.Kind == "google" {
		// The native connector checks Google's signed hd claim and returns its stable sub.
		connectorType, name = "google", "Google"
		document["hostedDomains"] = []string{cfg.Domain}
	} else {
		document["issuer"] = cfg.Issuer
		document["pkceChallenge"] = "S256"
		if cfg.Kind == "microsoft" {
			// Dex adds openid. Requesting email would exclude Entra guests without one.
			name = "Microsoft"
			document["scopes"] = []string{"profile"}
		} else {
			document["userNameKey"] = "email"
			if cfg.RootCAFile != "" {
				document["rootCAs"] = []string{cfg.RootCAFile}
			}
		}
	}
	payload, err := json.Marshal(document)
	if err != nil {
		return ErrExternalConnector
	}
	defer clear(payload)
	result, err := a.Client.CreateConnector(ctx, &api.CreateConnectorReq{Connector: &api.Connector{
		Id: dexID, Type: connectorType, Name: name, Config: payload, GrantTypes: []string{"authorization_code"},
	}})
	if err != nil || result == nil || result.AlreadyExists {
		return ErrExternalConnector
	}
	return nil
}

// Delete retires a staged Dex connector. Absence is an idempotent success.
func (a ExternalConnectorAdmin) Delete(ctx context.Context, dexID string) error {
	if a.Client == nil || !strings.HasPrefix(dexID, "shiftbox-external-") {
		return ErrExternalConnector
	}
	result, err := a.Client.DeleteConnector(ctx, &api.DeleteConnectorReq{Id: dexID})
	if err != nil || result == nil {
		return ErrExternalConnector
	}
	return nil
}

// ListIDs limits reconciliation to the connectors created by ShiftBox.
func (a ExternalConnectorAdmin) ListIDs(ctx context.Context) ([]string, error) {
	client, ok := a.Client.(interface {
		ListConnectors(context.Context, *api.ListConnectorReq, ...grpc.CallOption) (*api.ListConnectorResp, error)
	})
	if !ok {
		return nil, ErrExternalConnector
	}
	response, err := client.ListConnectors(ctx, &api.ListConnectorReq{})
	if err != nil || response == nil {
		return nil, ErrExternalConnector
	}
	var ids []string
	for _, c := range response.GetConnectors() {
		if strings.HasPrefix(c.GetId(), "shiftbox-external-") {
			ids = append(ids, c.GetId())
		}
	}
	return ids, nil
}
