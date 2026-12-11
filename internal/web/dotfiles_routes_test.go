package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
)

type dotfilesTestProvider struct {
	owner, repository string
	calls             int
	err               error
	version           int64
	afterCheck        func()
}

func (p *dotfilesTestProvider) AuthorizeProjectSource(_ context.Context, owner, repo string) (int64, error) {
	p.owner, p.repository = owner, repo
	p.calls++
	if p.afterCheck != nil {
		p.afterCheck()
	}
	return 1, p.err
}

func (p *dotfilesTestProvider) AuthorizationViewInTx(context.Context, *sql.Tx, string) (identity.GitHubAuthorizationView, error) {
	return identity.GitHubAuthorizationView{State: "connected", Version: p.version}, nil
}

// dotfilesFixture opens an active installation and creates two independent member sessions.
func dotfilesFixture(t *testing.T, origin string) (*sql.DB, time.Time, string, string) {
	t.Helper()
	now := time.Now().UTC()
	db, _, err := database.OpenBootstrap(t.Context(), filepath.Join(t.TempDir(), "dotfiles.db"), database.BootstrapSeed{
		ID: "00000000-0000-4000-8000-000000000001", Organization: "ShiftBox", Origin: origin, IDEPattern: "{workspace}.ide.test",
		PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("UPDATE installations SET state='active'"); err != nil {
		t.Fatal(err)
	}
	tokenFor := func(owner string) string {
		t.Helper()
		s, token, err := auth.NewSession(owner+"-session", owner, "normal", now, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		err = database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
				VALUES($1,$2,'member','active','local','setup','now','now',1)`, owner, owner+"@example.test"); err != nil {
				return err
			}
			return auth.NewStore(db).SaveSession(t.Context(), tx, s)
		})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	return db, now, tokenFor("owner"), tokenFor("other")
}

// TestDotfilesPreference validates personal settings through the signed-in HTTP
// boundary, including authorization loss while a provider is checking the URL.
func TestDotfilesPreference(t *testing.T) {
	const origin = "https://management.test"
	db, now, owner, other := dotfilesFixture(t, origin)

	github, bitbucket := &dotfilesTestProvider{version: 1}, &dotfilesTestProvider{version: 1}
	read, update := dotfilesPreferenceHandlers(db, origin, func() time.Time { return now }, func(bb bool) dotfilesRepositoryAccess {
		if bb {
			return bitbucket
		}
		return github
	})
	request := func(h AuthorizedHandler, token, requestOrigin, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(h.Route.Method, origin+"/api/v1/account/dotfiles", strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
			r.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		}
		r.Header.Set("Origin", requestOrigin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s(%s) = %d %s, want %d", h.Route.Method, body, w.Code, w.Body, want)
		}
		return strings.TrimSpace(w.Body.String())
	}
	const empty = `{"repositoryUrl":null}`
	const first = `{"repositoryUrl":"https://github.com/example/private.git"}`
	const second = `{"repositoryUrl":"https://bitbucket.org/team/public.git"}`
	request(read, "", origin, "", 401)
	request(update, owner, "https://other.test", first, 403)
	for _, bad := range []string{`{}`, `{"repositoryUrl":false}`, `{"repositoryUrl":null,"owner":"other"}`, `{"RepositoryUrl":null}`,
		`{"repositoryUrl":null,"repositoryUrl":null}`, `{"repositoryUrl":"https://token@github.com/example/private"}`,
		`{"repositoryUrl":"https://gitlab.com/example/private"}`, `{"repositoryUrl":"https://github.com/team/repo#"}`, `{"repositoryUrl":"https://bitbucket.org:443/team/repo"}`} {
		request(update, owner, origin, bad, 400)
	}
	if github.calls+bitbucket.calls != 0 {
		t.Fatalf("invalid requests contacted providers %d times, want zero", github.calls+bitbucket.calls)
	}
	if got := request(update, owner, origin, `{"repositoryUrl":"https://GitHub.com/Example/Private"}`, 200); got != first || github.owner != "owner" || github.repository != "https://github.com/example/private.git" {
		t.Fatalf("GitHub save = %s, authority %s/%s, want %s for owner", got, github.owner, github.repository, first)
	}
	if got := request(read, other, origin, "", 200); got != empty {
		t.Errorf("other user's preference = %s, want %s", got, empty)
	}
	for _, tt := range []struct {
		p    *dotfilesTestProvider
		body string
		err  error
		want int
	}{
		{github, first, identity.ErrGitHubReconnect, 409},
		{github, `{"repositoryUrl":"https://github.com/example/public"}`, identity.ErrGitHubReconnect, 409},
		{github, first, identity.ErrGitHubRepositoryDenied, 403},
		{github, first, errors.New("upstream credential details"), 502},
		{bitbucket, second, identity.ErrBitbucketReconnect, 409},
		{bitbucket, `{"repositoryUrl":"https://bitbucket.org/team/private"}`, identity.ErrBitbucketReconnect, 409},
		{bitbucket, second, identity.ErrBitbucketDisabled, 503},
		{bitbucket, second, identity.ErrBitbucketRepositoryDenied, 403},
	} {
		tt.p.err = tt.err
		raw := request(update, owner, origin, tt.body, tt.want)
		var problem Problem
		if err := json.Unmarshal([]byte(raw), &problem); err != nil || problem.Title == "" || strings.Contains(raw, "upstream credential details") {
			t.Errorf("provider error returned %s, want actionable public problem", raw)
		}
		tt.p.err = nil
		if got := request(read, owner, origin, "", 200); got != first {
			t.Fatalf("preference after rejected save = %s, want %s", got, first)
		}
	}
	bitbucket.version = 2
	request(update, owner, origin, second, 409)
	bitbucket.version = 1
	if got := request(update, owner, origin, second, 200); got != second || bitbucket.owner != "owner" {
		t.Errorf("replacement = %s for %s, want %s for owner", got, bitbucket.owner, second)
	}
	bitbucket.err = identity.ErrBitbucketDisabled
	beforeClear := github.calls + bitbucket.calls
	if got := request(update, owner, origin, empty, 200); got != empty || github.calls+bitbucket.calls != beforeClear {
		t.Errorf("clear = %s with %d provider calls, want %s with zero calls", got, github.calls+bitbucket.calls-beforeClear, empty)
	}
	if got := request(read, owner, origin, "", 200); got != empty {
		t.Errorf("cleared preference = %s, want %s", got, empty)
	}
	github.afterCheck = func() {
		if _, err := db.Exec("UPDATE sessions SET revoked_at=$1 WHERE id='owner-session'", now.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	request(update, owner, origin, first, 401)
	var saved sql.NullString
	if err := db.QueryRow("SELECT dotfiles_repository_url FROM users WHERE id='owner'").Scan(&saved); err != nil || saved.Valid {
		t.Errorf("revoked owner's preference = %v, %v, want NULL", saved, err)
	}
}
