package contract_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/app"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"go.yaml.in/yaml/v2"
)

// TestExternalIdentityAPIContract verifies the public projection, operator permissions,
// version preconditions and secret visibility in the interface used by browser clients.
func TestExternalIdentityAPIContract(t *testing.T) {
	type schema struct {
		Ref        string `yaml:"$ref"`
		Properties map[string]struct {
			WriteOnly bool `yaml:"writeOnly"`
		} `yaml:"properties"`
	}
	type operation struct {
		ID         string `yaml:"operationId"`
		Parameters []schema
		Responses  map[string]struct {
			Content map[string]struct{ Schema schema }
		}
		Security []map[string][]string
		Servers  []struct{ URL string }
	}
	type methods struct{ Get, Put, Post operation }
	var doc struct {
		Paths      map[string]methods
		Components struct{ Schemas map[string]schema }
	}
	raw, err := os.ReadFile("../../specs/001-shiftbox-mvp/contracts/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	routes := make(map[string]web.ManagementRoute)
	for _, route := range web.ManagementRoutes() {
		routes[route.OperationID] = route
	}
	for _, tc := range []struct {
		method, path, id string
		version          bool
	}{
		{"get", "/admin/identity/external", "getExternalIdentity", false},
		{"put", "/admin/identity/external/draft", "saveExternalDraft", true},
		{"post", "/admin/identity/external/test", "beginExternalTest", true},
		{"post", "/admin/identity/external/test/complete", "completeExternalTest", false},
		{"post", "/admin/identity/external/verify", "verifyExternalAction", false},
		{"post", "/admin/identity/external/activate", "activateExternalIdentity", true},
	} {
		methods := doc.Paths[tc.path]
		op := map[string]operation{"get": methods.Get, "post": methods.Post, "put": methods.Put}[tc.method]
		route := routes[tc.id]
		if op.ID != tc.id || route.Action != "infrastructure.manage" || route.Path != tc.path || route.Method != strings.ToUpper(tc.method) {
			t.Errorf("contract for %s %s = %q, %+v; want %s with infrastructure.manage", tc.method, tc.path, op.ID, route, tc.id)
		}
		params := map[string]bool{}
		for _, p := range op.Parameters {
			params[strings.TrimPrefix(p.Ref, "#/components/parameters/")] = true
		}
		if params["CSRFToken"] != (tc.method != "get") || params["IfMatch"] != tc.version {
			t.Errorf("parameters for %s = %v, want mutation CSRF and version=%t", tc.id, params, tc.version)
		}
	}
	public := doc.Paths["/auth/options"].Get
	pubSchema := public.Responses["200"].Content["application/json"].Schema
	if pubSchema.Ref != "" {
		pubSchema = doc.Components.Schemas[strings.TrimPrefix(pubSchema.Ref, "#/components/schemas/")]
	}
	_, hasLabel := pubSchema.Properties["label"]
	if len(public.Servers) != 1 || public.Servers[0].URL != "/" || public.Security == nil || len(public.Security) != 0 || !hasLabel || len(pubSchema.Properties) != 1 {
		t.Error("public sign-in options must be anonymous at /auth/options and expose only label")
	}
	for _, name := range []string{"ExternalIdentitySettings", "ExternalIdentityProfile"} {
		fields := doc.Components.Schemas[name].Properties
		if len(fields) == 0 {
			t.Errorf("missing projection %s", name)
			continue
		}
		for _, secret := range []string{"clientSecret", "secretId", "dexId", "testId", "changeId"} {
			if _, ok := fields[secret]; ok {
				t.Errorf("%s discloses %s", name, secret)
			}
		}
	}
	if !doc.Components.Schemas["ExternalDraftInput"].Properties["clientSecret"].WriteOnly {
		t.Error("draft clientSecret must be write-only")
	}
}

// TestExternalIdentityLegacyWrite verifies authorization still precedes the transition
// error and a legacy request cannot activate, disable, or advance the live configuration.
func TestExternalIdentityLegacyWrite(t *testing.T) {
	const origin = "https://management.test"
	db, err := database.Open(t.Context(), database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "state.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(t.Context(), db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	token := strings.Repeat("A", 43)
	seedWorkspaceLaunch(t, db, uuid.NewString(), token, now)
	handler := app.ExternalConfigurationHandler(db, origin, &proxy.Registry{}, identity.ExternalConnectorAdmin{}, func() time.Time { return now })
	send := func(csrf bool, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, origin+"/api/v1/admin/identity/external", strings.NewReader(`{"enabled":false,"authorizationIntervalSeconds":60}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", `"0"`)
		req.Header.Set("Origin", origin)
		if csrf {
			req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		}
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("legacy configuration response = %d (%s), want %d", rec.Code, rec.Body, want)
		}
	}
	send(true, http.StatusForbidden)
	if _, err := db.Exec("UPDATE users SET role='administrator' WHERE id='member'"); err != nil {
		t.Fatal(err)
	}
	send(false, http.StatusForbidden)
	send(true, http.StatusConflict)
	var generation int64
	if err := db.QueryRow("SELECT config_generation FROM installations").Scan(&generation); err != nil || generation != 0 {
		t.Errorf("legacy configuration generation=%d, %v; want unchanged generation 0", generation, err)
	}
}
