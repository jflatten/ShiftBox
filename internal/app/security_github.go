package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/identity"
)

// securityToken runs after the administrator's transaction commits. Each Git
// operation gets its own installation token, independent of member Git grants.
func (s *githubAppSetup) securityToken(ctx context.Context, repository string) (string, error) {
	canonical, ok := identity.CanonicalGitHubRepository(repository)
	if s == nil || !ok || !strings.HasPrefix(repository, "https://github.com/") ||
		(strings.ToLower(repository) != canonical && strings.ToLower(repository) != strings.TrimSuffix(canonical, ".git")) {
		return "", errGitHubAppProvider
	}
	fullName := strings.TrimSuffix(strings.TrimPrefix(canonical, "https://github.com/"), ".git")
	owner, name, _ := strings.Cut(fullName, "/")
	record, version, err := s.read(ctx, s.db)
	if err != nil || s.status(record).State != "ready" || record.InstallationID <= 0 || !strings.EqualFold(record.App.Owner.Login, owner) {
		return "", errGitHubAppProvider
	}
	jwt, err := githubAppJWT(*record.App, s.now())
	if err != nil {
		return "", errGitHubAppProvider
	}
	body, err := json.Marshal(struct {
		Repositories []string          `json:"repositories"`
		Permissions  map[string]string `json:"permissions"`
	}{[]string{name}, map[string]string{"contents": "read"}})
	if err != nil {
		return "", errGitHubAppProvider
	}
	endpoint := githubAppAPI + "/app/installations/" + strconv.FormatInt(record.InstallationID, 10) + "/access_tokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", errGitHubAppProvider
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	req.Header.Set("Authorization", "Bearer "+jwt)
	// Setup's client refuses redirects, including same-host redirects.
	res, err := s.client.Do(req)
	if err != nil {
		return "", errGitHubAppProvider
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		return "", errGitHubAppProvider
	}
	var grant struct {
		Token        string            `json:"token"`
		ExpiresAt    time.Time         `json:"expires_at"`
		Selection    string            `json:"repository_selection"`
		Permissions  map[string]string `json:"permissions"`
		Repositories []struct {
			FullName string `json:"full_name"`
		} `json:"repositories"`
	}
	const limit = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	defer clear(raw)
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &grant) != nil || grant.Token == "" || strings.ContainsAny(grant.Token, " \r\n\t\x00") ||
		grant.Selection != "selected" || len(grant.Repositories) != 1 || !strings.EqualFold(grant.Repositories[0].FullName, fullName) ||
		grant.Permissions["contents"] != "read" {
		return "", errGitHubAppProvider
	}
	// GitHub can include implicit read-only repository metadata.
	for permission, level := range grant.Permissions {
		if level != "read" || (permission != "metadata" && permission != "contents") {
			return "", errGitHubAppProvider
		}
	}
	// Revocation or replacement changes the encrypted setup record.
	_, current, err := s.read(ctx, s.db)
	if err != nil || current != version || !grant.ExpiresAt.After(s.now()) {
		return "", errGitHubAppProvider
	}
	return grant.Token, nil
}
