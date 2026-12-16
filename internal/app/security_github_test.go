package app

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
)

// TestSecurityGitHubToken checks the installation exchange without a user grant,
// including provider scope inflation and a registration change during the request.
func TestSecurityGitHubToken(t *testing.T) {
	state, _, _, _, now := newGitHubSetupFixture(t)
	if _, err := state.ConfigureGitHubAppSetup(t.Context(), nil, func() time.Time { return now }); err != nil {
		t.Fatal(err)
	}
	setup := state.githubAppSetup
	const repo = "https://github.com/Sample-Org/Rules.git"
	reject := func(url string) {
		t.Helper()
		if token, err := setup.securityToken(t.Context(), url); token != "" || err == nil || strings.Contains(err.Error(), "fixture-token") {
			t.Fatal("unexpected credential or unsafe provider error")
		}
	}
	calls := 0
	status := http.StatusCreated
	const valid = `{"token":"fixture-token","repository_selection":"selected","permissions":{"contents":"read","metadata":"read"},"repositories":[{"full_name":"Sample-Org/Rules"}],"expires_at":"`
	response := valid + now.Add(time.Hour).Format(time.RFC3339) + `"}`
	revoke := false
	setup.client.Transport = githubSetupFixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://api.github.com/app/installations/123/access_tokens" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
			t.Fatal("unexpected installation token exchange")
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, map[string]any{"repositories": []any{"rules"}, "permissions": map[string]any{"contents": "read"}}) {
			t.Fatal("expected one repository with only contents read")
		}
		if revoke {
			if _, err := state.DB.Exec("DELETE FROM protected_values WHERE id=$1", setup.binding().RecordID); err != nil {
				t.Fatal(err)
			}
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://redirect.invalid/"}}, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	reject(repo)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	record := githubAppRecord{InstallationID: 123, RepositorySelection: "all", App: &githubAppRegistration{ClientID: "fixture", Owner: githubAppOwner{Login: "sample-org"}, PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}}
	if err := database.Transaction(t.Context(), state.DB, func(tx *sql.Tx) error {
		_, err := setup.write(t.Context(), tx, "", record)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"https://github.com/other/rules", "http://github.com/sample-org/rules", "https://github.com.evil.example/sample-org/rules", "https://github.com/sample-org/rules?q=1", "https://github.com/sample-org/%72ules"} {
		reject(url)
	}
	if calls != 0 {
		t.Fatal("sent JWT for unavailable app or invalid repository")
	}
	if token, err := setup.securityToken(t.Context(), repo); err != nil || token != "fixture-token" {
		t.Fatal("valid installation token rejected")
	}
	original := response
	for _, change := range [][2]string{{"selected", "all"}, {"read", "write"}, {"Rules", "Other"}, {`"metadata"`, `"issues"`}, {`"full_name":`, `"full_name":"unexpected/extra"},{"full_name":`}, {now.Add(time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)}} {
		response = strings.Replace(original, change[0], change[1], 1)
		reject(repo)
	}
	response = original
	status = http.StatusTemporaryRedirect
	reject(repo)
	status = http.StatusCreated
	revoke = true
	reject(repo)
}
