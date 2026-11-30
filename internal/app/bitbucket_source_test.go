package app

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/identity"
)

// Identical workspace and repository names at different providers must never share cache authority.
func TestCanonicalProjectRepositorySeparatesProviders(t *testing.T) {
	github, ok := canonicalProjectRepository("https://github.com/team/repo")
	bitbucket, bbOK := canonicalProjectRepository("https://bitbucket.org/team/repo")
	if !ok || !bbOK || github == bitbucket || bitbucket != "https://bitbucket.org/team/repo.git" {
		t.Fatalf("canonical origins = %q, %q; want two provider-qualified repositories", github, bitbucket)
	}
}

// An existing cached build requires both current read access and matching verified
// Bitbucket configuration. An old read grant cannot be used after access is lost.
func TestBitbucketCacheChecksOriginAndAccess(t *testing.T) {
	const repo = "https://bitbucket.org/team/repo.git"
	f := newBuiltRepositoryFixture(t, repo)
	bb := &bitbucketCacheFixture{origin: identity.GitHubOriginConfig{Repository: repo, Revision: strings.Repeat("c", 40), ConfigSHA256: f.configSHA, AuthorizationVersion: 1}}
	f.service.bitbucket = bb
	published := f.publishInitial(t)
	reader := f.addReader(t)
	get := func() (string, error) {
		return f.service.lookup(t.Context(), reader, "launch-reader", builtAuthorityDispatch, f.configSHA)
	}
	address, err := get()
	if err != nil || !strings.HasSuffix(address, "@"+published.id.String()) {
		t.Fatalf("lookup = %q, %v; want published Bitbucket image", address, err)
	}
	bb.origin.ConfigSHA256 = strings.Repeat("f", 64)
	if got, _ := get(); got != "" {
		t.Errorf("lookup after config changed = %q; want miss", got)
	}
	bb.denied = true
	if got, _ := get(); got != "" {
		t.Errorf("lookup after access loss = %q; want denial", got)
	}
	grantID := strings.Split(strings.TrimPrefix(address, f.service.host+"/shiftbox-built/"), "@")[0]
	if _, transfer, err := f.service.transfer(t.Context(), reader, grantID); err == nil {
		transfer.close()
		t.Error("previous grant transferred private content after access loss")
	}
}

type bitbucketCacheFixture struct {
	origin identity.GitHubOriginConfig
	denied bool
}

func (b *bitbucketCacheFixture) AuthorizeProjectSource(context.Context, string, string) (int64, error) {
	if b.denied {
		return 0, identity.ErrBitbucketRepositoryDenied
	}
	return 1, nil
}
func (b *bitbucketCacheFixture) ReadProjectConfig(context.Context, string, string, string, string) (identity.GitHubOriginConfig, error) {
	return b.origin, nil
}
func (b *bitbucketCacheFixture) AuthorizationViewInTx(context.Context, *sql.Tx, string) (identity.GitHubAuthorizationView, error) {
	return identity.GitHubAuthorizationView{Version: 1, State: "connected"}, nil
}
