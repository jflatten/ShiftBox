package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/template"
)

type bbCurrent struct {
	token   string
	version int64
}

func (b *Bitbucket) current(ctx context.Context, owner string) (bbCurrent, error) {
	result := b.refresh.DoChan(owner, func() (any, error) {
		internal, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*bitbucketTimeout)
		defer cancel()
		return b.loadOrRefresh(internal, owner)
	})
	select {
	case <-ctx.Done():
		return bbCurrent{}, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return bbCurrent{}, r.Err
		}
		return r.Val.(bbCurrent), nil
	}
}

func (b *Bitbucket) loadOrRefresh(ctx context.Context, owner string) (bbCurrent, error) {
	reg, err := b.registration(ctx, b.db)
	if err != nil {
		return bbCurrent{}, err
	}
	var state, updated string
	var version int64
	var ciphertext cryptostore.Value
	err = b.db.QueryRowContext(ctx, `SELECT a.state,a.version,a.updated_at,a.nonce,a.ciphertext FROM bitbucket_authorizations a
		JOIN users u ON u.id=a.user_id JOIN bitbucket_registrations r ON r.installation_id=a.installation_id
		WHERE a.installation_id=$1 AND a.user_id=$2 AND r.version=$3 AND u.membership_state='active'`, b.installation, owner, reg.Version).
		Scan(&state, &version, &updated, &ciphertext.Nonce, &ciphertext.Ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		return bbCurrent{}, ErrBitbucketReconnect
	}
	if err != nil {
		return bbCurrent{}, err
	}
	switch state {
	case "refreshing":
		stamp, err := time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			return bbCurrent{}, err
		}
		if b.now().Before(stamp.Add(2 * bitbucketTimeout)) {
			return bbCurrent{}, ErrBitbucketUnavailable
		}
		// A stopped controller may have lost a rotated pair. The provider
		// cannot replay that response, so require fresh owner consent.
		return bbCurrent{}, b.requireReconnect(ctx, owner, version)
	case "connected":
	default:
		return bbCurrent{}, ErrBitbucketReconnect
	}
	raw, err := b.key.Open(b.binding(owner, "grant"), ciphertext)
	if err != nil {
		return bbCurrent{}, err
	}
	defer clear(raw)
	var pair bbPair
	if err := json.Unmarshal(raw, &pair); err != nil {
		return bbCurrent{}, errors.New("invalid protected Bitbucket grant")
	}
	if b.now().Add(15 * time.Second).Before(pair.Expires) {
		return bbCurrent{pair.Access, version}, nil
	}
	result, err := b.db.ExecContext(ctx, `UPDATE bitbucket_authorizations SET state='refreshing',version=version+1,updated_at=$1
		WHERE installation_id=$2 AND user_id=$3 AND version=$4 AND state='connected'`, githubStateTime(b.now()), b.installation, owner, version)
	if err := githubWrite(result, err, ErrBitbucketReconnect); err != nil {
		return bbCurrent{}, err
	}
	next, exchangeErr := b.exchange(ctx, reg, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair.Refresh}})
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), bitbucketTimeout)
	defer cancel()
	switch {
	case errors.Is(exchangeErr, ErrBitbucketReconnect), errors.Is(exchangeErr, ErrBitbucketScope):
		if err := b.requireReconnect(commit, owner, version+1); !errors.Is(err, ErrBitbucketReconnect) {
			return bbCurrent{}, err
		}
		return bbCurrent{}, exchangeErr
	case exchangeErr != nil:
		// Keep the previous pair available for a retry after an outage.
		next = pair
	}
	sealed, err := b.sealPair(owner, next)
	if err != nil {
		return bbCurrent{}, err
	}
	result, err = b.db.ExecContext(commit, `UPDATE bitbucket_authorizations SET state='connected',nonce=$1,ciphertext=$2,expires_at=$3,
		updated_at=$4,version=version+1 WHERE installation_id=$5 AND user_id=$6 AND state='refreshing' AND version=$7`,
		sealed.Nonce, sealed.Ciphertext, githubStateTime(next.Expires), githubStateTime(b.now()), b.installation, owner, version+1)
	if err := githubWrite(result, err, ErrBitbucketReconnect); err != nil {
		return bbCurrent{}, err
	}
	if exchangeErr != nil {
		return bbCurrent{}, exchangeErr
	}
	return bbCurrent{next.Access, version + 2}, nil
}

func (b *Bitbucket) requireReconnect(ctx context.Context, owner string, version int64) error {
	_, err := b.db.ExecContext(ctx, `UPDATE bitbucket_authorizations SET state='reconnect_required',nonce=NULL,ciphertext=NULL,
		expires_at='',version=version+1 WHERE installation_id=$1 AND user_id=$2 AND version=$3`, b.installation, owner, version)
	if err != nil {
		return err
	}
	return ErrBitbucketReconnect
}

func (b *Bitbucket) CheckAuthorizationVersion(ctx context.Context, owner string, version int64) error {
	if b == nil {
		return ErrBitbucketDisabled
	}
	var allowed bool
	err := b.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bitbucket_authorizations a
		JOIN bitbucket_registrations r ON r.installation_id=a.installation_id JOIN users u ON u.id=a.user_id
		WHERE a.installation_id=$1 AND a.user_id=$2 AND a.version=$3 AND a.state='connected' AND r.client_id<>'' AND
		u.membership_state='active' AND a.expires_at>$4)`, b.installation, owner, version, githubStateTime(b.now())).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrBitbucketReconnect
	}
	return nil
}

func (b *Bitbucket) AccessToken(ctx context.Context, owner, repo string) (string, error) {
	token, _, err := b.RepositoryToken(ctx, owner, repo)
	return token, err
}

func (b *Bitbucket) AuthorizeProjectSource(ctx context.Context, owner, repo string) (int64, error) {
	_, version, err := b.RepositoryToken(ctx, owner, repo)
	return version, err
}

// RepositoryToken verifies read access even for public repositories, then
// fences disconnect or replacement that occurred during the upstream call.
func (b *Bitbucket) RepositoryToken(ctx context.Context, owner, repo string) (string, int64, error) {
	if b == nil {
		return "", 0, ErrBitbucketDisabled
	}
	canonical, ok := template.BitbucketRepository(repo)
	if !ok {
		return "", 0, ErrBitbucketRepositoryDenied
	}
	auth, err := b.current(ctx, owner)
	if err != nil {
		return "", 0, err
	}
	name := strings.TrimSuffix(strings.TrimPrefix(canonical, "https://bitbucket.org/"), ".git")
	if err := b.checkRepository(ctx, auth.token, name); err != nil {
		if errors.Is(err, ErrBitbucketReconnect) {
			err = b.requireReconnect(ctx, owner, auth.version)
		}
		return "", 0, err
	}
	if err := b.CheckAuthorizationVersion(ctx, owner, auth.version); err != nil {
		return "", 0, err
	}
	return auth.token, auth.version, nil
}

func (b *Bitbucket) checkRepository(ctx context.Context, access, name string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bitbucket.org/2.0/repositories/"+name+"?fields=full_name", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return ErrBitbucketUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ErrBitbucketReconnect
	case http.StatusForbidden, http.StatusNotFound:
		return ErrBitbucketRepositoryDenied
	case http.StatusOK:
	default:
		return ErrBitbucketUnavailable
	}
	var data struct {
		Name string `json:"full_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&data); err != nil {
		return ErrBitbucketUnavailable
	}
	if !strings.EqualFold(name, data.Name) {
		return ErrBitbucketRepositoryDenied
	}
	return nil
}
