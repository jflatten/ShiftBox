package identity

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
)

const bbOrigin = "https://management.test"
const bbRepo = "https://bitbucket.org/example/private.git"

// TestBitbucketOwnerLifecycle exercises actual persisted consent, rotation and
// retry after an outage, followed by a disconnect that survives a delayed callback.
func TestBitbucketOwnerLifecycle(t *testing.T) {
	g, db, clock := gitHubBrowserFixture(t)
	ctx := t.Context()
	b := NewBitbucket(db, g.service.store.key, "00000000-0000-4000-8000-000000000001", bbOrigin, func() time.Time { return clock })
	change := func(fn func(*sql.Tx) error) {
		t.Helper()
		if err := database.Transaction(ctx, db, fn); err != nil {
			t.Fatal(err)
		}
	}
	change(func(tx *sql.Tx) error { return b.SaveSettings(ctx, tx, "consumer", "private-secret") })
	start := func() string {
		t.Helper()
		var s BitbucketAuthorizationStart
		change(func(tx *sql.Tx) (err error) { s, err = b.Begin(ctx, tx, "owner"); return err })
		u, err := url.Parse(s.URL)
		if err != nil || u.Host != "bitbucket.org" || u.Query().Get("client_id") != "consumer" || u.Query().Get("redirect_uri") != bbOrigin+BitbucketCallbackPath {
			t.Fatalf("unexpected authorization URL %v", u)
		}
		return u.Query().Get("state")
	}
	state := start()
	outage := false
	access := "first-token"
	refreshCalls := 0
	b.client.Transport = githubRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.Path {
		case "bitbucket.org/site/oauth2/access_token":
			id, secret, _ := r.BasicAuth()
			if id != "consumer" || secret != "private-secret" || r.ParseForm() != nil {
				t.Fatal("wrong consumer authentication")
			}
			if r.PostForm.Get("grant_type") == "refresh_token" {
				refreshCalls++
				if outage {
					resp := githubResponse("{}")
					resp.StatusCode = 503
					return resp, nil
				}
				if r.PostForm.Get("refresh_token") != "first-token-refresh" {
					t.Fatal("wrong rotating refresh token")
				}
				access = "second-token"
			}
			return githubResponse(`{"token_type":"bearer","scope":"repository:write","expires_in":3600,"access_token":"` + access + `","refresh_token":"` + access + `-refresh"}`), nil
		case "api.bitbucket.org/2.0/repositories/example/private":
			if r.Header.Get("Authorization") != "Bearer "+access {
				t.Fatalf("incorrect owner credential for repository")
			}
			return githubResponse(`{"full_name":"example/private"}`), nil
		default:
			t.Fatalf("unexpected upstream %s", r.URL.Path)
			return nil, nil
		}
	})
	if err := b.Complete(ctx, state, "one-use-code"); err != nil {
		t.Fatal(err)
	}
	if err := b.Complete(ctx, state, "one-use-code"); !errors.Is(err, ErrBitbucketState) {
		t.Fatalf("replayed code = %v, want state denial", err)
	}
	if got, err := b.AccessToken(ctx, "owner", bbRepo); err != nil || got != access {
		t.Fatalf("initial owner token present=%t, err=%v", got == access, err)
	}
	// The administrator may retry a save whose success response was lost.
	change(func(tx *sql.Tx) error { return b.SaveSettings(ctx, tx, "consumer", "private-secret") })
	if _, err := b.AccessToken(ctx, "owner", bbRepo); err != nil {
		t.Fatalf("owner access after idempotent registration save = %v, want success", err)
	}
	clock = clock.Add(2 * time.Hour)
	outage = true
	if _, err := b.AccessToken(ctx, "owner", bbRepo); !errors.Is(err, ErrBitbucketUnavailable) {
		t.Fatalf("temporary outage = %v, want retry", err)
	}
	outage = false
	restarted := NewBitbucket(db, g.service.store.key, b.installation, bbOrigin, b.now)
	restarted.client.Transport = b.client.Transport
	_, version, err := restarted.RepositoryToken(ctx, "owner", bbRepo)
	if err != nil || refreshCalls != 2 || access != "second-token" {
		t.Fatalf("restart renewal: calls=%d, err=%v", refreshCalls, err)
	}
	pending := start()
	change(func(tx *sql.Tx) error { return b.Disconnect(ctx, tx, "owner") })
	if err := b.CheckAuthorizationVersion(ctx, "owner", version); !errors.Is(err, ErrBitbucketReconnect) {
		t.Fatalf("revoked version = %v, want reconnect", err)
	}
	if err := b.Complete(ctx, pending, "late-code"); !errors.Is(err, ErrBitbucketState) {
		t.Fatalf("late callback = %v, want state denial", err)
	}
	state = start()
	change(func(tx *sql.Tx) error { return b.Disable(ctx, tx) })
	if err := b.Complete(ctx, state, "late-code"); !errors.Is(err, ErrBitbucketState) {
		t.Fatalf("disabled callback = %v, want state denial", err)
	}
	if _, err := b.AccessToken(ctx, "owner", bbRepo); !errors.Is(err, ErrBitbucketDisabled) {
		t.Fatalf("disabled access = %v, want disabled", err)
	}
}

// TestBitbucketExchangeScope refuses to deliver an administrator's accidentally
// overprivileged consumer token and requires the rotating refresh token.
func TestBitbucketExchangeScope(t *testing.T) {
	b := NewBitbucket(nil, nil, "installation", bbOrigin, time.Now)
	for _, scope := range []string{"", "repository", "repository:write pullrequest:write", "account repository:write"} {
		b.client.Transport = githubRoundTrip(func(*http.Request) (*http.Response, error) {
			return githubResponse(`{"token_type":"bearer","scope":"` + scope + `","access_token":"value","refresh_token":"next","expires_in":7200}`), nil
		})
		_, err := b.exchange(context.Background(), bbRegistration{ClientID: "sample", Secret: "secret"}, url.Values{"code": {"code"}})
		if !errors.Is(err, ErrBitbucketScope) {
			t.Errorf("exchange(%q) = %v, want scope rejection", scope, err)
		}
	}
}

// TestBitbucketCoverageFailure preserves the private repository existence
// boundary while distinguishing a revoked grant from temporary service failure.
func TestBitbucketCoverageFailure(t *testing.T) {
	b := NewBitbucket(nil, nil, "installation", bbOrigin, time.Now)
	for _, tc := range []struct {
		status int
		want   error
	}{{401, ErrBitbucketReconnect}, {403, ErrBitbucketRepositoryDenied}, {404, ErrBitbucketRepositoryDenied}, {429, ErrBitbucketUnavailable}, {503, ErrBitbucketUnavailable}} {
		b.client.Transport = githubRoundTrip(func(r *http.Request) (*http.Response, error) {
			if !strings.HasPrefix(r.URL.String(), "https://api.bitbucket.org/2.0/repositories/") {
				t.Fatal("incorrect Bitbucket API host")
			}
			resp := githubResponse("{}")
			resp.StatusCode = tc.status
			return resp, nil
		})
		if err := b.checkRepository(t.Context(), "access", "example/private"); !errors.Is(err, tc.want) {
			t.Errorf("checkRepository(status %d) = %v, want %v", tc.status, err, tc.want)
		}
	}
}
