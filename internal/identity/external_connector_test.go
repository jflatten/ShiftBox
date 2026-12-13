package identity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	api "github.com/dexidp/dex/api/v2"
	"google.golang.org/grpc"
)

type externalConnectorFixture struct {
	created *api.Connector
	fail    bool
}

func (f *externalConnectorFixture) CreateConnector(_ context.Context, request *api.CreateConnectorReq, _ ...grpc.CallOption) (*api.CreateConnectorResp, error) {
	f.created = request.Connector
	f.created.Config = append([]byte(nil), f.created.Config...)
	if f.fail {
		return nil, errors.New("private-fixture-secret")
	}
	return &api.CreateConnectorResp{}, nil
}

func (f *externalConnectorFixture) DeleteConnector(context.Context, *api.DeleteConnectorReq, ...grpc.CallOption) (*api.DeleteConnectorResp, error) {
	return &api.DeleteConnectorResp{}, nil
}

// TestExternalDexConnector checks the selected grant type, trusted upstream
// issuer, callback URL, and redaction when private Dex administration fails.
func TestExternalDexConnector(t *testing.T) {
	client := &externalConnectorFixture{}
	dex := ExternalConnectorAdmin{Client: client}
	const origin = "https://management.test"
	cfg := ExternalConnectorConfig{ID: "company", Issuer: "https://upstream.test", ClientID: "fixture", ClientSecret: "private-fixture-secret"}
	if err := dex.Create(t.Context(), "shiftbox-external-fixture", origin, cfg); err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(client.created.Config, &stored); err != nil {
		t.Fatal(err)
	}
	if client.created.Type != "oidc" || len(client.created.GrantTypes) != 1 || client.created.GrantTypes[0] != "authorization_code" ||
		stored["redirectURI"] != origin+"/dex/callback" || stored["issuer"] != cfg.Issuer || stored["clientID"] != cfg.ClientID {
		t.Fatal("the created Dex connector does not match the external authorization contract")
	}
	client.fail = true
	if err := dex.Create(t.Context(), "shiftbox-external-fixture", origin, cfg); !errors.Is(err, ErrExternalConnector) {
		t.Fatal("Dex administration failure was not returned as a redacted error")
	}
	cfg.ID = "local"
	if err := cfg.Validate(); err == nil {
		t.Fatal("external configuration accepted the local connector ID")
	}
}

// TestExternalDexProfiles checks the configuration Dex receives, including each
// provider's admission restriction and the exact callback registered by operators.
func TestExternalDexProfiles(t *testing.T) {
	const tenant = "d4d38b8d-3c05-49aa-932c-a643ef6910c5"
	const origin = "https://shiftbox.example"
	for _, tc := range []struct {
		kind, issuer, domain, tenant, dexType string
	}{
		{"google", "https://accounts.google.com", "Workspace.Example", "", "google"},
		{"microsoft", "https://login.microsoftonline.com/" + tenant + "/v2.0", "", tenant, "oidc"},
		{"oidc", "https://login.example/team", "", "", "oidc"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			client := &externalConnectorFixture{}
			cfg := ExternalConnectorConfig{ID: "company", Kind: tc.kind, Domain: tc.domain, TenantID: tc.tenant, Issuer: tc.issuer, ClientID: "fixture", ClientSecret: "fixture"}
			if err := (ExternalConnectorAdmin{Client: client}).Create(t.Context(), "shiftbox-external-test", origin, cfg); err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Issuer, RedirectURI, PKCEChallenge, UserNameKey, UserIDKey string
				Scopes, HostedDomains                                      []string
				InsecureSkipEmailVerified, InsecureSkipVerify              bool
			}
			if err := json.Unmarshal(client.created.Config, &doc); err != nil {
				t.Fatal(err)
			}
			if client.created.Type != tc.dexType || doc.RedirectURI != origin+"/dex/callback" || !slices.Equal(client.created.GrantTypes, []string{"authorization_code"}) || doc.UserIDKey != "" || doc.InsecureSkipEmailVerified || doc.InsecureSkipVerify {
				t.Fatalf("unexpected connector type, callback, grants or verification settings: %s, %+v", client.created.Type, doc)
			}
			if tc.kind == "google" {
				if !slices.Equal(doc.HostedDomains, []string{"workspace.example"}) || len(doc.Scopes) > 0 && !slices.Equal(doc.Scopes, []string{"profile", "email"}) {
					t.Errorf("Google profile = %+v, want one Workspace domain and profile/email", doc)
				}
				return
			}
			if doc.Issuer != tc.issuer || doc.PKCEChallenge != "S256" {
				t.Errorf("OIDC issuer and PKCE = %q, %q", doc.Issuer, doc.PKCEChallenge)
			}
			if tc.kind == "microsoft" && !slices.Equal(doc.Scopes, []string{"profile"}) {
				t.Errorf("Microsoft scopes = %v, want profile (Dex adds openid)", doc.Scopes)
			}
			if tc.kind == "oidc" && (doc.UserNameKey != "email" || len(doc.Scopes) > 0 && !slices.Equal(doc.Scopes, []string{"profile", "email"})) {
				t.Errorf("generic OIDC = %+v, want email display and email/profile", doc)
			}
		})
	}
}

// TestExternalDexProfileRestrictions rejects unbounded authorities and inputs
// that would silently weaken or redirect provider-specific eligibility checks.
func TestExternalDexProfileRestrictions(t *testing.T) {
	for _, tc := range []struct{ kind, issuer, domain, tenant string }{
		{"google", "https://accounts.google.com", "", ""},
		{"google", "https://accounts.google.com", "*.example.org", ""},
		{"google", "https://wrong.example", "example.org", ""},
		{"microsoft", "https://login.microsoftonline.com/common/v2.0", "", "common"},
		{"microsoft", "https://wrong.example", "", "d4d38b8d-3c05-49aa-932c-a643ef6910c5"},
		{"oidc", "http://issuer.example", "", ""},
		{"unsupported", "https://issuer.example", "", ""},
	} {
		cfg := ExternalConnectorConfig{ID: "company", Kind: tc.kind, Issuer: tc.issuer, Domain: tc.domain, TenantID: tc.tenant, ClientID: "fixture", ClientSecret: "fixture"}
		if err := cfg.Validate(); !errors.Is(err, ErrExternalConnector) {
			t.Errorf("Validate(%v) = %v, want invalid connector", tc, err)
		}
	}
}

// TestNormalizedProviderAuthorities derives fixed named issuers so the
// administrator only enters the Workspace domain or Entra tenant identifier.
func TestNormalizedProviderAuthorities(t *testing.T) {
	cfg := ExternalConnectorConfig{ID: "company", ClientID: "app", ClientSecret: "fixture", Kind: "microsoft", TenantID: "D4D38B8D-3C05-49AA-932C-A643EF6910C5"}
	normalized, err := cfg.Normalized()
	if err != nil || normalized.Issuer != "https://login.microsoftonline.com/d4d38b8d-3c05-49aa-932c-a643ef6910c5/v2.0" {
		t.Fatalf("Normalized(Microsoft) issuer = %q, %v", normalized.Issuer, err)
	}
	cfg.Kind, cfg.Domain, cfg.TenantID = "google", " Workspace.Example ", ""
	normalized, err = cfg.Normalized()
	if err != nil || normalized.Issuer != "https://accounts.google.com" || normalized.Domain != "workspace.example" {
		t.Fatalf("Normalized(Google) issuer = %q, domain = %q, %v", normalized.Issuer, normalized.Domain, err)
	}
	cfg.Kind, cfg.Domain, cfg.Issuer = "", "", "https://oidc.example/identity"
	normalized, err = cfg.Normalized()
	if err != nil || normalized.Kind != "oidc" || normalized.Issuer != cfg.Issuer {
		t.Fatalf("Normalized(legacy) kind = %q, issuer = %q, %v", normalized.Kind, normalized.Issuer, err)
	}
}

func (f *externalConnectorFixture) ListConnectors(context.Context, *api.ListConnectorReq, ...grpc.CallOption) (*api.ListConnectorResp, error) {
	if f.fail {
		return nil, errors.New("private-fixture-secret")
	}
	return &api.ListConnectorResp{Connectors: []*api.Connector{{Id: "local"}, {Id: "shiftbox-external-test", Config: []byte("private-fixture-secret")}}}, nil
}

// TestManagedConnectorInventory excludes local credentials and redacts Dex errors.
func TestManagedConnectorInventory(t *testing.T) {
	f := &externalConnectorFixture{}
	admin := ExternalConnectorAdmin{Client: f}
	ids, err := admin.ListIDs(t.Context())
	if err != nil || !slices.Equal(ids, []string{"shiftbox-external-test"}) {
		t.Fatal("unexpected managed IDs")
	}
	f.fail = true
	if _, err = admin.ListIDs(t.Context()); err != ErrExternalConnector {
		t.Fatal("expected sanitized inventory error")
	}
}
